"""Real native MinIO account lifecycle and denial proof in owned T2 containers."""
from unittest import mock
import importlib.util
from datetime import datetime, timezone
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import socket
import ssl
import sys
import time
import traceback
import urllib.error
import subprocess
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('minio_observation', ROOT/'scripts/infra/minio-observation.py')
M = importlib.util.module_from_spec(spec); spec.loader.exec_module(M)
if os.environ.get('ADDP_MINIO_OBSERVATION_T2') != '1' or re.fullmatch('addp-minio-observation-t2-[a-f0-9]{12}', os.environ.get('T2_MINIO_PROJECT', '')) is None:
    raise SystemExit('MinIO lifecycle proof requires the standard isolated gate')
docker = M.deployment.Docker(os.environ)
project = os.environ['T2_MINIO_PROJECT']
working = ROOT/'scripts/test'
state_root = Path(os.environ['T2_MINIO_STATE'])


tls_spec = importlib.util.spec_from_file_location('minio_source_tls', ROOT/'scripts/test/metrics-source-fixture.py')
tls = importlib.util.module_from_spec(tls_spec); tls_spec.loader.exec_module(tls)


def source(scope):
    return M.sources.Source(docker, scope, state_root/scope/'source', ROOT, 'minio', project+'-metrics', M.Error)


def cleanup_sources():
    failed = False
    for scope in ('infra', 'business'):
        try:
            owned = source(scope); owned.stop()
            for args in (['ps', '-aq',*M.sources.group.filters(owned.project,{owned.service})], ['network', 'ls', '-q','--filter','label=com.docker.compose.project='+owned.project]):
                assert not docker.run(args).strip(), 'owned source residue'
            assert not docker.run(['volume', 'ls', '-q', '--filter', 'name=^'+owned.config_volume+'$']).strip(), 'owned private volume residue'
        except Exception: failed = True
    if failed: raise AssertionError('MinIO source cleanup could not be verified')


if sys.argv[1:] == ['--cleanup']:
    cleanup_sources()
    raise SystemExit(0)
if sys.argv[1:]: raise SystemExit('unexpected MinIO probe argument')


def database(scope):
    prefix = 'T2_MINIO_'+scope.upper()
    return M.Database(docker, project, working, os.environ[prefix+'_USER'], os.environ[prefix+'_PASSWORD'], service='minio-'+scope)


def assert_denied(db, state, command):
    try:
        db.mc(command, observer=state)
    except M.PermissionDenied:
        return
    except M.Error as error:
        raise AssertionError('denial could not be verified for '+command[0]) from error
    raise AssertionError('expected native authorization denial')


def s3(db, access, secret, method, path):
    """Signed real object API; validate native AccessDenied, not a CLI preflight."""
    now = datetime.now(timezone.utc)
    date, stamp = now.strftime('%Y%m%d'), now.strftime('%Y%m%dT%H%M%SZ')
    payload = hashlib.sha256(b'').hexdigest()
    headers = 'host:127.0.0.1:9000\nx-amz-content-sha256:'+payload+'\nx-amz-date:'+stamp+'\n'
    signed = 'host;x-amz-content-sha256;x-amz-date'
    canonical = '\n'.join((method, path, '', headers, signed, payload))
    scope = date+'/us-east-1/s3/aws4_request'
    message = 'AWS4-HMAC-SHA256\n'+stamp+'\n'+scope+'\n'+hashlib.sha256(canonical.encode()).hexdigest()
    key = ('AWS4'+secret).encode()
    for part in (date, 'us-east-1', 's3', 'aws4_request'):
        key = hmac.new(key, part.encode(), hashlib.sha256).digest()
    signature = hmac.new(key, message.encode(), hashlib.sha256).hexdigest()
    auth = 'AWS4-HMAC-SHA256 Credential='+access+'/'+scope+', SignedHeaders='+signed+', Signature='+signature
    config = 'url = "http://127.0.0.1:9000'+path+'"\nrequest = "'+method+'"\n'
    for header in ('Authorization: '+auth, 'x-amz-content-sha256: '+payload, 'x-amz-date: '+stamp):
        config += 'header = '+json.dumps(header)+'\n'
    if method == 'PUT': config += 'data = ""\n'
    db.same()
    raw = docker.run(['exec', '-i', db.identity, 'curl', '--silent', '--show-error', '--max-time', '5',
                      '--write-out', '\n%{http_code}', '--config', '-'], input=config)
    db.same()
    body, status = raw.rsplit('\n', 1)
    code = ET.fromstring(body).findtext('Code') if status != '200' else None
    return int(status), code


