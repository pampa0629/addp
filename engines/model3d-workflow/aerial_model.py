"""Create a georeferenced flat RGB ground mesh with matching texture coordinates."""
import io
from pathlib import Path

import numpy as np
from PIL import Image
from pyproj import Transformer
import shapely

import building_texture
import scene_polygons


MAX_BYTES = 192 * 1024 * 1024


def build_scene(path: Path):
    with Image.open(path, formats=["TIFF"]) as image:
        epsg, scale, tie = building_texture.image_reference(image, max_pixels=64 * 1024 * 1024)
        # Project the same pixel positions used for UV. A regular subdivision
        # also follows projection curvature on larger geographic rasters.
        left = tie[3] - tie[0] * scale[0]
        top = tie[4] + tie[1] * scale[1]
        width, height = image.width * scale[0], image.height * scale[1]
        bounds = shapely.box(left, top - height, left + width, top)
        utm, origin, local, _ = scene_polygons._project([bounds], epsg)
        if not local[0].area:
            raise ValueError("Collapsed aerial extent")
        nx, ny = np.ceil(np.ptp(shapely.get_coordinates(local), axis=0) / 400).astype(int).clip(min=1)
        u, v = np.meshgrid(np.linspace(0, 1, nx + 1), np.linspace(0, 1, ny + 1))
        x, y = Transformer.from_crs(epsg, utm, always_xy=True).transform(
            left + u * width, top - v * height, errcheck=True)
        nw = np.arange(u.size).reshape(u.shape)[:-1, :-1].reshape(-1, 1)
        ids = (nw + [0, nx+1, 1, 1, nx+1, nx+2]).ravel()
        positions = np.stack((x-origin[0], np.zeros_like(x), origin[1]-y), axis=-1).reshape(-1, 3)[ids].astype('<f4')
        uv = np.column_stack((u.ravel(), v.ravel()))[ids].astype('<f4')
        a, b, c = positions.reshape(-1, 3, 3).transpose(1, 0, 2)
        if not np.isfinite(positions).all() or (np.cross(b-a, c-a)[:, 1] <= 0).any():
            raise ValueError("Invalid aerial triangles")
        image.thumbnail((4096, 4096), Image.Resampling.LANCZOS)
        texture = io.BytesIO()
        image.save(texture, "JPEG", quality=92, subsampling=0)
    frame = dict(layer="Aerial", layers=["Aerial"], crs=f"EPSG:{utm}", origin_m=origin.tolist(), axes="east,up,south")
    doc, binary = textured_surface(frame, positions, uv, texture.getvalue(), "aerial_model")
    return doc, binary, dict(**frame, image_crs=f"EPSG:{epsg}", triangle_count=len(ids)//3)


def textured_surface(frame, positions, uv, jpeg, operator):
    doc = dict(asset=dict(version="2.0", generator=f"ADDP Model3D {operator}"), scene=0,
               scenes=[dict(nodes=[0], extras=frame)], nodes=[dict(name=frame["layer"], mesh=0)],
               meshes=[dict(primitives=[dict(attributes=dict(POSITION=0, TEXCOORD_0=1), material=0)])],
               materials=[dict(pbrMetallicRoughness=dict(baseColorTexture=dict(index=0), metallicFactor=0))],
               textures=[dict(source=0, sampler=0)], samplers=[dict(wrapS=33071, wrapT=33071)],
               images=[dict(bufferView=2, mimeType="image/jpeg")], bufferViews=[], accessors=[])
    for idx, array in enumerate((positions, uv)):
        doc["accessors"].append(dict(bufferView=idx, componentType=5126, count=len(array),
                                     type="VEC3" if idx == 0 else "VEC2",
                                     min=array.min(0).tolist(), max=array.max(0).tolist()))
    binary = bytearray()
    for chunk in (positions.tobytes(), uv.tobytes(), jpeg):
        doc["bufferViews"].append(dict(buffer=0, byteOffset=len(binary), byteLength=len(chunk)))
        binary.extend(chunk)
    binary.extend(b'\0' * (-len(binary) % 4))
    doc["buffers"] = [dict(byteLength=len(binary))]
    return doc, bytes(binary)
