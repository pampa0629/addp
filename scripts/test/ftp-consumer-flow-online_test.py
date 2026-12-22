from importlib import import_module
from contextlib import contextmanager, redirect_stdout
import base64
import copy
import hashlib
import io
import json
import os
import re
from pathlib import Path
import tempfile
import subprocess
import struct
import sys
from types import SimpleNamespace
import unittest
import uuid
import warnings
import zipfile
from unittest.mock import patch
from urllib.parse import parse_qs, unquote, urlsplit

M = import_module('scripts.test.ftp-consumer-flow-online')
GLB = import_module('scripts.test.manager-internal-artifact-lineage-online_test')


def source_download_proof(source, artifacts, entries=None):
    fixture = Path(__file__).resolve().parents[2] / 'business/fixtures/manager'
    files = {'model.fbx':'addp_online_model_fixture.fbx', 'model.stl': 'addp_online_model_fixture.stl', ' 原名 %.GLB': 'addp_online_model_fixture.glb', 'model.ifc': 'addp_online_model_fixture.ifc', 'model.dae': 'addp_online_model_fixture.dae', 'model.3ds': 'addp_online_model_fixture.3ds',
             'texture.png': 'addp_online_exchange_texture.png'}
    bundled = len(source['composition']) > 1
    if bundled:
        if entries is None:
            pinned = {M.model_scope(relative): name for _,relative,name in M.SEED.MODEL_SAMPLE_FILES}
            parent = source['full_name'].rsplit('/',1)[0] + '/'
            entries = [(ref['path'][len(parent):], (fixture / pinned[ref['path']]).read_bytes())
                       for ref in source['composition']]
        output = io.BytesIO()
        with warnings.catch_warnings():
            warnings.simplefilter('ignore', UserWarning)  # Duplicate entry is an explicit negative case.
            with zipfile.ZipFile(output, 'w', compression=zipfile.ZIP_DEFLATED) as archive:
                for name, raw in entries:
                    archive.writestr(name, raw)
        raw = output.getvalue()
    else:
        raw = (fixture / files[Path(source['full_name']).name]).read_bytes()
    name = f"ftp-{source['format']}-source.{'zip' if bundled else source['format']}"
    proof = {'artifact': name, 'status': 200, 'size': len(raw), 'sha256': hashlib.sha256(raw).hexdigest(),
             'content_type': 'application/zip' if bundled else 'application/octet-stream',
             'content_disposition': f'attachment; filename="{Path(source["full_name"]).name}{".zip" if bundled else ""}"'}
    proof['browser_download'] = {'clicked': True, 'current_user': True, 'no_cookie': True,
                               'download_attribute': [{'name':Path(source['full_name']).name + ('.zip' if bundled else ''),'blob':True}],
                               'suggested_filename': '_原名 %.GLB' if source['format']=='glb' else Path(source['full_name']).name + ('.zip' if bundled else ''),
                               'saved_file_read': True}
    (artifacts / name).write_bytes(raw)
    (artifacts / f"ftp-{source['format']}-source.json").write_text(json.dumps(proof))
    return proof


class GLTFSourceMutationTests(unittest.TestCase):
    def test_owned_files_restore_manifest_and_remove_only_new_texture_after_failure(self):
        source=next(row for row in M.prepare_models(FakeClient().items,17,model_samples()) if row['format']=='gltf')
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);M.SEED.write_model_samples(root/'data')
            main=root/'data'/source['full_name'];original=main.read_bytes()
            buffer=root/'data/models/gltf/buffers/ geometry%20.mesh';binary=buffer.read_bytes()
            with patch.object(M,'owned_ftp_fixture',return_value=root):
                with self.assertRaisesRegex(RuntimeError,'simulated denial'):
                    with M.changed_texture_fixture(source) as changed:
                        self.assertIn(b'red/changed.png',main.read_bytes())
                        self.assertEqual(changed['sha256'],hashlib.sha256(main.read_bytes()).hexdigest())
                        self.assertIn('models/gltf/red/changed.png',[ref['path'] for ref in changed['composition']])
                        self.assertEqual(buffer.read_bytes(),binary)
                        raise RuntimeError('simulated denial')
            self.assertEqual(main.read_bytes(),original)
            self.assertFalse((main.parent/'red/changed.png').exists())
            self.assertEqual(buffer.read_bytes(),binary)

    def test_owned_minio_objects_restore_exact_members_after_failure(self):
        fixture=import_module('scripts.test.online-file-model-minio-fixture')
        original=(Path(__file__).resolve().parents[2]/'business/fixtures/manager/addp_online_model_fixture.gltf').read_bytes()
        png=(Path(__file__).resolve().parents[2]/'business/fixtures/manager/addp_online_obj_red.png').read_bytes()
        source=next(row for row in M.prepare_models(FakeClient().items,17,model_samples()) if row['format']=='gltf')
        source=copy.deepcopy(source);source['full_name']='model-source/'+source['full_name']
        for ref in source['composition']:ref['path']='model-source/'+ref['path']
        store={'models/gltf/model.gltf':original,'models/gltf/red/color.png':png}
        before=dict(store)
        def mc(*args):
            if args[0]=='ls':return b''
            self.assertEqual(args[:1],('rm',));self.assertEqual(args[1],'fixture/model-source/models/gltf/red/changed.png')
            del store['models/gltf/red/changed.png'];return b''
        with patch.object(fixture,'guard',return_value=(Path('/tmp'),'owned')),patch.object(fixture,'read',side_effect=lambda key:store[key]),patch.object(fixture,'put',side_effect=lambda key,data:store.update({key:data})),patch.object(fixture,'mc',side_effect=mc):
            with self.assertRaisesRegex(RuntimeError,'simulated denial'):
                with fixture.changed_texture(source) as changed:
                    self.assertIn(b'red/changed.png',store['models/gltf/model.gltf'])
                    self.assertIn('model-source/models/gltf/red/changed.png',[ref['path'] for ref in changed['composition']])
                    raise RuntimeError('simulated denial')
        self.assertEqual(store,before)


class DirectGLBSourceTests(unittest.TestCase):
    def test_changed_glb_is_valid_container_with_unapproved_uri_not_corrupt_magic(self):
        original=(Path(__file__).resolve().parents[2]/'business/fixtures/manager/addp_online_model_fixture.glb').read_bytes()
        changed=M.external_glb_bytes(original)
        self.assertEqual(struct.unpack_from('<4sII',changed), (b'glTF',2,len(changed)))
        size,=struct.unpack_from('<I',changed,12)
        doc=json.loads(changed[20:20+size])
        self.assertEqual(doc['buffers'][0]['uri'],'https://external.invalid/unapproved.bin')
        self.assertNotEqual(changed,original)

    def test_changed_glb_checks_all_three_exits_and_restores_even_after_failure(self):
        client=FakeClient()
        source=M.prepare_models(client.items,17,client.model_samples,('glb',))[0]
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);M.SEED.write_model_samples(root/'data')
            target=root/'data'/source['full_name'];original=target.read_bytes()
            with patch.object(M,'owned_ftp_fixture',return_value=root):
                with self.assertRaisesRegex(RuntimeError,'read failure'):
                    with M.changed_glb_fixture(source):
                        self.assertEqual(target.read_bytes(),M.external_glb_bytes(original))
                        raise RuntimeError('read failure')
            self.assertEqual(target.read_bytes(),original)

    def test_minio_changed_glb_uses_owned_exact_object_and_restores_on_failure(self):
        fixture=import_module('scripts.test.online-file-model-minio-fixture')
        relative=next(path for kind,path,_ in M.SEED.MODEL_SAMPLE_FILES if kind=='glb')
        original=(Path(__file__).resolve().parents[2]/'business/fixtures/manager/addp_online_model_fixture.glb').read_bytes()
        source={'format':'glb','full_name':'model-source/'+relative,'sha256':hashlib.sha256(original).hexdigest()}
        store={relative:original}
        def read(key):self.assertEqual(key,relative);return store[key]
        def put(key,value):self.assertEqual(key,relative);store[key]=value
        with patch.dict(os.environ,ADDP_ONLINE_MODEL_FILE_ENGINE_TYPE='minio'),patch.object(fixture,'read',side_effect=read),patch.object(fixture,'put',side_effect=put):
            with self.assertRaisesRegex(RuntimeError,'content denied'):
                with M.changed_glb_fixture(source):
                    self.assertEqual(store[relative],M.external_glb_bytes(original))
                    raise RuntimeError('content denied')
        self.assertEqual(store,{relative:original})

class SourceDownloadButtonProofTests(unittest.TestCase):
    def test_rejects_api_only_or_false_button_proof(self):
        samples = model_samples()
        sample = next(item for item in samples if item['format'] == 'stl')
        source = dict(sample)
        source['full_name'] = M.model_scope(sample['full_name'])
        source['composition'] = [{'path': source['full_name']}]
        with tempfile.TemporaryDirectory() as directory:
            artifacts = Path(directory)
            proof = source_download_proof(source, artifacts)
            M.validate_source_download(proof, source, artifacts)
            for key, value in [('clicked', False), ('current_user', False), ('no_cookie', False),
                               ('saved_file_read', False), ('suggested_filename', 'renamed.stl')]:
                bad = copy.deepcopy(proof)
                bad['browser_download'][key] = value
                with self.subTest(key=key), self.assertRaises(M.SuiteError):
                    M.validate_source_download(bad, source, artifacts)
            bad = copy.deepcopy(proof)
            del bad['browser_download']
            with self.assertRaises(M.SuiteError):
                M.validate_source_download(bad, source, artifacts)

    def test_glb_filename_layers_preserve_original_and_verify_browser_adjustment(self):
        sample=next(item for item in model_samples() if item['format']=='glb')
        source={**sample,'full_name':M.model_scope(sample['full_name'])}
        source['composition']=[{'path':source['full_name']}]
        with tempfile.TemporaryDirectory() as directory:
            artifacts=Path(directory)
            proof=source_download_proof(source,artifacts)
            M.validate_source_download(proof,source,artifacts)
            self.assertEqual(proof['browser_download']['download_attribute'],[{'name':' 原名 %.GLB','blob':True}])
            self.assertEqual(proof['browser_download']['suggested_filename'],'_原名 %.GLB')
            mutations=[
                lambda p:p['browser_download'].pop('download_attribute'),
                lambda p:p['browser_download'].update(download_attribute=[]),
                lambda p:p['browser_download'].update(download_attribute=[{'name':'_原名 %.GLB','blob':True}]),
                lambda p:p['browser_download'].update(download_attribute=[{'name':' 原名 %.GLB','blob':False}]),
                lambda p:p['browser_download'].update(download_attribute=[{'name':' 原名 %.GLB','blob':1}]),
                lambda p:p['browser_download'].update(suggested_filename='anything.GLB'),
                lambda p:p['browser_download'].update(suggested_filename=' 原名 %.GLB'),
                lambda p:p.update(content_disposition='attachment; filename=renamed.GLB')]
            for mutate in mutations:
                bad=copy.deepcopy(proof);mutate(bad)
                (artifacts/'ftp-glb-source.json').write_text(json.dumps(bad))
                with self.assertRaises(M.SuiteError):M.validate_source_download(bad,source,artifacts)
            raw=b'wrong bytes with a matching receipt digest'
            (artifacts/proof['artifact']).write_bytes(raw)
            bad=copy.deepcopy(proof);bad.update(size=len(raw),sha256=hashlib.sha256(raw).hexdigest())
            (artifacts/'ftp-glb-source.json').write_text(json.dumps(bad))
            with self.assertRaises(M.SuiteError):M.validate_source_download(bad,source,artifacts)

    def test_saved_file_must_match_the_independent_source_even_with_matching_receipt_hash(self):
        sample = next(item for item in model_samples() if item['format'] == 'stl')
        source = {**sample, 'full_name': M.model_scope(sample['full_name'])}
        source['composition'] = [{'path': source['full_name']}]
        with tempfile.TemporaryDirectory() as directory:
            artifacts = Path(directory)
            proof = source_download_proof(source, artifacts)
            M.validate_source_download(proof, source, artifacts)
            for raw in (b'', b'corrupt saved model'):
                bad = copy.deepcopy(proof)
                (artifacts / bad['artifact']).write_bytes(raw)
                bad.update(size=len(raw), sha256=hashlib.sha256(raw).hexdigest())
                (artifacts / 'ftp-stl-source.json').write_text(json.dumps(bad))
                with self.subTest(raw=raw), self.assertRaises(M.SuiteError):
                    M.validate_source_download(bad, source, artifacts)


def preview():
    return {'preview_type': 'table', 'data': {'columns': ['name', 'amount', 'id'], 'total': 3, 'rows': copy.deepcopy(M.SEED.ROWS)}}


def model_samples():
    with tempfile.TemporaryDirectory() as directory:
        return M.SEED.write_model_samples(directory)


def multi_material_obj_glb(mutate=None):
    fixture = Path(__file__).resolve().parents[2] / 'business/fixtures/manager'
    binary, views, accessors = bytearray(), [], []
    def view(raw):
        while len(binary) % 4: binary.append(0)
        index = len(views)
        views.append({'buffer':0,'byteOffset':len(binary),'byteLength':len(raw)})
        binary.extend(raw)
        return index
    images = [{'mimeType':'image/png','bufferView':view((fixture/f'addp_online_obj_{color}.png').read_bytes())}
              for color in ('red','blue')]
    primitives = []
    for index,points in enumerate(((0,0,0,1,0,0,0,1,0),(1,0,0,2,0,0,2,1,0))):
        position, uv, indices = len(accessors), len(accessors)+1, len(accessors)+2
        accessors.extend([{'bufferView':view(struct.pack('<9f',*points)),'componentType':5126,'count':3,'type':'VEC3'},
            {'bufferView':view(struct.pack('<6f',0,0,1,0,0,1)),'componentType':5126,'count':3,'type':'VEC2'},
            {'bufferView':view(struct.pack('<3H',0,1,2)),'componentType':5123,'count':3,'type':'SCALAR'}])
        primitives.append({'attributes':{'POSITION':position,'TEXCOORD_0':uv},'indices':indices,'material':index})
    doc={'asset':{'version':'2.0'},'buffers':[{'byteLength':len(binary)}],'bufferViews':views,'accessors':accessors,
         'images':images,'textures':[{'source':0},{'source':1}],
         'materials':[{'pbrMetallicRoughness':{'baseColorTexture':{'index':i}}} for i in range(2)],
         'meshes':[{'primitives':primitives}],'nodes':[{'mesh':0}],'scenes':[{'nodes':[0]}],'scene':0}
    if mutate: mutate(doc)
    raw=json.dumps(doc,separators=(',',':')).encode()
    raw+=b' '*(-len(raw)%4)
    binary.extend(b'\0'*(-len(binary)%4))
    return struct.pack('<4sII',b'glTF',2,28+len(raw)+len(binary))+struct.pack('<I4s',len(raw),b'JSON')+raw+struct.pack('<I4s',len(binary),b'BIN\0')+binary