def ready(port, ctx):
    deadline = time.monotonic()+15
    while True:
        try:
            status, body = tls.request(port, ctx)
            assert status == 200 and 'addp_minio_uptime_seconds ' in body, 'MinIO source rejected fixed native metrics'
            return body
        except (OSError, urllib.error.URLError):
            if time.monotonic() >= deadline: raise AssertionError('MinIO source listener unavailable') from None
            time.sleep(.1)


def discover_source(scope, manager, expected):
    inv = M.deployment.inventory
    db = database(scope)
    containers = {db.identity: ('minio', {'container_id':db.identity, 'status':'running', 'started_at':db.facts['started_at']})}
    # Only owned fixture project/network selectors differ from standard deployment.
    # All identity, ownership, endpoint and network reads use the actual Docker daemon.
    with mock.patch.object(inv, 'minio_metrics_project', return_value=manager.source.project), mock.patch.dict(inv.SCOPES, {scope:(project, working)}):
        value = inv.minio_metrics(lambda *args: docker.run(list(args)), scope, containers, network_key='default')
    assert value['state'] == expected, 'MinIO exact discovery state rejected'
    if expected == 'available':
        assert value['container_id'] == db.identity and value['started_at'] == db.facts['started_at'], 'MinIO discovery substituted container identity'
    return value


def source_read(scope, manager, environment, context):
    manager.run(True, environment)
    port = int(environment['ADDP_MINIO_METRICS_LISTEN'].rsplit(':', 1)[1])
    body = ready(port, context)
    discovered = discover_source(scope, manager, 'available')
    assert discovered['endpoint'] == f'https://127.0.0.1:{port}/metrics', 'MinIO discovery substituted endpoint'
    state = manager.account.read(); db = database(scope)
    M.bind_source(db, scope, network_key='default')
    assert all(value not in body for value in (state['access_key'], state['secret_key'], db.parent, db.identity, 'permission-fixture', db.address)), 'private source identity escaped'
    assert all(not line or line.startswith('addp_minio_') for line in body.splitlines()), 'unfiltered metric escaped'
    assert re.search(r'addp_minio_drives_online [1-9]', body), 'real health metric missing'
    # Both owned deployments have a non-empty backing disk. Verify what the
    # restricted Monitor identity actually exposes, independently of bucket data.
    capacity = {}
    for field in ('total', 'free'):
        samples = re.findall(rf'^addp_minio_capacity_{field}_bytes (\S+)$', body, re.MULTILINE)
        assert len(samples) == 1, f'{scope} expected one native {field} capacity sample'
        capacity[field] = float(samples[0])
    assert 0 <= capacity['free'] <= capacity['total'] and 0 < capacity['total'] < float('inf'), f'{scope} invalid deployment capacity'
    print(f"MinIO {scope} deployment capacity: total={capacity['total']:.0f}, free={capacity['free']:.0f} bytes", flush=True)
    epoch = re.search(r'counter_epoch="([0-9a-f]{64})"', body)
    assert epoch, 'counter generation missing'
    ids = docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).split()
    assert len(ids) == 1, 'unexpected source process count'
    detail = json.loads(docker.run(['inspect', '--format', '{{json .}}', ids[0]]))
    assert detail['Config']['User'] == '65532:65532' and detail['HostConfig']['ReadonlyRootfs'] and not detail['HostConfig']['Privileged'], 'source privilege changed'
    assert detail['HostConfig']['Memory'] == 128*1024*1024 and detail['HostConfig']['NanoCpus'] == 250000000, 'source resource budget changed'
    assert len(detail['NetworkSettings']['Networks']) == 1, 'source received unrelated network'
    assert len(detail['Mounts']) == 1 and detail['Mounts'][0]['Destination'] == '/source' and not detail['Mounts'][0]['RW'] and detail['Mounts'][0]['Type'] == 'volume', 'source received data or host mounts'
    assert db.config['aliases']['owned']['secretKey'] not in json.dumps(detail['Config']), 'root credential entered source config'
    for line in body.splitlines():
        if '{' in line: assert re.fullmatch(r'addp_minio_[a-z0-9_]+\{counter_epoch="[0-9a-f]{64}"\} [0-9.e+\-]+', line), 'native labels escaped'
    return epoch.group(1), port


