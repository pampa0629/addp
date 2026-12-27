"""Compose two independently authorized static ADDP layers in a common metric frame."""
import math
import re

import numpy as np
import shapely

from glb_validation import read_glb, validate_glb_chunks

TABLES = ("nodes", "meshes", "materials", "textures", "images", "samplers", "accessors", "bufferViews")
LAYER_NAMES = {"Buildings", "TreeCandidates", "Roads", "Vehicles"}
GROUND_CLEARANCE_M = 0.04


def _read(path):
    doc, chunks = read_glb(path)
    validate_glb_chunks(doc, chunks, basic_static=True)
    if (len(doc['scenes']) != 1 or doc.keys() - set(TABLES) - {
            'scenes', 'scene', 'asset', 'buffers', 'extensionsUsed'}
            or set(doc.get('extensionsUsed', [])) - {'KHR_materials_clearcoat'}):
        raise ValueError("Expected a single static ADDP scene")
    scene = doc['scenes'][0]
    if scene.keys() - {'name', 'nodes', 'extras'} or any(
            not isinstance(node.get('name', ''), str) for node in doc['nodes']):
        raise ValueError("Expected named static layers")
    frame = scene.get('extras')
    origin = frame.get('origin_m') if isinstance(frame, dict) else None
    if (not isinstance(origin, list) or len(origin) != 2
            or any(type(x) not in (int, float) or not math.isfinite(x)
                   for x in [*origin, frame.get('datum_offset_m', 0)])
            or frame.get('axes') != 'east,up,south'
            or not re.fullmatch(r'EPSG:32[67](?:0[1-9]|[1-5][0-9]|60)', str(frame.get('crs')))):
        raise ValueError("Expected an ADDP UTM frame")
    return doc, chunks[1][1], frame


def _relocate(doc, offsets, byte_offset):
    """Only index references in the supported static profile may cross the append boundary."""
    def ref(table, index):
        if type(index) is not int or not 0 <= index < len(doc.get(table, [])):
            raise ValueError(f"Invalid local {table} reference")
        return offsets[table] + index

    for view in doc['bufferViews']:
        if 'extensions' in view:
            raise ValueError("Compressed views are unsupported")
        view['byteOffset'] = view.get('byteOffset', 0) + byte_offset
    for obj in doc['accessors'] + doc.get('images', []):
        if 'sparse' in obj or 'extensions' in obj:
            raise ValueError("Expected dense static data")
        obj['bufferView'] = ref('bufferViews', obj.get('bufferView'))
    for tex in doc.get('textures', []):
        if 'extensions' in tex:
            raise ValueError("Unsupported texture extension")
        tex['source'] = ref('images', tex['source'])
        if 'sampler' in tex:
            tex['sampler'] = ref('samplers', tex['sampler'])
    for mat in doc.get('materials', []):
        if mat.get('extensions', {}).keys() - {'KHR_materials_clearcoat'}:
            raise ValueError("Unsupported material extension")
        color = mat.get('pbrMetallicRoughness', {}).get('baseColorTexture')
        if color is not None:
            color['index'] = ref('textures', color['index'])
    for mesh in doc['meshes']:
        for primitive in mesh['primitives']:
            if primitive.get('mode', 4) != 4 or 'targets' in primitive or 'extensions' in primitive:
                raise ValueError("Expected static triangle primitives")
            for field, table in [('indices', 'accessors'), ('material', 'materials')]:
                if field in primitive:
                    primitive[field] = ref(table, primitive[field])
            attrs = primitive['attributes']
            for key in attrs:
                attrs[key] = ref('accessors', attrs[key])
    for node in doc['nodes']:
        if node.keys() - {'name', 'mesh', 'translation', 'rotation', 'scale', 'children', 'extras'}:
            raise ValueError("Unsupported scene node")
        if 'mesh' in node:
            node['mesh'] = ref('meshes', node['mesh'])
        if 'children' in node:
            node['children'] = [ref('nodes', i) for i in node['children']]
    return [ref('nodes', i) for i in doc['scenes'][0]['nodes']]


def _positions(doc, binary, part):
    attr = doc['accessors'][part['attributes']['POSITION']]
    view = doc['bufferViews'][attr['bufferView']]
    if view.get('byteStride', 12) != 12 or attr['count'] > 600_000:
        raise ValueError("Expected at most 600000 packed vertices")
    offset = view.get('byteOffset', 0) + attr.get('byteOffset', 0)
    points = np.frombuffer(binary, '<f4', attr['count'] * 3, offset).reshape(-1, 3)
    if not np.isfinite(points).all():
        raise ValueError("Non-finite positions")
    return points


def _indexed_faces(doc, binary, part):
    attr = doc['accessors'][part['indices']]
    view = doc['bufferViews'][attr['bufferView']]
    if attr['componentType'] != 5125 or view.get('byteStride', 4) != 4:
        raise ValueError("Expected packed uint32 triangle indices")
    offset = view.get('byteOffset', 0) + attr.get('byteOffset', 0)
    return np.frombuffer(binary, '<u4', attr['count'], offset).reshape(-1, 3)


