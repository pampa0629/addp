import json
import struct
import sys
from pathlib import Path

import pytest


for parent in Path(__file__).resolve().parents:
    contract_path = parent / "docs" / "workflow_operator_contract.py"
    if contract_path.exists():
        sys.path.insert(0, str(contract_path.parent))
        break

from .glb_fixture import glb_bytes as _glb_bytes, triangle_doc

import operators
from operators import CommandResult, ConverterError, converter_dependencies, invoke_operator, list_operators
from workflow_operator_contract import assert_operator_metadata_contract


def test_converter_environment_excludes_machine_credentials(tmp_path, monkeypatch):
    monkeypatch.setenv("MODEL3D_WORKFLOW_SERVICE_CLIENT_SECRET", "marker")
    monkeypatch.setenv("Future_Service_Client_Secret", "marker")
    monkeypatch.setenv("ADDP_TEST_NATIVE_PATH", str(tmp_path))
    command = [sys.executable, "-I", "-S", "-c",
               "import os; assert not any(k.upper().endswith('_SERVICE_CLIENT_SECRET') for k in os.environ); "
               "print(os.environ['ADDP_TEST_NATIVE_PATH'])"]
    result = operators.run_command(command, 10)
    assert result.returncode == 0 and result.stdout.strip() == str(tmp_path)


def file_plan(source: Path, target: Path, source_format: str, target_format: str):
    return {
        "schema_version": "addp.workflow.access-plan/v1",
        "source": {
            "kind": "file",
            "format": source_format,
            "access": {"method": "mounted_path", "path": str(source)},
        },
        "target": {
            "kind": "file",
            "format": target_format,
            "name": target.name,
            "write_mode": "create",
            "access": {"method": "mounted_path", "path": str(target)},
        },
    }


def directory_plan(source: Path, target: Path, source_format: str, target_format: str, *, entrypoint=""):
    source_part = {
        "kind": "directory",
        "format": source_format,
        "access": {"method": "mounted_path", "path": str(source)},
    }
    if entrypoint:
        source_part["entrypoint"] = entrypoint
    return {
        "schema_version": "addp.workflow.access-plan/v1",
        "source": source_part,
        "target": {
            "kind": "directory" if target_format == "3dtiles" else "file",
            "format": target_format,
            "name": target.name,
            "write_mode": "create",
            "access": {"method": "mounted_path", "path": str(target)},
        },
    }


def test_model_entrypoint_keeps_exact_name_instead_of_trimming_to_another_file(tmp_path):
    source = tmp_path / "inputs"
    source.mkdir()
    exact = source / " 模型.3ds "
    exact.write_bytes(b"exact model")
    (source / "模型.3ds").write_bytes(b"different model")
    plan = directory_plan(source, tmp_path / "output.glb", "3ds", "glb", entrypoint=exact.name)
    selected = operators._stage_model_source(plan, tmp_path / "work")
    assert selected == exact.resolve()
    assert selected.read_bytes() == b"exact model"


def test_scene_plan_rejects_user_overwrite_until_provider_grant_is_integrated(tmp_path):
    source = tmp_path / "source.geojson"
    target = tmp_path / "scene.glb"
    source.write_text("{}", encoding="utf-8")
    plan = file_plan(source, target, "geojson", "glb")
    plan["target"]["requested_write_mode"] = "overwrite"
    plan["target"]["write_mode"] = "replace"
    with pytest.raises(ConverterError) as failure:
        operators._scene_plan({"access_plan": plan}, "geojson", "glb")
    assert failure.value.error_code == "INVALID_PARAMS"


@pytest.mark.parametrize("entrypoint", [None, "", 7, ["model.3ds"]])
def test_model_directory_entrypoint_requires_an_explicit_string(tmp_path, entrypoint):
    source = tmp_path / "inputs"
    source.mkdir()
    plan = directory_plan(source, tmp_path / "output.glb", "3ds", "glb")
    plan["source"]["entrypoint"] = entrypoint
    with pytest.raises(ConverterError) as failure:
        operators._stage_model_source(plan, tmp_path / "work")
    assert failure.value.error_code == "INVALID_PARAMS"


def _glb_json(data: bytes) -> dict:
    length, kind = struct.unpack_from("<I4s", data, 12)
    assert kind == b"JSON"
    return json.loads(data[20:20 + length].decode("utf-8").rstrip(" \x00"))


def test_operator_metadata_contract_and_modes():
    ops = list_operators()
    assert [operator["name"] for operator in ops] == [
        "osgb_to_glb", "gltf_to_glb", "fbx_to_glb", "obj_to_glb", "stl_to_glb", "ifc_to_glb",
        "dae_to_glb", "3ds_to_glb", "skp_to_glb", "max_to_glb", "osgb_scene_to_3dtiles", "gaussian_splat_to_ksplat", "building_extrude", "building_texture", "building_facade", "building_roof_reconstruct", "terrain_model", "building_ground", "road_drape", "tree_ground", "aerial_model", "photogrammetry_reconstruct", "tree_model", "road_model", "vehicle_model", "scene_compose", "glb_to_html",
        "gim_inventory", "gim_probe", "gim_inspect",
    ]
    assert_operator_metadata_contract(ops, expected_engine_type="model3d_workflow")
    assert all(operator["execution_modes"] == ["workflow", "direct"] for operator in ops[:12])
    assert all(op["execution_modes"] == ["workflow"] for op in ops[12:-3])
    assert all(op["execution_modes"] == ["direct"] and op["effects"] == ["read"] for op in ops[-3:])
    assert all(operator["effects"] == ["read", "write"] for operator in ops[:-3])