def source_contracts(managers, environments, contexts, roots):
    epochs = {}
    # Install both scopes before recovering either: a later build must not
    # orphan the exact image used by the previously installed source.
    installed = {scope:source_read(scope, managers[scope], environments[scope], contexts[scope])
                 for scope in ('infra','business')}
    for scope in ('infra', 'business'):
        manager, environment, ctx = managers[scope], environments[scope], contexts[scope]
        peer = managers['business' if scope=='infra' else 'infra'].source
        peer_ids = docker.run(['ps','-aq',*M.sources.group.filters(peer.project,{peer.service})]).split()
        peer_before = {identity:docker.fact(identity) for identity in peer_ids}
        epoch, port = installed[scope]; epochs[scope] = epoch
        before=(manager.directory/'owner.json').read_bytes()
        ids=docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).split()
        with mock.patch.object(M.Database,'enable',side_effect=AssertionError('recovery attempted account enable')), mock.patch.object(M.Database,'create',side_effect=AssertionError('recovery attempted account creation')), mock.patch.object(manager.source,'build',side_effect=AssertionError('recovery attempted source build')):
            assert manager.recover(environment)=='healthy; source unchanged', 'healthy source not reused'
            assert docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).split()==ids, 'healthy source rebuilt'
            docker.run(['stop',ids[0]])
            assert 'source recovered' in manager.recover(environment), 'stopped source not recovered'
            ready(port,ctx)
            source=docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).strip()
            docker.run(['rm','-f',source])
            assert 'source recovered' in manager.recover(environment), 'missing source not recovered'
            ready(port,ctx)
        assert (manager.directory/'owner.json').read_bytes()==before, 'recovery changed native private account state'
        service='minio-'+scope
        compose=['docker','compose','--project-name',project,'--project-directory',str(working),'-f',str(working/'docker-compose.minio-observation-t2.yml')]
        source=docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).strip()
        subprocess.run([*compose,'stop',service],check=True,stdout=subprocess.DEVNULL)
        try: manager.recover(environment)
        except ValueError: pass
        else: raise AssertionError('recovery started stopped MinIO')
        assert docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).strip()==source, 'rejected recovery changed source'
        subprocess.run([*compose,'up','-d','--no-recreate','--no-build','--wait','--wait-timeout','90',service],check=True,stdout=subprocess.DEVNULL)
        assert 'source recovered' in manager.recover(environment), 'same-container restart not recovered'
        ready(port,ctx); discover_source(scope,manager,'available')
        assert (manager.directory/'owner.json').read_bytes()==before, 'same-container restart changed private account state'
        for bad in (tls.context(roots[scope], client=False), tls.context(roots[scope], wrong=True)):
            try: tls.request(port, bad)
            except (OSError, urllib.error.URLError): pass
            else: raise AssertionError('client certificate boundary failed')
        other = 'business' if scope == 'infra' else 'infra'
        try: tls.request(port, contexts[other])
        except (OSError, urllib.error.URLError): pass
        else: raise AssertionError('foreign source CA accepted')
        for path, method in [('/health', 'GET'), ('/metrics?target=other', 'GET'), ('/metrics?', 'GET'), ('/metrics', 'POST')]:
            status, body = tls.request(port, ctx, path, method)
            assert status == 404 and 'addp_minio_' not in body, 'extra metrics route opened'
        # Disable only the observer, while the source stays up: no stale data.
        manager.account.run(False)
        status, body = tls.request(port, ctx)
        assert status == 503 and 'addp_minio_' not in body, 'disabled native identity retained successful data'
        before=(manager.directory/'owner.json').read_bytes()
        try: manager.recover(environment)
        except ValueError: pass
        else: raise AssertionError('recovery enabled stopped MinIO identity')
        assert (manager.directory/'owner.json').read_bytes()==before, 'recovery changed disabled state'
        manager.account.run(True)
        assert ready(port, ctx), 're-enabled observer failed to recover'
        manager.run(False, environment)
        assert not docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).strip(), 'disabled source remains'
        discover_source(scope, manager, 'not_deployed')
        assert database(scope).probe(M.jwt(manager.account.read()['access_key'], manager.account.read()['secret_key'])) == 403, 'stop left native identity enabled'
        manager.run(True, environment); ready(port, ctx)
        before = (manager.directory/'owner.json').read_bytes()
        current = docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).strip()
        try: manager.run(True, dict(environment, ADDP_MINIO_METRICS_TLS_DIR=str(state_root/'missing-tls')))
        except (ValueError, OSError) as error:
            assert not getattr(error, 'minio_cleanup_failed', False), 'failure compensation was incomplete'
        else: raise AssertionError('missing TLS material accepted')
        assert (manager.directory/'owner.json').read_bytes() == before, 'preparation failure changed installed account'
        assert docker.run(['ps','-aq',*M.sources.group.filters(manager.source.project,{manager.source.service})]).strip() == current, 'preparation failure replaced source'
        ready(port,ctx)
        assert s3(database(scope), database(scope).parent, database(scope).config['aliases']['owned']['secretKey'], 'GET', '/permission-fixture/fixture') == (200, None), 'optional failure changed object service'
        manager.run(True,environment);ready(port,ctx)
        assert {identity:docker.fact(identity) for identity in peer_ids} == peer_before, 'selected-source operations changed peer source'
        print('MinIO '+scope+': shared group peer preserved; read-only reuse/recovery, stopped database/identity rejection, fixed projection, isolated mTLS, native disable -> 503 and failure cleanup PASS', flush=True)
    return epochs


