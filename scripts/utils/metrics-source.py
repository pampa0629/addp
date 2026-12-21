"""Fixed private deployment-source transport, image and container ownership."""
import base64
from functools import wraps
import hashlib
import importlib.util
import io
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tarfile
import tempfile
from urllib.parse import urlsplit

spec=importlib.util.spec_from_file_location('metrics_source_private',Path(__file__).with_name('private-state.py'))
private=importlib.util.module_from_spec(spec);spec.loader.exec_module(private)

spec=importlib.util.spec_from_file_location('source_metrics_project',Path(__file__).with_name('metrics-project.py'))
group=importlib.util.module_from_spec(spec);spec.loader.exec_module(group)

RECOVERY_REASONS = frozenset({'source-image-unavailable','source-layout-changed'})
TLS_REASONS = frozenset({'chain', 'not-yet-valid', 'expired', 'purpose', 'name', 'key', 'unknown'})
# OpenSSL X509_V_ERR values; unlisted or conflicting evidence stays unknown.
TLS_VERIFY_CODES = {2:'chain', 7:'chain', 18:'chain', 19:'chain', 20:'chain', 21:'chain',
    9:'not-yet-valid', 10:'expired', 26:'purpose', 62:'name', 64:'name',
    79:'chain', 80:'chain', 81:'chain', 82:'chain', 85:'chain', 86:'chain',
    89:'chain', 90:'chain', 91:'chain', 92:'chain'}
OBSERVATION_STAGES = frozenset({'transport-check', 'private-state', 'identity-recheck',
    'connection-check', 'deployment-check', 'account-plan', 'account-update',
    'source-check', 'source-stop', 'source-build', 'source-start'})


def observed(stage):
    """Annotate the original exception, preserving a more specific inner stage."""
    if stage not in OBSERVATION_STAGES:
        raise ValueError('Unknown metrics observation stage')
    def decorate(operation):
        @wraps(operation)
        def call(*args, **kwargs):
            try:
                return operation(*args, **kwargs)
            except Exception as error:
                error.observation_stage = getattr(error, 'observation_stage', stage)
                raise
        return call
    return decorate

RUNTIME = ('{"image":{{json .Image}},"user":{{json .Config.User}},'
           '"read_only":{{json .HostConfig.ReadonlyRootfs}},"privileged":{{json .HostConfig.Privileged}},'
           '"cap_add":{{json .HostConfig.CapAdd}},"cap_drop":{{json .HostConfig.CapDrop}},'
           '"security_opt":{{json .HostConfig.SecurityOpt}},"memory":{{json .HostConfig.Memory}},'
           '"nano_cpus":{{json .HostConfig.NanoCpus}},"pids":{{json .HostConfig.PidsLimit}}}')

def decode(value): return json.loads(value)


def tls_verify_reason(output):
    if isinstance(output, bytes):
        if len(output) > 4096: return 'unknown'
        try: output = output.decode('utf-8')
        except UnicodeDecodeError: return 'unknown'
    if not isinstance(output, str): return 'unknown'
    try:
        if len(output.encode('utf-8')) > 4096: return 'unknown'
    except UnicodeEncodeError:
        return 'unknown'
    codes = re.findall(r'^error ([0-9]{1,3}) at [0-9]{1,3} depth lookup: [^\r\n]+$', output, re.MULTILINE)
    if not 1 <= len(codes) <= 8: return 'unknown'
    reasons = {TLS_VERIFY_CODES.get(int(code), 'unknown') for code in codes}
    return reasons.pop() if len(reasons) == 1 else 'unknown'


def tls_error(kind, reason, message='Metrics source TLS verification failed'):
    error = kind(message)
    error.source_tls_reason = reason if reason in TLS_REASONS else 'unknown'
    return error


