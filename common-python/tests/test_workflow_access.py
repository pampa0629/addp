import os
from pathlib import Path

import pytest

from addp_common.workflow_access import (
    workflow_subprocess_environment,
    WorkflowAccessError,
    WorkflowTargetExistsError,
    publish_target_directory,
    publish_target_file,
    require_access_plan,
    require_source_plan,
    require_target_plan,
    requested_write_mode,
    stage_source_file,
    stage_source_directory,
    target_child_file_plan,
    require_empty_target_directory,
)


@pytest.mark.parametrize('name', ['../escape.tif', '/escape.tif', 'a/b.tif', 'a\\b.tif', '.', '..', '', 'a\x00b'])
def test_batch_child_rejects_scope_escape(tmp_path, name):
    plan = _plan(tmp_path/'source', tmp_path/'tiles', kind='directory')
    del plan['source']
    with pytest.raises(WorkflowAccessError):
        target_child_file_plan(plan, name)


def test_batch_child_local_preflight_and_immutable_plan(tmp_path):
    import copy
    plan = _plan(tmp_path/'source', tmp_path/'tiles', kind='directory')
    del plan['source']
    before = copy.deepcopy(plan)
    require_empty_target_directory(plan)
    child = target_child_file_plan(plan, 'r0_c0.tif')
    assert child['target']['kind'] == 'file'
    assert child['target']['access']['path'] == str(tmp_path/'tiles/r0_c0.tif')
    assert plan == before
    (tmp_path/'tiles').mkdir()
    require_empty_target_directory(plan)
    (tmp_path/'tiles/unrelated.txt').write_text('keep')
    with pytest.raises(WorkflowAccessError): require_empty_target_directory(plan)


def test_batch_child_object_scope_preflight(monkeypatch):
    import addp_common.workflow_access as access
    plan = {'schema_version': access.SCHEMA_VERSION, 'target': {
        'kind': 'directory', 'format': 'tiff', 'name': 'tiles', 'write_mode': 'create',
        'access': {'method': 'object_store', 'endpoint': 'minio:9000', 'access_key': 'a',
                   'secret_key': 'b', 'bucket': 'business', 'prefix': 'out/tiles'}}}
    calls = []
    class Client:
        existing = []
        def list_objects(self, bucket, **kwargs):
            calls.append((bucket, kwargs)); return iter(self.existing)
    client = Client()
    monkeypatch.setattr(access, '_object_store_client', lambda _: client)
    access.require_empty_target_directory(plan)
    assert calls == [('business', {'prefix': 'out/tiles/', 'recursive': True})]
    child = access.target_child_file_plan(plan, 'r3_c4.tif')
    assert child['target']['access']['object'] == 'out/tiles/r3_c4.tif'
    assert 'prefix' not in child['target']['access']
    assert plan['target']['access']['prefix'] == 'out/tiles'
    client.existing = [object()]
    with pytest.raises(WorkflowAccessError): access.require_empty_target_directory(plan)


def _plan(source: Path, target: Path, *, kind="file", write_mode="create"):
    return {
        "schema_version": "addp.workflow.access-plan/v1",
        "source": {
            "kind": kind,
            "format": "las" if kind == "file" else "osgb_scene",
            "access": {"method": "mounted_path", "path": str(source)},
        },
        "target": {
            "kind": kind,
            "format": "copc" if kind == "file" else "3dtiles",
            "name": target.name,
            "write_mode": write_mode,
            "access": {"method": "mounted_path", "path": str(target)},
        },
    }


def test_local_file_create_and_replace(tmp_path):
    source = tmp_path / "source.las"
    source.write_bytes(b"first")
    target = tmp_path / "out" / "result.copc.laz"
    plan = _plan(source, target)
    require_access_plan({"access_plan": plan})
    assert stage_source_file(plan, tmp_path) == source
    publish_target_file(source, plan)
    assert target.read_bytes() == b"first"
    with pytest.raises(WorkflowTargetExistsError, match="already exists"):
        publish_target_file(source, plan)
    source.write_bytes(b"second")
    plan["target"]["write_mode"] = "replace"
    publish_target_file(source, plan)
    assert target.read_bytes() == b"second"