def test_converter_dependencies_requires_explicit_engine_bound_binaries():
    dependencies = converter_dependencies(env={})
    assert set(dependencies) == {"osgb_converter", "assimp", "ifcconvert", "gaussian_splat_converter", "blender_max", "glb_viewer", "photogrammetry"}
    assert all(fact["required"] for name, fact in dependencies.items() if name != "photogrammetry")
    assert dependencies["photogrammetry"]["required"] is False
    for name in ("osgb_converter", "assimp", "ifcconvert", "blender_max"):
        assert not dependencies[name]["available"]
    assert not (operators.ENGINE_ROOT / "scripts/converters").exists()


def test_gaussian_splat_to_ksplat_uses_v1_plan(tmp_path):
    source = tmp_path / "model.ply"
    source.write_bytes(b"ply")
    target = tmp_path / "out" / "model.ksplat"
    node = tmp_path / "node"
    node.write_text("#!/bin/sh\n", encoding="utf-8")
    node.chmod(0o755)

    def fake_runner(command, timeout_seconds):
        Path(command[3]).write_bytes(b"ksplat")
        return CommandResult(returncode=0, stdout="converted")

    facts = invoke_operator(
        "gaussian_splat_to_ksplat",
        {
            "access_plan": file_plan(source, target, "ply", "ksplat"),
            "options": {"compression_level": 2, "alpha_threshold": 8, "spherical_harmonics_degree": 1},
        },
        runner=fake_runner,
        env={"MODEL3D_GAUSSIAN_SPLAT_NODE_BIN": str(node)},
    )
    assert target.read_bytes() == b"ksplat"
    assert facts["ksplat_uri"] == str(target)
    assert facts["source_format"] == "ply"


def test_gaussian_splat_rejects_existing_ksplat_source(tmp_path):
    source = tmp_path / "model.ksplat"
    source.write_bytes(b"ksplat")
    with pytest.raises(ConverterError, match="PLY or SPLAT"):
        invoke_operator(
            "gaussian_splat_to_ksplat",
            {"access_plan": file_plan(source, tmp_path / "copy.ksplat", "ksplat", "ksplat")},
        )


def test_photogrammetry_reconstruct_publishes_local_vertex_color_glb(tmp_path, monkeypatch):
    source = tmp_path / "photos"
    source.mkdir()
    (source / "DJI_0001.JPG").write_bytes(b"photo")
    target = tmp_path / "result.glb"
    captured = {}

    def fake_reconstruct(source_root, output, options, **kwargs):
        captured["source_root"] = source_root
        captured["options"] = options
        output.write_bytes(_glb_bytes())
        return {
            "image_count": 1,
            "registered_images": 1,
            "mesh_vertices": 3,
            "mesh_faces": 1,
            "coordinate_mode": "local_unscaled",
            "color_mode": "vertex_color",
        }

    monkeypatch.setattr(operators.photogrammetry, "reconstruct", fake_reconstruct)
    facts = invoke_operator(
        "photogrammetry_reconstruct",
        {"access_plan": directory_plan(source, target, "photographs", "glb"), "options": {"max_threads": 4}},
    )
    assert target.is_file()
    assert captured["source_root"] == source
    assert captured["options"] == {"max_threads": 4}
    assert facts["conversion"]["color_mode"] == "vertex_color"
    assert facts["source_format"] == "photographs"


def test_osgb_to_glb_publishes_mounted_file(tmp_path):
    source = tmp_path / "model.osgb"
    source.write_bytes(b"osgb")
    target = tmp_path / "out" / "model.glb"

    def fake_runner(command, timeout_seconds):
        Path(command[-1]).write_bytes(_glb_bytes())
        return CommandResult(returncode=0)

    facts = invoke_operator(
        "osgb_to_glb",
        {"access_plan": file_plan(source, target, "osgb", "glb")},
        runner=fake_runner,
        env={"MODEL3D_CONVERTER_BIN": str(tmp_path / "_3dtile")},
    )
    assert target.is_file()
    assert facts["glb_uri"] == str(target)


