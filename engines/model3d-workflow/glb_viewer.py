"""Package the engine's pinned Three.js modules and a staged GLB for file:// viewing."""
import base64
from html import escape
import json
from pathlib import Path

from glb_validation import validate_glb


OFFLINE_PREVIEW_POLICY = "offline_model3d/v1"
OFFLINE_PREVIEW_MARKER = f'<meta name="addp-preview-policy" content="{OFFLINE_PREVIEW_POLICY}">'

ROOT = Path(__file__).resolve().parent
THREE = ROOT / "node_modules/three"
TEMPLATE = ROOT / "viewer.html"
MODULES = {
    "three": "build/three.module.min.js",
    "OrbitControls": "examples/jsm/controls/OrbitControls.js",
    "GLTFLoader": "examples/jsm/loaders/GLTFLoader.js",
    "BufferGeometryUtils": "examples/jsm/utils/BufferGeometryUtils.js",
}


def available() -> bool:
    return TEMPLATE.is_file() and all((THREE / path).is_file() for path in (*MODULES.values(), "LICENSE"))


def import_map() -> str:
    imports = {}
    for name, path in MODULES.items():
        source = (THREE / path).read_bytes()
        if name == "GLTFLoader":
            # A data: module has no base URL for the loader's relative import.
            relative = b"'../utils/BufferGeometryUtils.js'"
            if source.count(relative) != 1:
                raise ValueError("unexpected Three.js GLTFLoader imports")
            source = source.replace(relative, b"'BufferGeometryUtils'")
        imports[name] = "data:text/javascript;base64," + base64.b64encode(source).decode("ascii")
    return json.dumps({"imports": imports})


def write_viewer(model: Path, output: Path, options: dict) -> dict:
    if not isinstance(options, dict) or options.keys() - {"viewer_title"}:
        raise ValueError("invalid viewer options")
    title = options.get("viewer_title", "")
    if not isinstance(title, str) or len(title) > 120 or "\0" in title:
        raise ValueError("viewer_title must be a string of up to 120 characters")
    doc = validate_glb(model, basic_static=True)
    if set(doc.get("extensionsUsed", [])) - {"KHR_materials_clearcoat", "KHR_materials_unlit", "KHR_texture_transform"}:
        raise ValueError("unsupported offline GLB extension")
    if set(doc.get("extensionsRequired", [])) - set(doc.get("extensionsUsed", [])):
        raise ValueError("undeclared required GLB extension")
    if any("targets" in p for mesh in doc["meshes"] for p in mesh["primitives"]):
        raise ValueError("morph targets are outside static GLB support")

    html = TEMPLATE.read_text(encoding="utf-8")
    header, footer = html.split("{{MODEL}}")
    header = header.replace("{{IMPORTS}}", import_map()).replace("{{LICENSE}}", (THREE / "LICENSE").read_text(encoding="utf-8"))
    header = header.replace("{{PREVIEW_POLICY}}", OFFLINE_PREVIEW_MARKER)
    header = header.replace("{{TITLE}}", escape(title.strip() or "ADDP · Model3D"))
    with output.open("xb") as stream, model.open("rb") as source:
        stream.write(header.encode())
        # Keep only one chunk in memory. Non-final chunks must end on a base64 boundary.
        while chunk := source.read(3 * 1024 * 1024):
            stream.write(base64.b64encode(chunk))
        stream.write(footer.encode())
    return {
        "model_bytes": model.stat().st_size,
        "mesh_count": len(doc["meshes"]),
        "image_count": len(doc.get("images", [])),
        "preview_policy": OFFLINE_PREVIEW_POLICY,
    }
