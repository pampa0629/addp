"""Place built-in textured vehicles on georeferenced detection boxes."""
import math
from collections import Counter
from pathlib import Path

from glb_validation import read_glb
from scene_polygons import read_polygons

LIBRARY = Path(__file__).with_name("assets") / "vehicles.glb"
PAINTS = {
    "white": ("pearl", "frost", "linen", "platinum"),
    "silver": ("platinum", "titanium", "graphite"),
    "dark": ("midnight", "carbon", "graphite", "wine"),
    "green": ("spruce",),
}
DEFAULT_PAINTS = ("pearl", "platinum", "ocean", "titanium", "wine", "graphite", "copper", "frost")


def _box(feature, shape, index):
    props = feature.get("properties")
    if not isinstance(props, dict):
        raise ValueError(f"Expected a vehicle label at feature {index}")
    label = props.get("label")
    if label not in ("small-vehicle", "large-vehicle"):
        # Common detector exports use numeric class ids and keep the readable
        # class in `name`. Normalize those two classes without weakening the
        # public output contract or guessing arbitrary classes.
        readable = props.get("name")
        if readable in ("大型车辆", "large vehicle", "large-vehicle"):
            label = "large-vehicle"
        elif readable in ("小型车辆", "small vehicle", "small-vehicle"):
            label = "small-vehicle"
        else:
            raise ValueError(f"Expected a vehicle label at feature {index}")
        props = dict(props, label=label)
    score = props.get("score")
    if type(score) not in (int, float) or not 0 <= score <= 1:
        raise ValueError(f"Invalid detection score at feature {index}")
    polygon = shape.geoms[0]
    if (feature["geometry"]["type"] != "Polygon" or polygon.interiors
            or len(polygon.exterior.coords) != 5 or len(polygon.convex_hull.exterior.coords) != 5):
        raise ValueError(f"Expected four convex vehicle corners at feature {index}")

    # The image angle is in pixel space. Measure the projected footprint instead.
    rect = polygon.minimum_rotated_rectangle
    a, b, c = list(rect.exterior.coords)[:3]
    length, width = math.dist(a, b), math.dist(b, c)
    if width > length:
        a, b, length, width = b, c, width, length
    if width <= 0 or length == width:
        raise ValueError(f"Expected a long vehicle axis at feature {index}")
    yaw = math.atan2(b[1] - a[1], b[0] - a[0]) % math.pi
    return props, rect.centroid, length, width, yaw


def _style(label, length, width):
    if label == "large-vehicle":
        return "coach" if length >= 8 else "shuttle"
    if length >= 5.6:
        return "estate"
    if width >= 2.2:
        return "utility"
    return "sport" if length < 4.7 else "saloon"


def build_scene(path: Path, options: dict):
    if not isinstance(options, dict) or options.keys() - {"vehicle_style"}:
        raise ValueError("Invalid vehicle options")
    requested = options.get("vehicle_style", "auto")
    features, frame, local, _ = read_polygons(path)
    doc, chunks = read_glb(LIBRARY)
    templates = {mesh["name"]: mesh for mesh in doc["meshes"]}
    if not isinstance(requested, str) or (requested != "auto" and requested not in templates):
        raise ValueError("Unknown vehicle style")
    materials = {mat["name"]: i for i, mat in enumerate(doc["materials"])}
    frame.update(heading_known=False, appearance="illustrative", vehicle_style=requested)
    scene = dict(nodes=[], extras=frame)
    doc.update(scenes=[scene], nodes=[], meshes=[])
    variants = {}
    counts = Counter()
    for i, (feature, shape) in enumerate(zip(features, local)):
        props, center, length, width, yaw = _box(feature, shape, i)
        style = _style(props["label"], length, width) if requested == "auto" else requested
        template = templates[style]
        color = props.get("color")
        palette = PAINTS.get(color, DEFAULT_PAINTS) if isinstance(color, str) else DEFAULT_PAINTS
        # Vary paint by location, independent of input order.
        paint = palette[(round((center.x + frame["origin_m"][0]) * 10)
                         + 31 * round((center.y + frame["origin_m"][1]) * 10)) % len(palette)]
        if (style, paint) not in variants:
            # Material variants share the same geometry accessors and embedded textures.
            primitives = [dict(p, material=materials[paint]) if p["material"] == materials["pearl"] else p
                          for p in template["primitives"]]
            variants[style, paint] = len(doc["meshes"])
            doc["meshes"].append(dict(name=f"{style}-{paint}", primitives=primitives))

        model_length, model_width = template["extras"]["footprint_m"]
        # Keep proportions even for noisy or oversized boxes. Allow room for mirrors.
        scale = min(1.1, length / model_length, width / model_width)
        meta = dict(feature_index=i, label=props["label"], score=props["score"],
                    length_m=length, width_m=width, axis_deg=math.degrees(yaw),
                    heading_known=False, visual_style=style, visual_paint=paint)
        source_id = props.get("id", feature.get("id"))
        if type(source_id) in (str, int):
            meta["id"] = source_id
        scene["nodes"].append(i)
        doc["nodes"].append(dict(name=f"Vehicle-{i+1}", mesh=variants[style, paint],
                                 translation=[center.x, 0, -center.y], scale=[scale] * 3,
                                 rotation=[0, math.sin(yaw / 2), 0, math.cos(yaw / 2)], extras=meta))
        counts[style] += 1
    facts = dict(**frame, vehicle_count=len(features), style_counts=dict(counts))
    return doc, chunks[1][1], facts
