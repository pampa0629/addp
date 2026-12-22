"""Build a shared textured terrain and fit ADDP layer geometry to its actual triangles."""
import hashlib
import json
import math

import numpy as np
from PIL import Image
import shapely as sh

from aerial_model import textured_surface
from building_texture import _building_frame, geotiff_reference
from scene_compose import GROUND_CLEARANCE_M, _indexed_faces, _positions, _read, _road_tops


def _surface_data(path, *, flat=False):
    doc, binary, frame = _read(path)
    generator = "aerial_model" if flat else "terrain_model"
    if (doc["asset"].get("generator") != "ADDP Model3D " + generator
            or frame.get("layers") != ["Aerial"] or frame.get("layer") != "Aerial"
            or doc["nodes"] != [dict(name="Aerial", mesh=0)] or doc["scenes"][0]["nodes"] != [0]
            or doc["meshes"] != [dict(primitives=[dict(attributes=dict(POSITION=0, TEXCOORD_0=1), material=0)])]
            or len(doc["accessors"]) != 2 or len(doc["bufferViews"]) != 3
            or doc.get("images") != [dict(bufferView=2, mimeType="image/jpeg")]):
        raise ValueError(f"Expected standalone {generator} output")
    xyz = _positions(doc, binary, doc["meshes"][0]["primitives"][0])
    for i, width in enumerate((3, 2)):
        acc, view = doc["accessors"][i], doc["bufferViews"][i]
        if (acc["bufferView"] != i or acc.get("byteOffset", 0) or "byteStride" in view
                or acc["componentType"] != 5126 or acc["type"] != f"VEC{width}"
                or view["byteLength"] != len(xyz) * width * 4):
            raise ValueError("Expected packed terrain data")
    uv = np.frombuffer(binary, "<f4", len(xyz)*2, doc["bufferViews"][1]["byteOffset"]).reshape(-1, 2)
    image = doc["bufferViews"][2]
    start = image["byteOffset"]
    if flat:
        if "datum_offset_m" in frame or "terrain_id" in frame or xyz[:, 1].any():
            raise ValueError("Expected a flat aerial model")
    elif "datum_offset_m" not in frame or frame.get("terrain_id") != _identity(frame, xyz):
        raise ValueError("Terrain geometry does not match its identifier")
    return frame, xyz, uv, binary[start:start + image["byteLength"]]


def _identity(frame, xyz):
    # Identify the metric surface, independent of the photo and GLB serialization.
    ref = [frame["crs"], frame["origin_m"], frame["datum_offset_m"]]
    digest = hashlib.sha256(json.dumps(ref).encode())
    digest.update(xyz)
    return digest.hexdigest()


def _subdivide(xyz, uv):
    # aerial_model emits NW, SW, NE, NE, SW, SE for each cell. Reuse shared
    # endpoints so adjacent cells meet exactly, including on geographic imagery.
    cells = np.column_stack((xyz[:, ::2], uv)).astype(float).reshape(-1, 6, 4)
    nw, sw, ne, ne2, sw2, se = cells.transpose(1, 0, 2)
    if not np.array_equal(ne, ne2) or not np.array_equal(sw, sw2):
        raise ValueError("Expected paired aerial triangles")
    nx = max(1, math.ceil(np.linalg.norm((ne - nw)[:, :2], axis=1).max() / 2.5))
    ny = max(1, math.ceil(np.linalg.norm((sw - nw)[:, :2], axis=1).max() / 2.5))
    if nx * ny * len(cells) > 100_000:
        raise ValueError("Terrain exceeds 200000 triangles; use a smaller area")
    u, v = np.meshgrid(np.linspace(0, 1, nx + 1), np.linspace(0, 1, ny + 1))
    weights = np.stack(((1-u)*(1-v), (1-u)*v, u*(1-v), u*v), axis=-1).reshape(-1, 4)
    nodes = (weights @ cells[:, [0, 1, 2, 5]]).reshape(-1, 4)
    ids = np.arange(len(nodes)).reshape(-1, ny+1, nx+1)[:, :-1, :-1].reshape(-1, 1)
    return nodes, (ids + [0, nx+1, 1, 1, nx+1, nx+2]).ravel()