def stl_glb(mutate=None):
    binary = struct.pack('<9f', 0,0,0,2,0,0,0,1,0) + struct.pack('<3H', 0,1,2)
    doc = {'asset': {'version':'2.0'}, 'buffers':[{'byteLength':len(binary)}],
           'bufferViews':[{'buffer':0,'byteOffset':0,'byteLength':36}, {'buffer':0,'byteOffset':36,'byteLength':6}],
           'accessors':[{'bufferView':0,'componentType':5126,'count':3,'type':'VEC3'},
                        {'bufferView':1,'componentType':5123,'count':3,'type':'SCALAR'}],
           'meshes':[{'primitives':[{'attributes':{'POSITION':0},'indices':1}]}],
           'nodes':[{'mesh':0}], 'scenes':[{'nodes':[0]}], 'scene':0}
    if mutate: mutate(doc)
    encoded = json.dumps(doc, separators=(',',':')).encode()
    encoded += b' ' * (-len(encoded) % 4)
    binary += b'\0' * (-len(binary) % 4)
    return struct.pack('<4sII',b'glTF',2,28+len(encoded)+len(binary)) + struct.pack('<I4s',len(encoded),b'JSON') + encoded + struct.pack('<I4s',len(binary),b'BIN\0') + binary


class FakeClient:
    def __init__(self):
        self.calls = []
        self.samples = [{'format': kind, 'full_name': 'examples/中文 %样例.' + kind, 'size': len(kind), 'sha256': hashlib.sha256(kind.encode()).hexdigest()} for kind in ('csv', 'json', 'parquet')]
        self.items = [{'id': i + 1, 'node_id': i + 10, 'item_type': 'file', 'full_name': sample['full_name'], 'fingerprint': 'fp-' + str(i), 'attributes': {'schema_version': 1, 'item': {'data_type': 'table'}, 'type_info': {'table': {'fields': [{'name': name} for name in ('id', 'amount', 'name')]}}}} for i, sample in enumerate(self.samples)]
        self.model_samples = model_samples()
        for i, sample in enumerate(row for row in self.model_samples if row['format'] in {'ifc','3ds','dae','obj','stl','glb','gltf','fbx'}):
            kind, path = sample['format'], sample['full_name']
            refs = [{'path': path, 'role': 'model', 'required': True, 'primary': True}]
            attributes = {'schema_version': 1,
                          'item': {'data_type': 'model_3d', 'layout': 'single', 'format': kind},
                          'storage': {'physical_path': path}}
            if kind in {'3ds', 'dae'}:
                refs.append({'path': f'models/{kind}/texture.png', 'role': 'texture', 'required': True})
                attributes['item']['refs'] = refs
                attributes['format_info'] = {kind: {'scan_complete': True, 'texture_refs': ['texture.png']}}
            if kind in {'stl','glb','fbx'}:
                attributes['item']['refs'] = refs
                attributes['format_info'] = {kind: {'composition_complete': True}}
            if kind == 'fbx':
                attributes['format_info']['fbx']['profile']='binary7400_static_untextured'
            if kind == 'obj':
                refs.extend({'path':'models/obj/'+name,'role':role,'required':True} for name,role in [
                    ('paint blue.mtl','material_library'),('paint red.mtl','material_library_2'),
                    ('blue/color.png','texture'),('red/color.png','texture_2')])
                attributes['item']['refs']=refs
                attributes['format_info']={'obj':{'composition_complete':True,'material_libraries':[
                    {'reference':'paint blue.mtl','texture_refs':['blue/color.png']},
                    {'reference':'paint red.mtl','texture_refs':['red/color.png']}]}}
            if kind == 'gltf':
                refs[0]['role']='manifest'
                attributes['item']['layout']='multi'
                attributes['item']['refs']=refs
                attributes['format_info']={'gltf':{'composition_complete':True}}
                for key,role in [('gltf_png_blue','image'),('gltf_buffer','buffer'),('gltf_png_red','image_1')]:
                    refs.append({'path':next(row['full_name'] for row in self.model_samples if row['format']==key),'role':role,'required':True,'primary':False})
            self.items.append({'id': 4 + i, 'engine_id': 17, 'item_type': 'file', 'full_name': path,
                               'fingerprint': hashlib.sha256(f'17:{path}'.encode()).hexdigest(),
                               'attributes': attributes})
        self.bad_download = False
        self.admin = False
        self.write = False

    def request(self, method, path, expected, body=None, *, raw_response=False):
        self.calls.append((method, path, body))
        url = urlsplit(path)
        if url.path.endswith('/auth/context'):
            payload = {'principal': {'id': '8', 'type': 'user'}, 'context': {'type': 'tenant', 'tenant_id': '2'}, 'token': {'type': 'first_party_access_token'}, 'authorization': {'role_assignments': [{'role_key': 'tenant.administrator' if self.admin else 'online.ftp', 'permissions': sorted(M.PERMISSIONS)}]}}
        elif url.path.endswith('/engine-catalog/engines'):
            payload = [{'id': 17, 'engine_type': 'ftp', 'capabilities': {'engine_family': 'file', 'storage': {'store': {'stream_read': True, 'range_read': True, 'stream_write': self.write}}}}]
        elif url.path == '/api/v1/manager/engines':
            payload = {'data': [{'id': 17}]}
        elif url.path.endswith('/catalog/children'):
            segments = body['path']['segments']
            if not segments:
                payload = {'nodes': [{'kind': 'root', 'path': {'version': 'catalog.path/v1', 'segments': [{'term': 'root', 'kind': 'root', 'name': ''}]}}]}
            elif len(segments) == 1:
                payload = {'nodes': [{'name': 'examples', 'kind': 'directory', 'path': {'segments': segments + [{'term': 'directory', 'kind': 'directory', 'name': 'examples'}]}}]}
            else:
                payload = {'nodes': [{'name': sample['full_name'].split('/')[-1], 'kind': 'file', 'path': {'segments': segments + [{'term': 'file', 'kind': 'file', 'name': sample['full_name'].split('/')[-1]}]}} for sample in self.samples]}
        elif url.path.endswith('/catalog/facts'):
            name = body['path']['segments'][-1]['name']
            sample = next(sample for sample in self.samples if sample['full_name'].endswith('/' + name))
            payload = {'storage': {'path': sample['full_name'], 'size_bytes': sample['size']}}
        elif '/meta/engines/' in url.path:
            payload = self.items
        elif url.path.endswith('/preview'):
            payload = preview()
        elif url.path.endswith('/downloads/file'):
            locator = parse_qs(url.query)['locator'][0]
            name = unquote(urlsplit(locator).path).split('/')[-1]
            payload = b'corrupted' if self.bad_download else name.split('.')[-1].encode()
        else:
            raise AssertionError(path)
        return SimpleNamespace(status=200, payload=payload)


class FakeSourceIssuer:
    def __init__(self, report):
        self.report = report
        self.calls = []
        self.principal = '9'
        self.grants = {}
        self.denies = set()
        self.unknown_write = False
        self.mutate_facts = None

    def request(self, method, path, expected, body=None):
        self.calls.append((method, path, body))
        if path.endswith('/auth/context'):
            return SimpleNamespace(payload={'principal': {'id': self.principal, 'type': 'user'},
                'context': {'type': 'tenant', 'tenant_id': '2'}, 'token': {'type': 'first_party_access_token'},
                'authorization': {'role_assignments': [{'role_key': 'online.ftp_initializer', 'permissions': sorted(M.ISSUER_PERMISSIONS)}]}})
        if path.endswith('/authorization-facts'):
            model = next(model for model in self.report['models'] if model['fingerprint'] in path)
            composition = {'format': model['format'], 'refs': [
                {'target': M.file_target(17, ref['path']), 'role': ref['role'], 'required': ref['required'], 'primary': ref['primary']}
                for ref in model['composition']]}
            composition['refs'].sort(key=lambda ref: json.dumps(ref['target'], ensure_ascii=False, separators=(',', ':')))
            result = {'schema_version': 'meta.data_item_authorization_facts/v1', 'engine_id': '17',
                      'item_fingerprint': model['fingerprint'], 'full_name': model['full_name'], 'item_type': 'file',
                      'basis_state': 'complete', 'boundary_hash': 'a' * 64, 'observed_at': '2026-10-20T12:00:00Z',
                      'boundary': {'layout': 'multi' if model['format']=='gltf' else 'single', 'file_composition': composition}}
            if self.mutate_facts:
                self.mutate_facts(result)
            return SimpleNamespace(payload=result)
        if path.endswith('/access_grants'):
            if self.unknown_write:
                raise M.SuiteError('unknown synthetic write outcome')
            if any(all(existing[key] == body[key] for key in ('item_fingerprint', 'recipient_type', 'recipient_id', 'action'))
                   for existing in self.grants.values()):
                raise M.SuiteError('engine_access_grant_relation_exists')
            model = next(model for model in self.report['models'] if model['fingerprint'] == body['item_fingerprint'])
            composition = {'format': model['format'], 'refs': [
                {'target': M.file_target(17, ref['path']), 'role': ref['role'], 'required': ref['required'], 'primary': ref['primary']}
                for ref in model['composition']]}
            composition['refs'].sort(key=lambda ref: json.dumps(ref['target'], ensure_ascii=False, separators=(',', ':')))
            self.grants[body['request_id']] = copy.deepcopy(body)
            return SimpleNamespace(payload={**body, 'engine_id': '17', 'approval_mode': 'independent',
                                           'boundary_hash': body['expected_boundary_hash'], 'file_composition': composition,
                                           'expires_at': None, 'operator_principal_id': self.principal, 'revocation': None})
        if path.endswith('/revoke'):
            command = path.split('/')[-2]
            self.revoke_statuses = expected
            status = 200 if self.grants.pop(command, None) is not None else 404
            return SimpleNamespace(status=status, payload={'request_id': command})
        if path.endswith('/access_denies'):
            self.denies.add(body['deny_id'])
            return SimpleNamespace(payload={**body, 'engine_id': '17', 'established_by_principal_id': self.principal})
        if path.endswith('/release'):
            command = path.split('/')[-2]
            self.release_statuses = expected
            return SimpleNamespace(status=200 if command in self.denies else 404, payload={'deny_id': command})
        raise AssertionError(path)


