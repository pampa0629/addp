import json
import pytest


def test_health_uses_structured_local_dependency_facts():
    import api_server
    with api_server.app.test_client() as client:
        response = client.get("/health")
    assert response.status_code == 200
    body = response.get_json()
    assert body["status"] == "healthy"
    assert body["service"] and body["version"]
    assert {"geopandas", "pandas", "gdal"} == set(body["dependencies"])
    assert all(fact["available"] is True and fact["required"] is True
               for fact in body["dependencies"].values())


def test_health_probe_failure_returns_503_and_keeps_identity(monkeypatch):
    import api_server
    def fail():
        raise RuntimeError("private diagnostic")
    monkeypatch.setattr(api_server, "list_operators", fail)
    with api_server.app.test_client() as client:
        response = client.get("/health")
    body = response.get_json()
    assert response.status_code == 503
    assert body["status"] == "unhealthy"
    assert body["service"] and body["version"]
    assert body["error_code"] == "health_check_failed"
    assert "private diagnostic" not in response.get_data(as_text=True)


def test_real_entry_executes_first_crs_workflow_without_worker_replacement(tmp_path):
    """The real script must initialize native CRS safely in its execution thread."""
    import os
    from pathlib import Path
    import socket
    import subprocess
    from operators import _native_process
    import sys
    import time
    from urllib.request import ProxyHandler, Request, build_opener

    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    env = dict(os.environ, PORT=str(port), WORKFLOW_BIND_HOST="127.0.0.1",
               SYSTEM_URL="http://127.0.0.1:1", GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET="",
               PYTHONFAULTHANDLER="1")
    opener = build_opener(ProxyHandler({}))
    base = f"http://127.0.0.1:{port}"
    log = tmp_path / "native-entry.log"
    with log.open("w") as stream:
        process = _native_process.start([sys.executable, "api_server.py"], cwd=Path(__file__).parent,
                                   env=env, stdout=stream, stderr=subprocess.STDOUT)
        try:
            deadline = time.monotonic() + 30
            while time.monotonic() < deadline:
                assert process.poll() is None, log.read_text()
                try:
                    with opener.open(base + "/health", timeout=1) as response:
                        if response.status == 200:
                            break
                except OSError:
                    pass
                time.sleep(.1)
            else:
                raise AssertionError(log.read_text())
            source = {"type": "FeatureCollection", "features": [{"type": "Feature", "properties": {},
                "geometry": {"type": "LineString", "coordinates": [[0, 0], [1, 0], [1, 1], [0, 1], [0, 0]]}}]}
            payload = {"workflow_def": {"tasks": [{"id": "faces", "operator": "polygonize",
                "params": {"input_gdf": source}, "depends_on": []}]},
                "runtime": {"tenant_id": 7, "execution_authorization": {"id": 1, "effects": ["read"]}}}
            request = Request(base + "/api/workflow", data=json.dumps(payload).encode(),
                              headers={"Content-Type": "application/json"})
            with opener.open(request, timeout=10) as response:
                assert response.status == 202
                execution_id = json.load(response)["execution_id"]
            deadline = time.monotonic() + 10
            while time.monotonic() < deadline:
                with opener.open(base + "/api/executions/" + execution_id, timeout=3) as response:
                    state = json.load(response)
                if state["status"] in {"success", "failed"}:
                    break
                time.sleep(.01)
            assert state["status"] == "success", (state, log.read_text())
            assert len(json.loads(state["result"])["result"]["features"]) == 1
            assert log.read_text().count("Booting worker with pid:") == 1, log.read_text()
        except Exception as exc:
            raise AssertionError(log.read_text()) from exc
        finally:
            process.terminate()
            process.wait(timeout=15)
        assert process.returncode == 0, log.read_text()


