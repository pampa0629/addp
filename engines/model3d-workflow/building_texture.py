"""Project a north-up RGB GeoTIFF onto roofs from building_extrude."""
import io
import re

import numpy as np
from PIL import Image, ImageDraw
from pyproj import Transformer

from glb_validation import read_glb, validate_glb_chunks

MAX_BYTES = 64 * 1024 * 1024


def _projection(image, frame):
    tags = image.tag_v2
    if (image.mode != 'RGB' or tags.get(258) != (8, 8, 8) or tags.get(262) != 2
            or tags.get(274, 1) != 1 or 34264 in tags or 42113 in tags
            or max(image.size) > 8192 or image.width * image.height > 16_777_216):
        raise ValueError("Expected a north-up 8-bit RGB GeoTIFF without NoData")
    directory = tags.get(34735, ())
    if (len(directory) < 4 or directory[:2] != (1, 1) or len(directory) != 4 + 4 * directory[3]):
        raise ValueError("Missing or invalid GeoTIFF keys")
    keys = {}
    for i in range(4, len(directory), 4):
        key, location, count, value = directory[i:i+4]
        if key in (1024, 1025, 2048, 3072):
            if key in keys or location or count != 1:
                raise ValueError("Invalid GeoTIFF coordinate keys")
            keys[key] = value
    epsg = keys.get(3072) if keys.get(1024) == 1 else keys.get(2048)
    if (keys.get(1025) != 1 or
            not ((keys.get(1024) == 2 and epsg == 4326 and 3072 not in keys) or
                 (keys.get(1024) == 1 and epsg and
                  (epsg == 3857 or 32601 <= epsg <= 32660 or 32701 <= epsg <= 32760)))):
        raise ValueError("Expected PixelIsArea in WGS84, Web Mercator or WGS84 UTM")
    scale, tie = tags.get(33550, ()), tags.get(33922, ())
    if (len(scale) != 3 or len(tie) != 6 or not np.isfinite((*scale, *tie)).all()
            or scale[0] <= 0 or scale[1] <= 0):
        raise ValueError("Expected positive pixel scales and one tie point")
    transformer = Transformer.from_crs(frame['crs'], epsg, always_xy=True)
    east, north = frame['origin_m']

    def project(vertices):
        x, y = transformer.transform(vertices[:, 0].astype(float) + east,
                                     north - vertices[:, 2].astype(float), errcheck=True)
        uv = np.column_stack(((x - tie[3]) / scale[0] + tie[0],
                              (tie[4] - y) / scale[1] + tie[1])) / image.size
        if not np.isfinite(uv).all() or uv.min() < -1e-6 or uv.max() > 1 + 1e-6:
            raise ValueError("Roof outside GeoTIFF coverage")
        return uv.clip(0, 1).astype('<f4')
    return project, epsg


def _building_frame(doc):
    scenes = doc.get('scenes', [])
    frame = scenes[0].get('extras') if len(scenes) == 1 else None
    origin = frame.get('origin_m') if isinstance(frame, dict) else None
    if (doc['asset'].get('generator') != 'ADDP Model3D' or not isinstance(origin, list)
            or len(origin) != 2 or not all(type(x) in (int, float) and np.isfinite(x) for x in origin)
            or frame.get('axes') != 'east,up,south'
            or not re.fullmatch(r'EPSG:32[67](?:0[1-9]|[1-5][0-9]|60)', str(frame.get('crs')))
            or doc.keys() - {'asset', 'scenes', 'scene', 'nodes', 'meshes', 'buffers', 'bufferViews', 'accessors'}
            or len(doc['nodes']) != len(doc['meshes']) or scenes[0]['nodes'] != list(range(len(doc['nodes'])))
            or any(n.keys() - {'name', 'extras', 'mesh'} or n.get('mesh') != i for i, n in enumerate(doc['nodes']))):
        raise ValueError("Expected a georeferenced building_extrude GLB")
    return frame


