import json
import io
from threading import Thread

from flask import Flask, Response, jsonify, request
import pytest
from werkzeug.serving import make_server

from format_plugin_host import FormatPluginHost


@pytest.fixture
def serve():
    servers = []

    def start(app):
        server = make_server("127.0.0.1", 0, app, threaded=True)
        thread = Thread(target=server.serve_forever, daemon=True)
        thread.start()
        servers.append((server, thread))
        return f"http://127.0.0.1:{server.server_port}"

    yield start
    for server, thread in servers:
        server.shutdown()
        thread.join()
        server.server_close()


def test_geo_host_forwards_only_bound_release_and_authorized_bytes(serve, tmp_path, monkeypatch):
    plugin = Flask("independent-reader")
    calls = []

    @plugin.post("/<op>")
    def parse(op):
        calls.append((op, dict(request.args), request.get_data(), request.headers.get("Authorization")))
        return Response(b"payload", content_type="application/vnd.apache.arrow.stream")

    digest = "sha256:" + "a" * 64
    release = dict(plugin_id="geology.well-log-las", version="1.0", manifest_digest=digest,
                   protocol="addp.format.table/v1")
    file = tmp_path / "formats.json"
    file.write_text(json.dumps([dict(release, endpoint=serve(plugin))]))
    monkeypatch.setenv("GEOPYTHON_FORMAT_PLUGINS_FILE", str(file))
    system = Flask("system")
    binding = dict(engine_id=7, manifest_digest=digest, manifest=dict(protocol=release["protocol"],
                   descriptor=dict(id=release["plugin_id"], version="1.0", format="well_log_las")))
    enabled = True

    @system.get("/api/v1/system/runtime/format-bindings/well_log_las")
    def resolve():
        assert request.headers["Authorization"] == "Bearer owner-service"
        return jsonify(binding) if enabled else ("", 404)

    monkeypatch.setenv("SYSTEM_URL", serve(system))
    app = Flask("host")
    host = FormatPluginHost(app)
    assert host.declarations() == [release]
    host.engine_id = 7
    caller = app.test_client()
    base = f"/api/formats/well_log_las/{digest}"
    def post(path, body=b"source", auth=True):
        return caller.post(base + path, data=body, content_type="application/octet-stream",
                           headers={"Authorization": "Bearer owner-service"} if auth else {})
    assert post("/read", auth=False).status_code == 401
    assert post("/probe", b"x" * 8193).status_code == 400
    for path in ("/probe", "/inspect", "/read?offset=20&limit=3", "/read?offset=0"):
        response = post(path)
        assert (response.status_code, response.data) == (200, b"payload")
        response.close()
    assert calls == [(op, args, b"source", None) for op, args in [
        ("probe", {}), ("inspect", {}), ("read", {"offset":"20","limit":"3"}), ("read", {"offset":"0"})]]
    enabled = False
    assert post("/read").status_code == 404
    enabled = True
    binding["manifest_digest"] = "sha256:" + "b" * 64
    assert post("/read").status_code == 409
    binding["manifest_digest"] = digest
    binding["engine_id"] = 8
    assert post("/read").status_code == 409
    assert len(calls) == 4


@pytest.mark.parametrize("format_type", ["orc", "feather"])
def test_geo_host_accepts_runtime_bound_builtin_table_format_id(serve, tmp_path, monkeypatch, format_type):
    plugin = Flask(f"independent-{format_type}-reader")
    calls = []

    @plugin.post("/<op>")
    def parse(op):
        calls.append((op, request.get_data()))
        return Response(f"{format_type}-probe".encode(), content_type="application/json")

    digest = "sha256:" + "b" * 64
    release = dict(plugin_id=f"vendor.{format_type}-runtime", version="1.0", manifest_digest=digest,
                   protocol="addp.format.table/v1")
    file = tmp_path / "formats.json"
    file.write_text(json.dumps([dict(release, endpoint=serve(plugin))]))
    monkeypatch.setenv("GEOPYTHON_FORMAT_PLUGINS_FILE", str(file))
    system = Flask(f"system-{format_type}")
    binding = dict(engine_id=9, manifest_digest=digest, manifest=dict(protocol=release["protocol"],
                   descriptor=dict(id=release["plugin_id"], version="1.0", format=format_type,
                                   data_type="table", layouts=["single"])))

    @system.get(f"/api/v1/system/runtime/format-bindings/{format_type}")
    def resolve():
        assert request.headers["Authorization"] == "Bearer tenant-service"
        return jsonify(binding)

    monkeypatch.setenv("SYSTEM_URL", serve(system))
    app = Flask(f"host-{format_type}")
    host = FormatPluginHost(app)
    host.engine_id = 9
    response = app.test_client().post(
        f"/api/formats/{format_type}/{digest}/probe",
        data=format_type.upper().encode(),
        content_type="application/octet-stream",
        headers={"Authorization": "Bearer tenant-service"},
    )
    assert response.status_code == 200
    assert response.data == f"{format_type}-probe".encode()
    assert calls == [("probe", format_type.upper().encode())]


