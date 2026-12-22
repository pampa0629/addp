"""Real scrape, admission, mTLS, persistence and owned outage checks."""
import json
import hashlib
import ipaddress
import datetime
import math
import os
import re
import ssl
import socket
import shutil
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

WORK = Path(os.environ['METRICS_T2_WORK'])
TLS = Path(os.environ['ADDP_METRICS_TLS_DIR'])
PROJECT = os.environ['METRICS_T2_PROJECT']
FILE = os.environ['METRICS_T2_COMPOSE']
FILES = [FILE]
CDC_KINDS = ("redpanda", "kafka-connect")


def compose(*args, timeout=None, stderr=None):
    flags = [flag for path in FILES for flag in ('-f', path)]
    return subprocess.check_output(['docker', 'compose', '--env-file', '/dev/null', '-p', PROJECT,
                                    *flags, *args], text=True, timeout=timeout, stderr=stderr).strip()


def check_native_cdc():
    """Read actual broker and Connect signals in the owned Compose project."""
    if not re.fullmatch(r'addp-metrics-t2-[0-9a-f]{32}', PROJECT):
        raise RuntimeError('CDC probe requires the owned metrics gate')

    def run(*args, data=None, timeout=8):
        result = subprocess.run(['docker', 'compose', '--env-file', '/dev/null', '-p', PROJECT,
                                 '-f', FILE, 'exec', '-T', *args], input=data, capture_output=True,
                                text=True, timeout=timeout)
        if result.returncode:
            raise RuntimeError(f'CDC fixture command failed for {args[0]} ({result.returncode})')
        return result.stdout.strip()

    def pg(sql):
        return run('postgres', 'psql', '-XAt', '-v', 'ON_ERROR_STOP=1', '-U', 'addp', '-d', 'addp_test', data=sql)

    def kafka(*args, timeout=8):
        return run('cdc-broker', 'rpk', *args, '-X', 'brokers=127.0.0.1:9092', timeout=timeout)

    def connect(path, body=None, *, endpoint=8083):
        args = ['cdc-connect', 'curl', '-fsS', '--max-time', '5']
        if body is not None:
            args += ['-H', 'Content-Type: application/json', '--data-binary', '@-']
        data = run(*args, f'http://127.0.0.1:{endpoint}{path}',
                   data=json.dumps(body) if body is not None else None)
        return json.loads(data)

    def mbean(name, fields):
        data = connect('/jolokia/', dict(type='read', mbean=name, attribute=fields), endpoint=8778)
        return data.get('value') if data.get('status') == 200 else None

    def wait(check, description, seconds=60):
        until = time.monotonic() + seconds
        while time.monotonic() < until:
            try:
                value = check()
                if value:
                    return value
            except (RuntimeError, subprocess.TimeoutExpired):
                pass
            time.sleep(1)
        raise AssertionError(f'CDC fixture timed out: {description}')

    assert pg('SELECT current_database();') == 'addp_test'
    assert connect('/connectors') == [], 'owned fixture must start empty'
    # Only fixture project/service/network selectors differ from the standard lifecycle.
    module = cdc_lifecycle()
    docker = module.deployment.Docker(os.environ)
    before = {}
    for kind, component in (('redpanda','cdc-broker'),('kafka-connect','cdc-connect')):
        env = cdc_environment(module, kind)
        port = int(env[module.PREFIXES[kind]+'_LISTEN'].rsplit(':',1)[1])
        module.run('up','infra',kind,env)
        service = module.sources.group.service(kind,'infra')
        before[kind] = docker.run(['ps','-aq',*module.sources.group.filters(PROJECT,{service})]).strip()
        assert before[kind]
        assert 'source unchanged' in module.run('recover','infra',kind,env)
        assert docker.run(['ps','-aq',*module.sources.group.filters(PROJECT,{service})]).strip() == before[kind]
    source_context = ssl.create_default_context(cafile=str(WORK/'deployment/source-ca.crt'))
    source_context.load_cert_chain(str(WORK/'collector.crt'), str(WORK/'collector.key'))
    source_urls = {name: 'https://' + cdc_environment(module,kind)[module.PREFIXES[kind]+'_LISTEN'] for name,kind in (('cdc-redpanda-source','redpanda'),('cdc-connect-source','kafka-connect'))}

    def source(service, *, path='/metrics'):
        try:
            with urllib.request.urlopen(source_urls[service]+path, context=source_context, timeout=6) as response:
                body = response.read(256*1024+1).decode()
                assert len(body.encode()) <= 256*1024
                assert not any(value in body for value in ('cdc-fixture', 'cdc_source', 'database.password', 'traceback', 'jdbc:'))
                return dict(line.rsplit(' ', 1) for line in body.splitlines())
        except urllib.error.HTTPError as error:
            assert error.read().decode().strip() in ('Metrics source unavailable', 'Metrics request rejected')
            return error.code
        except urllib.error.URLError:
            return None

    empty = wait(lambda: value if isinstance(value := source('cdc-connect-source'), dict) else None, 'empty Connect source')
    assert empty['addp_cdc_connect_connectors'] == '0' and empty['addp_cdc_connect_tasks'] == '0'
    assert 'addp_cdc_connect_source_delay_max_seconds' not in empty
    assert 'addp_cdc_connect_offset_commit_failure_ratio_max' not in empty
    empty_broker = wait(lambda: value if isinstance(value := source('cdc-redpanda-source'), dict) else None, 'empty broker source')
    assert empty_broker['addp_cdc_redpanda_consumer_group_partitions'] == '0'
    assert 'addp_cdc_redpanda_consumer_group_pending_records' not in empty_broker
    assert source('cdc-connect-source', path='/metrics?target=other') == 404
    wrong_client = ssl.create_default_context(cafile=str(WORK/'deployment/source-ca.crt'))
    wrong_client.load_cert_chain(str(TLS/'health.crt'), str(TLS/'health.key'))
    for ctx in (ssl.create_default_context(cafile=str(WORK/'deployment/source-ca.crt')), wrong_client):
        try:
            urllib.request.urlopen(source_urls['cdc-connect-source']+'/metrics', context=ctx, timeout=5)
        except (urllib.error.URLError, ssl.SSLError):
            pass
        else:
            raise AssertionError('CDC source accepted a client without mTLS identity')

    for request in ({'type': 'read', 'mbean': 'java.lang:type=Runtime', 'attribute': 'SystemProperties'},
                    {'type': 'write', 'mbean': 'java.lang:type=Memory', 'attribute': 'Verbose', 'value': True},
                    {'type': 'exec', 'mbean': 'java.lang:type=Memory', 'operation': 'gc'},
                    {'type': 'list'}, {'type': 'search', 'mbean': '*:*'}):
        denied = json.loads(run('cdc-connect', 'curl', '-sS', '--max-time', '5', '-H', 'Content-Type: application/json',
                                '--data-binary', '@-', 'http://127.0.0.1:8778/jolokia/', data=json.dumps(request)))
        assert denied['status'] == 403 and 'value' not in denied, 'JMX whitelist did not reject request'
    pg('CREATE TABLE cdc_fixture (id integer PRIMARY KEY);')
    topic = 'cdc_source.public.cdc_fixture'
    kafka('topic', 'create', topic, '-p', '1', '-r', '1')

    def register(name, prefix, fail=False):
        config = {'connector.class': 'io.debezium.connector.postgresql.PostgresConnector',
                  'tasks.max': '1', 'database.hostname': 'postgres', 'database.port': '5432',
                  'database.user': 'addp', 'database.password': os.environ['METRICS_T2_POSTGRES_PASSWORD'],
                  'database.dbname': 'addp_test', 'topic.prefix': prefix, 'plugin.name': 'pgoutput',
                  'slot.name': name.replace('-', '_'), 'publication.name': prefix,
                  'publication.autocreate.mode': 'filtered', 'table.include.list': 'public.cdc_fixture',
                  'snapshot.mode': 'initial', 'key.converter': 'org.apache.kafka.connect.json.JsonConverter',
                  'value.converter': 'org.apache.kafka.connect.json.JsonConverter',
                  'key.converter.schemas.enable': 'false', 'value.converter.schemas.enable': 'false'}
        if fail:
            config.update({'transforms': 'bad', 'transforms.bad.type': 'org.apache.kafka.connect.transforms.ValueToKey',
                           'transforms.bad.fields': 'missing_fixture_field'})
        assert connect('/connectors', {'name': name, 'config': config})['name'] == name

    def task(name, state):
        status = connect(f'/connectors/{name}/status')
        tasks = status.get('tasks', [])
        return len(tasks) == 1 and tasks[0].get('state') == state

    register('cdc-fixture', 'cdc_source')
    wait(lambda: task('cdc-fixture', 'RUNNING'), 'running connector task')
    stream = 'debezium.postgres:type=connector-metrics,context=streaming,server=cdc_source'
    fields = ['Connected', 'MilliSecondsBehindSource', 'TotalNumberOfEventsSeen', 'MilliSecondsSinceLastEvent']
    wait(lambda: (mbean(stream, fields) or {}).get('Connected') is True, 'streaming MBean and database connection')
    pg('INSERT INTO cdc_fixture VALUES (1);')
    task_metrics = mbean('kafka.connect:type=connector-task-metrics,connector=cdc-fixture,task=0',
                         ['offset-commit-failure-percentage'])
    assert task_metrics and 0 <= task_metrics['offset-commit-failure-percentage'] <= 1
    active = source('cdc-connect-source')
    assert isinstance(active, dict) and active['addp_cdc_connect_streaming_connected'] == '1'
    assert active['addp_cdc_connect_task_states{state="RUNNING"}'] == '1'

    group = 'cdc-metrics-observer'

    def consume():
        return kafka('topic', 'consume', topic, '-g', group, '-o', 'start', '-n', '1', '-f', '%o', timeout=30)

    def lag_is(expected):
        value = kafka('group', 'describe', group, '-t')
        return any(row.split() == [topic, str(expected)] for row in value.splitlines())

    def broker_metrics():
        return run('cdc-broker', 'curl', '-fsS', '--max-time', '5', 'http://127.0.0.1:9644/public_metrics')

    def metric_lag_is(expected):
        metrics = broker_metrics()
        offsets = {}
        for line in metrics.splitlines():
            sample = re.fullmatch(r'(redpanda_kafka_(?:max_offset|consumer_group_committed_offset))\{([^}]+)\} ([0-9.eE+\-]+)', line)
            if not sample or f'redpanda_topic="{topic}"' not in sample[2] or 'redpanda_partition="0"' not in sample[2]:
                continue
            if sample[1].endswith('committed_offset') and f'redpanda_group="{group}"' not in sample[2]:
                continue
            offsets[sample[1]] = float(sample[3])
        end = offsets.get('redpanda_kafka_max_offset')
        committed = offsets.get('redpanda_kafka_consumer_group_committed_offset')
        return end is not None and committed is not None and end - committed == expected

    assert consume() == '0', 'first CDC record offset differs'
    sample = mbean(stream, fields)
    assert type(sample.get('TotalNumberOfEventsSeen')) is int and sample['TotalNumberOfEventsSeen'] >= 1
    assert type(sample.get('MilliSecondsSinceLastEvent')) is int and sample['MilliSecondsSinceLastEvent'] >= 0
    activity_before = sample['TotalNumberOfEventsSeen']
    denied_event = json.loads(run('cdc-connect', 'curl', '-sS', '--max-time', '5', '-H', 'Content-Type: application/json', '--data-binary', '@-', 'http://127.0.0.1:8778/jolokia/', data=json.dumps({'type':'read','mbean':stream,'attribute':'LastEvent'})))
    assert denied_event['status'] == 403 and 'value' not in denied_event, 'JMX exposed event content'
    assert type(sample.get('MilliSecondsBehindSource')) is int and sample['MilliSecondsBehindSource'] >= 0
    delayed = source('cdc-connect-source')
    assert isinstance(delayed, dict) and delayed['addp_cdc_connect_source_delay_connectors'] == '1'
    assert float(delayed['addp_cdc_connect_source_delay_max_seconds']) == sample['MilliSecondsBehindSource'] / 1000
    wait(lambda: lag_is(0), 'first consumer offset commit')
    wait(lambda: metric_lag_is(0), 'native public metrics show no pending record after first commit', seconds=25)
    assert source('cdc-redpanda-source')['addp_cdc_redpanda_consumer_group_pending_records'] == '0'
    pg('INSERT INTO cdc_fixture VALUES (2);')
    wait(lambda: lag_is(1), 'second WAL event creates one pending broker record')
    wait(lambda: (mbean(stream, fields) or {}).get('TotalNumberOfEventsSeen', 0) > activity_before, 'second WAL event advances the exact Connector activity counter')
    print('CDC activity T2: counter progression, event age and LastEvent denial verified', flush=True)
    wait(lambda: metric_lag_is(1), 'native public metrics show one pending record', seconds=25)
    assert source('cdc-redpanda-source')['addp_cdc_redpanda_consumer_group_pending_records'] == '1'
    assert consume() == '1', 'second CDC record offset differs'
    wait(lambda: lag_is(0), 'consumption clears broker lag')
    wait(lambda: metric_lag_is(0), 'native public metrics clear the lag after consumption', seconds=25)
    assert source('cdc-redpanda-source')['addp_cdc_redpanda_consumer_group_pending_records'] == '0'
    metrics = broker_metrics()
    assert len(metrics.encode()) < 1024**2
    for name in ('redpanda_storage_disk_total_bytes', 'redpanda_storage_disk_free_bytes', 'redpanda_cluster_unavailable_partitions'):
        assert re.search(rf'^{name}(?:\{{[^\n]*\}})? [0-9.eE+\-]+$', metrics, re.M), name

    register('cdc-failure', 'cdc_failure', fail=True)
    wait(lambda: task('cdc-failure', 'FAILED'), 'connector task failure on invalid event transform')
    assert task('cdc-fixture', 'RUNNING'), 'other fixture task changed state'
    failed = source('cdc-connect-source')
    assert isinstance(failed, dict) and failed['addp_cdc_connect_task_states{state="FAILED"}'] == '1'
    assert failed['addp_cdc_connect_task_states{state="RUNNING"}'] == '1'
    admission_items = []
    for kind in CDC_KINDS:
        component = module.Component(docker,kind)
        admission_items.append({'docker_engine_id':docker.info['id'],'project':'addp-infra','kind':kind,
            'container_id':component.identity,'started_at':component.facts['started_at'],
            'metrics':{'state':'available','endpoint':'https://'+cdc_environment(module,kind)[module.PREFIXES[kind]+'_LISTEN']+'/metrics',
                       'container_id':component.identity,'started_at':component.facts['started_at']}})
    def verify_admission(expected):
        receipt = WORK/'cdc-admission.json'
        receipt.write_text(json.dumps({'snapshot':{'nodes':[],'module_instances':[], 'infrastructure_components':{'state':'available','items':admission_items}},
            'expected':expected,'ca':str(WORK/'deployment/source-ca.crt'),'certificate':str(WORK/'collector.crt'),'key':str(WORK/'collector.key')}))
        subprocess.run(['make','test-monitor-cdc-admission-t2'],cwd=Path(__file__).resolve().parents[2],
                       env=dict(os.environ,ADDP_CDC_ADMISSION_FILE=str(receipt)),check=True,timeout=180)
    if os.environ.get('ADDP_METRICS_T2_CASE') == 'cdc-native':
        check_native_meilisearch(module, docker, admission_items, verify_admission)
    verify_admission(list(CDC_KINDS))
    compose('stop', 'cdc-connect')
    assert source('cdc-connect-source') == 503, 'upstream failure was masked by stale samples'
    assert isinstance(source('cdc-redpanda-source'), dict), 'Connect outage affected broker source'
    verify_admission(['redpanda'])
    compose('start', 'cdc-connect')
    wait(lambda: isinstance(connect('/connectors'), list), 'Connect API recovers after upstream returns', seconds=90)
    # Docker can allocate a different IP after stop/start. Rebind before reading the protected source.
    assert 'source recovered' in module.run('recover','infra','kafka-connect',cdc_environment(module,'kafka-connect'))
    wait(lambda: isinstance(source('cdc-connect-source'), dict), 'rebound Connect source serves new samples', seconds=25)
    # The identity fixture advances to the new runtime after source recovery.
    component = module.Component(docker,'kafka-connect')
    for item in admission_items:
        if item['kind']=='kafka-connect':
            item['started_at']=component.facts['started_at'];item['metrics']['started_at']=component.facts['started_at']
    verify_admission(['redpanda','kafka-connect'])
    broker_service = module.sources.group.service('redpanda','infra')
    assert docker.run(['ps','-aq',*module.sources.group.filters(PROJECT,{broker_service})]).strip() == before['redpanda']
    targets = []
    for kind in CDC_KINDS:
        component = module.Component(docker,kind)
        targets.append({'targets':['infra-'+kind+'-metrics:9443'],'labels':{
            'addp_monitor_kind':'cdc_resources','addp_source':kind,
            'addp_component_id':str(__import__('uuid').uuid5(__import__('uuid').NAMESPACE_OID,docker.info['id']+'\x00'+PROJECT+'\x00'+kind)),
            'addp_component_container_id':component.identity,
            'addp_component_container_started_at':component.facts['started_at']}})
    (WORK/'cdc-targets.json').write_text(json.dumps(targets))
    print('CDC T2: fixed mTLS sources, JMX read whitelist, empty/missing distinctions, failed task, lag 0→1→0 and independent outage/recovery passed', flush=True)