@pytest.mark.parametrize(
    ("operator_name", "suffix", "source_format"),
    [
        ("gltf_to_glb", ".gltf", "gltf"),
        ("fbx_to_glb", ".fbx", "fbx"),
        ("obj_to_glb", ".obj", "obj"),
        ("stl_to_glb", ".stl", "stl"),
    ],
)
def test_mesh_converters_publish_glb(tmp_path, operator_name, suffix, source_format):
    source_dir = tmp_path / source_format
    source_dir.mkdir()
    source = source_dir / f"model{suffix}"
    source.write_text("v 0 0 0\n" if source_format == "obj" else "mesh", encoding="utf-8")
    if source_format == "fbx":
        source.write_bytes((Path(__file__).parent / "fixtures/mesh/static-two-triangles.fbx").read_bytes())
    if source_format == "gltf":
        import json
        from .glb_fixture import triangle_doc
        doc, binary = triangle_doc()
        doc["buffers"][0]["uri"] = "geometry.mesh"
        source.write_text(json.dumps(doc), encoding="utf-8")
        (source_dir / "geometry.mesh").write_bytes(binary)
    target = tmp_path / "out" / f"{source_format}.glb"

    def fake_runner(command, timeout_seconds):
        Path(command[-2]).write_bytes(_glb_bytes())
        return CommandResult(returncode=0)

    plan = directory_plan(source_dir, target, source_format, "glb", entrypoint=source.name)
    if source_format in ("stl", "fbx"):
        plan = file_plan(source, target, source_format, "glb")
    facts = invoke_operator(
        operator_name,
        {"access_plan": plan},
        runner=fake_runner,
        env={"MODEL3D_MESH_CONVERTER_BIN": str(tmp_path / "assimp")},
    )
    assert target.is_file()
    assert facts["source_format"] == source_format


def test_ifc_to_glb_defaults_to_center_model(tmp_path):
    source = tmp_path / "building.ifc"
    source.write_text("ISO-10303-21;", encoding="utf-8")
    target = tmp_path / "building.glb"
    converter = tmp_path / "IfcConvert"
    converter.write_text("#!/bin/sh\n", encoding="utf-8")
    converter.chmod(0o755)
    captured = {}

    def fake_runner(command, timeout_seconds):
        captured["command"] = command
        Path(command[-1]).write_bytes(_glb_bytes())
        return CommandResult(returncode=0)

    invoke_operator(
        "ifc_to_glb",
        {"access_plan": file_plan(source, target, "ifc", "glb")},
        runner=fake_runner,
        env={"MODEL3D_IFC_CONVERTER_BIN": str(converter)},
    )
    assert "--center-model" in captured["command"]


def test_obj_missing_material_library_is_rejected(tmp_path):
    source_dir = tmp_path / "obj"
    source_dir.mkdir()
    source = source_dir / "model.obj"
    source.write_text("mtllib missing.mtl\nv 0 0 0\n", encoding="utf-8")
    plan = directory_plan(source_dir, tmp_path / "model.glb", "obj", "glb", entrypoint=source.name)
    with pytest.raises(ConverterError) as failure:
        invoke_operator("obj_to_glb", {"access_plan": plan}, runner=lambda *_: CommandResult(0))
    assert failure.value.error_code == "UNSUPPORTED_MODEL_SOURCE"


def test_obj_transparent_textured_material_is_repaired(tmp_path):
    source_dir = tmp_path / "obj"
    source_dir.mkdir()
    source = source_dir / "model.obj"
    source.write_text("v 0 0 0\n", encoding="utf-8")
    target = tmp_path / "model.glb"

    def fake_runner(command, timeout_seconds):
        doc, binary = triangle_doc("JPEG")
        doc["materials"] = [{"pbrMetallicRoughness": {"baseColorTexture": {"index": 0}, "baseColorFactor": [1, 1, 1, 0]}, "alphaMode": "BLEND"}]
        Path(command[-2]).write_bytes(_glb_bytes(doc, binary))
        return CommandResult(returncode=0)

    plan = directory_plan(source_dir, target, "obj", "glb", entrypoint=source.name)
    facts = invoke_operator("obj_to_glb", {"access_plan": plan}, runner=fake_runner)
    material = _glb_json(target.read_bytes())["materials"][0]
    assert material["pbrMetallicRoughness"]["baseColorFactor"][3] == 1.0
    assert facts["postprocess"]["material_count"] == 1


def test_osgb_scene_to_3dtiles_publishes_directory_with_marker(tmp_path):
    source = tmp_path / "scene"
    source.mkdir()
    target = tmp_path / "tiles"

    def fake_runner(command, timeout_seconds):
        output = Path(command[-1])
        output.mkdir(parents=True, exist_ok=True)
        (output / "0.b3dm").write_bytes(b"tile")
        (output / "tileset.json").write_text("{}", encoding="utf-8")
        return CommandResult(returncode=0)

    facts = invoke_operator(
        "osgb_scene_to_3dtiles",
        {"access_plan": directory_plan(source, target, "osgb_scene", "3dtiles")},
        runner=fake_runner,
        env={"MODEL3D_CONVERTER_BIN": str(tmp_path / "_3dtile")},
    )
    assert (target / "tileset.json").is_file()
    assert facts["tile_count"] == 1
    assert facts["tileset_locator"] == str(target)