def test_geo_host_declares_in_process_well_log_reader_when_digest_is_configured(monkeypatch):
    monkeypatch.delenv("GEOPYTHON_FORMAT_PLUGINS_FILE", raising=False)
    monkeypatch.setenv("GEOPYTHON_WELL_LOG_LAS_MANIFEST_DIGEST", "sha256:" + "c" * 64)
    app = Flask("host-well-log")
    host = FormatPluginHost(app)
    assert host.declarations() == [{
        "plugin_id": "geology.well-log-las",
        "version": "1.0.0",
        "manifest_digest": "sha256:" + "c" * 64,
        "protocol": "addp.format.table/v1",
    }]
    assert host.plugins["geology.well-log-las"]["endpoint"].endswith(
        "/api/local-format-readers/well_log_las"
    )


def test_geo_host_executes_in_process_well_log_reader(monkeypatch):
    monkeypatch.delenv("GEOPYTHON_FORMAT_PLUGINS_FILE", raising=False)
    digest = "sha256:" + "d" * 64
    monkeypatch.setenv("GEOPYTHON_WELL_LOG_LAS_MANIFEST_DIGEST", digest)
    system = Flask("system-in-process")
    binding = dict(engine_id=7, manifest_digest=digest, manifest=dict(
        protocol="addp.format.table/v1",
        descriptor=dict(id="geology.well-log-las", version="1.0.0", format="well_log_las"),
    ))

    @system.get("/api/v1/system/runtime/format-bindings/well_log_las")
    def resolve():
        return jsonify(binding)

    from werkzeug.serving import make_server
    from threading import Thread
    server = make_server("127.0.0.1", 0, system)
    thread = Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        monkeypatch.setenv("SYSTEM_URL", f"http://127.0.0.1:{server.server_port}")
        app = Flask("host-in-process")
        host = FormatPluginHost(app)
        host.engine_id = 7
        response = app.test_client().post(
            f"/api/formats/well_log_las/{digest}/probe",
            data=b"~Version\n VERS. 2.0\n~Curve\n DEPT.M\n~Ascii\n",
            content_type="application/octet-stream",
            headers={"Authorization": "Bearer owner-service"},
        )
        assert response.status_code == 200
        assert response.get_json() == {"matched": True}
    finally:
        server.shutdown()
        thread.join()
        server.server_close()


@pytest.mark.parametrize("format_type", ["feather", "orc"])
def test_geo_host_adapts_existing_runtime_table_codec(serve, monkeypatch, format_type):
    import pyarrow as pa
    import pyarrow.feather as feather_writer
    import pyarrow.ipc as ipc
    import pyorc
    import tempfile

    if format_type == "feather":
        with tempfile.NamedTemporaryFile(suffix=".feather") as source:
            feather_writer.write_feather(pa.table({"id": [1, None, 3], "name": ["a", None, "c"]}), source.name)
            source.seek(0)
            payload = source.read()
        plugin_id = "addp.geopython-feather"
        extension = ".feather"
    else:
        output = io.BytesIO()
        with pyorc.Writer(output, "struct<id:bigint,name:string>") as writer:
            writer.writerows([(1, "a"), (None, None), (3, "c")])
        payload = output.getvalue()
        plugin_id = "addp.geopython-orc"
        extension = ".orc"

    digest = "sha256:" + "e" * 64
    with tempfile.NamedTemporaryFile(mode="w", suffix=".json") as config:
        json.dump([{
            "plugin_id": plugin_id,
            "version": "1.0.0",
            "manifest_digest": digest,
            "protocol": "addp.format.table/v1",
            "format": format_type,
            "runtime_table_format": format_type,
        }], config)
        config.flush()
        monkeypatch.setenv("GEOPYTHON_FORMAT_PLUGINS_FILE", config.name)

        system = Flask(f"system-runtime-{format_type}")
        binding = dict(engine_id=9, manifest_digest=digest, manifest=dict(
            protocol="addp.format.table/v1",
            descriptor=dict(id=plugin_id, version="1.0.0", format=format_type,
                            data_type="table", layouts=["single"],
                            identification={"extensions": [extension]}),
        ))

        @system.get(f"/api/v1/system/runtime/format-bindings/{format_type}")
        def resolve():
            return jsonify(binding)

        monkeypatch.setenv("SYSTEM_URL", serve(system))
        app = Flask(f"host-runtime-{format_type}")
        host = FormatPluginHost(app)
        host.engine_id = 9
        caller = app.test_client()
        base = f"/api/formats/{format_type}/{digest}"
        headers = {"Authorization": "Bearer tenant-service"}

        probe = caller.post(base + "/probe", data=payload[:8192],
                            content_type="application/octet-stream", headers=headers)
        assert probe.status_code == 200 and probe.get_json() == {"matched": True}
        inspect = caller.post(base + "/inspect", data=payload,
                              content_type="application/octet-stream", headers=headers)
        assert inspect.status_code == 200
        facts = inspect.get_json()
        assert facts["table"]["row_count"] == 3
        assert [field["name"] for field in facts["table"]["fields"]] == ["id", "name"]
        read = caller.post(base + "/read?offset=1&limit=2", data=payload,
                           content_type="application/octet-stream", headers=headers)
        assert read.status_code == 200
        stream = ipc.open_stream(io.BytesIO(read.data))
        table = stream.read_all()
        assert table.column("id").to_pylist() == [None, 3]
        assert table.column("name").to_pylist() == [None, "c"]

        invalid = caller.post(base + "/read?offset=-1", data=payload,
                              content_type="application/octet-stream", headers=headers)
        assert invalid.status_code == 400
