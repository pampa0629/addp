import base64
import json

import pytest

import glb_viewer
from addp_common.workflow_access import WorkflowAccessError, WorkflowTargetExistsError
from operators import ConverterError, invoke_operator
from .glb_fixture import glb_bytes, triangle_doc
from .test_operators import file_plan


@pytest.fixture
def inputs(tmp_path):
    source = tmp_path / "private-scene.glb"
    target = tmp_path / "offline.html"
    source.write_bytes(glb_bytes(*triangle_doc("PNG")))
    return source, target, {"access_plan": file_plan(source, target, "glb", "html")}


def test_packages_model_and_dependencies_without_interpolating_untrusted_data(inputs, tmp_path, monkeypatch):
    # The Python gate runs without Node. Exercise the actual packaging with tiny module fixtures.
    modules = tmp_path / "three"
    monkeypatch.setattr(glb_viewer, "THREE", modules)
    for name, relative in glb_viewer.MODULES.items():
        path = modules / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("import '../utils/BufferGeometryUtils.js';" if name == "GLTFLoader" else name)
    assert not glb_viewer.available()
    (modules / "LICENSE").write_text("Three.js test license")
    assert glb_viewer.available()
    source, target, params = inputs
    doc, binary = triangle_doc("PNG")
    doc["nodes"][0]["name"] = "</script><script>document.title='bad'</script>"
    source.write_bytes(glb_bytes(doc, binary))
    original = source.read_bytes()
    params["options"] = {"viewer_title": "</title><script>bad()</script>"}
    result = invoke_operator("glb_to_html", params)
    assert result["conversion"] == {
        "mesh_count": 1,
        "image_count": 1,
        "model_bytes": len(original),
        "preview_policy": glb_viewer.OFFLINE_PREVIEW_POLICY,
    }
    assert result["size_bytes"] == target.stat().st_size
    assert result["publish"]["content_type"] == "text/html"
    text = target.read_text()
    assert "<title>&lt;/title&gt;&lt;script&gt;bad()&lt;/script&gt;</title>" in text
    assert "Three.js test license" in text
    assert doc["nodes"][0]["name"] not in text and str(tmp_path) not in text and source.name not in text
    assert "connect-src blob:" in text
    assert glb_viewer.OFFLINE_PREVIEW_MARKER in text
    imports = json.loads(text.split('<script type="importmap">')[1].split("</script>")[0])["imports"]
    assert set(imports) == {"three", "GLTFLoader", "OrbitControls", "BufferGeometryUtils"}
    assert all(uri.startswith("data:text/javascript;base64,") for uri in imports.values())
    assert base64.b64decode(imports["GLTFLoader"].split(",")[1]) == b"import 'BufferGeometryUtils';"
    encoded = text.split('id="model">')[1].split("</script>")[0]
    assert base64.b64decode(encoded, validate=True) == original == source.read_bytes()
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("glb_to_html", params)
    assert target.read_text() == text


@pytest.mark.parametrize("field,value", [
    ("source.format", "gltf"), ("target.format", "glb"), ("target.write_mode", "replace"),
    ("target.name", "other.html"), ("target.name", "viewer.htm"),
])
def test_invalid_access_does_not_publish(inputs, field, value):
    source, target, params = inputs
    part, key = field.split(".")
    params["access_plan"][part][key] = value
    with pytest.raises((ConverterError, WorkflowAccessError)):
        invoke_operator("glb_to_html", params)
    assert not target.exists()


@pytest.mark.parametrize("case", ["external", "draco", "truncated", "animated", "bad_title", "extra", "oversize"])
def test_unsupported_model_and_options_do_not_publish(inputs, case):
    source, target, params = inputs
    doc, binary = triangle_doc("PNG")
    if case == "external":
        doc["images"][0]["uri"] = "https://example.invalid/image.png"
    if case == "draco":
        doc["extensionsUsed"] = ["KHR_draco_mesh_compression"]
    if case == "animated":
        doc["animations"] = [{}]
    if case == "bad_title":
        params["options"] = {"viewer_title": "a" * 121}
    if case == "extra":
        params["options"] = {"script": "script.js"}
    source.write_bytes(glb_bytes(doc, binary) if case != "truncated" else b"glTF")
    if case == "oversize":
        with source.open("ab") as stream:
            stream.truncate(64 * 1024 * 1024 + 1)
    with pytest.raises((ValueError, WorkflowAccessError)):
        invoke_operator("glb_to_html", params)
    assert not target.exists()
