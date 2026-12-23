"""ENVI exact pair, ordinary User source rights, COG/cache and owned cleanup."""
from __future__ import annotations
import hashlib
import importlib
import json
import re
import subprocess
import tempfile
import uuid
from pathlib import Path
import time
from datetime import datetime
from urllib.parse import urlencode

from scripts.test import online_browser

FIXTURE=importlib.import_module('business.scripts.online-envi-fixture')
GRANTS=importlib.import_module('scripts.test.ftp-consumer-flow-online')
MEDIA=importlib.import_module('scripts.test.manager-img-online')
REFRESH=importlib.import_module('scripts.test.metadata-refresh-scope-online')
ENVI_INITIALIZER_PERMISSIONS=frozenset(GRANTS.REGISTRATION.SOURCE_INITIALIZER_PERMISSIONS)|{'meta.scan_task.execute','meta.scan_task.read'}

def require(value,message):
    if not value:raise ValueError(message)

def validate_structural_metadata(detail,spec):
    attrs=detail.get('attributes',{})
    require(set(attrs)==({'schema_version','item','capabilities'} if spec['source_srid'] else {'schema_version','item'})
        and attrs.get('schema_version')==1 and attrs.get('item')==dict(data_type='media',format='envi',layout='multi'),
        'ENVI Meta must expose only structural identity and declared CRS')
    if spec['source_srid']:
        require(set(attrs['capabilities'])=={'spatial'},'unexpected Meta capability')
        spatial=attrs['capabilities']['spatial']
        require(spatial.get('srid')==spec['source_srid'] and set(spatial)<=
            {'srid','crs_ref','crs_definitions','geometry_columns','primary_geometry_column'},'Meta disclosed a content-derived spatial fact')
    return attrs


def validate_content_metadata(detail,preview,spec,expected):
    validate_structural_metadata(detail,spec)
    attrs=preview.get('data',{}).get('object',{}).get('attributes',{})
    require({k:attrs.get('item',{}).get(k) for k in ('data_type','format','layout')}==detail['attributes']['item'],'protected/public ENVI identity mismatch')
    info=attrs.get('format_info',{}).get('envi',{})
    require(info.get('profile')=='envi-standard-pair/v1' and info.get('scan_complete') is True and info.get('composition_complete') is True,'complete native proof missing')
    require(info.get('header_sha256')==spec['members'][spec['header']]['sha256'] and info.get('raster_sha256')==spec['sha256'] and info.get('interleave')==spec['interleave'],'ENVI source versions')
    require(attrs.get('storage',{}).get('total_size')==spec['size_bytes'] and info.get('band_count')==3
        and attrs.get('type_info',{}).get('media',{}).get('width')==attrs.get('type_info',{}).get('media',{}).get('height')==256,'ENVI complete dimensions/size')
    expected_meta=[dict(expected[0],extension='.img'),{k:v for k,v in dict(expected[1],extension='.hdr').items() if k!='primary'}]
    require(sorted(attrs['item'].get('refs',[]),key=lambda r:r['path'])==sorted(expected_meta,key=lambda r:r['path']),'ENVI exact refs')
    if spec['source_srid'] is None:require(not attrs.get('capabilities',{}).get('spatial'),'unlocated ENVI gained spatial facts')
    else:require(attrs.get('capabilities',{}).get('spatial',{}).get('srid')==spec['source_srid'],'ENVI explicit source CRS')
    return attrs


def validate_browser(owner,report,evidence,artifact):
    require(report.get('schema_version')=='addp.manager-raster-media-browser/v4','ENVI browser schema changed')
    MEDIA.validate_browser(owner,report,evidence)
    for case,observed in zip(evidence['cases'],report['cases']):
        require(all(observed.get(k) is True for k in ('metadata_projection_verified','content_metadata_verified','current_user_download_verified'))
            and observed.get('download_bundle',{}).get('members')==case['download_members'],'ENVI browser must prove public structure, guarded content and exact User ZIP')
        screenshot=Path(artifact)/('envi-'+case['case']+'.png')
        require(screenshot.is_file() and screenshot.read_bytes().startswith(b'\x89PNG\r\n\x1a\n'),'ENVI page screenshot missing')


def verify_source_revocation(client,authorization,receipt,model,preview_url,*,item_id):
    before=client.request('GET',preview_url,(206,),headers={'Range':'bytes=0-63'}).raw
    require(len(before)==64,'exact cached Range required before withdrawal')
    authorization.revoke(receipt['request_id'])
    client.request('GET',preview_url,(403,))
    client.request('GET',f'/api/v1/meta/items/{item_id}',(404,))
    renewed=authorization.grant(model)
    require(renewed['request_id']!=receipt['request_id'] and renewed['boundary_hash']==receipt['boundary_hash'],'reapproval must be a new command for the same exact composition')
    restored=client.request('GET',preview_url,(206,),headers={'Range':'bytes=0-63'}).raw
    require(restored==before,'reapproval must preserve the existing cached COG bytes')
    client.request('GET',f'/api/v1/meta/items/{item_id}',(200,))
    return renewed,dict(revoked_request_id=receipt['request_id'],renewed_request_id=renewed['request_id'],boundary_hash=renewed['boundary_hash'],range_bytes=64,range_sha256=hashlib.sha256(before).hexdigest())

def cleanup_fixture(client,fixture,timeout,tenant,owner,physical):
    # The owner inspects the terminal execution's actual results before deleting.
    # A failure before result creation has no output reference to fabricate.
    rows=owner.cleanup_managed_artifact(client,fixture,timeout,'raster_cog',owner.RASTER_TASK_TYPE)
    proof={}
    for row in rows:
        proof=physical('deleted-cog',dict(result=row,tenant_id=tenant))
        require(proof==dict(object_deleted=True,temporary_inputs_removed=True,source_unchanged=True),'incomplete exact physical cleanup')
    return dict(fixture.cleanup,results_observed=len(rows),**proof)


