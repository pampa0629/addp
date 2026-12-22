#!/usr/bin/env python3
"""Owner-side expiry checks and same-identity renewal for local metrics sources."""
import argparse
from datetime import datetime, timezone
import importlib.util
import json
import os
import plistlib
import shutil
from pathlib import Path
import re
import runpy
import secrets
import socket
import ssl
import stat
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
private = runpy.run_path(str(ROOT / 'scripts/utils/private-state.py'))
DAY = 86400
WARN = 21 * DAY
RENEW = 7 * DAY
FRONTEND = 'frontend-vite-metrics/tls'
SOURCE = re.compile(r'process-[a-z0-9_-]+|geopython-metrics|meilisearch-metrics|' + FRONTEND)
# Only reissue the existing loopback server profile. Never copy arbitrary CSR extensions.
PROFILE = """basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=IP:127.0.0.1,DNS:host.docker.internal
subjectKeyIdentifier=hash
authorityKeyIdentifier=keyid,issuer
"""


def openssl(*args, data=None):
    return subprocess.run(['openssl', *map(str, args)], input=data or '', text=True,
                          capture_output=True, timeout=5, check=True,
                          env={'PATH': os.environ['PATH'], 'LC_ALL': 'C',
                               'OPENSSL_CONF': os.devnull}).stdout


def dates(pem):
    fields = openssl('x509', '-noout', '-dates', data=pem).splitlines()
    return tuple(ssl.cert_time_to_seconds(field.split('=', 1)[1]) for field in fields)


def read(path, *, key=False):
    mode = stat.S_IMODE(path.lstat().st_mode)
    if mode not in ((0o600,) if key else (0o600, 0o644)):
        raise ValueError('invalid file protection')
    return private['read'](path, mode)[0]


def directory(path):
    info = path.lstat()
    if (not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid()
            or stat.S_IMODE(info.st_mode) != 0o700):
        raise ValueError('private directory required')


def verify_leaf(pem, ca, key, *, previous=False):
    openssl('verify', '-x509_strict', '-CAfile', ca, '-no-CApath', '-no-CAstore',
            '-purpose', 'sslserver', '-verify_ip', '127.0.0.1',
            *(['-no_check_time'] if previous else []), data=pem)
    public = openssl('x509', '-pubkey', '-noout', data=pem)
    if public != openssl('pkey', '-pubout', '-passin', 'pass:', data=key):
        raise ValueError('source key mismatch')
    extensions = openssl('x509', '-noout', '-ext',
                         'basicConstraints,keyUsage,extendedKeyUsage,subjectAltName', data=pem)
    if {line.strip() for line in extensions.splitlines() if line.startswith(' ')} != {
        'CA:FALSE', 'Digital Signature, Key Encipherment', 'TLS Web Server Authentication',
        'IP Address:127.0.0.1, DNS:host.docker.internal'
    }:
        raise ValueError('unexpected source profile')