def test_requested_write_mode_is_frozen_and_legacy_replace_is_derived(tmp_path):
    plan = _plan(tmp_path / "source.las", tmp_path / "target.copc.laz")
    assert requested_write_mode(plan) == "create"
    plan["target"]["requested_write_mode"] = "create"
    target_only = {"schema_version": plan["schema_version"], "target": plan["target"]}
    require_target_plan({"access_plan": target_only})
    plan["target"]["write_mode"] = "replace"
    plan["target"]["requested_write_mode"] = "overwrite"
    require_target_plan({"access_plan": {"schema_version": plan["schema_version"], "target": plan["target"]}})
    assert requested_write_mode(plan) == "overwrite"

    legacy = _plan(tmp_path / "source.las", tmp_path / "legacy.copc.laz", write_mode="replace")
    assert requested_write_mode(legacy) == "overwrite"
    require_target_plan({"access_plan": {"schema_version": legacy["schema_version"], "target": legacy["target"]}})


@pytest.mark.parametrize(
    "requested, physical",
    [("create", "replace"), ("overwrite", "create"), ("invalid", "create")],
)
def test_requested_write_mode_must_match_physical_provider_mode(tmp_path, requested, physical):
    plan = _plan(tmp_path / "source.las", tmp_path / "target.copc.laz", write_mode=physical)
    plan["target"]["requested_write_mode"] = requested
    with pytest.raises(WorkflowAccessError, match="requested_write_mode"):
        require_target_plan({"access_plan": plan})


def _object_source(kind, key, *, entrypoint=None):
    source = {"kind": kind, "format": "ifc" if kind == "file" else "3ds",
              "access": {"method": "object_store", "endpoint": "minio:9000", "access_key": "a",
                         "secret_key": "b", "bucket": "manager", "object" if kind == "file" else "prefix": key}}
    if entrypoint is not None:
        source["entrypoint"] = entrypoint
    return {"schema_version": "addp.workflow.access-plan/v1", "source": source}


def test_source_file_preserves_exact_object_and_entrypoint_names(tmp_path, monkeypatch):
    import addp_common.workflow_access as access
    key, name = "temp/source/ 模型.ifc ", " 模型.ifc "
    calls = []
    class Client:
        def fget_object(self, bucket, object_name, target):
            calls.append((bucket, object_name))
            assert object_name == key
            Path(target).write_bytes(b"exact source")
    monkeypatch.setattr(access, "_object_store_client", lambda _: Client())
    result = stage_source_file(_object_source("file", key, entrypoint=name), tmp_path)
    assert result.name == name
    assert result.read_bytes() == b"exact source"
    assert calls == [("manager", key)]


@pytest.mark.parametrize("prefix", ["temp/source/目录 ", "/temp/source/目录 ", "temp/source/目录 /"])
def test_directory_source_preserves_prefix_and_distinct_trailing_space_members(tmp_path, monkeypatch, prefix):
    import addp_common.workflow_access as access
    from types import SimpleNamespace
    data = {prefix + "/Textures/A.PNG": b"first", prefix + "/Textures/A.PNG ": b"second"}
    calls = []
    class Client:
        def list_objects(self, bucket, **options):
            assert options == {"prefix": prefix + "/", "recursive": True}
            return [SimpleNamespace(object_name=key, is_dir=False) for key in data]
        def fget_object(self, bucket, key, target):
            calls.append(key)
            Path(target).write_bytes(data[key])
    monkeypatch.setattr(access, "_object_store_client", lambda _: Client())
    result = stage_source_directory(_object_source("directory", prefix), tmp_path)
    assert (result / "Textures/A.PNG").read_bytes() == b"first"
    assert (result / "Textures/A.PNG ").read_bytes() == b"second"
    assert calls == list(data)


