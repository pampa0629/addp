#!/usr/bin/env python3
"""Owned Redis persistence, real mTLS source and failure/stop/restart proof."""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import socket
import ssl
import subprocess
import tempfile
import time
import traceback
import urllib.error
import urllib.request
from unittest import mock

ROOT=Path(__file__).resolve().parents[2]
spec=importlib.util.spec_from_file_location('redis_metrics_probe',ROOT/'scripts/infra/redis-metrics.py')
module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
PROJECT=os.environ.get('ADDP_REDIS_T2_PROJECT','')
if not PROJECT.startswith('addp-redis-t2-') or os.environ.get('ADDP_REDIS_OBSERVATION_T2')!='1':
    raise SystemExit('Redis lifecycle proof requires the standard isolated gate')
COMPOSE=['docker','compose','--profile','redis-observation','--profile','valkey-core','-p',PROJECT,'-f',str(ROOT/'scripts/test/docker-compose.redis-t2.yml')]


tls_spec=importlib.util.spec_from_file_location('redis_tls_fixture',ROOT/'scripts/test/metrics-source-fixture.py')
tls_fixture=importlib.util.module_from_spec(tls_spec);tls_spec.loader.exec_module(tls_fixture)
command,certificates,context,request=tls_fixture.command,tls_fixture.certificates,tls_fixture.context,tls_fixture.request


def ready(port,ctx):
    deadline=time.monotonic()+15
    diagnosis='no response'
    while True:
        try:
            status,body=request(port,ctx)
            if status==200 and 'addp_redis_memory_allocated_bytes ' in body:return body
            diagnosis='HTTP '+str(status)
        except (OSError,urllib.error.URLError) as error:
            cause=getattr(error,'reason',error)
            diagnosis=type(cause).__name__
            if isinstance(cause,ssl.SSLError):diagnosis+=':'+str(cause.reason)
            if isinstance(cause,ssl.SSLCertVerificationError):diagnosis+=':'+str(cause.verify_code)
        if time.monotonic()>=deadline:raise AssertionError('owned Redis source did not become readable ['+diagnosis+']')
        time.sleep(.1)


def assert_clean(docker,manager):
    for args in (['ps','-aq'],['network','ls','-q']):
        if docker.run([*args,'--filter','label=com.docker.compose.project='+manager.project]).strip():raise AssertionError('owned Redis source residue')
    if docker.run(['volume','ls','-q','--filter','name=^'+manager.config_volume+'$']).strip():raise AssertionError('owned Redis source volume residue')