def test_register_to_system_uses_canonical_runtime_identity(monkeypatch):
    calls = []

    monkeypatch.setenv("SYSTEM_URL", "http://system:8180")
    monkeypatch.setenv("GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET", "test-secret")
    monkeypatch.setenv("PORT", "8099")
    monkeypatch.setenv("RUNTIME_PUBLIC_PORT", "18099")

    def fake_register_runtime_engine(system_url, client_id, client_secret, payload):
        calls.append((system_url, client_id, client_secret, payload))
        return 202, json.dumps({"success": True, "engine_id": 6})

    import addp_common.client as client

    monkeypatch.setattr(client, "register_runtime_engine", fake_register_runtime_engine)

    from api_server import register_to_system

    assert register_to_system() is True
    assert calls == [(
        "http://system:8180",
        "addp-geopython",
        "test-secret",
        {
            "engine_type": "geopython_workflow",
            "name": "GeoPython Workflow",
            "description": "基于 Python 地理计算生态的工作流引擎，支持 Pandas、GeoPandas、GDAL/OGR 等能力",
            "connection_info": {"protocol": "http", "port": 18099, "host": "localhost"},
            "capabilities": {
                "schema_version": "engine.capabilities/v1",
                "engine_type": "geopython_workflow",
                "engine_family": "workflow",
                "compute": {
                    "workflow": {
                        "supported": True,
                        "runtime_api": "addp.workflow/v1",
                        "private_files_api": "addp.workflow.private-files/v2",
                        "dynamic_operators": True,
                        "storage_access": {
                            "read_engine_types": ["postgresql", "mysql", "doris", "mongodb", "nfs", "minio"],
                            "write_engine_types": ["postgresql", "mysql", "doris", "nfs"],
                        },
                    }
                },
            },
            "is_builtin": True,
        },
    )]