def verify_tls(directory, ip, error=ValueError):
    """One offline strict certificate check; callers own file protection rules."""
    try:
        subprocess.run(['openssl', 'verify', '-x509_strict', '-CAfile', str(directory/'ca.crt'), '-purpose', 'sslserver', '-verify_ip', str(ip), str(directory/'server.crt')], check=True, capture_output=True, timeout=5)
    except subprocess.CalledProcessError as failure:
        raise tls_error(error, tls_verify_reason(failure.stderr)) from None
    except (OSError, subprocess.SubprocessError):
        raise tls_error(error, 'unknown') from None
    try:
        public = subprocess.run(['openssl', 'x509', '-in', str(directory/'server.crt'), '-pubkey', '-noout'], check=True, capture_output=True, timeout=5).stdout
        key = subprocess.run(['openssl', 'pkey', '-in', str(directory/'server.key'), '-passin', 'pass:', '-pubout'], check=True, capture_output=True, timeout=5).stdout
    except (OSError, subprocess.SubprocessError):
        raise tls_error(error, 'unknown') from None
    if public != key:
        raise tls_error(error, 'key', 'Metrics source certificate key mismatch')


def write(path,value):
    previous=private.read(path,0o600)[0] if os.path.lexists(path) else None
    private.atomic(path,value,0o600,previous=previous)

@observed('transport-check')
def transport(env, root, prefix, error=ValueError):
    Error = error
    match = re.fullmatch(r'(\[[0-9a-f:]+\]|[0-9.]+):([1-9][0-9]{0,4})', env.get(prefix+'_LISTEN', ''))
    if not match:
        raise Error('Metrics source requires an explicit private IP and port')
    ip, port = ipaddress.ip_address(match[1].strip('[]')), int(match[2])
    if port > 65535 or ip.is_unspecified or ip.is_multicast or ip.is_link_local or (ip.version == 6 and ip.ipv4_mapped):
        raise Error('Metrics source publication rejected')
    networks = tuple(ipaddress.ip_network(n) for n in ('127.0.0.0/8','::1/128','10.0.0.0/8','172.16.0.0/12','192.168.0.0/16','fc00::/7'))
    if not any(ip.version == n.version and ip in n for n in networks):
        raise Error('Metrics source publication rejected')
    if env[prefix+'_LISTEN'] != (f'[{ip}]:{port}' if ip.version == 6 else f'{ip}:{port}'):
        raise Error('Metrics source publication is not canonical')
    directory = Path(env.get(prefix+'_TLS_DIR', ''))
    if not directory.is_absolute() or directory.resolve().is_relative_to(root) or directory.is_symlink():
        raise Error('Metrics source TLS requires an external directory')
    material = {}
    for name in ('ca.crt', 'server.crt', 'server.key'):
        path = directory/name
        if path.is_symlink() or not path.is_file() or path.stat().st_size > 65536 or path.stat().st_nlink != 1:
            raise Error('Metrics source TLS material rejected')
        material[name] = path.read_bytes()
        if not material[name]:
            raise Error('Metrics source TLS material rejected')
    if (directory/'server.key').stat().st_uid != os.getuid() or (directory/'server.key').stat().st_mode & 0o077:
        raise Error('Metrics source private key ownership rejected')
    verify_tls(directory, ip, error=Error)
    return str(ip), port, material


def certificate_change(installed, material, rotation, error):
    """Normal recovery requires byte equality. Only an explicit owner rotation
    can replace the exact old public pair with its prevalidated successor."""
    if installed == material:
        return False
    public = {'ca.crt', 'server.crt'}
    if (rotation is None or set(installed) != public | {'server.key'}
            or set(material) != set(installed) or installed['server.key'] != material['server.key']
            or rotation != tuple({k: files[k] for k in public} for files in (installed, material))):
        raise error('Metrics recovery TLS changed; use the standard deployment entry')
    return True