def probe(scope,service,provider,docker,root,tls):
    with socket.socket() as sock:sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
    state=root/service
    factory=lambda:module.Database(docker,scope,PROJECT,ROOT/'scripts/test',os.environ['BUSINESS_REDIS_ADMIN_PASSWORD'],
                                   service=service,provider=provider)
    manager=module.Lifecycle(docker,scope,state,factory,project=PROJECT+'-metrics-'+service)
    env={'ADDP_REDIS_METRICS_ENABLED':'true','ADDP_REDIS_METRICS_LISTEN':f'127.0.0.1:{port}','ADDP_REDIS_METRICS_TLS_DIR':str(tls)}
    ctx=context(root)
    def discovered():
        database=factory()
        current={database.identity:('redis',{'container_id':database.identity,'started_at':database.facts['started_at'],'status':'running'})}
        # Only substitute the disposable namespace; the production collector
        # reads actual Docker facts and uses its unchanged validation path.
        with mock.patch.object(module.inventory,'redis_metrics_project',return_value=manager.project):
            return module.inventory.redis_metrics(lambda *args:docker.run(list(args)),scope,current)
    initial=factory()
    if initial.cli(['SET','addp:observation:preserve','retained'])!='OK':raise AssertionError('disposable marker failed')
    try:
        manager.run('up',env)
        saved=module.decode(module.private.read(state/'owner.json',0o600)[0]);password=saved['password']
        peer_scope='business' if scope=='infra' else 'infra'
        peer_state=root/(service+'-peer-build');peer_state.mkdir()
        peer=module.Lifecycle(docker,peer_scope,peer_state,lambda:None,project=manager.project+'-peer')
        assert peer.image()==saved['image'], 'peer build replaced installed image identity'
        manager.container_source().installed_image(saved['image'])
        body=ready(port,ctx)
        for metric in ('connect_started_timestamp_seconds', 'connect_seconds', 'ping_seconds'):
            matches = re.findall(r'^addp_redis_source_' + metric + r' (\S+)$', body, re.M)
            if scope == 'infra':
                assert len(matches) == 1 and float(matches[0]) > 0, metric
            else:
                assert not matches, metric
        if discovered()!={'state':'available','endpoint':f'https://127.0.0.1:{port}/metrics','container_id':factory().identity,'started_at':factory().facts['started_at']}:raise AssertionError('actual Redis source discovery failed')
        if password in body or os.environ['BUSINESS_REDIS_ADMIN_PASSWORD'] in body or 'run_id' in body:raise AssertionError('secret or raw identity escaped metrics')
        epoch=re.search(r'counter_epoch="([0-9a-f]{64})"',body)
        if not epoch:raise AssertionError('counter runtime identity absent')
        for bad in (context(root,client=False),context(root,wrong=True)):
            try: request(port,bad)
            except (OSError,urllib.error.URLError):pass
            else:raise AssertionError('unauthenticated/wrong-purpose client accepted')
        for path,method in [('/health','GET'),('/metrics?target=redis','GET'),('/metrics','POST')]:
            status,value=request(port,ctx,path,method)
            if status!=404 or 'addp_redis_' in value:raise AssertionError('extra source endpoint opened')
        ids=docker.run(['ps','-q','--filter','label=com.docker.compose.project='+manager.project]).split()
        if len(ids)!=1:raise AssertionError('unexpected long-lived source process')
        detail=module.decode(docker.run(['inspect','--format','{{json .}}',ids[0]]))
        if (detail['Config'].get('Env') or []) and os.environ['BUSINESS_REDIS_ADMIN_PASSWORD'] in json.dumps(detail['Config']['Env']):raise AssertionError('admin secret entered source environment')
        if not detail['HostConfig']['ReadonlyRootfs'] or detail['HostConfig']['Privileged'] or detail['Config']['User']!='65532:65532':raise AssertionError('source privilege drift')
        if any(m['Destination']=='/data' or m.get('Type')=='bind' for m in detail['Mounts']):raise AssertionError('source received Redis data or host directory')
        before=(state/'owner.json').read_bytes(); record=factory().record(); account=factory().account()
        with mock.patch.object(manager,'transition',side_effect=AssertionError('recovery attempted account mutation')), mock.patch.object(manager,'image',side_effect=AssertionError('recovery attempted image build')):
            if manager.run('recover',env)!='healthy; source unchanged':raise AssertionError('healthy source was not reused')
            if docker.run(['ps','-q','--filter','label=com.docker.compose.project='+manager.project]).split()!=ids:raise AssertionError('healthy source was rebuilt')
            docker.run(['stop',ids[0]])
            if 'source recovered' not in manager.run('recover',env):raise AssertionError('stopped source did not recover')
            ready(port,ctx)
            current_source=docker.run(['ps','-q','--filter','label=com.docker.compose.project='+manager.project]).strip()
            docker.run(['rm','-f',current_source])
            if 'source recovered' not in manager.run('recover',env):raise AssertionError('missing source did not recover')
            ready(port,ctx)
        if (state/'owner.json').read_bytes()!=before or factory().record()!=record or factory().account()!=account:raise AssertionError('source recovery changed private state or Redis ACL')
        current_source=docker.run(['ps','-q','--filter','label=com.docker.compose.project='+manager.project]).strip()
        command(COMPOSE+['stop',service])
        try:manager.run('recover',env)
        except ValueError:pass
        else:raise AssertionError('recovery started a stopped Redis database')
        if docker.run(['ps','-q','--filter','label=com.docker.compose.project='+manager.project]).strip()!=current_source:raise AssertionError('rejected recovery changed source')
        command(COMPOSE+['restart',service])
        current=factory();deadline=time.monotonic()+15
        while True:
            try:
                if current.cli(['PING'])=='PONG':break
            except ValueError:pass
            if time.monotonic()>=deadline:raise AssertionError('owned Redis did not restart')
            time.sleep(.1)
        if discovered()!={'state':'unavailable'}:raise AssertionError('old source remained eligible after database restart')
        after=ready(port,ctx)
        if epoch.group(1) in after:raise AssertionError('Redis restart mixed counter generations')
        if current.cli(['GET','addp:observation:preserve'])!='retained':raise AssertionError('Redis restart lost data')
        account=current.account();p=manager.plan(saved['image'],saved)
        if not module.matches(account,p['password_hash'],True):raise AssertionError('observer ACL did not persist across restart')
        if 'source recovered' not in manager.run('recover',env):raise AssertionError('same-container restart did not restore source')
        if module.decode(module.private.read(state/'owner.json',0o600)[0])['password']!=password:raise AssertionError('restart rotated credential')
        ready(port,ctx)
        if discovered().get('state')!='available':raise AssertionError('reapplied source did not restore discovery')
        manager.run('down',env);assert_clean(docker,manager)
        if discovered()!={'state':'not_deployed'}:raise AssertionError('stopped source remained discovered')
        if not module.matches(factory().account(),p['password_hash'],False):raise AssertionError('observer not disabled')
        command(COMPOSE+['restart',service]);current=factory()
        deadline=time.monotonic()+15
        while True:
            try:
                if current.cli(['PING'])=='PONG':break
            except ValueError:pass
            if time.monotonic()>=deadline:raise AssertionError('owned stopped Redis did not restart')
            time.sleep(.1)
        if not module.matches(current.account(),p['password_hash'],False):raise AssertionError('disabled ACL did not persist')
        before=(state/'owner.json').read_bytes(); record=current.record()
        try:manager.run('recover',env)
        except ValueError:pass
        else:raise AssertionError('recovery enabled a disabled observer')
        assert_clean(docker,manager)
        if (state/'owner.json').read_bytes()!=before or factory().record()!=record:raise AssertionError('rejected recovery changed disabled state')
        manager.run('up',env);ready(port,ctx)
        before=(state/'owner.json').read_bytes()
        source_ids=docker.run(['ps','-aq',*module.sources.group.filters(manager.project,{manager.container_source().service})]).split()
        broken=dict(env,ADDP_REDIS_METRICS_TLS_DIR=str(root/'missing'))
        try:manager.run('up',broken)
        except (ValueError,OSError):pass
        else:raise AssertionError('invalid TLS material accepted')
        assert (state/'owner.json').read_bytes()==before, 'preparation failure changed account'
        assert docker.run(['ps','-aq',*module.sources.group.filters(manager.project,{manager.container_source().service})]).split()==source_ids, 'preparation failure replaced source'
        ready(port,ctx)
        if factory().cli(['GET','addp:observation:preserve'])!='retained':raise AssertionError('optional failure changed business data')
        manager.run('down',env);assert_clean(docker,manager)
        # A corrupt optional observer record must never prevent base Redis auth.
        database=factory();disabled=database.record()
        database.replace_record(disabled,'invalid observer record\n')
        command(COMPOSE+['restart',service]);database=factory()
        deadline=time.monotonic()+15
        while True:
            try:
                if database.cli(['PING'])=='PONG':break
            except ValueError:pass
            if time.monotonic()>=deadline:raise AssertionError('corrupt observer blocked base Redis auth')
            time.sleep(.1)
        if database.account() is not None or database.cli(['GET','addp:observation:preserve'])!='retained':raise AssertionError('corrupt observer changed base account or business data')
        try:manager.run('up',env)
        except ValueError:pass
        else:raise AssertionError('corrupt observer was adopted')
        assert_clean(docker,manager)
        database.replace_record('invalid observer record\n',disabled)
        command(COMPOSE+['restart',service])
        deadline=time.monotonic()+15
        while True:
            try:
                if module.matches(factory().account(),p['password_hash'],False):break
            except ValueError:pass
            if time.monotonic()>=deadline:raise AssertionError('restored owned record did not reload')
            time.sleep(.1)
        manager.run('down',env)
        print(f'Redis lifecycle T2 {scope}/{provider}: read-only recovery/reuse, stopped database/observer rejection, mTLS, discovery, restart persistence, runtime generation, stop and zero-residue cleanup passed',flush=True)
    finally:
        try:manager.run('down',env)
        finally:manager.stop_sources();assert_clean(docker,manager)