class FTPConsumerTest(unittest.TestCase):
    def test_ftp_table_entry_delivers_the_archived_report_to_the_online_dispatcher(self):
        gate = import_module('scripts.test.online-gate')
        report = dict(engine_id=17, tenant_id=2, principal_id='9', samples=[dict(format='csv')],
                      future=dict(full_name='engine-test/新增 %.json'), cleanup=dict(future_removed=True))
        with tempfile.TemporaryDirectory() as root, patch.dict(os.environ, ADDP_ONLINE_TEST='1',
                ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_FTP_CASE='table-grants', ADDP_ONLINE_FTP_ENGINE_ID='17',
                GATEWAY_URL='http://127.0.0.1:8000', ADDP_ONLINE_TEST_TENANT_ID='2',
                ADDP_ONLINE_TEST_USER_ACCESS_TOKEN='consumer-token', ADDP_ONLINE_ARTIFACT_DIR=root), \
                patch.object(M, 'verify_ftp_table_grants', return_value=report) as verify, redirect_stdout(io.StringIO()) as stdout:
            self.assertEqual(M.main(), 0)
            verify.assert_called_once()
            self.assertEqual(verify.call_args.args[1:3], (2, 17))
            archived = json.loads(Path(root, 'ftp-table-grants.json').read_text())
            self.assertEqual(archived, report)
            self.assertEqual(gate._parse_stage_report('scenario', stdout.getvalue()), archived)

    def test_ftp_tables_recheck_original_locators_after_withdrawal_and_expiry(self):
        for fault in ('none', 'inventory failed', 'expired transfer', 'wrong bytes', 'never expired', 'leaked preview',
                      'metadata rows', 'future bytes', 'future transferred', 'root still active',
                      'nested transferred', 'sibling transferred', 'reused scan', 'duplicate identity'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as root:
                client = FakeClient()
                data = Path(root) / 'data'
                data.mkdir()
                (Path(root)/'ftp-samples.json').write_text(json.dumps(client.samples))
                exact = unittest.mock.Mock()
                exact.grant.return_value = dict(request_id='exact', boundary_hash='a'*64)
                exact.cleanup.return_value = dict(grants_revoked=True)
                issuer = FakeSourceIssuer({})
                grants, expired, urls = [], [], []
                original = client.request
                issue = issuer.request
                transfers = 0

                def authorization(method, path, expected, body=None):
                    if path.endswith('/auth/context'):
                        result = issue(method, path, expected)
                        result.payload['authorization']['role_assignments'][0]['permissions'] = sorted(
                            M.REGISTRATION.SOURCE_INITIALIZER_PERMISSIONS)
                        return result
                    if path.endswith('/access_grants'):
                        self.assertFalse(issuer.grants)
                        row = dict(body, engine_id='17', operator_principal_id=issuer.principal,
                                   approval_mode='independent', revocation=None)
                        grants.append(row)
                        issuer.grants[row['request_id']] = row
                        return SimpleNamespace(payload=row)
                    if '/access_grants/history?' in path:
                        return SimpleNamespace(payload=dict(data=expired, total=len(expired)))
                    return issue(method, path, expected, body)

                def expire(seconds):
                    row, = issuer.grants.values()
                    if fault == 'never expired' or fault == 'root still active' and len(grants) == 4:
                        return
                    self.assertEqual(row['expiry_mode'], 'at_time')
                    expired.append(issuer.grants.pop(row['request_id']))

                scans = []

                def start_scan(body):
                    expected = dict(engine_id=17, scan_depth='deep', trigger_type='manual', force=True)
                    if not scans:
                        self.assertEqual(body, expected)
                        self.assertFalse(grants)
                        exact.grant.assert_not_called()
                        return
                    parent, = data.glob('engine-*')
                    nested = len(scans) == 2
                    self.assertEqual(len(grants), 5 if nested else 3)
                    self.assertIn(grants[-1]['request_id'], issuer.grants)
                    scope = parent / 'tables' if nested else parent
                    self.assertEqual(body, dict(expected, catalog_paths=[str(scope.relative_to(data))]))
                    paths = [parent / name for name in ('新增 %.json', 'tables/orders.json', 'tables-other/orders.json')]
                    if nested:
                        paths.append(parent / 'tables/sub/orders.json')
                    self.assertCountEqual(parent.rglob('*.json'), paths)
                    for key, path in enumerate(paths, 999):
                        if nested and key != 1002:
                            continue
                        self.assertEqual(json.loads(path.read_bytes()), M.SEED.ROWS)
                        name = str(path.relative_to(data))
                        item_id = 999 if nested and fault == 'duplicate identity' else key
                        client.items.append(dict(client.items[1], id=item_id, full_name=name,
                                                 fingerprint=hashlib.sha256(f'17:{name}'.encode()).hexdigest()))

                def request(method, url, statuses, *a, **kw):
                    nonlocal transfers
                    if url == '/api/v1/meta/scan/run/manual':
                        self.assertEqual((method, statuses), ('POST', (201,)))
                        start_scan(*a)
                        scans.append(scans[-1] if fault == 'reused scan' and len(scans) == 2 else str(M.uuid.uuid4()))
                        return SimpleNamespace(payload=dict(execution_id=scans[-1]))
                    if url.startswith('/api/v1/meta/executions/'):
                        self.assertEqual((method, url), ('GET', '/api/v1/meta/executions/' + scans[-1]))
                        status = 'failed' if fault == 'inventory failed' else 'success'
                        return SimpleNamespace(payload=dict(execution_id=scans[-1], status=status,
                                                            scan_context=dict(scan_depth='deep')))
                    if '/api/v1/manager/' in url:
                        urls.append((url, statuses))
                    future = 'item_id%3D999' in url
                    if statuses in ((404,), (403,)):
                        if ((fault == 'expired transfer' and len(expired) == 1 and len(grants) == 1)
                                or (fault == 'future transferred' and future and len(grants) == 3)
                                or (fault == 'nested transferred' and 'item_id%3D1002' in url and len(grants) == 6)
                                or (fault == 'sibling transferred' and 'item_id%3D1001' in url and len(grants) == 5)):
                            transfers += 1
                        return SimpleNamespace(payload={'data': {}} if fault == 'leaked preview' else {'error':'hidden'})
                    if '/preview?' in url and len(grants) == 2:
                        return SimpleNamespace(payload=dict(preview_type='metadata_only', data=dict(
                            mode='metadata_only', columns=[], rows=[{}] if fault == 'metadata rows' else [], total=None)))
                    if '/downloads/file?' in url:
                        transfers += 1
                        if 'engine-' in url:
                            uri = parse_qs(urlsplit(url).query)['locator'][0]
                            raw = (data / unquote(urlsplit(uri).path).split('/path/')[1]).read_bytes()
                            return SimpleNamespace(payload=raw[::-1] if fault == 'future bytes' else raw)
                    return original(method, url, statuses, *a, **kw)

                issuer.request = authorization
                client.request = request
                client.bad_download = fault == 'wrong bytes'
                with patch.object(M.SUPPORT, 'required_environment', return_value=root), \
                     patch.object(M.SUPPORT, 'GatewayClient', return_value=issuer), \
                     patch.object(M.API, 'wait_manager_read_boundary'), patch.object(M, 'source_read_control') as control, \
                     patch.object(M.REGISTRATION, 'ExactFileMetadataGrants', return_value=exact), \
                     patch.object(M, 'owned_ftp_fixture', return_value=Path(root)), patch.object(M.time, 'sleep', expire), \
                     patch.object(M.subprocess, 'check_output', side_effect=lambda *a, **kw: str(transfers).encode()):
                    if fault == 'none':
                        result = M.verify_ftp_table_grants(client, 2, 17, 60)
                        self.assertTrue(result['cleanup']['directory_expired_without_revocation'])
                        self.assertTrue(result['cleanup']['root_expired_without_revocation'])
                        self.assertEqual(exact.grant.call_count, 4)
                        self.assertEqual(len(urls), 104)
                        self.assertEqual(exact.observe.call_count, 52)
                        for i in range(6):
                            self.assertEqual(len({u for u, _ in urls[i:24:6]}), 1)
                            self.assertEqual([s for _, s in urls[i:24:6]], [(200,), (403 if i%2 else 404,)]*2)
                        self.assertEqual([row['action'] for row in grants], ['read','metadata_read','read','read','read','read'])
                        self.assertFalse(grants[0]['node_recursive'])
                        for row in grants[1:4]:
                            self.assertTrue(row['node_recursive'])
                            self.assertEqual(row['catalog_path']['segments'], [dict(term='root', kind='root', name='')])
                        self.assertEqual(expired, [grants[0], grants[3]])
                        boundary = result['directory_boundary']
                        self.assertEqual(scans, [result['scan'], result['future']['scan'], boundary['nested']['scan']])
                        self.assertEqual([row['node_recursive'] for row in grants[4:]], [True, False])
                        for row in grants[4:]:
                            self.assertEqual(row['catalog_path'], boundary['scope'])
                            self.assertEqual(row['catalog_path']['segments'][-1]['name'], 'tables')
                        for key, expected in [('direct', [200,403,200,403]), ('nested', [200,403,403,403]),
                                              ('sibling', [403,403,403,403])]:
                            self.assertEqual([boundary[key][phase]['download'] for phase in
                                              ('recursive','recursive_revoked','direct','direct_revoked')], expected)
                        for sample in result['samples'] + [result['future']]:
                            expected = [200, 200 if sample['format'] == 'csv' else 403, 200, 403]
                            self.assertEqual([sample[k]['download'] for k in
                                ('root_read','root_revoked','root_timed','root_expired')], expected)
                            phases = [key for key in ('exact', 'revoked', 'directory', 'expired', 'root_metadata',
                                      'root_read', 'root_revoked', 'independent_revoked', 'root_timed', 'root_expired')
                                      if key in sample]
                            self.assertEqual([call.args[-1] for call in control.call_args_list if call.args[2] is sample],
                                             [sample[k]['download'] for k in phases])
                            self.assertEqual([(call.kwargs['phase'], call.args[1]) for call in exact.observe.call_args_list
                                              if call.args[0] == M.file_target(17, sample['full_name'])],
                                             [(k, sample[k]['preview'] == 200) for k in phases])
                        self.assertEqual(len({u for u, _ in urls if 'item_id%3D999' in u}), 2)
                    else:
                        with self.assertRaises(M.SuiteError):
                            M.verify_ftp_table_grants(client, 2, 17, 60)
                    if fault == 'inventory failed':
                        self.assertEqual(len(scans), 1)
                        exact.grant.assert_not_called()
                        self.assertFalse(grants)
                    else:
                        exact.cleanup.assert_called()
                    self.assertFalse(issuer.grants)
                    self.assertFalse(list(data.iterdir()))

    def test_future_glb_requires_new_bytes_source_events_and_failure_cleanup(self):
        good = (Path(__file__).resolve().parents[2] / 'business/fixtures/manager/addp_online_model_fixture.glb').read_bytes()
        original = 'models/glb/ 原名 %.GLB'
        for case in ('pass', 'wrong bytes', 'positive observation absent', 'denied source transfer'):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as temp:
                root = Path(temp).resolve()
                parent = root/'data/models/glb'
                parent.mkdir(parents=True)
                (root/'data'/original).write_bytes(good)
                auth, client = unittest.mock.Mock(), unittest.mock.Mock()
                def grant(scope, **kw):
                    self.assertEqual([s['name'] for s in scope['segments']], ['', 'models', 'glb'])
                    self.assertEqual(kw, dict(action='read', recursive=False, seconds=None))
                    self.assertEqual(len(list(parent.iterdir())), 1)
                    return dict(request_id='grant')
                auth.node_grant.side_effect = grant
                def request(method, url, statuses, *args, **kwargs):
                    if '/items' in url:
                        return SimpleNamespace(payload=[dict(full_name=str(p.relative_to(root/'data')), id=n)
                                                        for n,p in enumerate(parent.iterdir(), 1)])
                    if statuses == (403,):
                        self.assertIn('node-',url)
                        return SimpleNamespace(payload={'error':'denied'})
                    return SimpleNamespace(payload=b'wrong' if case=='wrong bytes' and 'node-' in url else good)
                client.request.side_effect = request
                counts = [b'2', b'2' if case=='positive observation absent' else b'3',
                          b'4' if case=='denied source transfer' else b'3']
                with patch.object(M,'owned_ftp_fixture',return_value=root), \
                     patch.object(M,'scan_scope',return_value='scan'), patch.object(M,'source_read_control'), \
                     patch.object(M,'exact_user_principal',return_value='8'), \
                     patch.object(M,'ModelSourceAuthorization',return_value=auth), \
                     patch.object(M.SUPPORT,'required_environment',return_value='unused'), \
                     patch.object(M.SUPPORT,'GatewayClient'), patch.object(M.subprocess,'check_output',side_effect=counts):
                    if case=='pass':
                        result = M.verify_ftp_future_glb(client,2,17,30)
                        self.assertEqual((result['allowed_transfers'],result['denied_transfers']), (1,0))
                        self.assertEqual(result['bytes'],len(good))
                    else:
                        with self.assertRaises(M.SuiteError):
                            M.verify_ftp_future_glb(client,2,17,30)
                auth.cleanup.assert_called_once_with()
                self.assertEqual(list(parent.iterdir()), [root/'data'/original])

    def test_file_node_grant_without_clock_expiry_revokes_its_own_command(self):
        for source_type in ('minio', 'nfs', 'ftp'):
            with self.subTest(source_type=source_type):
                report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8'}
                issuer = unittest.mock.Mock()
                scope = M.file_target(17, 'owned/raster/scene.tif', source_type)
                scope['segments'].pop()
                def request(method, path, statuses, body=None):
                    if path.endswith('/access_grants'):
                        self.assertEqual(method, 'POST')
                        self.assertEqual(body['catalog_path'], scope)
                        self.assertEqual(body['expiry_mode'], 'until_revoked')
                        self.assertNotIn('expires_at', body)
                        return SimpleNamespace(payload={**body, 'engine_id': '17', 'approval_mode': 'independent',
                                                       'operator_principal_id': '7', 'revocation': None})
                    self.assertTrue(path.endswith('/revoke'), path)
                    self.assertEqual(statuses, (200,))
                    return SimpleNamespace(status=200)
                issuer.request.side_effect = request
                with patch.object(M, 'exact_user_principal', side_effect=['7', '8']):
                    authorization = M.ModelSourceAuthorization(issuer, unittest.mock.Mock(), report, source_type=source_type)
                receipt = authorization.node_grant(scope, action='read', recursive=False, seconds=None)
                authorization.cleanup()
                self.assertEqual(authorization.grants, [])
                self.assertEqual(issuer.request.call_count, 2)
                self.assertTrue(issuer.request.call_args.args[1].endswith(f"/{receipt['request_id']}/revoke"))

    def test_obj_multi_material_oracle_preserves_both_images_and_exact_material_geometry(self):
        result=M.validate_obj_multi_material_glb(multi_material_obj_glb())
        self.assertEqual(result['vertex_count'],6)
        self.assertEqual(result['embedded_images'],2)
        for mutate in [lambda doc:doc['textures'][0].update(source=1),
                       lambda doc:doc['images'][0].update(uri='outside.png'),
                       lambda doc:doc['meshes'][0]['primitives'][1].update(material=0),
                       lambda doc:doc['nodes'][0].update(scale=[2,2,2])]:
            with self.subTest(mutate=mutate),self.assertRaises(M.SuiteError):
                M.validate_obj_multi_material_glb(multi_material_obj_glb(mutate))

    def test_obj_mutation_changes_only_declared_mtl_and_restores_sources_on_failure(self):
        for fail in (False,True):
            with self.subTest(fail=fail),tempfile.TemporaryDirectory() as directory:
                root=Path(directory)
                M.SEED.write_model_samples(root/'data')
                source=next(row for row in M.prepare_models(FakeClient().items,17,model_samples()) if row['format']=='obj')
                originals={leaf:leaf.read_bytes() for leaf in (root/'data/models/obj').rglob('*') if leaf.is_file()}
                with patch.object(M,'owned_ftp_fixture',return_value=root):
                    try:
                        with M.changed_texture_fixture(source) as changed:
                            self.assertEqual(changed['sha256'],source['sha256'])
                            self.assertEqual(changed['size'],source['size'])
                            self.assertIn('models/obj/red/changed.png',[ref['path'] for ref in changed['composition']])
                            self.assertNotIn('models/obj/red/color.png',[ref['path'] for ref in changed['composition']])
                            self.assertEqual((root/'data/models/obj/model.obj').read_bytes(),originals[root/'data/models/obj/model.obj'])
                            if fail: raise RuntimeError('synthetic consumer failure')
                    except RuntimeError:
                        if not fail: raise
                self.assertEqual({leaf:leaf.read_bytes() for leaf in (root/'data/models/obj').rglob('*') if leaf.is_file()},originals)

    def test_completed_phase_preserves_observations_without_claiming_suite_success(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {'ADDP_ONLINE_ARTIFACT_DIR': directory}):
            report = {'run_id': 'ftp-unit', 'physical_model_storage': [{'format': '3ds', 'objects': []}]}
            M.save_completed_phase(report, 'physical_model_storage')
            path = Path(directory, 'ftp-consumer-flow-progress.json')
            self.assertEqual(json.loads(path.read_text()), {
                'completed_phase': 'physical_model_storage', 'observations': report})
            self.assertFalse(Path(directory, 'ftp-consumer-flow.json').exists())
            report['failed_generation'] = {'status': 'failed', 'preserved_result_id': 1}
            M.save_completed_phase(report, 'failed_generation_preserves_output')
            self.assertEqual(json.loads(path.read_text())['observations'], report)
            self.assertEqual(json.loads(path.read_text())['completed_phase'], 'failed_generation_preserves_output')

    def denied_generation_fixture(self, kind='3ds', mutate=None):
        model, published, detail = self.owned_detail(kind)
        identifier = 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee'
        before = {'id': published['task_id'], 'task_type': 'model_3d_glb_generation',
                  'last_execution_id': published['execution_id'], 'last_execution_status': 'success'}
        after = {**before, 'last_execution_id': identifier, 'last_execution_status': 'failed'}
        execution = {'execution_id': identifier, 'module': 'manager', 'source': 'manager',
                     'task_type': 'model_3d_glb_generation', 'source_task_id': str(published['task_id']),
                     'status': 'failed', 'attempt': 0, 'progress': 0, 'trigger_type': 'manual',
                     'triggered_by': 8, 'completed_at': '2026-10-21T00:00:00Z',
                     'metadata': {}, 'error_details': {'code': 'source_authorization_required'}}
        response = {'error': 'Source permission required'}
        changed_detail = copy.deepcopy(detail)
        if mutate:
            mutate(after, execution, changed_detail, response)
        submitted = False
        calls = []
        def request(method, path, statuses, body=None):
            nonlocal submitted
            calls.append((method, path, statuses, body))
            if method == 'POST':
                self.assertEqual(statuses, (403,))
                submitted = True
                return SimpleNamespace(payload=response)
            if '/tasks/' in path:
                return SimpleNamespace(payload=after if submitted else before)
            if '/executions/' in path:
                return SimpleNamespace(payload=execution)
            return SimpleNamespace(payload=changed_detail if submitted else detail)
        report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                  'models': [model], 'browser': {'models': [published]}}
        return SimpleNamespace(request=request), report, published, identifier, calls

    def test_denied_generation_records_unclaimed_failure_and_preserves_physical_output(self):
        for kind in ('ifc', '3ds', 'dae', 'obj', 'stl', 'fbx'):
            client, report, published, identifier, calls = self.denied_generation_fixture(kind)
            with self.subTest(kind=kind), patch.object(M, 'verify_physical_objects', side_effect=lambda rows: rows):
                observed = M.verify_denied_generation(client, report, kind, 'source_withdrawn')
            self.assertEqual(observed['execution_id'], identifier)
            self.assertEqual(observed['attempt'], 0)
            self.assertEqual(observed['http_status'], 403)
            self.assertEqual(observed['http_error_fields'], ['error'])
            self.assertIsNone(observed['started_at'])
            self.assertFalse(observed['input_preparation_created'])
            self.assertEqual(observed['preserved_execution_id'], published['execution_id'])
            self.assertEqual(len(observed['objects']), 1)
            self.assertTrue(observed['objects'][0]['exists'])
            self.assertEqual([row for row in calls if row[0] == 'POST'], [
                ('POST', '/api/v1/manager/tasks/model_3d_glb_generation/30/execute', (403,),
                 {'parameters': {'existing_result_action': 'overwrite'}})])

    def test_denied_generation_requires_a_migrated_format_and_explicit_denial_phase(self):
        client = SimpleNamespace(request=lambda *args: self.fail('invalid proof must not call a service'))
        for kind, reason in (('skp', 'source_withdrawn'), ('stl', 'unknown')):
            with self.subTest(kind=kind, reason=reason), self.assertRaisesRegex(M.SuiteError, 'explicit observed'):
                M.verify_denied_generation(client, {}, kind, reason)

    def test_denied_generation_rejects_claimed_foreign_or_staged_attempts(self):
        mutations = {
            'not a source denial': lambda a,e,d,r: r.update(error_code='security_protection_required'),
            'execution code in HTTP body': lambda a,e,d,r: r.update(error_code='source_authorization_required'),
            'missing HTTP error': lambda a,e,d,r: r.clear(),
            'blank HTTP error': lambda a,e,d,r: r.update(error='  '),
            'non-text HTTP error': lambda a,e,d,r: r.update(error={'code': 'forbidden'}),
            'no new audit': lambda a,e,d,r: a.update(last_execution_id='12345678-1234-4234-8234-123456789abc'),
            'claimed': lambda a,e,d,r: e.update(attempt=1),
            'started': lambda a,e,d,r: e.update(started_at='2026-10-21T00:00:00Z'),
            'wrong owner': lambda a,e,d,r: e.update(source_task_id='999'),
            'wrong actor': lambda a,e,d,r: e.update(triggered_by=99),
            'parent execution': lambda a,e,d,r: e.update(parent_execution_id='12345678-1234-4234-8234-123456789abc'),
            'not settled': lambda a,e,d,r: a.update(last_execution_status='pending'),
            'wrong failure': lambda a,e,d,r: e.update(error_details={'code': 'conversion_failed'}),
            'runtime facts': lambda a,e,d,r: e.update(metadata={'workflow_runtime': {'engine_type': 'model3d'}}),
            'staged input': lambda a,e,d,r: d['metadata']['model3d_output_lifecycle']['input_preparations'].append(
                {'execution_id': e['execution_id']}),
            'watched output': lambda a,e,d,r: d['metadata']['model3d_output_lifecycle'].update(
                garbage=[{'execution_id': e['execution_id']}]),
            'replaced output': lambda a,e,d,r: d.update(storage_ref=d['storage_ref'].replace('model.glb', 'other.glb')),
        }
        for kind in ('3ds', 'stl'):
            for label, mutate in mutations.items():
                client, report, *_ = self.denied_generation_fixture(kind, mutate=mutate)
                with self.subTest(kind=kind, label=label), patch.object(M, 'verify_physical_objects', side_effect=lambda rows: rows), self.assertRaises(M.SuiteError):
                    M.verify_denied_generation(client, report, kind, 'source_withdrawn')

    def owned_detail(self, kind='3ds'):
        model, = [row for row in M.prepare_models(FakeClient().items, 17, model_samples()) if row['format'] == kind]
        execution = '12345678-1234-4234-8234-123456789abc'
        preparation = 'abcdefab-1234-4234-8234-123456789abc'
        prefix = f'temp/model3d-input/tenant_2/{execution}/attempt_1/{preparation}/'
        published = {'format': kind, 'task_id': 30, 'result_id': 20, 'execution_id': execution, 'size': 123, 'sha256': 'a' * 64}
        detail = {'id': 20, 'tenant_id': 2, 'task_id': 30, 'last_execution_id': execution, 'item_id': model['item_id'],
                  'item_fingerprint': model['fingerprint'], 'source_engine_id': 17, 'source_format': kind,
                  'size_bytes': 123, 'status': 'ready', 'storage_ref': json.dumps({'type': 'object', 'provider': 'addp_object_storage',
                  'bucket': 'manager', 'object': f'tenant_2/model3d-quick-view/executions/{execution}/model.glb'}),
                  'metadata': {'model3d_output_owner': 'manager_execution', 'model3d_output_lifecycle': {
                      'input_preparations': [{'execution_id': execution, 'attempt': 1, 'preparation_id': preparation,
                          'released': True, 'watch': False, 'cleaned': True,
                          'objects': [{'bucket': 'manager', 'object': prefix + name} for name in
                                      (('model.3ds', 'texture.png') if kind == '3ds' else ('model.ifc',))]}]}}}
        return model, published, detail

    def failed_detail(self, detail, published):
        failed = 'fedcba98-1234-4234-8234-123456789abc'
        changed = copy.deepcopy(detail)
        state = changed['metadata']['model3d_output_lifecycle']
        row = copy.deepcopy(state['input_preparations'][0])
        old_preparation = row['preparation_id']
        row.update(execution_id=failed, preparation_id='ff' + old_preparation[2:])
        for obj in row['objects']:
            obj['object'] = obj['object'].replace(published['execution_id'], failed).replace(old_preparation, row['preparation_id'])
        state['input_preparations'].append(row)
        ref = json.loads(detail['storage_ref'])
        ref['object'] = ref['object'].replace(published['execution_id'], failed)
        state['garbage'] = [{'execution_id': failed, 'watch': True, 'storage_ref': json.dumps(ref)}]
        return failed, changed

    def test_exact_owner_details_and_settled_inputs_reject_foreign_or_unknown_cleanup(self):
        model, published, detail = self.owned_detail()
        client = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=detail))
        report = {'engine_id': 17, 'tenant_id': 2}
        self.assertIs(M.owned_model_details(client, report, model, published), detail)
        inputs = M.owned_input_objects(detail, published['execution_id'], model['composition'])
        self.assertEqual(len(inputs), 2)
        self.assertTrue(all(row['exists'] is False for row in inputs))
        mutations = [lambda value: value.update(tenant_id=3), lambda value: value.update(task_id=31),
                     lambda value: value.update(last_execution_id='other'), lambda value: value.update(item_fingerprint='b' * 64)]
        for mutate in mutations:
            changed = copy.deepcopy(detail)
            mutate(changed)
            with self.assertRaises(M.SuiteError):
                M.owned_model_details(SimpleNamespace(request=lambda *args: SimpleNamespace(payload=changed)), report, model, published)
        for key, value in (('released', False), ('watch', True), ('cleaned', False), ('attempt', True), ('objects', [])):
            changed = copy.deepcopy(detail)
            changed['metadata']['model3d_output_lifecycle']['input_preparations'][0][key] = value
            with self.subTest(key=key), self.assertRaises(M.SuiteError):
                M.owned_input_objects(changed, published['execution_id'], model['composition'])
        changed = copy.deepcopy(detail)
        changed['metadata']['model3d_output_lifecycle']['input_preparations'][0]['objects'][1]['object'] += '-foreign'
        with self.assertRaises(M.SuiteError):
            M.owned_input_objects(changed, published['execution_id'], model['composition'])

    def test_physical_probe_uses_observed_port_and_private_stdin_without_object_enumeration(self):
        objects = [{'bucket': 'manager', 'object': 'temp/exact.png', 'exists': False}]
        invocations = []
        def command(args, **kwargs):
            invocations.append((args, kwargs))
            if args[0] == 'bash':
                return SimpleNamespace(returncode=0)
            return SimpleNamespace(returncode=0, stdout=json.dumps(objects))
        def value(args, **kwargs):
            if 'port' in args:
                return '127.0.0.1:49123\n'
            return json.dumps({'com.docker.compose.project': 'addp-infra', 'com.docker.compose.service': 'minio'})
        with patch.dict(os.environ, MINIO_ROOT_USER='synthetic-key', MINIO_ROOT_PASSWORD='synthetic-secret'), \
                patch.object(M, 'model3d_product_identity', return_value={'container': 'addp-ftp-model3d-runtime'}), \
                patch.object(M.subprocess, 'run', side_effect=command), patch.object(M.subprocess, 'check_output', side_effect=value):
            self.assertEqual(M.verify_physical_objects(objects), objects)
        args, kwargs = invocations[-1]
        self.assertEqual(args[:5], ['docker', 'exec', '-i', 'addp-ftp-model3d-runtime', 'python'])
        payload = json.loads(kwargs['input'])
        self.assertEqual(payload['endpoint'], '127.0.0.1:49123')
        self.assertEqual(payload['objects'], objects)
        self.assertNotIn('synthetic-secret', ' '.join(args))
        compile(M.OBJECT_PROBE, '<exact object probe>', 'exec')

    def test_physical_probe_counts_only_exact_no_such_key_as_absent(self):
        class S3Failure(Exception):
            def __init__(self, code):
                self.code = code
        for code in ('NoSuchKey', 'AccessDenied', 'NoSuchBucket', 'transport-timeout'):
            client = SimpleNamespace(stat_object=lambda *args: None)
            def fail(*args):
                if code == 'transport-timeout':
                    raise TimeoutError('synthetic transport')
                raise S3Failure(code)
            client.stat_object = fail
            modules = {'minio': SimpleNamespace(Minio=lambda *args, **kwargs: client),
                       'minio.error': SimpleNamespace(S3Error=S3Failure),
                       'urllib3': SimpleNamespace(PoolManager=lambda **kwargs: None, Timeout=lambda **kwargs: None)}
            payload = {'endpoint': '127.0.0.1:49123', 'access_key': 'synthetic', 'secret_key': 'synthetic',
                       'objects': [{'bucket': 'manager', 'object': 'exact', 'exists': False}]}
            output, errors = io.StringIO(), io.StringIO()
            with self.subTest(code=code), patch.dict(sys.modules, modules), \
                    patch.object(sys, 'stdin', io.StringIO(json.dumps(payload))), \
                    patch.object(sys, 'stdout', output), patch.object(sys, 'stderr', errors):
                if code == 'NoSuchKey':
                    exec(M.OBJECT_PROBE, {})
                else:
                    with self.assertRaises(SystemExit) as failed:
                        exec(M.OBJECT_PROBE, {})
                    self.assertEqual(failed.exception.code, 1)
            if code == 'NoSuchKey':
                self.assertEqual(json.loads(output.getvalue()), payload['objects'])
            else:
                self.assertEqual(output.getvalue(), '')
                self.assertNotIn('synthetic transport', errors.getvalue())

    def task_deletion_fixture(self):
        report = {'models': [], 'browser': {'models': []}, 'tenant_id': 2, 'principal_id': '8',
                  'engine_id': 17, 'denied_generations': []}
        tasks, details, history = {}, {}, {}
        for index, kind in enumerate(('ifc', '3ds')):
            model, published, detail = self.owned_detail(kind)
            published['task_id'] += index
            published['result_id'] += index
            original_execution = published['execution_id']
            published['execution_id'] = str(uuid.UUID(int=index + 1))
            detail['storage_ref'] = detail['storage_ref'].replace(original_execution, published['execution_id'])
            detail.update(task_id=published['task_id'], id=published['result_id'], last_execution_id=published['execution_id'])
            details[published['result_id']] = detail
            report['models'].append(model)
            report['browser']['models'].append(published)
            denied_id = str(uuid.UUID(int=index + 10))
            denied = {'format': kind, 'execution_id': denied_id, 'status': 'failed'}
            report['denied_generations'].append(denied)
            tasks[published['task_id']] = {
                'id': published['task_id'], 'tenant_id': 2, 'task_type': 'model_3d_glb_generation',
                'created_by': 8, 'last_execution_id': denied_id, 'last_execution_status': 'failed',
                'source': {'item_id': model['item_id'], 'item_fingerprint': model['fingerprint'],
                           'source_engine_id': 17, 'format': kind}}
            for row in (published, denied):
                history[row['execution_id']] = {
                    'execution_id': row['execution_id'], 'module': 'manager', 'source': 'manager',
                    'task_type': 'model_3d_glb_generation', 'source_task_id': str(published['task_id']),
                    'triggered_by': 8, 'status': row.get('status', 'success'), 'completed_at': '2026-10-23T00:00:00Z'}
        deleted, calls = set(), []
        def request(method, path, statuses, body=None):
            calls.append((method, path, statuses, body))
            if '/tasks/' in path:
                task_id = int(path.split('/')[6])
                if method == 'DELETE':
                    self.assertEqual(statuses, (204,))
                    deleted.add(task_id)
                    return SimpleNamespace(payload={})
                if task_id in deleted:
                    self.assertEqual(statuses, (404,))
                    if method == 'POST':
                        self.assertEqual(body, {'parameters': {'existing_result_action': 'overwrite'}})
                    return SimpleNamespace(payload={'error': 'task not found'})
                self.assertEqual(statuses, (200,))
                return SimpleNamespace(payload=copy.deepcopy(tasks[task_id]))
            if '/executions/' in path:
                return SimpleNamespace(payload=copy.deepcopy(history[path.rsplit('/', 1)[1]]))
            self.assertEqual(method, 'GET')
            return SimpleNamespace(payload=copy.deepcopy(details[int(path.rsplit('/', 1)[1])]))
        return report, SimpleNamespace(request=request), tasks, history, deleted, calls

    def test_task_definition_deletion_keeps_exact_results_history_and_other_tasks(self):
        report, client, _, _, deleted, calls = self.task_deletion_fixture()
        with patch.object(M, 'exact_user_principal', return_value='8'), \
                patch.object(M, 'verify_physical_objects', side_effect=lambda rows: rows), \
                patch.object(M, 'verify_cached_results', return_value=['retained-source-denial']) as cached:
            receipt = M.delete_owned_task_definitions(client, report)
        self.assertEqual(deleted, {30, 31})
        self.assertEqual([row['unchanged_remaining_task_ids'] for row in receipt], [[31], []])
        self.assertEqual([len(row['preserved_execution_ids']) for row in receipt], [2, 2])
        self.assertTrue(all(row['objects'][0]['exists'] is True for row in receipt))
        self.assertTrue(all(row['delete_status'] == 204 and row['execute_status'] == 404 for row in receipt))
        self.assertEqual(report['task_deletion_cached_content'], ['retained-source-denial'])
        cached.assert_called_once_with(client, report, {'ifc': 403, '3ds': 403})
        self.assertFalse(any('/model_3d_glb/' in path and method != 'GET' for method, path, _, _ in calls))

    def test_task_definition_delete_refuses_foreign_task_or_unsettled_execution_before_mutation(self):
        for field in ('created_by', 'tenant_id', 'source', 'execution_owner', 'execution_status'):
            report, client, tasks, history, deleted, _ = self.task_deletion_fixture()
            if field == 'source':
                tasks[31]['source']['source_engine_id'] = 999
            elif field == 'execution_owner':
                history[next(iter(history))]['source_task_id'] = '999'
            elif field == 'execution_status':
                history[next(iter(history))]['status'] = 'running'
            else:
                tasks[31][field] = 999
            with self.subTest(field=field), patch.object(M, 'exact_user_principal', return_value='8'), \
                    self.assertRaises(M.SuiteError):
                M.delete_owned_task_definitions(client, report)
            self.assertEqual(deleted, set())

    def test_task_definition_delete_rejects_history_or_other_task_changes(self):
        for kind in ('history', 'other-task'):
            report, client, tasks, history, deleted, _ = self.task_deletion_fixture()
            original = client.request
            def request(method, path, statuses, body=None):
                response = original(method, path, statuses, body)
                if method == 'DELETE':
                    if kind == 'history':
                        history[next(iter(history))]['status'] = 'failed'
                    else:
                        tasks[31]['enabled'] = False
                return response
            client.request = request
            with self.subTest(kind=kind), patch.object(M, 'exact_user_principal', return_value='8'), \
                    self.assertRaisesRegex(M.SuiteError, 'changed'):
                M.delete_owned_task_definitions(client, report)
            self.assertEqual(deleted, {30})

    def test_task_definition_delete_refuses_duplicate_task_and_wrong_user(self):
        for kind in ('duplicate', 'user'):
            report, client, _, _, deleted, _ = self.task_deletion_fixture()
            if kind == 'duplicate':
                report['browser']['models'][1]['task_id'] = 30
            with self.subTest(kind=kind), patch.object(M, 'exact_user_principal', return_value='9' if kind == 'user' else '8'), \
                    self.assertRaises(M.SuiteError):
                M.delete_owned_task_definitions(client, report)
            self.assertEqual(deleted, set())

    def test_task_delete_allows_only_the_owner_cleanup_observation_clock_to_advance(self):
        for kind in ('clock','business-metadata'):
            report,client,_,_,deleted,_=self.task_deletion_fixture()
            original=client.request
            def request(method,path,statuses,body=None):
                response=original(method,path,statuses,body)
                if '/model_3d_glb/' in path and deleted:
                    if kind=='clock':response.payload['metadata']['model3d_output_lifecycle']['checked_at']='2026-10-23T12:00:00Z'
                    else:response.payload['metadata']['unexpected-business-change']=True
                return response
            client.request=request
            with patch.object(M,'exact_user_principal',return_value='8'),patch.object(M,'verify_physical_objects',side_effect=lambda rows:rows),patch.object(M,'verify_cached_results',return_value=[]):
                if kind=='clock':
                    self.assertEqual(len(M.delete_owned_task_definitions(client,report)),2)
                else:
                    with self.assertRaisesRegex(M.SuiteError,'retained result'):
                        M.delete_owned_task_definitions(client,report)

    def test_product_delete_uses_original_owned_result_after_source_withdrawal(self):
        model, published, detail = self.owned_detail()
        denied = 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee'
        report = {'models': [model], 'browser': {'models': [published]}, 'engine_id': 17, 'tenant_id': 2,
                  'denied_generations': [{'format': model['format'], 'execution_id': denied}]}
        calls = []
        def request(method, path, statuses, body=None):
            calls.append((method, path, statuses, body))
            return SimpleNamespace(payload=detail if statuses == (200,) and method == 'GET' else {})
        with patch.object(M, 'verify_physical_objects', side_effect=lambda rows: rows) as physical:
            result = M.delete_owned_models(SimpleNamespace(request=request), report)
        self.assertEqual(calls, [('GET', '/api/v1/manager/model_3d_glb/20', (200,), None),
                                 ('DELETE', '/api/v1/manager/model_3d_glb/20', (200,), None),
                                 ('GET', '/api/v1/manager/model_3d_glb/20', (404,), None),
                                 ('GET', '/api/v1/manager/model_3d_glb/20/content', (404,), None)])
        self.assertEqual(len(physical.call_args.args[0]), 3)
        self.assertTrue(all(row['exists'] is False for row in result[0]['objects']))
        self.assertTrue(all(denied not in row['object'] for row in result[0]['objects']))

    def test_product_delete_rejects_staging_owned_by_authorization_denied_execution(self):
        for field in ('input_preparations', 'garbage'):
            model, published, detail = self.owned_detail()
            denied = 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee'
            detail['metadata']['model3d_output_lifecycle'].setdefault(field, []).append({'execution_id': denied})
            report = {'models': [model], 'browser': {'models': [published]}, 'engine_id': 17, 'tenant_id': 2,
                      'denied_generations': [{'format': model['format'], 'execution_id': denied}]}
            calls = []
            def request(method, *args):
                calls.append(method)
                return SimpleNamespace(payload=detail)
            with self.subTest(field=field), patch.object(M, 'verify_physical_objects') as physical, \
                    self.assertRaisesRegex(M.SuiteError, 'authorization-denied'):
                M.delete_owned_models(SimpleNamespace(request=request), report)
            self.assertEqual(calls, ['GET'])
            physical.assert_not_called()

    def test_product_delete_keeps_failed_inputs_and_output_watch_in_exact_post_delete_probe(self):
        model, published, detail = self.owned_detail('ifc')
        failed, detail = self.failed_detail(detail, published)
        report = {'models': [model], 'browser': {'models': [published]}, 'engine_id': 17, 'tenant_id': 2,
                  'failed_generation': {'format': 'ifc', 'execution_id': failed}}
        client = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=detail))
        with patch.object(M, 'verify_physical_objects', side_effect=lambda rows: rows) as physical:
            M.delete_owned_models(client, report)
        self.assertEqual(len(physical.call_args.args[0]), 4)
        self.assertEqual(sum(failed in row['object'] for row in physical.call_args.args[0]), 2)

    def test_invalid_ifc_fixture_restores_equal_size_source_on_consumer_failure(self):
        model, _, _ = self.owned_detail('ifc')
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            M.SEED.write_model_samples(root / 'data')
            target = root / 'data/models/ifc/model.ifc'
            original = target.read_bytes()
            with patch.object(M, 'owned_ftp_fixture', return_value=root), self.assertRaisesRegex(RuntimeError, 'synthetic consumer'):
                with M.invalid_ifc_fixture(model):
                    self.assertEqual(len(target.read_bytes()), len(original))
                    self.assertNotEqual(target.read_bytes(), original)
                    raise RuntimeError('synthetic consumer')
            self.assertEqual(target.read_bytes(), original)

    def test_failed_rebuild_uses_formal_execute_and_preserves_old_ready_with_new_input_facts(self):
        model, published, before = self.owned_detail('ifc')
        failed, after = self.failed_detail(before, published)
        report = {'models': [model], 'browser': {'models': [published]}, 'engine_id': 17, 'tenant_id': 2}
        calls, events = [], []
        submitted = False
        def request(method, path, statuses, body=None):
            nonlocal submitted
            calls.append((method, path, statuses, body))
            if method == 'POST':
                submitted = True
                return SimpleNamespace(payload={'execution_id': failed, 'status': 'pending'})
            if '/executions/' in path:
                return SimpleNamespace(payload={'execution_id': failed, 'status': 'failed'})
            return SimpleNamespace(payload=after if submitted else before)
        @contextmanager
        def invalid(source):
            events.append('invalid')
            try:
                yield
            finally:
                events.append('restored')
        with patch.object(M, 'invalid_ifc_fixture', invalid), patch.object(M, 'verify_physical_objects', side_effect=lambda rows: rows) as physical, \
                patch.object(M, 'verify_cached_results', return_value=[{'status': 200}]):
            result = M.verify_failed_generation(SimpleNamespace(request=request), report, 30)
        self.assertEqual(events, ['invalid', 'restored'])
        self.assertEqual([row for row in calls if row[0] == 'POST'], [
            ('POST', '/api/v1/manager/tasks/model_3d_glb_generation/30/execute', (202,),
             {'parameters': {'existing_result_action': 'overwrite'}})])
        self.assertEqual(result['preserved_execution_id'], published['execution_id'])
        self.assertEqual(result['execution_id'], failed)
        self.assertEqual(len(physical.call_args.args[0]), 3)
        self.assertEqual(sum(row['exists'] is True for row in result['objects']), 1)
        self.assertEqual(sum(failed in row['object'] for row in result['objects']), 2)

    def product_profile(self):
        raw = GLB.fixture_glb('ifc')
        return {'platform': 'Linux-x86_64', 'binary': '/opt/addp/model3d-workflow/bin/IfcConvert',
                'binary_version': 'IfcConvert 0.8.4-e8eb5e4', 'binary_sha256': 'a' * 64,
                'operator_sha256': hashlib.sha256((M.Path(__file__).resolve().parents[2] / 'engines/model3d-workflow/operators.py').read_bytes()).hexdigest(),
                'temporary_root_removed': True, 'sentinel_thread_stopped': True,
                'cases': [{'reference_kind': kind, 'center_model': True, 'http_connections': 0, 'http_methods': [],
                           'images': 0, 'textures': 0, 'size': len(raw), 'sha256': hashlib.sha256(raw).hexdigest(),
                           'glb_b64': base64.b64encode(raw).decode()} for kind in ('http', 'fifo')]}

    def product_identity(self, args, **kwargs):
        expression = args[-2]
        return {'{{index .Config.Labels "com.addp.online-runtime"}}': 'ftp-consumer-flow',
                '{{index .Config.Labels "com.addp.online-run-id"}}': 'owned-run', '{{.Image}}': 'sha256:owned',
                '{{.Id}}': 'sha256:owned', '{{.Os}}/{{.Architecture}}': 'linux/amd64',
                '{{json .Config.Cmd}}': '["python","api_server.py"]', '{{.State.Running}}': 'true',
                'rev-parse': 'synthetic-commit'}[expression]

    def test_linux_product_profile_uses_exact_owned_runtime_and_physical_glb_oracle(self):
        with tempfile.TemporaryDirectory() as directory, \
                patch.dict(os.environ, ADDP_ONLINE_TEST='1', ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_TEST_RUN_ID='owned-run'), \
                patch.object(M.subprocess, 'check_output', side_effect=self.product_identity), \
                patch.object(M.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=json.dumps(self.product_profile()))) as invoke:
            report = M.verify_ifc_product_profile(Path(__file__).resolve().parents[2], Path(directory))
            call = invoke.call_args
            self.assertEqual(call.args[0][:7], ['docker', 'exec', '-i', '--workdir', '/app', 'addp-ftp-model3d-runtime', 'python'])
            self.assertEqual(call.args[0][-1], M.IFC_PRODUCT_PROFILE_PROBE)
            self.assertEqual(set(json.loads(call.kwargs['input'])), {'ifc_b64', 'png_b64'})
            self.assertEqual(call.kwargs['timeout'], 60)
            self.assertNotEqual(report['binary_sha256'], report['converter_archive_sha256'])
            self.assertEqual([case['physical_glb']['vertex_count'] for case in report['cases']], [24, 24])
            self.assertTrue(all('glb_b64' not in case for case in report['cases']))
            self.assertEqual(len(list(Path(directory).glob('*.glb'))), 2)
            compile(M.IFC_PRODUCT_PROFILE_PROBE, '<IFC product probe>', 'exec')

    def test_linux_product_profile_rejects_wrong_owner_platform_image_entry_before_exec(self):
        expressions = ['{{index .Config.Labels "com.addp.online-runtime"}}',
                       '{{index .Config.Labels "com.addp.online-run-id"}}', '{{.Image}}',
                       '{{.Os}}/{{.Architecture}}', '{{json .Config.Cmd}}', '{{.State.Running}}']
        for expression in expressions:
            def identity(args, **kwargs):
                return ('["wrong"]' if expression == '{{json .Config.Cmd}}' else 'wrong') if args[-2] == expression else self.product_identity(args, **kwargs)
            with self.subTest(expression=expression), tempfile.TemporaryDirectory() as directory, \
                    patch.dict(os.environ, ADDP_ONLINE_TEST='1', ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_TEST_RUN_ID='owned-run'), \
                    patch.object(M.subprocess, 'check_output', side_effect=identity), patch.object(M.subprocess, 'run') as invoke, \
                    self.assertRaises(M.SuiteError):
                M.verify_ifc_product_profile(Path(__file__).resolve().parents[2], Path(directory))
            invoke.assert_not_called()

    def test_linux_product_profile_fails_native_timeout_and_wrong_external_or_physical_report(self):
        mutations = [lambda report: report['cases'][0].update(http_connections=1),
                     lambda report: report['cases'][0].update(http_methods=['HEAD']),
                     lambda report: report['cases'][0].update(images=1),
                     lambda report: report['cases'][0].update(textures=1),
                     lambda report: report.update(temporary_root_removed=False),
                     lambda report: report.update(sentinel_thread_stopped=False),
                     lambda report: report.update(operator_sha256='b' * 64),
                     lambda report: report['cases'].pop(),
                     lambda report: report['cases'][0].update(sha256='b' * 64)]
        for mutate in mutations:
            report = self.product_profile()
            mutate(report)
            with tempfile.TemporaryDirectory() as directory, \
                    patch.dict(os.environ, ADDP_ONLINE_TEST='1', ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_TEST_RUN_ID='owned-run'), \
                    patch.object(M.subprocess, 'check_output', side_effect=self.product_identity), \
                    patch.object(M.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=json.dumps(report))), \
                    self.assertRaises(M.SuiteError):
                M.verify_ifc_product_profile(Path(__file__).resolve().parents[2], Path(directory))
        for fault in ('timeout', 'nonzero'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory, \
                    patch.dict(os.environ, ADDP_ONLINE_TEST='1', ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_TEST_RUN_ID='owned-run'), \
                    patch.object(M.subprocess, 'check_output', side_effect=self.product_identity), \
                    patch.object(M.subprocess, 'run', side_effect=subprocess.TimeoutExpired('docker exec', 60) if fault == 'timeout' else None,
                                 return_value=SimpleNamespace(returncode=1, stderr='bounded synthetic failure')), \
                    self.assertRaises(M.SuiteError):
                M.verify_ifc_product_profile(Path(__file__).resolve().parents[2], Path(directory))

    def test_exact_catalog_scan_preview_and_download(self):
        client = FakeClient()
        with patch.dict(os.environ, ADDP_ONLINE_TEST_RUN_ID='owned-run'), patch.object(M, 'scan_scope', return_value='scan-owned') as scan:
            report = M.run(client, 2, 17, client.samples, client.model_samples, 30)
        self.assertEqual(len(report['samples']), 3)
        self.assertEqual(report['principal_id'], '8')
        self.assertEqual([model['format'] for model in report['models']], ['ifc', '3ds', 'dae', 'obj', 'stl', 'gltf', 'fbx'])
        self.assertEqual(len([call for call in client.calls if '/downloads/file?' in call[1]]), 3)
        self.assertTrue(all('%25' in sample['locator'] and '&item_id=' in sample['locator'] for sample in report['samples']))
        self.assertEqual(scan.call_args_list[0].args, (client, 17, ['models'], 'basic', 30))
        self.assertEqual(scan.call_args_list[1].args, (client, 17, ['examples'], 'deep', 30))

    def test_model_scope_scan_uses_force_basic_and_rejects_wrong_completion_depth(self):
        identifier = '12345678-1234-4234-8234-123456789abc'
        for observed_depth in ('basic', 'deep'):
            calls = []
            def request(method, path, statuses, body=None):
                calls.append((method, path, statuses, body))
                return SimpleNamespace(payload={'execution_id': identifier} if method == 'POST' else
                                       {'execution_id': identifier, 'status': 'success', 'scan_context': {'scan_depth': observed_depth}})
            client = SimpleNamespace(request=request)
            for empty in (None, []):
                with self.assertRaises(M.SuiteError):
                    M.scan_scope(client, 17, empty, 'basic', 30)
            self.assertFalse(calls)
            if observed_depth == 'basic':
                self.assertEqual(M.scan_scope(client, 17, ['models/3ds'], 'basic', 30), identifier)
            else:
                with self.assertRaises(M.SuiteError):
                    M.scan_scope(client, 17, ['models/3ds'], 'basic', 30)
            self.assertEqual(calls[0], ('POST', '/api/v1/meta/scan/run/manual', (201,), {
                'engine_id': 17, 'catalog_paths': ['models/3ds'], 'scan_depth': 'basic', 'trigger_type': 'manual', 'force': True}))

    def test_rejects_admin_write_capability_and_corrupt_download(self):
        for fault in ('admin', 'write', 'bad_download'):
            with self.subTest(fault=fault):
                client = FakeClient()
                setattr(client, fault, True)
                with patch.object(M, 'scan_scope', return_value='scan'), self.assertRaises((M.SuiteError, M.SUPPORT.SuiteError)):
                    M.run(client, 2, 17, client.samples, client.model_samples, 30)

    def test_changed_or_partial_preview_and_schema_are_rejected(self):
        mutations = (lambda p: p['data']['rows'].pop(), lambda p: p['data']['rows'][0].update(name='wrong'), lambda p: p['data']['rows'][0].update(amount='100.26'), lambda p: p['data'].update(total=4), lambda p: p['data']['rows'][0].update(id=1.5))
        for mutate in mutations:
            value = preview()
            mutate(value)
            with self.assertRaises(M.SuiteError):
                M.validate_preview(value)
        client = FakeClient()
        client.items[0]['attributes']['type_info']['table']['fields'].pop()
        with self.assertRaises(M.SuiteError):
            M.validate_item(client.items[0], client.samples[0])

    def test_catalog_scan_button_matches_initial_and_completed_scope_labels(self):
        repository = Path(__file__).resolve().parents[2]
        browser = (repository / 'console/frontend/e2e/online/ftp-consumer-flow.spec.js').read_text()
        selector = re.search(r"examples\.getByRole\('button', \{ name: /(.+?)/([a-z]*) \}\)", browser)
        self.assertIsNotNone(selector, 'the catalog row must expose its real UI scan action')
        action = re.compile(selector[1], re.IGNORECASE if 'i' in selector[2] else 0)
        for language in ('zh-cn', 'en'):
            messages = json.loads((repository / f'meta/frontend/src/i18n/{language}.json').read_text())['meta']['scan']
            for state, key in (('pending', 'scan'), ('completed', 'rescan')):
                with self.subTest(language=language, state=state):
                    self.assertIsNotNone(action.fullmatch(messages[key]), messages[key])
            self.assertIsNone(action.fullmatch(messages['batchScan']))

    def test_browser_must_prove_identity_ui_scan_all_previews_and_download_hashes(self):
        expected = {'run_id': 'owned', 'engine_id': 17, 'tenant_id': 2, 'principal_id': '8', 'samples': [{'format': 'csv', 'item_id': 1, 'size': 3, 'sha256': 'a' * 64}]}
        client = FakeClient()
        expected['models'] = M.prepare_models(client.items, 17, client.model_samples)
        proof = {key: expected[key] for key in ('run_id', 'engine_id', 'tenant_id', 'principal_id')}
        proof.update(meta_ui_scan=True, previews=3, downloads=copy.deepcopy(expected['samples']))
        expected['direct_glb'] = M.prepare_models(client.items,17,client.model_samples,('glb',))[0]
        proof['models'] = []
        with tempfile.TemporaryDirectory() as directory:
            artifacts = Path(directory)
            source=expected['direct_glb']
            raw=(Path(__file__).resolve().parents[2]/'business/fixtures/manager/addp_online_model_fixture.glb').read_bytes()
            (artifacts/'ftp-glb-direct.glb').write_bytes(raw)
            (artifacts/'ftp-glb-direct.png').write_bytes(b'unit placeholder; browser owns real PNG')
            proof['direct_glb']={'format':'glb','item_id':source['item_id'],'size':source['size'],'sha256':source['sha256'],
                'rendered':True,'user_bearer':True,'cookie_sent':False,'ticket_sent':False,'generation_requests':0,
                'range':{'status':206,'size':4,'sha256':hashlib.sha256(raw[4:8]).hexdigest(),'content_range':f'bytes 4-7/{len(raw)}'},
                'source_download':source_download_proof(source,artifacts)}
            for source in expected['models']:
                raw = multi_material_obj_glb() if source['format'] in {'obj','gltf'} else stl_glb() if source['format']=='stl' else GLB.fixture_glb(source['format'])
                (artifacts / f"ftp-{source['format']}.glb").write_bytes(raw)
                proof['models'].append({'format': source['format'], 'item_id': source['item_id'],
                                        'task_id': 10, 'execution_id': 'owned-execution', 'result_id': 20,
                                        'size': len(raw), 'sha256': hashlib.sha256(raw).hexdigest(),
                                        'source_download': source_download_proof(source, artifacts), 'rendered': True,
                                        'reopened': True, 'cached_without_execution': True})
                if source['format']=='fbx':
                    proof['models'][-1]['source_range']={'status':206,'size':4,'sha256':hashlib.sha256(b'ara ').hexdigest(),'content_range':f"bytes 4-7/{source['size']}"}
                if source['format'] == 'stl':
                    proof['models'][-1]['basic_preview'] = {'status':200,'size':source['size'],'sha256':source['sha256'],
                        'rendered':True,'user_bearer':True,'cookie_sent':False,'ticket_sent':False,'generation_requests':0}
                    (artifacts / f"ftp-{source['format']}-basic-source.{source['format']}").write_bytes((Path(__file__).resolve().parents[2] / f"business/fixtures/manager/addp_online_model_fixture.{source['format']}").read_bytes())
                    (artifacts / f"ftp-{source['format']}-basic.png").write_bytes(b'unit proof placeholder; real browser owns PNG')
            M.validate_browser_report(proof, expected, artifacts)
            for key, value in (('principal_id', 'another'), ('meta_ui_scan', False), ('downloads', []), ('previews', 2), ('models', []), ('direct_glb', {})):
                changed = {**proof, key: value}
                with self.assertRaises(M.SuiteError):
                    M.validate_browser_report(changed, expected, artifacts)
            for field, value in (('item_id', 99), ('reopened', False), ('cached_without_execution', False), ('source_download', {})):
                changed = copy.deepcopy(proof)
                changed['models'][0][field] = value
                with self.assertRaises(M.SuiteError):
                    M.validate_browser_report(changed, expected, artifacts)

            # Even a matching report checksum cannot turn arbitrary bytes or a
            # different texture into a physically verified model.
            for raw in (b'glTFinvalid', GLB.fixture_glb('3ds', texture_png=b'not-a-png')):
                changed = copy.deepcopy(proof)
                (artifacts / 'ftp-3ds.glb').write_bytes(raw)
                changed['models'][1].update(size=len(raw), sha256=hashlib.sha256(raw).hexdigest())
                with self.assertRaises(M.SuiteError):
                    M.validate_browser_report(changed, expected, artifacts)


    def test_stl_oracle_rejects_external_resources_wrong_indices_scene_and_transforms(self):
        self.assertEqual(M.validate_stl_glb(stl_glb())['bounds'], {'min':[0.,0.,0.], 'max':[2.,1.,0.]})
        for mutate in (
            lambda doc: doc.update(images=[{'uri':'outside.png'}]),
            lambda doc: doc['buffers'][0].update(uri='outside.bin'),
            lambda doc: doc['accessors'][0].update(count=6),
            lambda doc: doc['meshes'][0]['primitives'][0].update(indices=0),
            lambda doc: doc['nodes'][0].update(mesh=1),
            lambda doc: doc['nodes'][0].update(translation=[1,0,0]),
            lambda doc: doc['nodes'][0].update(matrix=[1,0,0,0,0,1,0,0,0,0,1,0,1,0,0,1]),
            lambda doc: doc['nodes'][0].update(children=[0]),
            lambda doc: doc['scenes'][0].update(nodes=[0,0]),
            lambda doc: doc['scenes'][0].update(nodes=[]),
        ):
            with self.subTest(mutate=mutate), self.assertRaises((M.SuiteError, M.MODEL.SuiteError)):
                M.validate_stl_glb(stl_glb(mutate))

    def test_all_raw_source_exits_deny_before_grant_and_after_revocation(self):
        client = FakeClient()
        report = {'engine_id':17,'models':M.prepare_models(client.items,17,client.model_samples)}
        fixture = Path(__file__).resolve().parents[2] / 'business/fixtures/manager'
        pinned = {M.model_scope(relative):name for _,relative,name in M.SEED.MODEL_SAMPLE_FILES}
        for status in (403,200,403):
            calls = []
            def request(method, url, statuses, *, raw_response=False):
                calls.append((method,url,statuses,raw_response))
                self.assertEqual(statuses,(status,))
                self.assertEqual(raw_response,status==200)
                parsed = urlsplit(url)
                if status == 403: return SimpleNamespace(payload={'error':'source permission denied','error_code':'forbidden'})
                if parsed.path.endswith('/downloads/file'):
                    model = next(model for model in report['models'] if model['locator']==parse_qs(parsed.query)['locator'][0])
                    with tempfile.TemporaryDirectory() as directory:
                        proof = source_download_proof(model, Path(directory))
                        return SimpleNamespace(payload=(Path(directory)/proof['artifact']).read_bytes())
                path = (parse_qs(parsed.query)['storage_ref'][0] if parsed.path.endswith('/storage-stream') else unquote(parsed.path.split('/items/',1)[1].split('/',1)[1]))
                return SimpleNamespace(payload=(fixture/pinned[path]).read_bytes())
            result = M.verify_raw_model_reads(SimpleNamespace(request=request), report, status)
            self.assertEqual(len(result),sum(len(model['composition'])*2+1 for model in report['models']))
            self.assertEqual({row['format'] for row in result},{'ifc','3ds','dae','obj','stl','gltf','fbx'})
            self.assertEqual({row['exit'] for row in result},{'stream','asset','download'})
            self.assertTrue(all(row['status']==status for row in result))
            self.assertNotIn('addp_at_',json.dumps(result))
        for payload in ({'error':'denied','data':'leaked'}, {'error':'policy','error_code':'security_protection_required'}, b'private bytes'):
            with self.subTest(payload=payload), self.assertRaises(M.SuiteError):
                M.verify_raw_model_reads(SimpleNamespace(request=lambda *a,**kw:SimpleNamespace(payload=payload)),report,403)
        with self.assertRaises(M.SuiteError):
            M.verify_raw_model_reads(SimpleNamespace(request=lambda *a,**kw:SimpleNamespace(payload=b'changed')),report,200)

    def test_logical_source_download_rejects_incomplete_duplicate_extra_or_corrupt_members(self):
        source = M.prepare_models(FakeClient().items, 17, model_samples())[1]
        fixture = Path(__file__).resolve().parents[2] / 'business/fixtures/manager'
        model = (fixture / 'addp_online_model_fixture.3ds').read_bytes()
        png = (fixture / 'addp_online_exchange_texture.png').read_bytes()
        valid = [('model.3ds', model), ('texture.png', png)]
        with tempfile.TemporaryDirectory() as directory:
            artifacts = Path(directory)
            proof = source_download_proof(source, artifacts, valid)
            M.validate_source_download(proof, source, artifacts)
            for entries in (valid[:1], valid[1:], valid + [valid[0]], valid + [('extra.txt', b'extra')],
                            [('model.3ds', model[:-1]), valid[1]],
                            [valid[0], ('texture.png', png[:-1] + b'!')],
                            [('models/model.3ds', model), valid[1]],
                            [('model.3ds/', model), valid[1]]):
                with self.subTest(members=[name for name, _ in entries]):
                    bad = source_download_proof(source, artifacts, entries)
                    with self.assertRaises(M.SuiteError):
                        M.validate_source_download(bad, source, artifacts)
            for field, value in (('status', 201), ('size', True), ('sha256', '0' * 64),
                                 ('artifact', '../elsewhere.zip'), ('content_type', 'application/octet-stream'),
                                 ('content_disposition', 'attachment; filename="model.3ds"')):
                proof = source_download_proof(source, artifacts, valid)
                bad = {**proof, field: value}
                (artifacts / 'ftp-3ds-source.json').write_text(json.dumps(bad))
                with self.subTest(field=field), self.assertRaises(M.SuiteError):
                    M.validate_source_download(bad, source, artifacts)
            proof = source_download_proof(source, artifacts, valid)
            (artifacts / proof['artifact']).write_bytes(b'not a ZIP')
            proof.update(size=9, sha256=hashlib.sha256(b'not a ZIP').hexdigest())
            (artifacts / 'ftp-3ds-source.json').write_text(json.dumps(proof))
            with self.assertRaisesRegex(M.SuiteError, 'invalid or corrupt'):
                M.validate_source_download(proof, source, artifacts)

    def test_logical_source_zip_reports_flattened_obj_members_without_masking_the_cause(self):
        source = next(row for row in M.prepare_models(FakeClient().items, 17, model_samples()) if row['format'] == 'obj')
        fixture = Path(__file__).resolve().parents[2] / 'business/fixtures/manager'
        flattened = [('model.obj', (fixture / 'addp_online_multi_material.obj').read_bytes()),
                     ('paint red.mtl', (fixture / 'addp_online_multi_material_red.mtl').read_bytes()),
                     ('paint blue.mtl', (fixture / 'addp_online_multi_material_blue.mtl').read_bytes()),
                     ('color.png', (fixture / 'addp_online_obj_red.png').read_bytes()),
                     ('color-2.png', (fixture / 'addp_online_obj_blue.png').read_bytes())]
        with tempfile.TemporaryDirectory() as directory:
            artifacts = Path(directory)
            proof = source_download_proof(source, artifacts, flattened)
            with self.assertRaisesRegex(M.SuiteError, 'must contain exactly the confirmed primary and dependencies'):
                M.validate_source_download(proof, source, artifacts)

    def test_basic_ifc_accepts_single_identity_without_fabricated_deep_metadata(self):
        client = FakeClient()
        item = next(row for row in client.items if row['full_name'] == 'models/ifc/model.ifc')
        self.assertNotIn('format_info', item['attributes'])
        self.assertNotIn('refs', item['attributes']['item'])
        models = M.prepare_models(client.items, 17, client.model_samples)
        model, = [row for row in models if row['format'] == 'ifc']
        self.assertEqual(model['composition'], [{'path': item['full_name'], 'role': 'model',
                                                 'required': True, 'primary': True}])
        item['attributes']['format_info'] = {'ifc': {'schema': 'IFC4'}}
        self.assertEqual(M.prepare_models(client.items, 17, client.model_samples), models)

    def test_basic_ifc_keeps_strict_identity_and_composition_boundaries(self):
        mutations = [lambda item: item.update(id='4'),
                     lambda item: item.update(engine_id=18),
                     lambda item: item.update(fingerprint='a' * 64),
                     lambda item: item['attributes']['item'].update(layout='multi'),
                     lambda item: item['attributes']['storage'].update(physical_path='models/other.ifc'),
                     lambda item: item['attributes']['item'].update(refs=[
                         {'path': 'models/ifc/other.ifc', 'role': 'model', 'required': True, 'primary': True}])]
        for mutate in mutations:
            client = FakeClient()
            item = next(row for row in client.items if row['full_name'] == 'models/ifc/model.ifc')
            mutate(item)
            with self.subTest(mutation=mutations.index(mutate)), self.assertRaises(M.SuiteError):
                M.prepare_models(client.items, 17, client.model_samples)

    def test_3ds_requires_complete_native_structure_and_exact_texture_declarations(self):
        for kind in ('3ds', 'dae'):
            mutations = [lambda item: item['attributes'].pop('format_info'),
                         lambda item: item['attributes']['format_info'].pop(kind),
                         lambda item: item['attributes']['format_info'][kind].pop('scan_complete'),
                         lambda item: item['attributes']['format_info'][kind].update(scan_complete=False),
                         lambda item: item['attributes']['format_info'][kind].update(scan_complete=1),
                         lambda item: item['attributes']['format_info'][kind].pop('texture_refs'),
                         lambda item: item['attributes']['format_info'][kind].update(texture_refs=[])]
            for index, mutate in enumerate(mutations):
                client = FakeClient()
                mutate(next(row for row in client.items if row['full_name'] == f'models/{kind}/model.{kind}'))
                with self.subTest(mutation=index), self.assertRaises(M.SuiteError):
                    M.prepare_models(client.items, 17, client.model_samples)

    def test_model_metadata_rejects_incomplete_expanded_or_changed_composition(self):
        for kind in ('3ds', 'dae'):
            mutations = [lambda item: item['attributes']['format_info'][kind].update(scan_complete=False),
                         lambda item: item['attributes']['format_info'][kind].update(texture_refs=['TEXTURE.PNG']),
                         lambda item: item['attributes']['item']['refs'].pop(),
                         lambda item: item['attributes']['item']['refs'].append({'path': 'models/3ds/other.png', 'role': 'texture_2', 'required': True}),
                         lambda item: item['attributes']['item']['refs'][1].update(path='models/other/texture.png'),
                         lambda item: item['attributes']['item'].update(layout='multi'),
                         lambda item: item['attributes']['storage'].update(physical_path='models/wrong.3ds'),
                         lambda item: item.update(engine_id=18),
                         lambda item: item.update(fingerprint='a' * 64),
                         lambda item: item['attributes']['item']['refs'][1].update(required=1)]
            for mutate in mutations:
                client = FakeClient()
                mutate(next(row for row in client.items if row['full_name'] == f'models/{kind}/model.{kind}'))
                with self.assertRaises(M.SuiteError):
                    M.prepare_models(client.items, 17, client.model_samples)
            client = FakeClient()
            for samples in (client.model_samples[:2], client.model_samples + client.model_samples[:1]):
                with self.assertRaises(M.SuiteError):
                    M.prepare_models(client.items, 17, samples)
            changed = copy.deepcopy(client.model_samples)
            changed[0]['sha256'] = 'a' * 64
            with self.assertRaises(M.SuiteError):
                M.prepare_models(client.items, 17, changed)

    def test_browser_process_does_not_inherit_preparer_credentials(self):
        with tempfile.TemporaryDirectory() as directory:
            observations = {}

            def browser_command(args, *, cwd, env):
                observations['engine_credential'] = 'ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN' in env
                observations['source_credential'] = 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN' in env
                observations['consumer_token'] = 'ADDP_ONLINE_TEST_USER_ACCESS_TOKEN' in env
                observations['consumer_login'] = (env.get('ADDP_ONLINE_TEST_USER_USERNAME'), env.get('ADDP_ONLINE_TEST_USER_PASSWORD'))
                Path(env['ADDP_ONLINE_FTP_BROWSER_REPORT']).write_text('{}')
                return SimpleNamespace(returncode=0)

            with patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=directory,
                            ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN='engine-test-token',
                            ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='source-test-token',
                            ADDP_ONLINE_TEST_USER_USERNAME='test-reader', ADDP_ONLINE_TEST_USER_PASSWORD='test-login',
                            ADDP_ONLINE_TEST_USER_ACCESS_TOKEN='consumer-test-token'), \
                    patch.object(M.subprocess, 'run', side_effect=browser_command), \
                    patch.object(M, 'validate_browser_report') as validate:
                M.run_browser({'run_id': 'owned-run'})
            self.assertFalse(observations['engine_credential'])
            self.assertFalse(observations['source_credential'])
            self.assertFalse(observations['consumer_token'])
            self.assertEqual(observations['consumer_login'], ('test-reader', 'test-login'))
            validate.assert_called_once_with({}, {'run_id': 'owned-run'}, Path(directory))

    def test_model_grants_use_distinct_user_and_server_snapshot_then_revoke_exact_commands(self):
        consumer = FakeClient()
        report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                  'models': M.prepare_models(consumer.items, 17, consumer.model_samples)}
        issuer = FakeSourceIssuer(report)
        authorization = M.ModelSourceAuthorization(issuer, consumer, report)
        receipts = [authorization.grant(model) for model in report['models']]
        self.assertEqual(len(receipts), 7)
        commands = [body for method, path, body in issuer.calls if path.endswith('/access_grants')]
        self.assertEqual([body['recipient_id'] for body in commands], ['8'] * len(report['models']))
        for body in commands:
            self.assertNotIn('direct_permission_source', body)
            self.assertEqual(body['catalog_path']['segments'][-1]['term'], 'file')
            self.assertNotIn('file_composition', body)
            self.assertNotIn('actor_principal_id', body)
        with self.assertRaises(M.SuiteError):
            authorization.revoke('unowned-command')
        deny = authorization.deny(report['models'][1])
        deny_body = next(body for _, path, body in issuer.calls if path.endswith('/access_denies'))
        self.assertNotIn('expected_boundary_hash', deny_body)
        self.assertNotIn('file_composition', deny_body)
        self.assertEqual(deny_body['item_fingerprint'], report['models'][1]['fingerprint'])
        with self.assertRaises(M.SuiteError):
            authorization.release('unowned-deny')
        authorization.release(deny)
        self.assertEqual(issuer.release_statuses, (200,))
        authorization.revoke(receipts[1]['request_id'])
        receipts.append(authorization.grant(report['models'][1]))
        self.assertNotIn('direct_permission_version', [body for _, path, body in issuer.calls if path.endswith('/access_grants')][-1])
        authorization.cleanup()
        self.assertEqual(authorization.grants, [])
        self.assertEqual(issuer.revoke_statuses, (200,))
        self.assertEqual({path.split('/')[-2] for _, path, _ in issuer.calls if path.endswith('/revoke')},
                         {row['request_id'] for row in receipts})

    def test_model_grants_accept_canonical_padded_dependency_before_primary(self):
        consumer = FakeClient()
        report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                  'models': M.prepare_models(consumer.items, 17, consumer.model_samples)}
        model = report['models'][1]
        model['composition'][1]['path'] = 'models/3ds/ tex.png   '
        issuer = FakeSourceIssuer(report)
        authorization = M.ModelSourceAuthorization(issuer, consumer, report)
        facts = authorization.facts(model)
        refs = facts['boundary']['file_composition']['refs']
        self.assertEqual([ref['target']['segments'][-1]['name'] for ref in refs],
                         [' tex.png   ', 'model.3ds'])
        self.assertEqual([ref['primary'] for ref in refs], [False, True])
        authorization.grant(model)
        body = next(body for _, path, body in issuer.calls if path.endswith('/access_grants'))
        self.assertNotIn('file_composition', body)
        self.assertEqual(body['catalog_path'], M.file_target(17, model['full_name']))
        self.assertEqual(body['expected_boundary_hash'], facts['boundary_hash'])

    def test_model_grants_reject_changed_or_noncanonical_padded_system_facts_before_write(self):
        mutations = [
            lambda refs: refs.reverse(),
            lambda refs: refs.pop(0),
            lambda refs: refs.append(copy.deepcopy(refs[0])),
            lambda refs: refs[0]['target']['segments'][-1].update(name='tex.png'),
            lambda refs: refs[0]['target']['segments'][-1].update(name='another.png'),
            lambda refs: refs[0].update(role='model'),
            lambda refs: refs[0].update(required=False),
            lambda refs: refs[0].update(primary=True),
        ]
        for mutate in mutations:
            with self.subTest(mutation=mutate):
                consumer = FakeClient()
                report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                          'models': M.prepare_models(consumer.items, 17, consumer.model_samples)}
                model = report['models'][1]
                model['composition'][1]['path'] = 'models/3ds/ tex.png   '
                issuer = FakeSourceIssuer(report)
                issuer.mutate_facts = lambda facts: mutate(facts['boundary']['file_composition']['refs'])
                authorization = M.ModelSourceAuthorization(issuer, consumer, report)
                with self.assertRaises(M.SuiteError):
                    authorization.grant(model)
                self.assertFalse(any(path.endswith('/access_grants') for _, path, _ in issuer.calls))

    def test_model_grants_reject_incomplete_or_expanded_system_facts_before_any_write(self):
        mutations = [lambda facts: facts.update(basis_state='incomplete'),
                     lambda facts: facts.update(item_fingerprint='b' * 64),
                     lambda facts: facts.update(boundary_hash='invalid'),
                     lambda facts: facts['boundary']['file_composition']['refs'].pop(),
                     lambda facts: facts['boundary'].update(native_target=M.file_target(17, 'models/ifc/model.ifc'))]
        for mutate in mutations:
            consumer = FakeClient()
            report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                      'models': M.prepare_models(consumer.items, 17, consumer.model_samples)}
            issuer = FakeSourceIssuer(report)
            issuer.mutate_facts = mutate
            authorization = M.ModelSourceAuthorization(issuer, consumer, report)
            with self.assertRaises(M.SuiteError):
                authorization.grant(report['models'][1])
            self.assertFalse(any(path.endswith('/access_grants') for _, path, _ in issuer.calls))
        issuer = FakeSourceIssuer(report)
        issuer.principal = '8'
        with self.assertRaises(M.SuiteError):
            M.ModelSourceAuthorization(issuer, consumer, report)

    def test_grant_preparation_respects_one_active_stable_relation(self):
        consumer = FakeClient()
        report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                  'models': M.prepare_models(consumer.items, 17, consumer.model_samples)}
        issuer = FakeSourceIssuer(report)
        authorization = M.ModelSourceAuthorization(issuer, consumer, report)
        first = authorization.grant(report['models'][1])
        with self.assertRaisesRegex(M.SuiteError, 'engine_access_grant_relation_exists'):
            authorization.grant(report['models'][1])
        authorization.revoke(first['request_id'])
        second = authorization.grant(report['models'][1])
        self.assertNotEqual(first['request_id'], second['request_id'])
        self.assertEqual(len(issuer.grants), 1)
        authorization.cleanup()
        self.assertEqual(issuer.grants, {})

    def test_unknown_model_grant_write_is_tracked_and_cleaned_by_its_original_command(self):
        consumer = FakeClient()
        report = {'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                  'models': M.prepare_models(consumer.items, 17, consumer.model_samples)}
        issuer = FakeSourceIssuer(report)
        issuer.unknown_write = True
        authorization = M.ModelSourceAuthorization(issuer, consumer, report)
        with self.assertRaises(M.SuiteError):
            authorization.grant(report['models'][0])
        self.assertEqual(len(authorization.grants), 1)
        original = authorization.grants[0]
        authorization.cleanup()
        self.assertEqual(authorization.grants, [])
        self.assertEqual(issuer.revoke_statuses, (200, 404))
        self.assertTrue(any(path.endswith('/' + original + '/revoke') for _, path, _ in issuer.calls))

    def test_withdrawal_checks_actual_cached_content_with_same_qualified_user(self):
        consumer = FakeClient()
        report = {'tenant_id': 2, 'principal_id': '8', 'browser': {'models': [
            {'format': 'ifc', 'result_id': 20}, {'format': '3ds', 'result_id': 21}]}}
        original = consumer.request
        requests = []

        def request(method, path, expected, body=None, *, raw_response=False):
            if '/model_3d_glb/' in path:
                requests.append((method, path, expected))
                return SimpleNamespace(payload={'error': 'source denied'})
            return original(method, path, expected, body)

        with patch.object(consumer, 'request', side_effect=request):
            self.assertEqual(M.verify_cached_results(consumer, report, {'ifc': 403, '3ds': 403}), [
                {'format': 'ifc', 'result_id': 20, 'status': 403},
                {'format': '3ds', 'result_id': 21, 'status': 403}])
        self.assertEqual(requests, [('GET', '/api/v1/manager/model_3d_glb/20/content', (403,)),
                                    ('GET', '/api/v1/manager/model_3d_glb/21/content', (403,))])
        changed = copy.deepcopy(report)
        changed['principal_id'] = '9'
        with self.assertRaises(M.SuiteError):
            M.verify_cached_results(consumer, changed, {'ifc': 403, '3ds': 403})

    def test_source_withdrawal_does_not_count_security_failure_or_leaked_data_as_source_denial(self):
        consumer = FakeClient()
        original = consumer.request
        report = {'tenant_id': 2, 'principal_id': '8', 'browser': {'models': [{'format': 'ifc', 'result_id': 20}]}}
        for payload in ({'error': 'protection pending', 'error_code': 'security_protection_required'},
                        {'error': 'source denied', 'data': {'private': 'unexpected'}}):
            def request(method, path, statuses, body=None, **kwargs):
                return SimpleNamespace(payload=payload) if '/model_3d_glb/' in path else original(method, path, statuses, body)
            with patch.object(consumer, 'request', side_effect=request), self.assertRaises(M.SuiteError):
                M.verify_cached_results(consumer, report, {'ifc': 403})

    def test_deny_control_keeps_other_model_readable_and_release_restores_exact_bytes(self):
        consumer = FakeClient()
        binaries = {kind: GLB.fixture_glb(kind) for kind in ('ifc', '3ds')}
        models = [{'format': kind, 'result_id': 20 + i, 'size': len(binaries[kind]),
                   'sha256': hashlib.sha256(binaries[kind]).hexdigest()} for i, kind in enumerate(('ifc', '3ds'))]
        report = {'tenant_id': 2, 'principal_id': '8', 'browser': {'models': models}}
        original = consumer.request

        def request(method, path, expected, body=None, *, raw_response=False):
            if '/model_3d_glb/' in path:
                kind = 'ifc' if '/20/' in path else '3ds'
                return SimpleNamespace(payload=binaries[kind] if raw_response else {'error': 'source denied'})
            return original(method, path, expected, body)

        with patch.object(consumer, 'request', side_effect=request):
            self.assertEqual([row['status'] for row in M.verify_cached_results(consumer, report, {'ifc': 200, '3ds': 403})], [200, 403])
            self.assertEqual([row['status'] for row in M.verify_cached_results(consumer, report, {'ifc': 200, '3ds': 200})], [200, 200])
            binaries['3ds'] = b'changed'
            with self.assertRaises(M.SuiteError):
                M.verify_cached_results(consumer, report, {'ifc': 200, '3ds': 200})

    def test_composition_fixture_changes_only_owned_declared_file_and_restores_on_failure(self):
        client = FakeClient()
        model = M.prepare_models(client.items, 17, client.model_samples)[1]
        class ExpectedConsumerFailure(Exception):
            pass
        for fail in (False, True):
            with self.subTest(fail=fail), tempfile.TemporaryDirectory() as directory:
                root = Path(directory).resolve()
                M.SEED.write_model_samples(root / 'data')
                name = 'addp-ftp-123456abcdef'
                (root / 'state.json').write_text(json.dumps({'name': name, 'label': 'org.addp.ftp.owner=' + name}))
                container = {'State': {'Running': True}, 'Config': {'Labels': {'org.addp.ftp.owner': name}},
                             'Mounts': [{'Source': str(root / 'data'), 'Destination': '/srv/sftpgo/data', 'RW': False}]}
                main = root / 'data/models/3ds/model.3ds'
                original = main.read_bytes()
                with patch.dict(os.environ, ADDP_FTP_ADMISSION_DIR=directory, ADDP_ONLINE_SECRET_DIR=directory), \
                        patch.object(M.subprocess, 'run', return_value=SimpleNamespace(stdout=json.dumps([container]))) as inspect:
                    try:
                        with M.changed_texture_fixture(model) as changed:
                            self.assertEqual(main.read_bytes(), original.replace(b'texture.png', b' tex.png   '))
                            self.assertEqual(changed['fingerprint'], model['fingerprint'])
                            self.assertEqual(changed['item_id'], model['item_id'])
                            self.assertNotEqual(changed['sha256'], model['sha256'])
                            self.assertEqual(changed['composition'][1]['path'], 'models/3ds/ tex.png   ')
                            self.assertEqual((main.parent / ' tex.png   ').read_bytes(), (main.parent / 'texture.png').read_bytes())
                            if fail:
                                raise ExpectedConsumerFailure('synthetic consumer failure')
                    except ExpectedConsumerFailure:
                        self.assertTrue(fail)
                    self.assertEqual(main.read_bytes(), original)
                    self.assertFalse((main.parent / ' tex.png   ').exists())
                    inspect.assert_called_once_with(['docker', 'inspect', name], check=True, capture_output=True, text=True)

    def test_composition_fixture_rejects_foreign_mount_links_and_existing_texture(self):
        client = FakeClient()
        model = M.prepare_models(client.items, 17, client.model_samples)[1]
        for fault in ('foreign_label', 'writable', 'wrong_mount', 'link', 'preexisting'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                root = Path(directory).resolve()
                M.SEED.write_model_samples(root / 'data')
                name = 'addp-ftp-123456abcdef'
                (root / 'state.json').write_text(json.dumps({'name': name, 'label': 'org.addp.ftp.owner=' + name}))
                container = {'State': {'Running': True}, 'Config': {'Labels': {'org.addp.ftp.owner': name}},
                             'Mounts': [{'Source': str(root / 'data'), 'Destination': '/srv/sftpgo/data', 'RW': False}]}
                main = root / 'data/models/3ds/model.3ds'
                original = main.read_bytes()
                replacement = main.parent / ' tex.png   '
                if fault == 'foreign_label':
                    container['Config']['Labels']['org.addp.ftp.owner'] = 'foreign'
                elif fault == 'writable':
                    container['Mounts'][0]['RW'] = True
                elif fault == 'wrong_mount':
                    container['Mounts'][0]['Source'] = str(root / 'other')
                elif fault == 'link':
                    main.rename(main.with_name('other.3ds'))
                    main.symlink_to('other.3ds')
                else:
                    replacement.write_bytes(b'foreign')
                with patch.dict(os.environ, ADDP_FTP_ADMISSION_DIR=directory, ADDP_ONLINE_SECRET_DIR=directory), \
                        patch.object(M.subprocess, 'run', return_value=SimpleNamespace(stdout=json.dumps([container]))), \
                        self.assertRaises((M.SuiteError, FileExistsError)):
                    with M.changed_texture_fixture(model):
                        self.fail('unsafe fixture must not yield')
                self.assertEqual(main.read_bytes(), original)
                if fault == 'preexisting':
                    self.assertEqual(replacement.read_bytes(), b'foreign')

    def test_composition_fixture_cleans_owned_preparation_failures_before_yield(self):
        client = FakeClient()
        model = M.prepare_models(client.items, 17, client.model_samples)[1]
        for fault in ('texture-write', 'texture-chmod', 'main-chmod', 'replace'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                root = Path(directory).resolve()
                M.SEED.write_model_samples(root / 'data')
                name = 'addp-ftp-123456abcdef'
                (root / 'state.json').write_text(json.dumps({'name': name, 'label': 'org.addp.ftp.owner=' + name}))
                container = {'State': {'Running': True}, 'Config': {'Labels': {'org.addp.ftp.owner': name}},
                             'Mounts': [{'Source': str(root / 'data'), 'Destination': '/srv/sftpgo/data', 'RW': False}]}
                main = root / 'data/models/3ds/model.3ds'
                original = main.read_bytes()
                fdopen, chmod, replace = M.os.fdopen, M.os.fchmod, M.os.replace
                counts = []

                def fchmod(*args):
                    counts.append(True)
                    if fault == 'texture-chmod' or (fault == 'main-chmod' and len(counts) == 2):
                        raise OSError('synthetic chmod failure')
                    return chmod(*args)

                @contextmanager
                def broken_stream(*args):
                    with fdopen(*args) as stream:
                        class Writer:
                            def write(self, content):
                                stream.write(content[:3])
                                stream.flush()
                                raise OSError('synthetic partial texture write')
                            def fileno(self):
                                return stream.fileno()
                        yield Writer()

                with patch.dict(os.environ, ADDP_FTP_ADMISSION_DIR=directory, ADDP_ONLINE_SECRET_DIR=directory), \
                        patch.object(M.subprocess, 'run', return_value=SimpleNamespace(stdout=json.dumps([container]))), \
                        patch.object(M.os, 'fdopen', broken_stream if fault == 'texture-write' else fdopen), \
                        patch.object(M.os, 'fchmod', side_effect=fchmod), \
                        patch.object(M.os, 'replace', side_effect=OSError('synthetic replace failure') if fault == 'replace' else replace), \
                        self.assertRaises(OSError):
                    with M.changed_texture_fixture(model):
                        self.fail('failed preparation must not yield')
                self.assertEqual(main.read_bytes(), original)
                self.assertEqual(sorted(path.name for path in main.parent.iterdir()), ['model.3ds', 'texture.png'])

    def test_composition_rule_matrix_rechecks_old_deny_then_old_grant_and_stale_cache(self):
        client = FakeClient()
        report = {'engine_id': 17, 'models': M.prepare_models(client.items, 17, client.model_samples)}
        source = report['models'][1]
        report['source_authorizations'] = [{'item_fingerprint': source['fingerprint'], 'request_id': 'grant-A'}]
        changed = copy.deepcopy(source)
        changed['composition'][1]['path'] = 'models/3ds/ tex.png   '
        events = []

        class Authorization:
            def facts(self, model):
                return {'boundary_hash': 'b' * 64 if model is changed else 'a' * 64}
            def grant(self, model):
                name = 'B' if model is changed else 'A-new'
                events.append('grant-' + name)
                return {'request_id': 'grant-' + name}
            def revoke(self, command):
                events.append('revoke-' + command)
            def release(self, command):
                events.append('release-' + command)

        @contextmanager
        def fixture(model):
            self.assertIs(model, source)
            try:
                yield changed
            finally:
                events.append('restore-physical')

        def scan(*args):
            events.append('scan')
            return 'scan-B'
        def check(client, engine, model, status):
            self.assertEqual(engine, 17)
            self.assertIs(model, changed)
            events.append('check-' + str(status))
            return status
        with patch.object(M, 'changed_texture_fixture', fixture), patch.object(M, 'scan_scope', side_effect=scan), \
                patch.object(M, 'source_read_control', side_effect=check), \
                patch.object(M, 'verify_cached_results', return_value=[{'status': 403}]) as cache:
            result = M.verify_composition_rules(client, Authorization(), report, source, 'deny-A', 30)
        self.assertEqual(events, ['scan', 'revoke-grant-A', 'grant-B', 'check-403', 'release-deny-A',
                                  'check-200', 'restore-physical', 'scan', 'revoke-grant-B', 'grant-A-new'])
        cache.assert_called_once_with(client, report, {'ifc': 200, '3ds': 403, 'dae': 200, 'obj': 200, 'stl': 200, 'gltf': 200, 'fbx': 200})
        self.assertNotEqual(result['original_boundary_hash'], result['changed_boundary_hash'])

    def test_withdrawn_browser_report_requires_both_original_models_and_no_new_execution(self):
        expected = {'run_id': 'owned', 'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                    'models': [{'format': kind, 'item_id': i + 1} for i, kind in enumerate(('ifc', '3ds'))],
                    'browser': {'models': [{'format': kind, 'result_id': i + 20, 'execution_id': 'execution-' + str(i)}
                                           for i, kind in enumerate(('ifc', '3ds'))]}}
        actual = {key: expected[key] for key in ('run_id', 'engine_id', 'tenant_id', 'principal_id')}
        actual.update(browser_phase='withdrawn', models=[
            {'format': source['format'], 'item_id': source['item_id'], 'result_id': published['result_id'],
             'status': 403, 'error_visible': True, 'content_successes': 0, 'generation_requests': 0,
             'unchanged_execution_id': published['execution_id'], 'unchanged_execution_status': 'success'}
            for source, published in zip(expected['models'], expected['browser']['models'])])
        M.validate_withdrawal_browser_report(actual, expected)
        with_failure = copy.deepcopy(expected)
        with_failure['failed_generation'] = {'format': 'ifc', 'execution_id': 'failed-rebuild', 'status': 'failed'}
        failure_proof = copy.deepcopy(actual)
        failure_proof['models'][0].update(unchanged_execution_id='failed-rebuild', unchanged_execution_status='failed')
        M.validate_withdrawal_browser_report(failure_proof, with_failure)
        with self.assertRaises(M.SuiteError):
            M.validate_withdrawal_browser_report(actual, with_failure)
        with_denials = copy.deepcopy(with_failure)
        with_denials['denied_generations'] = [{'format': kind, 'execution_id': 'denied-' + kind, 'status': 'failed'}
                                             for kind in ('ifc', '3ds')]
        denial_proof = copy.deepcopy(actual)
        for row in denial_proof['models']:
            row.update(unchanged_execution_id='denied-' + row['format'], unchanged_execution_status='failed')
        M.validate_withdrawal_browser_report(denial_proof, with_denials)
        with self.assertRaises(M.SuiteError):
            M.validate_withdrawal_browser_report(failure_proof, with_denials)
        for key, value in (('status', 200), ('error_visible', False), ('content_successes', 1),
                           ('generation_requests', 1), ('unchanged_execution_id', 'new-execution'), ('result_id', 99)):
            changed = copy.deepcopy(actual)
            changed['models'][1][key] = value
            with self.subTest(key=key), self.assertRaises(M.SuiteError):
                M.validate_withdrawal_browser_report(changed, expected)
        actual['models'].pop()
        with self.assertRaises(M.SuiteError):
            M.validate_withdrawal_browser_report(actual, expected)

    def test_response_observer_does_not_wait_on_cancelled_page_requests(self):
        # Execute the actual local listener in isolation. A stale native response
        # can remain unfinished when the page switches to the generated GLB.
        # Collecting headers must not create an unowned asynchronous task.
        source = (Path(__file__).resolve().parents[2] / 'console/frontend/e2e/online/ftp-consumer-flow.spec.js').read_text()
        observer = source.split('  const observeContent = ', 1)[1].split("\n  page.on('request'", 1)[0].strip()
        code = r"""
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { EventEmitter } from 'node:events';
const model = {format:'stl', locator:'addp://engine/9/path/models/part.stl?type=file&item_id=1', full_name:'models/part.stl', item_id:1};
const pageContents = [], sourceContents = [];
const listener = vm.runInNewContext('(' + process.argv[1] + ')', {URL, model, sourceEngine:'9', pageContents, sourceContents});
let completionReads = 0;
const response = url => ({url:()=>url, finished:()=>{completionReads++;return new Promise(()=>{});}});
const native = response('http://localhost/api/v1/manager/storage-stream?' + new URLSearchParams({locator:model.locator, storage_ref:model.full_name}));
assert.equal(listener(native),undefined,'response listener must finish synchronously');
assert.equal(sourceContents[0],native);
const glb = response('http://localhost/api/v1/manager/model_3d_glb/8/content');
assert.equal(listener(glb),undefined);
assert.equal(pageContents[0],glb);
const emitter = new EventEmitter();
emitter.on('response',listener);
emitter.emit('response',response('http://localhost/api/v1/manager/storage-assets/9/items/1/models/part.stl'));
emitter.off('response',listener);
assert.equal(sourceContents.length,2);
assert.equal(completionReads,0,'collection must not wait on a request cancelled by the page');
"""
        result = subprocess.run(['node','--input-type=module','-e',code,observer],capture_output=True,text=True,timeout=10)
        self.assertEqual(result.returncode,0,result.stderr)


if __name__ == '__main__':
    unittest.main()


class FBXSourceProfileTests(unittest.TestCase):
    def source(self):
        with patch.dict(os.environ,{'ADDP_ONLINE_MODEL_FILE_ENGINE_TYPE':'ftp'}):
            result=next(model for model in M.prepare_models(FakeClient().items,17,model_samples()) if model['format']=='fbx')
        result['full_name']=M.model_scope('models/fbx/model.fbx')
        return result

    def test_owned_file_profile_change_is_same_size_and_restored_on_failure(self):
        with patch.dict(os.environ,{'ADDP_ONLINE_MODEL_FILE_ENGINE_TYPE':'ftp'}):
            model=self.source()
            with tempfile.TemporaryDirectory() as directory:
                root=Path(directory)
                M.SEED.write_model_samples(root/'data')
                target=root/'data/models/fbx/model.fbx'
                original=target.read_bytes()
                with patch.object(M,'owned_ftp_fixture',return_value=root):
                    with self.assertRaisesRegex(RuntimeError,'observed failure'):
                        with M.changed_fbx_fixture(model):
                            changed=target.read_bytes()
                            self.assertEqual(len(changed),len(original))
                            self.assertEqual(changed[:23],original[:23])
                            self.assertEqual(struct.unpack_from('<I',changed,23)[0],7500)
                            self.assertEqual(changed[27:],original[27:])
                            raise RuntimeError('observed failure')
                self.assertEqual(target.read_bytes(),original)

    def test_owned_object_profile_change_does_not_touch_siblings_and_restores(self):
        with patch.dict(os.environ,{'ADDP_ONLINE_MODEL_FILE_ENGINE_TYPE':'minio'}):
            model=self.source()
            original=(Path(__file__).resolve().parents[2]/'business/fixtures/manager/addp_online_model_fixture.fbx').read_bytes()
            store={'models/fbx/model.fbx':original,'unrelated':b'do not touch'}
            fixture=SimpleNamespace(read=lambda key:store[key],put=lambda key,raw:store.__setitem__(key,raw))
            with patch.object(M,'import_module',return_value=fixture):
                with M.changed_fbx_fixture(model):
                    self.assertEqual(struct.unpack_from('<I',store['models/fbx/model.fbx'],23)[0],7500)
            self.assertEqual(store,{'models/fbx/model.fbx':original,'unrelated':b'do not touch'})

    def test_profile_fact_is_required_and_not_replaceable_by_deep_success(self):
        for fact in [None,'other',True]:
            client=FakeClient()
            item=next(item for item in client.items if item['attributes']['item'].get('format')=='fbx')
            item['attributes']['format_info']['fbx']['profile']=fact
            with self.assertRaisesRegex(M.SuiteError,'admitted basic profile'):
                M.prepare_models(client.items,17,client.model_samples)
        client=FakeClient()
        item=next(item for item in client.items if item['attributes']['item'].get('format')=='fbx')
        item['attributes']['format_info']['fbx'].update(composition_complete=False,scan_complete=True)
        with self.assertRaises(M.SuiteError):M.prepare_models(client.items,17,client.model_samples)
