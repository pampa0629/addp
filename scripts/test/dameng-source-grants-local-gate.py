#!/usr/bin/env python3
"""Run the DM8 Grant cases against one disposable, local ARM64 deployment."""
import argparse
import base64
import hashlib
from importlib import import_module
import json
import os
from pathlib import Path
import platform
import re
import secrets
import shlex
import shutil
import signal
import sys
import tempfile
import time
import zipfile


ROOT = Path(__file__).resolve().parents[2]
CORE = import_module('scripts.test.supermap-sgm-gate')
COMPOSE = import_module('scripts.utils.disposable-compose')
AUDIT = import_module('scripts.test.dameng-source-audit')
FLOW = import_module('scripts.test.readonly-sql-consumer-flow-online')
LABEL = 'com.addp.dameng-local'
SUITE = 'dameng-source-grants-local'
INPUTS = ('scripts/test/dameng-source-grants-local-gate.py', 'scripts/test/dameng-source-audit.py',
          'scripts/test/readonly-sql-consumer-flow-online.py')
INFRA = ('postgres', 'redis', 'manager-search-redis', 'minio', 'meilisearch')
BACKENDS = ('system-backend', 'meta-backend', 'meta-worker', 'security-backend', 'security-worker',
            'manager-backend', 'develop-backend', 'gateway')
REQUIRE = CORE.require


def private_profile(environment, machine, server):
    REQUIRE(not any(environment.get(key) for key in (
        'GITHUB_ACTIONS', 'ADDP_ONLINE_HOSTED', 'ADDP_ONLINE_OWNER_MANAGED', 'ADDP_ONLINE_HOST',
        'ADDP_DAMENG_LOCAL_RUN_ID')), 'DM8 local gate refuses foreign profiles')
    REQUIRE(machine == ('Darwin', 'arm64') and server.strip() in {'linux/arm64', 'linux/aarch64'},
            'DM8 local gate requires macOS ARM64 and native Linux ARM64 Docker')