@pytest.mark.parametrize("key", ["outside/texture.png", "prefix", "prefix/", "prefix/../escape.png",
                                  "prefix/nested/../../escape.png", "prefix//escape.png", "prefix/./escape.png",
                                  "prefix/a\\escape.png", "prefix/a\x00b", None, 7])
def test_directory_source_rejects_invalid_members_before_any_download(tmp_path, monkeypatch, key):
    import addp_common.workflow_access as access
    from types import SimpleNamespace
    calls = []
    class Client:
        def list_objects(self, *args, **kwargs):
            return [SimpleNamespace(object_name="prefix/valid.png", is_dir=False),
                    SimpleNamespace(object_name=key, is_dir=False)]
        def fget_object(self, *args):
            calls.append(args)
    monkeypatch.setattr(access, "_object_store_client", lambda _: Client())
    with pytest.raises(WorkflowAccessError):
        stage_source_directory(_object_source("directory", "prefix"), tmp_path)
    assert calls == []
    assert not (tmp_path / "escape.png").exists()


def test_local_directory_completion_marker_and_replace(tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    target = tmp_path / "target"
    plan = _plan(source, target, kind="directory")
    with pytest.raises(WorkflowAccessError, match="completion marker"):
        publish_target_directory(source, plan, completion_marker="tileset.json")
    (source / "tileset.json").write_text("{}", encoding="utf-8")
    publish_target_directory(source, plan, completion_marker="tileset.json")
    assert (target / "tileset.json").is_file()


def test_source_and_target_only_access_plans(tmp_path):
    plan = _plan(tmp_path / "source.las", tmp_path / "target.copc.laz")
    require_source_plan({"access_plan": {"schema_version": plan["schema_version"], "source": plan["source"]}})
    require_target_plan({"access_plan": {"schema_version": plan["schema_version"], "target": plan["target"]}})

    with pytest.raises(WorkflowAccessError, match="must not contain target"):
        require_source_plan({"access_plan": plan})
    with pytest.raises(WorkflowAccessError, match="must not contain source"):
        require_target_plan({"access_plan": plan})


@pytest.mark.parametrize('kind', ['file', 'directory'])
@pytest.mark.parametrize('method', ['mounted_path', 'object_store'])
def test_create_conflict_is_typed_and_never_writes(tmp_path, monkeypatch, kind, method):
    import addp_common.workflow_access as access
    from types import SimpleNamespace
    source, target = tmp_path / 'source', tmp_path / 'target'
    if kind == 'file':
        source.write_bytes(b'new')
        target.write_bytes(b'original')
    else:
        source.mkdir(); target.mkdir()
        (source / 'tileset.json').write_text('{}')
        (target / 'original').write_bytes(b'original')
    plan = _plan(source, target, kind=kind)
    writes = []
    if method == 'object_store':
        plan['target']['access'] = {'method': method, 'bucket': 'test', 'object': 'target', 'prefix': 'target'}
        class Client:
            def bucket_exists(self, bucket): return True
            def stat_object(self, *args): return object()
            def list_objects(self, *args, **kwargs): return iter([SimpleNamespace(object_name='target/original', is_dir=False)])
            def fput_object(self, *args, **kwargs): writes.append(args)
            def remove_object(self, *args): writes.append(args)
        monkeypatch.setattr(access, '_object_store_client', lambda _: Client())
    with pytest.raises(WorkflowTargetExistsError):
        if kind == 'file': publish_target_file(source, plan)
        else: publish_target_directory(source, plan, completion_marker='tileset.json')
    assert writes == []
    assert (target if kind == 'file' else target / 'original').read_bytes() == b'original'


def test_file_byte_budget_snapshots_mounted_source_and_never_deletes_unowned(tmp_path):
    import addp_common.workflow_access as access
    source = tmp_path/'input.nc'; source.write_bytes(b'CDF\1exact')
    target = tmp_path/'output.nc'
    plan = _plan(source, target)
    result = stage_source_file(plan, tmp_path/'snapshot', max_bytes=9)
    assert result != source and result.read_bytes() == source.read_bytes()
    with pytest.raises(FileExistsError):
        stage_source_file(plan, tmp_path/'snapshot', max_bytes=9)
    assert result.read_bytes() == source.read_bytes()
    with pytest.raises(WorkflowAccessError, match='budget'):
        stage_source_file(plan, tmp_path/'limited', max_bytes=3)
    assert not (tmp_path/'limited'/'source'/source.name).exists()


def test_file_object_byte_budget_stops_growing_response_and_cleans_owned_partial(tmp_path, monkeypatch):
    import io
    import addp_common.workflow_access as access
    from types import SimpleNamespace
    response = io.BytesIO(b'123456789')
    released=[]
    response.release_conn=lambda:released.append(True)
    class Client:
        def stat_object(self,*args):return SimpleNamespace(size=3)
        def get_object(self,*args):return response
    monkeypatch.setattr(access,'_object_store_client',lambda _:Client())
    with pytest.raises(WorkflowAccessError, match='budget'):
        stage_source_file(_object_source('file','grid.nc'), tmp_path, max_bytes=4)
    assert response.closed and released==[True]
    assert not (tmp_path/'source'/'grid.nc').exists()


@pytest.mark.parametrize("failure", [None, "NoSuchKey", "AccessDenied"])
def test_tiff_optional_pam_object_staging(tmp_path, monkeypatch, failure):
    import addp_common.workflow_access as access
    plan = _object_source("file", "images/test.tif")
    source = plan["source"]
    source["format"] = "tiff"
    source["related_files"] = [{"role": "auxiliary_metadata", "access": {
        **source["access"], "object": "images/test.tif.aux.xml"}}]
    calls = []
    class Client:
        def fget_object(self, bucket, key, target):
            calls.append(key)
            if key.endswith(".aux.xml") and failure:
                error = Exception(failure)
                error.code = failure
                raise error
            Path(target).write_bytes(b"<PAMDataset/>" if key.endswith(".aux.xml") else b"tiff")
    monkeypatch.setattr(access, "_object_store_client", lambda _: Client())
    if failure == "AccessDenied":
        with pytest.raises(WorkflowAccessError, match="download source object failed"):
            stage_source_file(plan, tmp_path)
    elif failure == "NoSuchKey":
        with pytest.raises(WorkflowAccessError, match="source composition changed"):
            stage_source_file(plan, tmp_path)
    else:
        primary = stage_source_file(plan, tmp_path)
        assert primary.read_bytes() == b"tiff"
        companion = Path(str(primary) + ".aux.xml")
        assert companion.exists() == (failure is None)
        if companion.exists():
            assert companion.read_bytes() == b"<PAMDataset/>"
    assert calls == ["images/test.tif", "images/test.tif.aux.xml"]


@pytest.mark.parametrize("max_bytes", [None, 16])
@pytest.mark.parametrize("name,role", [("source.tif.aux.xml", "auxiliary_metadata"), ("source.tfw", "world_file"),
                                      ("source.hdr", "header"), ("source.prj", "crs"), ("source.tif.ovr", "overview"), ("source.tif.msk", "mask")])
def test_tiff_registered_component_missing_from_mounted_source_fails(tmp_path, max_bytes, name, role):
    primary = tmp_path / "source.tif"
    primary.write_bytes(b"tiff")
    plan = {"schema_version": "addp.workflow.access-plan/v1", "source": {
        "kind": "file", "format": "tiff", "access": {"method": "mounted_path", "path": str(primary)},
        "related_files": [{"role": role, "access": {
            "method": "mounted_path", "path": str(tmp_path / name)}}],
    }}
    with pytest.raises(WorkflowAccessError, match="source composition changed"):
        stage_source_file(plan, tmp_path / "private", max_bytes=max_bytes)
    assert not (tmp_path / "private" / "source").exists()
    assert primary.read_bytes() == b"tiff"


@pytest.mark.parametrize("field,value", [("bucket", "other"), ("object", "other/test.tif.aux.xml"), ("secret_key", "other")])
def test_tiff_pam_requires_same_source_connection_and_name(tmp_path, field, value):
    plan = _object_source("file", "images/test.tif")
    source = plan["source"]
    source["format"] = "tiff"
    companion = {**source["access"], "object": "images/test.tif.aux.xml"}
    companion[field] = value
    source["related_files"] = [{"role": "auxiliary_metadata", "access": companion}]
    with pytest.raises(WorkflowAccessError, match="same connection"):
        stage_source_file(plan, tmp_path)


@pytest.mark.parametrize("count", range(7))
@pytest.mark.parametrize("object_store", [False, True])
def test_tiff_stages_all_registered_members_in_private_directory(tmp_path, monkeypatch, count, object_store):
    import addp_common.workflow_access as access
    members = [("main.tfw", "world_file"), ("main.hdr", "header"), ("main.tif.aux.xml", "auxiliary_metadata"),
               ("main.prj", "crs"), ("main.tif.ovr", "overview"), ("main.tif.msk", "mask")][:count]
    root = tmp_path / "original"
    root.mkdir()
    original = root / "main.tif"
    original.write_bytes(b"main")
    (root / "unregistered.tif.aux.xml").write_bytes(b"must not read")
    source = {"kind": "file", "format": "tiff", "access": {"method": "mounted_path", "path": str(original)}}
    key = "path"
    if object_store:
        source["access"] = _object_source("file", "images/main.tif")["source"]["access"]
        key = "object"
    source["related_files"] = []
    payloads = {"main.tif": b"main"}
    for name, role in members:
        payloads[name] = name.encode()
        (root / name).write_bytes(payloads[name])
        source["related_files"].append({"role": role, "access": {**source["access"], key: str(root / name) if not object_store else "images/" + name}})
    calls = []
    class Client:
        def fget_object(self, bucket, name, target):
            calls.append(name)
            Path(target).write_bytes(payloads[Path(name).name])
    monkeypatch.setattr(access, "_object_store_client", lambda _: Client())
    primary = stage_source_file({"source": source}, tmp_path / "private")
    assert primary != original
    assert {p.name: p.read_bytes() for p in primary.parent.iterdir()} == payloads
    if object_store:
        assert calls == ["images/" + name for name in payloads]
    (root / "main.tif").write_bytes(b"changed")
    assert primary.read_bytes() == b"main"
    with pytest.raises(FileExistsError):
        stage_source_file({"source": source}, tmp_path / "private")
    assert primary.read_bytes() == b"main"


def test_mounted_create_never_replaces_a_concurrent_commit(tmp_path, monkeypatch):
    import shutil
    source = tmp_path / "input"
    source.write_bytes(b"candidate")
    target = tmp_path / "out" / "result.tif"
    copy = shutil.copy2

    def race(*args):
        copy(*args)
        target.write_bytes(b"winner")

    monkeypatch.setattr(shutil, "copy2", race)
    with pytest.raises(WorkflowTargetExistsError):
        publish_target_file(source, _plan(source, target))
    assert target.read_bytes() == b"winner"
    assert list(target.parent.iterdir()) == [target]


def test_compute_environment_is_a_filtered_copy(monkeypatch):
    secret = "FIXTURE_SERVICE_CLIENT_SECRET"
    monkeypatch.setenv(secret, "fixture")
    monkeypatch.setenv("FIXTURE_RUNTIME", "keep")
    child = workflow_subprocess_environment()
    assert secret not in child and child["FIXTURE_RUNTIME"] == "keep"
    assert os.environ[secret] == "fixture"
    supplied = {"GDAL_DATA": "/fixture", secret.lower(): "override"}
    assert workflow_subprocess_environment(supplied) == {"GDAL_DATA": "/fixture"}
    assert supplied[secret.lower()] == "override"
    assert workflow_subprocess_environment({}) == {}