def verify_nfs_node_scope(client, authorization, owner, environment, timeout, *, evidence, clock=time.time, sleep=time.sleep):
    """Check actual downloads using fixed item locators, even after read withdrawal."""
    engine = authorization.engine_id
    root = REFRESH.owned_nfs_root(environment)
    parent = 'nfs_scope_' + uuid.uuid4().hex
    scene = parent + '/scene'
    folders = [scene, scene + '/child', scene + '-other']
    pairs = {folder + '/' + spec['name']: spec for folder, spec in zip(folders, FIXTURE.sources(), strict=True)}
    direct, nested, neighbor = pairs
    note = scene + '/note.html'
    files = {note: b'<!doctype html><html><body>ADDP</body></html>\n'}
    for name, spec in pairs.items():
        for filename, raw in FIXTURE.pair(spec).items():
            files[name.rsplit('/', 1)[0] + '/' + filename] = raw
    items = {}
    evidence.update(result='incomplete', commands=[], downloads=[], cleanup={})

    def issue(folder, action, recursive, seconds=None):
        receipt = authorization.node_grant(REFRESH.path(engine, 'nfs', folder, node=True),
                                           action=action, recursive=recursive, seconds=seconds)
        evidence['commands'].append(dict(folder=folder, action=action, recursive=recursive,
                                        request_id=receipt['request_id'], expires_at=receipt['expires_at']))
        return receipt

    def download(phase, name, status):
        locator = owner.build_item_locator(engine, items[name])
        response = client.request('GET', '/api/v1/manager/downloads/file?' + urlencode({'locator': locator}), (status,))
        fact = dict(phase=phase, locator=locator, status=status)
        if status == 403:
            require(isinstance(response.payload, dict) and response.payload.get('error') and
                    set(response.payload) <= {'error', 'error_code'} and
                    response.payload.get('error_code') != 'security_protection_required', 'invalid NFS source denial')
        elif name == note:
            require(response.raw == files[note], 'NFS exact HTML bytes changed')
            fact['sha256'] = hashlib.sha256(response.raw).hexdigest()
        else:
            fact['bundle'] = owner.validate_model_bundle(response.raw, pairs[name]['members'])
        evidence['downloads'].append(fact)

    def check(phase, *allowed):
        for name in items:
            download(phase, name, 200 if name in allowed else 403)

    def verify_empty():
        current = authorization.issuer.request('GET', authorization.base + '/access_grants?' + urlencode({
            'recipient_type': 'user', 'recipient_id': authorization.recipient, 'page_size': 100}), (200,)).payload
        require(current.get('total') == 0 and current.get('data') == [], 'unexpected NFS source grants')

    verify_empty()
    directory = root / parent
    directory.mkdir(mode=0o755)
    try:
        for folder in folders:
            (root / folder).mkdir(mode=0o755)
        for name, raw in files.items():
            (root / name).write_bytes(raw)
            (root / name).chmod(0o644)
        evidence['execution_id'] = owner.wait_for_meta_scan(authorization.issuer, engine, time.monotonic() + timeout,
                                                            scope={'catalog_paths': [parent]})
        metadata = issue(parent, 'metadata_read', True)
        for name in [*pairs, note]:
            item = owner.find_fixture_item(client, engine, name, 'NFS directory')
            require(item['fingerprint'] == hashlib.sha256(f'{engine}:{name}'.encode()).hexdigest(), 'NFS identity mismatch')
            items[name] = item
        check('metadata')
        broad = issue(parent, 'read', True)
        check('parent', direct, nested, neighbor)
        authorization.revoke(broad['request_id'])
        shallow = issue(scene, 'read', False)
        check('direct', direct)
        authorization.revoke(shallow['request_id'])
        check('withdrawn')
        recursive = issue(scene, 'read', True)
        check('recursive', direct, nested)
        exact = authorization.grant(dict(format='html', full_name=note, fingerprint=items[note]['fingerprint'],
            composition=[dict(path=note, role='main', primary=True, required=True)]))
        evidence['html'] = exact
        download('exact', note, 200)
        authorization.revoke(exact['request_id'])
        check('exact_revoked', direct, nested)
        authorization.revoke(recursive['request_id'])
        check('recursive_revoked')
        timed = issue(scene, 'read', True, seconds=15)
        download('timed', nested, 200)
        expires = datetime.fromisoformat(timed['expires_at'].replace('Z', '+00:00')).timestamp()
        require(0 < expires - clock() <= 16, 'NFS read must precede natural expiry')
        sleep(expires - clock() + 0.1)
        require(clock() > expires, 'NFS read grant has not yet expired')
        check('expired')
        authorization.revoke(metadata['request_id'])
        for item in items.values():
            client.request('GET', f"/api/v1/meta/items/{item['id']}", (404,))
    finally:
        try:
            authorization.cleanup()
            verify_empty()
            evidence['cleanup']['zero_current_source_rules'] = True
        finally:
            for folder in [parent, *folders]:
                require(not (root / folder).is_symlink(), 'NFS fixture directory replaced')
            for name, raw in files.items():
                target = root / name
                if target.exists():
                    require(not target.is_symlink() and target.is_file() and target.read_bytes() == raw, 'NFS fixture changed')
                    target.unlink()
            for folder in reversed([parent, *folders]):
                if (root / folder).exists():
                    (root / folder).rmdir()
            evidence['cleanup']['fixture_removed'] = True
    evidence['result'] = 'passed'