def _elevations(path, frame, x, z):
    with Image.open(path, formats=["TIFF"]) as image:
        tags = image.tag_v2
        epsg, scale, tie = geotiff_reference(tags)
        if (frame["crs"] != f"EPSG:{epsg}" or image.mode not in ("F", "I", "I;16", "I;16B")
                or image.width * image.height > 16_777_216 or tags.get(274, 1) != 1
                or 34264 in tags or 42112 in tags or tags.get(262) != 1):
            raise ValueError("Expected a north-up single-band metric DTM in the aerial UTM projection")
        elevations = np.asarray(image, dtype="<f4")
        nodata = np.float32(tags.get(42113, np.nan))
        # Raster coordinates refer to pixel edges. Clamp interpolation at the
        # outer half-pixel only after checking coverage of the actual vertex.
        col = (frame["origin_m"][0] + x - tie[3]) / scale[0] + tie[0]
        row = (tie[4] - frame["origin_m"][1] + z) / scale[1] + tie[1]
        if (col.min() < -1e-4 or row.min() < -1e-4 or col.max() > image.width + 1e-4
                or row.max() > image.height + 1e-4):
            raise ValueError("DTM does not cover the aerial model")

        def sample(i, j):
            a = np.clip(col - .5 + i, 0, image.width - 1)
            b = np.clip(row - .5 + j, 0, image.height - 1)
            left, top = a.astype(int), b.astype(int)
            u, v = a - left, b - top
            result = np.zeros_like(a)
            for ix, wx in [(left, 1-u), (np.ceil(a).astype(int), u)]:
                for iy, wy in [(top, 1-v), (np.ceil(b).astype(int), v)]:
                    h = elevations[iy, ix]
                    if not np.isfinite(h).all() or (h == nodata).any():
                        raise ValueError("Missing DTM elevation")
                    result += h * wx * wy
            return result

        # Smooth sub-metre samples before decimation, without expanding the
        # support beyond one metre in either axis.
        rx, ry = (min(2, int(1 / s)) for s in scale[:2])
        return sum(sample(i, j) for i in range(-rx, rx+1) for j in range(-ry, ry+1)) / ((2*rx+1)*(2*ry+1))


def build_scene(model, dtm):
    frame, xyz, uv, jpeg = _surface_data(model, flat=True)
    nodes, ids = _subdivide(xyz, uv)
    x, z = nodes[:, :2].T
    heights = _elevations(dtm, frame, x, z)
    datum = float(np.median(heights))
    points = np.column_stack((x, heights - datum, z))[ids].astype("<f4")
    a, b, c = points.reshape(-1, 3, 3).transpose(1, 0, 2)
    if not np.isfinite(points).all() or (np.cross(b-a, c-a)[:, 1] <= 0).any():
        raise ValueError("Invalid terrain triangles")
    frame.update(datum_offset_m=datum)
    frame["terrain_id"] = _identity(frame, points)
    doc, binary = textured_surface(frame, points, nodes[ids, 2:].astype("<f4"), jpeg, "terrain_model")
    return doc, binary, dict(**frame, triangle_count=len(ids)//3,
                             min_m=float(heights.min()), max_m=float(heights.max()))


class _Terrain:
    def __init__(self, path, source):
        self.frame, xyz, uv, self.jpeg = _surface_data(path)
        if source["crs"] != self.frame["crs"] or "datum_offset_m" in source or "layers" in source:
            raise ValueError("Expected an unplaced layer in the same UTM projection")
        self.delta = (np.subtract(source["origin_m"], self.frame["origin_m"]) * [1, -1])
        self.points = xyz.astype(float).reshape(-1, 3, 3)
        self.xz = self.points[:, :, ::2]
        self.triangles = sh.polygons(self.xz)
        self.uv = uv.reshape(-1, 3, 2)
        self.index = sh.STRtree(self.triangles)
        self.datum = self.frame["datum_offset_m"]
        source.update(terrain_id=self.frame["terrain_id"], datum_offset_m=self.datum)

    def weights(self, xz, face):
        a, b, c = self.xz[face].transpose(1, 0, 2)
        uv = np.linalg.solve(np.stack([b-a, c-a], axis=2), (xz-a)[:, :, None])[:, :, 0]
        return np.column_stack([1-uv.sum(axis=1), uv])

    def heights(self, xz):
        i, j = self.index.query(sh.points(xz + self.delta), predicate="intersects")
        faces = np.full(len(xz), -1, dtype=int)
        faces[i] = j
        if (faces < 0).any():
            raise ValueError("Layer outside terrain coverage")
        return (self.weights(xz + self.delta, faces) * self.points[faces, :, 1]).sum(axis=1)


def _layer(model, operator, layer):
    doc, binary, frame = _read(model)
    if (doc["asset"].get("generator") != "ADDP Model3D " + operator or frame.get("layer") != layer
            or len(doc["meshes"]) != len(doc["nodes"])
            or doc["scenes"][0]["nodes"] != list(range(len(doc["nodes"])))
            or any(n.keys() - {"name", "extras", "mesh"} or n.get("mesh") != i
                   for i, n in enumerate(doc["nodes"]))):
        raise ValueError(f"Expected standalone {operator} output")
    return doc, binary, frame


def ground_trees(model, terrain):
    doc, binary, frame = _layer(model, "tree_model", "TreeCandidates")
    surface = _Terrain(terrain, frame)
    for node in doc["nodes"]:
        part = doc["meshes"][node["mesh"]]["primitives"][0]
        points = _positions(doc, binary, part)
        roots = points[points[:, 1] == 0, ::2]
        if not len(roots):
            raise ValueError("Missing tree base")
        node["translation"] = [0, float(surface.heights(roots).min() - .08), 0]
    return doc, binary, dict(**frame, tree_count=len(doc["nodes"]))