def cdc_lifecycle():
    if not re.fullmatch(r'addp-metrics-t2-[0-9a-f]{32}', PROJECT): raise RuntimeError('CDC lifecycle requires the owned metrics gate')
    import importlib.util
    spec = importlib.util.spec_from_file_location('cdc_lifecycle_t2', Path(__file__).resolve().parents[1]/'infra/cdc-metrics.py')
    module = importlib.util.module_from_spec(spec); spec.loader.exec_module(module)
    module.deployment.inventory.SCOPES['infra'] = (PROJECT, Path(FILE).parent)
    module.deployment.inventory.metrics_project.PROJECT = PROJECT
    module.NETWORK = 'default'
    component = module.Component
    module.Component = lambda docker,kind: component(docker,kind,service={'redpanda':'cdc-broker','kafka-connect':'cdc-connect','meilisearch':'search-meilisearch'}[kind])
    return module


def cdc_environment(module, kind):
    state = WORK.resolve()/'cdc-state'/kind
    tls = WORK.resolve()/('cdc-tls-'+kind)
    prefix = module.PREFIXES[kind]
    if not tls.exists():
        tls.mkdir(mode=0o700)
        for origin, name in ((WORK/'source-server.crt','server.crt'),(WORK/'source-server.key','server.key'),(WORK/'deployment/source-ca.crt','ca.crt')):
            shutil.copyfile(origin,tls/name); (tls/name).chmod(0o600)
        extension = tls/'extensions'
        extension.write_text('subjectAltName=DNS:infra-'+kind+'-metrics,IP:127.0.0.1\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nauthorityKeyIdentifier=keyid:always\nsubjectKeyIdentifier=hash\n')
        subprocess.run(['openssl','x509','-req','-in',str(WORK/'source-server.csr'),'-CA',str(WORK/'deployment/source-ca.crt'),'-CAkey',str(WORK/'source-ca.key'),'-CAserial',str(WORK/'source-ca.srl'),'-days','1','-extfile',str(extension),'-out',str(tls/'server.crt')],capture_output=True,check=True,timeout=10)
        with socket.socket() as lease:
            lease.bind(('127.0.0.1',0)); port = lease.getsockname()[1]
        (tls/'port').write_text(str(port))
    return dict(os.environ, **{prefix+'_ENABLED':'true', prefix+'_LISTEN':'127.0.0.1:'+(tls/'port').read_text(),
                              prefix+'_STATE_DIR':str(state),prefix+'_TLS_DIR':str(tls)})


def check_native_meilisearch(module, docker, admission_items, verify_admission):
    service = 'search-meilisearch'
    endpoint = 'http://'+compose('port', service, '7700', timeout=5)
    key = os.environ['METRICS_T2_MEILI_KEY']

    def request(path, body=None, *, auth=key):
        req = urllib.request.Request(endpoint+path, data=body,
                                     headers={'Authorization':'Bearer '+auth, 'Content-Type':'application/json'})
        with urllib.request.urlopen(req, timeout=15) as response:
            raw = response.read(128*1024+1)
            assert len(raw) <= 128*1024
            return json.loads(raw)

    def post(path, body):
        return request(path, json.dumps(body, separators=(',', ':')).encode())

    for actions in (['tasks.get','search'], ['tasks.get']):
        credential = post('/keys', {'actions':actions, 'indexes':['*'], 'expiresAt':None})
        env = cdc_environment(module, 'meilisearch')
        env['ADDP_MEILISEARCH_METRICS_KEY_UID'] = credential['uid']
        component = module.Component(docker, 'meilisearch')
        if len(actions) == 1:
            break
        try:
            module.meili_config(component, env)
        except module.Error:
            pass
        else:
            raise AssertionError('broader key passed the deployment boundary')
    reader = credential['key']
    try:
        request('/keys', auth=reader)
    except urllib.error.HTTPError as error:
        assert error.code == 403
    else:
        raise AssertionError('task reader can list keys')

    def eventually(sample, description, seconds=120):
        end = time.monotonic()+seconds
        while time.monotonic() < end:
            value = sample()
            if value:
                return value
            time.sleep(.05)
        raise AssertionError(description)

    module.run('up','infra','meilisearch',env)
    assert 'source unchanged' in module.run('recover','infra','meilisearch',env)
    context = ssl.create_default_context(cafile=str(WORK/'deployment/source-ca.crt'))
    context.load_cert_chain(str(WORK/'collector.crt'), str(WORK/'collector.key'))
    metrics = 'https://'+env['ADDP_MEILISEARCH_METRICS_LISTEN']+'/metrics'

    def source():
        with urllib.request.urlopen(metrics, context=context, timeout=6) as response:
            raw = response.read(4097).decode()
        values = {metric: float(value) for metric, value in (line.split() for line in raw.splitlines())}
        assert set(values) == {'addp_meilisearch_tasks_pending','addp_meilisearch_tasks_oldest_wait_seconds',
                               'addp_meilisearch_tasks_retained_failed','addp_meilisearch_observed_at_seconds'}
        return tuple(values['addp_meilisearch_tasks_'+metric] for metric in ('pending','oldest_wait_seconds','retained_failed'))

    assert source() == (0,0,0)
    started = component.facts['started_at']
    observed = module.deployment.inventory.single_deployment_metrics(
        lambda *args: docker.run(list(args)).strip(), 'infra',
        {component.identity:('meilisearch',{'status':'running','container_id':component.identity,'started_at':started})},
        'meilisearch', PROJECT, network_key='default')
    assert observed == {'state':'available','endpoint':metrics,'container_id':component.identity,'started_at':started}
    claim = {'docker_engine_id':docker.info['id'], 'project':'addp-infra', 'kind':'meilisearch',
             'container_id':component.identity, 'started_at':started, 'metrics':observed}
    admission_items.append(claim)
    verify_admission([*CDC_KINDS,'meilisearch'])

    create = post('/indexes', {'uid':'metrics_fixture','primaryKey':'id'})['taskUid']
    def status(uid):
        return request(f'/tasks/{uid}', auth=reader)['status']
    eventually(lambda: status(create) == 'succeeded', 'fixture index was not created')
    documents = [{'id':i,'text':' '.join(f'term{i*7+j}word' for j in range(7))} for i in range(125000)]
    path = '/indexes/metrics_fixture/documents'
    bulk = post(path, documents)['taskUid']
    small = [post(path,[{'id':125000+i,'text':'queued'}])['taskUid'] for i in range(2)]
    bad = post(path,[{'id':'invalid id/space'}])['taskUid']
    def pending():
        return request('/tasks?statuses=enqueued&limit=1&reverse=true',auth=reader)

    def stable_sample():
        before = pending()
        measured = source()
        after = pending()
        if before['results'] and len(before['results']) == len(after['results']) == 1:
            oldest = before['results'][0]['uid']
            if oldest in small and after['results'][0]['uid'] == oldest and before['total'] == after['total'] == measured[0]:
                assert measured[1] > 0 and measured[2] == 0
                return oldest, measured

    first = eventually(stable_sample, 'no stable real Meilisearch pending task count', seconds=30)
    def growing_wait():
        value = stable_sample()
        if value and value[0] == first[0] and value[1][1] >= first[1][1]+.2:
            return value[1]
    increased = eventually(growing_wait,'oldest task wait did not increase',seconds=20)
    eventually(lambda: all(status(uid)=='succeeded' for uid in [bulk,*small]) and status(bad)=='failed',
               'real indexing tasks did not reach their expected terminal states')
    assert request(f'/tasks/{bad}',auth=reader)['error']['code'] == 'invalid_document_id'
    assert source() == (0,0,1)
    compose('stop',service,timeout=20)
    try:
        source()
    except urllib.error.HTTPError as error:
        assert error.code == 503
    else:
        raise AssertionError('stopped Meilisearch emitted stale metrics')
    verify_admission(list(CDC_KINDS))
    admission_items.pop()
    print(f'Meilisearch T2: tasks.get only; pending={int(increased[0])}, oldest={first[1][1]:.3f}→{increased[1]:.3f}s; drained and failures=1; failed source omitted',flush=True)


if __import__('sys').argv[1:] == ['--cleanup-cdc']:
    module = cdc_lifecycle()
    docker = module.deployment.Docker(os.environ)
    for kind in (*CDC_KINDS, 'meilisearch'):
        state = WORK.resolve()/'cdc-state'/kind
        if state.exists():
            module.run('down','infra',kind,cdc_environment(module,kind))
        source = module.sources.Source(docker,'infra',state,module.ROOT,kind,PROJECT,module.Error)
        assert not docker.run(['ps','-aq',*module.sources.group.filters(PROJECT,{source.service,})]).strip()
        assert not docker.run(['volume','ls','-q','--filter','name=^'+source.config_volume+'$']).strip()
    raise SystemExit(0)


if os.environ.get('ADDP_METRICS_T2_CASE') == 'cdc-native' or __import__('sys').argv[1:] == ['--prepare-cdc']:
    check_native_cdc()
    raise SystemExit(0)


def verify_limited_node_mounts(node, volume, work, root, project):
    """Closed T2 mount proof; never return raw inspect data or host paths."""
    expected_volume = project + '_block-capacity'
    expected_labels = {'com.docker.compose.project': project,
                       'com.docker.compose.service': 'node-exporter',
                       'io.addp.node-metrics.owner': 't2'}
    labels = node.get('Config', {}).get('Labels') or {}
    if any(labels.get(k) != v for k, v in expected_labels.items()):
        raise ValueError('limited_source_owner_mismatch')
    commands = node.get('Config', {}).get('Cmd')
    if (not isinstance(commands, list) or not all(isinstance(arg, str) for arg in commands)
            or [arg for arg in commands if arg.startswith(('--collector.textfile', '--no-collector.textfile'))]
               != ['--no-collector.textfile', '--collector.textfile.directory=/textfile']):
        raise ValueError('limited_source_textfile_not_disabled')
    volume_labels = volume.get('Labels') or {}
    if (volume.get('Name') != expected_volume or volume.get('Driver') != 'local'
            or volume_labels.get('com.docker.compose.project') != project
            or volume_labels.get('com.docker.compose.volume') != 'block-capacity'
            or volume_labels.get('io.addp.node-metrics.owner') != 't2'
            or volume.get('Options') != {'type': 'tmpfs', 'device': 'tmpfs',
                                        'o': 'size=1m,uid=65534,gid=65534,mode=0700'}):
        raise ValueError('limited_source_volume_mismatch')
    mountpoint = volume.get('Mountpoint')
    if not isinstance(mountpoint, str) or not Path(mountpoint).is_absolute() or Path(mountpoint) == Path('/'):
        raise ValueError('limited_source_volume_mountpoint_invalid')
    binds = {'/etc/addp/node-metrics/web.yml': root / 'scripts/infra/node-metrics-web.yml',
             **{'/etc/addp/node-metrics/tls/' + name: work / 'node-tls' / name
                for name in ('ca.crt', 'server.crt', 'server.key')}}
    mounts = node.get('Mounts')
    destinations = set(binds) | {'/textfile'}
    if (not isinstance(mounts, list) or len(mounts) != len(destinations)
            or {m.get('Destination') for m in mounts} != destinations):
        raise ValueError('limited_source_mount_set_mismatch')
    for mount in mounts:
        destination = mount['Destination']
        if mount.get('RW') is not False:
            raise ValueError('limited_source_writable_mount')
        if destination in binds:
            source = mount.get('Source')
            if (mount.get('Type') != 'bind' or not isinstance(source, str)
                    or not Path(source).is_absolute()
                    or Path(source).resolve() != binds[destination].resolve()
                    or mount.get('Propagation') != 'rprivate'):
                error = ValueError('limited_source_bind_mismatch')
                error.binding_diagnostic = {'destination':destination,
                    'bind_type_matches':mount.get('Type') == 'bind',
                    'canonical_source_matches':isinstance(source,str) and Path(source).is_absolute()
                        and Path(source).resolve() == binds[destination].resolve(),
                    'propagation_matches':mount.get('Propagation') == 'rprivate'}
                raise error
        elif (mount.get('Type') != 'volume' or mount.get('Name') != expected_volume
                or mount.get('Driver') != 'local' or mount.get('Source') != mountpoint):
            raise ValueError('limited_source_volume_mount_mismatch')
    return {'bind_count': len(binds), 'volume_count': 1, 'readonly': True,
            'exact_sources': True, 'owned_tmpfs_volume': True, 'textfile_disabled': True}