def verify_minio_node_scope(client, authorization, engine, bucket, spec, owner, physical, timeout, *, clock=time.time, sleep=time.sleep, evidence=None):
    """Existing MinIO fixture only; no personal account, extra role or source ACL."""
    report = evidence if evidence is not None else dict(checks={}, commands=[], cleanup={})
    root = {'version':'catalog.path/v1','engine_id':engine,'segments':[
        {'term':'service','kind':'service','name':''}, {'term':'bucket','kind':'bucket','name':bucket}]}
    prefix = dict(root, segments=root['segments'] + [{'term':'prefix','kind':'prefix','name':'envi'}])
    names = [bucket+'/envi/'+spec['name'], bucket+'/envi/node-future-'+spec['name'],
             bucket+'/envi/node-child/future-'+spec['name'], bucket+'/envi-neighbor/future-'+spec['name']]
    items = {}
    report['result']='incomplete'
    created = False
    def issue(target, action, recursive, seconds=300):
        receipt=authorization.node_grant(target, action=action, recursive=recursive, seconds=seconds)
        report['commands'].append(dict(request_id=receipt['request_id'],catalog_path=target,
            action=action,recursive=recursive,expires_at=receipt['expires_at']))
        return receipt
    def visible(name):
        item=owner.find_fixture_item(client,engine,name,'MinIO node fixture')
        items[name]=item
        return item
    def download(name,status):
        item=items[name]
        path='/api/v1/manager/downloads/file?'+urlencode({'locator':owner.build_item_locator(engine,item)})
        response=client.request('GET',path,(status,))
        observation=dict(item_id=item['id'],full_name=name,status=status)
        if status==200:
            label='node-future-' if name==names[1] else 'future-' if name in names[2:] else ''
            members={label+k:v for k,v in spec['members'].items()}
            observation['bundle']=owner.validate_model_bundle(response.raw,members)
        else:
            require(isinstance(response.payload,dict) and set(response.payload)<= {'error','error_code'} and
                    response.payload.get('error') and response.payload.get('error_code')!='security_protection_required',
                    'node denial returned source data or an uninitialized Security boundary')
            observation['error_code']=response.payload.get('error_code')
        report.setdefault('downloads',[]).append(observation)
        return status
    failure=None
    def zero_current_rules():
        current=authorization.issuer.request('GET',authorization.base+'/access_grants?'+urlencode({
            'recipient_type':'user','recipient_id':authorization.recipient,'page_size':100}),(200,)).payload
        require(isinstance(current,dict) and current.get('total')==0 and current.get('data')==[], 'node scenario requires zero current source rules')
    try:
        zero_current_rules()
        issue(root,'metadata_read',True)
        visible(names[0]);download(names[0],403)
        report['checks']['metadata_does_not_read']=True
        direct=issue(prefix,'read',False)
        download(names[0],200)
        # New source objects and their first Meta identities both follow issuance.
        created=True
        require(physical('node-create')==dict(objects_created=6,sources_unchanged=True),'future source creation proof')
        for path in (bucket+'/envi',bucket+'/envi-neighbor'):
            execution=owner.wait_for_meta_scan(authorization.issuer,engine,time.monotonic()+timeout,scope={'catalog_paths':[path]})
            require(isinstance(execution,str) and bool(execution),'MinIO future object scan execution required')
            report.setdefault('source_scans',[]).append(dict(catalog_paths=[path],principal_id=authorization.operator,execution_id=execution))
        for name in names[1:]:visible(name)
        download(names[1],200);download(names[2],403);download(names[3],403)
        report['checks']['nonrecursive_future_and_sibling_isolation']=True
        authorization.revoke(direct['request_id'])
        download(names[0],403);visible(names[0])
        report['checks']['withdrawal_retains_independent_metadata']=True
        recursive=issue(prefix,'read',True)
        download(names[2],200);download(names[3],403)
        authorization.revoke(recursive['request_id'])
        report['checks']['recursive_prefix_isolation']=True
        direct_bucket=issue(root,'read',False)
        download(names[0],403)
        authorization.revoke(direct_bucket['request_id'])
        recursive_bucket=issue(root,'read',True)
        download(names[3],200)
        authorization.revoke(recursive_bucket['request_id'])
        report['checks']['bucket_recursion']=True
        expiring=issue(prefix,'read',False,seconds=5)
        download(names[1],200)
        expires=datetime.fromisoformat(expiring['expires_at'].replace('Z','+00:00')).timestamp()
        require(0 < expires-clock() <= 6,'bounded expiry window required')
        while True:
            remaining=expires-clock()
            if remaining<0:break
            sleep(min(0.25,remaining+0.01))
        download(names[1],403);visible(names[1])
        report['checks']['natural_expiry']=True
        report['result']='passed'
        return report
    except BaseException as error:
        failure=error
        report['result']='failed'
        raise
    finally:
        errors=[]
        try:
            authorization.cleanup()
            zero_current_rules()
            for item in items.values():client.request('GET',f"/api/v1/meta/items/{item['id']}",(404,))
            report['cleanup']['zero_current_source_rules']=True
        except Exception as error:errors.append(type(error).__name__)
        if created:
            try:
                require(physical('node-delete')==dict(objects_removed=6,sources_unchanged=True),'future objects remain')
                report['cleanup']['future_objects_removed']=True
            except Exception as error:errors.append(type(error).__name__)
        if errors:
            report['cleanup']['errors']=errors
            report['result']='failed'
            if failure is None:raise ValueError('MinIO node fixture cleanup failed')

MINIO_WORKSPACE_CHECKS=('root_single_recursive_scope','cancel_without_grant','metadata_submit_and_visibility',
    'metadata_revoke_hides','read_submit_and_bundle','read_revoke_hides','same_actors_and_exact_commands')