def _road_tops(doc, binary, root):
    """Read only the horizontal top faces of road_model solids, including both translations."""
    if root.keys() - {'name', 'extras', 'children', 'translation'}:
        raise ValueError("Expected a translated road layer")
    tops = []
    for i in root['children']:
        node = doc['nodes'][i]
        if 'mesh' not in node or node.keys() - {'mesh', 'name', 'extras', 'translation'}:
            raise ValueError("Expected a translated road mesh")
        parts = doc['meshes'][node['mesh']]['primitives']
        if len(parts) != 1 or 'indices' not in parts[0]:
            raise ValueError("Expected an indexed road solid")
        part = parts[0]
        indices = _indexed_faces(doc, binary, part)
        points = _positions(doc, binary, part)
        top = np.all(points[:, 1][indices] == points[:, 1].max(), axis=1)
        if not top.any():
            raise ValueError("Missing horizontal road surface")
        tops.append(points[indices[top]] + np.array(node.get('translation', [0, 0, 0]), dtype=float))
    return np.concatenate(tops) + np.array(root.get('translation', [0, 0, 0]), dtype=float)


def _surface(doc, binary, ground):
    """Index visible triangles in the same coordinates as the base scene."""
    if ground.get('name') == 'Roads' and 'thickness_m' in ground.get('extras', {}) and ground.get('children'):
        triangles = _road_tops(doc, binary, ground)
    else:
        if 'children' in ground and len(ground['children']) == 1 and ground.keys() <= {'children', 'name', 'extras'}:
            ground = doc['nodes'][ground['children'][0]]
        if 'mesh' not in ground or ground.keys() - {'mesh', 'name', 'extras', 'translation'}:
            raise ValueError("Expected a translated ground mesh")
        parts = doc['meshes'][ground['mesh']]['primitives']
        if len(parts) != 1 or 'indices' in parts[0]:
            raise ValueError("Expected one non-indexed ground surface")
        triangles = _positions(doc, binary, parts[0]).reshape(-1, 3, 3) + np.array(
            ground.get('translation', [0, 0, 0]), dtype=float)
    a, b, c = triangles.transpose(1, 0, 2)
    normals = np.cross(b - a, c - a)
    if np.any(normals[:, 1] == 0):
        raise ValueError("Vertical or degenerate terrain face")
    index = shapely.STRtree(shapely.polygons(triangles[:, :, [0, 2]]))

    def height(x, z):
        faces = index.query(shapely.Point(x, z), predicate="intersects")
        if not len(faces):
            return None
        nx, ny, nz = normals[faces].T
        ax, ay, az = a[faces].T
        heights = ay - (nx * (x - ax) + nz * (z - az)) / ny
        if np.ptp(heights) > .001:
            raise ValueError("Ambiguous terrain elevation")
        return float(heights.mean())

    return height


def _vehicle_placement(base, binary, ground, roads, layer, extra):
    terrain = _surface(base, binary, ground)
    pavement = _surface(base, binary, roads) if roads else None
    wheels = {}

    def height(x, z):
        y = terrain(x, z)
        if y is None:
            raise ValueError("Vehicle outside terrain coverage")
        road = pavement(x, z) if pavement else None
        return max(y, road) if road is not None else y

    def place(node):
        mesh = node.get('mesh')
        if mesh is None or node.get('rotation') is None or 'children' in node:
            raise ValueError("Expected a vehicle_model mesh")
        if mesh not in wheels:
            parts = layer['meshes'][mesh]['primitives']
            tread = [p for p in parts if 'material' in p and layer['materials'][p['material']].get('name') == 'rubber']
            if len(tread) != 1:
                raise ValueError("Expected one vehicle tread mesh")
            points = _positions(layer, extra, tread[0])
            contact = points[np.abs(points[:, 1]) < .001]
            # Each tire has two tread edges at road level. Recover the four wheel centers.
            if len(contact) != 8:
                raise ValueError("Missing vehicle contact points")
            wheels[mesh] = np.abs(contact[:, [0, 2]]).mean(axis=0).tolist()
        _seat(node, height, *wheels[mesh])

    return place


def _seat(node, height, axle, track):
    x, y, z = node['translation']
    qx, qy, qz, qw = node['rotation']
    sx, sy, sz = node.get('scale', [1, 1, 1])
    if y or qx or qz or not (0 < sx == sy == sz) or min(axle, track) <= 0:
        raise ValueError("Expected an unplaced vehicle_model instance")
    s, c = 2 * qy * qw, 1 - 2 * qy * qy
    a, b = sx * axle, sz * track

    def sample(u, v):
        return height(x + c*u + s*v, z - s*u + c*v)

    # Least-squares plane through four wheel centers, keeping the vehicle rigid.
    fl, fr = sample(a, -b), sample(a, b)
    bl, br = sample(-a, -b), sample(-a, b)
    pitch = (fl + fr - bl - br) / (4 * a)
    roll = (fr + br - fl - bl) / (4 * b)
    # Local Z pitch followed by local X roll, then the original world yaw.
    p = math.atan(pitch) / 2
    r = -math.atan(roll / math.hypot(1, pitch)) / 2
    u, v = math.cos(p), math.sin(p)
    m, n = math.cos(r), math.sin(r)
    node['rotation'] = [qw*u*n + qy*v*m, qw*v*n + qy*u*m, qw*v*m - qy*u*n, qw*u*m - qy*v*n]
    node['translation'][1] = (fl + fr + bl + br) / 4