def test_real_gunicorn_listens_before_registration_and_shares_worker_state(tmp_path):
    """Exercise the production entry with isolated HTTP and registration fixtures."""
    import os
    from pathlib import Path
    import socket
    import subprocess
    from operators import _native_process
    import sys
    import time
    from urllib.request import ProxyHandler, build_opener

    with socket.socket() as listener:
        listener.bind(('127.0.0.1', 0))
        port = listener.getsockname()[1]
    registration = tmp_path / 'registration.json'
    vector_source = tmp_path / 'native-crs.geojson'
    vector_source.write_text(json.dumps({
        'type': 'FeatureCollection', 'features': [
            {'type': 'Feature', 'properties': {'name': '天安门'},
             'geometry': {'type': 'Point', 'coordinates': [116.3974, 39.9093]}}
        ]
    }), encoding='utf-8')
    exchange_sources = {
        'kml': '<kml xmlns="http://www.opengis.net/kml/2.2"><Document><Folder><name>sites</name><Placemark><name>长沙</name><Point><coordinates>112.98,28.19</coordinates></Point></Placemark></Folder></Document></kml>',
        'gml': '<gml:FeatureCollection xmlns:gml="http://www.opengis.net/gml" xmlns:app="urn:test"><gml:featureMember><app:sites><app:name>长沙</app:name><app:position><gml:Point srsName="urn:ogc:def:crs:EPSG::4326"><gml:pos>28.19 112.98</gml:pos></gml:Point></app:position></app:sites></gml:featureMember></gml:FeatureCollection>',
        'topojson': json.dumps({'type': 'Topology', 'objects': {'sites': {
            'type': 'GeometryCollection', 'geometries': [{'type': 'Point',
                'properties': {'name': '长沙'}, 'coordinates': [112.98, 28.19]}]}}, 'arcs': []}),
    }
    for format_name, content in exchange_sources.items():
        (tmp_path / ('sites.' + format_name)).write_text(content, encoding='utf-8')
    probe = '''
import api_server, json, os
from pathlib import Path
from urllib.request import ProxyHandler, build_opener
state = {'count': 0}
@api_server.app.route('/probe-state')
def probe_state():
    state['count'] += 1
    return {'pid': os.getpid(), 'count': state['count']}
@api_server.app.route('/probe-vector-crs')
def probe_vector_crs():
    from operators.vector_tile_operators import _vector_source_facts, _extent_to_wgs84
    layer, fields, geometry = _vector_source_facts(os.environ['VECTOR_SOURCE'], {}, {}, 'EPSG:4326')
    extent = _extent_to_wgs84([500000, 3000000, 501000, 3001000], 4549)
    return {'layer': layer, 'fields': fields, 'geometry': geometry, 'extent': extent, 'pid': os.getpid()}
@api_server.app.route('/probe-vector-exchange/<format_name>')
def probe_vector_exchange(format_name):
    from workflow_engine import execute_single_operator
    plan = {'schema_version': 'addp.workflow.access-plan/v1', 'source': {
        'kind': 'file', 'format': format_name, 'access': {'method': 'mounted_path',
        'path': str(Path(os.environ['VECTOR_SOURCE']).parent / ('sites.' + format_name))}}}
    def invoke(name, **params):
        result = execute_single_operator('vector_dataset.' + name, {'access_plan': plan, **params})
        assert result['status'] == 'success', result.get('error')
        return result['result']
    inspected = invoke('inspect')
    layer = inspected['container']['children'][0]['name']
    opened = invoke('read_open', protocol='gdal.vector-batch/v1', layer=layer)
    rows = invoke('read_batch', protocol='gdal.vector-batch/v1', layer=layer, offset=0, limit=2)['rows']
    invoke('read_close', protocol='gdal.vector-batch/v1', layer=layer)
    return {'pid': os.getpid(), 'count': len(rows), 'srid': opened['spatial'].get('srid'),
            'name': rows[0].get('Name', rows[0].get('name'))}
def register():
    with build_opener(ProxyHandler({})).open('http://127.0.0.1:' + os.environ['PORT'] + '/health') as r:
        Path(os.environ['REGISTRATION']).write_text(json.dumps({'health': r.status, 'pid': os.getpid()}))
api_server.register_to_system_with_retry = register
'''
    # Install the test-only routes when the worker imports the application.
    # The real api_server.py master remains free of GIS imports before fork.
    script = '''
import importlib.abc, importlib.machinery, runpy, sys
from gunicorn.arbiter import Arbiter
import dotenv
def unexpected_dotenv(*args, **kwargs):
    raise AssertionError('native runtime must not reload credentials')
dotenv.find_dotenv = dotenv.load_dotenv = unexpected_dotenv
original_spawn = Arbiter.spawn_worker
def spawn_worker(self):
    assert not any(name in sys.modules for name in ('api_server', 'osgeo.gdal', 'pyproj'))
    return original_spawn(self)
Arbiter.spawn_worker = spawn_worker
class Probe(importlib.abc.MetaPathFinder, importlib.abc.Loader):
    def find_spec(self, fullname, path=None, target=None):
        if fullname != 'api_server': return None
        spec = importlib.machinery.PathFinder.find_spec(fullname, path)
        self.loader = spec.loader
        spec.loader = self
        return spec
    def create_module(self, spec): return None
    def exec_module(self, module):
        self.loader.exec_module(module)
        exec(PROBE, {})
sys.meta_path.insert(0, Probe())
runpy.run_path('api_server.py', run_name='__main__')
'''.replace('PROBE', repr(probe))
    env = dict(os.environ, ADDP_DEV_ENV_READY='1', PORT=str(port), WORKFLOW_BIND_HOST='127.0.0.1', REGISTRATION=str(registration), VECTOR_SOURCE=str(vector_source),
               SYSTEM_URL='http://127.0.0.1:1', GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET='')
    opener = build_opener(ProxyHandler({}))
    log = tmp_path / 'server.log'
    with log.open('w') as stream:
        process = _native_process.start([sys.executable, '-c', script], cwd=Path(__file__).parent,
                                   env=env, stdout=stream, stderr=subprocess.STDOUT)
        try:
            deadline = time.monotonic() + 30
            while not registration.exists() and time.monotonic() < deadline:
                assert process.poll() is None, log.read_text()
                time.sleep(.1)
            assert registration.exists(), log.read_text()
            evidence = json.loads(registration.read_text())
            assert evidence['health'] == 200
            responses = [json.loads(opener.open(f'http://127.0.0.1:{port}/probe-state', timeout=3).read()) for _ in range(3)]
            assert [r['count'] for r in responses] == [1, 2, 3]
            assert {r['pid'] for r in responses} == {evidence['pid']}
            # Gunicorn forks a worker on Linux and in product images. Native
            # macOS uses the no-fork Werkzeug server because NumPy can fail
            # during initialization in a macOS fork child.
            if sys.platform == 'darwin':
                assert evidence['pid'] == process.pid
            else:
                assert evidence['pid'] != process.pid
            for format_name in exchange_sources:
                exchange = json.loads(opener.open(f'http://127.0.0.1:{port}/probe-vector-exchange/{format_name}', timeout=30).read())
                assert exchange == {'pid': evidence['pid'], 'count': 1, 'name': '长沙',
                                    'srid': None if format_name == 'topojson' else 4326}
            native = json.loads(opener.open(f'http://127.0.0.1:{port}/probe-vector-crs', timeout=15).read())
            assert native['pid'] == evidence['pid']
            assert native['fields'] == {'name': 'String'}
            assert native['geometry'] == '_ogr_geometry_'
            assert 100 < native['extent'][0] < native['extent'][2] < 130
            assert 20 < native['extent'][1] < native['extent'][3] < 40
            after_native = json.loads(opener.open(f'http://127.0.0.1:{port}/probe-state', timeout=3).read())
            assert after_native == {'pid': evidence['pid'], 'count': 4}
        finally:
            process.terminate()
            process.wait(timeout=15)
        assert process.returncode == 0, log.read_text()