def verify_minio_root_workspace(repository,environment,owner,client,authorization,spec,*,runner=subprocess.run,evidence=None):
    """Real System page writes; existing formal User helper owns failure cleanup."""
    artifact=Path(environment['ADDP_ONLINE_ARTIFACT_DIR']);report=evidence if evidence is not None else {}
    report.update(result='incomplete',phase='prepare')
    engine=authorization.engine_id;credential=client.token
    root=dict(version='catalog.path/v1',engine_id=engine,segments=[dict(term='service',kind='service',name='')])
    binding=dict(run_id=environment['ADDP_ONLINE_TEST_RUN_ID'],tenant_id=environment['ADDP_ONLINE_TEST_TENANT_ID'],
        engine_id=str(engine),issuer_id=authorization.operator,principal_id=authorization.recipient,
        issuer_permissions=sorted(ENVI_INITIALIZER_PERMISSIONS),consumer_permissions=sorted(owner.REQUIRED_PERMISSIONS),
        full_name=environment['ADDP_ONLINE_MANAGER_MINIO_BUCKET']+'/envi/'+spec['name'],members=spec['members'])
    query=urlencode(dict(recipient_type='user',recipient_id=authorization.recipient,page_size=100))
    def page(history=False):
        value=authorization.issuer.request('GET',authorization.base+'/access_grants'+('/history?' if history else '?')+query,(200,)).payload
        require(isinstance(value,dict) and isinstance(value.get('data'),list) and value.get('total')==len(value['data'])<=100,
                'complete workspace source page required')
        return value['data']
    failure=None
    with tempfile.TemporaryDirectory(prefix='addp-minio-workspace-') as private:
        journal=Path(private)/'commands.json';journal.write_text(json.dumps(dict(run_id=binding['run_id'],commands=[])));journal.chmod(0o600)
        path=artifact/'manager-minio-root-workspace.json';path.unlink(missing_ok=True)
        try:
            require(not page(),'workspace requires zero current source rules')
            login_keys=('ADDP_ONLINE_MANAGER_AUTHORIZER_USERNAME','ADDP_ONLINE_MANAGER_AUTHORIZER_PASSWORD','ADDP_ONLINE_TEST_USER_USERNAME','ADDP_ONLINE_TEST_USER_PASSWORD')
            require(all(environment.get(key) for key in login_keys),'workspace browser login credentials required')
            env=online_browser.browser_env(environment, *login_keys, 'ADDP_ONLINE_HOSTED', 'ADDP_ONLINE_TEST')
            env.update(ADDP_MINIO_WORKSPACE_BINDING=json.dumps(binding),ADDP_MINIO_WORKSPACE_JOURNAL=str(journal))
            report['phase']='browser'
            with (artifact/'manager-minio-root-workspace-browser.log').open('w') as output:
                result=runner(['npm','exec','--','playwright','test','e2e/online/manager-minio-root-workspace.spec.js','--config=playwright.online.config.js'],
                    cwd=repository/'console/frontend',env=env,stdout=output,stderr=subprocess.STDOUT,check=False)
            require(path.is_file(),'workspace browser report missing')
            proof=json.loads(path.read_text())
            require(all(proof.get(k)==v for k,v in binding.items()),'workspace browser changed bound identity or target')
            require(proof.get('schema_version')=='addp.minio-root-workspace/v1','workspace browser schema differs')
            report['browser']=proof
            require(result.returncode==0 and proof.get('result')=='passed' and proof.get('phase')=='completed','workspace browser did not complete')
            require(proof.get('checks')==list(MINIO_WORKSPACE_CHECKS) and proof.get('login_requests')==2
                    and proof.get('leaf_fact_reads')==0 and proof.get('failures')==[],'workspace browser checks incomplete')
            observations=proof.get('observations',[])
            require([(row.get('visible'),row.get('download_status')) for row in observations]==
                    [(False,None),(True,403),(False,403),(True,200),(False,403)],'workspace consumer visibility or read boundary differs')
            bundle=observations[3].get('bundle',{})
            require(bundle.get('members')==spec['members'] and type(bundle.get('size_bytes'))is int and bundle['size_bytes']>0
                    and isinstance(bundle.get('sha256'),str) and re.fullmatch('[0-9a-f]{64}',bundle['sha256']),'workspace bundle proof differs')
            require(client.token==credential,'workspace changed the existing consumer credential')
            report['result']='passed'
        except BaseException as error:
            failure=error;report.update(result='failed',error_type=type(error).__name__);raise
        finally:
            cleanup={};errors=[];commands=[]
            try:
                saved=json.loads(journal.read_text())
                require(saved.get('run_id')==binding['run_id'] and isinstance(saved.get('commands'),list) and len(saved['commands'])<=2,'unowned workspace command journal')
                for command in saved['commands']:
                    require(isinstance(command,dict) and set(command)=={'request_id','catalog_path','node_recursive','recipient_type','recipient_id','action','expiry_mode','expires_at','reason'}
                        and str(uuid.UUID(command['request_id']))==command['request_id'] and command['catalog_path']==root
                        and command['node_recursive'] is True and command['recipient_type']=='user' and command['recipient_id']==authorization.recipient
                        and command['action'] in {'metadata_read','read'} and command['expiry_mode']=='until_revoked' and command['expires_at']is None
                        and isinstance(command['reason'],str) and 0<len(command['reason'])<=2000
                        and not any(row['request_id']==command['request_id'] or row['action']==command['action'] for row in commands),
                        'workspace command escaped its fixed root or recipient')
                    commands.append(command)
                    if command['request_id'] not in authorization.grants:authorization.grants.append(command['request_id'])
                history=page(True)
                for command in commands:
                    rows=[row for row in history if row.get('request_id')==command['request_id']]
                    require(len(rows)<=1,'workspace command history duplicated')
                    if not rows:
                        require(report['result']!='passed','workspace successful command history missing');continue
                    row=rows[0]
                    require(all(row.get(k)==v for k,v in command.items()) and row.get('engine_id')==str(engine)
                        and row.get('operator_principal_id')==authorization.operator and row.get('approval_mode')=='independent'
                        and not any(row.get(k) for k in ('item_fingerprint','boundary_hash','file_composition','scope','metadata_target')),
                        'workspace formal history changed root, action or actor')
                    if row.get('revocation')is not None:
                        authorization.grants.remove(command['request_id']);authorization.confirmed.discard(command['request_id'])
                    else:require(report['result']!='passed','workspace page did not revoke its Grant')
                if report['result']=='passed':
                    require([row['action']for row in commands]==['metadata_read','read'] and report['browser'].get('commands')==commands
                        and report['browser'].get('revocations')==[row['request_id']for row in commands],'workspace writes or withdrawals incomplete')
                report['commands']=commands
            except Exception as error:errors.append(dict(stage='commands',error_type=type(error).__name__))
            try:
                authorization.cleanup();require(not page(),'workspace retained current source rules');cleanup['zero_current_source_rules']=True
            except Exception as error:errors.append(dict(stage='authorization',error_type=type(error).__name__))
            report['cleanup']=cleanup
            if errors:
                cleanup['errors']=errors;report['result']='failed'
                if failure is None:raise ValueError('MinIO workspace cleanup or formal history failed')
    return report


