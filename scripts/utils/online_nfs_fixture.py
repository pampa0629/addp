"""Owned disposable Hosted NFS export lifecycle shared by spatial suites."""
import ipaddress
import json
import os
from pathlib import Path
import re
import tempfile


class FixtureError(RuntimeError):
    pass


class NFSExport:
    def __init__(self, prefix, command, source_subdirectory="", access_mode="rw", *, publication_staging=False):
        if access_mode not in {"ro", "rw"}:
            raise FixtureError("invalid NFS fixture access mode")
        if source_subdirectory and not re.fullmatch(r"[a-z][a-z0-9_-]*", source_subdirectory):
            raise FixtureError("invalid NFS source subdirectory")
        self.prefix, self.command = prefix, command
        self.source_subdirectory = source_subdirectory
        self.access_mode = access_mode
        if type(publication_staging) is not bool or (publication_staging and access_mode != 'rw'):
            raise FixtureError('private publication staging requires a writable export')
        self.publication_staging = publication_staging

    def guard(self, env):
        if any(env.get(k) != v for k, v in {'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux',
                'ADDP_ONLINE_HOST': '1', 'ADDP_ONLINE_HOSTED': '1'}.items()):
            raise FixtureError('requires an exclusive GitHub Hosted Linux Runner')
        if self.command(['uname', '-sm']) != 'Linux x86_64':
            raise FixtureError('requires Linux x86_64')
        if not re.fullmatch(self.prefix + r'-[0-9]+-[0-9]+', env.get('ADDP_ONLINE_TEST_RUN_ID', '')):
            raise FixtureError('invalid NFS run identity')
        secret = Path(env['ADDP_ONLINE_SECRET_DIR'])
        if not secret.is_absolute() or secret.resolve() != secret or not secret.is_dir() or secret.stat().st_uid != os.getuid() or secret.stat().st_mode & 0o077:
            raise FixtureError('requires an owned private secret directory')
        return secret

    def owned_root(self, secret, run_id):
        state = secret / (self.prefix + '-root')
        if state.is_symlink() or not state.is_file():
            raise FixtureError('missing NFS root state')
        root = Path(state.read_text().strip())
        if (root.parent != Path('/tmp').resolve() or not re.fullmatch('addp-' + self.prefix + r'-[A-Za-z0-9_]+', root.name)
            or root.resolve() != root or not root.is_dir() or root.stat().st_uid != os.getuid()
            or (root / '.addp-online-owner').is_symlink()
            or (root / '.addp-online-owner').read_text() != run_id):
            raise FixtureError('NFS root ownership mismatch')
        return root

    def lifecycle(self, action, secret, run_id, *, compose_bridge=None):
        state = secret / (self.prefix + '-root')
        export = Path('/etc/exports.d') / f'addp-{run_id}.exports'
        descriptor = secret / (self.prefix + '-nfs-engine.json')
        if state.is_symlink() or export.is_symlink() or descriptor.is_symlink():
            raise FixtureError('refusing symlink fixture state or export')
        if action == 'start':
            if state.exists() or export.exists() or descriptor.exists() or self.command(['sudo', 'exportfs', '-s']):
                raise FixtureError('refusing existing state or NFS exports')
            server = '127.0.0.1'
            clients = [server]
            if compose_bridge is not None:
                name, project = compose_bridge
                network, = json.loads(self.command(['docker', 'network', 'inspect', name]))
                labels = network.get('Labels') or {}
                if (network.get('Name') != name or network.get('Driver') != 'bridge' or network.get('Scope') != 'local'
                        or labels.get('com.docker.compose.project') != project
                        or labels.get('com.docker.compose.network') != 'default'):
                    raise FixtureError('NFS requires the owned Compose fixture bridge')
                private_ranges = tuple(map(ipaddress.ip_network, ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')))
                address, = network['IPAM']['Config']
                subnet = ipaddress.IPv4Network(address['Subnet'])
                gateway = ipaddress.IPv4Address(address['Gateway'])
                if (not any(subnet.subnet_of(private) for private in private_ranges) or gateway not in subnet
                        or gateway in (subnet.network_address, subnet.broadcast_address)):
                    raise FixtureError('NFS requires a private IPv4 bridge subnet and gateway')
                server = str(gateway)
                clients.append(str(subnet))
            root = Path(tempfile.mkdtemp(prefix='addp-' + self.prefix + '-', dir='/tmp'))
            state.write_text(str(root)); state.chmod(0o600)
            (root / '.addp-online-owner').write_text(run_id)
            root.chmod(0o755); (root / 'outputs').mkdir(mode=0o755)
            source = root / self.source_subdirectory if self.source_subdirectory else root
            if source != root: source.mkdir(mode=0o755)
            connection = {'server': server, 'export_path': str(source)}
            if self.publication_staging:
                stage = source / '.addp-publication'
                stage.mkdir(mode=0o700)
                stage.chmod(0o700)
                connection['publication_staging_path'] = stage.name
            self.command(['sudo', 'mkdir', '-p', str(export.parent)])
            options = f'({self.access_mode},sync,no_subtree_check,insecure,root_squash)'
            self.command(['sudo', 'tee', str(export)], input=f"{source} {' '.join(client + options for client in clients)}\n")
            self.command(['sudo', 'systemctl', 'start', 'rpcbind.service', 'nfs-kernel-server.service'])
            self.command(['sudo', 'exportfs', '-ra'])
            if str(source) not in [line.split()[0] for line in self.command(['showmount', '-e', '127.0.0.1']).splitlines()[1:]]:
                raise FixtureError('NFS export not discoverable')
            evidence = {'started': True}
            if compose_bridge is not None:
                active = self.command(['sudo', 'exportfs', '-s']).splitlines()
                observed = {}
                for line in active:
                    path, *exports = line.split()
                    if path != str(source):
                        raise FixtureError('unexpected active NFS export path')
                    for target in exports:
                        client, _, flags = target.partition('(')
                        observed[client] = set(flags.removesuffix(')').split(','))
                if set(observed) != set(clients) or any('root_squash' not in flags for flags in observed.values()):
                    raise FixtureError('active NFS export clients or root squash differ from fixture')
                evidence.update(root_squash=True, clients=clients)
            with descriptor.open('x') as stream:
                descriptor.chmod(0o600)
                json.dump({'name': f'Hosted {self.prefix} NFS', 'description': 'Disposable spatial persistence T4 fixture',
                    'engine_type': 'nfs', 'engine_origin': 'general',
                    'connection_info': connection}, stream)
            return evidence
        if action != 'stop':
            raise FixtureError('unknown NFS lifecycle action')
        if not state.exists():
            if export.exists() or descriptor.exists():
                raise FixtureError('NFS export without ownership state')
            return {'cleanup': 'not_started'}
        root = self.owned_root(secret, run_id)
        self.command(['sudo', 'rm', '-f', str(export)]); self.command(['sudo', 'exportfs', '-ra'])
        if self.command(['sudo', 'exportfs', '-s']):
            raise FixtureError('unexpected remaining NFS exports')
        self.command(['sudo', 'systemctl', 'stop', 'nfs-kernel-server.service', 'rpcbind.service', 'rpcbind.socket'])
        self.command(['sudo', 'rm', '-rf', '--', str(root)])
        state.unlink(); descriptor.unlink(missing_ok=True)
        if root.exists() or export.exists():
            raise FixtureError('NFS cleanup has residuals')
        return {'cleanup': 'passed', 'nfs_export_removed': True, 'owned_root_removed': True}


def run_runtime_worker(command, runtime, suite, script, action, root, names):
    info = json.loads(command(['docker', 'inspect', runtime]))[0]
    labels = info['Config']['Labels']
    if (labels.get('com.addp.online-runtime') != suite
        or labels.get('com.addp.online-run-id') != os.environ['ADDP_ONLINE_TEST_RUN_ID']
        or info['Config']['Cmd'] != ['sh', 'container_entrypoint.sh']):
        raise FixtureError('foreign Runtime or non-product entry')
    payload = command(['docker', 'exec', '-i', runtime, 'python', '-', '--worker', action, str(root), *names],
                      input=script.read_text())
    return json.loads(payload)


def run_private_publication_oracle(command, runtime, suite, script, action, root, names):
    run = os.environ['ADDP_ONLINE_TEST_RUN_ID']
    info, = json.loads(command(['docker', 'inspect', runtime]))
    labels = info['Config']['Labels']
    if (labels.get('com.addp.online-runtime') != suite or labels.get('com.addp.online-run-id') != run
        or info['Config']['Cmd'] != ['sh', 'container_entrypoint.sh'] or not info['State']['Running']
        or info.get('Mounts') or not re.fullmatch(r'sha256:[0-9a-f]{64}', info['Image'])):
        raise FixtureError('requires the owned default-entry Runtime without business mounts')
    stage = root / '.addp-publication'
    if stage.is_symlink() or not stage.is_dir() or stage.stat().st_uid != os.getuid() or stage.stat().st_mode & 0o7777 != 0o700:
        raise FixtureError('owned private publication staging missing')
    if action in ('oracle', 'verify'):
        if any(stage.iterdir()):
            raise FixtureError('file publication staging leaked a private entry')
        workspace_check = ('from pathlib import Path; import tempfile,sys; '
                           'root=Path(tempfile.gettempdir()); '
                           'sys.exit(any(p.name.startswith(("addp-raster-", "addp-workflow-")) for p in root.iterdir()))')
        command(['docker', 'exec', runtime, 'python', '-c', workspace_check])
    # Only the independent oracle gets the bind mount, with no network access.
    worker_args = ['docker', 'run', '--rm', '-i', '--network', 'none',
                   '--name', runtime+'-oracle', '--label', f'com.addp.online-run-id={run}',
                   '--user', f'{os.getuid()}:{os.getgid()}', '--entrypoint', 'python',
                   '--mount', f'type=bind,source={root},target={root}',
                   info['Image'], '-', '--worker', action, str(root), *names]
    result = json.loads(command(worker_args, input=script.read_text()))
    if action in ('oracle', 'verify'):
        result['publication_staging_empty'] = True
        result['runtime_business_mounts'] = 0
    return result
