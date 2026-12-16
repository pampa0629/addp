"""Offline, illustrative façade materials for ADDP building solids."""
import io

import numpy as np
import shapely
from PIL import Image, ImageDraw

from building_model import FACADE_STYLES
from building_texture import append_view, building_arrays, read_buildings

# Four rows and columns of variations per repeat, with whole bays at wall corners.
TILES = 4


def _atlas(style):
    unit = 192
    office = style == 'office'
    size = TILES * unit
    background = {'residential': '#eee8dd', 'office': '#afc4cd', 'campus': '#e0ad8f', 'industrial': '#c0cbd0'}
    image = Image.new('RGB', (size, size), background[style])
    pen = ImageDraw.Draw(image)
    for row in range(TILES):
        for column in range(TILES):
            x, y = column * unit, row * unit

            def panel(left, top, right, bottom, color):
                pen.rectangle((x + left, y + top, x + right, y + bottom), fill=color)

            # Recessed lintel, frame, transom, panes and projecting sill.
            panel(0, 0, 191, 6, '#e4e2d8')
            panel(0, 7, 191, 10, '#746f67')
            panel(0, 11, 191, 17, '#898f8e' if office else '#b4a998')
            panel(0, 18, 1, 191, '#939392' if office else '#b9af9e')
            left, top, bottom = (5, 28, 171) if office else (29, 39, 145)
            if style == 'campus':
                left, top, bottom = 12, 41, 130
                panel(0, 18, 191, 28, '#f4e9d6')
                panel(0, 157, 191, 188, '#b77658')
                panel(0, 29, 6, 188, '#e8d5bc')
            elif style == 'industrial':
                left, top, bottom = 10, 23, 92
                for rib in range(0, unit, 16):
                    panel(rib, 18, rib+2, 191, '#93a5a9')
                    panel(rib+3, 18, rib+4, 191, '#dce0df')
            right = unit - left
            panel(left-5, top-5, right+4, bottom+8, '#edece4')
            panel(left-2, top-2, right+2, bottom+2, '#32424a')
            colors = ('#526c79', '#72909b', '#476171', '#849fa9', '#536977', '#405868', '#668495')
            for j in range(3):
                a = left + (right-left)*j//3 + 2
                b = left + (right-left)*(j+1)//3 - 3
                k = row*7 + column*5 + j*3 + row*column
                panel(a, top+4, b, bottom-3, colors[(k+row) % len(colors)])
                panel(a, top+4, b, top+15, '#334752')
                panel(a, top+16, b, top+28, '#79949e')
                panel(a, top+29, b, top+31, '#36454d')
                if k % 5 == 1:
                    panel(a, top+32, b, top+61, '#b6b3a7')
                panel(a, bottom-9, b, bottom-3, '#3c535d')
                panel(a-1, top+2, a, bottom-1, '#adc0c1')
            panel(left-5, bottom+9, right+5, bottom+12, '#686963')
            panel(left-3, bottom+13, right+7, bottom+16, '#908d84')
            if style == 'residential':
                if column in (0, 3):
                    # Balcony railing and cast shadow, painted into the texture.
                    panel(6, 160, 185, 185, '#928779')
                    panel(8, 150, 183, 170, '#fff9ed')
                    for bar in range(12, 183, 12):
                        panel(bar, 116, bar+3, 151, '#d5ddd8')
                    panel(8, 113, 183, 117, '#384f55')
                    panel(8, 118, 183, 120, '#f7f7eb')
                elif (row + column) % 3:
                    panel(102, 152, 160, 189, '#837e76')
                    panel(98, 149, 156, 183, '#f4f2ea')
                    for vent in range(154, 182, 5):
                        panel(103, vent, 139, vent+2, '#828e91')
    data = io.BytesIO()
    image.resize((1024, 1024), Image.Resampling.LANCZOS).save(data, format='PNG')
    return data.getvalue()


def _settings(options):
    if not isinstance(options, dict) or options.keys() - {'facade_style', 'floor_height_m', 'bay_width_m'}:
        raise ValueError('Invalid facade options')
    style = options.get('facade_style', 'residential')
    floor, bay = options.get('floor_height_m', 3.2), options.get('bay_width_m', 3.)
    if (style not in ('auto', *FACADE_STYLES) or
            not all(type(v) in (float, int) and 1 <= v <= 12 for v in (floor, bay))):
        raise ValueError('Expected a supported facade style and layout dimensions within 1–12 m')
    return style, floor, bay