def main():
    roots, contexts, environments, managers = {}, {}, {}, {}
    for scope in ('infra', 'business'):
        root = state_root/(scope+'-tls'); root.mkdir(mode=0o700)
        directory = tls.certificates(root); roots[scope] = root; contexts[scope] = tls.context(root)
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0)); port = sock.getsockname()[1]
        environments[scope] = {'ADDP_MINIO_METRICS_LISTEN': '127.0.0.1:'+str(port), 'ADDP_MINIO_METRICS_TLS_DIR': str(directory)}
        managers[scope] = M.Lifecycle(docker, scope, state_root/scope, lambda scope=scope: database(scope), project+'-metrics', network_key='default')


    states = {}
    for scope in ('infra', 'business'):
        manager = M.AccountLifecycle(scope, state_root/scope, lambda: database(scope))
        db = database(scope)
        db.mc(['mb', 'owned/permission-fixture'])
        db.mc(['cp', '/etc/hostname', 'owned/permission-fixture/fixture'])
        assert s3(db, db.parent, db.config['aliases']['owned']['secretKey'], 'GET', '/permission-fixture/fixture') == (200, None)
        assert s3(db, db.parent, db.config['aliases']['owned']['secretKey'], 'PUT', '/permission-fixture/writer-proof') == (200, None)
        manager.run(True)
        state = manager.read(); states[scope] = state
        invalid = {'root_access': db.parent, 'root_secret': db.config['aliases']['owned']['secretKey'],
                   'access_key': state['access_key'], 'enabled': False, 'policy': {'Action': ['admin:*']}}
        result = docker.run(['exec', '-i', db.identity, 'minio-observation-status'], input=json.dumps(invalid), check=False)
        assert result.returncode == 1 and not result.stdout and result.stderr.strip() == 'MinIO observation status update rejected'
        M.AccountLifecycle.check(db.info(state['access_key']), state)
        assert db.info(state['access_key'])['accountStatus'] == 'on'
        token = M.jwt(state['access_key'], state['secret_key'])
        assert db.probe(token) == 200
        assert db.probe(M.jwt(state['access_key'], state['secret_key'], expired=True)) == 403
        assert db.probe(M.jwt(state['access_key'], 'wrong-secret')) == 403
        for command in [
            ['ls', 'owned/permission-fixture'],
            ['stat', 'owned/permission-fixture/fixture'],
            ['admin', 'user', 'add', 'owned', 'forbidden-user', 'forbidden-password'],
            ['admin', 'user', 'ls', 'owned'],
        ]:
            assert_denied(db, state, command)
        for method, path in [('GET', '/permission-fixture/fixture'), ('PUT', '/permission-fixture/forbidden-object-write')]:
            assert s3(db, state['access_key'], state['secret_key'], method, path) == (403, 'AccessDenied'), 'native S3 authorization was not denied'
        before = (state_root/scope/'owner.json').stat().st_mtime_ns
        manager.run(True)
        assert manager.read() == state
        assert (state_root/scope/'owner.json').stat().st_mtime_ns == before
        manager.run(False)
        assert db.probe(token) == 403
        manager.run(True)
        assert manager.read()['secret_key'] == state['secret_key']
        print('MinIO '+scope+': native metrics allowed; S3/admin denied; expiry/disable/idempotency PASS')

    infra, business = states['infra'], states['business']
    assert database('business').probe(M.jwt(infra['access_key'], infra['secret_key'])) == 403
    assert database('infra').probe(M.jwt(business['access_key'], business['secret_key'])) == 403
    M.AccountLifecycle('infra', state_root/'infra', lambda: database('infra')).run(False)
    assert database('business').probe(M.jwt(business['access_key'], business['secret_key'])) == 200
    M.AccountLifecycle('infra', state_root/'infra', lambda: database('infra')).run(True)
    # Simulate missing engine-image metadata without deleting a shared local
    # image. Every source install/read/recovery below still uses real Docker.
    engine_images={docker.run(['inspect','--format','{{.Image}}',database(scope).identity]).strip()
                   for scope in ('infra','business')}
    run=docker.run
    def without_engine_image(args,**kwargs):
        assert not any(image in args for image in engine_images), 'source depends on engine image'
        return run(args,**kwargs)
    with mock.patch.object(docker,'run',side_effect=without_engine_image):
        epochs = source_contracts(managers, environments, contexts, roots)
    print('MinIO: real source installation and recovery do not use engine images PASS')
    compose = ['docker', 'compose', '--project-name', project, '--project-directory', str(working), '-f', str(working/'docker-compose.minio-observation-t2.yml')]
    # Replace only these two disposable containers; preserve their owned data volumes.
    subprocess.run([*compose, 'up', '-d', '--force-recreate', '--wait', '--wait-timeout', '90'], check=True, stdout=subprocess.DEVNULL)
    for scope, previous in states.items():
        before=(state_root/scope/'owner.json').read_bytes()
        try: managers[scope].recover(environments[scope])
        except ValueError: pass
        else: raise AssertionError('recovery adopted a replacement MinIO container')
        assert (state_root/scope/'owner.json').read_bytes()==before, 'replacement rejection changed account state'
        manager = M.AccountLifecycle(scope, state_root/scope, lambda: database(scope))
        manager.run(True)
        assert manager.read() == previous
        current = database(scope)
        assert s3(current, current.parent, current.config['aliases']['owned']['secretKey'], 'GET', '/permission-fixture/fixture') == (200, None), 'replacement lost owned object'
        epoch, port = source_read(scope, managers[scope], environments[scope], contexts[scope])
        assert epoch != epochs[scope], 'container replacement reused counter generation'
        managers[scope].run(False, environments[scope])
        assert database(scope).probe(M.jwt(previous['access_key'], previous['secret_key'])) == 403
        assert not docker.run(['exec', database(scope).identity, 'sh', '-c', 'find /tmp -maxdepth 1 -name "addp-minio-observation.*" -print']).strip()
    print('MinIO: independent scopes and native account persistence across container replacement PASS')


if __name__ == '__main__':
    try:
        try: main()
        finally: cleanup_sources()
    except (AssertionError, ValueError, OSError, KeyError, subprocess.SubprocessError) as error:
        frames = traceback.extract_tb(error.__traceback__)
        stage = ' > '.join(Path(frame.filename).name+':'+str(frame.lineno)+':'+frame.name for frame in frames[-4:])
        reason = str(error) if isinstance(error, (M.Error, M.private.PrivateStateError, AssertionError)) else type(error).__name__
        raise SystemExit('MinIO source T2 failed ['+stage+']: '+reason)