def compose(base_path, layer_path, options=None):
    if options is None:
        options = {}
    if not isinstance(options, dict) or options.keys() - {'ground_clearance_m'}:
        raise ValueError("Invalid scene compose options")
    clearance = options.get('ground_clearance_m', GROUND_CLEARANCE_M)
    if (type(clearance) not in (int, float) or not math.isfinite(float(clearance))
            or not 0 <= float(clearance) <= 1):
        raise ValueError("ground_clearance_m must be between 0 and 1 metre")
    clearance = float(clearance)
    base, binary, frame = _read(base_path)
    layer, extra, source = _read(layer_path)
    if source['crs'] != frame['crs']:
        raise ValueError("Both models must use the same UTM projection")
    scene = base['scenes'][0]
    roots = [base['nodes'][i] for i in scene['nodes']]
    names = {n.get('name') for n in roots}
    if 'vehicle_style' in source:
        kind = 'Vehicles'
    elif 'height_mode' in source and 'layer' not in source and 'layers' not in source:
        kind = 'Buildings'
    else:
        kind = source.get('layer')
    if not isinstance(frame.get('layers', []), list):
        raise ValueError("Invalid base layer list")
    if (not isinstance(kind, str) or kind not in LAYER_NAMES or kind == frame.get('layer')
            or kind in names or kind in frame.get('layers', [])
            or 'vehicle_style' in frame or (kind == 'Buildings' and 'height_mode' in frame)
            or 'layers' in source):
        raise ValueError("Expected one new, distinct scene layer")
    dx = source['origin_m'][0] - frame['origin_m'][0]
    dz = frame['origin_m'][1] - source['origin_m'][1]
    dy = source.get('datum_offset_m', 0) - frame.get('datum_offset_m', 0)
    if max(abs(dx), abs(dy), abs(dz)) > 100_000:
        raise ValueError("Scene origins too far apart")
    _relocate(base, dict.fromkeys(TABLES, 0), 0)
    ground = [n for n in roots if n.get('name') == 'Aerial']
    item_ids = layer['scenes'][0]['nodes']
    drape = kind == 'Vehicles' and bool(ground) and 'datum_offset_m' not in source
    if not drape and frame.get('terrain_id') != source.get('terrain_id'):
        raise ValueError("Layers must use the same terrain")
    if kind == 'Roads' and ('Vehicles' in names or 'Vehicles' in frame.get('layers', [])):
        raise ValueError("Place roads before vehicles")
    if not drape and ('datum_offset_m' in frame) != ('datum_offset_m' in source):
        raise ValueError("Cannot mix absolute and relative elevations without terrain placement")
    if drape:
        if len(ground) != 1:
            raise ValueError("Expected a unique ground surface")
        roads = next((n for n in roots if n.get('name') == 'Roads'), None)
        place = _vehicle_placement(base, binary, ground[0], roads, layer, extra)
        dy = 0
    for i in item_ids:
        node = layer['nodes'][i]
        x, y, z = node.get('translation', [0, 0, 0])
        node['translation'] = [x + dx, y + dy, z + dz]
        if drape:
            place(node)

    offsets = {key: len(base.get(key, [])) for key in TABLES}
    children = _relocate(layer, offsets, len(binary))
    for key in TABLES:
        if layer.get(key):
            base.setdefault(key, []).extend(layer[key])
    if layer.get('extensionsUsed'):
        base['extensionsUsed'] = sorted(set(base.get('extensionsUsed', []) + layer['extensionsUsed']))
    notice = layer['asset'].get('copyright')
    if notice and notice != base['asset'].get('copyright'):
        base['asset']['copyright'] = (base['asset'].get('copyright', '') + ' ' + notice).strip()
    has_aerial = any(base['nodes'][i].get('name') == 'Aerial' for i in scene['nodes'])
    scene['nodes'].append(len(base['nodes']))
    root = dict(name=kind, children=children, extras=source)
    # Keep every draped/relative layer a small, explicit distance above the
    # orthophoto. This removes depth-buffer competition between coplanar faces
    # while remaining visually imperceptible at city scale.
    if has_aerial and not drape and 'datum_offset_m' not in source and clearance:
        root['translation'] = [0.0, clearance, 0.0]
        root['extras'] = dict(source, vertical_clearance_m=clearance)
    base['nodes'].append(root)
    frame.setdefault('layers', []).append(kind)
    base['buffers'][0]['byteLength'] = len(binary) + len(extra)
    facts = dict(crs=frame['crs'], origin_m=frame['origin_m'], layer=kind, root_count=len(children),
                 translation_m=[dx, dy, dz], terrain_placed=drape,
                 ground_clearance_m=clearance if has_aerial and not drape and 'datum_offset_m' not in source else 0.0)
    return base, binary + extra, facts