def _walls(vertices, faces, floor, bay):
    # building_extrude emits bottom/top vertex pairs. Retain the original triangle
    # winding on courtyard walls as well as the outside of every component.
    h = vertices[:, 1]
    if (not np.isfinite(vertices).all() or len(vertices) % 2 or not (h[::2] == 0).all()
            or h[1] <= 0 or not (h[1::2] == h[1]).all()
            or not np.array_equal(vertices[::2, ::2], vertices[1::2, ::2])):
        raise ValueError('Invalid building elevations or wall vertices')
    levels = max(1, round(float(h[1]) / floor))
    if levels > 4096:
        raise ValueError('Facade repeat limit exceeded')
    side = np.ptp(h[faces], axis=1) > 0
    if side.sum() != len(vertices) or side.all():
        raise ValueError('Invalid building wall count')
    pairs = faces[side].reshape(-1, 6)
    a, b = pairs[:, 0], pairs[:, 1]
    if (not np.array_equal(pairs, np.column_stack((a, b, b+1, a, b+1, a+1)))
            or np.any(a % 2) or np.any(b % 2)):
        raise ValueError('Expected paired wall triangles')
    widths = np.linalg.norm(vertices[b].astype(float) - vertices[a], axis=1)
    if np.any(widths <= 0) or np.any(widths > 100_000 * 2):
        raise ValueError('Invalid wall width')
    use = widths >= bay * .6
    # Very narrow returns remain solid. Geometry, caps and roof UVs stay fixed.
    keep = ~side
    keep[side] = np.repeat(~use, 2)
    panels = pairs[use]
    spans = np.maximum(1, np.rint(widths[use] / bay))
    uv = np.zeros((len(panels), 6, 2), dtype='<f4')
    uv[:, [1, 2, 4], 0] = spans[:, None]
    uv[:, [0, 1, 3], 1] = levels
    uv[:, :, 0] += (np.arange(len(panels)) % TILES)[:, None]
    return faces[keep], vertices[panels], uv / TILES, levels


def _roof_pixels(doc, binary):
    view = doc['bufferViews'][doc['images'][0]['bufferView']]
    start = view['byteOffset']
    with Image.open(io.BytesIO(binary[start:start + view['byteLength']]), formats=['PNG']) as image:
        if image.mode != 'RGB' or max(image.size) > 8192 or image.width * image.height > 16_777_216:
            raise ValueError('Expected an RGB building_texture roof')
        return np.asarray(image)


def _roof_color(doc, binary, primitive, pixels, vertices):
    # Read only roof triangles. Stratified area sampling avoids filling courtyards
    # or mixing in neighbouring roofs inside the same bounding rectangle.
    def array(index, dtype, components):
        ac = doc['accessors'][index]
        view = doc['bufferViews'][ac['bufferView']]
        start = view['byteOffset'] + ac.get('byteOffset', 0)
        return np.frombuffer(binary, dtype, ac['count'] * components, start).reshape(-1, components)

    index = primitive['attributes']['TEXCOORD_0']
    uv = doc['accessors'][index]
    view = doc['bufferViews'][uv['bufferView']]
    if (uv['type'] != 'VEC2' or uv['componentType'] != 5126 or uv['count'] != len(vertices)
            or 'sparse' in uv or uv.get('byteOffset', 0) or 'byteStride' in view
            or view['byteLength'] != 8 * len(vertices)):
        raise ValueError('Expected packed roof UVs')
    coords = array(index, '<f4', 2)
    faces = array(primitive['indices'], '<u4', 1).reshape(-1, 3)
    if (not np.isfinite(coords).all() or coords.min() < 0 or coords.max() > 1
            or np.any(vertices[faces, 1] <= 0)):
        raise ValueError('Invalid roof triangles or UVs')
    tris = coords[faces].astype(float)
    u, v = tris[:, 1] - tris[:, 0], tris[:, 2] - tris[:, 0]
    area = np.cumsum(np.abs(u[:, 0]*v[:, 1] - u[:, 1]*v[:, 0]))
    if area[-1] <= 0:
        raise ValueError('Empty roof texture')
    # A fixed sequence keeps sampling deterministic and bounded per building.
    seq = np.arange(256) + .5
    picks = np.searchsorted(area, area[-1] * seq / len(seq))
    r = np.sqrt((seq * .754877666) % 1)
    t = (seq * .569840291) % 1
    weights = np.column_stack((1-r, r*(1-t), r*t))
    xy = (tris[picks] * weights[:, :, None]).sum(axis=1)
    size = np.array(pixels.shape[1::-1])
    x, y = np.minimum((xy * size).astype(int), size - 1).T
    return np.median(pixels[y, x], axis=0).astype(int).tolist()