def inspect_limited_node_mounts(node):
    volumes = json.loads(subprocess.check_output(
        ['docker', 'volume', 'inspect', PROJECT + '_block-capacity'], text=True, timeout=5))
    if len(volumes) != 1:
        raise ValueError('limited_source_volume_count_mismatch')
    try:
        return verify_limited_node_mounts(node, volumes[0], WORK, Path(__file__).resolve().parents[2], PROJECT)
    except ValueError as error:
        if hasattr(error,'binding_diagnostic'):
            print('Metrics T2: limited source binding comparison '+json.dumps(error.binding_diagnostic,sort_keys=True),flush=True)
        raise



def port(service, internal):
    return compose('port', service, str(internal)).rsplit(':', 1)[1]


state = json.loads(subprocess.check_output(['docker', 'inspect', compose('ps', '-q', 'prometheus')], text=True))[0]
engine = json.loads(subprocess.check_output(['docker', 'info', '--format', '{{json .}}'], text=True))
desktop_transport = __import__('platform').system() == 'Darwin' and engine['OperatingSystem'] == 'Docker Desktop'
process_loopback_ports = []
assert state['Config']['User'] == '65534:65534'
assert state['HostConfig']['ReadonlyRootfs']
assert state['HostConfig']['CapDrop'] == ['ALL']
assert not state['HostConfig']['Privileged']
assert state['HostConfig']['NanoCpus'] == 1_000_000_000
assert state['HostConfig']['Memory'] == 2 * 1024**3

context = ssl.create_default_context(cafile=str(TLS / 'ca.crt'))
context.load_cert_chain(str(TLS / 'health.crt'), str(TLS / 'health.key'))
base = 'https://localhost:' + port('prometheus', 9090)
source = 'https://localhost:' + port('metrics-source', 9443)
control = 'https://localhost:' + port('gateway-control', 9444)
deployment = Path(os.environ['ADDP_METRICS_DEPLOYMENT_DIR'])
original_metrics = (WORK / 'source/metrics').read_text()
source_context = ssl.create_default_context(cafile=str(deployment / 'source-ca.crt'))
source_context.load_cert_chain(str(deployment / 'collector.crt'), str(deployment / 'collector.key'))


def get(url, ctx=context):
    with urllib.request.urlopen(url, context=ctx, timeout=5) as response:
        return response.read()


def api(path):
    data = json.loads(get(base + '/api/v1/' + path))
    assert data['status'] == 'success', data
    return data['data']


def query(expression, *, at=None):
    params = {'query': expression}
    if at is not None:
        params['time'] = at
    return api('query?' + urllib.parse.urlencode(params))['result']


def block_source_snapshot(query_fn, instance, node_id, at):
    """Prove one owned successful scrape at the exact whole-second Go query time."""
    labels = '{job="addp_nodes",addp_node_id=' + json.dumps(node_id) + ',instance=' + json.dumps(instance) + '}'
    up = 'up' + labels
    success = 'addp_block_capacity_success' + labels
    expression = ('timestamp(' + up + ') and (' + up + ' == 1) and (' + success + ' == 1)'
                  ' and (timestamp(' + up + ') == timestamp(' + success + '))')
    rows = query_fn(expression, at=at)
    if len(rows) != 1:
        return None
    try:
        evaluated, sampled = map(float, rows[0]['value'])
    except (KeyError, TypeError, ValueError):
        return None
    if evaluated != at or not math.isfinite(sampled) or not 0 < sampled <= at:
        return None
    return {'query_at': at, 'scrape_at': sampled}


def job_is_up(job, expected):
    rows = query('up{job="' + job + '"}')
    return len(rows) == 1 and rows[0]['value'][1] == expected


def self_sample_ready():
    # A fresh TSDB reports zero disk usage in its first self scrape. Observe the
    # owned WAL after ingestion, at whole-second precision as in the Go query.
    at = int(time.time())
    for metric in ('process_resident_memory_bytes', 'prometheus_tsdb_wal_storage_size_bytes'):
        rows = query(metric + '{job="prometheus"}', at=at)
        if len(rows) != 1 or not float(rows[0]['value'][1]) > 0:
            return False
    return job_is_up('prometheus', '1')


def eventually(check, label, seconds=65):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            if check():
                print('Metrics T2: ' + label, flush=True)
                return
        except (urllib.error.URLError, TimeoutError, ConnectionError):
            pass
        time.sleep(1)
    raise AssertionError('Timed out: ' + label)


def rejected(url, ctx):
    try:
        get(url, ctx)
    except (urllib.error.URLError, ssl.SSLError, ConnectionError):
        return
    raise AssertionError('Unauthenticated access accepted: ' + url)


def tls_failure_kind(error, verify_code=None):
    """Classify without returning any part of an endpoint or peer message."""
    text=str(error).lower()
    if verify_code==9:return 'certificate_not_yet_valid'
    if verify_code==10:return 'certificate_expired'
    if verify_code in (62,64) or any(word in text for word in ('hostname mismatch','ip address mismatch','certificate is valid for','ip sans','cannot validate certificate for')):
        return 'certificate_name_mismatch'
    if any(word in text for word in ('unknown authority','local issuer certificate','self-signed certificate','self signed certificate')):
        return 'certificate_untrusted'
    if 'expired or is not yet valid' in text:return 'certificate_time_invalid'
    if 'expired' in text:return 'certificate_expired'
    if 'not yet valid' in text:return 'certificate_not_yet_valid'
    if 'certificate required' in text or "didn't provide a certificate" in text:return 'peer_certificate_required'
    if 'bad certificate' in text or 'certificate unknown' in text:return 'peer_certificate_rejected'
    if any(word in text for word in ('certificate','tls','ssl')):return 'tls_unknown'
    if 'timeout' in text or 'deadline' in text or isinstance(error,TimeoutError):return 'timeout'
    if 'connection' in text or isinstance(error,ConnectionError):return 'connection'
    code=re.search(r'\b([45][0-9]{2})\b',text)
    return 'http_'+code[1] if code else 'other' if text else 'none'


def source_certificate_readiness(context):
    """Two distinct verified handshakes, each with one absolute 5s budget."""
    assert context.check_hostname and context.verify_mode==ssl.CERT_REQUIRED, 'source_tls_verification_required'
    publication=json.loads((WORK/'source-tls-publication.json').read_text())
    assert set(publication)=={'atomic_identity_changed','same_second_mtime','prior_leaf_sha256','expected_leaf_sha256'}, 'source_tls_publication_invalid'
    assert type(publication['same_second_mtime']) is bool and all(re.fullmatch('[0-9a-f]{64}',publication[key]) for key in ('prior_leaf_sha256','expected_leaf_sha256')), 'source_tls_publication_invalid'
    expected=hashlib.sha256(ssl.PEM_cert_to_DER_cert((WORK/'source-server-final.crt').read_text())).hexdigest()
    assert publication['atomic_identity_changed'] is True and publication['expected_leaf_sha256']==expected, 'source_tls_publication_invalid'
    groups=json.loads((WORK/'source/discovery.json').read_text())
    address=groups[0]['targets'][0]
    source_ip=str(ipaddress.IPv4Address(address.rsplit(':',1)[0]))
    assert address==source_ip+':9443', 'source_tls_discovery_invalid'
    published_port=int(port('metrics-source',9443))
    proof={'publication':publication,'checks':[],'passed':False}
    def publish():
        pending=WORK/'source-tls-proof.pending'
        pending.write_text(json.dumps(proof,sort_keys=True));pending.replace(WORK/'source-tls-proof.json')
    for stage,name in (('localhost_leaf','localhost'),('source_ip',source_ip)):
        began=time.monotonic();deadline=began+5
        result={'stage':stage,'status':'failed','error_kind':'other'}
        try:
            with socket.create_connection(('127.0.0.1',published_port),timeout=5) as raw:
                remaining=deadline-time.monotonic()
                if remaining<=0:raise TimeoutError()
                raw.settimeout(remaining)
                with context.wrap_socket(raw,server_hostname=name) as secured:
                    leaf=secured.getpeercert(binary_form=True)
            if time.monotonic()>=deadline:raise TimeoutError()
            result['leaf_sha256']=hashlib.sha256(leaf).hexdigest()
            if result['leaf_sha256']!=expected:
                result['error_kind']='certificate_fingerprint_mismatch'
            else:
                result.update(status='passed',error_kind='none')
        except Exception as error:
            verify_code=getattr(error,'verify_code',None)
            result['error_kind']=tls_failure_kind(error,verify_code)
            if type(verify_code) is int and 0<=verify_code<=1000:result['verify_code']=verify_code
        result['duration_seconds']=round(time.monotonic()-began,6)
        proof['checks'].append(result);publish()
        print('Metrics T2: source TLS readiness '+json.dumps(result,sort_keys=True),flush=True)
        if result['status']!='passed':raise AssertionError('source_tls_readiness_failed')
    proof['passed']=True;publish()


def finish_public_preflight():
    if os.environ.get('ADDP_METRICS_T2_CASE')!='mtls-preflight':return
    assert not compose('ps','-aq','python-http-agent','python-http-copilot'), 'preflight_started_python_source'
    assert not list((WORK/'source').glob('process-*.json.requests')), 'preflight_started_go_business_source'
    print('Metrics T2: public mTLS preflight passed; zero business requests; stopping before source stages',flush=True)
    raise SystemExit(0)


# Gateway control listener runs in the bounded T2 fixture container.
forwarder = json.loads(subprocess.check_output(['docker', 'inspect', compose('ps', '-q', 'gateway-control')], text=True))[0]
assert forwarder['Config']['User'] == '65534:65534'
assert forwarder['HostConfig']['ReadonlyRootfs'] and forwarder['HostConfig']['CapDrop'] == ['ALL']
assert not forwarder['HostConfig']['Privileged']
assert forwarder['HostConfig']['NanoCpus'] == 250_000_000
assert forwarder['HostConfig']['Memory'] == 128 * 1024**2
assert all(not m['RW'] for m in forwarder['Mounts'])
control_context = ssl.create_default_context(cafile=str(deployment / 'control-ca.crt'))
control_anonymous = ssl.create_default_context(cafile=str(deployment / 'control-ca.crt'))
rejected(control + '/api/v1/monitor/platform/metrics_discovery', control_anonymous)
control_context.load_cert_chain(str(deployment / 'control-client.crt'), str(deployment / 'control-client.key'))
for path, method, expected in (('/metrics', 'GET', 404),
                               ('/api/v1/system/oauth/token', 'GET', 405),
                               ('/api/v1/monitor/platform/metrics_discovery', 'POST', 405),
                               ('/api/v1/monitor/platform/metrics_discovery?x=1', 'GET', 400),
                               ('/api/v1/monitor/platform/metrics_discovery', 'GET', 401)):
    request = urllib.request.Request(control + path, method=method)
    try:
        urllib.request.urlopen(request, context=control_context, timeout=5)
    except urllib.error.HTTPError as error:
        assert error.code == expected, (path, error.code)
    else:
        raise AssertionError('Control forwarder accepted forbidden request')
print('Metrics T2: private TLS forwarding rejects paths, methods, queries and anonymous discovery', flush=True)

source_certificate_readiness(source_context)
assert get(base + '/-/ready')
assert get(source + '/metrics', source_context)
anonymous = ssl.create_default_context(cafile=str(TLS / 'ca.crt'))
wrong = ssl.create_default_context(cafile=str(TLS / 'ca.crt'))
wrong.load_cert_chain(str(WORK / 'untrusted.crt'), str(WORK / 'untrusted.key'))
for url in (base + '/-/ready', base + '/api/v1/query?query=up'):
    rejected(url, anonymous)
    rejected(url, wrong)
rejected(base.replace('https:', 'http:') + '/-/ready', anonymous)
source_anonymous = ssl.create_default_context(cafile=str(deployment / 'source-ca.crt'))
source_health = ssl.create_default_context(cafile=str(deployment / 'source-ca.crt'))
source_health.load_cert_chain(str(TLS / 'health.crt'), str(TLS / 'health.key'))
rejected(source + '/metrics', source_anonymous)
rejected(source + '/metrics', source_health)
print('Metrics T2: anonymous, foreign client CA and plaintext rejected', flush=True)
# Prove exact owned mounts before destructive fixture phases; later repeat on
# the recreated limited source. A failure elsewhere cannot hide an unsafe mount.
if os.environ.get('ADDP_METRICS_T2_CASE') == 'host-resources':
    initial_node = json.loads(subprocess.check_output(
        ['docker', 'inspect', compose('ps', '-q', 'node-exporter')], text=True, timeout=5))[0]
    initial_mount_proof = inspect_limited_node_mounts(initial_node)
    print('Metrics T2: initial source mount proof ' + json.dumps(initial_mount_proof, sort_keys=True), flush=True)

# Evaluate fixed-counter semantics first, before the longer discovery/outage cycle.
def check_resource_windows():
    import runpy
    backend = Path(__file__).resolve().parents[2] / 'monitor/backend'
    binary = WORK / 'resource-windows.test'
    environment = dict(os.environ, GOWORK='off')
    selection = '^TestIntegrationMetrics(CPUWindow|ProcessWindow|HTTPWindow|DiskWindow|DiskIOWindow|NetworkWindow|Filesystem|FilesystemInodes|BlockCapacity|FrontendSamples)$'
    if os.environ.get('ADDP_METRICS_T2_CASE') == 'block-capacity': selection = '^TestIntegrationMetricsBlockCapacity$'
    print('Metrics window T2: build test binary (preparation limit 180s)', flush=True)
    receipt = os.environ.get('ADDP_HTTP_BUDGET_RECEIPT')
    compile_go = runpy.run_path(str(Path(__file__).with_name('metrics-http-budget.py')))['run_owned_compile']
    compile_go(Path(receipt) if receipt else None, 'resource_windows',
               ['go', 'test', '-c', './internal/resourcequery', '-o', str(binary)],
               backend, environment, timeout=180)
    print('Metrics window T2: execute prepared checks (Go/process limit 60s)', flush=True)
    subprocess.run([str(binary), '-test.run=' + selection,
                    '-test.count=1', '-test.timeout=60s', '-test.v'],
                   cwd=backend / 'internal/resourcequery',
                   env=dict(environment, ADDP_METRICS_QUERY_INTEGRATION='1'),
                   check=True, timeout=60)
    return binary

def prepare_resource_pressure(work, backend, environment):
    binary = work / 'resource-pressure.test'
    print('Resource pressure T2: build test binary (preparation limit 180s)', flush=True)
    subprocess.run(['go', 'test', '-c', './internal/service', '-o', str(binary)],
                   cwd=backend, env=environment, check=True, timeout=180)
    return binary