def provider_cutover(docker, root, tls):
    project = PROJECT + '-provider-switch'
    metrics_project = project + '-metrics'
    password = os.environ['BUSINESS_REDIS_ADMIN_PASSWORD']
    models = ['compose', '--env-file', '/dev/null', '-p', project,
              '-f', str(ROOT/'scripts/test/docker-compose.system-infra-configuration-t2.yml')]
    overlay = ['-f', str(ROOT/'scripts/infra/valkey-platform.yml')]
    fixture_env = {'ADDP_INFRA_GATE_PASSWORD': password,
                   'ADDP_INFRA_GATE_MANAGER_PASSWORD': os.environ['BUSINESS_REDIS_READER_PASSWORD']}
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    env = dict(os.environ, REDIS_PASSWORD=password, ADDP_REDIS_METRICS_ENABLED='true',
               ADDP_REDIS_METRICS_LISTEN=f'127.0.0.1:{port}', ADDP_REDIS_METRICS_TLS_DIR=str(tls))
    original = dict(env, ADDP_INFRA_CACHE_PROVIDER='redis', ADDP_REDIS_METRICS_STATE_DIR=str(root/'before-switch'))
    selected = dict(env, ADDP_INFRA_CACHE_PROVIDER='valkey', ADDP_REDIS_METRICS_STATE_DIR=str(root/'after-switch'))
    previous_state = module.state_directory(original, 'infra')/'owner.json'
    current_state = module.state_directory(selected, 'infra')/'owner.json'
    expected_ids = {'docker_engine_id': docker.info['id'], 'project': project, 'service': 'redis'}

    def compose(model, *args):
        return docker.run([*model, *args], timeout=130, extra_env=fixture_env)

    def database(provider):
        return module.Database(docker, 'infra', project, ROOT/'scripts/test', password, provider=provider)

    def redis_state(path):
        return module.decode(module.private.read(path, 0o600)[0])

    def server_version(db, expected):
        info = docker.run(['exec', db.identity, 'sh', '-ec',
                           'REDISCLI_AUTH="$REDIS_PASSWORD" exec redis-cli --raw INFO server'])
        assert info.splitlines().count(expected) == 1, expected

    def observer(db, secret, *args):
        # Observer credentials enter only the isolated client via stdin.
        return docker.run(['exec', '-i', db.identity, 'sh', '-ec',
                           'IFS= read -r REDISCLI_AUTH; export REDISCLI_AUTH; exec redis-cli -e --user addp_infra_observer "$@"',
                           'cutover-observer', *args], input=secret+'\n', check=False)

    ctx = context(root)
    active = original
    with mock.patch.dict(module.inventory.SCOPES, {'infra': (project, ROOT/'scripts/test')}), \
            mock.patch.object(module.inventory, 'redis_metrics_project', return_value=metrics_project):
        source_lifecycle = module.Lifecycle(docker, 'infra', previous_state.parent, lambda: database('redis'))
        try:
            compose(models, 'up', '-d', '--wait', '--wait-timeout', '100', 'redis')
            server_version(database('redis'), 'redis_version:7.4.12')
            module.run('up', 'infra', original)
            ready(port, ctx)
            source_saved = redis_state(previous_state)
            source_volume = database('redis').volume
            assert source_saved['source_key'] == expected_ids and source_saved['volume'] == source_volume
            assert observer(database('redis'), source_saved['password'], 'PING').stdout.strip() == 'PONG'
            module.run('down', 'infra', original)
            assert_clean(docker, source_lifecycle)
            disabled = database('redis')
            assert module.matches(disabled.account(), '', False) and ' reset off\n' in disabled.record()
            assert observer(disabled, source_saved['password'], 'PING').returncode != 0
            frozen = previous_state.read_bytes()
            active = selected
            compose(models + overlay, 'up', '-d', '--wait', '--wait-timeout', '100', '--force-recreate', 'redis')
            target = database('valkey')
            server_version(target, 'valkey_version:8.1.9')
            assert target.identity != disabled.identity and target.volume == project + '_valkey_data'
            assert source_volume == project + '_redis_config_data'
            assert docker.run(['volume', 'inspect', '--format', '{{.Name}}', source_volume]).strip() == source_volume
            assert target.facts['labels']['com.docker.compose.project'] == expected_ids['project']
            assert target.facts['labels']['com.docker.compose.service'] == expected_ids['service']
            assert target.account() is None and target.record() == ''
            try:
                module.run('recover', 'infra', dict(selected, ADDP_REDIS_METRICS_STATE_DIR=original['ADDP_REDIS_METRICS_STATE_DIR']))
            except module.Error as error:
                assert str(error) == 'Redis source private state missing or drifted'
                assert getattr(error, 'observation_stage', '') == 'private-state'
            else:
                raise AssertionError('old observer state was accepted against the new volume')
            assert previous_state.read_bytes() == frozen and target.account() is None and target.record() == ''
            assert_clean(docker, source_lifecycle)
            module.run('up', 'infra', selected)
            installed = redis_state(current_state)
            assert installed['source_key'] == expected_ids and installed['volume'] == target.volume
            assert installed['password'] != source_saved['password'] and installed['owner'] != source_saved['owner']
            assert module.matches(target.account(), hashlib.sha256(installed['password'].encode()).hexdigest(), True)
            for credentials in (context(root, client=False), context(root, wrong=True)):
                try:
                    request(port, credentials)
                except (OSError, urllib.error.URLError):
                    pass
                else:
                    raise AssertionError('Valkey metrics accepted a client without the correct mTLS identity')
            before = ready(port, ctx)
            assert observer(target, installed['password'], 'PING').stdout.strip() == 'PONG'
            assert 'valkey_version:8.1.9' in observer(target, installed['password'], 'INFO', 'server').stdout
            for command_args in [('GET', 'unrelated'), ('CONFIG', 'GET', 'maxmemory'), ('PUBLISH', 'unrelated', 'fixture')]:
                refused = observer(target, installed['password'], *command_args)
                assert refused.returncode and 'NOPERM' in refused.stdout + refused.stderr, command_args[0]
            compose(models + overlay, 'restart', 'redis')
            after = ready(port, ctx)
            epoch = re.search(r'counter_epoch="([0-9a-f]{64})"', before)
            assert epoch and epoch[1] not in after
            restarted = database('valkey')
            assert restarted.volume == target.volume and restarted.identity == target.identity
            assert restarted.facts['started_at'] != target.facts['started_at']
            module.run('recover', 'infra', selected)
            assert redis_state(current_state) == installed
            ready(port, ctx)
            module.run('down', 'infra', selected)
            assert_clean(docker, source_lifecycle)
            disabled_target = database('valkey')
            assert module.matches(disabled_target.account(), '', False) and ' reset off\n' in disabled_target.record()
            assert observer(disabled_target, installed['password'], 'PING').returncode != 0
            assert previous_state.read_bytes() == frozen
            print(f'Redis 7.4.12 -> Valkey 8.1.9 Monitor cutover: {source_volume} -> {target.volume}; '
                  'old account disabled, cross-volume recovery refused, new private state and credential, '
                  'mTLS, command refusals, same-volume restart/recover, and target account disabled PASS', flush=True)
        finally:
            try:
                try:
                    if (module.state_directory(active, 'infra')/'owner.json').exists():
                        module.run('down', 'infra', active)
                finally:
                    source_lifecycle.stop_sources()
                    assert_clean(docker, source_lifecycle)
            finally:
                # Each model owns a different /data volume even after its container is retired.
                try:
                    compose(models + overlay, 'down', '--volumes', '--remove-orphans')
                finally:
                    compose(models, 'down', '--volumes', '--remove-orphans')
                for args in (['ps', '-aq'], ['volume', 'ls', '-q'], ['network', 'ls', '-q']):
                    assert not docker.run([*args, '--filter', 'label=com.docker.compose.project='+project]).strip(), args
                print('Redis Monitor cutover cleanup: zero owned containers, volumes and networks', flush=True)