def test_native_failure_diagnostics_are_emitted_before_the_next_test(tmp_path):
    import sys
    from pathlib import Path
    from operators import _native_process
    (tmp_path / 'conftest.py').write_text(Path(__file__).with_name('conftest.py').read_text())
    (tmp_path / 'test_diagnostic_probe.py').write_text(
        "def test_first():\n    assert False, 'NATIVE_SENTINEL_FAILURE'\n"
        "def test_later():\n    print('NATIVE_LATER_TEST_RAN', flush=True)\n")
    result = _native_process.run(
        [sys.executable, '-m', 'pytest', '-q', '-s', '--tb=short', str(tmp_path)],
        cwd=Path(__file__).parent, capture_output=True, text=True, timeout=30)
    assert result.returncode == 1, result.stdout + result.stderr
    marker = 'NATIVE TEST FAILURE '
    assert marker in result.stdout, result.stdout + result.stderr
    assert result.stdout.index(marker) < result.stdout.index('NATIVE_LATER_TEST_RAN')
    assert 'test_diagnostic_probe.py::test_first' in result.stdout
    assert result.stdout.index('NATIVE_SENTINEL_FAILURE') < result.stdout.index('NATIVE_LATER_TEST_RAN')
    assert '1 failed, 1 passed' in result.stdout


@pytest.mark.parametrize('stage', ['setup', 'call', 'teardown'])
def test_native_distributed_failure_diagnostics_precede_the_next_report(tmp_path, stage):
    import sys
    from pathlib import Path
    from operators import _native_process
    source = Path(__file__).with_name('conftest.py').read_text()
    source += '''
def pytest_sessionstart(session):
    global probe_terminal
    probe_terminal = session.config.pluginmanager.getplugin('terminalreporter')

@pytest.hookimpl(specname='pytest_runtest_logreport')
def pytest_probe_later_report(report):
    if report.when == 'call' and report.passed and report.nodeid.endswith('::test_later') and probe_terminal is not None:
        probe_terminal.write_line('NATIVE_LATER_REPORT_RAN')
'''
    source += f'''
@pytest.fixture
def failed_stage():
    if {stage!r} == 'setup':
        pytest.fail('NATIVE_SENTINEL_FAILURE')
    yield
    if {stage!r} == 'teardown':
        pytest.fail('NATIVE_SENTINEL_FAILURE')
'''
    (tmp_path / 'conftest.py').write_text(source)
    (tmp_path / 'test_diagnostic_probe.py').write_text(
        f"def test_first(failed_stage):\n    assert {stage!r} != 'call', 'NATIVE_SENTINEL_FAILURE'\n"
        "def test_later():\n    pass\n")
    result = _native_process.run(
        [sys.executable, '-m', 'pytest', '-q', '-n', '1', '--dist', 'worksteal',
         '--max-worker-restart', '0', '--tb=short', str(tmp_path)],
        cwd=Path(__file__).parent, capture_output=True, text=True, timeout=30)
    assert result.returncode == 1, result.stdout + result.stderr
    marker = 'NATIVE TEST FAILURE '
    assert marker in result.stdout, result.stdout + result.stderr
    assert f'::test_first [{stage}]' in result.stdout
    assert result.stdout.index(marker) < result.stdout.index('NATIVE_LATER_REPORT_RAN')
    assert result.stdout.index('NATIVE_SENTINEL_FAILURE') < result.stdout.index('NATIVE_LATER_REPORT_RAN')
    expected = '1 failed, 1 passed' if stage == 'call' else '1 error'
    assert expected in result.stdout