def check_resource_pressure(binary, backend, environment, *, source_down):
    timeout = 30 if source_down else 90
    if source_down:
        environment = dict(environment, ADDP_RESOURCE_RULE_SOURCE_DOWN='1')
    print(f'Resource pressure T2: execute prepared test (execution limit {timeout}s)', flush=True)
    subprocess.run([str(binary), '-test.run=^TestIntegrationMetricsResourcePressureEvidence$',
                    '-test.count=1', f'-test.timeout={timeout}s', '-test.v'],
                   cwd=backend / 'internal/service', env=environment, check=True, timeout=timeout)


original_discovery = (WORK / 'source/discovery.json').read_text()
def discovery_text(text):
    pending = WORK / 'source/discovery.pending'
    pending.write_text(text)
    pending.replace(WORK / 'source/discovery.json')


resource_window_binary = check_resource_windows()

if os.environ.get('ADDP_METRICS_T2_CASE') in ('all', 'block-capacity'):
    sampler_id = compose('ps', '-q', 'block-capacity')
    sampler = json.loads(subprocess.check_output(['docker', 'inspect', sampler_id], text=True))[0]
    assert sampler['Config']['User'] == '65534:65534'
    assert sampler['HostConfig']['ReadonlyRootfs'] and sampler['HostConfig']['CapDrop'] == ['ALL']
    assert sampler['HostConfig']['NetworkMode'] == 'none' and not sampler['HostConfig']['Privileged']
    assert sampler['HostConfig']['PidMode'] != 'host'
    assert all(m['Destination'] in ('/sampler.py', '/textfile') for m in sampler['Mounts'])
    assert all(not m['RW'] for m in sampler['Mounts'] if m['Destination'] != '/textfile')
    node_base = 'https://localhost:' + port('node-exporter', 9100)
    eventually(lambda: b'addp_block_capacity_success 1' in get(node_base + '/metrics', source_context), 'managed block capacity succeeds')
    proof = json.loads(compose('exec', '-T', 'block-capacity', 'python3', '-B', '-c',
        "import json,runpy,platform;from pathlib import Path;m=runpy.run_path('/sampler.py');b,r=m['snapshot'](Path('/sys'),Path('/proc'),platform.release());print(json.dumps({n+':'+k:v for n,k,v in r}))"))
    assert len(proof) <= 100
    current_node = json.loads(subprocess.check_output(['docker', 'inspect', compose('ps', '-q', 'node-exporter')], text=True))[0]
    instance = next(iter(current_node['NetworkSettings']['Networks'].values()))['IPAddress'] + ':9100'
    block_projection = json.loads(original_discovery)
    block_projection[0]['targets'] = [instance]
    expected_discovery = json.dumps(block_projection)
    discovery_text(expected_discovery)
    try:
        eventually(lambda: bool(query('up{job="addp_nodes",instance="' + instance + '"} == 1')), 'real block exporter is scraped')
    except AssertionError:
        targets = api('targets')['activeTargets']
        nodes = [target for target in targets if target.get('labels', {}).get('job') == 'addp_nodes']
        report = {'stage': 'block-source-readiness',
                  'host_file_current': json.loads((WORK/'source/discovery.json').read_text()) == block_projection,
                  'container_file_current': json.loads(compose('exec','-T','metrics-source','cat','/source/discovery.json')) == block_projection, 'active_node_targets': len(nodes),
                  'matching_instance_targets': sum(target.get('labels', {}).get('instance') == instance for target in nodes),
                  'source_leaf_matches_ip': False,
                  'targets': [{'matches_instance': target.get('labels', {}).get('instance') == instance,
                               'health': target.get('health') if target.get('health') in ('up','down','unknown') else 'unknown',
                               'error_kind': tls_failure_kind(target.get('lastError',''))} for target in nodes]}
        try:
            request = urllib.request.Request(control + '/api/v1/monitor/platform/metrics_discovery', headers={'Authorization':'Bearer addp_at_t2_native_oauth'})
            with urllib.request.urlopen(request, context=control_context, timeout=5) as response:
                report['http_sd_body_current'] = json.loads(response.read()) == block_projection
            requests = (WORK/'source/requests.log').read_text()
            report['sd_200'] = requests.count('GET /api/v1/monitor/platform/metrics_discovery 200')
            report['sd_304'] = requests.count('GET /api/v1/monitor/platform/metrics_discovery 304')
            report['sd_401'] = requests.count('GET /api/v1/monitor/platform/metrics_discovery 401')
        except (OSError,ValueError,ssl.SSLError): report['http_sd_body_current'] = False
        try:
            import ipaddress
            certificate = ssl._ssl._test_decode_cert(str(WORK / 'node-tls/server.crt'))
            report['source_leaf_matches_ip'] = ('IP Address', str(ipaddress.ip_address(instance.rsplit(':',1)[0]))) in certificate.get('subjectAltName', ())
        except (OSError,ValueError,ssl.SSLError): pass
        print('Metrics T2: bounded block readiness diagnostic ' + json.dumps(report, sort_keys=True), flush=True)
        raise
    # Readiness and the Go consumer must use the same whole-second instant.
    # A current-time query can see the first fractional scrape while floor(now) cannot.
    snapshot = None
    def block_snapshot_ready():
        global snapshot
        snapshot = block_source_snapshot(query, instance, block_projection[0]['labels']['addp_node_id'], int(time.time()))
        return snapshot is not None
    eventually(block_snapshot_ready, 'managed capacity frame reaches the fixed query instant')
    print('Metrics T2: bounded block snapshot ' + json.dumps(snapshot, sort_keys=True), flush=True)
    query_env = dict(os.environ, GOWORK='off', ADDP_METRICS_QUERY_INTEGRATION='1',
        MONITOR_PROMETHEUS_URL=base, MONITOR_PROMETHEUS_CA_FILE=str(TLS / 'ca.crt'),
        MONITOR_PROMETHEUS_CLIENT_CERT_FILE=str(WORK / 'query-tls/client.crt'), MONITOR_PROMETHEUS_CLIENT_KEY_FILE=str(WORK / 'query-tls/client.key'),
        ADDP_METRICS_QUERY_NODE_ID=block_projection[0]['labels']['addp_node_id'], ADDP_METRICS_QUERY_INSTANCE=instance,
        ADDP_BLOCK_CAPACITY_QUERY_AT=str(snapshot['query_at']), ADDP_BLOCK_CAPACITY_EXPECTED=json.dumps(proof))
    subprocess.run(['go', 'test', './internal/resourcequery', '-run', '^TestIntegrationMetricsBlockCapacitySource$', '-count=1', '-v'],
        cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=query_env, check=True, timeout=120)
    discovery_text(original_discovery)
    print('Metrics T2: managed read-only block capacity, native device values, mTLS, fixed query and source time passed', flush=True)
    if os.environ.get('ADDP_METRICS_T2_CASE') == 'block-capacity': raise SystemExit(0)

flags = api('status/flags')
assert flags['storage.tsdb.retention.time'] == '1w', flags
assert flags['storage.tsdb.retention.size'] == '10GiB', flags
assert flags['query.timeout'] == '5s', flags
assert flags['query.max-concurrency'] == '8', flags
assert flags['web.enable-admin-api'] == 'false', flags
assert flags['web.enable-lifecycle'] == 'false', flags
assert flags['web.enable-remote-write-receiver'] == 'false', flags
config = api('status/config')['yaml']
sweep = os.environ.get('ADDP_METRICS_T2_CASE') == 'target-budget' and os.environ.get('ADDP_METRICS_T2_CAPACITY_SWEEP') == '1'
target_limit = '128' if sweep else os.environ.get('ADDP_METRICS_TARGET_LIMIT', '12')
for value in ('scrape_interval: 15s', 'scrape_timeout: 5s', 'sample_limit: 20000', 'body_size_limit: 10MiB',
              'label_limit: 20', 'label_name_length_limit: 128', 'label_value_length_limit: 512',
              'refresh_interval: 30s', 'target_limit: ' + target_limit, 'client_id: addp-prometheus',
              'context_type: platform', 'audience: addp.api', 'follow_redirects: false'):
    assert value in config, (value, config)


def valid_sample():
    data = query('addp_fixture_resource_bytes{job="addp_nodes"}')
    if len(data) != 1 or data[0]['value'][1] != '4096':
        return False
    labels = data[0]['metric']
    expected = {'addp_node_id': '11111111-1111-4111-8111-111111111111',
                'addp_monitor_kind': 'host_resources', 'addp_source': 'node_exporter'}
    return (labels.get('exported_job') == 'spoof'
            and all(labels.get(key) == value for key, value in expected.items())
            and not any((re.fullmatch(r'(exported_)*addp_.*', key) and key not in expected)
                        or key.startswith(('__meta_', '__tmp_')) for key in labels))


def fixture_file_diagnostic(name):
    # Closed test-owned names; no endpoints, labels, contents or stderr escape.
    if name not in ('metrics', 'discovery.json'):
        raise ValueError('unsupported_fixture_file')
    host = {'state': 'read_error', 'read_bytes': None, 'prefix_sha256': None}
    try:
        with (WORK / 'source' / name).open('rb') as stream:
            value = stream.read(65537)
        host.update(state='oversized' if len(value) > 65536 else 'readable', read_bytes=len(value),
                    prefix_sha256=hashlib.sha256(value).hexdigest())
    except FileNotFoundError:
        host['state'] = 'missing'
    except PermissionError:
        host['state'] = 'denied'
    except OSError:
        pass
    source = {'state': 'unavailable', 'regular_file_visible': None, 'readable': None}
    script = 'path="/source/$1"; if [ -f "$path" ]; then printf "1 "; else printf "0 "; fi; if [ -r "$path" ]; then printf "1"; else printf "0"; fi'
    try:
        raw = compose('exec', '-T', 'metrics-source', 'sh', '-ec', script, '_', name,
                      timeout=5, stderr=subprocess.PIPE)
        if raw in ('0 0', '0 1', '1 0', '1 1'):
            source.update(state='observed', regular_file_visible=raw[0] == '1', readable=raw[2] == '1')
    except subprocess.TimeoutExpired:
        source['state'] = 'timeout'
    except (subprocess.CalledProcessError, OSError):
        pass
    print('Metrics T2: owned fixture file ' + json.dumps({'file': name, 'host': host, 'source': source}, sort_keys=True), flush=True)


def fixture_scrape_diagnostic():
    # Fixed shapes only: do not log target URLs, OAuth configuration or raw
    # scrape errors (which can contain endpoints or credentials).
    rows = query('addp_fixture_resource_bytes{job="addp_nodes"}')
    diagnostic = {'fixture_series_count': len(rows), 'fixture_value_matches':
                  len(rows) == 1 and rows[0]['value'][1] == '4096', 'targets': []}
    for target in api('targets?state=active')['activeTargets']:
        if target.get('labels', {}).get('job') != 'addp_nodes':
            continue
        error = target.get('lastError', '').lower()
        kind = tls_failure_kind(error)
        diagnostic['targets'].append({'health': target.get('health') if target.get('health') in
                                      ('up', 'down', 'unknown') else 'unknown', 'error_kind': kind})
    failures = query('prometheus_sd_http_failures_total')
    diagnostic['http_sd_failure_observed'] = any(float(row['value'][1]) > 0 for row in failures)
    print('Metrics T2: initial scrape diagnostic ' + json.dumps(diagnostic, sort_keys=True), flush=True)


try:
    eventually(valid_sample, 'real mTLS scrape and controlled job label')
except AssertionError:
    fixture_scrape_diagnostic()
    raise
# Scrape jobs have independent initial offsets; fixture readiness is not self readiness.
eventually(self_sample_ready, 'center self scrape with resident memory and persisted WAL bytes')
assert job_is_up('addp_nodes', '1')
subprocess.run([str(resource_window_binary), '-test.run=^TestIntegrationMetricsCollectionHealthSource$', '-test.v', '-test.timeout=15s'],
               check=True, timeout=20,
               env=dict(os.environ, ADDP_METRICS_QUERY_INTEGRATION='1', MONITOR_PROMETHEUS_URL=base,
                        MONITOR_PROMETHEUS_CA_FILE=str(TLS / 'ca.crt'),
                        MONITOR_PROMETHEUS_CLIENT_CERT_FILE=str(WORK / 'query-tls/client.crt'),
                        MONITOR_PROMETHEUS_CLIENT_KEY_FILE=str(WORK / 'query-tls/client.key')))
