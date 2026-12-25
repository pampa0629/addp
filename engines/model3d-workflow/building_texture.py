"""Project a north-up RGB GeoTIFF onto roofs from building_extrude."""
import io
import re

import numpy as np
from PIL import Image, ImageDraw, TiffImagePlugin
from pyproj import Transformer

from glb_validation import read_glb, validate_glb_chunks

MAX_BYTES = 192 * 1024 * 1024
MAX_SOURCE_PIXELS = 64 * 1024 * 1024
MAX_TEXTURE_PIXELS = 16_777_216
MAX_TEXTURE_EDGE = 4096


def image_reference(image, *, max_pixels=16_777_216):
    tags = image.tag_v2
    if (image.mode != 'RGB' or tags.get(258) != (8, 8, 8) or tags.get(262) != 2
            or tags.get(274, 1) != 1 or 34264 in tags or 42113 in tags
            or max(image.size) > 8192 or image.width * image.height > max_pixels):
        raise ValueError("Expected a north-up 8-bit RGB GeoTIFF without NoData")
    return geotiff_reference(tags)


def geotiff_reference(tags):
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
    return epsg, scale, tie


def _projection(image, frame):
    epsg, scale, tie = image_reference(image)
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


def _prepare_texture_image(image):
    """Bound the embedded roof texture while preserving its GeoTIFF frame.

    Large orthophotos are valid workflow inputs, but the published GLB must
    stay within a predictable texture budget.  Resize only the pixel grid and
    update PixelIsArea scale and tie point so roof UVs still map to the same
    ground coordinates.
    """
    epsg, scale, tie = image_reference(image, max_pixels=MAX_SOURCE_PIXELS)
    ratio = min(1.0, MAX_TEXTURE_EDGE / max(image.size),
                (MAX_TEXTURE_PIXELS / (image.width * image.height)) ** .5)
    if ratio >= 1.0:
        return image
    width = max(1, round(image.width * ratio))
    height = max(1, round(image.height * ratio))
    resized = image.resize((width, height), Image.Resampling.LANCZOS)
    tags = TiffImagePlugin.ImageFileDirectory_v2()
    for key in (258, 262, 274, 34735, 34736, 34737):
        if key in image.tag_v2:
            tags[key] = image.tag_v2[key]
    tags[33550] = tuple(float(value) / ratio if index < 2 else value
                        for index, value in enumerate(scale))
    tags[33922] = tuple(tie)
    resized.tag_v2 = tags
    return resized


def _building_frame(doc, *, textured):
    permitted = {"materials", "textures", "images", "samplers"} if textured else set()
    scenes = doc.get('scenes', [])
    frame = scenes[0].get('extras') if len(scenes) == 1 else None
    origin = frame.get('origin_m') if isinstance(frame, dict) else None
    if (doc['asset'].get('generator') != 'ADDP Model3D' or not isinstance(origin, list)
            or len(origin) != 2 or not all(type(x) in (int, float) and np.isfinite(x) for x in origin)
            or frame.get('axes') != 'east,up,south'
            or not re.fullmatch(r'EPSG:32[67](?:0[1-9]|[1-5][0-9]|60)', str(frame.get('crs')))
            or doc.keys() - permitted - {'asset', 'scenes', 'scene', 'nodes', 'meshes', 'buffers', 'bufferViews', 'accessors'}
            or len(doc['nodes']) != len(doc['meshes']) or scenes[0]['nodes'] != list(range(len(doc['nodes'])))
            or any(n.keys() - {'name', 'extras', 'mesh'} or n.get('mesh') != i for i, n in enumerate(doc['nodes']))):
        raise ValueError("Expected a georeferenced building_extrude GLB")
    return frame


def append_view(doc, binary, data, target=None):
    binary.extend(bytes(-len(binary) % 4))
    view = dict(buffer=0, byteOffset=len(binary), byteLength=len(data))
    if target:
        view['target'] = target
    doc['bufferViews'].append(view)
    binary.extend(data)
    return len(doc['bufferViews']) - 1