def ground_buildings(model, terrain):
    doc, data, frame = _read(model)
    _building_frame(doc, textured=True)
    if "height_mode" not in frame:
        raise ValueError("Expected an ADDP building layer")
    surface = _Terrain(terrain, frame)
    binary = bytearray(data)
    used = set()
    review = []
    for node, mesh in zip(doc["nodes"], doc["meshes"]):
        parts = mesh["primitives"]
        base = _positions(doc, binary, parts[0])
        faces = _indexed_faces(doc, binary, parts[0])
        floor = faces[(base[faces, 1] == 0).all(axis=1)]
        if not len(floor):
            raise ValueError("Missing building floor")
        boundary = sh.union_all(sh.polygons(base[floor, ::2])).boundary
        if not 0 < boundary.length <= 100_000:
            raise ValueError("Invalid building perimeter")
        edge = sh.get_coordinates(sh.segmentize(boundary, .25))
        ground = surface.heights(edge)
        meta = node["extras"]
        ref = meta.get("terrain_m", float(np.median(ground) + surface.datum))
        if type(ref) not in (int, float) or not math.isfinite(ref):
            raise ValueError("Invalid roof ground reference")
        level = ref - surface.datum
        foundation = min(float(ground.min()) - .18, level - .05)
        for index in sorted({p["attributes"]["POSITION"] for p in parts}):
            acc = doc["accessors"][index]
            if acc["bufferView"] in used:
                raise ValueError("Shared building positions")
            used.add(acc["bufferView"])
            points = _positions(doc, binary, dict(attributes=dict(POSITION=index)))
            h = points[:, 1].astype(float)
            if h.min() != 0 or h.max() <= 0:
                raise ValueError("Expected an unplaced building")
            points[:, 1] = np.where(h == 0, foundation, h + level)
            acc.update(min=points.min(0).tolist(), max=points.max(0).tolist())
        meta.update(terrain_m=ref, foundation_m=foundation + surface.datum,
                    ground_range_m=float(np.ptp(ground)))
        # Compare the lowest roof vertex with the highest sampled ground.
        if len(parts) > 1:
            roof_min = float(base[_indexed_faces(doc, binary, parts[1]), 1].min())
        else:
            roof_min = float(base[:, 1].max())
        if roof_min <= ground.max():
            review.append(node["name"])
    return doc, bytes(binary), dict(**frame, building_count=len(doc["nodes"]), review=review)


def drape_roads(model, terrain):
    doc, binary, source = _layer(model, "road_model", "Roads")
    surface = _Terrain(terrain, source)
    tops = _road_tops(doc, binary, dict(children=doc["scenes"][0]["nodes"]))
    roads = sh.union_all(sh.polygons(tops[:, :, ::2] + surface.delta))
    # Clip each visible fragment to one terrain face. Interpolate the same
    # triangle's UV and height, keeping roads continuous over changes of slope.
    hits = surface.index.query(roads, predicate="intersects")
    parts, owner = sh.get_parts(sh.intersection(surface.triangles[hits], roads), return_index=True)
    pieces, parent = sh.get_parts(sh.constrained_delaunay_triangles(parts), return_index=True)
    keep = sh.area(pieces) > .0001
    if not keep.any() or keep.sum() > 200_000:
        raise ValueError("Expected 1 to 200000 visible road triangles")
    face = hits[owner[parent[keep]]].repeat(3)
    pieces = sh.orient_polygons(pieces[keep], exterior_cw=True)
    xz = sh.get_coordinates(pieces).reshape(-1, 4, 2)[:, :3].reshape(-1, 2)
    weights = surface.weights(xz, face)
    height = (weights * surface.points[face, :, 1]).sum(axis=1)
    uv = (weights[:, :, None] * surface.uv[face]).sum(axis=1).clip(0, 1)
    points = np.column_stack([xz[:, 0], height + GROUND_CLEARANCE_M, xz[:, 1]]).astype("<f4").reshape(-1, 3, 3)
    a, b, c = points.transpose(1, 0, 2)
    valid = np.cross(b-a, c-a)[:, 1] > 1e-7
    if not valid.any():
        raise ValueError("Collapsed road triangles")
    frame = dict(surface.frame, layer="Roads", offset_m=GROUND_CLEARANCE_M)
    del frame["layers"]
    doc, binary = textured_surface(frame, points[valid].reshape(-1, 3),
                                   uv[valid.repeat(3)].astype("<f4"), surface.jpeg, "road_drape")
    doc["materials"][0]["pbrMetallicRoughness"]["baseColorFactor"] = [.67, .76, .83, 1.]
    return doc, binary, dict(**frame, triangle_count=int(valid.sum()),
                             clipped_area_m2=max(0., float(roads.area - sh.area(pieces).sum())))