finish_public_preflight()
if os.environ.get('ADDP_METRICS_T2_CASE') == 'target-budget':
    from concurrent.futures import ThreadPoolExecutor

    tiers = (64, 96, 128) if sweep else (34, 36, 38)
    limit = tiers[-1]
    address = json.loads(original_discovery)[0]['targets'][0].rsplit(':', 1)[0]
    sources = WORK / 'source'
    for kind, size in [('host', 640), ('engine', 24), ('worker', 4)]:
        (sources / f'budget-{kind}.prom').write_text('addp_fixture_resource_bytes{addp_component_id="spoof",addp_component_container_id="spoof"} 4096\n' + ''.join(
            f'addp_fixture_{kind}_signal{{slot="{slot}"}} {slot}\n' for slot in range(size)))

    def publish_http(tick):
        # A bounded replay of counters and the Go SDK bucket grid. Different
        # routes carry successful and failed traffic, and some have slow tails.
        metric = 'http_server_request_duration_seconds'
        buckets = ['0.005', '0.01', '0.025', '0.05', '0.075', '0.1', '0.25', '0.5', '0.75', '1', '2.5', '5', '7.5', '10', '+Inf']
        lines = ['addp_fixture_resource_bytes 4096', f'addp_http_server_requests_total {tick * 33 * 32}',
                 f'addp_http_server_failures_total {tick * 32}']
        for route in range(32):
            for status, rate, bucket in [(200, 32, 4 + route % 4), (503, 1, 9)]:
                count = tick * rate
                labels = f'http_route="/fixture/operation-{route}/:id",http_request_method="GET",http_response_status_code="{status}",url_scheme="http"'
                lines.extend(f'{metric}_bucket{{{labels},le="{le}"}} {count if i >= bucket else 0}' for i, le in enumerate(buckets))
                lines.extend([f'{metric}_count{{{labels}}} {count}', f'{metric}_sum{{{labels}}} {count * float(buckets[bucket])}'])
        pending = sources / 'budget-http.pending'
        pending.write_text('\n'.join(lines) + '\n')
        pending.replace(sources / 'budget-http.prom')

    planned = []
    for index in range(limit - 1):
        identity = f'11111111-1111-4111-8111-{index:012d}'
        if index == 0:
            labels = dict(addp_monitor_kind='host_resources', addp_source='node_exporter', addp_node_id=identity)
        elif index < 7:
            labels = dict(addp_monitor_kind='engine_resources', addp_source='postgres_exporter', addp_deployment_id=identity)
        else:
            labels = dict(addp_monitor_kind='process_resources', addp_source='application', addp_instance_id=identity,
                          addp_module_name=f'fixture-{index}', addp_runtime_role='worker' if index < 12 else 'ingress' if index == 12 else 'backend')
        planned.append({'targets': [f'{address}:{19500 + index}'], 'labels': labels})

    cdc = json.loads((WORK / 'cdc-targets.json').read_text())
    planned[34:34] = cdc

    def within_budget(count):
        planned_instances = {item['targets'][0] for item in planned[:count]}
        samples = query('count_over_time({__name__=~"addp_fixture_resource_bytes|addp_cdc_(connect|redpanda)_observed_at_seconds",job="addp_nodes"}[45s])')
        assert all(not row['metric'].get('addp_component_id') for row in samples if row['metric'].get('addp_monitor_kind') != 'cdc_resources'), 'exporter forged CDC identity'
        return (len(samples) == count and all(int(row['value'][1]) >= 2 for row in samples)
                and {row['metric']['instance'] for row in samples} == planned_instances
                and {row['metric']['instance'] for row in query('up{job="addp_nodes"} == 1')} == planned_instances)

    def scalar(expression):
        rows = query(expression)
        assert len(rows) == 1, expression
        value = float(rows[0]['value'][1])
        assert math.isfinite(value), expression
        return value

    def volume_bytes():
        return int(compose('exec', '-T', 'prometheus', 'du', '-sk', '/prometheus', timeout=5).split()[0]) * 1024

    def query_latency(item):
        expression, interval = item
        end = math.floor(time.time())
        params = {'query': expression}
        if interval:
            params.update(start=end-60, end=end, step=15)
        started = time.monotonic()
        rows = api(('query_range?' if interval else 'query?') + urllib.parse.urlencode(params))['result']
        elapsed = time.monotonic() - started
        values = [float(point[1]) for row in rows for point in (row['values'] if interval else [row['value']])]
        assert len(values) == (5 if interval else 1) and all(math.isfinite(value) and value > 0 for value in values), expression
        return elapsed

    tick = 1
    publish_http(tick)
    scope = '{job="addp_nodes",addp_runtime_role="backend"}'
    requests = f'sum(rate(addp_http_server_requests_total{scope}[1m]))'
    failures = f'sum(rate(addp_http_server_failures_total{scope}[1m]))'
    pressure = 'max(addp_fixture_host_signal{job="addp_nodes"})'
    p95 = f'histogram_quantile(0.95, sum by(le)(rate(http_server_request_duration_seconds_bucket{scope}[1m])))'
    scoped_p95 = p95.replace('addp_runtime_role="backend"', 'addp_runtime_role="backend",addp_module_name="fixture-13"') if sweep else p95
    qualified = []
    for count in tiers:
        discovery_text(json.dumps(planned[:count]))
        eventually(lambda: within_budget(count), f'{count} distinct mTLS targets each have consecutive samples', seconds=90)
        if count == (64 if sweep else 36):
            for target in planned[34:36]:
                identity = target['labels']
                rows = query('addp_cdc_'+('redpanda' if identity['addp_source']=='redpanda' else 'connect')+'_observed_at_seconds{job="addp_nodes"}')
                assert len(rows) == 1
                assert all(rows[0]['metric'].get(key) == value for key,value in identity.items()), 'CDC identity labels were lost or changed'
        # Prime the complete one-minute query range with increasing counters.
        for _ in range(4):
            tick += 1
            publish_http(tick)
            time.sleep(16)
        before = volume_bytes()
        started = time.monotonic()
        latencies = []
        for _ in range(5):
            tick += 1
            publish_http(tick)
            time.sleep(16)
            with ThreadPoolExecutor(max_workers=4) as executor:
                latencies.extend(executor.map(query_latency, [(requests, False), (f'{failures}/{requests}', False), (scoped_p95, True), (pressure, True)]))
            assert within_budget(count), 'target coverage changed during concurrent queries'
        elapsed = time.monotonic() - started
        ingest = scalar('sum(rate(prometheus_tsdb_head_samples_appended_total{job="prometheus"}[1m]))')
        memory = int(compose('exec', '-T', 'prometheus', 'cat', '/sys/fs/cgroup/memory.peak', timeout=5))
        evidence = dict(targets=count, measurement_seconds=round(elapsed, 2),
            active_series=int(scalar('prometheus_tsdb_head_series{job="prometheus"}')),
            samples_per_second=round(ingest, 2), cpu_cores=round(scalar('rate(process_cpu_seconds_total{job="prometheus"}[1m])'), 4),
            cgroup_memory_peak_bytes=memory, volume_growth_bytes=max(0, volume_bytes()-before),
            projected_7d_samples_bytes=math.ceil(ingest * 7 * 86400 * 2),
            max_scrape_seconds=round(scalar('max(max_over_time(scrape_duration_seconds{job="addp_nodes"}[1m]))'), 4),
            p95_query_seconds=round(sorted(latencies)[math.ceil(0.95 * len(latencies))-1], 4),
            max_query_seconds=round(max(latencies), 4))
        evidence['within_disk_headroom'] = evidence['projected_7d_samples_bytes'] < 8 * 1024**3
        if sweep:
            # Product queries use an authorized module or instance scope. Keep
            # the wider diagnostic as evidence of the separate raw query cap.
            try:
                query_latency((p95, True))
                evidence['unscoped_histogram_query'] = 'accepted'
            except urllib.error.HTTPError as failure:
                response = json.loads(failure.read(4096))
                if failure.code != 422 or 'too many samples' not in response.get('error', '').lower():
                    raise
                evidence['unscoped_histogram_query'] = 'sample_budget_exceeded'
        print('Metrics T2: target capacity ' + json.dumps(evidence, sort_keys=True), flush=True)
        assert evidence['cgroup_memory_peak_bytes'] < 1.5 * 1024**3
        assert evidence['volume_growth_bytes'] < 256 * 1024**2
        assert evidence['max_scrape_seconds'] < 2 and evidence['max_query_seconds'] < 2
        if evidence['within_disk_headroom']:
            qualified.append(count)
        elif not sweep:
            raise AssertionError('configured tier exceeded the projected disk budget')
    lifecycle = cdc_lifecycle()
    docker = lifecycle.deployment.Docker(os.environ)
    service = lifecycle.sources.group.service('kafka-connect','infra')
    source_id = docker.run(['ps','-aq',*lifecycle.sources.group.filters(PROJECT,{service})]).strip()
    docker.run(['stop','-t','5',source_id])
    expected = {item['targets'][0] for item in planned[:limit] if item['labels']['addp_source'] != 'kafka-connect'}
    eventually(lambda: {row['metric']['instance'] for row in query('up{job="addp_nodes"} == 1')} == expected,
               f'one CDC source fails independently while the other {limit-1} remain up')
    assert 'source recovered' in lifecycle.run('recover','infra','kafka-connect',cdc_environment(lifecycle,'kafka-connect'))
    eventually(lambda: within_budget(limit), 'CDC source recovers alongside unchanged fixture targets', seconds=90)
    discovery_text(json.dumps(planned))

    def over_budget():
        targets = [row for row in api('targets')['activeTargets'] if row['labels']['job'] == 'addp_nodes']
        return (len(targets) == limit + 1 and all(row['health'] == 'down' and 'target_limit exceeded' in row['lastError'].lower()
                                          for row in targets))

    eventually(over_budget, f'{limit+1} targets exceed the Prometheus job limit')
    discovery_text(json.dumps(planned[:limit]))
    eventually(lambda: within_budget(limit), f'{limit} targets recover within the deployment budget', seconds=90)
    print('Metrics T2: largest tier within sampled budget ' + str(max(qualified)), flush=True)
    raise SystemExit(0)
initial_sample_time = query('addp_fixture_resource_bytes{job="addp_nodes"}')[0]['value'][0]
# Write atomically without replacing the bind-mounted source directory.
def source_text(text):
    pending = WORK / 'source/pending'
    pending.write_text(text)
    pending.replace(WORK / 'source/metrics')


def exceeded():
    targets = api('targets')['activeTargets']
    item = next(t for t in targets if t['labels']['job'] == 'addp_nodes')
    return item['health'] == 'down' and 'sample limit' in item['lastError'].lower()

source_text(''.join(f'addp_fixture_overflow{{index="{i}"}} {i}\n' for i in range(20001)))
try:
    eventually(exceeded, 'sample overflow is a visible scrape failure')
except AssertionError:
    fixture_file_diagnostic('metrics')
    try:
        targets = api('targets')['activeTargets']
        print('Metrics T2: overflow diagnostic ' + json.dumps({
            'targets': [{'health': item.get('health'),
                         'sample_limit_error': 'sample limit' in item.get('lastError', '').lower(),
                         'error_kind': tls_failure_kind(item.get('lastError', ''))}
                        for item in targets if item.get('labels', {}).get('job') == 'addp_nodes'],
        }, sort_keys=True), flush=True)
    except Exception:
        print('Metrics T2: overflow target diagnostic unavailable', flush=True)
    raise
assert query('addp_fixture_overflow') == [], 'overflow must not admit a partial sample set'
source_text(original_metrics)
try:
    eventually(lambda: job_is_up('addp_nodes', '1'), 'budget recovery')
except AssertionError:
    fixture_file_diagnostic('metrics')
    raise

compose('stop', 'metrics-source')
eventually(lambda: job_is_up('addp_nodes', '0'), 'source outage remains a collection failure')
assert get(base + '/-/ready')
compose('start', 'metrics-source')
eventually(valid_sample, 'source recovery')

# SD error must preserve the previous targets; only a successful empty array removes them.


def native_process_cpu_history_ready(records):
    # Fixture readiness only: preserve genuine zero counters and require both
    # four recent samples and a minute-old boundary for each exact live source.
    # The Go test still applies every production identity/freshness/reset guard.
    cpu = 'process_cpu_seconds_total{job="addp_nodes",addp_monitor_kind="process_resources"}'
    rows = query(cpu + ' and (count_over_time(' + cpu + '[1m])>=4) and (' + cpu + ' offset 1m)', at=math.floor(time.time()))
    return (len(rows) == len(records) == 3 and
            {(row['metric']['addp_instance_id'], row['metric']['instance']) for row in rows} ==
            {(record['instance_id'], record['instance']) for record in records})


def native_process_history_diagnostics(records):
    diagnostic = {'host_unix': time.time(), 'center_unix': [float(row['value'][1]) for row in query('vector(time())')], 'processes': []}
    for record in records:
        selector = '{job="addp_nodes",addp_monitor_kind="process_resources",addp_instance_id='+json.dumps(record['instance_id'])+',instance='+json.dumps(record['instance'])+'}'
        cpu = 'process_cpu_seconds_total'+selector
        signals = {'up_count': 'count(up'+selector+')',
                   'up': 'max(up'+selector+')',
                   'identity_count': 'count(addp_process_identity_info'+selector+')',
                   'cpu_count': 'count('+cpu+')',
                   'cpu_window_samples': 'min(count_over_time('+cpu+'[1m]))',
                   'cpu_resets': 'max(resets('+cpu+'[1m]))',
                   'cpu_rate': 'max(rate('+cpu+'[1m]))',
                   'cpu_delta': 'max('+cpu+')-max('+cpu+' offset 1m)',
                   'cpu_age': 'time()-max(timestamp('+cpu+'))',
                   'cpu_previous_age': 'time()-max(timestamp('+cpu+' offset 1m))',
                   'start_difference': 'max(process_start_time_seconds'+selector+')-'+str(datetime.datetime.fromisoformat(record['started_at'].replace('Z', '+00:00')).timestamp())}
        # One bounded request per source. Only fixed signal names and numbers
        # survive; no endpoint, arbitrary metric label or credential is logged.
        rows = query(' or '.join('label_replace(('+expression+'),"addp_probe",'+json.dumps(key)+',"","")' for key, expression in signals.items()), at=math.floor(time.time()))
        diagnostic['processes'].append({key: [float(row['value'][1]) for row in rows if row['metric'].get('addp_probe') == key] for key in signals})
    return diagnostic


def cgroup_source_diagnostics(records, observations, expected):
    metrics = tuple(observations)
    sources = []
    for index, record in enumerate(records):
        row = {'ordinal': index + 1, 'declaration_present': record.get('cgroup') is not None,
               'sdk': {key: value for key, value in record.get('cgroup_diagnostic', {}).items()
                       if key in ('self_sample_valid', 'root_readable', 'cpu_stat_readable',
                                  'core_sched_field_present', 'root_usage_parse_valid') and type(value) is bool},
               'prometheus': {}}
        missing = False
        for metric, samples in observations.items():
            selected = [sample for sample in samples if
                        (sample['metric'].get('addp_instance_id'), sample['metric'].get('instance')) ==
                        (record['instance_id'], record['instance'])]
            row['prometheus'][metric] = {'count': len(selected), 'kernel_identity_matches':
                len(selected) == 1 and all(selected[0]['metric'].get(key) == value for key, value in expected.items())}
            missing = missing or len(selected) != 1
        if missing:
            # One bounded mTLS read per missing source distinguishes SDK output
            # from SD/scrape ingestion. Neither URLs nor raw bodies are logged.
            try:
                with urllib.request.urlopen('https://' + record['instance'] + '/metrics',
                                            context=source_context, timeout=5) as response:
                    body = response.read((256 << 10) + 1)
                if len(body) > 256 << 10:
                    row['direct_source'] = {'state': 'oversize'}
                else:
                    text = body.decode('utf-8')
                    row['direct_source'] = {'state': 'read', 'counts': {
                        metric: len(re.findall(r'^' + re.escape(metric) + r'(?:\{[^\n]*\})? ', text, re.M))
                        for metric in metrics}}
            except (OSError, UnicodeError, urllib.error.URLError):
                row['direct_source'] = {'state': 'unavailable'}
        sources.append(row)
    print('Metrics T2: cgroup source diagnostic ' + json.dumps({'sources': sources}, sort_keys=True), flush=True)


def check_self_cgroup_samples(records):
    # Independent kernel reads from the owned shared source container. Three
    # SDK processes intentionally share this boundary: none proves a dedicated
    # container or a quota allocation merely by exposing these raw samples.
    boot, group_id, namespace = compose('exec', '-T', 'metrics-source', 'sh', '-c',
        'cat /proc/sys/kernel/random/boot_id; stat -c %i /sys/fs/cgroup; readlink /proc/self/ns/pid').strip().splitlines()
    assert namespace.startswith('pid:[') and namespace.endswith(']')
    expected = {'kernel_boot_id': boot, 'cgroup_id': group_id, 'pid_namespace_id': namespace[5:-1]}
    assert re.fullmatch(r'[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}', boot)
    assert all(re.fullmatch(r'[1-9][0-9]*', expected[key]) for key in ('cgroup_id', 'pid_namespace_id'))
    selector = '{job="addp_nodes",addp_monitor_kind="process_resources"}'
    observations = {metric: query(metric + selector) for metric in (
        'addp_cgroup_identity_info', 'addp_cgroup_cpu_usage_seconds_total', 'addp_cgroup_memory_current_bytes')}
    cgroup_source_diagnostics(records, observations, expected)
    for metric, rows in observations.items():
        assert len(rows) == len(records) == 3, 'all current SDK sources must expose their genuine cgroup sample'
        assert {(row['metric']['addp_instance_id'], row['metric']['instance']) for row in rows} == {(record['instance_id'], record['instance']) for record in records}
        for row in rows:
            assert {key: row['metric'].get(key) for key in expected} == expected, 'cgroup evidence must match kernel namespace and inode'
            value = float(row['value'][1])
            assert math.isfinite(value) and value >= 0
            if metric == 'addp_cgroup_identity_info':
                assert value == 1
            elif metric == 'addp_cgroup_memory_current_bytes':
                assert value.is_integer() and value > 0
    print('Metrics T2: three SDK sources match independently read shared cgroup identity and raw CPU/memory; no container association or quota inferred', flush=True)