def test_real_metrics_listener_declares_runtime_and_stops_with_worker(tmp_path):
    import os
    from pathlib import Path
    import queue
    import runpy
    import shutil
    import socket
    import ssl
    import subprocess
    import sys
    import threading
    from datetime import datetime
    from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
    from urllib.error import URLError
    from urllib.request import HTTPSHandler, ProxyHandler, build_opener
    from uuid import UUID

    from operators import _native_process

    claims = queue.Queue()
    registered = threading.Event()

    class SystemFixture(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def reply(self, status, value=None):
            body = json.dumps(value).encode() if value is not None else b''
            self.send_response(status)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def body(self):
            return self.rfile.read(int(self.headers['Content-Length']))

        def do_POST(self):
            raw = self.body()
            if self.path == '/api/v1/system/oauth/token' and b'context_type=platform' in raw:
                self.reply(200, {'access_token':'addp_at_fixture_token','token_type':'Bearer','expires_in':180})
            elif self.path == '/api/v1/system/runtime/engines' and self.headers.get('Authorization') == 'Bearer addp_at_fixture_token':
                assert json.loads(raw)['engine_type'] == 'geopython_workflow'
                registered.set()
                self.reply(202, {'engine_id':36})
            else:
                self.reply(403)

        def do_PUT(self):
            value = json.loads(self.body())
            if (registered.is_set() and self.path == '/api/v1/system/runtime/engines/36/metrics'
                    and self.headers.get('Authorization') == 'Bearer addp_at_fixture_token'):
                claims.put(value)
                self.reply(204)
            else:
                self.reply(403)

    repo = Path(__file__).resolve().parents[2]
    runpy.run_path(str(repo/'common-python/tests/test_httpmetrics.py'))['pki'](tmp_path)
    tls = tmp_path/'source-tls'
    tls.mkdir(mode=0o700)
    for name in ('ca.crt','server.crt','server.key'):
        shutil.copy2(tmp_path/name, tls/name)
    with socket.socket() as a, socket.socket() as b:
        a.bind(('127.0.0.1',0))
        b.bind(('127.0.0.1',0))
        port, source_port = a.getsockname()[1], b.getsockname()[1]
    endpoint = f'https://127.0.0.1:{source_port}/metrics'
    fixture = ThreadingHTTPServer(('127.0.0.1',0), SystemFixture)
    thread = threading.Thread(target=fixture.serve_forever, daemon=True)
    thread.start()
    env = dict(os.environ, PORT=str(port), WORKFLOW_BIND_HOST='127.0.0.1',
               SYSTEM_URL=f'http://127.0.0.1:{fixture.server_port}',
               ADDP_GEOPYTHON_METRICS_ENDPOINT=endpoint, ADDP_GEOPYTHON_METRICS_LISTEN=f'127.0.0.1:{source_port}',
               ADDP_GEOPYTHON_METRICS_TLS_DIR=str(tls), ADDP_GEOPYTHON_METRICS_CONTAINER_PORT='')
    log = tmp_path/'geo-metrics-worker.log'
    context = ssl.create_default_context(cafile=str(tls/'ca.crt'))
    no_cert = build_opener(ProxyHandler({}), HTTPSHandler(context=context))
    # This child models a service launcher, so provision its test identity locally.
    script = """
import os, runpy
assert 'GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET' not in os.environ
os.environ['GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET'] = 'disposable-credential-for-metrics-fixture'
runpy.run_path('api_server.py', run_name='__main__')
"""
    with log.open('w') as stream:
        process = _native_process.start([sys.executable, '-c', script], cwd=Path(__file__).parent,
                                        env=env, stdout=stream, stderr=subprocess.STDOUT)
        try:
            claim = claims.get(timeout=45)
            assert claim['endpoint'] == endpoint and str(UUID(claim['instance_id'])) == claim['instance_id']
            assert datetime.fromisoformat(claim['started_at']).tzinfo is not None
            with pytest.raises((OSError, URLError)):
                no_cert.open(endpoint, timeout=4)
            context.load_cert_chain(tmp_path/'client.crt', tmp_path/'client.key')
            collector = build_opener(ProxyHandler({}), HTTPSHandler(context=context))
            with collector.open(endpoint, timeout=4) as response:
                metrics = dict(row.split() for row in response.read(8192).decode().splitlines())
            assert float(metrics['addp_geopython_effective_cpu_cores']) > 0
            assert int(metrics['addp_geopython_memory_limit_bytes']) > 0
            assert metrics['addp_geopython_raster_running'] == metrics['addp_geopython_raster_waiting'] == '0'
            assert metrics['addp_geopython_raster_admission_enabled'] == '0'
            assert 'addp_geopython_raster_running_limit' not in metrics
            assert 'addp_geopython_raster_waiting_limit' not in metrics
            assert claims.get(timeout=38) == claim
        except (AssertionError, queue.Empty) as exc:
            raise AssertionError(log.read_text()) from exc
        finally:
            process.terminate()
            process.wait(timeout=15)
            fixture.shutdown()
            fixture.server_close()
            thread.join(timeout=3)
    assert process.returncode == 0, log.read_text()
    with pytest.raises(URLError):
        collector.open(endpoint, timeout=4)
