"""Offline, illustrative façade materials for ADDP building solids."""
import io

import numpy as np
from PIL import Image, ImageDraw

from building_texture import append_view, building_arrays, read_buildings

# Four rows and columns of variations per repeat, with whole bays at wall corners.
TILES = 4


def _atlas(style):
    unit = 192
    office = style == 'office'
    size = TILES * unit
    image = Image.new('RGB', (size, size), '#a5b6ba' if office else '#d5c9b7')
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
    data = io.BytesIO()
    image.resize((1024, 1024), Image.Resampling.LANCZOS).save(data, format='PNG')
    return data.getvalue()


def _settings(options):
    if not isinstance(options, dict) or options.keys() - {'facade_style', 'floor_height_m', 'bay_width_m'}:
        raise ValueError('Invalid facade options')
    style = options.get('facade_style', 'residential')
    floor, bay = options.get('floor_height_m', 3.2), options.get('bay_width_m', 3.)
    if (style not in ('residential', 'office') or
            not all(type(v) in (float, int) and 1 <= v <= 12 for v in (floor, bay))):
        raise ValueError('Expected residential or office and layout dimensions within 1–12 m')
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

    material = len(doc.setdefault('materials', []))
    total = 0
    for i, mesh in enumerate(doc['meshes']):
        p, idx = 2*i, 2*i+1
        primitives = mesh['primitives']
        vertices, faces = building_arrays(doc, binary, p, idx)
        caps, walls, uv, levels = _walls(vertices, faces, floor, bay)
        if not len(walls):
            continue
        # Split shared corners into independent wall vertices for clean UV seams.
        # Do not touch the roof index range in the same bufferView.
        start = views[idx]['byteOffset']
        binary[start:start + caps.nbytes] = caps.tobytes()
        accessors[idx].update(count=caps.size, min=[int(caps.min())], max=[int(caps.max())])
        primitives.append(dict(material=material, attributes=dict(
            POSITION=attribute(walls.reshape(-1, 3), 'VEC3'),
            TEXCOORD_0=attribute(uv.reshape(-1, 2), 'VEC2'))))
        doc['nodes'][i].setdefault('extras', {})['facade_rows'] = levels
        total += len(walls)
    if not total:
        raise ValueError('No walls wide enough for a facade bay')
    images = doc.setdefault('images', [])
    images.append(dict(bufferView=append_view(doc, binary, _atlas(style)), mimeType='image/png'))
    textures = doc.setdefault('textures', [])
    textures.append(dict(source=len(images)-1))
    doc['materials'].append(dict(name='Illustrative facade', pbrMetallicRoughness=dict(
        baseColorTexture=dict(index=len(textures)-1), metallicFactor=0, roughnessFactor=.85)))
    doc['buffers'][0]['byteLength'] = len(binary)
    frame['facade'] = dict(source='procedural', style=style, floor_height_m=floor, bay_width_m=bay)
    return doc, bytes(binary), dict(**frame, building_count=count, facade_walls=total)