def _template(vertices, hint):
    if hint is not None:
        if hint not in FACADE_STYLES:
            raise ValueError('Invalid facade hint')
        return hint, 'attribute'
    # A rotated envelope avoids inflating the spans of a diagonal footprint.
    envelope = shapely.MultiPoint(vertices[::2, ::2]).minimum_rotated_rectangle
    if envelope.geom_type != 'Polygon':
        raise ValueError('Expected a non-degenerate building footprint')
    edges = np.diff(np.asarray(envelope.exterior.coords)[:3], axis=0)
    short, long = sorted(np.linalg.norm(edges, axis=1))
    height = vertices[1, 1]
    if height <= 12 and short >= 24:
        return 'industrial', 'geometry'
    if height <= 24 and long >= 2 * short:
        return 'campus', 'geometry'
    if short >= 20 and height < 1.6 * long:
        return 'office', 'geometry'
    return 'residential', 'geometry'


def _tint(rgb):
    if rgb is None:
        return 'neutral', [1., 1., 1., 1.]
    red, green, blue = rgb
    if red - blue >= 18:
        return 'sand', [1., .78, .59, 1.]
    if blue - red >= 5:
        return 'slate', [.57, .75, .85, 1.]
    if red + green + blue < 420:
        return 'stone', [.65, .61, .57, 1.]
    return 'ivory', [1., .97, .89, 1.]


def facade_scene(path, options):
    style, floor, bay = _settings(options)
    doc, binary, frame = read_buildings(path, allow_roof=True)
    views, accessors = doc['bufferViews'], doc['accessors']
    count = len(doc['meshes'])

    def attribute(array, kind):
        view = append_view(doc, binary, array.tobytes(), 34962)
        accessors.append(dict(bufferView=view, componentType=5126, count=len(array), type=kind,
                              min=array.min(axis=0).tolist(), max=array.max(axis=0).tolist()))
        return len(accessors)-1

    pixels = _roof_pixels(doc, binary) if style == 'auto' and doc.get('images') else None
    images = doc.setdefault('images', [])
    textures = doc.setdefault('textures', [])
    materials = doc.setdefault('materials', [])
    atlases, variants = {}, {}
    total = 0
    for i, mesh in enumerate(doc['meshes']):
        p, idx = 2*i, 2*i+1
        primitives = mesh['primitives']
        vertices, faces = building_arrays(doc, binary, p, idx)
        caps, walls, uv, levels = _walls(vertices, faces, floor, bay)
        if not len(walls):
            continue
        meta = doc['nodes'][i].setdefault('extras', {})
        template, basis = style, 'parameter'
        rgb = None
        if style == 'auto':
            template, basis = _template(vertices, meta.get('facade_hint'))
            if pixels is not None:
                rgb = _roof_color(doc, binary, primitives[1], pixels, vertices)
        tone, factor = _tint(rgb)
        if template not in atlases:
            atlases[template] = len(textures)
            textures.append(dict(source=len(images)))
            images.append(dict(bufferView=append_view(doc, binary, _atlas(template)), mimeType='image/png'))
        key = template, tone
        if key not in variants:
            variants[key] = len(materials)
            materials.append(dict(name=f'Illustrative facade {template} {tone}', pbrMetallicRoughness=dict(
                baseColorTexture=dict(index=atlases[template]), baseColorFactor=factor,
                metallicFactor=0, roughnessFactor=.85)))
        meta.update(facade_rows=levels, facade_template=template, facade_basis=basis, facade_tone=tone)
        if rgb is not None:
            meta['facade_roof_rgb'] = rgb
        # Split shared corners into independent wall vertices for clean UV seams.
        # Do not touch the roof index range in the same bufferView.
        start = views[idx]['byteOffset']
        binary[start:start + caps.nbytes] = caps.tobytes()
        accessors[idx].update(count=caps.size, min=[int(caps.min())], max=[int(caps.max())])
        primitives.append(dict(material=variants[key], attributes=dict(
            POSITION=attribute(walls.reshape(-1, 3), 'VEC3'),
            TEXCOORD_0=attribute(uv.reshape(-1, 2), 'VEC2'))))
        total += len(walls)
    if not total:
        raise ValueError('No walls wide enough for a facade bay')
    doc['buffers'][0]['byteLength'] = len(binary)
    frame['facade'] = dict(source='procedural', style=style, floor_height_m=floor, bay_width_m=bay)
    return doc, bytes(binary), dict(**frame, building_count=count, facade_walls=total)