def check_native_process_sources(*, process_alerts=False, cgroup_only=False):
    global base
    check_cgroup = cgroup_only or os.environ.get('ADDP_METRICS_T2_CASE') == 'all' and not process_alerts
    alert_binary = WORK / 'process-alert-lifecycle.test'
    if process_alerts:
        # Prepare before starting the finite-lived native sources. Compilation
        # cannot consume their collection or actual lifecycle-test deadline.
        print('Metrics process alerts T2: prepare lifecycle test', flush=True)
        subprocess.run(['go', 'test', '-c', './internal/service', '-o', str(alert_binary)],
                       cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
                       env=dict(os.environ, GOWORK='off'), check=True, timeout=180)
    # One Backend and two same-module Worker SDK processes in the owned non-root source
    # container. Loopback-only test ports also exercise Desktop's host transport;
    # there is no business process, workspace mount or extra service.
    source_id = compose('ps', '-q', 'metrics-source').strip()
    source_inspect = json.loads(subprocess.check_output(['docker', 'inspect', source_id], text=True))[0]
    assert source_inspect['HostConfig']['NanoCpus'] == 250_000_000
    assert source_inspect['HostConfig']['Memory'] == 128 * 1024**2
    assert source_inspect['HostConfig']['CgroupnsMode'] == 'private'
    if check_cgroup:
        kernel_tests = compose('exec', '-T', 'metrics-source', '/source/process-source.test',
                           '-test.run=^Test(CgroupMountCoordinatesNeverEscapeVisibleSubtree|CgroupUsageAcceptsKernelCoreSchedulingAccounting)$', '-test.v')
        assert '--- PASS: TestCgroupMountCoordinatesNeverEscapeVisibleSubtree' in kernel_tests
        assert '--- PASS: TestCgroupUsageAcceptsKernelCoreSchedulingAccounting' in kernel_tests
        assert '--- SKIP:' not in kernel_tests and '[no tests to run]' not in kernel_tests
        print(kernel_tests, flush=True)
    source_ip = next(iter(source_inspect['NetworkSettings']['Networks'].values()))['IPAddress']
    processes, records = [], []
    try:
        for index in (1, 2, 3):
            path = WORK / 'source' / f'process-{index}.json'
            for suffix in ('.stop', '.resource-mode'):
                Path(str(path) + suffix).unlink(missing_ok=True)
            path.write_text('')
            path.chmod(0o666)
            requests_path=Path(str(path)+'.requests')
            requests_path.write_text('0');requests_path.chmod(0o666)
            if index == 1:
                traffic_path=Path(str(path)+'.http-load.json')
                traffic_path.write_text('');traffic_path.chmod(0o666)
            address = source_ip + ':' + str(19440 + index)
            envs = {'ADDP_PROCESS_METRICS_T2_SOURCE': '1', 'ADDP_PROCESS_T2_INSTANCE': f'native-{index}',
                    'ADDP_PROCESS_T2_LISTEN': address, 'ADDP_PROCESS_T2_ENDPOINT': f'https://{address}/metrics',
                    'ADDP_PROCESS_T2_RECORD': '/source/' + path.name, 'ADDP_PROCESS_T2_ID': str(index), 'ADDP_PROCESS_T2_ROLE': 'backend' if index == 1 else 'worker'}
            if process_alerts and index == 3:
                envs['ADDP_PROCESS_T2_RESOURCE_CONTROL'] = '1'
            command = ['docker', 'compose', '--env-file', '/dev/null', '-p', os.environ['METRICS_T2_PROJECT'], '-f', os.environ['METRICS_T2_COMPOSE'], 'exec', '-T']
            for key, value in envs.items(): command.extend(['-e', key + '=' + value])
            command.extend(['metrics-source', '/source/process-source.test', '-test.run=^TestIntegrationMetricsSelfSource$', '-test.timeout=9m'])
            log = (WORK / 'source' / f'process-{index}.log').open('w')
            process = subprocess.Popen(command, stdout=log, stderr=subprocess.STDOUT)
            processes.append((process, log, path))
            eventually(lambda: bool(path.read_text()) or process.poll() is not None, 'native process starts')
            if process.poll() is not None:
                log.flush()
                print(path.with_suffix('.log').read_text()[-4000:], flush=True)
                raise AssertionError('native source failed at startup')
            records.append(json.loads(path.read_text()))
        projection = [{'targets': [source_ip + ':' + str(19440 + index)], 'labels': {
            '__scheme__': 'https', '__metrics_path__': '/metrics', 'addp_monitor_kind': 'process_resources',
            'addp_source': 'application', 'addp_module_name': 'monitor', 'addp_instance_id': f'native-{index}', 'addp_runtime_role': records[index - 1]['role']}} for index in (1, 2, 3)]
        if desktop_transport:
            process_loopback_ports = [port('metrics-source', 19440 + index) for index in (1, 2, 3)]
            os.environ['ADDP_METRICS_DESKTOP_LOOPBACK_PORTS'] = ','.join(process_loopback_ports)
            subprocess.run(['python3', str(Path(__file__).resolve().parents[1] / 'infra/generate-metrics-config.py')], check=True)
            compose('up', '-d', '--force-recreate', '--wait', '--wait-timeout', '90', 'prometheus')
            base = 'https://localhost:' + port('prometheus', 9090)
            for group, published in zip(projection, process_loopback_ports):
                group['targets'] = ['127.0.0.1:' + published]
        discovery_text(json.dumps(projection))
        for record, group in zip(records, projection): record['instance'] = group['targets'][0]
        process_metadata = WORK / 'source' / 'process-records.json'
        process_metadata.write_text(json.dumps(records))
        eventually(lambda: len(query('process_resident_memory_bytes{job="addp_nodes",addp_monitor_kind="process_resources"}')) == 3,
                   'three genuine Linux processes enter the sole SD job')
        if check_cgroup:
            check_self_cgroup_samples(records)
        if cgroup_only:
            env = dict(os.environ, GOWORK='off', ADDP_METRICS_QUERY_INTEGRATION='1', MONITOR_PROMETHEUS_URL=base,
                       MONITOR_PROMETHEUS_CA_FILE=str(TLS / 'ca.crt'), MONITOR_PROMETHEUS_CLIENT_CERT_FILE=str(WORK / 'query-tls/client.crt'),
                       MONITOR_PROMETHEUS_CLIENT_KEY_FILE=str(WORK / 'query-tls/client.key'), ADDP_PROCESS_T2_RECORDS=str(process_metadata))
            completed = subprocess.run(['go', 'test', './internal/resourcequery', '-run', '^TestIntegrationMetricsCgroupSources$', '-count=1', '-v', '-timeout=180s'],
                                      cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=env,
                                      stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=240)
            print(completed.stdout, flush=True)
            completed.check_returncode()
            assert '--- PASS: TestIntegrationMetricsCgroupSources' in completed.stdout
            assert '--- SKIP:' not in completed.stdout and '[no tests to run]' not in completed.stdout
            return
        if desktop_transport:
            def desktop_process_targets():
                active = [t for t in api('targets')['activeTargets'] if t['labels'].get('addp_monitor_kind') == 'process_resources']
                return (len(active) == 3 and all(t['health'] == 'up' and
                        t['scrapeUrl'] == 'https://host.docker.internal:' + t['labels']['instance'].rsplit(':', 1)[1] + '/metrics' and
                        t['labels']['instance'] in {r['instance'] for r in records} and
                        t['labels']['addp_instance_id'] == 'native-' + str(next(r['id'] for r in records if r['instance'] == t['labels']['instance']))
                        for t in active))
            eventually(desktop_process_targets, 'three Desktop SDK endpoints preserve canonical identities through exact host transport')
            print('Metrics T2: three real SDK sources use distinct Desktop loopback ports in the sole Job, preserving instance identities', flush=True)
        env = dict(os.environ, GOWORK='off', ADDP_METRICS_QUERY_INTEGRATION='1', MONITOR_PROMETHEUS_URL=base,
                   MONITOR_PROMETHEUS_CA_FILE=str(TLS / 'ca.crt'), MONITOR_PROMETHEUS_CLIENT_CERT_FILE=str(WORK / 'query-tls/client.crt'),
                   MONITOR_PROMETHEUS_CLIENT_KEY_FILE=str(WORK / 'query-tls/client.key'), ADDP_PROCESS_T2_RECORDS=str(process_metadata))
        if process_alerts:
            # RSS appears on the first scrape; it cannot establish CPU history.
            # Finish fixture readiness in the existing 65s preparation wait,
            # before the unchanged 270s Go lifecycle/300s executable budgets.
            try:
                eventually(lambda: native_process_cpu_history_ready(records),
                           'three exact native sources have complete minute-old CPU history before alert lifecycle')
            except AssertionError:
                try:
                    print('Metrics T2 CPU preparation diagnostics: '+json.dumps(native_process_history_diagnostics(records), sort_keys=True), flush=True)
                except Exception:
                    print('Metrics T2 CPU preparation diagnostics unavailable', flush=True)
                raise
            lifecycle_env = dict(env, ADDP_PROCESS_RULE_LIFECYCLE_INTEGRATION='1', ADDP_POSTGRES_INTEGRATION='1',
                                 ADDP_TEST_POSTGRES_HOST='127.0.0.1', ADDP_TEST_POSTGRES_PORT=port('postgres', 5432),
                                 ADDP_TEST_POSTGRES_DATABASE='addp_test', ADDP_TEST_POSTGRES_USER='addp',
                                 ADDP_TEST_POSTGRES_PASSWORD=os.environ['METRICS_T2_POSTGRES_PASSWORD'],
                                 ADDP_TEST_POSTGRES_SSLMODE='disable')
            completed = subprocess.run([str(alert_binary), '-test.run=^TestIntegrationMetricsProcessAlertLifecycle$', '-test.count=1', '-test.timeout=300s', '-test.v'],
                           cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
                           env=lifecycle_env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                           text=True, timeout=320)
            print(completed.stdout, flush=True)
            completed.check_returncode()
            assert '--- PASS: TestIntegrationMetricsProcessAlertLifecycle' in completed.stdout
            assert '--- SKIP:' not in completed.stdout and '[no tests to run]' not in completed.stdout
            completed = subprocess.run([str(alert_binary), '-test.run=^TestIntegration(MetricsAutomaticCollection|PostgresAutomaticCollectionCASAndAlertBoundary)$', '-test.count=1', '-test.timeout=180s', '-test.v'],
                           cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
                           env=lifecycle_env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                           text=True, timeout=200)
            print(completed.stdout, flush=True)
            completed.check_returncode()
            for name in ('TestIntegrationMetricsAutomaticCollection', 'TestIntegrationPostgresAutomaticCollectionCASAndAlertBoundary'):
                assert f'--- PASS: {name}' in completed.stdout
            assert '--- SKIP:' not in completed.stdout and '[no tests to run]' not in completed.stdout
            return
        try:
            subprocess.run([str(WORK/'http-query.test'), '-test.run=^TestIntegrationMetricsProcessSources$', '-test.count=1', '-test.v'],
                           cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=env, check=True, timeout=120)
        except subprocess.SubprocessError:
            # Preserve closed signals before owned processes/center are destroyed.
            # No labels, endpoints, request bodies or credentials enter diagnostics.
            try:
                diagnostic = {'host_unix':time.time(), 'center_unix':[row['value'][1] for row in query('vector(time())')], 'processes':[]}
                for record in records:
                    selector = '{job="addp_nodes",addp_monitor_kind="process_resources",addp_instance_id='+json.dumps(record['instance_id'])+',instance='+json.dumps(record['instance'])+'}'
                    cpu = 'process_cpu_seconds_total'+selector
                    signals = {}
                    for key, expression in {'up_count':'count(up'+selector+') or vector(0)',
                                            'up':'max(up'+selector+') or vector(0)',
                                            'sample_age':'time()-max(timestamp(up'+selector+'))',
                                            'identity_count':'count(addp_process_identity_info'+selector+') or vector(0)',
                                        'cpu_count':'count('+cpu+') or vector(0)',
                                        'cpu_window_samples':'min(count_over_time('+cpu+'[1m]))',
                                        'cpu_resets':'max(resets('+cpu+'[1m]))',
                                        'cpu_delta':'max('+cpu+')-max('+cpu+' offset 1m)',
                                        'cpu_age':'time()-max(timestamp('+cpu+'))',
                                        'cpu_previous_age':'time()-max(timestamp('+cpu+' offset 1m))',
                                            'start_difference':'max(process_start_time_seconds'+selector+')-'+str(datetime.datetime.fromisoformat(record['started_at'].replace('Z', '+00:00')).timestamp())}.items():
                        signals[key] = [row['value'][1] for row in query(expression)]
                    diagnostic['processes'].append(signals)
                print('Metrics T2 process query diagnostics: '+json.dumps(diagnostic, sort_keys=True), flush=True)
            except Exception:
                print('Metrics T2 process query diagnostics unavailable', flush=True)
            raise
        subprocess.run([str(WORK/'http-query.test'), '-test.run=^TestIntegrationMetricsHTTPRealSource$', '-test.count=1', '-test.v'],
                       cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=env, check=True, timeout=120)
        subprocess.run([str(WORK/'http-alert.test'), '-test.run=^TestIntegrationMetricsHTTPAlertLifecycle$', '-test.count=1', '-test.timeout=300s', '-test.v'],
                       cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
                       env=dict(env, ADDP_HTTP_RULE_LIFECYCLE_INTEGRATION='1', ADDP_POSTGRES_INTEGRATION='1',
                                ADDP_TEST_POSTGRES_HOST='127.0.0.1', ADDP_TEST_POSTGRES_PORT=port('postgres', 5432),
                                ADDP_TEST_POSTGRES_DATABASE='addp_test', ADDP_TEST_POSTGRES_USER='addp',
                                ADDP_TEST_POSTGRES_PASSWORD=os.environ['METRICS_T2_POSTGRES_PASSWORD'],
                                ADDP_TEST_POSTGRES_SSLMODE='disable'), check=True, timeout=320)
        process, log, path = processes[0]
        Path(str(path) + '.stop').touch()
        assert process.wait(timeout=10) == 0
        # Consumers evaluate at whole seconds. A failed scrape later in the current
        # second must not release them to query the preceding healthy instant.
        eventually(lambda: bool(query('up{job="addp_nodes",addp_instance_id="native-1"} == 0', at=math.floor(time.time()))),
                   'stopped real process becomes a failed source')
        assert bool(query('up{job="addp_nodes",addp_instance_id="native-2"} == 1'))
        assert get('http://127.0.0.1:' + port('metrics-source', 8080) + '/alive') == b'fixture alive\n'
        records[0]['stopped'] = True
        process_metadata.write_text(json.dumps(records))
        env['ADDP_PROCESS_T2_STOPPED'] = '1'
        subprocess.run([str(WORK/'http-query.test'), '-test.run=^TestIntegrationMetricsHTTPRealSource$', '-test.count=1', '-test.v'],
                       cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=env, check=True, timeout=30)
        subprocess.run([str(WORK/'http-query.test'), '-test.run=^TestIntegrationMetricsProcessSources$', '-test.count=1', '-test.v'],
                       cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=env, check=True, timeout=30)
        process, log, path = processes[1]
        Path(str(path) + '.stop').touch()
        assert process.wait(timeout=10) == 0
        eventually(lambda: bool(query('up{job="addp_nodes",addp_instance_id="native-2"} == 0', at=math.floor(time.time()))),
                   'stopped worker becomes a failed source at the consumer instant')
        assert bool(query('up{job="addp_nodes",addp_instance_id="native-3"} == 1'))
        records[1]['stopped'] = True
        process_metadata.write_text(json.dumps(records))
        subprocess.run([str(WORK/'http-query.test'), '-test.run=^TestIntegrationMetricsProcessSources$', '-test.count=1', '-test.v'],
                       cwd=Path(__file__).resolve().parents[2] / 'monitor/backend', env=env, check=True, timeout=30)
        print('Metrics T2: Backend and two same-module Workers isolated; stopping Backend then one Worker clears only those sources', flush=True)
    finally:
        for process, log, path in processes:
            Path(str(path) + '.resource-mode').unlink(missing_ok=True)
            Path(str(path) + '.stop').touch()
            try:
                result = process.wait(timeout=10)
                if result != 0: raise RuntimeError('test-owned process source failed')
            finally: log.close()
        discovery_text(original_discovery)
    eventually(valid_sample, 'fixture scope restored after native process checks')