class Source:
    def __init__(self,docker,scope,state,root,kind,project,error=ValueError):
        if kind not in {'redis','minio','redpanda','kafka-connect','meilisearch', *group.PRODUCTS} or scope not in {'infra','business'} or (kind in {'redpanda','kafka-connect','meilisearch'} and scope != 'infra'): raise error('Unknown metrics source owner')
        self.docker,self.scope,self.state,self.root,self.kind,self.project,self.error=docker,scope,Path(state),Path(root),kind,project,error
        self.namespace='io.addp.'+kind+'-metrics'
        self.owner,self.scope_label=self.namespace+'.owner',self.namespace+'.scope'
        self.service=group.service(kind,scope)
        self.config_volume=project+'-'+scope+'-'+kind+'-private'

    def document(self, database, image, ip, port, *, started_at=None):
        labels = {self.owner:str(self.root), self.scope_label:self.scope, self.namespace+'.database-id':database.identity,
                  self.namespace+'.database-started-at':started_at or database.facts['started_at']}
        if self.kind in {'redis','minio'}:
            labels[self.namespace+'.private-volume-tools']='source'
        return {'name':self.project,'services':{self.service:{'image':image,'user':'65532:65532','read_only':True,'cap_drop':['ALL'],
            'security_opt':['no-new-privileges:true'],'cpus':.25,'mem_limit':'128m','pids_limit':32,'restart':'no',
            'labels':labels,'networks':['database'],'ports':[{'host_ip':ip,'published':str(port),'target':9443}],
            'volumes':[{'type':'volume','source':'private','target':'/source','read_only':True,'volume':{'nocopy':True}}]}},
            'networks':{'database':{'external':True,'name':database.network}},'volumes':{'private':{'external':True,'name':self.config_volume}}}

    def volume(self):
        fact = decode(self.docker.run(['volume', 'inspect', self.config_volume]))[0]
        if (fact.get('Name') != self.config_volume or fact.get('Driver') != 'local'
                or (fact.get('Labels') or {}).get(self.owner) != str(self.root)
                or (fact.get('Labels') or {}).get(self.scope_label) != self.scope):
            raise self.error('Metrics source private volume ownership changed')
        return fact

    def installed_image(self, image):
        if not isinstance(image,str) or not re.fullmatch(r'sha256:[0-9a-f]{64}',image):
            raise self.error('Metrics recovery image identity rejected')
        try:
            raw = self.docker.run(['image','inspect',image])
        except self.error:
            error = self.error('Installed metrics source image is unavailable; use the standard deployment entry')
            error.source_recovery_reason = 'source-image-unavailable'
            raise error from None
        fact = decode(raw)[0]
        owner = str(self.root)
        if os.environ.get('ADDP_RELEASE_MANIFEST'):
            release = json.loads(Path(os.environ['ADDP_RELEASE_MANIFEST']).read_text())
            if image not in {release['image_ids'][ref] for ref in release['sources'].values()}:
                raise self.error('Metrics source image is outside the prepared release')
            owner = release['build_root']
        if fact.get('Id') != image or (fact.get('Config',{}).get('Labels') or {}).get(self.owner) != owner:
            raise self.error('Metrics recovery image ownership changed')

    def helper(self, image, command, *, input=None, mount=None, entrypoint=None):
        """One bounded, attempt-owned helper route, including timeout cleanup."""
        token = secrets.token_hex(16)
        marker = self.namespace+'.verification='+token
        args = ['run', '--rm', '--pull=never', '--network', 'none', '--read-only', '--user', '65532:65532',
                '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges:true', '--memory', '64m', '--cpus', '.25', '--pids-limit', '32',
                '--label', 'com.docker.compose.project='+self.project, '--label', 'com.docker.compose.service='+self.service+'-init',
                '--label', self.owner+'='+str(self.root), '--label', self.scope_label+'='+self.scope, '--label', marker]
        if input is not None: args.append('-i')
        if mount is not None: args += ['--mount',mount]
        if entrypoint is not None: args += ['--entrypoint',entrypoint]
        try:
            return self.docker.run([*args,image,*command],input=input)
        finally:
            # A timed-out Docker CLI may leave its helper alive. Reap only this
            # attempt's exact labelled helper, never the existing source.
            try:
                ids = self.docker.run(['ps','-aq','--filter','label='+marker]).split()
                for identity in ids:
                    labels = self.docker.fact(identity)['labels'] or {}
                    if any(labels.get(k) != v for k,v in {self.owner:str(self.root),self.scope_label:self.scope,
                            'com.docker.compose.project':self.project,'com.docker.compose.service':self.service+'-init',
                            self.namespace+'.verification':token}.items()):
                        raise self.error('Metrics source verification helper ownership changed')
                    self.docker.run(['rm','-f',identity], timeout=20)
            except Exception as error:
                error.source_recovery_cleanup_failed = True
                raise


    def installed_files(self, image):
        """Inspect only the owned source volume; never mount engine data."""
        volume = self.volume()
        value = self.helper(image,
            ['-c','set -eu; cd /private; for f in ca.crt server.crt server.key config.json; do test ! -L "$f"; test -f "$f"; test "$(stat -c %s "$f")" -le 65536; done; tar -c ca.crt server.crt server.key config.json | base64'],
            mount='type=volume,src='+self.config_volume+',dst=/private,readonly',entrypoint='/bin/sh')
        data = base64.b64decode(''.join(value.split()), validate=True)
        files = {}
        try:
            with tarfile.open(fileobj=io.BytesIO(data)) as archive:
                for member in archive:
                    if (member.name not in {'ca.crt','server.crt','server.key','config.json'} or member.name in files
                            or not member.isfile() or not 0 < member.size <= 65536):
                        raise self.error('Metrics source private material rejected')
                    files[member.name] = archive.extractfile(member).read()
        except tarfile.TarError:
            raise self.error('Metrics source private archive rejected') from None
        if set(files) != {'ca.crt','server.crt','server.key','config.json'} or self.volume() != volume:
            raise self.error('Metrics source private material changed')
        return files

    @observed('source-check')
    def recover(self, database, config, ip, port, material, check, *, expected_image=None, rotation=None):
        """Reuse an exact enabled installation without account or image builds."""
        def unique(pairs):
            result = {}
            for key, value in pairs:
                if key in result:
                    raise self.error('Duplicate metrics recovery field')
                result[key] = value
            return result
        document = json.loads(private.read(self.state/'compose.json',0o600)[0], object_pairs_hook=unique)
        if (not isinstance(document, dict) or document.get('name') != self.project
                or not isinstance(document.get('services'), dict) or set(document['services']) != {self.service}):
            error = self.error('Metrics source layout changed; explicitly apply the standard up entry')
            error.source_recovery_reason = 'source-layout-changed'
            raise error
        service = document['services'][self.service]
        if self.kind in {'redis','minio'} and service['labels'].get(self.namespace+'.private-volume-tools') != 'source':
            error = self.error('Metrics source private tools changed; explicitly apply the standard up entry')
            error.source_recovery_reason = 'source-layout-changed'
            raise error
        image = service['image']
        previous = service['labels']
        old_start = previous[self.namespace+'.database-started-at']
        if (not isinstance(image,str) or not re.fullmatch(r'sha256:[0-9a-f]{64}',image)
                or not isinstance(old_start,str) or not re.fullmatch(r'\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z',old_start)
                or document != self.document(database,image,ip,port,started_at=old_start)):
            raise self.error('Metrics recovery declaration changed; use the standard deployment entry')
        if expected_image is not None and image != expected_image:
            raise self.error('Metrics recovery account image changed')
        self.installed_image(image)
        ids = self.docker.run(['ps','-aq',*group.filters(self.project,{self.service})]).split()
        if len(ids) > 1:
            raise self.error('Metrics recovery source is not unique')
        fact = self.docker.fact(ids[0]) if ids else None
        if fact is not None:
            labels = fact['labels'] or {}
            mounts = fact['mounts']
            runtime = decode(self.docker.run(['inspect','--format',RUNTIME,ids[0]]))
            if (any(labels.get(k) != v for k,v in dict(previous, **{'com.docker.compose.project':self.project,
                    'com.docker.compose.service':self.service}).items())
                    or runtime != {'image':image,'user':'65532:65532','read_only':True,'privileged':False,
                        'cap_add':None,'cap_drop':['ALL'],'security_opt':['no-new-privileges:true'],
                        'memory':128*1024*1024,'nano_cpus':250000000,'pids':32}
                    or len(mounts) != 1 or mounts[0].get('Name') != self.config_volume or mounts[0].get('Type') != 'volume'
                    or mounts[0].get('Destination') != '/source' or mounts[0].get('RW') is not False):
                raise self.error('Metrics recovery source ownership or mount changed')
        check()
        files = self.installed_files(image)
        installed = json.loads(files.pop('config.json'), object_pairs_hook=unique)
        address = installed['address']
        if self.kind in {'redpanda','kafka-connect','meilisearch', *group.PRODUCTS}:
            host = ipaddress.ip_address(address)
            canonical = str(host)
        else:
            endpoint = urlsplit('tcp://'+address)
            host = ipaddress.ip_address(endpoint.hostname)
            expected_port = 6379 if self.kind == 'redis' else 9000
            canonical = f'[{host}]:{expected_port}' if host.version == 6 else f'{host}:{expected_port}'
            if endpoint.port != expected_port: raise self.error('Metrics recovery prior address rejected')
        if (address != canonical or not host.is_private or host.is_unspecified or host.is_link_local or host.is_multicast
                or host.version == 6 and host.ipv4_mapped):
            raise self.error('Metrics recovery prior address rejected')
        expected = dict(config, address=address)
        if self.kind == 'minio':
            expected['container_started_at'] = old_start
        if installed != expected:
            raise self.error('Metrics recovery credentials or TLS changed; use the standard deployment entry')
        changed = certificate_change(files, material, rotation, self.error)
        check()
        healthy = (fact is not None and fact['running'] and old_start == database.facts['started_at'] and address == database.address
                   and fact['network_mode'] == database.network and set(fact['networks']) == {database.network}
                   and fact['networks'][database.network]['NetworkID'] == database.facts['networks'][database.network]['NetworkID']
                   and fact['ports'] == {'9443/tcp':[{'HostIp':ip,'HostPort':str(port)}]})
        if rotation is not None and not healthy:
            raise self.error('Certificate activation requires a running, unchanged installation')
        if healthy and not changed:
            return 'healthy; source unchanged'
        try:
            self.stop()
            self.start(database,image,config,ip,port,material,check)
            check()
        except Exception as error:
            try: self.stop()
            except Exception: error.source_recovery_cleanup_failed = True
            raise
        return 'source recovered; successful scraping requires Monitor verification'

    @observed('source-stop')
    def stop(self):
        ROOT, OWNER, SCOPE, Error = self.root, self.owner, self.scope_label, self.error
        identities = group.container_ids(self.docker.run,self.project,{self.service,self.service+'-init'})
        for identity in identities:
            labels = self.docker.fact(identity)['labels']
            if labels.get(OWNER) != str(ROOT) or labels.get(SCOPE) != self.scope or labels.get('com.docker.compose.project') != self.project or labels.get('com.docker.compose.service') not in (self.service, self.service+'-init'):
                raise Error('Refusing foreign metrics source containers')
        volumes = self.docker.run(['volume', 'ls', '-q', '--filter', 'name=^'+self.config_volume+'$']).split()
        for volume in volumes:
            fact = decode(self.docker.run(['volume', 'inspect', volume]))[0]
            if volume != self.config_volume or (fact.get('Labels') or {}).get(OWNER) != str(ROOT) or (fact.get('Labels') or {}).get(SCOPE) != self.scope:
                raise Error('Refusing foreign metrics source volume')
        for identity in identities:
            self.docker.run(['rm', '-f', identity], timeout=20)
        for volume in volumes:
            self.docker.run(['volume', 'rm', volume])

    @observed('source-build')
    def build(self, files):
        ROOT, OWNER, Error = self.root, self.owner, self.error
        digest = hashlib.sha256()
        with tempfile.TemporaryDirectory(prefix=self.kind+'-source-build-', dir=self.state) as temporary:
            context = Path(temporary)
            for name in files:
                path = ROOT/name
                if path.is_symlink() or not path.is_file():
                    raise Error('Metrics source build input rejected')
                data = path.read_bytes(); digest.update(name.encode()+b'\0'+data)
                target = context/name; target.parent.mkdir(parents=True, exist_ok=True); target.write_bytes(data)
            tag = 'addp-'+self.kind+'-metrics:'+digest.hexdigest()
            if os.environ.get('ADDP_RELEASE_MANIFEST'):
                release = json.loads(Path(os.environ['ADDP_RELEASE_MANIFEST']).read_text())
                reference = release['sources'].get(tag)
                if not reference:
                    raise Error('Metrics source is missing from the prepared production release')
                fact = decode(self.docker.run(['image', 'inspect', release['image_ids'][reference]]))[0]
                self.installed_image(fact['Id'])
                return fact['Id']
            # Local image ownership is checkout-specific. The cache key must
            # distinguish simultaneous workspaces with identical build inputs.
            tag += '-' + hashlib.sha256(str(ROOT).encode()).hexdigest()[:16]
            # Re-exporting the same inputs can replace the tag with a new
            # provenance index, orphaning an installed peer's exact image ID.
            images = self.docker.run(['image', 'ls', '--quiet', '--no-trunc', '--filter', 'reference='+tag]).split()
            if images:
                if len(images) != 1:
                    raise Error('Metrics source build identity is not unique')
                self.installed_image(images[0])
                return images[0]
            image_kind = 'deployment' if self.kind in group.PRODUCTS else 'cdc' if self.kind in {'redpanda','kafka-connect'} else self.kind
            self.docker.run(['build', '--label', OWNER+'='+str(ROOT), '-t', tag, '-f', str(context/('scripts/infra/Dockerfile.'+image_kind+'-metrics')), str(context)], timeout=240)
        fact = decode(self.docker.run(['image', 'inspect', tag]))[0]
        if not re.fullmatch(r'sha256:[0-9a-f]{64}', fact['Id']) or (fact.get('Config', {}).get('Labels') or {}).get(OWNER) != str(ROOT):
            raise Error('Metrics source build identity rejected')
        return fact['Id']

    @observed('source-start')
    def start(self, database, image, config, ip, port, material, check):
        ROOT, OWNER, SCOPE, Error = self.root, self.owner, self.scope_label, self.error
        files = dict(material, **{'config.json':json.dumps(config).encode()})
        archive = io.BytesIO()
        with tarfile.open(fileobj=archive, mode='w') as tar:
            for name, value in files.items():
                item = tarfile.TarInfo(name); item.size=len(value); item.mode=0o400; item.uid=item.gid=65532
                tar.addfile(item, io.BytesIO(value))
        self.docker.run(['volume','create','--label',OWNER+'='+str(ROOT),'--label',SCOPE+'='+self.scope,self.config_volume])
        volume=decode(self.docker.run(['volume','inspect',self.config_volume]))[0]
        if volume.get('Name')!=self.config_volume or volume.get('Driver')!='local' or (volume.get('Labels') or {}).get(OWNER)!=str(ROOT) or (volume.get('Labels') or {}).get(SCOPE)!=self.scope:
            raise Error('Metrics source private volume ownership changed')
        self.docker.run(['run','--user','0:0','--rm','--pull=never','-i','--network','none','--read-only','--cap-drop','ALL','--cap-add','CHOWN','--security-opt','no-new-privileges:true','--memory','64m','--cpus','.25','--pids-limit','32',
            '--label','com.docker.compose.project='+self.project,'--label','com.docker.compose.service='+self.service+'-init','--label',OWNER+'='+str(ROOT),'--label',SCOPE+'='+self.scope,
            '--mount','type=volume,src='+self.config_volume+',dst=/private','--entrypoint','/bin/sh',image,'-c','set -eu; base64 -d | tar -xo -C /private; chmod 700 /private; chown -R 65532:65532 /private'],
            input=base64.b64encode(archive.getvalue()).decode())
        document = self.document(database,image,ip,port)
        write(self.state/'compose.json',json.dumps(document,sort_keys=True))
        check()
        self.docker.run(['compose','--env-file','/dev/null','-p',self.project,'-f',str(self.state/'compose.json'),'up','-d','--no-deps',self.service],timeout=60,extra_env={'COMPOSE_IGNORE_ORPHANS':'true'})
        check()
        ids=self.docker.run(['ps','-aq','--filter','label=com.docker.compose.project='+self.project,'--filter','label=com.docker.compose.service='+self.service]).split()
        if len(ids)!=1 or not self.docker.fact(ids[0])['running']:
            raise Error('Metrics source did not stay running')