def main():
    docker=module.deployment.Docker(os.environ)
    with tempfile.TemporaryDirectory(prefix='addp-redis-lifecycle-t2-') as temporary:
        root=Path(temporary).resolve();tls=certificates(root)
        ids=docker.run(['ps','-q','--filter','label=com.docker.compose.project='+PROJECT]).split()
        engine_images={docker.run(['inspect','--format','{{.Image}}',identity]).strip() for identity in ids}
        run=docker.run
        def without_engine_image(args,**kwargs):
            assert not any(image in args for image in engine_images), 'source depends on engine image'
            return run(args,**kwargs)
        with mock.patch.object(docker,'run',side_effect=without_engine_image):
            for scope, service, provider in (('infra','redis-infra','redis'), ('infra','valkey','valkey'),
                                              ('business','redis','redis')):
                probe(scope,service,provider,docker,root,tls)
            def business():
                db = module.Database(docker, 'business', PROJECT, ROOT/'scripts/test',
                                     os.environ['BUSINESS_REDIS_ADMIN_PASSWORD'])
                return db.identity, db.facts['started_at'], db.volume, db.record(), db.account(), db.cli(['GET','addp:observation:preserve'])
            before = business()
            provider_cutover(docker,root,tls)
            assert before[-1] == 'retained' and business() == before, 'Infra cutover changed the Business Redis source'
            print('Redis Monitor cutover preserved Business Redis identity, volume, observer ACL and marker', flush=True)
    print('Redis: real source installation and recovery do not use engine images PASS')
    print('Redis lifecycle T2: zero owned sources and configuration volumes; private temporary files removed')


def failure_reason(error):
    reason = str(error) if isinstance(error, (module.Error, module.private.PrivateStateError, AssertionError)) else type(error).__name__
    # The Docker transport suppresses the original exception. Only report its
    # category, never its command, arguments, paths or captured output.
    if isinstance(error, module.Error) and error.__suppress_context__:
        cause = error.__context__
        if isinstance(cause, subprocess.TimeoutExpired):
            reason += ' [cause=timeout]'
        elif isinstance(cause, OSError):
            reason += ' [cause=os-error]'
        elif isinstance(cause, subprocess.SubprocessError):
            reason += ' [cause=subprocess-error]'
    if getattr(error, 'source_recovery_cleanup_failed', False):
        reason += ' [source-cleanup=failed]'
    return reason


if __name__=='__main__':
    try:main()
    except (AssertionError,ValueError,OSError,KeyError,subprocess.SubprocessError) as error:
        # Raw command/TLS/Redis data and credentials are never printed.
        frames=traceback.extract_tb(error.__traceback__)
        stage=' > '.join(Path(frame.filename).name+':'+str(frame.lineno)+':'+frame.name for frame in frames[-7:])
        raise SystemExit('Redis lifecycle T2 failed ['+stage+']: '+failure_reason(error))
