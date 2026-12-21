#!/usr/bin/env python3
"""Owner-side expiry checks and same-identity renewal for local metrics sources."""
import argparse
from datetime import datetime, timezone
import os
import plistlib
import shutil
from pathlib import Path
import re
import runpy
import secrets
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
    csr = openssl('x509', '-x509toreq', '-signkey', path.parent / 'server.key',
                  '-passin', 'pass:', data=previous)
    with tempfile.TemporaryDirectory(dir=root) as scratch:
        profile = Path(scratch) / 'profile'
        profile.write_text(PROFILE)
        result = openssl('x509', '-req', '-CA', ca, '-CAkey', signer, '-passin', 'pass:',
                         '-set_serial', str(secrets.randbits(159) or 1), '-days', days,
                         '-extfile', profile, '-sha256', data=csr)
    verify_leaf(result, ca, key)
    if (not expires < dates(result)[1] <= end or
            openssl('x509', '-noout', '-subject', data=previous) !=
            openssl('x509', '-noout', '-subject', data=result)):
        raise ValueError('replacement does not preserve identity or extend validity')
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


def launch_agent(root):
    binary = shutil.which('openssl')
    if not binary or not openssl('version').startswith(('OpenSSL 3.', 'OpenSSL 4.')):
        raise ValueError('OpenSSL 3 or 4 required')
    return plistlib.dumps({
        'Label': 'local.addp.metrics-certificates',
        'RunAtLoad': True, 'StartInterval': DAY,
        'ProgramArguments': [sys.executable, '-I', str(Path(__file__).resolve()),
                             'renew', '--root', str(root), '--notify'],
        'EnvironmentVariables': {'PATH': f'{Path(binary).absolute().parent}:/usr/bin:/bin'},
        'StandardErrorPath': str(root / 'metrics-certificates.log'),
        'StandardOutPath': str(root / 'metrics-certificates.log'),
    })


def report(root, issues, updated):
    path = root / 'metrics-certificates.status'
    previous = private['read'](path, 0o600)[0] if os.path.lexists(path) else None
    lines = [*issues, *('reload-required ' + name for name in updated)]
    status = '\n'.join(lines) + '\n' if lines else 'ok\n'
    private['atomic'](path, status, 0o600, previous=previous)
    if not lines or previous == status or sys.platform != 'darwin':
        return
    message = '采集证书已更新，请安排重新加载' if updated else '采集证书临近到期或检查失败'
    subprocess.run(['/usr/bin/osascript', '-e',
                    f'display notification "{message}，详见 metrics-certificates.status" with title "ADDP 本机监控"'],
                   timeout=5, check=True, capture_output=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['check', 'renew', 'launch-agent'])
    parser.add_argument('--root', type=Path, required=True)
    parser.add_argument('--notify', action='store_true', help='publish private renewal status')
    args = parser.parse_args()
    root = args.root
    if (not root.is_absolute() or root.resolve() != root or root.is_relative_to(ROOT)
            or os.getenv('ENV') == 'production' or os.getenv('ADDP_ONLINE_HOST') == '1'
            or os.getenv('ADDP_ONLINE_HOSTED') == '1'):
        parser.error('local private development directory outside the repository required')
    directory(root)
    if args.action == 'launch-agent':
        sys.stdout.buffer.write(launch_agent(root))
        return 0
    if args.action == 'renew':
        with private['locked'](root):
            issues, updated = inspect(root, True)
            if args.notify:
                report(root, issues, updated)
    else:
        issues, updated = inspect(root, False)
    for name in updated:
        print('renewed; reload required', name)
    for issue in issues:
        print(issue, file=sys.stderr)
    print(f'renewed={len(updated)} issues={len(issues)}')
    return int(any(not issue.startswith('expiring ') for issue in issues))


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, OSError, subprocess.SubprocessError):
        sys.exit('Cannot check local metrics certificates. Check ownership, lock and OpenSSL.')