MINIO_ROOT_CHECKS={'engine_without_grants_hidden','root_grant_shows_empty_bucket','root_grant_covers_future_bucket_item',
    'root_withdrawal_retains_independent_item','last_empty_bucket_withdrawal_hides_engine','root_natural_expiry_hides_navigation'}


def verify_minio_engine_root(client,authorization,bucket,spec,owner,physical,timeout,run_id,*,clock=time.time,sleep=time.sleep,evidence=None):
    """Exercise the existing service root; no leaf expansion or permission changes."""
    engine=authorization.engine_id;issuer=authorization.issuer;credential=client.token
    report=evidence if evidence is not None else {}
    report.update(result='incomplete',checks=[],observations=[],initializer_principal_id=authorization.operator,
                  recipient_principal_id=authorization.recipient)
    buckets=FIXTURE.root_bucket_names(run_id)
    root=dict(version='catalog.path/v1',engine_id=engine,segments=[dict(term='service',kind='service',name='')])
    empty=dict(root,segments=root['segments']+[dict(term='bucket',kind='bucket',name=buckets['empty'])])
    original=bucket+'/envi/'+spec['name'];future=buckets['future']+'/'+spec['name']
    original_model=dict(format='envi',full_name=original,fingerprint=hashlib.sha256(f'{engine}:{original}'.encode()).hexdigest(),
        composition=[dict(path=original,role='raster',primary=True,required=True),dict(path=bucket+'/envi/'+spec['header'],role='header',primary=False,required=True)])
    query=urlencode({'recipient_type':'user','recipient_id':authorization.recipient,'page_size':100})
    def page(path):
        value=issuer.request('GET',authorization.base+path,(200,)).payload
        require(isinstance(value,dict) and isinstance(value.get('data'),list)
                and value.get('total')==len(value['data'])<=100,'complete root authorization page required')
        return value
    def zero():require(page('/access_grants?'+query)['total']==0,'root stage retained current source rules')
    def history(command):
        rows=[row for row in page('/access_grants/history?'+query)['data'] if row.get('request_id')==command]
        require(len(rows)==1,'exact root Grant history required')
        return rows[0]
    def navigation(visible,leaves=(),show_empty=False,*,narrow=False):
        engines=client.request('GET','/api/v1/manager/engines',(200,)).payload.get('data')
        require(isinstance(engines,list) and sum(row.get('id')==engine for row in engines)==int(visible),'MinIO engine visibility differs')
        tree=client.request('GET',f'/api/v1/meta/resource-tree/{engine}?expand_depth=4',(200,) if visible else (404,)).payload
        found=[];branches=[];empty_visible=False
        if visible:
            require(tree.get('metadata',{}).get('engine_id')==engine,'MinIO tree changed engine')
            pending=[tree]
            while pending:
                row=pending.pop();meta=row.get('metadata',{});name=meta.get('full_name')
                if meta.get('item_id'):found.append(name)
                elif name:branches.append(name)
                if name==buckets['empty']:
                    require(row.get('type')=='bucket' and row.get('children')==[] and row.get('hasChildren') is False
                            and meta.get('item_count')==0 and not meta.get('item_id'),'authorized empty MinIO bucket lost its identity')
                    empty_visible=True
                pending.extend(row.get('children',[]))
        else:require(set(tree)<= {'error','error_code'} and tree.get('error'),'hidden MinIO tree disclosed identity')
        report['observations'].append(dict(visible=visible,leaf_names=found,empty_visible=empty_visible))
        require(sorted(found)==sorted(leaves) and empty_visible==show_empty,'MinIO root tree omitted authorized resources or leaked another target')
        if narrow:
            allowed={buckets['empty']} if show_empty else set()
            if original in leaves:allowed.update((bucket,bucket+'/envi'))
            require(set(branches)<=allowed,'MinIO root withdrawal leaked an unauthorized branch')
    def scan(name,items):
        execution=owner.wait_for_meta_scan(issuer,engine,time.monotonic()+timeout,depth='basic',scope={'catalog_paths':[name]})
        row=issuer.request('GET',f'/api/v1/meta/executions/{execution}',(200,)).payload
        require(row.get('status')=='success' and row.get('triggered_by')==int(authorization.operator)
                and row.get('scan_context')=={'engine_id':engine,'scan_depth':'basic'}
                and row.get('metadata',{}).get('items_scanned')==items and row.get('metadata',{}).get('catalog_nodes_scanned')==1,
                'MinIO root basic scan changed its identity or scope')
        return execution
    def download(item,status):
        response=client.request('GET','/api/v1/manager/downloads/file?'+urlencode({'locator':owner.build_item_locator(engine,item)}),(status,))
        observed=dict(item_id=item['id'],full_name=item['full_name'],status=status)
        if status==200:observed['bundle']=owner.validate_model_bundle(response.raw,spec['members'])
        else:require(isinstance(response.payload,dict) and set(response.payload)<= {'error','error_code'}
                and response.payload.get('error'),'root denial leaked content')
        report.setdefault('downloads',[]).append(observed)
    created=False;failure=None
    try:
        report['phase']='initial_visibility';zero();navigation(False);report['checks'].append('engine_without_grants_hidden')
        report['phase']='empty_bucket_create';created=True
        require(physical('root-empty-create')==dict(buckets=buckets,sources_unchanged=True),'empty root bucket creation differs')
        report['phase']='empty_bucket_scan';report['empty_scan_execution']=scan(buckets['empty'],0)
        inventory=page('/data-items?page_size=100');baseline=[row['full_name'] for row in inventory['data']]
        require(original in baseline and future not in baseline,'root future item already identified')
        report['baseline_names']=list(baseline)
        report['phase']='root_issuance';grant=authorization.node_grant(root,action='read',recursive=True,seconds=None);report['root_grant']=grant['request_id']
        item=owner.find_fixture_item(client,engine,original,'MinIO root original ENVI')
        report['phase']='root_navigation';navigation(True,baseline,True);report['checks'].append('root_grant_shows_empty_bucket')
        report['phase']='future_bucket_create';require(physical('root-future-create')==dict(objects_created=2,sources_unchanged=True),'future root pair creation differs')
        report['phase']='future_bucket_scan';report['future_scan_execution']=scan(buckets['future'],1)
        new_item=owner.find_fixture_item(client,engine,future,'MinIO root future ENVI')
        report['phase']='future_read';download(new_item,200)
        require(not any(row.get('item_fingerprint')==new_item['fingerprint'] for row in page('/access_grants/history?'+query)['data']),
                'future root item acquired an exact Grant')
        report['no_future_leaf_grants']=True;baseline.append(future);navigation(True,baseline,True)
        report['checks'].append('root_grant_covers_future_bucket_item')
        report['phase']='independent_sources';empty_grant=authorization.node_grant(empty,action='metadata_read',recursive=False,seconds=None)
        leaf=authorization.grant(original_model);saved=history(leaf['request_id'])
        report.update(empty_grant=empty_grant['request_id'],independent_grant=leaf['request_id'])
        report['phase']='root_withdrawal';authorization.revoke(grant['request_id'])
        require(history(grant['request_id']).get('revocation') is not None,'root withdrawal history missing')
        navigation(True,[original],True,narrow=True);download(item,200);download(new_item,403)
        require(history(leaf['request_id'])==saved,'root withdrawal changed the independent item history')
        report['checks'].append('root_withdrawal_retains_independent_item')
        report['phase']='last_empty_withdrawal';authorization.revoke(leaf['request_id']);navigation(True,[],True,narrow=True)
        authorization.revoke(empty_grant['request_id']);navigation(False);report['checks'].append('last_empty_bucket_withdrawal_hides_engine')
        report['phase']='natural_expiry';expiring=authorization.node_grant(root,action='read',recursive=True,seconds=45)
        report['expiry_grant']=expiring['request_id'];navigation(True,baseline,True);download(new_item,200)
        expires=datetime.fromisoformat(expiring['expires_at'].replace('Z','+00:00')).timestamp()
        require(0<expires-clock()<=45,'root expiry exceeded its fixed window')
        while True:
            remaining=expires-clock()
            if remaining<0:break
            sleep(min(.2,remaining+.01))
        download(new_item,403);expired=history(expiring['request_id'])
        require(expired.get('revocation') is None and all(expired.get(k)==expiring[k] for k in
                ('catalog_path','node_recursive','recipient_type','recipient_id','action','expiry_mode','expires_at','operator_principal_id')),
                'root expiry changed its history or became a withdrawal')
        navigation(False);require(client.token==credential,'MinIO root stage changed credential')
        report.update(same_credential=True,natural_expiry_without_revocation=True)
        report['checks'].append('root_natural_expiry_hides_navigation')
        require(len(report['checks'])==len(MINIO_ROOT_CHECKS) and set(report['checks'])==MINIO_ROOT_CHECKS,'root checks incomplete')
        report['result']='passed';return report
    except BaseException as error:
        failure=error;report.update(result='failed',error_type=type(error).__name__);raise
    finally:
        cleanup={};errors=[]
        try:authorization.cleanup();zero();cleanup['zero_current_source_rules']=True
        except Exception as error:errors.append(dict(stage='authorization',error_type=type(error).__name__))
        if created:
            try:
                physical_cleanup=physical('root-delete')
                require(physical_cleanup==dict(root_buckets_removed=True,sources_unchanged=True),'root physical cleanup incomplete')
                cleanup.update(physical_cleanup)
            except Exception as error:errors.append(dict(stage='buckets',error_type=type(error).__name__))
        report['cleanup']=cleanup
        if errors:
            cleanup['errors']=errors;report['result']='failed'
            if failure is None:raise ValueError('MinIO root cleanup failed')