def texture_scene(model, raster):
    doc, chunks = read_glb(model)
    validate_glb_chunks(doc, chunks, basic_static=True)
    frame = _building_frame(doc)
    binary = bytearray(chunks[1][1])
    views, accessors = doc['bufferViews'], doc['accessors']
    if len(views) != len(accessors) or len(views) != 2 * len(doc['meshes']):
        raise ValueError("Unexpected building buffer layout")

    def read(index, component, kind):
        ac, view = accessors[index], views[index]
        if (ac.get('bufferView') != index or ac['componentType'] != component or ac['type'] != kind
                or 'byteStride' in view or ac.get('byteOffset', 0) or 'sparse' in ac
                or view['byteLength'] != ac['count'] * (12 if kind == 'VEC3' else 4)):
            raise ValueError("Unexpected building accessor")
        return np.frombuffer(binary, '<f4' if kind == 'VEC3' else '<u4',
                             count=view['byteLength']//4, offset=view.get('byteOffset', 0)).reshape(-1, 3).copy()

    def append(data, target=None):
        view = dict(buffer=0, byteOffset=len(binary), byteLength=len(data))
        if target:
            view['target'] = target
        views.append(view)
        binary.extend(data)
        return len(views) - 1

    # Extrusion writes one packed, disjoint POSITION/index pair per building.
    offset = 0
    for view in views:
        if view.get('byteOffset') != offset:
            raise ValueError("Expected packed building buffer views")
        offset += view['byteLength']
    if offset != len(binary):
        raise ValueError("Unexpected building buffer length")

    with Image.open(raster, formats=['TIFF']) as image:
        project, epsg = _projection(image, frame)
        mask = Image.new('L', image.size)
        draw = ImageDraw.Draw(mask)
        for i, mesh in enumerate(doc['meshes']):
            p, idx = 2*i, 2*i+1
            if mesh != {'primitives': [{'attributes': {'POSITION': p}, 'indices': idx}]}:
                raise ValueError("Expected unmodified building_extrude meshes")
            vertices, faces = read(p, 5126, 'VEC3'), read(idx, 5125, 'SCALAR')
            h = vertices[:, 1]
            if not np.isfinite(vertices).all() or h.max() <= 0 or not ((h == 0) | (h == h.max())).all():
                raise ValueError("Expected two finite building elevations")
            roof = (h[faces] > 0).all(axis=1)
            if not roof.any() or roof.all():
                raise ValueError("Missing roof or walls")
            uv = project(vertices)
            for triangle in uv[faces[roof]] * image.size:
                draw.polygon([tuple(xy) for xy in triangle], fill=255)
            # Reuse the existing index buffer. Contiguous runs split roof from walls and floor.
            view = views[idx]
            start = view['byteOffset']
            indices = np.concatenate((faces[~roof], faces[roof])).ravel()
            binary[start:start + indices.nbytes] = indices.tobytes()
            count = int((~roof).sum()) * 3
            accessors[idx].update(count=count, min=[int(indices[:count].min())], max=[int(indices[:count].max())])
            roof_idx = len(accessors)
            accessors.append(dict(bufferView=idx, byteOffset=count*4, componentType=5125, type='SCALAR',
                                  count=len(indices)-count, min=[int(indices[count:].min())], max=[int(indices[count:].max())]))
            accessors.append(dict(bufferView=append(uv.tobytes(), 34962), componentType=5126,
                                  count=len(uv), type='VEC2'))
            mesh['primitives'] = [
                dict(attributes=dict(POSITION=p), indices=idx, material=0),
                dict(attributes=dict(POSITION=p, TEXCOORD_0=roof_idx+1), indices=roof_idx, material=1)]
        # Keep the coordinate frame but exclude unrelated imagery from the published GLB.
        texture = Image.new('RGB', image.size, (175, 175, 175))
        texture.paste(image, mask=mask)
        png = io.BytesIO()
        texture.save(png, 'PNG')
    doc['images'] = [dict(bufferView=append(png.getvalue()), mimeType='image/png')]
    doc['buffers'][0]['byteLength'] = len(binary)
    doc['samplers'] = [dict(wrapS=33071, wrapT=33071)]
    doc['textures'] = [dict(source=0, sampler=0)]
    doc['materials'] = [
        dict(name='Concrete', pbrMetallicRoughness=dict(baseColorFactor=[.73, .70, .64, 1], metallicFactor=0)),
        dict(name='Aerial roof', pbrMetallicRoughness=dict(baseColorTexture=dict(index=0), metallicFactor=0))]
    return doc, bytes(binary), dict(**frame, image_crs=f'EPSG:{epsg}', building_count=len(doc['nodes']))