def renew_leaf(root, path, previous, expires, now):
    ca = root / 'authorities/source.crt'
    directory(ca.parent)
    directory(path.parent)
    if path.parent.name == 'tls':
        directory(path.parent.parent)
    authority = read(ca)
    start, end = dates(authority)
    # Reserve a minute so OpenSSL's relative validity never crosses the issuer expiry.
    days = min(30, int((end - now - 60) // DAY))
    if start > now or days < 1 or read(path.parent / 'ca.crt') != authority:
        raise ValueError('issuer unavailable')
    if expires > now and now + days * DAY < expires + DAY:
        return False
    key = read(path.parent / 'server.key', key=True)
    verify_leaf(previous, ca, key, previous=True)
    signer = ca.with_suffix('.key')
    read(signer, key=True)
    result = issue(path, previous, ca, PROFILE, days)
    verify_leaf(result, ca, key)
    if dates(result)[1] > end:
        raise ValueError('replacement does not preserve identity or extend validity')
    # Preserve the pre-renewal public pair even if maintain runs a day later.
    record_pending(root,[path.parent],{path:(previous,result)})
    private['atomic'](path, result, stat.S_IMODE(path.lstat().st_mode), previous=previous)
    return True


def inspect(root, renew):
    now = time.time()
    issues, updated = [], []
    paths = set(root.glob('*/*.crt'))
    seen = set()
    for folder in root.iterdir():
        if SOURCE.fullmatch(folder.name):
            paths.add(folder / 'server.crt')
    if (root / 'frontend-vite-metrics').exists():
        paths.add(root / FRONTEND / 'server.crt')
    paths.add(root / 'authorities/source.crt')
    for path in sorted(paths, key=lambda p: (p.parent.name != 'authorities', p)):
        name = path.relative_to(root).as_posix()
        try:
            if path.resolve() != path:
                raise ValueError('linked source')
            pem = read(path)
            # One warning per issuer even when many source directories contain a copy.
            if pem in seen and path.name.endswith('ca.crt'):
                continue
            if path.parent.name == 'authorities':
                seen.add(pem)
            start, end = dates(pem)
            if start > now:
                raise ValueError('not yet valid')
            if (renew and path.name == 'server.crt' and SOURCE.fullmatch(name.rsplit('/', 1)[0])
                    and end - now <= RENEW and renew_leaf(root, path, pem, end, now)):
                updated.append(name)
                end = dates(read(path))[1]
            if end - now <= WARN:
                state = 'expired' if end <= now else 'expiring'
                issues.append(f'{state} {name} {datetime.fromtimestamp(end, timezone.utc).isoformat()}')
        except (ValueError, OSError, subprocess.SubprocessError):
            issues.append(f'failed {name}')
    return issues, updated


# Only these local roles may be reissued, with the original subject, key and SAN.
CLIENT = 'extendedKeyUsage=clientAuth\n'
SERVER = 'extendedKeyUsage=serverAuth\nsubjectAltName='
ROLES = {
    'admission/client.crt': ('source', CLIENT),
    'deployment/collector.crt': ('source', CLIENT),
    'center/health.crt': ('center', CLIENT),
    'query/client.crt': ('center', CLIENT),
    'center/server.crt': ('center', SERVER + 'DNS:localhost,DNS:prometheus,IP:127.0.0.1\n'),
    'control/server.crt': ('control', SERVER + 'DNS:metrics-control,DNS:localhost\n'),
}
AUTHORITY = 'basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign,cRLSign\n'
IDENTIFIERS = 'subjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid:always\n'
PUBLIC_PAIR = ('ca.crt', 'server.crt')


def protected_folder(path):
    # Prometheus runs as nobody. Its read-only volume is below an owner-only parent.
    if path.resolve() != path or path.stat().st_uid != os.getuid():
        raise ValueError('unowned directory')
    if path.name in ('center', 'source', 'deployment', 'control'):
        directory(path.parent)
        if not path.is_dir() or stat.S_IMODE(path.stat().st_mode) not in (0o700, 0o755):
            raise ValueError('invalid container directory')
    else:
        directory(path)


def identity(pem):
    fields = openssl('x509', '-noout', '-subject', '-pubkey', '-ext',
                     'basicConstraints,keyUsage,extendedKeyUsage,subjectAltName', data=pem)
    # X.509 extension order is insignificant. Keep each header with its value.
    base, *extensions = fields.split('X509v3 ')
    return base, sorted(extensions)


def issue(path, previous, issuer, profile, days):
    key = path.with_suffix('.key')
    protected_folder(key.parent)
    material = read(key, key=key.parent.name not in ('center', 'source', 'deployment', 'control'))
    if openssl('x509', '-pubkey', '-noout', data=previous) != openssl('pkey', '-pubout', '-passin', 'pass:', data=material):
        raise ValueError('key mismatch')
    ca = issuer is None
    if ca:
        args = ['-signkey', key, '-clrext']
        request = previous
    else:
        request = openssl('x509', '-x509toreq', '-signkey', key, '-passin', 'pass:', data=previous)
        args = ['-req', '-CA', issuer, '-CAkey', issuer.with_suffix('.key')]
    # Keep the extension file outside the exact three-file TLS directory.
    with tempfile.TemporaryDirectory() as scratch:
        ext = Path(scratch) / 'profile'
        ext.write_text(profile + ('' if 'subjectKeyIdentifier=' in profile else IDENTIFIERS))
        result = openssl('x509', *args, '-passin', 'pass:', '-set_serial', str(secrets.randbits(159) or 1),
                         '-days', days, '-extfile', ext, '-sha256', data=request)
    if identity(previous) != identity(result) or dates(result)[1] <= dates(previous)[1]:
        raise ValueError('unexpected certificate change')
    return result


def verify_chain(pem, issuer, purpose, *, expired=False):
    openssl('verify', '-x509_strict', '-no-CAfile', '-no-CApath', '-no-CAstore', '-trusted', issuer,
            *(['-no_check_time'] if expired else []), '-purpose', purpose, data=pem)


def plan(root, deployment, folders, now, issues):
    """Prepare every public replacement before publishing any. No private key copies."""
    changes = {}
    directory(root)
    directory(root / 'authorities')
    profiles = dict(ROLES)
    copies = {'center/ca.crt': 'center', 'query/ca.crt': 'center',
              'deployment/control-ca.crt': 'control', 'deployment/source-ca.crt': 'source',
              'admission/ca.crt': 'source'}
    for folder in folders:
        profile = PROFILE
        if folder == 'source':
            profile = profile.replace('DNS:host.docker.internal', 'DNS:host.docker.internal,DNS:localhost')
        elif folder == 'supermap-runtime-metrics':
            profile = profile.replace(',DNS:host.docker.internal', '')
        profiles[folder + '/server.crt'] = ('source', profile)
        copies[folder + '/ca.crt'] = 'source'

    with tempfile.TemporaryDirectory(dir=root) as scratch:
        for kind in ('center', 'control', 'source'):
            ca = root / 'authorities' / (kind + '.crt')
            original = read(ca)
            read(ca.with_suffix('.key'), key=True)
            start, end = dates(original)
            if not start <= now < end:
                raise ValueError('issuer requires manual recovery')
            openssl('verify', '-check_ss_sig', '-x509_strict', '-trusted', ca, ca)
            successor = original
            if end - now <= WARN:
                successor = issue(ca, original, None, AUTHORITY, 90)
                changes[ca] = (original, successor)
            # The unchanged public key must validate both generations.
            trust = Path(scratch) / ca.name
            trust.write_text(successor)
            openssl('verify', '-check_ss_sig', '-x509_strict', '-trusted', trust, trust)
            new_end = dates(successor)[1]
            for name, owner in copies.items():
                if owner != kind:
                    continue
                dest = root / name
                protected_folder(dest.parent)
                prior = read(dest)
                if prior != original:
                    if name in ('admission/ca.crt', 'query/ca.crt', 'center/ca.crt') or name.startswith('deployment/'):
                        raise ValueError('issuer copy mismatch: ' + name)
                    # A quarantined endpoint can still hold the previous self-signed
                    # issuer. Pin its key, subject and CA profile before checking its
                    # own signature. It is never installed as a new trust anchor.
                    if identity(prior) != identity(original):
                        raise ValueError('issuer copy mismatch: ' + name)
                    openssl('verify', '-check_ss_sig', '-x509_strict', '-no_check_time', '-trusted', dest, dest)
                if prior != successor:
                    changes[dest] = (prior, successor)
            for name, (owner, profile) in profiles.items():
                if owner != kind:
                    continue
                path = root / name
                try:
                    protected_folder(path.parent)
                    pem = read(path)
                    purpose = 'sslclient' if profile == CLIENT else 'sslserver'
                    verify_chain(pem, ca, purpose, expired=True)
                    begin, expires = dates(pem)
                    if begin > now:
                        raise ValueError('future certificate')
                    if expires - now <= RENEW or (original != successor and expires <= end):
                        days = min(30, int((new_end - now - 60) // DAY))
                        replacement = issue(path, pem, ca, profile, days)
                        verify_chain(replacement, trust, purpose)
                        if dates(replacement)[1] > new_end:
                            raise ValueError('issuer lifetime exceeded')
                        changes[path] = (pem, replacement)
                except (ValueError, OSError, subprocess.SubprocessError):
                    if name in ROLES:
                        raise
                    # Isolate an invalid optional source. Never grant it a new identity.
                    issues.append('invalid-source ' + name)
                    changes.pop(path.parent / 'ca.crt', None)
    # The active Prometheus deployment can be outside the original directory.
    # Only its source credentials are ours. Gateway control has a separate issuer.
    if deployment != root / 'deployment':
        protected_folder(deployment)
        for name in ('source-ca.crt', 'collector.crt'):
            source = root / 'deployment' / name
            if read(deployment / name) != read(source):
                raise ValueError('unmatched deployment')
            if source in changes:
                changes[deployment / name] = changes[source]
    return changes


def publish(changes):
    applied = []
    try:
        for path, (old, new) in changes.items():
            mode = stat.S_IMODE(path.lstat().st_mode)
            private['atomic'](path, new, mode, previous=old)
            applied.append((path, mode, old, new))
    except Exception:
        for path, mode, old, new in reversed(applied):
            private['atomic'](path, old, mode, previous=new)
        raise


def local_targets(root, manager):
    """Resolve only the trusted local deployment, never a supplied host or shell."""
    configs = {s: manager.environment(s, os.environ) for s in ('infra', 'business')}
    infra = configs['infra']
    if (infra.get('ENV') != 'development' or infra.get('ADDP_METRICS_TLS_DIR') != str(root / 'center')
            or any(c.get('ENV') == 'production' or c.get('ADDP_ONLINE_HOST') == '1'
                   or c.get('ADDP_ONLINE_HOSTED') == '1' for c in configs.values())):
        raise ValueError('not the local development deployment')
    deployment = Path(infra['ADDP_METRICS_DEPLOYMENT_DIR'])
    if not deployment.is_absolute() or deployment.is_relative_to(ROOT):
        raise ValueError('external deployment required')
    targets = {}

    def add(folder, listen, scope=None, kind=None):
        path = Path(folder)
        if (path.parent != root or path in targets or path.resolve() != path
                or not re.fullmatch(r'[a-z][a-z0-9_-]*', path.name)):
            raise ValueError('unexpected source path')
        targets[path] = (listen, scope, kind)

    for scope, kind in manager.selection((), ()):
        env = configs['infra' if scope == 'host' else scope]
        prefix = manager.PROVIDERS[kind][1]
        if manager.enabled(kind, env):
            add(env[prefix + '_TLS_DIR'], env[prefix + '_LISTEN'], scope, kind)
    parse = runpy.run_path(str(ROOT / 'scripts/dev/process-metrics-launch.py'))['parse_plan']
    for item in parse(infra.get('ADDP_DEV_PROCESS_METRICS_PLAN', '')).values():
        add(item['tls_dir'], item['listen'])
    for name in ('GEOPYTHON', 'DOCUMENT', 'POINTCLOUD', 'MODEL3D', 'SPARK_WORKFLOW', 'DUCKDB', 'INFERENCE', 'SUPERMAP'):
        prefix = 'ADDP_' + name + '_METRICS'
        if infra.get(prefix + '_TLS_DIR'):
            add(infra[prefix + '_TLS_DIR'], infra[prefix + '_LISTEN'])
    front = root / FRONTEND
    if front.exists():
        protected_folder(front.parent)
        protected_folder(front)
        plist = front.parent / 'frontend-vite-metrics.plist'
        job = plistlib.loads(read(plist, key=True).encode())
        args = job['ProgramArguments']
        if (job['Label'] != 'local.addp.frontend-vite-metrics'
                or args[0] != str(front.parent / 'frontend-metrics-source')
                or args[args.index('-tls-dir') + 1] != str(front)):
            raise ValueError('unexpected frontend job')
        targets[front] = (args[args.index('-listen') + 1], None, 'vite')
    for listen, _, _ in targets.values():
        if not re.fullmatch(r'127[.]0[.]0[.]1:[1-9][0-9]{0,4}', listen) or int(listen.split(':')[1]) > 65535:
            raise ValueError('only local listeners supported')
    return deployment, targets, configs


def live_certificate(root, listen, expected, *, center=False):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    client = root / ('query' if center else 'admission')
    context.load_verify_locations(cafile=str(client / 'ca.crt'))
    context.load_cert_chain(client / 'client.crt', client / 'client.key')
    host, port = listen.split(':')
    with socket.create_connection((host, int(port)), timeout=3) as sock:
        with context.wrap_socket(sock, server_hostname=host) as conn:
            if conn.getpeercert(binary_form=True) != ssl.PEM_cert_to_DER_cert(expected):
                return False
            # Complete mutual authentication, including a possible TLS 1.3 client alert.
            route = b'/-/ready' if center else b'/metrics'
            conn.sendall(b'GET ' + route + b' HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n')
            with conn.makefile('rb') as response:
                return response.readline(128).startswith((b'HTTP/1.1 200 ', b'HTTP/1.0 200 '))


def activate(manager, configs, folder, target, rotation):
    _, scope, kind = target
    if kind == 'vite':
        label = f'gui/{os.getuid()}/local.addp.frontend-vite-metrics'
        state = subprocess.run(['/bin/launchctl', 'print', label], check=True, capture_output=True, text=True, timeout=10)
        if not all(line in map(str.strip, state.stdout.splitlines()) for line in (
                'program = ' + str(folder.parent / 'frontend-metrics-source'),
                'path = ' + str(folder.parent / 'frontend-vite-metrics.plist'), 'state = running')):
            raise ValueError('frontend job ownership changed')
        subprocess.run(['/bin/launchctl', 'kickstart', '-k', label], capture_output=True, check=True, timeout=30)
        return
    env = configs['infra' if scope == 'host' else scope]
    if not manager.enabled(kind, env) or not manager.status(kind, scope, env)[1]:
        raise ValueError('source no longer enabled and running')
    provider = manager.load(ROOT / 'scripts/infra' / manager.PROVIDERS[kind][0])
    if kind == 'node':
        provider.recovery.manage('up', env, provider.PROJECT, provider.installation_inputs,
                                 lambda: provider._run('up', env), rotation=rotation)
        return
    args = [scope, kind] if kind in manager.COMPONENTS else [scope]
    provider.run('recover', *args, env, rotation=rotation)


def record_pending(root, targets, changes):
    # Keep the exact prior public pair across failed activation and later daily runs.
    path = root / 'metrics-certificates.pending'
    previous = private['read'](path, 0o600)[0] if os.path.lexists(path) else None
    pending = json.loads(previous) if previous else {}
    for folder in targets:
        name = str(folder.relative_to(root))
        if any(folder / n in changes for n in PUBLIC_PAIR):
            pending.setdefault(name, {n: changes[folder / n][0] if folder / n in changes
                                     else read(folder / n) for n in PUBLIC_PAIR})
    def save():
        nonlocal previous
        value = json.dumps(pending, sort_keys=True)
        private['atomic'](path, value, 0o600, previous=previous)
        previous = value
    save()
    return pending, save


def apply_pending(root, manager, targets, configs, changes):
    pending, save = record_pending(root, targets, changes)
    publish(changes)
    issues = []
    for folder, target in targets.items():
        name = str(folder.relative_to(root))
        listen, _, kind = target
        try:
            current = {n: read(folder / n) for n in PUBLIC_PAIR}
            needs_activation = name in pending
            if needs_activation and kind:
                before = pending.get(name, current)
                rotation = tuple({n: pair[n].encode() for n in PUBLIC_PAIR} for pair in (before, current))
                activate(manager, configs, folder, target, rotation)
            deadline = time.monotonic() + (15 if needs_activation and kind else 0)
            while True:
                try:
                    if live_certificate(root, listen, current['server.crt']):
                        if name in pending:
                            del pending[name]
                            save()
                        break
                except OSError:
                    pass
                if time.monotonic() >= deadline:
                    issues.append(f'reload-required {name} {listen}')
                    break
                time.sleep(.5)
        except (ValueError, OSError, KeyError, RuntimeError, subprocess.SubprocessError):
            issues.append(f'activation-failed {name} {listen}')
    return issues


def maintain(root):
    spec = importlib.util.spec_from_file_location('local_metrics_sources', ROOT / 'scripts/infra/metrics-sources.py')
    api = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(api)
    deployment, targets, configs = local_targets(root, api)
    url = configs['infra'].get('MONITOR_PROMETHEUS_URL', '')
    match = re.fullmatch(r'https://(?:localhost|127[.]0[.]0[.]1):([1-9][0-9]{0,4})', url)
    if not match or int(match[1]) > 65535:
        raise ValueError('local metrics center required')
    center = '127.0.0.1:' + match[1]
    folders = [str(p.relative_to(root)) for p in targets]
    issues = []
    changes = plan(root, deployment, folders, time.time(), issues)
    valid = {p: t for p, t in targets.items()
             if 'invalid-source ' + str(p.relative_to(root) / 'server.crt') not in issues}
    issues.extend(apply_pending(root, api, valid, configs, changes))
    try:
        if not live_certificate(root, center, read(root / 'center/server.crt'), center=True):
            issues.append('reload-required center ' + center)
    except OSError:
        issues.append('activation-failed center ' + center)
    issues.extend(inspect(root, False)[0])
    return issues, [str(path.relative_to(root)) if path.is_relative_to(root)
                    else 'active-deployment/' + path.name for path in changes]


def launch_agent(root, activate=False):
    binary = shutil.which('openssl')
    if not binary or not openssl('version').startswith(('OpenSSL 3.', 'OpenSSL 4.')):
        raise ValueError('OpenSSL 3 or 4 required')
    search = [str(Path(binary).absolute().parent)]
    if activate:
        docker = shutil.which('docker')
        if not docker:
            raise ValueError('Docker CLI required')
        search.append(str(Path(docker).absolute().parent))
    return plistlib.dumps({
        'Label': 'local.addp.metrics-certificates',
        'RunAtLoad': True, 'StartInterval': DAY,
        'ProgramArguments': [sys.executable, '-I', str(Path(__file__).resolve()),
                             'maintain' if activate else 'renew', '--root', str(root), '--notify'],
        'EnvironmentVariables': {'PATH': ':'.join(dict.fromkeys([*search, '/usr/bin', '/bin', '/usr/sbin', '/sbin']))},
        'StandardErrorPath': str(root / 'metrics-certificates.log'),
        'StandardOutPath': str(root / 'metrics-certificates.log'),
    })


def report(root, issues, updated):
    path = root / 'metrics-certificates.status'
    previous = private['read'](path, 0o600)[0] if os.path.lexists(path) else None
    lines = [*issues, *('reload-required ' + name for name in updated)]
    status = '\n'.join(lines) + '\n' if lines else 'ok\n'
    private['atomic'](path, status, 0o600, previous=previous)
    if (not lines and previous is None) or previous == status or sys.platform != 'darwin':
        return
    message = '采集证书已更新，请安排重新加载' if updated else '采集证书临近到期或检查失败'
    if not lines:
        message = '本次采集证书检查已恢复正常'
    elif any(line.startswith(('failed ', 'invalid-source ', 'expired ')) for line in lines):
        message = '采集证书维护失败，请核对异常来源'
    elif any(line.startswith(('activation-failed', 'reload-required')) for line in lines):
        message = '采集证书尚未生效，请核对对应来源'
    try:
        subprocess.run(['/usr/bin/osascript', '-e',
                        f'display notification "{message}，详见 metrics-certificates.status" with title "ADDP 本机监控"'],
                       timeout=5, check=True, capture_output=True)
    except (OSError, subprocess.SubprocessError):
        # Retain the diagnosis, but do not deduplicate a delivery that failed.
        private['atomic'](path, 'notification-failed\n' + status, 0o600, previous=status)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['check', 'renew', 'maintain', 'launch-agent'])
    parser.add_argument('--root', type=Path, required=True)
    parser.add_argument('--activate', action='store_true', help='generate an agent with local activation enabled')
    parser.add_argument('--notify', action='store_true', help='publish private renewal status')
    args = parser.parse_args()
    root = args.root
    if (not root.is_absolute() or root.resolve() != root or root.is_relative_to(ROOT)
            or os.getenv('ENV') == 'production' or os.getenv('ADDP_ONLINE_HOST') == '1'
            or os.getenv('ADDP_ONLINE_HOSTED') == '1'):
        parser.error('local private development directory outside the repository required')
    directory(root)
    if args.activate and args.action != 'launch-agent':
        parser.error('--activate is only for launch-agent')
    if args.action == 'launch-agent':
        sys.stdout.buffer.write(launch_agent(root, args.activate))
        return 0
    if args.action == 'maintain':
        if sys.platform != 'darwin':
            parser.error('maintenance requires the local macOS deployment')
        with private['locked'](root):
            try:
                issues, updated = maintain(root)
            except (ValueError, OSError, KeyError, IndexError, RuntimeError, subprocess.SubprocessError):
                issues, updated = ['failed local certificate maintenance',*inspect(root,False)[0]], []
            if args.notify:
                report(root, issues, [])
    elif args.action == 'renew':
        with private['locked'](root):
            issues, updated = inspect(root, True)
            if args.notify:
                report(root, issues, updated)
    else:
        issues, updated = inspect(root, False)
    for name in updated:
        print('updated' if args.action == 'maintain' else 'renewed; reload required', name)
    for issue in issues:
        print(issue, file=sys.stderr)
    print(f'renewed={len(updated)} issues={len(issues)}')
    return int(any(not issue.startswith('expiring ') for issue in issues))


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, OSError, subprocess.SubprocessError):
        sys.exit('Cannot check local metrics certificates. Check ownership, lock and OpenSSL.')