def run(repository,environment,owner,*,physical_runner=None,browser_runner=None):
    require(environment.get('ADDP_ONLINE_MANAGER_CASE')=='native-envi','independent ENVI case required')
    physical=physical_runner or (lambda action,request=None:FIXTURE.physical(action,repository,environment,request))
    artifact=Path(environment['ADDP_ONLINE_ARTIFACT_DIR']);tenant=owner.positive_int(environment['ADDP_ONLINE_TEST_TENANT_ID'],'ENVI Tenant')
    client=owner.GatewayClient(environment['GATEWAY_URL'],environment['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'],30)
    identity=owner.validate_user_identity(client,tenant)
    issuer=owner.GatewayClient(environment['GATEWAY_URL'],environment['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'],30)
    report=dict(source_authorization={'grants':[]},schema_version='addp.manager-envi/v6',case='native-envi',run_id=environment['ADDP_ONLINE_TEST_RUN_ID'],result='incomplete',identity=identity,cases=[],cleanup={})
    grants=[];fixtures=[];seeded=False;stage='seed';failure=None
    timeout=float(environment.get('ADDP_ONLINE_MANAGER_LINEAGE_CONVERGENCE_TIMEOUT_SECONDS','180'))
    try:
        seeded=True;seed=physical('seed');require(seed=={'sources':FIXTURE.sources()},'independent pair bytes changed')
        for storage,key,prefix in [('minio','ADDP_ONLINE_MANAGER_MINIO_ENGINE_ID',environment['ADDP_ONLINE_MANAGER_MINIO_BUCKET']+'/'),('nfs','ADDP_ONLINE_MANAGER_NFS_ENGINE_ID','')]:
            engine=owner.positive_int(environment[key],storage+' Engine')
            grant=GRANTS.ModelSourceAuthorization(issuer,client,{'tenant_id':tenant,'engine_id':engine,'principal_id':str(identity['principal_id'])},source_type=storage,consumer_permissions=owner.REQUIRED_PERMISSIONS,issuer_permissions=ENVI_INITIALIZER_PERMISSIONS)
            grants.append(grant)
            report['source_authorization'].update(operator_principal_id=grant.operator,recipient_principal_id=grant.recipient)
            report['source_authorization']['initializer_permissions_verified']=sorted(ENVI_INITIALIZER_PERMISSIONS)
            def scan_source(phase):
                execution=owner.wait_for_meta_scan(issuer,engine,time.monotonic()+timeout,scope={'catalog_paths':[prefix+'envi']})
                require(isinstance(execution,str) and bool(execution),'ENVI source scan execution required')
                report.setdefault('source_scans',[]).append(dict(storage=storage,engine_id=engine,phase=phase,catalog_paths=[prefix+'envi'],principal_id=grant.operator,execution_id=execution))
            stage='scan';scan_source('initial')
            if storage=='minio':
                stage='minio-root-workspace'
                workspace=report['minio_root_workspace']={}
                verify_minio_root_workspace(repository,environment,owner,client,grant,seed['sources'][0],evidence=workspace)
                require(workspace.get('result')=='passed' and workspace.get('cleanup')==dict(zero_current_source_rules=True),
                        'MinIO root workspace evidence incomplete')
                stage='minio-engine-root'
                root_report=report['minio_engine_root']={}
                verify_minio_engine_root(client,grant,environment['ADDP_ONLINE_MANAGER_MINIO_BUCKET'],seed['sources'][0],
                    owner,physical,timeout,report['run_id'],evidence=root_report)
                require(root_report.get('result')=='passed' and len(root_report.get('checks',[]))==len(MINIO_ROOT_CHECKS)
                        and set(root_report['checks'])==MINIO_ROOT_CHECKS,'MinIO engine root evidence incomplete')
                stage='minio-node-scope'
                # Retain partial evidence even when the new scope scenario fails.
                node_report=report['minio_node_scope']=dict(checks={},commands=[],cleanup={})
                verify_minio_node_scope(client,grant,engine,
                    environment['ADDP_ONLINE_MANAGER_MINIO_BUCKET'],seed['sources'][0],owner,physical,timeout,evidence=node_report)
            else:
                stage='nfs-authorized-refresh'
                REFRESH.run_nfs_refresh(issuer,client,tenant,grant.recipient,engine,environment,
                    report.setdefault('nfs_scoped_refresh',{}),initializer=grant.operator)
                stage='nfs-node-scope'
                proof=report['nfs_node_scope']={}
                verify_nfs_node_scope(client,grant,owner,environment,timeout,evidence=proof)
                require(proof.get('result')=='passed','incomplete NFS directory evidence')
            for spec in seed['sources']:
                name=prefix+'envi/'+spec['name'];header=prefix+'envi/'+spec['header']
                stage='source_approval'
                visible=client.request('GET',f'/api/v1/meta/engines/{engine}/items',(200,)).payload
                require(isinstance(visible,list) and not any(v.get('full_name')==name for v in visible),'unapproved ENVI visible in consumer catalog')
                expected=[dict(path=name,role='raster',primary=True,required=True),dict(path=header,role='header',primary=False,required=True)]
                model=dict(format='envi',full_name=name,fingerprint=hashlib.sha256(f'{engine}:{name}'.encode()).hexdigest(),composition=expected)
                receipt=grant.grant(model)
                report['source_authorization']['grants'].append(dict(model=model,receipt=receipt))
                stage='metadata'
                item=owner.find_fixture_item(client,engine,name,'ENVI '+storage)
                require(item['fingerprint']==model['fingerprint'],'consumer source identity differs from approved System facts')
                detail=client.request('GET',f"/api/v1/meta/items/{item['id']}",(200,)).payload
                fixture=owner.ArtifactFixture('envi-'+storage+'-'+spec['case'],item,owner.build_item_locator(engine,item));fixtures.append(fixture)
                stage='download_withdrawal'
                path='/api/v1/manager/downloads/file?'+urlencode({'locator':fixture.locator})
                initial_receipt=receipt
                grant.revoke(initial_receipt['request_id'])
                client.request('GET',path,(403,))
                client.request('GET',f"/api/v1/meta/items/{item['id']}",(404,))
                receipt=grant.grant(model)
                require(receipt['request_id']!=initial_receipt['request_id'] and receipt['boundary_hash']==initial_receipt['boundary_hash'],'original read must be reapproved on the identical complete pair')
                report['source_authorization']['grants'].append(dict(model=model,receipt=receipt))
                client.request('GET',f"/api/v1/meta/items/{item['id']}",(200,))
                native=client.request('GET','/api/v1/manager/preview?'+urlencode({'locator':fixture.locator}),(200,)).payload
                validate_content_metadata(detail,native,spec,expected)
                # Download and content facts are protected by the same exact pair read Grant.
                path='/api/v1/manager/downloads/file?'+urlencode({'locator':fixture.locator})
                stage='download';raw=client.request('GET',path,(200,)).raw;owner.validate_model_bundle(raw,spec['members'])
                (artifact/f'envi-{storage}-{spec["case"]}-original.zip').write_bytes(raw)
                (artifact/f'envi-{storage}-{spec["case"]}-meta.json').write_text(json.dumps({'meta':detail,'manager':native},ensure_ascii=False,indent=2)+'\n')
                case=dict(spec,case=storage+'-'+spec['case'],item_id=item['id'],locator=fixture.locator,download_members=spec['members'],metadata_verified=True,metadata_projection_verified=True,content_metadata_verified=True,original_download_verified=True,original_withdrawal_verified=True,original_withdrawal=dict(revoked_request_id=initial_receipt['request_id'],renewed_request_id=receipt['request_id'],boundary_hash=receipt['boundary_hash']))
                report['cases'].append(case)
                if spec['case']=='bsq':
                    stage='composition-change'
                    mutation=dict(source_type=storage,case='bsq',changed=True)
                    renamed=dict(model,composition=[expected[0],dict(expected[1],path=prefix+'envi/'+spec['name']+'.hdr')])
                    try:
                        physical('header-layout',mutation)
                        scan_source('composition-change')
                        newfacts=grant.facts(renamed)
                        require(newfacts['boundary_hash']!=receipt['boundary_hash'],'changed pair retained the old approval boundary')
                        client.request('GET',path,(403,))
                        grant.revoke(receipt['request_id'])
                        replacement=grant.grant(renamed)
                        report['source_authorization']['grants'].append(dict(model=renamed,receipt=replacement))
                        renamed_members={spec['name']:spec['members'][spec['name']],spec['name']+'.hdr':spec['members'][spec['header']]}
                        owner.validate_model_bundle(client.request('GET',path,(200,)).raw,renamed_members)
                        grant.revoke(replacement['request_id'])
                        case['composition_change_reapproval_verified']=True
                    finally:
                        physical('header-layout',dict(mutation,changed=False))
                        scan_source('composition-restore')
                    receipt=grant.grant(model)
                    report['source_authorization']['grants'].append(dict(model=model,receipt=receipt))
                if spec['source_srid'] is None:
                    cap=client.request('GET','/api/v1/manager/quick-view/capability?'+urlencode({'locator':fixture.locator}),(200,)).payload
                    require(not cap.get('can_use_quick_view') and 'generate_raster_cog' not in cap.get('available_actions',[]),'unlocated ENVI permits map/generation')
                    continue
                stage='generation'
                def physical_cog(action,request):
                    results=client.request('GET','/api/v1/manager/raster_cog?'+urlencode({'task_id':fixture.task_id,'page':1,'page_size':100}),(200,)).payload['data']
                    require(len(results)==1,'exact COG result required')
                    proof=physical('cog' if action=='verify' else 'deleted-cog',dict(result=results[0],tenant_id=tenant,case=spec['case'],sha256=request.get('sha256')))
                    if action=='verify':return dict(proof,source_unchanged=True)
                    return proof
                owner.generate_raster_cog(client,fixture,tenant,timeout,physical_cog,source_facts=spec)
                result=client.request('GET',f'/api/v1/manager/raster_cog/{fixture.result_id}',(200,)).payload
                case.update(task_id=fixture.task_id,execution_id=fixture.execution_id,result_id=fixture.result_id,preview_url=fixture.artifact['preview_url'],artifact=fixture.artifact,result=result)
                # Cached bytes remain subject to the current exact source Grant.
                receipt,withdrawal=verify_source_revocation(client,grant,receipt,model,case['preview_url'],item_id=item['id'])
                report['source_authorization']['grants'].append(dict(model=model,receipt=receipt))
                case.update(current_source_revocation_verified=True,source_revocation=withdrawal)
                if spec['case']=='bsq':
                    stage='cache-source-version'
                    mutation=dict(source_type=storage,case='bsq',changed=True)
                    try:
                        physical('header-version',mutation)
                        scan_source('header-version-change')
                        client.request('GET',case['preview_url'],(403,))
                        case['changed_header_cache_rejected']=True
                    finally:
                        physical('header-version',dict(mutation,changed=False))
                        scan_source('header-version-restore')
                    client.request('GET',case['preview_url'],(206,),headers={'Range':'bytes=0-63'})
        stage='browser';evidence=dict(source_format='envi',run_id=report['run_id'],identity=identity,cases=report['cases'])
        browser_environment={k:v for k,v in environment.items() if k not in {'ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN','ADDP_ONLINE_MANAGER_AUTHORIZER_USERNAME','ADDP_ONLINE_MANAGER_AUTHORIZER_PASSWORD'}}
        browser=browser_runner(evidence) if browser_runner else MEDIA.run_browser(repository,browser_environment,evidence,owner)
        require(browser.get('result')=='passed' and len(browser.get('cases',[]))==6,'complete ENVI browser proof')
        validate_browser(owner,browser,evidence,artifact)
        report['browser']=browser
        require(physical('verify')=={'sources_unchanged':True},'sources changed')
        report['sources_unchanged']=True;report['result']='passed'
        return report
    except BaseException as error:
        failure=error
        report.update(result='failed',stage=stage,error=type(error).__name__);raise
    finally:
        errors=[]
        for fixture in reversed(fixtures):
            if not fixture.task_id:continue
            try:
                report['cleanup'][fixture.format]=cleanup_fixture(client,fixture,timeout,tenant,owner,physical)
            except Exception as error:errors.append(type(error).__name__)
        if any(f.task_id for f in fixtures):
            try:
                report['artifact_residuals']=physical('residuals',dict(tenant_id=tenant))
                require(report['artifact_residuals']==dict(objects_absent=True,temporary_inputs_removed=True,source_unchanged=True),'ENVI artifact residuals')
            except Exception as error:errors.append(type(error).__name__)
        source_errors=[]
        for grant in reversed(grants):
            try:grant.cleanup()
            except Exception as error:source_errors.append(type(error).__name__)
        hidden=0
        for fixture in fixtures:
            try:
                client.request('GET',f"/api/v1/meta/items/{fixture.item['id']}",(404,))
                hidden+=1
            except Exception as error:source_errors.append(type(error).__name__)
        report['source_authorization']['cleanup']=dict(read_grants_revoked=not source_errors,metadata_details_hidden=hidden)
        errors.extend(source_errors)
        if seeded:
            try:report['source_cleanup']=physical('delete');require(report['source_cleanup']==dict(objects_removed=True,files_removed=True),'source cleanup')
            except Exception as error:errors.append(type(error).__name__)
        if errors:report.update(result='failed',cleanup_errors=errors)
        (artifact/'manager-envi.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
        if errors and failure is None:raise ValueError('ENVI cleanup failed: '+','.join(errors))