class LocalDameng(CORE.Lifecycle):
    def __init__(self, environment):
        super().__init__(prefix='addp-dameng-local-', label=LABEL)
        self.work = self.work.resolve()
        self.env = environment
        self.checkout = self.work / 'source'
        self.private = self.work / 'private'
        self.private.mkdir(mode=0o700)
        self.artifacts = Path(tempfile.mkdtemp(prefix=self.run_id + '-evidence-')).resolve()
        self.report = {'suite': SUITE, 'run_id': self.run_id, 'formal_t4': False, 'result': 'failed'}
        self.phase = 'snapshot'

    def command(self, args, *, timeout=180, data=None, **kwargs):
        return CORE.command(args, timeout=timeout, data=data, environment=self.env, **kwargs)

    def docker(self, *args, **kwargs):
        return self.command(['docker', *args], **kwargs)

    def compose(self, *args, data=None):
        log = self.private / 'compose-failure.log'
        try:
            return self.docker('compose', '--env-file', '/dev/null', '-f', str(self.work / 'compose.json'),
                               *args, data=data, timeout=420, failure_log=log)
        except CORE.GateError:
            if args[:3] == ('up', '-d', '--wait') and log.is_file():
                states = {}
                for identifier in self.owned('container'):
                    name, state = self.docker('inspect', '--format', '{{.Name}} {{json .State}}', identifier).split(' ', 1)
                    state = json.loads(state)
                    states[name.lstrip('/')] = {key: state.get(key) for key in ('Status', 'ExitCode', 'OOMKilled')}
                    states[name.lstrip('/')]['health'] = state.get('Health', {}).get('Status')
                self.report['startup_failure'] = {'services': list(args[3:]), 'states': states}
                print('DM8 startup state: ' + json.dumps(self.report['startup_failure']), flush=True)
            raise

    def announce(self, phase):
        self.phase = phase
        print('DM8 local:', phase, flush=True)

    def defaults(self):
        raw = self.command(['bash', '-c', 'set -a; source .env.example; env -0'])
        env = dict(field.split('=', 1) for field in raw.split('\0') if '=' in field)
        for key in env:
            if key.endswith(('_PASSWORD', '_SECRET', '_KEY', '_PEPPER')):
                env[key] = secrets.token_hex(32)
        for key in ('ENCRYPTION_KEY', 'IAM_MFA_ENCRYPTION_KEY', 'OAUTH_USER_CODE_PEPPER', 'MANAGER_TABLE_CURSOR_KEY'):
            env[key] = base64.b64encode(secrets.token_bytes(32)).decode()
        env.update(self.env)
        env.update(ENV='test', POSTGRES_DB='addp_test', POSTGRES_USER='dm8_fixture', POSTGRES_HOST='127.0.0.1',
                   ADDP_DATABASE_RUNTIME_USER='platform_runtime', ADDP_DATABASE_RUNTIME_PASSWORD=secrets.token_hex(32),
                   COMPOSE_DISABLE_ENV_FILE='1', ADDP_OBSERVABILITY_LOGS_ENABLED='false',
                   ADDP_OBSERVABILITY_METRICS_ENABLED='false', NO_PROXY='127.0.0.1,localhost',
                   ADDP_DAMENG_LOCAL_RUN_ID=self.run_id)
        return env

    def start_source(self):
        self.announce('start_native_source')
        media = self.command(['bash', '-ec', '''
source scripts/lib/dameng-official-media.sh
dameng_validate_local_image
printf '%s\n' "$DAMENG_OFFICIAL_IMAGE" "$DAMENG_OFFICIAL_GO_DRIVER_SHA256" "$DAMENG_DATABASE_PASSWORD"
''']).splitlines()
        image, driver_hash, admin_password = media
        self.network = self.run_id + '-source'
        self.docker('network', 'create', '--internal', '--label', f'{LABEL}={self.run_id}', self.network)
        self.create(image, 'dm8', '--network', self.network, '--network-alias', 'dm8')
        container = self.run_id + '-dm8'
        self.docker('start', container)
        self.command(['bash', '-ec', '''
source scripts/lib/dameng-official-media.sh
for ((i=0; i<120; i++)); do
  if dameng_container_ready "$1"; then exit 0; fi
  sleep 2
done
exit 1
''', '_', container], timeout=260)
        reader = 'ADDP_READ_' + secrets.token_hex(10).upper()
        password = 'Ab9_' + secrets.token_hex(16)
        self.source = AUDIT.disposable_log(container, admin_password, reader, password, environment=self.env)
        init = self.command(['bash', '-c',
                             'source scripts/lib/dameng-official-media.sh; printf "%s\\n" "$DAMENG_BUSINESS_PASSWORD" | bash business/dameng/render-init.sh'])
        self.source.admin(init.removesuffix('EXIT;\n'))
        self.source.admin(f'''
CREATE USER "{reader}" IDENTIFIED BY "{password}";
GRANT CREATE SESSION TO "{reader}";
GRANT SELECT ON ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE TO "{reader}";
GRANT SELECT ON ADDP_BUSINESS.ADDP_ENGINE_PROBE TO "{reader}";
''')
        driver_zip = self.private / 'driver.zip'
        self.copy(f'{container}:/opt/dmdbms/drivers/go/dm-go-driver.zip', driver_zip)
        REQUIRE(hashlib.sha256(driver_zip.read_bytes()).hexdigest() == driver_hash, 'DM8 Go driver SHA-256 mismatch')
        with zipfile.ZipFile(driver_zip) as archive:
            archive.extractall(self.private / 'driver')
        driver_zip.unlink()
        self.report['driver_sha256'] = driver_hash
        return reader, password

    def build_images(self):
        self.announce('build_product')
        workspace = self.checkout / 'dameng.work'
        modules = self.command(['git', 'ls-files', '--', 'go.mod', '*/go.mod']).splitlines()
        paths = ['./' + str(Path(module).parent) for module in modules]
        self.command(['env', f'GOWORK={workspace}', 'go', 'work', 'init', *paths])
        self.command(['go', 'work', 'edit', '-use=/opt/dm-driver', str(workspace)])
        docker = shutil.which('docker', path=self.env['PATH'])
        REQUIRE(docker, 'Docker executable missing')
        tools = self.private / 'tools'
        tools.mkdir(mode=0o700)
        wrapper = tools / 'docker'
        wrapper.write_text(
            '#!/usr/bin/env python3\nimport os,sys\n'
            'args=sys.argv[1:]\n'
            'if args[:1]==["run"] and "/workspace" in " ".join(args):\n'
            f'    args[1:1]=["--label",{LABEL + "=" + self.run_id!r},'
            f'"-v",{str(self.private / "driver/dm") + ":/opt/dm-driver:ro"!r},'
            '"-e","GOWORK=/workspace/dameng.work","-e","GOFLAGS=-tags=dameng_official"]\n'
            f'os.execv({docker!r},[{docker!r},*args])\n')
        wrapper.chmod(0o700)
        self.env['ADDP_BUILD_GOMODCACHE'] = self.command(['go', 'env', 'GOMODCACHE']).strip()
        path = self.env['PATH']
        self.env['PATH'] = str(tools) + os.pathsep + path
        try:
            self.command(['make', 'build', 'BUILD_ARGS=--arch arm64 --services ' + ','.join(BACKENDS)], timeout=3600,
                         failure_log=self.private / 'build.log')
        finally:
            self.env['PATH'] = path
        self.images = [f'localhost:5001/addp-{name}:{self.run_id}' for name in BACKENDS]
        self.command(['make', 'build-images', 'IMAGE_BUILD_ARGS=--verify --jobs 2 --services ' +
                      ','.join(BACKENDS) + f' --registry localhost:5001 --tag {self.run_id}'], timeout=4200,
                     failure_log=self.private / 'image-build.log')
        return {name: CORE.image_identity(tag)['Id'] for name, tag in zip(BACKENDS, self.images)}

    def start_platform(self, images):
        self.announce('start_owned_platform')
        services = {}
        for file, selected in (('docker-compose.infra.yml', INFRA), ('docker-compose.yml', BACKENDS)):
            document = json.loads(self.docker('compose', '--env-file', '/dev/null', '-f', file, 'config', '--format', 'json'))
            services.update({name: document['services'][name] for name in selected})
        config = COMPOSE.isolate_compose({'services': services}, INFRA + BACKENDS, self.run_id, images, label=LABEL)
        for name, target in (('postgres', '/addp/infra-postgresql.conf'), ('redis', '/addp/redis-authentication.sh'),
                             ('manager-search-redis', '/addp/manager-search-redis.sh')):
            source, = (mount for mount in services[name]['volumes'] if mount['target'] == target)
            REQUIRE(source['type'] == 'bind' and source['read_only'] and
                    Path(source['source']).resolve().is_relative_to(self.checkout), 'foreign Infra configuration')
            for index, mount in enumerate(config['services'][name]['volumes']):
                if mount['target'] == target:
                    del config['volumes'][mount['source']]
                    config['services'][name]['volumes'][index] = source
        config['services']['postgres']['command'].extend(['-c', f'cluster_name={self.run_id}'])
        config['networks']['source'] = {'name': self.network, 'external': True}
        for name in ('system-backend', 'meta-backend', 'meta-worker', 'manager-backend', 'develop-backend'):
            config['services'][name]['networks']['source'] = {}
        self.private_json('compose.json', config)
        self.compose('up', '-d', '--wait', *INFRA)
        self.env['ADDP_INFRA_RESOLVED'] = '1'
        compose_file = str(self.work / 'compose.json')
        self.command(['bash', 'scripts/infra/init-minio.sh', '--compose-file', compose_file])
        self.compose('exec', '-T', 'postgres', 'psql', '-v', 'ON_ERROR_STOP=1',
                     '-U', self.env['POSTGRES_USER'], '-d', 'addp_test',
                     data=(self.checkout / 'scripts/infra/init-postgresql.sql').read_bytes())
        self.command(['bash', 'scripts/test/hosted-platform-database.sh', self.run_id, compose_file, LABEL, *BACKENDS],
                     timeout=420, failure_log=self.private / 'prepare-platform.log')
        self.command([sys.executable, 'scripts/prod/publish-module-declarations.py', '--bootstrap-compose',
                      '--compose-file', compose_file], timeout=420)
        self.compose('up', '-d', '--wait', 'meta-backend', 'security-backend')
        self.compose('up', '-d', '--wait', 'meta-worker', 'security-worker', 'manager-backend', 'develop-backend', 'gateway')
        for service, port, key in (('postgres', 5432, 'POSTGRES_PORT'), ('system-backend', 8180, 'SYSTEM_URL'),
                                   ('gateway', 8000, 'GATEWAY_URL')):
            info, = json.loads(self.docker('inspect', f'{self.run_id}-{service}'))
            binding, = info['NetworkSettings']['Ports'][f'{port}/tcp']
            REQUIRE(info['Config']['Labels'].get(LABEL) == self.run_id and binding['HostIp'] == '127.0.0.1',
                    'foreign or non-loopback container')
            self.env[key] = binding['HostPort'] if service == 'postgres' else 'http://127.0.0.1:' + binding['HostPort']

    def consume(self, reader, password):
        self.announce('prepare_isolated_identities')
        identity_file = self.private / 'identities.env'
        self.command(['bash', '-c', 'cd system/backend && exec go run ./cmd/online-test-fixture '
                      '--suite dameng-source-grants-local --wait-protection-owners manager,develop --output "$1"',
                      '_', str(identity_file)], timeout=420, failure_log=self.private / 'identities.log')
        identities = dict(shlex.split(line)[-1].split('=', 1) for line in identity_file.read_text().splitlines() if line)
        tenant = int(identities['ADDP_ONLINE_TEST_TENANT_ID'])
        REQUIRE(tenant > 1, 'fixtures require a non-default tenant')
        engine = FLOW.REGISTRATION.register_engine(self.env['SYSTEM_URL'], identities['ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'],
                    {'name': 'Disposable DM8', 'engine_type': 'dameng',
                     'connection_info': {'host': 'dm8', 'port': 5236, 'user': reader, 'password': password}})
        consumer = FLOW.SUPPORT.GatewayClient(self.env['GATEWAY_URL'], identities['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30)
        preparer = FLOW.SUPPORT.GatewayClient(self.env['GATEWAY_URL'], identities['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'], 30)
        self.source.configure()
        audit = dict(reader=reader, read_audit=self.source.snapshot, calibrate=self.source.reader_query, close_audit=self.source.close)

        def create_table(phase):
            schema, table, value = {
                'outside': ('NODE_CONTROL', 'ADDP_RELATIONAL_SAMPLE', 'DM8-OUTSIDE'),
                'namespace': ('ADDP_BUSINESS', 'NODE_GRANT_FUTURE', 'DM8-NODE-FUTURE'),
                'root': ('NODE_FUTURE', 'NODE_GRANT_FUTURE', 'DM8-ROOT-FUTURE'),
            }[phase]
            prefix = f'CREATE USER "{schema}" IDENTIFIED BY "Ab9_{secrets.token_hex(16)}";\n' if phase != 'namespace' else ''
            self.source.admin(prefix + f'''
CREATE TABLE "{schema}"."{table}" (ID BIGINT PRIMARY KEY, ITEM_CODE VARCHAR(64) NOT NULL);
INSERT INTO "{schema}"."{table}" VALUES (1, '{value}');
COMMIT;
GRANT SELECT ON "{schema}"."{table}" TO "{reader}";
''')
        self.announce('verify_exact_and_node_grants')
        exact_private = self.private / 'exact'
        node_private = self.private / 'nodes'
        exact_private.mkdir(mode=0o700)
        node_private.mkdir(mode=0o700)
        FLOW.run_dameng_source_grants(consumer, preparer, tenant, engine, exact_private, self.artifacts, **audit)
        FLOW.run_dameng_node_grants(consumer, preparer, tenant, engine, node_private, self.artifacts, create_table=create_table, **audit)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--commit', default='HEAD')
    args = parser.parse_args()
    fs_env = {key: value for key, value in os.environ.items() if key in {'PATH', 'HOME', 'TMPDIR', 'DOCKER_HOST', 'DOCKER_CONTEXT'}}
    context = [fs_env['DOCKER_CONTEXT']] if fs_env.get('DOCKER_CONTEXT') else []
    inspected, = json.loads(CORE.command(['docker', 'context', 'inspect', *context], environment=fs_env))
    host = inspected['Endpoints']['docker']['Host'] if context else fs_env.get('DOCKER_HOST', inspected['Endpoints']['docker']['Host'])
    REQUIRE(host.startswith('unix://'), 'DM8 requires a local Docker socket')
    fs_env.pop('DOCKER_CONTEXT', None)
    fs_env['DOCKER_HOST'] = host
    private_profile(os.environ, (platform.system(), platform.machine()),
                    CORE.command(['docker', 'version', '--format', '{{.Server.Os}}/{{.Server.Arch}}'], environment=fs_env))
    sha = CORE.command(['git', 'rev-parse', '--verify', '--end-of-options', args.commit + '^{commit}'],
                       environment=fs_env).strip()
    ancestor = CORE.command(['git', 'merge-base', sha, 'HEAD'], environment=fs_env).strip()
    REQUIRE(re.fullmatch(r'[0-9a-f]{40}', sha) and ancestor == sha, 'use a committed main revision')
    for name in INPUTS:
        REQUIRE(CORE.command(['git', 'show', f'{sha}:{name}'], environment=fs_env) == (ROOT / name).read_text(),
                'runner inputs must match the selected commit')
    life = LocalDameng(fs_env)
    life.report['source_commit'] = sha
    print(f'Local DM8 evidence: {life.artifacts}', flush=True)
    try:
        life.command(['git', 'clone', '--local', '--no-hardlinks', '--no-checkout', str(ROOT), str(life.checkout)], timeout=300)
        CORE.ROOT = life.checkout
        life.command(['git', 'checkout', '--detach', sha], timeout=300)
        life.env = life.defaults()
        reader, password = life.start_source()
        life.start_platform(life.build_images())
        life.consume(reader, password)
        life.report['result'] = 'passed'
    except (Exception, KeyboardInterrupt) as error:
        life.report.update(failed_phase=life.phase, failure_type=type(error).__name__)
        print(f'DM8 local failed in {life.phase}: {type(error).__name__}', flush=True)
        if isinstance(error, CORE.GateError):
            print(str(error), flush=True)
    finally:
        if hasattr(life, 'source'):
            life.source.stop()
        CORE.ROOT = ROOT
        failures = life.cleanup()
        life.report.update(cleanup_failures=failures, zero_residuals=not failures)
        if failures:
            life.report['result'] = 'failed'
        (life.artifacts / 'report.json').write_text(json.dumps(life.report, indent=2) + '\n')
    return 0 if life.report['result'] == 'passed' else 1


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise KeyboardInterrupt(signum)
    signal.signal(signal.SIGTERM, interrupted)
    raise SystemExit(main())