def prepare_http_test_binaries():
    # Compilation cannot consume the finite producers' request budget/history.
    import runpy
    receipt=os.environ.get('ADDP_HTTP_BUDGET_RECEIPT')
    compile_go=runpy.run_path(str(Path(__file__).with_name('metrics-http-budget.py')))['run_owned_compile']
    for stage,package,name in (('http_query','./internal/resourcequery','http-query.test'),('http_alert','./internal/service','http-alert.test')):
        compile_go(Path(receipt) if receipt else None,stage,['go','test','-c',package,'-o',str(WORK/name)],
                   Path(__file__).resolve().parents[2]/'monitor/backend',dict(os.environ,GOWORK='off'))


def check_python_http_sources():
    import runpy
    runpy.run_path(str(Path(__file__).with_name('python-http-metrics-probe.py')))['run'](globals())


def resource_query_environment():
    return dict(os.environ, GOWORK='off', ADDP_METRICS_QUERY_INTEGRATION='1',
                MONITOR_PROMETHEUS_URL=base, MONITOR_PROMETHEUS_CA_FILE=str(TLS / 'ca.crt'),
                MONITOR_PROMETHEUS_CLIENT_CERT_FILE=str(WORK / 'query-tls/client.crt'),
                MONITOR_PROMETHEUS_CLIENT_KEY_FILE=str(WORK / 'query-tls/client.key'))


def check_controlled_host_sources(filesystem_only=False):
    query_env = resource_query_environment()
    # Six controlled source inputs exercise the actual service aggregation through
    # real HTTP SD / mTLS / Prometheus. No real host registrations or User grants.
    overview_ip = json.loads(original_discovery)[0]['targets'][0].rsplit(':', 1)[0]
    overview_groups = []
    values = (100000000,) if filesystem_only else (100000000, 90000000, 80000000, 40000000, 40000000, 10000000)
    for index, available in enumerate(values):
        (WORK / 'source' / f'overview-{index}.prom').write_text(
            'node_uname_info{sysname="Linux"} 1\n'
            'node_exporter_build_info{version="1.12.1"} 1\n'
            'node_cpu_seconds_total{cpu="0",mode="idle"} 0\n'
            'node_cpu_seconds_total{cpu="0",mode="user"} 0\n'
            'node_boot_time_seconds 1\n'
            'node_memory_MemTotal_bytes 100000000\n'
            f'node_memory_MemAvailable_bytes {available}\n')
        overview_groups.append({'targets': [f'{overview_ip}:{19450+index}'], 'labels': {
            'addp_node_id': f'00000000-0000-4000-8000-{index+1:012d}',
            'addp_monitor_kind': 'host_resources', 'addp_source': 'node_exporter',
            '__meta_addp_target_version': '1', '__meta_addp_node_version': '3'}})
    try:
        overview_started = time.time()
        discovery_text(json.dumps(overview_groups))
        expected_ids = {group['labels']['addp_node_id'] for group in overview_groups}
        expected_scopes = {(group['labels']['addp_node_id'], group['targets'][0]) for group in overview_groups}
        # WAL replay can leave a prior removed identity visible within lookback.
        # Readiness concerns this current projection, not all historic Job series.
        overview_selector = ('{job="addp_nodes",addp_monitor_kind="host_resources",addp_source="node_exporter",'
                             'addp_node_id=~"' + '|'.join(sorted(expected_ids)) + '"}')
        def overview_sources_ready():
            active = [row for row in api('targets')['activeTargets'] if row['labels'].get('job') == 'addp_nodes']
            if (len(active) != len(overview_groups) or any(row['health'] != 'up' or row['lastError'] for row in active)
                    or {(row['labels'].get('addp_node_id'), row['labels'].get('instance')) for row in active} != expected_scopes):
                return False
            for metric in ('up', 'node_memory_MemTotal_bytes'):
                rows = query('timestamp(' + metric + overview_selector + ')')
                if (len(rows) != len(overview_groups) or {(row['metric'].get('addp_node_id'), row['metric'].get('instance')) for row in rows} != expected_scopes
                        or any(float(row['value'][1]) < overview_started for row in rows)):
                    return False
            return True
        try:
            eventually(overview_sources_ready, f'{len(overview_groups)} controlled host inputs enter real HTTP SD')
        except AssertionError:
            fixture_file_diagnostic('discovery.json')
            # Only owned scope/status evidence; no URL credentials, TLS keys or OAuth data.
            print('Metrics T2 overview readiness: up=', query('up{job="addp_nodes"}'),
                  'memory=', query('node_memory_MemTotal_bytes{job="addp_nodes"}'), flush=True)
            active = api('targets')['activeTargets']
            print('Metrics T2 overview target status:', [
                {'node': row['labels'].get('addp_node_id'), 'health': row['health'],
                 'error': row['lastError']} for row in active if row['labels'].get('job') == 'addp_nodes'], flush=True)
            raise
        query_env.update(MONITOR_PROMETHEUS_URL=base, ADDP_METRICS_OVERVIEW_SOURCE_IP=overview_ip)
        if not filesystem_only:
            subprocess.run(['go', 'test', './internal/service', '-run',
                            '^TestIntegrationMetricsResourceOverview$', '-count=1', '-v'],
                           cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
                           env=query_env, check=True, timeout=180)
        # One controlled source now drives the real rule/database/HTTP delivery path.
        # The other five sources and the native exporter checks remain unchanged.
        group = overview_groups[0]
        lifecycles = [] if filesystem_only else ['^TestIntegrationMetricsResourceAlertLifecycle$']
        if filesystem_only or os.environ.get('ADDP_METRICS_T2_CASE') == 'all':
            lifecycles.append('^TestIntegrationMetricsFilesystemAlertLifecycle$')
        for lifecycle in lifecycles:
            subprocess.run(['go', 'test', './internal/service', '-run',
                            lifecycle, '-count=1', '-timeout=210s', '-v'],
                           cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
                           env=dict(query_env, ADDP_RESOURCE_RULE_LIFECYCLE_INTEGRATION='1',
                                    ADDP_POSTGRES_INTEGRATION='1', ADDP_TEST_POSTGRES_HOST='127.0.0.1',
                                    ADDP_TEST_POSTGRES_PORT=port('postgres', 5432),
                                    ADDP_TEST_POSTGRES_DATABASE='addp_test', ADDP_TEST_POSTGRES_USER='addp',
                                    ADDP_TEST_POSTGRES_PASSWORD=os.environ['METRICS_T2_POSTGRES_PASSWORD'],
                                    ADDP_TEST_POSTGRES_SSLMODE='disable',
                                    ADDP_RESOURCE_RULE_SOURCE_FILE=str(WORK / 'source/overview-0.prom'),
                                    ADDP_METRICS_QUERY_NODE_ID=group['labels']['addp_node_id'],
                                    ADDP_METRICS_QUERY_INSTANCE=group['targets'][0]),
                           check=True, timeout=240)
    finally:
        discovery_text(original_discovery)
    print('Metrics T2: filesystem capacity alert scope passed' if filesystem_only else 'Metrics T2: six-source overview ranks, independent coverage, target exclusion and pre-query budget passed', flush=True)

if os.environ.get('ADDP_METRICS_T2_CASE') in ('all', 'http-quality'):
    prepare_http_test_binaries()
    check_native_process_sources()
if os.environ.get('ADDP_METRICS_T2_CASE') in ('all', 'http-quality'):
    check_python_http_sources()
if os.environ.get('ADDP_METRICS_T2_CASE') in ('all', 'process-alerts'):
    check_native_process_sources(process_alerts=True)
if os.environ.get('ADDP_METRICS_T2_CASE') == 'cgroup-source':
    check_native_process_sources(cgroup_only=True)
if os.environ.get('ADDP_METRICS_T2_CASE') in ('http-quality', 'process-alerts', 'cgroup-source'):
    print('Metrics T2: native process scope complete; host-resource regression belongs to --case=host-resources or --case=all', flush=True)
    raise SystemExit(0)


if os.environ.get('ADDP_METRICS_T2_CASE') == 'filesystem-alerts':
    check_controlled_host_sources(filesystem_only=True)
    raise SystemExit(0)

def failures():
    return sum(float(row['value'][1]) for row in query('prometheus_sd_http_failures_total'))

baseline_failures = failures()
failed_requests = (WORK / 'source/requests.log').read_text().count('GET /api/v1/monitor/platform/metrics_discovery 503')
(WORK / 'source/discovery-failed').touch()
eventually(lambda: failures() > baseline_failures and
           (WORK / 'source/requests.log').read_text().count('GET /api/v1/monitor/platform/metrics_discovery 503') > failed_requests,
           'HTTP SD failure is visible')
assert any(t['labels']['job'] == 'addp_nodes' for t in api('targets')['activeTargets'])
assert valid_sample(), 'discovery failure must retain the last successful target list'
baseline_failures = failures()
redirect_requests = (WORK / 'source/requests.log').read_text().count('GET /api/v1/monitor/platform/metrics_discovery 302')
(WORK / 'source/discovery-failed').unlink()
(WORK / 'source/discovery-redirect').touch()
eventually(lambda: failures() > baseline_failures and
           (WORK / 'source/requests.log').read_text().count('GET /api/v1/monitor/platform/metrics_discovery 302') > redirect_requests,
           'HTTP SD redirect is a visible discovery failure')
assert any(t['labels']['job'] == 'addp_nodes' for t in api('targets')['activeTargets'])
assert 'GET /redirect-target' not in (WORK / 'source/requests.log').read_text()
discovery_text('[]')
(WORK / 'source/discovery-redirect').unlink()
eventually(lambda: not any(t['labels']['job'] == 'addp_nodes' for t in api('targets')['activeTargets']),
           'successful empty HTTP SD removes targets')
discovery_text(original_discovery)
eventually(valid_sample, 'HTTP SD scope restoration resumes collection')
requests = (WORK / 'source/requests.log').read_text()
assert requests.count('POST /api/v1/system/oauth/token 200') >= 2, 'native OAuth must reacquire expired tokens'
assert 'POST /api/v1/system/oauth/token 401' not in requests, 'OAuth must use the independent Basic client credential'
assert os.environ['PROMETHEUS_SERVICE_CLIENT_SECRET'] not in config + requests
print('Metrics T2: native OAuth renewal and owner labels verified; no Token or secret logged', flush=True)
# A real exporter uses the production base template without any host namespace/mount.
node = json.loads(subprocess.check_output(['docker', 'inspect', compose('ps', '-q', 'node-exporter')], text=True))[0]
assert node['Config']['User'] == '65534:65534'
assert node['HostConfig']['ReadonlyRootfs'] and node['HostConfig']['CapDrop'] == ['ALL']
assert not node['HostConfig']['Privileged'] and node['HostConfig']['PidMode'] != 'host'
assert node['HostConfig']['NetworkMode'] != 'host'
assert node['HostConfig']['NanoCpus'] == 250_000_000
assert node['HostConfig']['Memory'] == 256 * 1024**2
assert all(m['Source'] != '/' and not m['RW'] for m in node['Mounts'])
node_base = 'https://localhost:' + port('node-exporter', 9100)
eventually(lambda: b'node_memory_MemTotal_bytes' in get(node_base + '/metrics', source_context),
           'real node_exporter serves authenticated resource metrics')
admission = ssl.create_default_context(cafile=str(deployment / 'source-ca.crt'))
admission.load_cert_chain(str(WORK / 'admission.crt'), str(WORK / 'admission.key'))
assert b'node_cpu_seconds_total' in get(node_base + '/metrics', admission)
foreign_source = ssl.create_default_context(cafile=str(deployment / 'source-ca.crt'))
foreign_source.load_cert_chain(str(WORK / 'untrusted.crt'), str(WORK / 'untrusted.key'))
for ctx in (source_anonymous, source_health, foreign_source):
    rejected(node_base + '/metrics', ctx)
rejected(node_base.replace('https:', 'http:') + '/metrics', source_anonymous)
# The IP SAN, rather than an editable server_name, protects the discovery address.
node_ip = next(iter(node['NetworkSettings']['Networks'].values()))['IPAddress']
node_instance = node_ip + ':9100'
projection = json.loads(original_discovery)
projection[0]['targets'] = [node_instance]
discovery_text(json.dumps(projection))


def node_resource_samples():
    for metric in ('node_cpu_seconds_total', 'node_memory_MemTotal_bytes', 'node_load1',
                   'node_disk_reads_completed_total', 'node_network_receive_bytes_total',
                   'node_boot_time_seconds'):
        rows = query(metric + '{job="addp_nodes",instance="' + node_instance + '"}')
        if not rows or any(row['metric'].get('addp_source') != 'node_exporter' or
                           row['metric'].get('addp_node_id') != projection[0]['labels']['addp_node_id']
                           for row in rows):
            return False
    return True