def read_buildings(path, *, allow_roof=False):
    """Admit the exact packed mesh layouts produced by extrusion and roof mapping."""
    doc, chunks = read_glb(path)
    validate_glb_chunks(doc, chunks, basic_static=True)
    textured = allow_roof and bool(doc.get('images'))
    frame = _building_frame(doc, textured=textured)
    binary = bytearray(chunks[1][1])
    views, accessors = doc['bufferViews'], doc['accessors']
    count = len(doc['meshes'])
    if (len(accessors) != count * (4 if textured else 2)
            or len(views) != (3 * count + 1 if textured else 2 * count)
            or (textured and (len(doc['images']) != 1 or len(doc.get('materials', [])) != 2
                              or doc['images'][0].get('bufferView') != 3 * count))):
        raise ValueError("Unexpected building buffer layout")
    offset = 0
    for view in views:
        if view.get('byteOffset') != offset:
            raise ValueError("Expected packed building buffer views")
        offset += view['byteLength']
    if offset != doc['buffers'][0]['byteLength']:
        raise ValueError("Unexpected building buffer length")

    for i, mesh in enumerate(doc['meshes']):
        p, idx = 2*i, 2*i+1
        expected = [dict(attributes=dict(POSITION=p), indices=idx)]
        size = accessors[idx]['count'] * 4
        if textured:
            roof = 2*count + 2*i
            expected[0]['material'] = 0
            expected.append(dict(attributes=dict(POSITION=p, TEXCOORD_0=roof+1), indices=roof, material=1))
            if (accessors[roof].get('bufferView') != idx or accessors[roof].get('byteOffset') != size
                    or accessors[roof]['componentType'] != 5125 or 'sparse' in accessors[roof]
                    or accessors[roof+1].get('bufferView') != 2*count+i):
                raise ValueError("Invalid roof accessor")
            size += 4 * accessors[roof]['count']
        if mesh != {'primitives': expected} or views[idx]['byteLength'] != size:
            raise ValueError("Expected unmodified building primitives")
    return doc, binary, frame


def building_arrays(doc, binary, p, idx):
    def read(index, component, kind):
        ac, view = doc['accessors'][index], doc['bufferViews'][index]
        size = ac['count'] * (12 if kind == 'VEC3' else 4)
        if (ac.get('bufferView') != index or ac['componentType'] != component or ac['type'] != kind
                or 'byteStride' in view or ac.get('byteOffset', 0) or 'sparse' in ac
                or (kind == 'VEC3' and view['byteLength'] != size)):
            raise ValueError("Unexpected building accessor")
        return np.frombuffer(binary, '<f4' if kind == 'VEC3' else '<u4',
                             count=size//4, offset=view['byteOffset']).reshape(-1, 3).copy()

    return read(p, 5126, 'VEC3'), read(idx, 5125, 'SCALAR')


def texture_scene(model, raster):
    doc, binary, frame = read_buildings(model)
    views, accessors = doc['bufferViews'], doc['accessors']
    with Image.open(raster, formats=['TIFF']) as image:
        image = _prepare_texture_image(image)
        project, epsg = _projection(image, frame)
        mask = Image.new('L', image.size)
        draw = ImageDraw.Draw(mask)
        for i, mesh in enumerate(doc['meshes']):
            p, idx = 2*i, 2*i+1
            vertices, faces = building_arrays(doc, binary, p, idx)
            h = vertices[:, 1]
            if (not np.isfinite(vertices).all() or h.max() <= 0 or h.min() < 0
                    or not (h == 0).any() or not (h > 0).any()):
                raise ValueError("Expected finite building elevations with a roof and walls")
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
            accessors.append(dict(bufferView=append_view(doc, binary, uv.tobytes(), 34962), componentType=5126,
                                  count=len(uv), type='VEC2'))
            mesh['primitives'] = [
                dict(attributes=dict(POSITION=p), indices=idx, material=0),
                dict(attributes=dict(POSITION=p, TEXCOORD_0=roof_idx+1), indices=roof_idx, material=1)]
        # Keep the coordinate frame but exclude unrelated imagery from the published GLB.
        texture = Image.new('RGB', image.size, (175, 175, 175))
        texture.paste(image, mask=mask)
        png = io.BytesIO()
        texture.save(png, 'PNG')
    doc['images'] = [dict(bufferView=append_view(doc, binary, png.getvalue()), mimeType='image/png')]
    doc['buffers'][0]['byteLength'] = len(binary)
    doc['samplers'] = [dict(wrapS=33071, wrapT=33071)]
    doc['textures'] = [dict(source=0, sampler=0)]
    doc['materials'] = [
        dict(name='Concrete', pbrMetallicRoughness=dict(baseColorFactor=[.73, .70, .64, 1], metallicFactor=0)),
        dict(name='Aerial roof', pbrMetallicRoughness=dict(baseColorTexture=dict(index=0), metallicFactor=0))]
    return doc, bytes(binary), dict(**frame, image_crs=f'EPSG:{epsg}', building_count=len(doc['nodes']))