eventually(node_resource_samples, 'real exporter resource samples enter the sole HTTP SD job')
query_env = resource_query_environment()
query_env.update(ADDP_METRICS_QUERY_NODE_ID=projection[0]['labels']['addp_node_id'], ADDP_METRICS_QUERY_INSTANCE=node_instance)
backend = Path(__file__).resolve().parents[2] / 'monitor/backend'
subprocess.run(['go', 'test', './internal/resourcequery', '-run',
                '^TestIntegrationMetricsResourceQueries$', '-count=1', '-v'],
               cwd=backend,
               env=query_env, check=True, timeout=180)
pressure_binary = prepare_resource_pressure(WORK, backend, query_env)
check_resource_pressure(pressure_binary, backend, query_env, source_down=False)
print('Metrics T2: native fixed catalog instant/range and source isolation', flush=True)

compose('stop', 'node-exporter')
eventually(lambda: bool(query('up{job="addp_nodes",instance="' + node_instance + '"} == 0')),
           'node exporter outage is visible without stopping the center')
check_resource_pressure(pressure_binary, backend, query_env, source_down=True)
assert get(base + '/-/ready')
compose('start', 'node-exporter')
eventually(lambda: bool(query('up{job="addp_nodes",instance="' + node_instance + '"} == 1')),
           'node exporter recovery')

# Reuse the same owned source and mTLS template, now with the Desktop VM
# deployment layer. A new projected node identity keeps the prior full-source
# history out of this limited-view check; this remains a T2 protocol fixture.
network_config_before = json.loads(compose('config','--format','json'))['networks']
node_network_ids = {name:value['NetworkID'] for name,value in node['NetworkSettings']['Networks'].items()}
assert len(node_network_ids) == 1, 'owned resource source requires one private fixture network'
for identity in node_network_ids.values():
    labels = json.loads(subprocess.check_output(['docker','network','inspect','--format','{{json .Labels}}',identity],text=True))
    assert labels.get('io.addp.node-metrics.owner') == 't2', 'fixture network owner must be set before the view switch'
FILES.append(str(Path(__file__).resolve().parents[1] / 'infra/node-metrics-desktop.yml'))
assert json.loads(compose('config','--format','json'))['networks'] == network_config_before, \
    'Desktop view switch must not redefine an active shared network'

os.environ.update(ADDP_NODE_METRICS_NAMESPACED_COLLECTOR_PREFIX='--no-collector',
                  ADDP_NODE_METRICS_TEXTFILE='--no-collector.textfile',
                  ADDP_NODE_METRICS_PUBLISH_IP='127.0.0.1', ADDP_NODE_METRICS_PUBLISH_PORT=port('node-exporter', 9100))
compose('up', '-d', '--force-recreate', '--wait', '--wait-timeout', '30', 'node-exporter')
limited = json.loads(subprocess.check_output(['docker', 'inspect', compose('ps', '-q', 'node-exporter')], text=True))[0]
assert {name:value['NetworkID'] for name,value in limited['NetworkSettings']['Networks'].items()} == node_network_ids, \
    'Desktop view switch must preserve the existing private network identity'
print('Metrics T2: Desktop view switch preserved network declaration, owner and identity', flush=True)

assert limited['HostConfig']['NetworkMode'] != 'host' and limited['HostConfig']['PidMode'] != 'host'
assert limited['HostConfig']['ReadonlyRootfs'] and limited['HostConfig']['CapDrop'] == ['ALL']
assert limited['HostConfig']['SecurityOpt'] == ['no-new-privileges:true']
assert not limited['HostConfig']['Privileged'] and limited['Config']['User'] == '65534:65534'
# The T2 base mounts the managed capacity volume even when its collector is
# disabled. Verify the exact four source files plus that owned read-only tmpfs;
# a larger count alone would accept arbitrary host mounts or a foreign volume.
mount_proof = inspect_limited_node_mounts(limited)
print('Metrics T2: limited source mount proof ' + json.dumps(mount_proof, sort_keys=True), flush=True)
assert limited['HostConfig']['Memory'] == 256 * 1024**2
assert limited['HostConfig']['NanoCpus'] == 250_000_000
assert len(limited['HostConfig']['PortBindings']['9100/tcp']) == 1
limited_ip = next(iter(limited['NetworkSettings']['Networks'].values()))['IPAddress']
extensions = WORK / 'node-extensions'
extensions.write_text('subjectAltName=DNS:localhost,DNS:host.docker.internal,IP:127.0.0.1,IP:' + limited_ip + '\nextendedKeyUsage=serverAuth\n')
subprocess.run(['openssl', 'x509', '-req', '-in', str(WORK / 'source-server.csr'),
                '-CA', str(deployment / 'source-ca.crt'), '-CAkey', str(WORK / 'source-ca.key'),
                '-CAserial', str(WORK / 'source-ca.srl'), '-days', '1', '-extfile', str(extensions),
                '-out', str(WORK / 'node-tls/server.crt')], check=True, capture_output=True)
# Recreate to apply an atomically replaced certificate bind mount.
compose('up', '-d', '--force-recreate', '--wait', '--wait-timeout', '30', 'node-exporter')
node_base = 'https://localhost:' + port('node-exporter', 9100)
eventually(lambda: b'node_memory_MemTotal_bytes' in get(node_base + '/metrics', source_context),
           'limited VM exporter serves kernel-global metrics')
def diskstats_snapshot():
    # An independent non-root container in the same Engine; no host mounts.
    text = compose('exec', '-T', 'metrics-source', 'cat', '/proc/diskstats')
    return {fields[2]: (tuple(fields[:2]), list(map(int, fields[3:])))
            for fields in (line.split() for line in text.splitlines())}


def cpu_pressure_seconds():
    text = compose('exec', '-T', 'metrics-source', 'cat', '/proc/pressure/cpu')
    match = re.search(r'^some .* total=([0-9]+)$', text, re.M)
    assert match, 'missing CPU PSI some total in the independent kernel view'
    return int(match[1]) / 1_000_000


for namespace in ('pid', 'mnt', 'net'):
    path = '/proc/self/ns/' + namespace
    assert compose('exec', '-T', 'metrics-source', 'readlink', path) != compose(
        'exec', '-T', 'node-exporter', 'readlink', path), 'source shares fixture ' + namespace
before_disks = diskstats_snapshot()
before_pressure = cpu_pressure_seconds()
raw = get(node_base + '/metrics', source_context).decode()
after_pressure = cpu_pressure_seconds()
after_disks = diskstats_snapshot()
collectors = dict(re.findall(r'^node_scrape_collector_success\{collector="([^"]+)"\} (\S+)$', raw, re.M))
assert set(collectors) == {'cpu', 'meminfo', 'loadavg', 'diskstats', 'stat', 'pressure', 'uname', 'time'}, collectors
assert all(value == '1' for value in collectors.values()), collectors
pressure_metric = 'node_pressure_cpu_waiting_seconds_total'
pressure_values = re.findall(r'^' + pressure_metric + r' (\S+)$', raw, re.M)
assert len(pressure_values) == 1, pressure_values
# The exporter converts microseconds to seconds with two divisions.
assert before_pressure - 1e-6 <= float(pressure_values[0]) <= after_pressure + 1e-6, pressure_values
assert not re.search(r'^node_(?:filesystem_|network_|netstat_)', raw, re.M)
# ProcDiskstats fields: completions, sectors (512 B), elapsed ticks (ms), busy ticks.
disk_fields = {'node_disk_reads_completed_total': (0, 1), 'node_disk_read_bytes_total': (2, 512),
               'node_disk_read_time_seconds_total': (3, .001), 'node_disk_writes_completed_total': (4, 1),
               'node_disk_written_bytes_total': (6, 512), 'node_disk_write_time_seconds_total': (7, .001),
               'node_disk_io_time_seconds_total': (9, .001)}
observed_devices = None
for metric, (index, scale) in disk_fields.items():
    samples = dict(re.findall(r'^' + metric + r'\{device="([^"]+)"\} (\S+)$', raw, re.M))
    assert samples, 'no kernel block-device samples: ' + metric
    if observed_devices is None:
        observed_devices = set(samples)
    assert set(samples) == observed_devices, 'incomplete kernel block-device counters'
    for device, sample in samples.items():
        assert device in before_disks and device in after_disks, 'foreign device: ' + device
        assert before_disks[device][0] == after_disks[device][0], 'device identity changed'
        value = float(sample)
        low, high = before_disks[device][1][index] * scale, after_disks[device][1][index] * scale
        assert math.isfinite(value) and 0 <= low <= high and low - 1e-9 <= value <= high + 1e-9, (
            metric, device, low, value, high)
assert any(after_disks[d][1][0] > 0 or after_disks[d][1][4] > 0 for d in observed_devices), 'only unused devices observed'
disk_identities = {}
for labels in re.findall(r'^node_disk_info\{([^}]+)\} 1$', raw, re.M):
    labels = dict(re.findall(r'(\w+)="([^"]*)"', labels))
    disk_identities[labels['device']] = (labels['major'], labels['minor'])
assert set(disk_identities) == observed_devices, 'incomplete disk identity evidence'
assert all(disk_identities[d] == after_disks[d][0] for d in observed_devices), 'foreign disk identity'
print(f'Metrics T2: {len(observed_devices)} devices and seven disk counters match independent namespace snapshots', flush=True)
cores = re.findall(r'^node_cpu_seconds_total\{cpu="([^"]+)",mode="idle"\} (\S+)$', raw, re.M)
assert len(cores) == engine['NCPU'], 'collector CPU quota was substituted for Engine capacity'
memory = float(re.search(r'^node_memory_MemTotal_bytes (\S+)$', raw, re.M).group(1))
assert abs(memory - engine['MemTotal']) <= 4096 and memory > limited['HostConfig']['Memory']
assert f'release="{engine["KernelVersion"]}"' in raw
for metric in ('node_load1', 'node_load5', 'node_load15', 'node_boot_time_seconds'):
    value = float(re.search(r'^' + metric + r' (\S+)$', raw, re.M).group(1))
    assert math.isfinite(value) and value >= 0
for ctx in (source_anonymous, source_health, foreign_source):
    rejected(node_base + '/metrics', ctx)
assert b'node_cpu_seconds_total' in get(node_base + '/metrics', admission)
print(f'Metrics T2: limited Engine={engine["OperatingSystem"]}, kernel={engine["KernelVersion"]}, '
      f'cores={len(cores)}, memory_bytes={int(memory)}; container quota=0.25 CPU/256 MiB', flush=True)

node_instance = limited_ip + ':9100'
if desktop_transport:
    # Exercise the production transformation through an actual loopback publish.
    loopback_port = port('node-exporter', 9100)
    os.environ['ADDP_METRICS_DESKTOP_LOOPBACK_PORTS'] = ','.join([loopback_port, *process_loopback_ports])
    subprocess.run(['python3', str(Path(__file__).resolve().parents[1] / 'infra/generate-metrics-config.py')], check=True)
    compose('up', '-d', '--force-recreate', '--wait', '--wait-timeout', '90', 'prometheus')
    base = 'https://localhost:' + port('prometheus', 9090)
    node_instance = '127.0.0.1:' + loopback_port
    print('Metrics T2: Desktop source uses loopback publish and the sole host transport, without LAN addressing', flush=True)
projection[0]['targets'] = [node_instance]
projection[0]['labels']['addp_node_id'] = '22222222-2222-4222-8222-222222222222'
discovery_text(json.dumps(projection))
def limited_samples():
    selector = '{job="addp_nodes",addp_node_id="' + projection[0]['labels']['addp_node_id'] + '"}'
    return (job_is_up('addp_nodes', '1') and len(query('node_memory_MemTotal_bytes' + selector)) == 1
            and bool(query('node_disk_written_bytes_total' + selector))
            and len(query(pressure_metric + selector)) == 1
            and not query('node_filesystem_size_bytes' + selector))
eventually(limited_samples, 'limited VM disk and CPU pressure metrics enter the sole HTTP SD job without filesystem samples')
query_env.update(MONITOR_PROMETHEUS_URL=base, ADDP_METRICS_QUERY_NODE_ID=projection[0]['labels']['addp_node_id'],
                 ADDP_METRICS_QUERY_INSTANCE=node_instance, ADDP_METRICS_QUERY_RESTRICTED_VM='1')
subprocess.run(['go', 'test', './internal/resourcequery', '-run',
                '^TestIntegrationMetricsResourceQueries$', '-count=1', '-v'],
               cwd=Path(__file__).resolve().parents[2] / 'monitor/backend',
               env=query_env, check=True, timeout=180)
compose('stop', 'node-exporter')
eventually(lambda: bool(query('up{job="addp_nodes",instance="' + node_instance + '"} == 0')),
           'limited VM source outage')
assert get(base + '/-/ready')
restarted_at = time.time()
compose('start', 'node-exporter')
assert port('node-exporter', 9100) == os.environ['ADDP_NODE_METRICS_PUBLISH_PORT'], 'limited source changed its explicit published port'
eventually(lambda: limited_samples() and
           bool(query('timestamp(' + pressure_metric + '{job="addp_nodes",addp_node_id="' +
                      projection[0]['labels']['addp_node_id'] + '"}) >= ' + str(restarted_at))) and
           float(query('timestamp(node_memory_MemTotal_bytes{job="addp_nodes",addp_node_id="' +
                       projection[0]['labels']['addp_node_id'] + '"})')[0]['value'][1]) >= restarted_at and
           all(float(row['value'][1]) >= restarted_at for row in query(
               'timestamp(node_disk_written_bytes_total{job="addp_nodes",addp_node_id="' +
               projection[0]['labels']['addp_node_id'] + '"})')),
           'limited VM source recovery with a new sample')
discovery_text(original_discovery)
eventually(valid_sample, 'fixture scope restored after real exporter checks')
# Only the disposable metrics center is killed; a separate fixture route stays live.
compose('kill', '-s', 'SIGKILL', 'prometheus')
assert get('http://127.0.0.1:' + port('metrics-source', 8080) + '/alive') == b'fixture alive\n'
compose('up', '-d', '--wait', '--wait-timeout', '90', 'prometheus')
base = 'https://localhost:' + port('prometheus', 9090)
eventually(lambda: bool(query('addp_fixture_resource_bytes{job="addp_nodes"}')), 'center recovery')
# An instant query evaluated at the first sample time proves WAL replay, not a new scrape.
result = api('query?' + urllib.parse.urlencode({'query': 'addp_fixture_resource_bytes{job="addp_nodes"}', 'time': initial_sample_time}))['result']
assert result and result[0]['value'][1] == '4096', result
print('Metrics T2: prior sample persisted after SIGKILL; independent fixture route remained available', flush=True)


check_controlled_host_sources()
