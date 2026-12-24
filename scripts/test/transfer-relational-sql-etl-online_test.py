import importlib.util
import copy
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
import uuid
from contextlib import ExitStack, nullcontext
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, call, patch


SCRIPT = Path(__file__).with_name("transfer-relational-sql-etl-online.py")
SPEC = importlib.util.spec_from_file_location("transfer_relational_sql_etl_online", SCRIPT)
ONLINE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules[SPEC.name] = ONLINE
SPEC.loader.exec_module(ONLINE)


class TransferRelationalSQLETLOnlineTest(unittest.TestCase):

    def test_rustfs_node_read_observes_source_and_retires_unknown_commands(self):
        target = dict(version='catalog.path/v1', engine_id=17, segments=[
            dict(term=k,kind=k,name=n) for k,n in [('service',''),('bucket','addp-demo'),
                                                   ('prefix','tables'),('object','订单.parquet')]])
        repo = SCRIPT.resolve().parents[2]
        parquet_bytes = (repo / 'transfer/backend/internal/planner/testdata/rustfs-orders/orders.parquet').read_bytes()
        csv = 'addp-demo/tables/node-future.csv'
        parquet = 'addp-demo/tables/node-future.parquet'
        sibling = 'addp-demo/tables-other/node-future.parquet'
        future = 'addp-later/tables/node-future.csv'
        ids = {csv: 4, parquet: 5, ONLINE.RUSTFS_ORDERS_SOURCE: 6, sibling: 7, future: 8}
        for case in ('pass', 'no source event', 'extra denied GET', 'sibling GET', 'unknown issue', 'wrong bytes',
                     'wrong bucket bytes', 'expired GET', 'withdrawn', 'unknown root', 'wrong root', 'active', 'stale scan'):
            with self.subTest(case=case):
                issuer, client = Mock(), Mock()
                revoked, source_reads = False, 0
                denied, seeds, issued = [], [], []
                elapsed = False

                def elapse(seconds):
                    nonlocal elapsed
                    self.assertTrue(0 < seconds <= 45.2)
                    elapsed = True

                def issue(method, url, statuses, body=None):
                    nonlocal revoked
                    if '/history?' in url:
                        self.assertTrue(elapsed)
                        self.assertIn('state=expired', url)
                        if case == 'active':
                            return SimpleNamespace(payload=dict(data=[], total=0))
                        history = dict(issued[-1], revocation={} if case == 'withdrawn' else None)
                        return SimpleNamespace(payload=dict(data=[history], total=1))
                    if url.endswith('/revoke'):
                        self.assertTrue(url.endswith('/' + issued[-1]['request_id'] + '/revoke'))
                        revoked = True
                        return SimpleNamespace(status=200, payload={})
                    is_root = bool(issued)
                    self.assertEqual(revoked, is_root)
                    revoked = False
                    self.assertEqual(body['catalog_path']['segments'], target['segments'][:1 if is_root else -1])
                    self.assertIs(body['node_recursive'], is_root)
                    self.assertEqual(body['expiry_mode'], 'at_time' if is_root else 'until_revoked')
                    issued.append(dict(body, operator_principal_id='21', engine_id='17', approval_mode='independent'))
                    if case == ('unknown root' if is_root else 'unknown issue'):
                        raise ONLINE.SuiteError('unknown issue outcome')
                    if case == 'wrong root' and is_root:
                        return SimpleNamespace(payload=dict(issued[-1], node_recursive=False))
                    return SimpleNamespace(payload=issued[-1])
                issuer.request.side_effect = issue
                def consume(method, url, statuses, *args, **kwargs):
                    nonlocal source_reads
                    if method == 'POST':
                        self.assertEqual(args[0]['targets'], [target])
                        return SimpleNamespace(payload={'observed_at':'now'})
                    query = ONLINE.urllib.parse.parse_qs(ONLINE.urllib.parse.urlsplit(url).query)
                    path = query['storage_ref'][0]
                    self.assertEqual(ONLINE.urllib.parse.unquote(query['locator'][0]),
                                     f'addp://engine/17/path/{path}?type=object&item_id={ids[path]}')
                    if revoked or elapsed or (path == sibling and len(issued) == 1):
                        self.assertEqual(statuses, (403,))
                        denied.append(path)
                        if ((case == 'extra denied GET' and revoked) or (case == 'sibling GET' and path == sibling)
                                or (case == 'expired GET' and elapsed and path == future)):
                            source_reads += 1
                        return SimpleNamespace(payload={'error':'denied'})
                    self.assertEqual(statuses, (200,))
                    if case != 'no source event' or path != parquet:
                        source_reads += 1
                    data = b'id,name\n37,node-future\n' if path == csv else parquet_bytes
                    if path == future:
                        data = b'wrong' if case == 'wrong bucket bytes' else b'id,name\n38,root-future\n'
                    return SimpleNamespace(payload=b'wrong' if case == 'wrong bytes' and path == parquet else data)
                client.request.side_effect = consume
                def physical(command, **kwargs):
                    if command[-1].endswith('-seed'):
                        self.assertFalse(revoked)
                        self.assertEqual(len(issued), len(seeds)+1)
                        seeds.append(command[-1])
                    return SimpleNamespace(returncode=0, stdout=str(source_reads) if command[-1]=='rustfs-node-gets' else '')
                with patch.object(ONLINE.subprocess, 'run', side_effect=physical), \
                     patch.object(ONLINE.time, 'sleep', side_effect=elapse), \
                     patch.object(ONLINE, 'wait_for_scan', side_effect=['scan', 'scan' if case == 'stale scan' else 'later']) as scan, \
                     patch.object(ONLINE, 'find_item', side_effect=lambda c,e,p,k: {'id':ids[p]}), \
                     patch.object(ONLINE, 'read_scanned_fixture_item', return_value={'id':ids[sibling]}) as outside:
                    if case == 'pass':
                        result = ONLINE.verify_rustfs_node_read(client,issuer,repo,2,17,target,'21','33',30)
                        self.assertEqual((result['allowed_source_gets'],result['denied_source_gets']), (1,0))
                        self.assertEqual(set(result['reads']), {csv, parquet, ONLINE.RUSTFS_ORDERS_SOURCE})
                        self.assertEqual(seeds, ['rustfs-node-seed','rustfs-root-seed'])
                        self.assertCountEqual(denied, list(ids) + [sibling, csv, parquet, ONLINE.RUSTFS_ORDERS_SOURCE])
                        self.assertEqual(set(result['after_revocation']), set(result['reads']))
                        self.assertEqual(set(result['engine_read']['reads']), set(ids))
                        self.assertEqual(set(result['engine_read']['after_expiry']), set(ids))
                        self.assertTrue(result['engine_read']['expired_without_revocation'])
                        self.assertEqual(scan.call_args_list[1].kwargs['targets'], [f'addp://engine/17/path/{future}?type=object'])
                        outside.assert_called_once_with(2,17,'scan',sibling)
                        self.assertEqual(scan.call_args_list[0].kwargs['targets'],
                                         [f'addp://engine/17/path/{p}?type=object' for p in (csv,parquet,sibling)])
                    else:
                        with self.assertRaises(ONLINE.SuiteError):
                            ONLINE.verify_rustfs_node_read(client,issuer,repo,2,17,target,'21','33',30)
                self.assertEqual(sum(c.args[1].endswith('/revoke') for c in issuer.request.call_args_list),
                                 len(issued) - int(case in ('pass','expired GET')))

    def test_rustfs_order_source_uses_system_boundary_and_meta_format_separately(self):
        target = {"version": "catalog.path/v1", "engine_id": 3, "segments": [
            {"term": term, "kind": term, "name": name} for term, name in (
                ("service", ""), ("bucket", "addp-demo"), ("prefix", "tables"), ("object", "订单.parquet"))]}
        fingerprint = "a" * 64
        facts = {"schema_version": "meta.data_item_authorization_facts/v1", "engine_id": "3",
                 "item_type": "object", "item_fingerprint": fingerprint, "full_name": ONLINE.RUSTFS_ORDERS_SOURCE,
                 "basis_state": "complete", "boundary": {"layout": "single", "native_target": copy.deepcopy(target)},
                 "observed_at": "2026-11-18T07:21:00Z", "boundary_hash": "b" * 64}
        self.assertEqual(ONLINE.validate_rustfs_order_source_boundary(facts, 3, fingerprint, target), "b" * 64)
        for invalid in (dict(facts, basis_state="incomplete"), dict(facts, boundary_hash="bad"),
                        dict(facts, boundary={"layout": "single", "native_target": dict(target, engine_id=4)})):
            with self.assertRaisesRegex(ONLINE.SuiteError, "exact single-object"):
                ONLINE.validate_rustfs_order_source_boundary(invalid, 3, fingerprint, target)
        item = {"engine_id": 3, "scanned_depth": "deep", "fingerprint": fingerprint,
                "attributes": {"item": {"data_type": "table", "format": "parquet", "layout": "single"}}}
        ONLINE.validate_rustfs_order_source_metadata(item, 3, fingerprint)
        with self.assertRaisesRegex(ONLINE.SuiteError, "exact Parquet"):
            ONLINE.validate_rustfs_order_source_metadata(dict(item, scanned_depth="basic"), 3, fingerprint)
        item["attributes"]["item"]["format"] = "csv"
        with self.assertRaisesRegex(ONLINE.SuiteError, "exact Parquet"):
            ONLINE.validate_rustfs_order_source_metadata(item, 3, fingerprint)

    def test_rustfs_precheck_rejects_wrong_identity_type_or_missing_assignment(self):
        checker = {"principal_id": "27", "tenant_id": "4"}
        report = {
            "schema_version": "addp.transfer_task_config_check/v1", "tenant_id": 4, "principal_id": "27",
            "status": "supported", "checked": ["provider_write_definition"],
            "not_checked": ["business_rows", "source_data_authorization"],
            "facts": [
                {"role": "source", "engine_id": 2, "engine_type": "rustfs", "meta_item_id": 36,
                 "schema_coverage": "complete", "native_access": "supported"},
                {"role": "target", "engine_id": 3, "engine_type": "postgresql", "native_access": "supported"},
            ],
            "diagnostics": [
                {"status": "supported", "source_field": name, "target_field": name, "physical_type": pg_type,
                 "config_path": f"/config/transforms/0/fields/{i}", "code": code}
                for i, (name, _, pg_type) in enumerate(ONLINE.RUSTFS_ORDER_FIELDS)
                for code in ("field_definition_supported", "source_assignment_supported")
            ],
        }
        ONLINE.validate_rustfs_order_precheck(report, checker, 2, 36, 3)
        for mutate in (lambda x: x["facts"][0].update(meta_item_id=37),
                       lambda x: x["diagnostics"][8].update(physical_type="DOUBLE PRECISION"),
                       lambda x: x["diagnostics"].pop(),
                       lambda x: x.update(status="unknown")):
            invalid = copy.deepcopy(report)
            mutate(invalid)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_rustfs_order_precheck(invalid, checker, 2, 36, 3)
        source = ONLINE.rustfs_order_payload("orders", 2, 36, 3)["config"]["source"]
        self.assertEqual(source["locator"], "addp://engine/2/path/addp-demo/tables/%E8%AE%A2%E5%8D%95.parquet?type=object&item_id=36")

    def test_rustfs_orders_validate_all_values_even_with_unchanged_count_and_total(self):
        file = Path(__file__).parents[2] / "transfer/backend/internal/planner/testdata/rustfs-orders/expected.json"
        expected = json.loads(file.read_text())
        rows = copy.deepcopy(expected)
        rows[0]["order_date"] += "T00:00:00Z"
        ONLINE.validate_rustfs_order_data(rows[::-1], expected)
        for mutate in (lambda x: x[0].update(amount=x[1]["amount"]) or x[1].update(amount=expected[0]["amount"]),
                       lambda x: x[0].update(order_date="2026-11-01T12:30:00Z"),
                       lambda x: x[0].update(note=""),
                       lambda x: x.pop()):
            invalid = copy.deepcopy(rows)
            mutate(invalid)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_rustfs_order_data(invalid, expected)

    def trace_case(self, parent_id, mutation=None):
        scan_id = str(uuid.uuid4())
        basic_id = str(uuid.uuid4()) if parent_id else None
        identity = {"principal_type": "user", "principal_id": "33", "tenant_id": "2"}
        peer = {"principal_type": "user", "principal_id": "36", "tenant_id": "2", "permissions_verified": sorted(ONLINE.REQUIRED_PERMISSIONS)}
        detail = {"execution_id": scan_id, "module": "meta", "task_type": "scan", "status": "success",
            "source": "transfer" if parent_id else "manager", "source_task_id": None,
            "parent_execution_id": parent_id, "triggered_by": 33,
            "metadata": {"private": "test-only-must-not-persist"}}
        parent = {"execution_id": parent_id, "module": "transfer", "parent_execution_id": None, "status": "success"}
        node = lambda item, children=None: {"execution": copy.deepcopy(item), "children": children or [], "truncated": False}
        basic = dict(detail, execution_id=basic_id)
        root = node(parent, [node(detail), node(basic)]) if parent_id else node(detail)
        peer_root = node(parent)
        if mutation == 'same-user': peer['principal_id'] = '33'
        elif mutation == 'cross-tenant': peer['tenant_id'] = '3'
        elif mutation == 'missing-permission': peer['permissions_verified'].remove('meta.scan_task.read')
        elif mutation == 'wrong-parent': root['children'][0]['execution']['parent_execution_id'] = str(uuid.uuid4())
        elif mutation == 'missing-child': root['children'] = []
        elif mutation == 'missing-basic': root['children'].pop()
        elif mutation == 'duplicate-child': root['children'] *= 2
        elif mutation == 'wrong-actor': detail['triggered_by'] = 36
        elif mutation == 'basic-wrong-actor': basic['triggered_by'] = 36
        elif mutation == 'task-bound-scan': detail['source_task_id'] = '1'
        elif mutation == 'wrong-source': detail['source'] = 'meta'
        elif mutation == 'truncated': root['truncated'] = True
        elif mutation == 'peer-child-leak': peer_root['children'] = [node(basic)]
        elif mutation == 'detail-drift': root['children'][0]['execution']['progress'] = 99
        def request(method, path, statuses):
            self.assertEqual(method, 'GET')
            requested = basic if basic_id and basic_id in path else detail
            if path.endswith('/tree'):
                value = root if path.endswith(str(parent_id) + '/tree') else node(requested)
            else: value = requested
            return SimpleNamespace(payload=value, status=200)
        def peer_request(method, path, statuses):
            self.assertEqual(method, 'GET')
            if parent_id and path.endswith(parent_id + '/tree'):
                self.assertEqual(statuses, (200,));value = peer_root
            elif parent_id and path.endswith(parent_id):
                self.assertEqual(statuses, (200,));value = parent
            else:
                self.assertEqual(statuses, (404,));value = {'error': 'not found'}
                if mutation == 'error-leak': value['execution_id'] = scan_id
            status = 200 if parent_id and path in (
                '/api/v1/monitor/executions/by-execution-id/' + parent_id,
                '/api/v1/monitor/executions/by-execution-id/' + parent_id + '/tree') else 404
            if mutation == 'permission-denial' and status == 404: status = 403
            if mutation == 'peer-basic-detail-leak' and path == '/api/v1/meta/executions/' + basic_id:
                status, value = 200, basic
            return SimpleNamespace(payload=value, status=status)
        return (SimpleNamespace(request=Mock(side_effect=request)), SimpleNamespace(request=Mock(side_effect=peer_request)), identity, peer, scan_id, basic_id)

    def test_scan_trace_isolates_same_permission_peer_without_inventing_upload_parent(self):
        for parent_id in (None, str(uuid.uuid4())):
            with self.subTest(parent=parent_id):
                client, peer, identity, peer_identity, scan_id, basic_id = self.trace_case(parent_id)
                proof = ONLINE.verify_scan_trace_visibility(client, peer, identity, peer_identity, scan_id, parent_id, basic_scan_id=basic_id)
                self.assertEqual(proof['owner_visible_execution_ids'], sorted([scan_id] + ([parent_id, basic_id] if parent_id else [])))
                self.assertEqual(proof['basic_scan_execution_id'], basic_id)
                self.assertEqual(proof['peer_visible_execution_ids'], [parent_id] if parent_id else [])
                self.assertEqual(proof['peer_hidden_endpoints'], 8 if parent_id else 4)
                observed = {row['execution_id']: row for row in proof['owner_visible_observations']}
                self.assertEqual(observed[scan_id]['triggered_by'], 33)
                self.assertEqual(observed[scan_id]['source'], 'transfer' if parent_id else 'manager')
                self.assertEqual(observed[scan_id]['parent_execution_id'], parent_id)
                self.assertEqual([row['execution_id'] for row in proof['peer_visible_observations']], [parent_id] if parent_id else [])
                self.assertEqual(len(proof['peer_denials']), 8 if parent_id else 4)
                for identifier in [scan_id] + ([basic_id] if parent_id else []):
                    self.assertEqual(sum(identifier in row['path'].split('/') for row in proof['peer_denials']), 4)
                self.assertEqual({row['status'] for row in proof['peer_denials']}, {404})
                self.assertEqual({tuple(row['response_fields']) for row in proof['peer_denials']}, {('error',)})
                for row in observed.values():
                    self.assertEqual(set(row), {'execution_id','module','task_type','status','source','source_task_id','parent_execution_id','triggered_by'})
                self.assertTrue(any('/events' in call.args[1] for call in peer.request.call_args_list))
                self.assertTrue(any('/meta/executions/' in call.args[1] for call in peer.request.call_args_list))

    def test_scan_trace_rejects_wrong_identity_incomplete_tree_and_child_leaks(self):
        for mutation in ('same-user','cross-tenant','missing-permission','wrong-parent','missing-child','missing-basic','duplicate-child',
                         'wrong-actor','basic-wrong-actor','task-bound-scan','wrong-source','truncated','peer-child-leak',
                         'peer-basic-detail-leak','detail-drift','error-leak','permission-denial'):
            with self.subTest(mutation=mutation):
                parent_id = str(uuid.uuid4())
                client, peer, identity, peer_identity, scan_id, basic_id = self.trace_case(parent_id, mutation)
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.verify_scan_trace_visibility(client, peer, identity, peer_identity, scan_id, parent_id, basic_scan_id=basic_id)

    def test_scan_trace_receipt_survives_later_failures_but_never_records_partial_proof(self):
        for failure in (False, True, 'stale-upload'):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as directory:
                Path(directory, 'manager-object-upload.json').write_text(json.dumps({'git_commit':'a'*40,
                    'schema_version':'addp.manager-object-upload/v2','result':'passed',
                    'run_id':'old-run' if failure == 'stale-upload' else 'actual-run',
                    'identity':{'principal_id':'33'},'scan_execution_id':'actual-object'}))
                target = Path(directory, 'scan-trace-visibility.json')
                results = [{'scan_execution_id':'actual-object'}, ONLINE.SuiteError('hidden child leaked') if failure is True else {'scan_execution_id':'actual-import'}]
                with patch.dict(ONLINE.os.environ, {'ADDP_ONLINE_ARTIFACT_DIR':directory,'ADDP_ONLINE_TEST_RUN_ID':'actual-run'}), patch.object(ONLINE,'verify_scan_trace_visibility',side_effect=results):
                    run = lambda: ONLINE.record_scan_trace_receipt(None,None,{'principal_id':'33'},{'principal_id':'36'},
                        {'scan_execution_id':'actual-object'},{'meta_scan_execution_id':'actual-import',
                            'meta_basic_scan_execution_id':'actual-basic','transfer_execution_id':'actual-parent'})
                    if failure:
                        with self.assertRaises(ONLINE.SuiteError): run()
                        self.assertFalse(target.exists())
                    else:
                        cases = run();receipt = json.loads(target.read_text())
                        self.assertEqual(receipt['cases'],cases)
                        self.assertEqual(receipt['run_id'],'actual-run')
                        self.assertEqual(receipt['git_commit'],'a'*40)
                        self.assertEqual(receipt['schema_version'],'addp.scan-trace-visibility/v2')

    def object_facts_case(self):
        files = ONLINE.object_upload_files()
        physical = {"schema_version":"addp.manager-object-physical/v1", "bucket":"transfer-upload", "objects":{
            name:{"size_bytes":len(content), "sha256":ONLINE.hashlib.sha256(content).hexdigest(), "etag":"opaque-"+name,
                  "last_modified":"2026-10-18T01:02:03Z"} for name,content in files.items()}}
        items = []
        for name in ('upload-check.csv','points.shp'):
            single = name.endswith('.csv')
            size = len(files[name]) if single else sum(len(content) for key,content in files.items() if key != 'upload-check.csv')
            storage = {"total_size":size}
            if single: storage.update(etag='opaque-upload-check.csv',last_modified_at='2026-10-18T09:02:03+08:00')
            descriptor = {"data_type":"table","layout":"single" if single else "multi","format":"csv" if single else "shapefile"}
            if not single: descriptor['refs']=[{"path":"transfer-upload/"+key} for key in files if key != 'upload-check.csv']
            items.append({"id":len(items)+1,"engine_id":9,"full_name":"transfer-upload/"+name,"fingerprint":"hash-"+name,
                "scanned_depth":"deep","size_bytes":size,"data_updated_at":"2026-10-18T01:02:03Z",
                "attributes":{"item":descriptor,"storage":storage}})
        return files,physical,items

    def test_object_upload_compares_physical_bytes_single_version_and_multi_sum(self):
        files,physical,items = self.object_facts_case()
        proof = ONLINE.validate_object_upload_facts(items,physical,files,9)
        self.assertTrue(proof['single_source_facts_verified'])
        self.assertTrue(proof['multi_physical_size_verified'])
        self.assertEqual((proof['logical_items'],proof['physical_objects']),(2,6))

    def test_object_upload_refuses_zero_float_missing_facts_and_wrong_source_version(self):
        for mutation in ('zero','float','bool','missing-size','wrong-bytes','wrong-hash','missing-etag','wrong-etag','missing-mtime','wrong-mtime','naive-time','wrong-engine','extra-item','wrong-multi-size','missing-ref'):
            files,physical,items = self.object_facts_case()
            item=items[0]; storage=item['attributes']['storage']; source=physical['objects']['upload-check.csv']
            if mutation=='zero': item['size_bytes']=0
            elif mutation=='float': storage['total_size']=float(storage['total_size'])
            elif mutation=='bool': item['size_bytes']=True
            elif mutation=='missing-size': storage.pop('total_size')
            elif mutation=='wrong-bytes': source['size_bytes']+=1
            elif mutation=='wrong-hash': source['sha256']='0'*64
            elif mutation=='missing-etag': source.pop('etag')
            elif mutation=='wrong-etag': storage['etag']='other'
            elif mutation=='missing-mtime': item.pop('data_updated_at')
            elif mutation=='wrong-mtime': storage['last_modified_at']='2026-10-17T00:00:00Z'
            elif mutation=='naive-time': source['last_modified']='2026-10-18T01:02:03'
            elif mutation=='wrong-engine': item['engine_id']=10
            elif mutation=='extra-item': items.append(copy.deepcopy(items[1]))
            elif mutation=='wrong-multi-size': items[1]['size_bytes']-=1
            elif mutation=='missing-ref': items[1]['attributes']['item']['refs'].pop()
            with self.subTest(mutation=mutation), self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_object_upload_facts(items,physical,files,9)


    def test_object_upload_waits_for_returned_uuid_without_manual_scan_or_private_actor(self):
        for mutation in ('valid','wrong-user','private-actor-only','wrong-source','fake-parent','wrong-engine','wrong-depth','old-api-proof','wrong-locator','bad-uuid'):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as directory:
                files,physical,items=self.object_facts_case()
                identifier=str(uuid.uuid4())
                identity={"principal_id":"7","tenant_id":"2"}
                target='addp://engine/9/path/transfer-upload?type=bucket'
                report={"schema_version":"addp.manager-object-upload-api/v1","run_id":"object-run",**identity,
                    "submission":{"target_node_locator":target,"scan_execution_id":identifier,
                        "files":[{"file_name":name,"locator":f'addp://engine/9/path/transfer-upload/{name}?type=object'} for name in files]}}
                execution={"execution_id":identifier,"status":"success","module":"meta","source":"manager","triggered_by":7,"tenant_id":2,
                    "scan_context":{"engine_id":9,"scan_depth":"deep"}}
                if mutation=='wrong-user': execution['triggered_by']=8
                elif mutation=='private-actor-only': execution.pop('triggered_by');execution['actor_principal_id']=7
                elif mutation=='wrong-source': execution['source']='transfer'
                elif mutation=='fake-parent': execution['parent_execution_id']=str(uuid.uuid4())
                elif mutation=='wrong-engine': execution['scan_context']['engine_id']=8
                elif mutation=='wrong-depth': execution['scan_context']['scan_depth']='basic'
                elif mutation=='old-api-proof': report['run_id']='old-run'
                elif mutation=='wrong-locator': report['submission']['files'][0]['locator']='addp://engine/8/path/outside?type=object'
                elif mutation=='bad-uuid': report['submission']['scan_execution_id']='bad'
                def request(method,path,status):
                    self.assertEqual(method,'GET', 'target metadata must come only from Manager automatic submission')
                    self.assertEqual(path,'/api/v1/meta/engines/9/items')
                    return SimpleNamespace(payload=[])
                client=SimpleNamespace(request=Mock(side_effect=request))
                initializer=Mock()
                calls=[]
                def run(command,**kwargs):
                    calls.append(command)
                    if command[0]=='npm':
                        Path(directory,'manager-object-upload-api.json').write_text(json.dumps(report))
                        return SimpleNamespace(returncode=0,stdout='',stderr='')
                    if command[0]=='bash': return SimpleNamespace(returncode=0,stdout=json.dumps(physical))
                    if command[0]=='git': return SimpleNamespace(returncode=0,stdout='a'*40)
                    raise AssertionError(command)
                with patch.dict(ONLINE.os.environ, {"ADDP_ONLINE_TRANSFER_MINIO_ENGINE_ID":"9","ADDP_ONLINE_ARTIFACT_DIR":directory,"ADDP_ONLINE_TEST_RUN_ID":"object-run"}), patch.object(ONLINE,'validate_engine'), patch.object(ONLINE,'wait_manager_read_boundary'), patch.object(ONLINE,'wait_owner_execution',return_value=execution) as wait, patch.object(ONLINE.subprocess,'run',side_effect=run), patch.object(ONLINE,'read_object_upload_meta',return_value=items) as meta, patch.object(ONLINE,'verify_upload_visibility',return_value={'grants_revoked':True}) as visibility:
                    if mutation=='valid':
                        proof=ONLINE.run_object_upload(client,initializer,Path('/repository'),identity,30)
                        self.assertTrue(proof['single_source_facts_verified'])
                        receipt=json.loads(Path(directory,'manager-object-upload.json').read_text())
                        self.assertEqual(receipt['git_commit'],'a'*40)
                        self.assertEqual(receipt['scan_execution_id'],identifier)
                        self.assertEqual(receipt['scan']['triggered_by'],7)
                        wait.assert_called_once_with(client,'meta',identifier,30)
                        meta.assert_called_once_with(2,9,identifier)
                        visibility.assert_called_once_with(client,initializer,identity,9,items)
                        self.assertTrue(receipt['visibility']['grants_revoked'])
                    else:
                        with self.assertRaises(ONLINE.SuiteError): ONLINE.run_object_upload(client,initializer,Path('/repository'),identity,30)
                        self.assertFalse(Path(directory,'manager-object-upload.json').exists())
                        self.assertFalse(any(command[0]=='bash' for command in calls))
                        meta.assert_not_called()
                        visibility.assert_not_called()

    def test_object_upload_observation_is_bound_to_the_owned_scan(self):
        hosted = importlib.import_module("scripts.test.execution-online-support")
        scan_id = str(uuid.uuid4())
        with patch.object(hosted, "OwnedDeployment") as deployment:
            deployment.return_value.read.return_value = []
            self.assertEqual(ONLINE.read_object_upload_meta(2, 9, scan_id), [])
            query = deployment.return_value.read.call_args.args[0]
            for fragment in ("i.tenant_id=2", "i.engine_id=9", "transfer-upload/%", f"e.execution_id='{scan_id}'",
                             "e.module='meta'", "e.task_type='scan'", "e.source='manager'", "e.status='success'",
                             "i.scanned_at BETWEEN e.started_at AND e.completed_at", "LIMIT 3"):
                self.assertIn(fragment, query)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.read_object_upload_meta(2, 9, "invalid scan")
            deployment.return_value.read.assert_called_once()

    def test_object_upload_grants_only_two_exact_items_and_revokes_on_failure(self):
        _, _, items = self.object_facts_case()
        identity = {"tenant_id": "2", "principal_id": "7"}
        for case in ("valid", "second_grant_fails", "storage_leak"):
            with self.subTest(case=case), patch.object(ONLINE.REGISTRATION, "ExactFileMetadataGrants") as create:
                client, initializer = Mock(), Mock()
                grants = create.return_value
                grants.cleanup.return_value = {"grants_revoked": True, "metadata_hidden": True}
                receipts = [{"request_id": str(uuid.uuid4()), "item_fingerprint": item["fingerprint"],
                             "action": "metadata_read", "expires_at": "expires"} for item in items]
                grants.grant.side_effect = [receipts[0], ONLINE.SuiteError("second grant failed") if case == "second_grant_fails" else receipts[1]]
                visible = []
                for item in items:
                    descriptor = item["attributes"]["item"]
                    visible.append({key: item[key] for key in ("id", "engine_id", "full_name", "fingerprint", "scanned_depth")}
                        | {"tenant_id": 2, "attributes": {"item": {key: descriptor[key] for key in ("data_type", "format", "layout")}}})
                detail = copy.deepcopy(visible)
                if case == "storage_leak":
                    detail[0]["attributes"]["storage"] = {}

                def request(method, route, expected):
                    self.assertEqual(method, "GET")
                    if expected == (404,):
                        self.assertTrue(grants.cleanup.called)
                        return SimpleNamespace(payload={})
                    if route.endswith("/9/items"):
                        return SimpleNamespace(payload=visible if grants.grant.call_count == 2 and not grants.cleanup.called else [])
                    return SimpleNamespace(payload=detail[int(route.rsplit("/", 1)[1]) - 1])

                client.request.side_effect = request
                if case == "valid":
                    proof = ONLINE.verify_upload_visibility(client, initializer, identity, 9, items)
                    self.assertEqual(proof, {"grants": receipts, "visible_items": 2, "detail_404_after_revoke": 2,
                                             "grants_revoked": True, "metadata_hidden": True})
                else:
                    with self.assertRaises(ONLINE.SuiteError):
                        ONLINE.verify_upload_visibility(client, initializer, identity, 9, items)
                create.assert_called_once_with(initializer, client, 2, scan_preparation=True, table_write_preparation=True)
                self.assertEqual([call.args for call in grants.grant.call_args_list],
                                 [(9, "transfer-upload/upload-check.csv", "minio"), (9, "transfer-upload/points.shp", "minio")])
                self.assertEqual([call.kwargs["layout"] for call in grants.grant.call_args_list], ["single", "multi"])
                self.assertTrue(all(call.kwargs["expires_at"] for call in grants.grant.call_args_list))
                grants.cleanup.assert_called_once_with()
                self.assertEqual([call.args[1] for call in client.request.call_args_list if call.args[2] == (404,)],
                                 ["/api/v1/meta/items/1", "/api/v1/meta/items/2"])

    def test_browser_text_selectors_match_real_fixture_labels(self):
        browser = SCRIPT.parents[2] / "console/frontend/e2e/online/transfer-relational-sql-etl.spec.js"
        program = r'''
            const { readFileSync } = require('node:fs')
            const { runInNewContext } = require('node:vm')
            const source = readFileSync(process.argv[1], 'utf8').split('\n')
            for (const [fragment, text, other] of [
              ['process.env.ADDP_ONLINE_TEST_ENGINE_NAME', ' Hosted Transfer PostgreSQL ', 'Other Engine'],
              ['public', ' public ', 'private'],
              ['${field}', 'id (bigint)', 'identity (bigint)']
            ]) {
              const line = source.find(value => value.includes('hasText:') && value.includes(fragment))
              if (!line) throw new Error('missing actual browser selector: ' + fragment)
              const expression = line.match(/hasText: (.+) \}\)/)[1]
              const pattern = runInNewContext(expression, {
                process: { env: { ADDP_ONLINE_TEST_ENGINE_NAME: 'Hosted Transfer PostgreSQL' } }, field: 'id'
              })
              if (!pattern.test(text) || pattern.test(other)) throw new Error('selector does not match fixture: ' + fragment)
            }
        '''
        result = subprocess.run(["node", "-e", program, str(browser)], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_manager_read_boundary_waits_for_initial_sync_without_mutations(self):
        client = SimpleNamespace(request=Mock(side_effect=[
            SimpleNamespace(status=403, payload={"error_code": "security_protection_required"}),
            SimpleNamespace(status=200, payload={"data": [{"id": 7}]}),
        ]))
        with patch.object(ONLINE.time, "monotonic", return_value=0), patch.object(ONLINE.time, "sleep") as sleep:
            ONLINE.wait_manager_read_boundary(client, 7, 10)
        sleep.assert_called_once_with(1)
        self.assertEqual(len(client.request.call_args_list), 2)
        for call in client.request.call_args_list:
            self.assertEqual(call.args, ("GET", "/api/v1/manager/engines", (200, 403)))

    def test_manager_read_boundary_rejects_permissions_and_wrong_engine_without_retry(self):
        for response in [SimpleNamespace(status=403, payload={"error_code": "permission_denied"}),
                         SimpleNamespace(status=200, payload={"data": []}),
                         SimpleNamespace(status=200, payload={"data": [{"id": 8}]}),
                         SimpleNamespace(status=200, payload={"data": [{"id": 7}, {"id": 7}]})]:
            client = SimpleNamespace(request=Mock(return_value=response))
            with patch.object(ONLINE.time, "monotonic", return_value=0), patch.object(ONLINE.time, "sleep") as sleep, self.assertRaises(ONLINE.SuiteError):
                ONLINE.wait_manager_read_boundary(client, 7, 10)
            sleep.assert_not_called()
            client.request.assert_called_once()

    def test_manager_read_boundary_allows_hidden_engine_before_first_grant(self):
        client = SimpleNamespace(request=Mock(return_value=SimpleNamespace(status=200, payload={"data": []})))
        with patch.object(ONLINE.time, "monotonic", return_value=0):
            ONLINE.wait_manager_read_boundary(client, 7, 10, target_visible=False)
        client.request.assert_called_once_with("GET", "/api/v1/manager/engines", (200, 403))

    def test_manager_read_boundary_initial_sync_has_a_deadline(self):
        client = SimpleNamespace(request=Mock(return_value=SimpleNamespace(status=403, payload={"error_code": "security_protection_required"})))
        with patch.object(ONLINE.time, "monotonic", side_effect=[0, 11]), patch.object(ONLINE.time, "sleep"), self.assertRaisesRegex(ONLINE.SuiteError, "initial Security protection synchronization"):
            ONLINE.wait_manager_read_boundary(client, 7, 10)
        client.request.assert_called_once()

    @staticmethod
    def write_failure_execution(scenario=None):
        return {"task_id": 10, "execution_id": str(uuid.uuid4()), "status": "failed", "records_read": 0, "records_written": 0,
                "end_time": "2026-10-16T00:00:01Z", "error_details": {"category": "execution_failed", "code": "json_invalid" if scenario == "invalid_json" else "table_write_failed", "diagnostic": {
                    "schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": "json_invalid" if scenario == "invalid_json" else "table_write_failed", "target_change_possible": True,
                    **({"write": {"column_index": 2, "declared_type": "json"}} if scenario == "invalid_json" else {})}}, "metadata": {}}

    @staticmethod
    def write_failure_physical():
        return {engine: {"late_execute_failure": {"rows": 1001, "sentinel_rows": 1, "valid_rows": 1000, "failed_row_absent": True},
                         "invalid_json": {"rows": 1, "sentinel_rows": 1, "valid_rows": 0, "failed_row_absent": True}}
                for engine in ("doris", "clickhouse")}

    def test_write_failure_rejects_success_private_diagnostics_and_false_zero_write_proofs(self):
        execution = self.write_failure_execution()
        ONLINE.validate_write_failure_execution(execution, 10)
        mutations = [lambda p: p.update(status="success"), lambda p: p.update(task_id=11),
                     lambda p: p.update(execution_id="invalid"), lambda p: p.update(records_written=1),
                     lambda p: p.update(records_read=False), lambda p: p.update(end_time=None),
                     lambda p: p.update(checkpoint_state={"commit_marker": {}}),
                     lambda p: p["error_details"].update(message="private runtime text"),
                     lambda p: p["error_details"].update(category="permission_denied"),
                     lambda p: p["error_details"].pop("diagnostic"),
                     lambda p: p["error_details"]["diagnostic"].update(target_change_possible=False),
                     lambda p: p["error_details"]["diagnostic"].update(write={"column_index": 2, "declared_type": "json"}),
                     lambda p: p["metadata"].update(metadata_scan={"status": "pending"})]
        for mutate in mutations:
            changed = copy.deepcopy(execution); mutate(changed)
            with self.assertRaises(ONLINE.SuiteError): ONLINE.validate_write_failure_execution(changed, 10)
        physical = self.write_failure_physical()
        ONLINE.validate_write_failure_physical(physical)
        for changed in ({}, {"doris": physical["doris"]}, copy.deepcopy(physical), copy.deepcopy(physical)):
            if len(changed) == 2:
                changed["doris"]["late_execute_failure"]["rows"] = 0
            with self.assertRaises(ONLINE.SuiteError): ONLINE.validate_write_failure_physical(changed)
        changed = copy.deepcopy(physical); changed['clickhouse']['invalid_json']['failed_row_absent'] = 1
        with self.assertRaises(ONLINE.SuiteError): ONLINE.validate_write_failure_physical(changed)

    def test_write_failure_scenario_uses_real_execution_and_independent_physical_counts(self):
        client = Mock()
        client.request.return_value = SimpleNamespace(payload=[])
        executions = []
        owned = []
        def create(client, task, deadline, ids, expected_status):
            self.assertEqual(expected_status, 'failed')
            self.assertFalse(task['auto_scan_metadata'])
            self.assertEqual(task['config']['batch_size'], 1001)
            self.assertEqual(task['config']['target']['policy']['apply_mode'], 'append')
            self.assertIn('ORDER BY id', task['config']['source']['query']['statement'])
            execution = self.write_failure_execution('invalid_json' if 'invalid_json' in task['name'] else None); execution['task_id'] = 10 + len(executions)
            ids.append(execution['task_id']); executions.append(execution)
            return execution['task_id'], execution
        environment = {'ADDP_ONLINE_TEST_DORIS_ENGINE_ID': '8', 'ADDP_ONLINE_TEST_CLICKHOUSE_ENGINE_ID': '9'}
        with patch.dict(ONLINE.os.environ, environment), patch.object(ONLINE, 'validate_engine'), patch.object(ONLINE, 'find_item', return_value={'id': 1}), patch.object(ONLINE.SUPPORT, 'build_item_locator', return_value='addp://source'), patch.object(ONLINE.SUPPORT, 'create_and_run_task', side_effect=create), patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=json.dumps(self.write_failure_physical()))):
            proof = ONLINE.run_write_failures(client, 7, 'fixture', 30, owned)
        self.assertEqual(len(owned), 4)
        self.assertEqual(proof['doris']['physical']['late_execute_failure']['rows'], 1001)
        self.assertEqual(proof['clickhouse']['cases']['invalid_json']['records_written'], 0)
        self.assertEqual(len({value['execution_id'] for value in executions}), 4)

    def test_binary_physical_requires_exact_bytes_nullability_and_text(self):
        rows = [
            dict(id=1, payload_hex="4100FF42", byte_length=4, is_null=False, label="中文"),
            dict(id=2, payload_hex="4142", byte_length=2, is_null=False, label="AB"),
            dict(id=3, payload_hex="", byte_length=0, is_null=False, label="empty"),
            dict(id=4, payload_hex=None, byte_length=None, is_null=True, label="null"),
        ]
        proof = {"source_rows": rows, "target_rows": copy.deepcopy(rows), "target_column": "bytea:YES"}
        self.assertEqual(ONLINE.validate_binary_physical(proof), proof)
        for mutate in (
            lambda p: p.update(target_column="text:YES"),
            lambda p: p["source_rows"][0].update(payload_hex="410042"),
            lambda p: p["target_rows"][0].update(label="损坏"),
            lambda p: p["target_rows"][2].update(payload_hex=None, byte_length=None, is_null=True),
            lambda p: p["target_rows"][3].update(payload_hex="", byte_length=0, is_null=False),
            lambda p: p["target_rows"].append(p["target_rows"][0]),
        ):
            changed = copy.deepcopy(proof)
            mutate(changed)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_binary_physical(changed)

    def test_binary_worker_evidence_rejects_missing_batches_and_other_attempts(self):
        execution_id = str(uuid.uuid4())
        counters = [dict(batch_index=index, batch_records=count, records_read=total, records_written=total)
                    for index, count, total in ((1, 2, 2), (2, 2, 4), (2, 0, 4))]
        page = {"has_more": False, "items": [
            dict(execution_id=execution_id, attempt=1, kind=kind, counters=values)
            for kind, values in [("started", {}), *(("progress", value) for value in counters), ("completed", {})]
        ]}
        self.assertEqual(ONLINE.validate_binary_worker_events(page, execution_id), counters[:2])
        for mutate in (
            lambda p: p["items"].pop(1),
            lambda p: p["items"][2].update(attempt=2),
            lambda p: p["items"][-1].update(execution_id=str(uuid.uuid4())),
            lambda p: p["items"][1]["counters"].update(records_written=1),
        ):
            changed = copy.deepcopy(page)
            mutate(changed)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_binary_worker_events(changed, execution_id)

    def test_binary_scope_uses_distinct_grant_preparer_and_checks_revocation(self):
        client, initializer = Mock(), Mock()
        identity = {"principal_id": "7", "tenant_id": "42"}
        grant_id = str(uuid.uuid4())
        target = {"engine_id": 9, "segments": [{"name": ONLINE.BINARY_SOURCE}]}
        grant = {"request_id": grant_id, "catalog_path": target}
        owned = [11]
        with tempfile.TemporaryDirectory() as directory, ExitStack() as stack:
            stack.enter_context(patch.dict(ONLINE.os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": directory, "ADDP_ONLINE_TEST_CLICKHOUSE_ENGINE_ID": "9"}))
            stack.enter_context(patch.object(ONLINE, "validate_engine"))
            scan = stack.enter_context(patch.object(ONLINE, "wait_for_scan", return_value="scan-id"))
            prepare = stack.enter_context(patch.object(ONLINE.REGISTRATION, "initialize_exact_record_read_grants", return_value=[grant]))
            execute = stack.enter_context(patch.object(ONLINE, "execute_binary_roundtrip", return_value={"task_id": 11}))
            stack.enter_context(patch.object(ONLINE, "read_binary_roundtrip", return_value={"target_column": "bytea:YES"}))
            cleanup = stack.enter_context(patch.object(ONLINE, "cleanup_tasks"))
            stack.enter_context(patch.object(ONLINE.subprocess, "run", return_value=SimpleNamespace(stdout="1" * 40)))
            proof = ONLINE.run_binary_roundtrip(client, initializer, Path(directory), "test-run", identity, 3, {}, "task", 30, owned)
            self.assertEqual(json.loads((Path(directory) / "clickhouse-binary-roundtrip.json").read_text()), proof)
            execute.side_effect = ONLINE.SuiteError("Worker failed")
            with self.assertRaisesRegex(ONLINE.SuiteError, "Worker failed"):
                ONLINE.run_binary_roundtrip(client, initializer, Path(directory), "test-run", identity, 3, {}, "task", 30, owned)
        self.assertEqual(scan.call_args.args[:2], (initializer, 9))
        self.assertEqual(scan.call_args.kwargs["targets"], ["addp://engine/9/path/transfer_fixture/addp_online_transfer_binary_source?type=table"])
        self.assertEqual(prepare.call_args.args, (initializer, client, 42, [(9, "database", "transfer_fixture", "addp_online_transfer_binary_source")]))
        self.assertIs(execute.call_args.args[0], client)
        cleanup.assert_called_once_with(client, [11])
        self.assertEqual(owned, [])
        self.assertEqual(initializer.request.call_count, 2)
        self.assertEqual(initializer.request.call_args.args[:3], ("POST", f"/api/v1/system/engines/9/access_grants/{grant_id}/revoke", (200,)))
        client.request.assert_called_with("POST", "/api/v1/system/engine-access/read-observations/current-source", (403,), {"targets": [target]})

    def test_binary_task_maps_nullable_bytes_into_the_observed_postgresql_schema(self):
        client = Mock()
        client.request.side_effect = [SimpleNamespace(payload=[{"name": "payload", "type": "bytes", "native_type": "Nullable(String)", "nullable": True}]),
                                      SimpleNamespace(payload={})]
        source = {"id": 5, "item_type": "table", "full_name": ONLINE.BINARY_SOURCE}
        execution_id = str(uuid.uuid4())
        execution = {"execution_id": execution_id, "task_id": 11, "status": "success", "trigger_type": "manual", "trigger_by": 7,
                     "records_read": 4, "records_written": 4}
        with patch.object(ONLINE, "find_item", return_value=source), \
             patch.object(ONLINE.SUPPORT, "create_and_run_task", return_value=(11, execution)) as run, \
             patch.object(ONLINE, "validate_binary_worker_events", return_value=[]) as events:
            result = ONLINE.execute_binary_roundtrip(client, {"principal_id": "7"}, 9, 3, {"node_id": 8}, "fixture", 30, [])
        task = run.call_args.args[1]
        self.assertFalse(task["enabled"])
        self.assertEqual(task["config"]["runtime"], {"boundary": "bounded"})
        self.assertEqual(task["config"]["source"], {"locator": "addp://engine/9/path/transfer_fixture/addp_online_transfer_binary_source?type=table&item_id=5",
                                                   "data_type": "table", "representation": "native"})
        self.assertEqual(task["config"]["target"]["parent_locator"], "addp://engine/3/path/public?type=schema&node_id=8")
        self.assertEqual(task["config"]["target"]["name"], ONLINE.BINARY_TARGET)
        self.assertEqual(task["config"]["transforms"][0]["fields"][1], {"source": "payload", "target": "payload", "target_type": "bytes", "nullable": True})
        self.assertEqual(task["config"]["batch_size"], 2)
        events.assert_called_once_with({}, execution_id)
        self.assertEqual(result["execution_id"], execution_id)

    def test_transfer_readiness_reuses_the_owned_tenant_probe_and_fails_closed(self):
        hosted = Mock()
        ready = hosted.HostedFaults.return_value.wait_protection_ready
        with patch.object(ONLINE.importlib, "import_module", return_value=hosted) as imported:
            ONLINE.wait_transfer_read_boundary(42)
            imported.assert_called_once_with("scripts.test.continuous-execution-faults")
            ready.assert_called_once_with(42)
            ready.side_effect = ValueError("private details")
            with self.assertRaisesRegex(ONLINE.SuiteError, "Transfer initial Security protection synchronization"):
                ONLINE.wait_transfer_read_boundary(42)

    def test_direct_suite_entry_loads_shared_helpers_without_pythonpath(self):
        result = subprocess.run([sys.executable, str(SCRIPT.resolve())], cwd=SCRIPT.resolve().parents[2],
                                env={'PATH': os.environ['PATH']}, capture_output=True, text=True, timeout=10)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('Traceback', result.stderr)
        self.assertIn('ADDP_ONLINE_TEST must be exactly 1', result.stderr)

    @staticmethod
    def query_events(identifier):
        return {"has_more": False, "next_cursor": 3, "retained_after": "2026-09-13T00:00:00Z", "items": [
            {"id": index, "execution_id": identifier, "attempt": 1, "occurred_at": "2026-10-13T00:00:00Z",
             "kind": kind, "counters": {"progress": 30} if kind == "progress" else {}}
            for index, kind in enumerate(("started", "progress", "completed"), 1)]}

    def test_query_process_events_reject_private_incomplete_and_mismatched_facts(self):
        identifier = str(uuid.uuid4())
        payload = self.query_events(identifier)
        ONLINE.validate_query_events(payload, identifier)
        mutations = [
            lambda value: value.update(metadata={"private": "secret"}),
            lambda value: value.update(has_more=True),
            lambda value: value.update(next_cursor=2),
            lambda value: value.update(retained_after="invalid"),
            lambda value: value["items"].pop(),
            lambda value: value["items"][0].update(execution_id=str(uuid.uuid4())),
            lambda value: value["items"][0].update(attempt=2),
            lambda value: value["items"][0].update(attempt=True),
            lambda value: value["items"][0].update(kind="completed"),
            lambda value: value["items"][1].update(id=1),
            lambda value: value["items"][1].update(step_id="private query"),
            lambda value: value["items"][1].update(counters={"progress": 30.0}),
            lambda value: value["items"][1].update(counters={"progress": 30, "sample": "secret"}),
            lambda value: value["items"][2].update(occurred_at="2026-09-01T00:00:00Z"),
            lambda value: value["items"][2].update(occurred_at="2026-10-13T00:00:00"),
        ]
        for private in ("execution_config", "runtime_response", "execution_authorization_id", "lease_token", "message"):
            mutations.append(lambda value, key=private: value["items"][0].update({key: "secret"}))
        for index, mutate in enumerate(mutations):
            with self.subTest(index=index):
                value = copy.deepcopy(payload)
                mutate(value)
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.validate_query_events(value, identifier)

    def test_transfer_professional_response_rejects_private_facts_at_each_boundary(self):
        execution, _, _ = self.multi_source_execution()
        ONLINE.assert_transfer_execution_projection(execution)
        mutations = [
            lambda value: value.update(execution_config={"sql": "private"}),
            lambda value: value.update(checkpoint_state={"cursor": "private"}),
            lambda value: value.update(error_msg="private"),
            lambda value: value["metadata"].update(fencing_token="private"),
            lambda value: value["metadata"].update(execution_inputs={"sql": "private"}),
            lambda value: value["metadata"]["lineage_facts"].update(runtime_response="private"),
            lambda value: value["metadata"]["lineage_facts"]["inputs"][0].update(storage_refs=[]),
            lambda value: value["metadata"]["lineage_facts"]["inputs"][0]["schema_snapshot"]["fields"][0].update(default_expression="private"),
            lambda value: value["metadata"]["lineage_facts"]["inputs"][0]["schema_snapshot"]["fields"][0].update(comment="private"),
            lambda value: value["metadata"]["lineage_facts"]["operations"][0]["field_mappings"][0].update(sql="private"),
        ]
        for mutate in mutations:
            with self.subTest(mutate=mutate):
                changed = copy.deepcopy(execution)
                mutate(changed)
                with self.assertRaisesRegex(ONLINE.SuiteError, "undeclared fields"):
                    ONLINE.assert_transfer_execution_projection(changed)

    def test_owner_failure_reports_actual_code_with_current_safe_diagnostic(self):
        identifier = str(uuid.uuid4())
        execution = {"execution_id": identifier, "status": "failed", "error_details": {
            "category": "execution_failed", "code": "data_protection_required", "diagnostic": {
                "schema_version": "addp.execution-failure/v3", "stage": "preparation", "reason": "data_protection_required"}}}
        client = Mock()
        client.request.return_value.payload = execution
        with self.assertRaisesRegex(ONLINE.SuiteError, "transfer execution failed: data_protection_required"):
            ONLINE.wait_owner_execution(client, "transfer", identifier, 30)

    def test_transfer_execution_allows_only_public_initial_authorization(self):
        identifier = str(uuid.uuid4())
        authorization = {"status": "issued"}
        execution = {"execution_id": identifier, "status": "success",
                     "metadata": {"initial_authorization": authorization}}
        client = Mock()
        client.request.return_value.payload = execution
        self.assertEqual(ONLINE.wait_owner_execution(client, "transfer", identifier, 30), execution)
        for state in ({"status": "pending", "code": "scan_pending"},
                      {"status": "denied", "code": "source_access_denied"}):
            execution["metadata"]["initial_authorization"] = state
            ONLINE.assert_transfer_execution_projection(execution)
        for field in ("grant_request_id", "attempts", "next_attempt_unix"):
            with self.subTest(field=field), self.assertRaisesRegex(ONLINE.SuiteError, "undeclared fields"):
                execution["metadata"]["initial_authorization"] = dict(authorization, **{field: "private"})
                ONLINE.assert_transfer_execution_projection(execution)

    def test_failure_diagnostic_rejects_private_nested_facts(self):
        execution = {"error_details": {"category": "execution_failed", "code": "table_not_found", "diagnostic": {
            "schema_version": "addp.execution-failure/v3", "stage": "preparation", "reason": "table_not_found",
            "sql": {"object": {"kind": "table", "name": "public.missing_table"}, "position": {"line": 1, "column": 15}}}}}
        ONLINE.assert_transfer_execution_projection(execution)
        for path, field in (((), "message"), (("diagnostic",), "runtime_error"),
                            (("diagnostic", "sql"), "source_digest"),
                            (("diagnostic", "sql", "object"), "sample"),
                            (("diagnostic", "sql", "position"), "query")):
            changed = copy.deepcopy(execution)
            value = changed["error_details"]
            for key in path:
                value = value[key]
            value[field] = "private"
            with self.subTest(path=path, field=field), self.assertRaisesRegex(ONLINE.SuiteError, "undeclared fields"):
                ONLINE.assert_transfer_execution_projection(changed)

    def test_import_upload_contains_complete_two_point_shapefile(self):
        with ONLINE.zipfile.ZipFile(io.BytesIO(ONLINE.import_shapefile_zip())) as archive:
            self.assertEqual(set(archive.namelist()), {"points." + ext for ext in ("shp", "shx", "dbf", "prj", "cpg")})
            shp, shx, dbf = (archive.read("points." + ext) for ext in ("shp", "shx", "dbf"))
            self.assertEqual(ONLINE.struct.unpack_from(">i", shp, 24)[0] * 2, len(shp))
            self.assertEqual(ONLINE.struct.unpack_from(">i", shx, 24)[0] * 2, len(shx))
            for index, expected in enumerate(((1, 10.0, 20.0), (1, 30.0, 40.0))):
                offset, size = ONLINE.struct.unpack_from(">ii", shx, 100 + index * 8)
                self.assertEqual(size, 10)
                self.assertEqual(ONLINE.struct.unpack_from("<idd", shp, offset * 2 + 8), expected)
            count, header, size = ONLINE.struct.unpack_from("<IHH", dbf, 4)
            self.assertEqual((count, header, size), (2, 97, 17))
            self.assertEqual(len(dbf), header + count * size + 1)
            self.assertEqual([dbf[header + i * size:header + (i + 1) * size].decode() for i in range(count)],
                             ["        1alpha   ", "        2beta    "])

    def test_import_requires_actual_parent_and_current_user_without_manual_rescan(self):
        parent, basic_id, child_id = (str(uuid.uuid4()) for _ in range(3))
        task = {"task_type": "sync", "auto_scan_metadata": True, "config": {
            "runtime": {"boundary": "bounded"}, "load": {"mode": "snapshot"}, "source": {"locator": "addp-infra://object/manager/private/points.shp?type=object"}, "target": {"policy": {"apply_mode": "replace"}}}}
        transfer = {"records_read": 2, "records_written": 2, "metadata": {
            "metadata_scan": {"status": "submitted", "attempt": 0, "basic_execution_id": basic_id, "execution_id": child_id}}}
        child = {"module": "meta", "source": "transfer", "parent_execution_id": parent,
                 "triggered_by": 31, "tenant_id": 7, "scan_context": {"engine_id": 8, "scan_depth": "deep"}}
        basic = dict(child, scan_context={"engine_id": 8, "scan_depth": "basic"})
        browser = {"submission": {"transfer_task_id": 42, "transfer_execution_id": parent}, "meta_scan_execution_id": child_id}
        client = Mock()
        client.request.return_value.payload = task
        with patch.object(ONLINE, "run_manager_import_browser", return_value=browser), patch.object(ONLINE, "wait_owner_execution", side_effect=[transfer, basic, child]) as wait, patch.object(ONLINE, "wait_transfer_target", return_value={"id": 9}), patch.object(ONLINE, "wait_for_scan") as manual, patch.object(ONLINE, "verify_import_private_access", return_value={"source": {"execution_id": str(uuid.uuid4())}, "target": {"execution_id": str(uuid.uuid4())}}):
            owned = []
            report = ONLINE.run_manager_import(client, 8, {"principal_id": "31", "tenant_id": "7"}, 30, owned, Mock(), Mock())
            self.assertEqual(owned, [42])
            self.assertEqual(report["meta_basic_scan_execution_id"], basic_id)
            self.assertEqual(report["meta_scan_execution_id"], child_id)
            self.assertEqual([call.args for call in wait.call_args_list], [
                (client, "transfer", parent, 30), (client, "meta", basic_id, 30), (client, "meta", child_id, 30)])
            manual.assert_not_called()
        for change in ({"parent_execution_id": str(uuid.uuid4())}, {"source": "manager"},
                       {"triggered_by": 32}, {"tenant_id": 8}, {"scan_context": {"engine_id": 9, "scan_depth": "basic"}},
                       {"scan_context": {"engine_id": 8, "scan_depth": "deep"}}):
            with self.subTest(change=change), patch.object(ONLINE, "run_manager_import_browser", return_value=browser), patch.object(ONLINE, "wait_owner_execution", side_effect=[transfer, dict(basic, **change), child]):
                owned = []
                with self.assertRaisesRegex(ONLINE.SuiteError, "actual parent, current User or Tenant"):
                    ONLINE.run_manager_import(client, 8, {"principal_id": "31", "tenant_id": "7"}, 30, owned, Mock(), Mock())
                self.assertEqual(owned, [42], "failed verification must still leave the task available to cleanup")
        for invalid in (None, "not-a-uuid", parent, child_id):
            changed = copy.deepcopy(transfer)
            changed["metadata"]["metadata_scan"]["basic_execution_id"] = invalid
            with self.subTest(basic_id=invalid), patch.object(ONLINE, "run_manager_import_browser", return_value=browser), patch.object(ONLINE, "wait_owner_execution", return_value=changed) as wait:
                with self.assertRaisesRegex(ONLINE.SuiteError, "distinct basic and deep scan UUIDs"):
                    ONLINE.run_manager_import(client, 8, {"principal_id": "31", "tenant_id": "7"}, 30, [], Mock(), Mock())
                wait.assert_called_once_with(client, "transfer", parent, 30)

    def import_browser_proof(self):
        parent, basic, child, denied = (str(uuid.uuid4()) for _ in range(4))
        identity = {"principal_id": "31", "tenant_id": "7"}
        common = {"schema_version": "addp.manager-private-import-browser/v1", "result": "passed",
                  "run_id": "run-fixture", **identity}
        proof = {"transfer_task_id": 42, "transfer_execution_id": parent, "meta_basic_scan_execution_id": basic,
                 "meta_scan_execution_id": child, "rejected_execution_id": denied}
        proof["initial_grant"] = {"request_id": str(uuid.uuid4()), "uploader_preview_verified": True,
                                  "outsider_denied": True, "revocation_verified": True, "hidden_after_revoke": True}
        proof["browser"] = {
            "upload": {**common, "stage": "upload", "submission": {"transfer_task_id": 42, "transfer_execution_id": parent},
                       "meta_scan_execution_id": child, "upload_ui_verified": True, "metadata_wait_verified": True},
            "rejection": {**common, "stage": "rejection", "rejected_execution_id": denied, "failure_ui_verified": True}}
        return identity, proof

    def test_manager_import_browser_requires_current_identity_and_each_real_ui_proof(self):
        identity, proof = self.import_browser_proof()
        for stage in ("upload", "rejection"):
            report = proof["browser"][stage]
            self.assertEqual(ONLINE.validate_manager_import_browser(report, "run-fixture", identity, stage, proof), report)
            changes = [{"schema_version": "old"}, {"result": "failed"}, {"run_id": "other"},
                       {"principal_id": "32"}, {"tenant_id": "8"}, {"stage": "other"}, {"raw_error": "SECRET_MARKER"}]
            changes += ([{"upload_ui_verified": False}, {"metadata_wait_verified": False}, {"meta_scan_execution_id": None}]
                        if stage == "upload" else [{"failure_ui_verified": False}, {"rejected_execution_id": str(uuid.uuid4())}])
            for change in changes:
                with self.subTest(stage=stage, change=change), self.assertRaises((ONLINE.SuiteError, ValueError)):
                    ONLINE.validate_manager_import_browser(dict(report, **change), "run-fixture", identity, stage, proof)

    def test_manager_import_browser_keeps_accepted_task_for_cleanup_after_ui_failure(self):
        identity, proof = self.import_browser_proof()
        for interrupted in (False, True):
            with self.subTest(interrupted=interrupted), tempfile.TemporaryDirectory() as directory:
                def browser(_command, **options):
                    self.assertEqual(_command[-2:], ["--grep", "browser imports a private Manager source through Console$"])
                    self.assertRegex("transfer-relational-sql-etl.spec.js browser imports a private Manager source through Console", _command[-1])
                    self.assertNotRegex("transfer-relational-sql-etl.spec.js browser executes SQL ETL and verifies native field lineage in Manager", _command[-1])
                    arguments = json.loads(options["env"]["ADDP_ONLINE_MANAGER_IMPORT_BROWSER"])
                    self.assertEqual(arguments, {"stage": "upload", "target_table": ONLINE.IMPORT_TARGET})
                    self.assertEqual((Path(directory) / "manager-import-points.zip").read_bytes()[:2], b"PK")
                    (Path(directory) / "manager-import-upload-browser.json").write_text(json.dumps(proof["browser"]["upload"]))
                    if interrupted:
                        raise ONLINE.SuiteError("upload browser failed by interruption")
                    return SimpleNamespace(returncode=1, stdout="", stderr="")
                with patch.dict(ONLINE.os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": directory, "ADDP_ONLINE_TEST_RUN_ID": "run-fixture"}), patch.object(ONLINE.subprocess, "run", side_effect=browser):
                    owned = []
                    with self.assertRaisesRegex(ONLINE.SuiteError, "upload browser failed"):
                        ONLINE.run_manager_import_browser(8, identity, owned)
                    self.assertEqual(owned, [42])

    def test_manager_import_browser_observes_failure_without_creating_a_second_import(self):
        identity, proof = self.import_browser_proof()
        with tempfile.TemporaryDirectory() as directory:
            def browser(_command, **options):
                arguments = json.loads(options["env"]["ADDP_ONLINE_MANAGER_IMPORT_BROWSER"])
                self.assertEqual(arguments["stage"], "rejection")
                self.assertEqual(arguments["rejected_execution_id"], proof["rejected_execution_id"])
                self.assertFalse((Path(directory) / "manager-import-points.zip").exists())
                (Path(directory) / "manager-import-rejection-browser.json").write_text(json.dumps(proof["browser"]["rejection"]))
                return SimpleNamespace(returncode=0, stdout="", stderr="")
            with patch.dict(ONLINE.os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": directory, "ADDP_ONLINE_TEST_RUN_ID": "run-fixture"}), patch.object(ONLINE.subprocess, "run", side_effect=browser):
                owned = [42]
                self.assertEqual(ONLINE.run_manager_import_browser(8, identity, owned, proof), proof["browser"]["rejection"])
                self.assertEqual(owned, [42])

    def test_private_import_rejects_distinct_user_before_any_read_write_or_scan(self):
        owner = dict(principal_id="31", tenant_id="7")
        target, source = str(uuid.uuid4()), str(uuid.uuid4())
        for fault in (None, "owner", "generic_failure", "wrong_grants", "early_write_failure",
                      "reuse", "wrong_task", "status", "bytes_read", "bytes_written",
                      "records_read", "records_written", "scan", "wrong_code"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory, ExitStack() as stack:
                stack.enter_context(patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=directory,
                                              ONLINE_SUITE="transfer-relational-sql-etl"))
                stack.enter_context(patch.object(ONLINE, "validate_user_identity", return_value={
                    "principal_id": "31" if fault == "owner" else "32"}))
                stack.enter_context(patch.object(ONLINE.REGISTRATION, "source_grant_participants", return_value=("9", "32")))
                stack.enter_context(patch.object(ONLINE, "import_module"))
                peer, issuer = Mock(), Mock()
                issued, revoked = {}, []
                def request(method, url, expected, body):
                    if url.endswith("/revoke"):
                        command = url.split("/")[-2]
                        revoked.append(command)
                        return SimpleNamespace(status=200, payload=dict(request_id=command, revoked_request_ids=[command]))
                    self.assertEqual(body["recipient_id"], "32")
                    issued[body["action"]] = body["request_id"]
                    return SimpleNamespace(payload=dict(body, engine_id="8", operator_principal_id="9", approval_mode="independent"))
                issuer.request.side_effect = request
                def observe(tenant, principal, task_id, identifier):
                    self.assertEqual((tenant, principal, task_id), (7, 32, 42))
                    if identifier == target and not issued:
                        return dict(write_denied=fault != "generic_failure", source_denied=False, writes=[])
                    self.assertFalse(revoked)
                    self.assertEqual(set(issued), {"create", "insert", "drop"})
                    return dict(write_denied=False, source_denied=True,
                                writes=[{} if fault == "wrong_grants" else issued])
                stack.enter_context(patch.object(ONLINE, "import_denial_facts", side_effect=observe))
                first = dict(execution_id=target, status="failed", records_read=0, records_written=0, bytes_read=0,
                             bytes_written=0, task_id=42, error_details={"category": "execution_failed"}, metadata={})
                second = dict(first, execution_id=target if fault == "reuse" else source,
                              error_details={"code": "data_protection_required"})
                if fault in ("records_read", "records_written", "bytes_read", "bytes_written"):
                    second[fault] = 1
                if fault == "status":
                    second["status"] = "success"
                if fault == "scan":
                    second["metadata"] = {"metadata_scan": {"status": "submitted", "attempt": 0}}
                if fault == "wrong_task":
                    second["task_id"] = 41
                if fault in ("wrong_code", "early_write_failure"):
                    second["error_details"] = {"code": "other_error"} if fault == "wrong_code" else first["error_details"]
                peer.request.side_effect = [SimpleNamespace(payload=data) for row in (first, second)
                                            for data in ({"execution_id": row["execution_id"]}, row)]
                with self.assertRaises(ONLINE.SuiteError) if fault else nullcontext():
                    proof = ONLINE.verify_import_private_access(peer, 42, owner, 30, issuer, 8)
                self.assertEqual(revoked, list(reversed(issued.values())))
                if fault in ("owner", "generic_failure"):
                    self.assertFalse(issued)
                else:
                    self.assertEqual(len(revoked), 3)
                if not fault:
                    self.assertEqual(proof["source"]["execution_id"], source)
                    self.assertEqual(proof["target"]["execution_id"], target)
                    self.assertEqual(proof, json.loads((Path(directory) / "manager-import-denials.json").read_text()))
                    self.assertEqual(peer.request.call_args_list[0].args, ("POST", "/api/v1/transfer/task-definitions/42/start", (200,)))

    def test_disposable_target_writes_bind_schema_and_clean_on_partial_issuance(self):
        for fault in (None, "lost", "wrong_user", "wider_scope", "bad_revoke", "interrupted"):
            with self.subTest(fault=fault), patch.dict(os.environ, ONLINE_SUITE="transfer-relational-sql-etl"), patch.object(
                    ONLINE, "import_module") as guard, patch.object(ONLINE.REGISTRATION, "source_grant_participants",
                    return_value=("9", "7")):
                commands, revoked = {}, []
                def request(method, url, expected, body):
                    self.assertEqual(method, "POST")
                    if url.endswith("/revoke"):
                        identifier = url.split("/")[-2]
                        revoked.append(identifier)
                        return SimpleNamespace(status=200, payload=dict(request_id=identifier,
                            revoked_request_ids=[] if fault == "bad_revoke" else [identifier]))
                    self.assertEqual(url, "/api/v1/system/engines/3/access_grants")
                    self.assertEqual(body["recipient_id"], "7")
                    self.assertTrue(body["node_recursive"])
                    self.assertEqual(body["catalog_path"]["segments"], [
                        dict(term="server", kind="server", name=""), dict(term="schema", kind="namespace", name="public")])
                    self.assertEqual(body.get("confirm_drop_grant", False), body["action"] == "drop")
                    commands[body["action"]] = body["request_id"]
                    if fault == "lost" and body["action"] == "insert":
                        raise ONLINE.SuiteError("response lost")
                    row = dict(body, engine_id="3", operator_principal_id="9", approval_mode="independent")
                    if fault == "wrong_user":
                        row["recipient_id"] = "8"
                    if fault == "wider_scope":
                        row["catalog_path"] = dict(body["catalog_path"], segments=body["catalog_path"]["segments"][:1])
                    return SimpleNamespace(payload=row)
                issuer = Mock()
                issuer.request.side_effect = request
                with self.assertRaises(ONLINE.SuiteError) if fault else nullcontext():
                    with ONLINE.disposable_target_writes(issuer, Mock(), 2, 3, "7") as receipt:
                        self.assertEqual(list(commands), ["create", "insert", "drop"])
                        self.assertFalse(revoked)
                        if fault == "interrupted":
                            raise ONLINE.SuiteError("interrupted")
                guard.return_value.deployment_secret.assert_called_once()
                self.assertEqual(revoked, list(reversed(commands.values())))
                if fault is None:
                    self.assertEqual(receipt["revoked"], revoked)

    def test_native_source_denial_requires_the_unstarted_authorization_code(self):
        identifier = str(uuid.uuid4())
        client = Mock()
        for code in ("transfer_execution_authorization_denied", "data_protection_required", "execution_failed"):
            result = dict(execution_id=identifier, status="failed", records_read=0, records_written=0, error_details=dict(code=code))
            client.request.side_effect = [SimpleNamespace(payload=dict(execution_id=identifier)), SimpleNamespace(payload=result)]
            if code == "transfer_execution_authorization_denied":
                self.assertEqual(ONLINE.verify_unreadable_source_execution(client, 9, 30), identifier)
            else:
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.verify_unreadable_source_execution(client, 9, 30)

    def test_private_import_grant_history_reads_the_paginated_data(self):
        identity, proof = self.import_browser_proof()
        execution_id = proof["transfer_execution_id"]
        path = {"version": "catalog.path/v1", "engine_id": 8, "segments": [
            {"term": "server", "kind": "server", "name": ""},
            {"term": "schema", "kind": "namespace", "name": "public"},
            {"term": "table", "kind": "table", "name": ONLINE.IMPORT_TARGET},
        ]}
        grant = {"catalog_path": path, "production_execution_id": execution_id,
                 "approval_mode": "task_production", "producer_owner": "transfer",
                 "recipient_type": "user", "recipient_id": identity["principal_id"]}
        authorizer = Mock()
        payload = {"data": [grant], "total": 1, "page": 1, "page_size": 100, "total_pages": 1}
        authorizer.request.return_value.payload = payload
        self.assertEqual(ONLINE.import_grant_history(authorizer, 8, identity, execution_id), (grant, path))
        grant["request_id"] = str(uuid.uuid4())
        for action in ("insert", "update", "delete", "overwrite", "alter_schema", "drop"):
            payload["data"].append(dict(grant, action=action, approval_mode="table_creator",
                                        request_id=str(uuid.uuid4()), creator_origin_id=grant["request_id"]))
        payload["total"] = 7
        self.assertEqual(ONLINE.import_grant_history(authorizer, 8, identity, execution_id), (grant, path))
        payload["data"][1]["creator_origin_id"] = str(uuid.uuid4())
        with self.assertRaisesRegex(ONLINE.SuiteError, "unexpected creator"):
            ONLINE.import_grant_history(authorizer, 8, identity, execution_id)
        payload.update(data=[], total=0, total_pages=0)
        self.assertEqual(ONLINE.import_grant_history(authorizer, 8, identity, execution_id), (None, path))
        payload.update(data=[grant], total=2, total_pages=1)
        with self.assertRaisesRegex(ONLINE.SuiteError, "history is incomplete"):
            ONLINE.import_grant_history(authorizer, 8, identity, execution_id)
        payload.update(data=[dict(grant, production_execution_id=str(uuid.uuid4()))], total=1)
        with self.assertRaisesRegex(ONLINE.SuiteError, "not owned by this execution"):
            ONLINE.import_grant_history(authorizer, 8, identity, execution_id)

    def test_private_import_preserves_scenario_failure_when_grant_cleanup_fails(self):
        identity, proof = self.import_browser_proof()
        error = ONLINE.SuiteError("Transfer projection failed")
        cleanup_error = ONLINE.SuiteError("private history response")
        with tempfile.TemporaryDirectory() as directory:
            (Path(directory) / "manager-import-upload-browser.json").write_text(json.dumps({
                "submission": {"transfer_execution_id": proof["transfer_execution_id"]},
            }))
            with patch.dict(ONLINE.os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": directory}), patch.object(
                    ONLINE, "run_manager_import", side_effect=error), patch.object(
                    ONLINE, "import_grant_history", side_effect=cleanup_error) as history, patch(
                    "sys.stderr", new_callable=io.StringIO) as stderr:
                authorizer = Mock()
                with self.assertRaisesRegex(ONLINE.SuiteError, "Transfer projection failed"):
                    ONLINE.run_manager_import_with_grant(Mock(), 8, identity, 30, [], Mock(), authorizer)
                history.assert_called_once_with(authorizer, 8, identity, proof["transfer_execution_id"])
                self.assertIn("Grant cleanup also failed", stderr.getvalue())
                self.assertNotIn(str(cleanup_error), stderr.getvalue())

    def test_private_import_revokes_exact_issued_grant_on_success_and_preview_failure(self):
        identity, proof = self.import_browser_proof()
        grant = {"request_id": str(uuid.uuid4()), "action": "read", "expiry_mode": "until_revoked",
                 "operator_principal_id": "31", "issuer_principal_id": "32", "item_fingerprint": "fingerprint",
                 "boundary_hash": "boundary"}
        path = {"engine_id": 8}
        for broken_preview in (False, True):
            with self.subTest(broken_preview=broken_preview):
                uploader, outsider, authorizer = Mock(), Mock(), Mock()
                revoked = dict(grant, revocation={"reason": "withdrawn"})
                checks = [ONLINE.SuiteError("preview failed"), None] if broken_preview else [None, None, None]
                with patch.object(ONLINE, "run_manager_import", return_value=proof.copy()), patch.object(
                        ONLINE, "import_grant_history", side_effect=[(grant, path), (grant, path), (revoked, path)]), patch.object(
                        ONLINE.REGISTRATION, "read_exact_record_authorization_facts", return_value=grant), patch.object(
                        ONLINE, "verify_import_target_access", side_effect=checks) as access:
                    args = uploader, 8, identity, 30, [], outsider, authorizer
                    if broken_preview:
                        with self.assertRaisesRegex(ONLINE.SuiteError, "preview failed"):
                            ONLINE.run_manager_import_with_grant(*args)
                    else:
                        self.assertTrue(ONLINE.run_manager_import_with_grant(*args)["initial_grant"]["hidden_after_revoke"])
                        self.assertEqual(access.call_args_list[1].args, (outsider, 8, False))
                    self.assertEqual(access.call_args.args, (uploader, 8, False))
                self.assertEqual(authorizer.request.call_args.args[:3], (
                    "POST", f"/api/v1/system/engines/8/access_grants/{grant['request_id']}/revoke", (200,)))

    def test_import_receipt_requires_independent_physical_check_and_actual_source(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            identity, proof = self.import_browser_proof()
            calls = [SimpleNamespace(returncode=0, stdout=""), SimpleNamespace(returncode=0, stdout="a" * 40 + "\n")]
            with patch.object(ONLINE.subprocess, "run", side_effect=calls) as run:
                ONLINE.record_manager_import_receipt(root, root, "run-fixture", identity, 8, proof)
            self.assertEqual(run.call_args_list[0].args[0], ["bash", "business/scripts/online-transfer-relational-sql-etl-fixture.sh", "manager-import"])
            receipt = json.loads((root / "manager-private-import.json").read_text())
            self.assertEqual(receipt["schema_version"], "addp.manager-private-import/v4")
            self.assertEqual(receipt["git_commit"], "a" * 40)
            self.assertEqual(receipt["manager_import"]["meta_basic_scan_execution_id"], proof["meta_basic_scan_execution_id"])
            self.assertTrue(receipt["manager_import"]["physical_geometry_verified"])
        for results in ([SimpleNamespace(returncode=1, stdout="SECRET_MARKER")],
                        [SimpleNamespace(returncode=0, stdout=""), SimpleNamespace(returncode=0, stdout="invalid")]):
            with tempfile.TemporaryDirectory() as directory, patch.object(ONLINE.subprocess, "run", side_effect=results):
                with self.assertRaises(ONLINE.SuiteError) as error:
                    identity, proof = self.import_browser_proof()
                    ONLINE.record_manager_import_receipt(Path(directory), directory, "run-fixture", identity, 8, proof)
                self.assertNotIn("SECRET_MARKER", str(error.exception))
                self.assertFalse((Path(directory) / "manager-private-import.json").exists())

        for stage in ("upload", "rejection"):
            identity, proof = self.import_browser_proof()
            del proof["browser"][stage]
            with tempfile.TemporaryDirectory() as directory, patch.object(ONLINE.subprocess, "run") as run:
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.record_manager_import_receipt(Path(directory), directory, "run-fixture", identity, 8, proof)
                run.assert_not_called()

    def test_metadata_scan_allows_only_safe_public_feedback(self):
        for scan in ({"status": "submitted", "attempt": 1, "execution_id": str(uuid.uuid4()),
                      "basic_execution_id": str(uuid.uuid4())},
                     {"status": "failed", "attempt": 1, "error_code": "metadata_scan_failed"}):
            execution = {"metadata": {"metadata_scan": scan}}
            ONLINE.assert_transfer_execution_projection(execution)
            for private in ("error", "message", "lease_token", "actor_principal_id", "execution_authorization_id"):
                changed = copy.deepcopy(execution)
                changed["metadata"]["metadata_scan"][private] = "private"
                with self.assertRaisesRegex(ONLINE.SuiteError, "undeclared fields"):
                    ONLINE.assert_transfer_execution_projection(changed)

    def test_physical_verification_has_one_owner_after_all_scenarios(self):
        repository = SCRIPT.parents[2]
        browser = (repository / "console/frontend/e2e/online/transfer-relational-sql-etl.spec.js").read_text()
        hosted = (repository / "scripts/test/online-hosted-transfer-gate.sh").read_text()
        verify = "bash business/scripts/online-transfer-relational-sql-etl-fixture.sh verify"
        self.assertNotIn("controlFixture", browser, "browser runs before the multi-source target exists")
        self.assertEqual(hosted.count(verify), 1, "the Hosted lifecycle owns complete physical verification")
        self.assertLess(hosted.index('make test-online "ONLINE_SUITE=$ONLINE_SUITE"'), hosted.index(verify))

    def test_wide_transfers_use_automatic_targets_and_one_bounded_overview(self):
        items = [{"id": i, "node_id": 9, "full_name": "public." + name, "item_type": "table"}
                 for i, name in enumerate((ONLINE.WIDE_SOURCE, ONLINE.WIDE_TARGET, ONLINE.WIDE_DOWNSTREAM), 1)]
        hashes = {1: 'source', 2: 'middle', 3: 'target'}
        calls = []
        def execute(client, task, deadline, owned):
            calls.append(task)
            hop = len(calls)
            owned.append(hop)
            return hop, {"execution_id": f'run-{hop}', "records_read": 2, "records_written": 2, "metadata": {"lineage_facts": {
                "schema_version": "addp.lineage-facts/v1", "inputs": [{"port": "source", "schema_snapshot": {"hash": hashes[hop], "fields": [{}]}}],
                "outputs": [{"port": "target", "schema_snapshot": {"hash": hashes[hop+1], "fields": [{}]}}],
                "operations": [{"field_lineage_status": "complete"}]}}}
        client = Mock()
        client.request.return_value.payload = {"fixture": True}
        owned = []
        with patch.object(ONLINE, "find_item", return_value=items[0]), patch.object(ONLINE.SUPPORT, "create_and_run_task", side_effect=execute), patch.object(ONLINE, "wait_transfer_target", side_effect=items[1:]), patch.object(ONLINE, "verify_field_transformations"), patch.object(ONLINE, "validate_wide_graph") as validate:
            report = ONLINE.run_wide_lineage(client, 7, 'fixture', 30, owned)
        self.assertEqual(owned, [1, 2])
        self.assertEqual(report['item_ids'], [1, 2, 3])
        self.assertEqual(report['execution_ids'], ['run-1', 'run-2'])
        self.assertEqual([task['config']['target']['name'] for task in calls], [ONLINE.WIDE_TARGET, ONLINE.WIDE_DOWNSTREAM])
        for task in calls:
            self.assertTrue(task['auto_scan_metadata'])
            mappings = task['config']['transforms'][0]['fields']
            self.assertEqual([field['source'] for field in mappings], list(ONLINE.WIDE_FIELDS))
            self.assertEqual([field['target'] for field in mappings], list(ONLINE.WIDE_FIELDS))
        method, path, statuses = client.request.call_args.args
        self.assertEqual(method, 'GET')
        self.assertIn('subject_kind=data_item', path)
        self.assertIn('granularity=field', path)
        self.assertNotIn('limit=', path)
        self.assertEqual(client.request.call_count, 1)
        validate.assert_called_once_with({"fixture": True}, 7, [1, 2, 3], hashes, ['run-1', 'run-2'])

    def test_wide_graph_rejects_truncation_missing_fields_and_wrong_execution(self):
        ids, hashes, executions = [1, 2, 3], {1: 'source', 2: 'middle', 3: 'target'}, ['first', 'hop']
        nodes = [{"kind": "field_ref", "item_id": item, "engine_id": 7, "field_name": field, "schema_snapshot_hash": hashes[item]} for item in ids for field in ONLINE.WIDE_FIELDS]
        edges = [{"granularity": "field", "status": "active",
                  "source": nodes[i * 500 + column], "target": nodes[(i + 1) * 500 + column], "evidence": {"execution_id": executions[i]}}
                 for i in range(2) for column in range(500)]
        graph = {"subject": {"kind": "data_item", "item_id": 3, "schema_snapshot_hash": 'target'}, "granularity": "field",
                 "field_lineage_status": "complete", "truncated": False, "nodes": nodes, "edges": edges}
        self.assertIs(ONLINE.validate_wide_graph(graph, 7, ids, hashes, executions), graph)
        for broken in (dict(graph, truncated=True), dict(graph, nodes=nodes[:-1]), dict(graph, edges=edges[:-1])):
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_wide_graph(broken, 7, ids, hashes, executions)
        edges[-1]["evidence"]["execution_id"] = 'wrong-run'
        with self.assertRaisesRegex(ONLINE.SuiteError, 'execution mappings'):
            ONLINE.validate_wide_graph(graph, 7, ids, hashes, executions)

    def test_registered_browser_spec_parses(self):
        browser = SCRIPT.parents[2] / "console/frontend/e2e/online/transfer-relational-sql-etl.spec.js"
        result = subprocess.run(["node", "--check", str(browser)], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_validates_same_engine_through_read_only_meta_projection(self) -> None:
        class Client:
            def __init__(self):
                self.calls = []

            def request(self, method, path, expected):
                self.calls.append((method, path, expected))
                return SimpleNamespace(
                    payload=[{
                        "id": 7,
                        "name": "Online PostgreSQL Fixture",
                        "resource_type": "postgresql",
                        "lifecycle_state": "active",
                        "connection_status": "online",
                    }]
                )

        client = Client()
        with patch.object(ONLINE.time, "monotonic", return_value=1.0):
            result = ONLINE.validate_engine(client, 7, "Online PostgreSQL Fixture", "postgresql", 10.0)

        self.assertEqual(result["connection_status"], "online")
        self.assertEqual(
            client.calls,
            [
                ("GET", "/api/v1/meta/engines", (200,)),
            ],
        )

    def test_meta_projection_rejects_wrong_engine_and_duplicate_identity(self):
        engine = {"id": 7, "name": "fixture", "resource_type": "postgresql",
                  "lifecycle_state": "active", "connection_status": "online"}
        for projection in ([dict(engine, resource_type="mysql")], [dict(engine, name="other")],
                           [dict(engine, lifecycle_state="deleted")], [engine, engine]):
            client = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=projection))
            with patch.object(ONLINE.time, "monotonic", return_value=1.0), self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_engine(client, 7, "fixture", "postgresql", 10.0)

    def test_meta_projection_waits_for_same_id_without_control_plane_calls(self):
        engine = {"id": 7, "name": "fixture", "resource_type": "postgresql",
                  "lifecycle_state": "active", "connection_status": "online"}
        client = SimpleNamespace(request=Mock(side_effect=[SimpleNamespace(payload=[dict(engine, id=8)]),
                                                          SimpleNamespace(payload=[engine])]))
        with patch.object(ONLINE.time, "monotonic", return_value=1.0), patch.object(ONLINE.time, "sleep"):
            report = ONLINE.validate_engine(client, 7, "fixture", "postgresql", 10.0)
        self.assertEqual(report["verification_owner"], "deployment_profile")
        for call in client.request.call_args_list:
            self.assertEqual(call.args, ("GET", "/api/v1/meta/engines", (200,)))

    def test_task_name_is_stable_and_fits_ui_limit(self) -> None:
        first = ONLINE.task_name("run-123")

        self.assertEqual(first, ONLINE.task_name("run-123"))
        self.assertTrue(first.startswith(ONLINE.TASK_PREFIX))
        self.assertLessEqual(len(first), 50)
        self.assertNotEqual(first, ONLINE.task_name("run-456"))

    def test_header_failure_requires_typed_columns_and_original_principal(self):
        execution = {
            "task_id": 42, "trigger_by": 7, "execution_id": "11111111-1111-4111-8111-111111111111",
            "end_time": "2026-12-03T00:00:00Z", "status": "failed", "records_read": 0, "records_written": 0,
        }
        for fmt, (_, reason, columns) in ONLINE.HEADER_CASES.items():
            with self.subTest(fmt=fmt):
                details = {"category": "invalid_input", "code": "delimited_header_invalid",
                           "diagnostic": {"schema_version": "addp.execution-failure/v3", "stage": "execution",
                                          "reason": reason, "delimited_header": columns}}
                valid = dict(execution, error_details=details)
                self.assertEqual(ONLINE.validate_header_failure(valid, 42, 7, fmt)["error_details"], details)
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.validate_header_failure(dict(valid, trigger_by=8), 42, 7, fmt)
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.validate_header_failure(dict(valid, error_details=details | {
                        "diagnostic": details["diagnostic"] | {"delimited_header": {"column": 3}}}), 42, 7, fmt)

    def test_validates_complete_browser_report(self) -> None:
        name = ONLINE.task_name("run-123")
        report = self.browser_report(name)

        self.assertEqual(ONLINE.validate_browser_report(report, "run-123", "42", name), report)
        report["records_written"] = 3
        with self.assertRaisesRegex(ONLINE.SuiteError, "records_written"):
            ONLINE.validate_browser_report(report, "run-123", "42", name)

    def test_delimited_headers_binds_browser_evidence_and_cleans_up_tasks(self):
        identity = {"tenant_id": "42", "principal_id": "7"}
        cases = {"csv": {"execution_id": "csv-id"}, "tsv": {"execution_id": "tsv-id"}}
        browser_report = {
            "schema_version": "addp.transfer-delimited-headers-browser/v1",
            "suite": "transfer-delimited-headers", "result": "passed", "run_id": "run-123",
            **identity, "header_failure_details_verified": 2,
            "execution_ids": {"csv": "csv-id", "tsv": "tsv-id"},
        }
        client, initializer, name = object(), object(), ONLINE.task_name("run-123")
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            report_path = root / "transfer-delimited-headers-browser.json"

            def run_browser(command, **kwargs):
                self.assertEqual(command[-1], "browser verifies CSV and TSV header failure details$")
                self.assertEqual(json.loads(kwargs["env"]["ADDP_ONLINE_TRANSFER_HEADER_FAILURES"]), cases)
                self.assertNotIn("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN", kwargs["env"])
                report_path.write_text(json.dumps(browser_report), encoding="utf-8")
                return SimpleNamespace(returncode=0, stdout="", stderr="")

            with patch.dict(ONLINE.os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": temporary,
                                               "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN": "consumer-token"}), \
                 patch.object(ONLINE, "run_header_failures", return_value={"cases": cases}) as backend, \
                 patch.object(ONLINE.subprocess, "run", side_effect=run_browser), \
                 patch.object(ONLINE, "cleanup_tasks") as cleanup, \
                 patch.object(ONLINE, "suite_task_ids", return_value=[]):
                args = (client, initializer, root, identity, 5, name, "run-123", 170, [1, 2])
                report = ONLINE.run_delimited_headers(*args)
                backend.assert_called_once_with(client, initializer, root, identity, 5, name, 170, [1, 2])
                cleanup.assert_called_once_with(client, [1, 2])
                self.assertEqual((report["created_resources"], report["deleted_resources"], report["residual_resources"]), (2, 2, 0))
                browser_report["execution_ids"] = {"csv": "tsv-id", "tsv": "csv-id"}
                with self.assertRaisesRegex(ONLINE.SuiteError, "original User and executions"):
                    ONLINE.run_delimited_headers(*args)

    def test_run_browser_uses_registered_spec_and_validates_artifact(self) -> None:
        with tempfile.TemporaryDirectory(prefix="addp-transfer-sql-etl-browser-") as temporary:
            root = Path(temporary)
            (root / "console/frontend").mkdir(parents=True)
            artifacts = root / "artifacts"
            artifacts.mkdir()
            name = ONLINE.task_name("run-123")
            payload = self.browser_report(name)
            environment = {
                "ADDP_ONLINE_ARTIFACT_DIR": str(artifacts),
                "ADDP_ONLINE_TEST_RUN_ID": "run-123",
                "ADDP_ONLINE_TEST_TENANT_ID": "42",
            }

            def fake_run(command, **kwargs):
                (artifacts / "transfer-relational-sql-etl-browser.json").write_text(
                    json.dumps(payload), encoding="utf-8"
                )
                self.assertIn("e2e/online/transfer-relational-sql-etl.spec.js", command)
                self.assertRegex("transfer-relational-sql-etl.spec.js browser executes SQL ETL and verifies native field lineage in Manager", command[-1])
                self.assertNotRegex("transfer-relational-sql-etl.spec.js browser imports a private Manager source through Console", command[-1])
                self.assertEqual(kwargs["cwd"], root / "console/frontend")
                self.assertEqual(kwargs["env"]["ADDP_ONLINE_TRANSFER_SQL_ETL_TASK_NAME"], name)
                self.assertEqual(
                    kwargs["env"]["ADDP_ONLINE_TRANSFER_SQL_ETL_SOURCE_TABLE"],
                    ONLINE.SOURCE_TABLE,
                )
                self.assertEqual(
                    kwargs["env"]["ADDP_ONLINE_TRANSFER_SQL_ETL_TARGET_TABLE"],
                    ONLINE.TARGET_TABLE,
                )
                self.assertEqual(json.loads(kwargs["env"]["ADDP_ONLINE_TRANSFER_FIELD_LINEAGE"]), {"target_item_id": 11})
                self.assertEqual(json.loads(kwargs["env"]["ADDP_ONLINE_TRANSFER_MONGODB_FIELD_LINEAGE"]), {"target_item_id": 12})
                self.assertEqual(json.loads(kwargs["env"]["ADDP_ONLINE_WIDE_FIELD_LINEAGE"]), {"target_item_id": 14})
                return SimpleNamespace(returncode=0, stdout="", stderr="")

            with patch.dict(ONLINE.os.environ, environment, clear=False), patch.object(
                ONLINE.subprocess, "run", side_effect=fake_run
            ):
                self.assertEqual(ONLINE.run_browser(root, environment, name, {"target_item_id": 11}, {"target_item_id": 12}, {"target_item_id": 13}, {"target_item_id": 14}, {"proof": "failures"}, {"cases": {"csv": {}, "tsv": {}}}), payload)

    @staticmethod
    def browser_report(name: str) -> dict[str, object]:
        return {
            "schema_version": "addp.transfer-relational-sql-etl-browser/v7",
            "suite": "transfer-relational-sql-etl",
            "run_id": "run-123",
            "result": "passed",
            "tenant_id": "42",
            "task_name": name,
            "query_language": "sql",
            "language_selector_hidden": True,
            "projected_fields": ["id", "region", "amount"],
            "parameter_count": 2,
            "records_read": 2,
            "records_written": 2,
            "target_row_count": 2,
            "task_deleted": True,
            "config_checks": {
                "statuses": ["supported", "unknown", "unsupported"], "requests": 3,
                "config_changed_report_cleared": True, "definitions_unchanged": True,
                "executions_unchanged": True, "forbidden_requests": 0, "draft_cancelled": True,
            "separate_identity_verified": True,
            },
            "manager_field_graph_verified": True,
            "query_field_lineage_verified": True,
            "manager_mongodb_field_graph_verified": True,
            "manager_orchestrated_field_graph_verified": True,
            "manager_evolved_schema_verified": True,
            "manager_wide_field_graph_verified": True,
            "write_failure_details_verified": 4,
            "header_failure_details_verified": 2,
        }

    def test_browser_proofs_and_current_report_version_are_required(self):
        name = ONLINE.task_name("run-123")
        for key in ("manager_field_graph_verified", "query_field_lineage_verified", "manager_mongodb_field_graph_verified", "manager_orchestrated_field_graph_verified", "manager_evolved_schema_verified", "manager_wide_field_graph_verified"):
            with self.subTest(key=key):
                report = self.browser_report(name)
                report[key] = False
                with self.assertRaisesRegex(ONLINE.SuiteError, key):
                    ONLINE.validate_browser_report(report, "run-123", "42", name)
        report = self.browser_report(name)
        report["schema_version"] = "addp.transfer-relational-sql-etl-browser/v2"
        with self.assertRaisesRegex(ONLINE.SuiteError, "schema_version"):
            ONLINE.validate_browser_report(report, "run-123", "42", name)

    def test_readonly_config_checks_require_complete_proofs_and_zero_side_effects(self):
        name = ONLINE.task_name("run-123")
        original = self.browser_report(name)
        mutations = {
            "statuses": ["supported", "supported", "supported"], "requests": 2,
            "config_changed_report_cleared": False, "definitions_unchanged": False,
            "executions_unchanged": False, "forbidden_requests": 1, "draft_cancelled": False,
            "separate_identity_verified": False,
        }
        for key, value in mutations.items():
            with self.subTest(key=key):
                report = copy.deepcopy(original)
                report["config_checks"][key] = value
                with self.assertRaisesRegex(ONLINE.SuiteError, "config_checks"):
                    ONLINE.validate_browser_report(report, "run-123", "42", name)
        for checks in (None, {}, {**original["config_checks"], "unknown": True}):
            report = dict(original, config_checks=checks)
            with self.assertRaisesRegex(ONLINE.SuiteError, "config_checks"):
                ONLINE.validate_browser_report(report, "run-123", "42", name)

    @staticmethod
    def field_graph():
        def node(item_id, field):
            return {"kind": "field_ref", "item_id": item_id, "field_name": field, "schema_snapshot_hash": f"sha256:table-{item_id}"}
        source, target, downstream = node(5, "status"), node(7, "region_name"), node(11, "area")
        return {"field_lineage_status": "complete", "truncated": False, "subject": downstream, "nodes": [source, target, downstream], "edges": [
            {"source": source.copy(), "target": target.copy(), "granularity": "field", "status": "active", "evidence": {"execution_id": "replacement"}},
            {"source": target.copy(), "target": downstream.copy(), "granularity": "field", "status": "active", "evidence": {"execution_id": "hop"}},
        ]}

    def test_rejects_wrong_fields_versions_and_execution_proofs(self):
        expected = {(5, "status", 7, "region_name", "direct", "replacement"), (7, "region_name", 11, "area", "direct", "hop")}
        ONLINE.validate_field_graph(self.field_graph(), 11, "area", expected)
        mutations = {
            "wrong_field": lambda graph: graph["edges"][0]["source"].update(field_name="region"),
            "mixed_snapshot": lambda graph: graph["edges"][0]["target"].update(schema_snapshot_hash="old-schema"),
            "closed": lambda graph: graph["edges"][0].update(status="closed"),
            "wrong_execution": lambda graph: graph["edges"][0]["evidence"].update(execution_id="first"),
            "private_transformation": lambda graph: graph["edges"][0].update(transformation="direct"),
            "private_expression": lambda graph: graph["edges"][0]["evidence"].update(expression="private"),
            "missing_hash": lambda graph: graph["nodes"][0].pop("schema_snapshot_hash"),
            "truncated": lambda graph: graph.update(truncated=True),
            "unavailable": lambda graph: graph.update(field_lineage_status="unavailable"),
            "duplicate": lambda graph: graph["edges"].append(graph["edges"][0]),
            "wrong_subject_snapshot": lambda graph: graph.update(subject={**graph["subject"], "schema_snapshot_hash": "old-schema"}),
        }
        for label, mutate in mutations.items():
            with self.subTest(label=label):
                graph = self.field_graph()
                mutate(graph)
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.validate_field_graph(graph, 11, "area", expected)

    def test_private_field_transformations_bind_real_identity_and_read_only_observations(self):
        identifier = str(uuid.uuid4())
        as_of = "2026-10-05T00:00:02Z"
        for count in (1, 101):
            with self.subTest(count=count), tempfile.TemporaryDirectory() as directory:
                source = [{"item_id": 5, "field_name": f"source_{i}", "schema_snapshot_hash": "source-hash", "engine_id": 4} for i in range(count)]
                target = [{"item_id": 7, "field_name": f"target_{i}", "schema_snapshot_hash": "target-hash", "engine_id": 3} for i in range(count)]
                graph = {"nodes": source + target, "subject": {"item_id": 7}, "as_of": as_of}
                expected = {(5, left["field_name"], 7, right["field_name"], "derived", identifier) for left, right in zip(source, target)}
                env = {"ONLINE_SUITE": "transfer-relational-sql-etl", "ADDP_ONLINE_TEST_TENANT_ID": "2",
                       "ADDP_ONLINE_TEST_ENGINE_ID": "3", "ADDP_ONLINE_TEST_MONGODB_ENGINE_ID": "4",
                       "ADDP_ONLINE_SCAN_POSTGRES_ID": "a" * 64, "ADDP_ONLINE_TEST_RUN_ID": "test-run",
                       "ADDP_ONLINE_ARTIFACT_DIR": directory}
                def read(statement, **kwargs):
                    self.assertIn("BEGIN READ ONLY;", statement)
                    self.assertIn("statement_timeout='3s'", statement)
                    self.assertIn("o.source_schema_hash=e.source_schema_hash", statement)
                    self.assertIn("o.target_schema_hash=e.target_schema_hash", statement)
                    self.assertIn("run.actor_principal_id=:'principal'::bigint", statement)
                    self.assertIn("o.execution_id=e.execution_id", statement)
                    self.assertIn("o.observed_at<=NULLIF(:'as_of','')::timestamptz", statement)
                    self.assertEqual(kwargs["postgres_id"], "a" * 64)
                    variables = kwargs["variables"]
                    self.assertEqual((variables["tenant"], variables["principal"], variables["as_of"]), (2, "31", as_of))
                    rows = json.loads(variables["edges"])
                    self.assertLessEqual(len(rows), 100)
                    self.assertEqual({row["execution_id"] for row in rows}, {identifier})
                    self.assertEqual({(row["source_engine_id"], row["target_engine_id"]) for row in rows}, {(4, 3)})
                    return json.dumps({"expected": len(rows), "verified": len(rows)})
                with patch.dict(os.environ, env, clear=True), patch.object(ONLINE, "validate_user_identity", return_value={"principal_id": "31"}), patch.object(ONLINE, "import_module") as load:
                    query = load.return_value.sql
                    query.side_effect = read
                    ONLINE.verify_field_transformations(Mock(), graph, expected)
                    self.assertEqual(query.call_count, 1 if count == 1 else 2)
                    path = Path(directory) / "field-lineage-transformations.json"
                    receipt = json.loads(path.read_text())
                    self.assertEqual(receipt["checks"][0]["edge_count"], count)
                    query.side_effect = None
                    query.return_value = '{"expected":1,"verified":0}'
                    with self.assertRaisesRegex(ONLINE.SuiteError, "stored field transformations"):
                        ONLINE.verify_field_transformations(Mock(), graph, expected)
                    self.assertEqual(json.loads(path.read_text()), receipt)
                    graph["nodes"][0]["engine_id"] = 99
                    query.reset_mock()
                    with self.assertRaisesRegex(ONLINE.SuiteError, "outside the Hosted engines"):
                        ONLINE.verify_field_transformations(Mock(), graph, expected)
                    query.assert_not_called()

    def test_browser_query_transformations_use_captured_execution_and_exact_target(self):
        identifier = str(uuid.uuid4())
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": directory}):
            path = Path(directory) / "transfer-query-lineage-execution.json"
            path.write_text(json.dumps({"execution_id": identifier, "target_item_id": 7}))
            client = Mock()
            with patch.object(ONLINE, "find_item", return_value={"id": 7}), patch.object(ONLINE, "wait_field_graph") as wait:
                ONLINE.verify_browser_query_transformations(client, 3, {"id": 5}, 30)
                wait.assert_called_once_with(client, 7, "amount", {(5, "amount", 7, "amount", "direct", identifier)}, 30)
            with patch.object(ONLINE, "find_item", return_value={"id": 9}), self.assertRaisesRegex(ONLINE.SuiteError, "target changed"):
                ONLINE.verify_browser_query_transformations(client, 3, {"id": 5}, 30)

    def test_field_graph_diagnostic_bounds_and_redacts_untrusted_response(self):
        marker = "PRIVATE_EXPRESSION_TOKEN"
        edge = {"source": {"item_id": 5, "field_name": "status", "attributes": marker},
                "target": {"item_id": 7, "field_name": marker}, "transformation": marker,
                "status": marker, "evidence": {"execution_id": marker, "expression": marker}}
        graph = {"subject": {"item_id": True, "field_name": marker},
                 "nodes": [edge["source"]] * 105, "edges": [edge] * 105,
                 "message": marker, "field_lineage_status": marker}
        snapshot = ONLINE.field_graph_diagnostic_snapshot(graph, {"status"})
        self.assertNotIn(marker, json.dumps(snapshot))
        self.assertEqual((snapshot["node_count"], snapshot["edge_count"]), (105, 105))
        self.assertEqual((len(snapshot["nodes"]), len(snapshot["edges"])), (100, 100))
        self.assertIsNone(snapshot["subject"]["item_id"])
        self.assertEqual(snapshot["edges"][0]["source"], {"item_id": 5, "field_name": "status"})
        self.assertIsNone(snapshot["edges"][0]["target"]["field_name"])
        self.assertIsNone(snapshot["edges"][0]["execution_id"])
        self.assertIsNone(snapshot["edges"][0]["transformation"])

    def test_field_graph_wait_records_first_and_final_mismatch_without_relaxing_assertions(self):
        execution_ids = [str(uuid.uuid4()), str(uuid.uuid4())]
        graph = self.field_graph()
        for edge, identifier in zip(graph["edges"], execution_ids):
            edge["evidence"]["execution_id"] = identifier
        expected = {(5, "status", 7, "region_name", "direct", execution_ids[0]),
                    (7, "region_name", 11, "area", "direct", execution_ids[1])}
        first = copy.deepcopy(graph)
        first["field_lineage_status"] = "unavailable"
        final = copy.deepcopy(graph)
        final["edges"][0]["evidence"]["execution_id"] = str(uuid.uuid4())
        for converges in (False, True):
            with self.subTest(converges=converges), tempfile.TemporaryDirectory() as directory:
                client = Mock()
                client.request.side_effect = [SimpleNamespace(payload=first),
                                              SimpleNamespace(payload=graph if converges else final)]
                env = {"ADDP_ONLINE_ARTIFACT_DIR": directory, "ADDP_ONLINE_TEST_RUN_ID": "test-run"}
                with patch.dict(os.environ, env), patch.object(ONLINE.time, "monotonic", side_effect=[0, 0, 1, 4]), patch.object(ONLINE.time, "sleep"), patch.object(ONLINE, "verify_field_transformations"):
                    if converges:
                        self.assertEqual(ONLINE.wait_field_graph(client, 11, "area", expected, 3), graph)
                    else:
                        with self.assertRaisesRegex(ONLINE.SuiteError, "exact mappings/executions"):
                            ONLINE.wait_field_graph(client, 11, "area", expected, 3)
                path, = Path(directory).glob("field-lineage-diagnostic-*.json")
                receipt = json.loads(path.read_text())
                self.assertEqual(receipt["result"], "converged" if converges else "timeout")
                self.assertEqual(receipt["observations"], 2)
                self.assertEqual(receipt["run_id"], "test-run")
                self.assertEqual(receipt["item_id"], 11)
                self.assertEqual(receipt["field_name"], "area")
                self.assertEqual(len(receipt["expected_edges"]), 2)
                observed = receipt["first_observation"]["edges"][0]
                self.assertFalse(observed["transformation_present"])
                self.assertEqual(observed["execution_id"], execution_ids[0])
                last = receipt["last_observation"]["edges"][0]
                self.assertEqual(last["execution_id"], execution_ids[0] if converges else final["edges"][0]["evidence"]["execution_id"])

    def test_schema_scan_rejects_old_edges_false_completeness_and_mixed_hashes(self):
        def response(client, item, field):
            node = {"kind": "field_ref", "item_id": item, "field_name": field, "schema_snapshot_hash": "sha256:new"}
            return {"field_lineage_status": "unavailable", "truncated": False, "subject": node.copy(), "nodes": [node], "edges": []}
        client = SimpleNamespace(request=Mock(return_value=SimpleNamespace(payload={})))
        with patch.object(ONLINE, "field_graph_request", side_effect=response):
            result = ONLINE.verify_unproven_schema(client, 11, "sha256:old")
            self.assertEqual(result["schema_snapshot_hash"], "sha256:new")
            self.assertEqual(set(result["field_graphs"]), {"activity_id", "activity_date", "person_display_name", "intensity"})
        self.assertEqual(client.request.call_args.args[-1], (404,))
        self.assertIn("field_name=person_nickname", client.request.call_args.args[1])
        for mutate in (
            lambda graph: graph.update(field_lineage_status="complete"),
            lambda graph: graph["edges"].append({"status": "stale"}),
            lambda graph: graph["subject"].update(schema_snapshot_hash="sha256:old"),
            lambda graph: graph["nodes"][0].update(field_name="person_nickname"),
        ):
            def invalid(client, item, field):
                graph = response(client, item, field)
                mutate(graph)
                return graph
            with patch.object(ONLINE, "field_graph_request", side_effect=invalid), self.assertRaises(ONLINE.SuiteError):
                ONLINE.verify_unproven_schema(client, 11, "sha256:old")

    def test_old_schema_history_keeps_exact_hashes_execution_and_lifecycle(self):
        self.enterContext(patch.object(ONLINE, "verify_field_transformations"))
        as_of = "2026-10-05T00:00:02Z"
        expected = {"area": {(5, "status", 7, "region_name", "direct", "replacement"), (7, "region_name", 11, "area", "direct", "hop")}}
        hashes = {item: f"sha256:table-{item}" for item in (5, 7, 11)}
        def graph():
            value = self.field_graph()
            value["as_of"] = as_of
            for edge in value["edges"]:
                edge["last_observed_at"] = "2026-10-05T00:00:01Z"
            value["edges"][-1]["status"] = "closed"
            return value
        with patch.object(ONLINE, "field_graph_request", return_value=graph()) as request:
            ONLINE.verify_historical_schema(None, 11, hashes, as_of, expected, "closed")
        request.assert_called_once_with(None, 11, "area", schema_snapshot_hash=hashes[11], as_of=as_of)
        for mutate in (
            lambda value: value["edges"][-1]["evidence"].update(execution_id="future-write"),
            lambda value: value["edges"][-1].update(status="active"),
            lambda value: value["edges"][-1].update(transformation="derived"),
            lambda value: value["nodes"][-1].update(schema_snapshot_hash="sha256:new"),
            lambda value: value.pop("as_of"),
            lambda value: value.update(as_of="2026-10-05T00:00:03Z"),
            lambda value: value["edges"][-1].update(last_observed_at="2026-10-05T00:00:03Z"),
        ):
            value = graph()
            mutate(value)
            with patch.object(ONLINE, "field_graph_request", return_value=value), self.assertRaises(ONLINE.SuiteError):
                ONLINE.verify_historical_schema(None, 11, hashes, as_of, expected, "closed")
        for invalid in (None, "bad-time", "2026-10-05T00:00:02"):
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.verify_historical_schema(None, 11, hashes, invalid, expected, "closed")

    def test_generated_evidence_has_no_source_edge_and_is_not_unavailable(self):
        graph = self.field_graph()
        graph["subject"]["field_name"] = "generated_label"
        graph["nodes"] = [graph["subject"]]
        graph["edges"] = []
        ONLINE.validate_field_graph(graph, 11, "generated_label", set())
        graph["field_lineage_status"] = "unavailable"
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.validate_field_graph(graph, 11, "generated_label", set())

    def test_native_tasks_use_snapshot_mapping_and_owned_names(self):
        name = ONLINE.task_name("run-123")
        payload = ONLINE.native_task(name + "_native", "source-locator", "parent-locator", ONLINE.NATIVE_TARGET, "region", "region_name")
        config = payload["config"]
        self.assertNotIn("query", config["source"])
        self.assertEqual(config["load"], {"mode": "snapshot"})
        self.assertEqual(config["target"]["policy"], {"apply_mode": "replace"})
        fields = config["transforms"][0]["fields"]
        self.assertEqual((fields[1]["source"], fields[1]["target"]), ("region", "region_name"))
        self.assertEqual((fields[2]["precision"], fields[2]["scale"]), (8, 2))
        self.assertEqual((fields[3]["source"], fields[3]["default"]), ("", "online"))
        self.assertEqual(ONLINE.owned_task_names(name), {name, name + "_native", name + "_replace", name + "_hop", name + "_mongodb", name + "_multi", name + "_wide", name + "_wide_hop", name + "_rustfs_orders", name + "_doris_late_execute_failure", name + "_doris_invalid_json", name + "_clickhouse_late_execute_failure", name + "_clickhouse_invalid_json", name + "_binary", name + "_header_csv", name + "_header_tsv"})

    def test_cleanup_selection_is_limited_to_the_exact_run_family(self):
        name = ONLINE.task_name("run-123")
        names = sorted(ONLINE.owned_task_names(name)) + [ONLINE.task_name("another-run"), name + "_unrelated"]
        client = SimpleNamespace(request=lambda *args: SimpleNamespace(payload={"items": [{"id": index + 1, "name": value} for index, value in enumerate(names)], "total": len(names)}))
        self.assertEqual(ONLINE.suite_task_ids(client, exact_name=name), list(range(1, 17)))

    def test_online_identity_requires_lineage_and_manager_permissions(self):
        self.assertFalse(any(key.startswith("system.engine.") for key in ONLINE.REQUIRED_PERMISSIONS))
        permissions = sorted(ONLINE.REQUIRED_PERMISSIONS)
        context = {"principal": {"type": "user", "id": "1"}, "context": {"type": "tenant", "tenant_id": "42"},
                   "token": {"type": "first_party_access_token"}, "authorization": {"role_assignments": [{"role_key": "online_operator", "permissions": permissions}]}}
        client = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=context))
        ONLINE.validate_user_identity(client, 42)
        permissions.append("system.engine.execute")
        with self.assertRaisesRegex(ONLINE.SuiteError, "exceeds minimum permissions"):
            ONLINE.validate_user_identity(client, 42)
        permissions.remove("system.engine.execute")
        permissions.remove("meta.lineage.read")
        with self.assertRaisesRegex(ONLINE.SuiteError, "meta.lineage.read"):
            ONLINE.validate_user_identity(client, 42)

    def test_interruption_cleans_the_current_run_and_returns_failure(self):
        environment = {"ADDP_ONLINE_TEST": "1", "ADDP_ONLINE_TEST_TENANT_ID": "42", "ADDP_ONLINE_TEST_ENGINE_ID": "3",
                       "ADDP_ONLINE_TEST_ENGINE_NAME": "fixture", "ADDP_ONLINE_TEST_MONGODB_ENGINE_ID": "4", "ADDP_ONLINE_TEST_RUSTFS_ENGINE_ID": "5",
                       "ADDP_ONLINE_TRANSFER_CHECK_USER_ACCESS_TOKEN": "fixture-checker", "ADDP_ONLINE_TEST_MONGODB_ENGINE_NAME": "mongo-fixture", "ADDP_ONLINE_TEST_RUN_ID": "run-123", "CONSOLE_URL": "http://127.0.0.1:5170",
                       "GATEWAY_URL": "http://127.0.0.1:8000", "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN": "fixture-token",
                       "ADDP_ONLINE_TEST_USER_USERNAME": "fixture", "ADDP_ONLINE_TEST_USER_PASSWORD": "fixture-only", "ADDP_ONLINE_IMPORT_OUTSIDER_ACCESS_TOKEN": "fixture-outsider",
                       "ADDP_ONLINE_ARTIFACT_DIR": "/tmp/fixture-only", "ADDP_ONLINE_CONVERGENCE_TIMEOUT_SECONDS": "30",
                       "ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN": "fixture-initializer"}
        client = object()
        rustfs_proof = {"source_item_id": 61, "source_scan_execution_id": str(uuid.uuid4()),
                        "source_grant_id": str(uuid.uuid4()), "task_id": 42, "execution_id": str(uuid.uuid4()),
                        "target_item_id": 62, "initial_grant_id": str(uuid.uuid4()),
                        "fields": 9, "rows": 20, "amount": "33880.00"}
        source_commit = "a" * 40
        def imported(*args):
            args[4].extend([42, 10])
            return {}
        def interrupt(*args):
            ONLINE.interrupt_online(ONLINE.signal.SIGTERM, None)
        with ExitStack() as stack:
            directory = Path(stack.enter_context(tempfile.TemporaryDirectory()))
            environment["ADDP_ONLINE_ARTIFACT_DIR"] = str(directory)
            stack.enter_context(patch.dict(ONLINE.os.environ, environment))
            stack.enter_context(patch.object(ONLINE, "GatewayClient", return_value=client))
            stack.enter_context(patch.object(ONLINE, "wait_manager_read_boundary"))
            stack.enter_context(patch.object(ONLINE, "wait_transfer_read_boundary"))
            handlers = stack.enter_context(patch.object(ONLINE.signal, "signal"))
            stack.enter_context(patch.object(ONLINE, "validate_user_identity", return_value={"principal_id": "33"}))
            stack.enter_context(patch.object(ONLINE, "validate_engine"))
            owned = stack.enter_context(patch.object(ONLINE, "suite_task_ids", side_effect=[[], [10, 11]]))
            stack.enter_context(patch.object(ONLINE, "wait_for_scan"))
            pg = stack.enter_context(patch.object(ONLINE, "TransferScenarioReadGrants")).return_value
            pg.grant.return_value = {"item_fingerprint": "pg"}
            writes = stack.enter_context(patch.object(ONLINE, "disposable_target_writes", return_value=nullcontext({"grants": ["fixture"]})))
            stack.enter_context(patch.object(ONLINE, "run_rustfs_orders", return_value=rustfs_proof))
            stack.enter_context(patch.object(ONLINE.subprocess, "run", return_value=SimpleNamespace(returncode=0, stdout=source_commit + "\n")))
            stack.enter_context(patch.object(ONLINE, "run_binary_roundtrip"))
            stack.enter_context(patch.object(ONLINE, "find_item", return_value={"fingerprint": "pg"}))
            stack.enter_context(patch.object(ONLINE, "run_object_upload", return_value={"single_source_facts_verified": True}))
            stack.enter_context(patch.object(ONLINE, "run_header_failures", return_value={"cases": {"csv": {}, "tsv": {}}}))
            stack.enter_context(patch.object(ONLINE, "run_manager_import_with_grant", side_effect=imported))
            stack.enter_context(patch.object(ONLINE, "record_manager_import_receipt"))
            stack.enter_context(patch.object(ONLINE, "record_scan_trace_receipt", return_value={"object_upload": {}, "bounded_import": {}}))
            stack.enter_context(patch.object(ONLINE, "run_native_lineage", side_effect=interrupt))
            cleanup = stack.enter_context(patch.object(ONLINE, "cleanup_tasks"))
            stack.enter_context(patch.object(ONLINE.sys, "stderr"))
            self.assertEqual(ONLINE.main(), 1)
            self.assertEqual(json.loads((directory / "rustfs-orders.json").read_text()), {
                "schema_version": "addp.transfer-rustfs-orders/v1", "result": "passed", "run_id": "run-123",
                "git_commit": source_commit, "tenant_id": 42, "principal_id": "33",
                "source_engine_id": 5, "source_object": "addp-demo/tables/订单.parquet",
                "target_engine_id": 3, "target_table": "public.addp_online_rustfs_orders",
                "checks": {"read_only_precheck": True, "postgresql_values_and_column_types": True,
                           "manager_preview_values_and_columns": True, "source_read_denied_before_grant": True,
                           "outsider_source_read_denied": True, "outsider_preview_denied": True,
                           "source_read_denied_after_revoke": True, "target_preview_denied_after_revoke": True},
                **rustfs_proof,
            })
        self.assertEqual(handlers.call_args_list[0].args, (ONLINE.signal.SIGINT, ONLINE.interrupt_online))
        owned.assert_called_with(client, exact_name=ONLINE.task_name("run-123"))
        cleanup.assert_called_once_with(client, [42, 10, 11])
        pg.cleanup.assert_called_once_with()

    def test_missing_private_import_token_fails_before_network_or_task_creation(self):
        environment = {"ADDP_ONLINE_TEST": "1", "ADDP_ONLINE_TEST_TENANT_ID": "42", "ADDP_ONLINE_TEST_ENGINE_ID": "3",
                       "ADDP_ONLINE_TEST_MONGODB_ENGINE_ID": "4", "ADDP_ONLINE_TEST_RUSTFS_ENGINE_ID": "5",
                       "ADDP_ONLINE_TRANSFER_CHECK_USER_ACCESS_TOKEN": "fixture-checker", "CONSOLE_URL": "http://127.0.0.1:5170",
                       "GATEWAY_URL": "http://127.0.0.1:8000", "ADDP_ONLINE_TEST_USER_USERNAME": "fixture",
                       "ADDP_ONLINE_TEST_USER_PASSWORD": "fixture-only", "ADDP_ONLINE_ARTIFACT_DIR": "/tmp/fixture-only"}
        error = io.StringIO()
        with patch.dict(ONLINE.os.environ, environment, clear=True), patch.object(ONLINE, "GatewayClient") as client, patch.object(ONLINE.signal, "signal"), patch.object(ONLINE.sys, "stderr", error):
            self.assertEqual(ONLINE.main(), 1)
        client.assert_not_called()
        self.assertIn("ADDP_ONLINE_IMPORT_OUTSIDER_ACCESS_TOKEN is required", error.getvalue())

    def test_postgres_inputs_stop_and_revoke_on_missing_wrong_or_uncertain_source(self):
        for failure in ("hidden", "duplicate", "wrong_identity", "uncertain"):
            with self.subTest(failure=failure), patch.object(ONLINE, "TransferScenarioReadGrants") as factory:
                grants = factory.return_value
                grants.grant.side_effect = [{"item_fingerprint": "sql"},
                    ONLINE.SuiteError("uncertain") if failure == "uncertain" else {"item_fingerprint": "wide"}]
                client = Mock()
                def item(table, fingerprint):
                    return dict(id=3, node_id=9, full_name="public." + table, item_type="table", fingerprint=fingerprint)
                rows = [item(ONLINE.SOURCE_TABLE, "sql")]
                wide = item(ONLINE.WIDE_SOURCE, "other" if failure == "wrong_identity" else "wide")
                client.request.side_effect = [SimpleNamespace(payload=rows), SimpleNamespace(
                    payload=rows + [wide] * {"hidden": 0, "duplicate": 2}.get(failure, 1))]
                with self.assertRaisesRegex(ONLINE.SuiteError, "addp_wide_source|uncertain"):
                    with ONLINE.postgres_source_reads(object(), client, 42, 3):
                        self.fail("invalid source reached business work")
                self.assertEqual(grants.grant.call_count, 2)
                grants.cleanup.assert_called_once_with()

    def test_precheck_revokes_metadata_on_mismatched_source_and_browser_failure(self):
        for fingerprint in ("other", "sql"):
            with self.subTest(fingerprint=fingerprint), patch.object(ONLINE.REGISTRATION, "ExactRecordGrants") as factory:
                factory.return_value.grant.return_value = {"item_fingerprint": fingerprint}
                with self.assertRaisesRegex(ONLINE.SuiteError, "same source" if fingerprint == "other" else "browser"):
                    with ONLINE.postgres_precheck_metadata(object(), object(), 42, 3, {"fingerprint": "sql"}):
                        raise ONLINE.SuiteError("browser")
                factory.return_value.cleanup.assert_called_once_with()

    def test_main_accepts_mongodb_collection_identity_and_reports_both_engines(self):
        environment = {"ADDP_ONLINE_TEST": "1", "ADDP_ONLINE_TEST_TENANT_ID": "42", "ADDP_ONLINE_TEST_ENGINE_ID": "3",
                       "ADDP_ONLINE_TEST_ENGINE_NAME": "fixture", "ADDP_ONLINE_TEST_MONGODB_ENGINE_ID": "4", "ADDP_ONLINE_TEST_RUSTFS_ENGINE_ID": "5",
                       "ADDP_ONLINE_TRANSFER_CHECK_USER_ACCESS_TOKEN": "fixture-checker", "ADDP_ONLINE_TEST_MONGODB_ENGINE_NAME": "mongo-fixture",
                       "ADDP_ONLINE_TEST_RUN_ID": "run-123", "CONSOLE_URL": "http://127.0.0.1:5170", "GATEWAY_URL": "http://127.0.0.1:8000",
                       "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN": "fixture-token", "ADDP_ONLINE_TEST_USER_USERNAME": "fixture",
                       "ADDP_ONLINE_TEST_USER_PASSWORD": "fixture-only", "ADDP_ONLINE_IMPORT_OUTSIDER_ACCESS_TOKEN":"fixture-outsider", "ADDP_ONLINE_ARTIFACT_DIR": "/tmp/fixture-only",
                       "ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN": "fixture-initializer"}
        client, initializer, precheck = Mock(), object(), object()
        tables = ["addp_online_transfer_sql_etl_source", "addp_wide_source",
                  "addp_online_transfer_failure_source", "addp_online_transfer_invalid_json_source"]
        catalog = {name: {"id": i, "node_id": 9, "full_name": "public." + name,
                          "item_type": "table", "fingerprint": f"pg-{i}"} for i, name in enumerate(tables, 5)}
        pg_source = catalog[tables[0]]
        mongo_source = {"id": 20, "node_id": 21, "full_name": ONLINE.MONGODB_SOURCE, "item_type": "collection"}
        visible = []
        def grant(engine, schema, name, kind, *, namespace_term):
            self.assertEqual((engine, schema, kind, namespace_term), (3, "public", "table", "schema"))
            visible.append(catalog[name])
            return {"item_fingerprint": catalog[name]["fingerprint"]}
        def items(method, path, expected):
            self.assertEqual((method, path, expected), ("GET", "/api/v1/meta/engines/3/items", (200,)))
            return SimpleNamespace(payload=list(visible))
        client.request.side_effect = items
        def wide(*args):
            self.assertEqual(ONLINE.find_item(client, 3, "public.addp_wide_source", "table"), catalog[tables[1]])
            return {"node_count": 1500, "edge_count": 1000}
        events = []
        def receipt(*args):
            events.append("import-receipt")
        def traced(*args):
            events.append("trace-receipt")
            return {"object_upload": {}, "bounded_import": {}}
        def native(*args):
            self.assertEqual(events, ["transfer-ready", "binary", "import-receipt", "trace-receipt"], "readiness and independent receipts must precede later scenarios")
            return {"two_hop_verified": True}
        def ready(tenant_id):
            self.assertEqual(tenant_id, 42)
            events.append("transfer-ready")
        def binary_roundtrip(*args):
            events.append("binary")
            return {"task_deleted_and_read_back_404": True}
        output = io.StringIO()
        with ExitStack() as stack:
            environment["ADDP_ONLINE_ARTIFACT_DIR"] = stack.enter_context(tempfile.TemporaryDirectory())
            stack.enter_context(patch.dict(ONLINE.os.environ, environment))
            accounts = {"fixture-initializer": initializer, "fixture-checker": precheck,
                        "fixture-token": client, "fixture-outsider": object()}
            stack.enter_context(patch.object(ONLINE, "GatewayClient", side_effect=lambda url, token, timeout: accounts[token]))
            stack.enter_context(patch.object(ONLINE, "wait_manager_read_boundary"))
            stack.enter_context(patch.object(ONLINE, "wait_transfer_read_boundary", side_effect=ready))
            stack.enter_context(patch.object(ONLINE.signal, "signal"))
            stack.enter_context(patch.object(ONLINE, "validate_user_identity", return_value={"principal_id": "33"}))
            stack.enter_context(patch.object(ONLINE, "validate_engine", side_effect=[{"engine_type": "postgresql"}, {"engine_type": "mongodb"}]))
            stack.enter_context(patch.object(ONLINE, "suite_task_ids", return_value=[]))
            stack.enter_context(patch.object(ONLINE, "wait_for_scan", return_value="scan-id"))
            prepare = stack.enter_context(patch.object(ONLINE, "TransferScenarioReadGrants"))
            prepare.return_value.grant.side_effect = grant
            prepare.return_value.cleanup.side_effect = visible.clear
            checker = stack.enter_context(patch.object(ONLINE.REGISTRATION, "ExactRecordGrants"))
            checker.return_value.grant.return_value = {"item_fingerprint": pg_source["fingerprint"]}
            stack.enter_context(patch.object(ONLINE, "run_native_lineage", side_effect=native))
            mongodb = stack.enter_context(patch.object(ONLINE, "run_mongodb_lineage", return_value={"rerun_verified": True}))
            access = stack.enter_context(patch.object(ONLINE, "mongodb_source_access", return_value=nullcontext({
                "source": mongo_source, "scan_execution_id": "scan-id", "proof": {"result": "passed"}, "grants": object(),
            })))
            dwd_receipt = {"result": "passed", "item_id": 24}
            fixture_access = stack.enter_context(patch.object(ONLINE, "fixture_table_read_access", side_effect=[nullcontext({}), nullcontext(dwd_receipt)]))
            stack.enter_context(patch.object(ONLINE, "verify_dim_read_orchestration", return_value={"row_count": 0}))
            chain = stack.enter_context(patch.object(ONLINE, "run_orchestrated_lineage", return_value={"three_hop_verified": True}))
            stack.enter_context(patch.object(ONLINE, "run_multi_source_lineage", return_value={"multiple_origins_verified": True}))
            stack.enter_context(patch.object(ONLINE, "run_wide_lineage", side_effect=wide))
            stack.enter_context(patch.object(ONLINE, "cleanup_definitions"))
            stack.enter_context(patch.object(ONLINE, "run_write_failures", return_value={"clickhouse": {"engine_id": 9}}))
            writes = stack.enter_context(patch.object(ONLINE, "disposable_target_writes", return_value=nullcontext({"grants": ["fixture"]})))
            stack.enter_context(patch.object(ONLINE, "run_rustfs_orders", return_value={"rows": 20}))
            binary = stack.enter_context(patch.object(ONLINE, "run_binary_roundtrip", side_effect=binary_roundtrip))
            stack.enter_context(patch.object(ONLINE, "run_browser", return_value={}))
            stack.enter_context(patch.object(ONLINE, "verify_browser_query_transformations"))
            stack.enter_context(patch.object(ONLINE, "run_object_upload", return_value={"single_source_facts_verified": True}))
            stack.enter_context(patch.object(ONLINE, "run_header_failures", return_value={"cases": {"csv": {}, "tsv": {}}}))
            stack.enter_context(patch.object(ONLINE, "run_manager_import_with_grant", return_value={"automatic_scan_verified": True}))
            stack.enter_context(patch.object(ONLINE, "record_manager_import_receipt", side_effect=receipt))
            trace = stack.enter_context(patch.object(ONLINE, "record_scan_trace_receipt", side_effect=traced))
            stack.enter_context(patch.object(ONLINE, "cleanup_tasks"))
            stack.enter_context(patch.object(ONLINE.sys, "stdout", output))
            self.assertEqual(ONLINE.main(), 0)
        writes.assert_called_once_with(initializer, client, 42, 3, "33")
        self.assertEqual(json.loads(output.getvalue())["target_writes"], {"grants": ["fixture"]})
        self.assertEqual(mongodb.call_args.args[:5], (client, 4, 3, mongo_source, pg_source))
        access.assert_called_once_with(initializer, client, 42, 4, 180.0)
        prepare.assert_called_once_with(initializer, client, 42, action="read", scan_preparation=True, table_write_preparation=True)
        self.assertEqual([c.args[2] for c in prepare.return_value.grant.call_args_list], tables)
        prepare.return_value.cleanup.assert_called_once_with()
        self.assertEqual(visible, [])
        checker.assert_called_once_with(initializer, precheck, 42, action="metadata_read", scan_preparation=True, table_write_preparation=True)
        checker.return_value.grant.assert_called_once_with(3, "public", ONLINE.SOURCE_TABLE, "table", namespace_term="schema")
        checker.return_value.cleanup.assert_called_once_with()
        self.assertEqual(binary.call_args.args[5:7], (3, pg_source))
        trace.assert_called_once()
        report = json.loads(output.getvalue())
        self.assertEqual(report["schema_version"], "addp.transfer-relational-sql-etl-online/v22")
        self.assertEqual([request.args[-1] for request in fixture_access.call_args_list], [ONLINE.DIM_TARGET, ONLINE.DWD_TARGET])
        self.assertIs(chain.call_args.kwargs["dwd_access"], dwd_receipt)
        self.assertEqual(report["dwd_table_access"], dwd_receipt)
        self.assertEqual(report["scan_trace_visibility"], {"object_upload": {}, "bounded_import": {}})
        self.assertEqual(report["created_resources"], 22)
        self.assertEqual(report["rustfs_orders"], {"rows": 20})
        self.assertEqual(report["deleted_resources"], 22)
        self.assertTrue(report["clickhouse_binary_roundtrip"]["task_deleted_and_read_back_404"])
        self.assertTrue(report["mongodb_field_lineage"]["rerun_verified"])
        self.assertEqual(report["mongodb_engine"]["engine_type"], "mongodb")

    def test_transfer_target_waits_only_for_absent_automatic_metadata(self):
        item = {"id": 7, "node_id": 9, "full_name": "public.target", "item_type": "table", "fingerprint": "sha256:target"}
        reads = iter([[], [item], [item]])
        def request(method, path, expected):
            self.assertEqual((method, path, expected), ("GET", "/api/v1/meta/engines/3/items", (200,)))
            return SimpleNamespace(payload=next(reads))
        with patch.object(ONLINE.time, "sleep") as sleep:
            self.assertEqual(ONLINE.wait_transfer_target(SimpleNamespace(request=request), 3, "public.target", 30), item)
        sleep.assert_called_once_with(1)
        # Existing but invalid facts are not treated as eventual consistency.
        for items in ([item, item], [{**item, "item_type": "collection"}]):
            with patch.object(ONLINE.time, "sleep") as sleep, self.assertRaises(ONLINE.SuiteError):
                ONLINE.wait_transfer_target(SimpleNamespace(request=lambda *args: SimpleNamespace(payload=items)), 3, "public.target", 30)
            sleep.assert_not_called()
        with patch.object(ONLINE.time, "monotonic", side_effect=[0, 31]), self.assertRaisesRegex(ONLINE.SuiteError, "automatic metadata scanning"):
            ONLINE.wait_transfer_target(SimpleNamespace(request=request), 3, "public.target", 30)

    def test_scan_boundary_reads_exact_sibling_and_ancestors_without_derived_counts(self):
        stamp = "2026-10-16T09:00:00Z"
        source = {"id": 5, "engine_id": 3, "tenant_id": 7, "node_id": 9, "item_type": "table",
                  "full_name": "public.source", "fingerprint": "source-fingerprint", "scanned_at": stamp,
                  "scanned_depth": "deep", "row_count": 5}
        schema = {"id": 9, "engine_id": 3, "tenant_id": 7, "parent_node_id": 1,
                  "scan_status": "completed", "scanned_depth": "deep", "scanned_at": stamp}
        root = {"id": 1, "engine_id": 3, "tenant_id": 7, "scan_status": "completed", "scanned_depth": "deep", "scanned_at": stamp}
        public_source = {key: value for key, value in source.items() if key != "row_count"}
        public_schema = {key: schema[key] for key in ("id", "engine_id", "tenant_id", "parent_node_id")}
        public_root = {key: root[key] for key in ("id", "engine_id", "tenant_id")}
        facts = {"/api/v1/meta/items/5": public_source, "/api/v1/meta/nodes/9": public_schema, "/api/v1/meta/nodes/1": public_root}
        stored = {"sibling": source, "ancestors": [schema, root]}
        read = self.enterContext(patch.object(ONLINE.API, "_read_hosted_meta_scan_facts", return_value=stored))
        calls = []
        def request(method, path, expected):
            self.assertEqual((method, expected), ("GET", (200,)))
            calls.append(path)
            return SimpleNamespace(payload=copy.deepcopy(facts[path]))
        client = SimpleNamespace(request=request)
        before = ONLINE.read_transfer_scan_boundary(client, 3, public_source)
        read.assert_called_once_with(7, 3, 5)
        public_schema.update(item_count=2, total_size_bytes=1024, has_children=True)
        self.assertEqual(ONLINE.read_transfer_scan_boundary(client, 3, public_source), before)
        self.assertEqual(calls[:3], list(facts))
        for item, field, changed in ((source, "scanned_at", "2026-10-16T09:01:00Z"),
                                      (source, "row_count", 8), (schema, "scan_status", "running"),
                                      (schema, "scanned_at", "2026-10-16T09:01:00Z"),
                                      (root, "scanned_depth", "basic")):
            original = item[field]
            item[field] = changed
            self.assertNotEqual(ONLINE.read_transfer_scan_boundary(client, 3, public_source), before)
            item[field] = original
        for item, field, changed in ((source, "engine_id", 4), (schema, "tenant_id", 8),
                                      (source, "scanned_at", None), (public_schema, "parent_node_id", 9)):
            original = item.get(field)
            item[field] = changed
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.read_transfer_scan_boundary(client, 3, public_source)
            item[field] = original
        stored["ancestors"].pop()
        with self.assertRaisesRegex(ONLINE.SuiteError, "ancestor chain is incomplete"):
            ONLINE.read_transfer_scan_boundary(client, 3, public_source)

    def test_hosted_scan_state_uses_exact_fixture_and_bounded_read_only_sql(self):
        container_id = "a" * 64
        env = {"ONLINE_SUITE": "transfer-relational-sql-etl", "ADDP_ONLINE_SCAN_POSTGRES_ID": container_id,
               "ADDP_ONLINE_TEST_ENGINE_ID": "3", "ADDP_ONLINE_TEST_TENANT_ID": "7"}
        with patch.dict(os.environ, env, clear=True), patch.object(ONLINE.API, "import_module") as load:
            sql = load.return_value.sql
            sql.return_value = '{"sibling":null,"ancestors":null}'
            self.assertEqual(ONLINE.API._read_hosted_meta_scan_facts(7, 3, 5), {"sibling": None, "ancestors": None})
            query, = sql.call_args.args
            for text in ("BEGIN READ ONLY;", "statement_timeout", "lock_timeout", "id = 5 AND tenant_id = 7 AND engine_id = 3",
                         "n.tenant_id = a.tenant_id AND n.engine_id = a.engine_id", "a.level < 128", "deleted_at IS NULL"):
                self.assertIn(text, query)
            self.assertEqual(sql.call_args.kwargs, {"expected_suite": env["ONLINE_SUITE"], "postgres_id": container_id})
            sql.reset_mock()
            for ids in ((8, 3, 5), (7, 4, 5), (7, 3, True), (7, 3, "5")):
                with self.subTest(ids=ids), self.assertRaisesRegex(ONLINE.API.SuiteError, "exact Hosted fixture"):
                    ONLINE.API._read_hosted_meta_scan_facts(*ids)
            sql.assert_not_called()

    def test_native_scenario_requires_generated_replace_and_exact_two_hop_proofs(self):
        source = {"id": 5, "node_id": 9, "full_name": "public.source", "item_type": "table"}
        target = {"id": 7, "node_id": 9, "full_name": "public.target", "item_type": "table"}
        downstream = {"id": 11, "node_id": 9, "full_name": "public.downstream", "item_type": "table"}
        executions, proofs, owned = [], [], []

        def execute(client, payload, deadline, owned_ids):
            self.assertNotIn("query", payload["config"]["source"])
            identifier = ["first", "replacement", "hop"][len(executions)]
            executions.append(payload)
            owned_ids.append(len(executions))
            execution = self.execution_with_snapshots()
            execution.update(execution_id=identifier, records_read=5, records_written=5)
            if identifier == "hop":
                facts = execution["metadata"]["lineage_facts"]
                facts["inputs"][0]["schema_snapshot"]["hash"] = "sha256:target"
                facts["outputs"][0]["schema_snapshot"]["hash"] = "sha256:downstream"
            return len(executions), execution

        def proof(client, item_id, field, expected, timeout):
            proofs.append((item_id, field, expected))
            hashes = {5: "sha256:source", 7: "sha256:target", 11: "sha256:downstream"}
            identities = {(item_id, field)} | {(edge[0], edge[1]) for edge in expected} | {(edge[2], edge[3]) for edge in expected}
            return {"subject": {"schema_snapshot_hash": hashes[item_id]}, "nodes": [{"item_id": key, "field_name": name, "schema_snapshot_hash": hashes[key]} for key, name in identities]}

        with patch.object(ONLINE.SUPPORT, "create_and_run_task", side_effect=execute), patch.object(ONLINE, "wait_for_scan") as scan, patch.object(ONLINE, "wait_transfer_target", side_effect=[target, target, downstream]), patch.object(ONLINE, "wait_field_graph", side_effect=proof), patch.object(ONLINE, "read_transfer_scan_boundary", return_value={"sibling": {"id": 5, "scanned_at": "2000-01-01T00:00:00Z"}, "ancestors": [{"id": 9}, {"id": 1}]}) as boundary:
            result = ONLINE.run_native_lineage(object(), 3, source, "run-name", 30, owned)
        self.assertEqual(owned, [1, 2, 3])
        scan.assert_not_called()
        self.assertEqual(proofs[2], (7, "generated_label", set()))
        self.assertEqual(proofs[3], (7, "region_name", {(5, "status", 7, "region_name", "direct", "replacement")}))
        self.assertEqual(proofs[4], (11, "area", {(5, "status", 7, "region_name", "direct", "replacement"), (7, "region_name", 11, "area", "direct", "hop")}))
        self.assertTrue(result["two_hop_verified"])
        self.assertEqual(boundary.call_count, 4)
        self.assertEqual(result["precise_scan_scope"], {"target_only_verified": True, "sibling_item_id": 5, "ancestor_nodes_verified": 2, "executions_verified": 3})

        # A successful transfer/lineage result cannot hide a widened automatic scan.
        before = {"sibling": {"id": 5, "scanned_at": "2000-01-01T00:00:00Z"}, "ancestors": [{"id": 9, "scan_status": "success"}]}
        for outside in ("sibling", "ancestor"):
            changed = copy.deepcopy(before)
            if outside == "sibling":
                changed["sibling"]["scanned_at"] = "after"
            else:
                changed["ancestors"][0]["scan_status"] = "running"
            executions.clear()
            proofs.clear()
            owned.clear()
            with self.subTest(outside=outside), patch.object(ONLINE.SUPPORT, "create_and_run_task", side_effect=execute), patch.object(ONLINE, "wait_transfer_target", return_value=target), patch.object(ONLINE, "wait_field_graph", side_effect=proof), patch.object(ONLINE, "read_transfer_scan_boundary", side_effect=[before, changed]), self.assertRaisesRegex(ONLINE.SuiteError, "sibling facts or ancestor scan state"):
                ONLINE.run_native_lineage(object(), 3, source, "run-name", 30, owned)
            self.assertEqual(len(executions), 1)

    @staticmethod
    def multi_source_execution():
        bindings = {"base": "addp://engine/3/path/public/" + ONLINE.SOURCE_TABLE + "?type=table&item_id=5",
                    "mapped": "addp://engine/3/path/public/" + ONLINE.NATIVE_TARGET + "?type=table&item_id=7"}
        fields = {"base": ["id", "region", "status", "amount", "internal_note"],
                  "mapped": ["id", "region_name", "amount", "generated_label"],
                  "target": ["id", "combined_label", "combined_amount"]}
        def ref(port, locator):
            return {"port": port, "locator": locator, "schema_snapshot": {"hash": "sha256:" + port,
                    "fields": [{"name": name} for name in fields[port]]}}
        target = "addp://engine/3/path/public/" + ONLINE.MULTI_TARGET + "?type=table"
        output = dict(ref("target", target), write_mode="replace")
        mappings = [("base", "id", "id"), ("base", "region", "combined_label"),
                    ("mapped", "region_name", "combined_label"), ("base", "amount", "combined_amount"),
                    ("mapped", "amount", "combined_amount")]
        execution = {"execution_id": "multi-execution", "records_read": 4, "records_written": 4, "metadata": {"lineage_facts": {
            "schema_version": "addp.lineage-facts/v1", "inputs": [ref(port, locator) for port, locator in bindings.items()],
            "outputs": [output], "operations": [{"input_ports": ["base", "mapped"], "output_ports": ["target"],
            "field_lineage_status": "complete", "field_mappings": [{"input_port": port, "output_port": "target",
            "source_field": source, "target_field": field, "transformation": "derived"} for port, source, field in mappings]}]}}}
        return execution, bindings, target

    def test_multi_source_frozen_evidence_rejects_partial_or_guessed_origins(self):
        execution, bindings, target = self.multi_source_execution()
        self.assertEqual(ONLINE.validate_multi_source_execution(execution, bindings, target),
                         {"base": "sha256:base", "mapped": "sha256:mapped", "target": "sha256:target"})
        mutations = {
            "missing source": lambda f: f["inputs"].pop(),
            "wrong port": lambda f: f["inputs"][0].update(port="mapped"),
            "query alias snapshot": lambda f: f["inputs"][0]["schema_snapshot"]["fields"][1].update(name="label", path=["label"]),
            "invented relational path": lambda f: f["inputs"][0]["schema_snapshot"]["fields"][0].update(path=["id"]),
            "missing origin": lambda f: f["operations"][0]["field_mappings"].pop(),
            "row-only origin": lambda f: f["operations"][0]["field_mappings"][0].update(source_field="status"),
            "wrong transformation": lambda f: f["operations"][0]["field_mappings"][1].update(transformation="direct"),
            "wrong output": lambda f: f["outputs"][0].update(locator=bindings["base"]),
            "unavailable": lambda f: f["operations"][0].update(field_lineage_status="unavailable"),
        }
        for label, mutate in mutations.items():
            with self.subTest(label=label):
                changed = json.loads(json.dumps(execution))
                mutate(changed["metadata"]["lineage_facts"])
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.validate_multi_source_execution(changed, bindings, target)

    def test_multi_source_scenario_preserves_inputs_parameters_and_exact_graph_origins(self):
        execution, bindings, target = self.multi_source_execution()
        source = {"id": 5, "node_id": 9, "full_name": "public." + ONLINE.SOURCE_TABLE, "item_type": "table"}
        mapped = {"id": 7, "node_id": 9, "full_name": "public." + ONLINE.NATIVE_TARGET, "item_type": "table"}
        result_item = {"id": 12, "node_id": 9, "full_name": "public." + ONLINE.MULTI_TARGET, "item_type": "table"}
        def create(client, payload, deadline, owned):
            query = payload["config"]["source"]["query"]
            self.assertEqual(query["inputs"], [{"name": port, "locator": locator} for port, locator in bindings.items()])
            self.assertEqual(query["parameters"], {"status": "active", "minimum": 3})
            self.assertIn("WITH joined", query["statement"])
            self.assertIn(" JOIN ", query["statement"])
            self.assertIn("UNION ALL", query["statement"])
            self.assertEqual([f["source"] for f in payload["config"]["transforms"][0]["fields"]], ["id", "label", "amount"])
            owned.append(99)
            return 99, execution
        owned = []
        with patch.object(ONLINE, "find_item", return_value=mapped), patch.object(ONLINE, "wait_transfer_target", return_value=result_item), patch.object(ONLINE.SUPPORT, "create_and_run_task", side_effect=create), patch.object(ONLINE, "wait_field_graph", return_value={}) as graphs, patch.object(ONLINE, "validate_graph_snapshots") as snapshots:
            report = ONLINE.run_multi_source_lineage(object(), 3, source, {"execution_ids": ["initial", "replacement", "hop"]}, "name", 30, owned)
        self.assertEqual(owned, [99])
        self.assertEqual(graphs.call_count, 3)
        self.assertEqual(snapshots.call_count, 3)
        self.assertEqual(graphs.call_args_list[1].args[3], {(5, "region", 12, "combined_label", "derived", "multi-execution"),
                         (7, "region_name", 12, "combined_label", "derived", "multi-execution"),
                         (5, "status", 7, "region_name", "direct", "replacement")})
        self.assertTrue(report["cte_join_union_verified"])

    @staticmethod
    def mongodb_execution(identifier="mongo-first"):
        source_locator = "addp://engine/4/path/transfer_fixture/activities?type=collection&item_id=20"
        return {"execution_id": identifier, "status": "success", "records_read": 3, "records_written": 3, "metadata": {"lineage_facts": {
            "schema_version": "addp.lineage-facts/v1",
            "inputs": [{"port": "source", "locator": source_locator, "schema_snapshot": {"hash": "sha256:mongo", "fields": [{"name": source, "path": source.split(".")} for source, _ in ONLINE.MONGODB_FIELDS]}}],
            "outputs": [{"port": "target", "locator": "addp://engine/3/path/public/" + ONLINE.MONGODB_TARGET + "?type=table", "schema_snapshot": {"hash": "sha256:ods", "fields": [{"name": target} for _, target in ONLINE.MONGODB_FIELDS]}}],
            "operations": [{"field_lineage_status": "complete", "field_mappings": [{"input_port": "source", "output_port": "target", "source_field": source, "target_field": target, "transformation": "direct"} for source, target in ONLINE.MONGODB_FIELDS]}],
        }}}

    def test_mongodb_source_grant_revokes_on_success_failure_and_unknown_issuance(self):
        source = {"id": 20, "node_id": 19, "engine_id": 4, "full_name": ONLINE.MONGODB_SOURCE,
                  "item_type": "collection", "fingerprint": "source-fingerprint"}
        for failure in (None, "scenario", "issuance", "target-issuance", "identity", "wrong-preview", "cleanup"):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as directory:
                identifier = str(uuid.uuid4())
                target_grant = str(uuid.uuid4())
                rejected = str(uuid.uuid4())
                issuer, client = Mock(), Mock()
                visible = False
                lifecycle = Mock(pending=[])
                lifecycle.target = ONLINE.REGISTRATION.ExactRecordGrants.target
                def grant(*args):
                    nonlocal visible
                    self.assertEqual(args, (4, "transfer_fixture", "activities", "collection"))
                    visible = True
                    lifecycle.pending.append({"request_id": identifier,
                        "target": lifecycle.target(4, "transfer_fixture", "activities", "collection")})
                    if failure == "issuance":
                        raise ONLINE.SuiteError("issuance response lost")
                    return {"request_id": identifier, "item_fingerprint": source["fingerprint"]}
                def cleanup():
                    nonlocal visible
                    if failure == "cleanup":
                        raise ONLINE.SuiteError("private cleanup failure")
                    visible = False
                    lifecycle.pending.clear()
                lifecycle.grant.side_effect = grant
                lifecycle.cleanup.side_effect = cleanup
                route = "/api/v1/meta/items/by-catalog-path?engine_id=4&catalog_path=transfer_fixture.activities"
                ods_locator = f"addp://engine/3/path/public/{ONLINE.MONGODB_TARGET}?type=table&item_id=22"
                ods_paths = {ONLINE.fixture_table_catalog_route(3, ONLINE.MONGODB_TARGET): (404,), ONLINE.fixture_table_preview_route(ods_locator): (403,)}
                ods_revocation_checks = []
                metadata_statuses = []
                preview_statuses = []
                source_preview = ONLINE.fixture_table_preview_route("addp://engine/4/path/transfer_fixture/activities?type=collection&item_id=20")
                def request(method, path, expected, body=None):
                    if path == source_preview:
                        status = 200 if visible else 403
                        self.assertEqual((method, expected), ("GET", (status,)))
                        preview_statuses.append(status)
                        rows = [{"_id": "activity-2", "status": "inactive"}, {"_id": "activity-1", "status": "active"},
                                {"_id": "activity-3", "status": "active"}]
                        if failure == "wrong-preview":
                            rows[0]["status"] = "active"
                        return SimpleNamespace(payload={"preview_type": "table", "data": {"rows": rows}} if visible else {})
                    if path == route:
                        status = 200 if visible else 404
                        self.assertEqual((method, expected), ("GET", (status,)))
                        metadata_statuses.append(status)
                        item = dict(source, fingerprint="different") if failure == "identity" else source
                        return SimpleNamespace(payload=item if visible else {"error": "hidden"})
                    if path in ods_paths:
                        self.assertFalse(visible)
                        self.assertEqual((method, expected), ("GET", ods_paths[path]))
                        ods_revocation_checks.append(path)
                        return SimpleNamespace(payload={"error": "hidden"})
                    self.assertEqual((method, path, expected), ("POST", "/api/v1/system/engine-access/read-observations/current-source", (403,)))
                    self.assertFalse(visible)
                    return SimpleNamespace(payload={"error": "denied"})
                client.request.side_effect = request
                env = {"ONLINE_SUITE": "transfer-relational-sql-etl",
                       "ADDP_ONLINE_ARTIFACT_DIR": directory, "ADDP_ONLINE_TEST_RUN_ID": "test-run"}
                with patch.dict(os.environ, env), patch.object(ONLINE, "import_module") as hosted, patch.object(ONLINE, "TransferScenarioReadGrants", return_value=lifecycle) as factory, patch.object(
                        ONLINE, "wait_for_scan", return_value="scan-id") as scan, patch.object(
                        ONLINE, "read_scanned_fixture_item", return_value=source) as scanned, patch.object(
                        ONLINE.REGISTRATION, "read_exact_record_authorization_facts",
                        return_value={"item_fingerprint": source["fingerprint"]}) as facts, patch.object(
                        ONLINE, "verify_unreadable_source_execution", return_value=rejected) as denied, patch.object(
                        ONLINE, "verify_mongodb_nodes", return_value={}) as nodes, patch(
                        "sys.stderr", new_callable=io.StringIO) as stderr:
                    def run():
                        with ONLINE.mongodb_source_access(issuer, client, 2, 4, 30) as state:
                            self.assertEqual(state["source"], source)
                            ods = {"engine_id": 3, "item_id": 22, "locator": ods_locator}
                            state["proof"]["ods_target_access"] = ods
                            lifecycle.pending.append({"request_id": target_grant,
                                "target": lifecycle.target(3, "public", ONLINE.MONGODB_TARGET, "table", "schema")})
                            if failure == "target-issuance":
                                raise ONLINE.SuiteError("ODS issuance response lost")
                            ods.update(grant_request_id=target_grant, visible_after_grant=True, field_lineage_verified=True)
                            if failure == "scenario":
                                raise ONLINE.SuiteError("later scenario failed")
                            state["transfer"] = {"task_id": 7, "target_item_id": 22, "records_read": 3, "records_written": 3,
                                "rerun_verified": True, "execution_ids": [str(uuid.uuid4()), str(uuid.uuid4())]}
                            if failure == "cleanup":
                                raise ONLINE.SuiteError("primary scenario failed")
                    if failure is None:
                        run()
                        denied.assert_called_once_with(client, 7, 30)
                        nodes.assert_called_once()
                    else:
                        message = {"scenario": "later scenario failed", "issuance": "issuance response lost", "target-issuance": "ODS issuance response lost",
                                   "identity": "MongoDB source Grant and visible DataItem identity differ",
                                   "wrong-preview": "MongoDB Manager preview differs",
                                   "cleanup": "primary scenario failed"}[failure]
                        with self.assertRaisesRegex(ONLINE.SuiteError, message):
                            run()
                    factory.assert_called_once_with(issuer, client, 2, action="read", scan_preparation=True, table_write_preparation=True)
                    hosted.return_value.deployment_secret.assert_called_once()
                    self.assertEqual(scan.call_args.args[:2], (issuer, 4))
                    self.assertEqual(scan.call_args.kwargs["targets"], ["addp://engine/4/path/transfer_fixture/activities?type=collection"])
                    facts.assert_called_once_with(issuer, lifecycle.target(4, "transfer_fixture", "activities", "collection"))
                    lifecycle.cleanup.assert_called_once()
                    proof = json.loads((Path(directory) / "mongodb-source-access.json").read_text())
                    self.assertEqual(proof["grant_request_ids"], [identifier])
                    scanned.assert_called_once_with(2, 4, "scan-id", ONLINE.MONGODB_SOURCE)
                    self.assertTrue(proof["preview_denied_before_grant"])
                    expected_preview = [403] if failure in ("identity", "issuance") else [403, 200]
                    if failure != "cleanup":
                        expected_preview.append(403)
                        self.assertTrue(proof["preview_denied_after_revoke"])
                    self.assertEqual(preview_statuses, expected_preview)
                    if failure in (None, "scenario", "target-issuance"):
                        self.assertEqual(proof["preview_rows_verified"], 3)
                        ods = proof["ods_target_access"]
                        self.assertEqual(ods["grant_request_id"], target_grant)
                        self.assertEqual(ods["grant_revoked"], failure != "target-issuance")
                        self.assertTrue(ods["grant_cleanup_verified"] and ods["hidden_after_revoke"] and ods["preview_denied_after_revoke"])
                        self.assertEqual(ods_revocation_checks, list(ods_paths))
                    if failure == "cleanup":
                        self.assertEqual(metadata_statuses, [404, 200])
                        self.assertEqual(proof["result"], "failed")
                        self.assertIn("MongoDB source Grant cleanup also failed", stderr.getvalue())
                        self.assertNotIn("private cleanup failure", stderr.getvalue())
                    else:
                        self.assertEqual(metadata_statuses, [404, 404] if failure == "issuance" else [404, 200, 404])
                        self.assertFalse(visible)
                        self.assertTrue(proof["grants_revoked"])
                        self.assertTrue(proof["source_read_denied_after_revoke"])
                        self.assertEqual(proof["result"], "passed" if failure is None else "incomplete")
                if failure == "issuance":
                    denied.assert_not_called()

    def test_mongodb_database_and_root_use_distinct_scanned_documents(self):
        from urllib.parse import parse_qs, urlsplit
        for fault in ("", "wrong_db", "stale_scan", "reused_execution", "leak"):
            with self.subTest(fault=fault):
                items = {name: dict(id=index, full_name=name, item_type="collection", engine_id=4, fingerprint=str(index))
                         for index, name in enumerate(ONLINE.MONGODB_DOCUMENTS, 1)}
                grants = Mock()
                grants.target = ONLINE.REGISTRATION.ExactRecordGrants.target
                def request(method, path, statuses):
                    query = parse_qs(urlsplit(path).query)
                    if "catalog_path" in query:
                        return SimpleNamespace(payload=items[query["catalog_path"][0]] if statuses == (200,) else {})
                    if statuses == (403,):
                        return SimpleNamespace(payload={"error": "denied", "data": ["leak"]} if fault == "leak" else {"error": "denied"})
                    value = query["locator"][0]
                    name = next(name for name, row in items.items() if ONLINE.SUPPORT.build_item_locator(4, row) == value)
                    if fault == "wrong_db" and name == "transfer_neighbor.later":
                        name = "transfer_fixture.later"
                    rows = [{"_id": key, "status": status} for key, status in ONLINE.MONGODB_DOCUMENTS[name].items()]
                    return SimpleNamespace(payload=dict(preview_type="table", data=dict(rows=rows)))
                grants.consumer.request.side_effect = request
                proof = dict(scan_execution_id="first", rejected_execution_id="earlier", successful_execution_ids=["a", "b"])
                with patch.object(ONLINE, "wait_for_scan", side_effect=["second", "first" if fault == "stale_scan" else "third", "last"]), patch.object(
                        ONLINE, "read_scanned_fixture_item", side_effect=lambda t,e,s,n: items[n]), patch.object(
                        ONLINE.REGISTRATION, "sole_node_read", side_effect=[nullcontext({}), nullcontext({})]) as scope, patch.object(
                        ONLINE.subprocess, "run") as fixture, patch.object(ONLINE, "verify_unreadable_source_execution",
                        return_value="earlier" if fault == "reused_execution" else "expired"):
                    def run():
                        return ONLINE.verify_mongodb_nodes(grants, 2, 4, items[ONLINE.MONGODB_SOURCE], 30, proof, 7)
                    if fault:
                        with self.assertRaises(ONLINE.SuiteError):
                            run()
                        continue
                    evidence = run()
                    self.assertEqual([c.args[0][-1] for c in fixture.call_args_list], ["mongodb-node-seed", "mongodb-root-seed"])
                    self.assertEqual([(len(c.args[1]["segments"]), c.kwargs["recursive"]) for c in scope.call_args_list],
                                     [(2, False), (1, True)])
                    direct, whole = evidence["database"], evidence["engine"]
                    self.assertEqual(direct["after_insert"]["transfer_neighbor.activities"]["status"], 403)
                    self.assertEqual(direct["after_insert"]["transfer_fixture.later"]["rows"], 1)
                    self.assertEqual([r["status"] for r in direct["after_revoke"].values()], [403]*3)
                    self.assertEqual([r["status"] for r in whole["after_insert"].values()], [200]*4)
                    self.assertEqual([r["status"] for r in whole["after_expiry"].values()], [403]*4)

    def test_mongodb_read_observation_uses_system_for_grant_and_revoke(self):
        grants = ONLINE.TransferScenarioReadGrants.__new__(ONLINE.TransferScenarioReadGrants)
        grants.consumer = Mock()
        target = grants.target(4, "transfer_fixture", "activities", "collection")
        grants.consumer.request.return_value = SimpleNamespace(payload={"observed_at": "2026-11-11T00:00:00Z"})
        for allowed, phase in ((False, "visibility_before_grant"), (True, "visibility_after_grant"),
                               (False, "visibility_after_revoke")):
            grants.observe(target, allowed, phase=phase)
            self.assertEqual(grants.phase, phase)
            grants.consumer.request.assert_called_with(
                "POST", "/api/v1/system/engine-access/read-observations/current-source",
                (200,) if allowed else (403,), {"targets": [target]})
        for payload in ({}, None):
            grants.consumer.request.return_value = SimpleNamespace(payload=payload)
            with self.assertRaises(ONLINE.REGISTRATION.MetadataGrantError):
                grants.observe(target, True)
        grants.consumer.request.side_effect = ONLINE.SuiteError("observation rejected")
        with self.assertRaisesRegex(ONLINE.SuiteError, "observation rejected"):
            grants.observe(target, False)

    def test_mongodb_source_grant_rejects_another_suite_before_any_request(self):
        client = Mock()
        with patch.dict(os.environ, {"ONLINE_SUITE": "other"}), self.assertRaisesRegex(ONLINE.SuiteError, "dedicated Hosted suite"):
            with ONLINE.mongodb_source_access(client, client, 2, 4, 30):
                self.fail("foreign suite was admitted")
        client.request.assert_not_called()

    def test_mongodb_frozen_evidence_rejects_aliases_wrong_endpoints_and_incomplete_mappings(self):
        locator = self.mongodb_execution()["metadata"]["lineage_facts"]["inputs"][0]["locator"]
        self.assertEqual(ONLINE.validate_mongodb_execution(self.mongodb_execution(), locator, 3), ("sha256:mongo", "sha256:ods"))
        mutations = {
            "alias": lambda facts: facts["inputs"][0]["schema_snapshot"]["fields"][2].update(name="activity_date_raw"),
            "source": lambda facts: facts["inputs"][0].update(locator="other-source"),
            "target": lambda facts: facts["outputs"][0].update(locator="addp://engine/4/path/public/" + ONLINE.MONGODB_TARGET),
            "missing_mapping": lambda facts: facts["operations"][0]["field_mappings"].pop(),
            "wrong_structured_path": lambda facts: facts["inputs"][0]["schema_snapshot"]["fields"][5].update(path=["nickName"]),
            "wrong_path": lambda facts: facts["operations"][0]["field_mappings"][5].update(source_field="nickName"),
        }
        for label, mutate in mutations.items():
            with self.subTest(label=label):
                execution = self.mongodb_execution()
                mutate(execution["metadata"]["lineage_facts"])
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.validate_mongodb_execution(execution, locator, 3)
        execution = self.mongodb_execution()
        execution["records_written"] = 6
        with self.assertRaisesRegex(ONLINE.SuiteError, "three rows"):
            ONLINE.validate_mongodb_execution(execution, locator, 3)

    def test_mongodb_ods_grant_binds_the_automatic_scan_to_the_same_consumer_item(self):
        parent, scan_id, grant_id = (str(uuid.uuid4()) for _ in range(3))
        execution = self.mongodb_execution(parent)
        execution["metadata"]["metadata_scan"] = {"status": "submitted", "execution_id": scan_id}
        identity = {"tenant_id": "2", "principal_id": "31"}
        scan = {"module": "meta", "task_type": "scan", "source": "transfer", "parent_execution_id": parent,
                "tenant_id": 2, "triggered_by": 31, "scan_context": {"engine_id": 3, "scan_depth": "deep"}}
        item = {"id": 22, "engine_id": 3, "full_name": f"public.{ONLINE.MONGODB_TARGET}", "item_type": "table", "fingerprint": "ods-fingerprint"}
        route = ONLINE.fixture_table_catalog_route(3, ONLINE.MONGODB_TARGET)
        for failure in (None, "scan", "visible-before", "item-id", "fingerprint", "grant-fingerprint"):
            with self.subTest(failure=failure):
                steps = []
                client, grants = Mock(), Mock()
                state = {"grants": grants, "proof": {}}
                def get_scan(client, module, identifier, timeout):
                    self.assertEqual((module, identifier, timeout), ("meta", scan_id, 30))
                    steps.append("scan")
                    return dict(scan, parent_execution_id="other") if failure == "scan" else scan
                def read(tenant, engine, identifier, table, *, execution_id):
                    self.assertEqual(table, ONLINE.MONGODB_TARGET)
                    self.assertEqual((tenant, engine, execution_id, identifier), (2, 3, parent, scan_id))
                    steps.append("scan-item")
                    return item
                def request(method, path, expected):
                    self.assertEqual((method, path), ("GET", route))
                    if expected == (404,):
                        steps.append("hidden")
                        if failure == "visible-before":
                            raise ONLINE.SuiteError("unexpected 200 before Grant")
                        return SimpleNamespace(payload={"error": "hidden"})
                    self.assertEqual(expected, (200,))
                    steps.append("visible")
                    changed = {"item-id": {"id": 99}, "fingerprint": {"fingerprint": "other"}}.get(failure, {})
                    return SimpleNamespace(payload=dict(item, **changed))
                def grant(*args, **kwargs):
                    self.assertEqual(args, (3, "public", ONLINE.MONGODB_TARGET, "table"))
                    self.assertEqual(kwargs, {"namespace_term": "schema"})
                    steps.append("grant")
                    return {"request_id": grant_id, "boundary_hash": "a" * 64,
                            "item_fingerprint": "other" if failure == "grant-fingerprint" else item["fingerprint"]}
                client.request.side_effect = request
                grants.grant.side_effect = grant
                with patch.object(ONLINE, "wait_owner_execution", side_effect=get_scan), patch.object(ONLINE, "read_scanned_fixture_item", side_effect=read):
                    if failure is None:
                        self.assertEqual(ONLINE.grant_mongodb_ods_read(client, state, identity, 3, execution, 30), item)
                        self.assertTrue(state["proof"]["ods_target_access"]["visible_after_grant"])
                    else:
                        with self.assertRaises(ONLINE.SuiteError):
                            ONLINE.grant_mongodb_ods_read(client, state, identity, 3, execution, 30)
                        self.assertFalse(state["proof"].get("ods_target_access", {}).get("visible_after_grant"))
                expected = ["scan", "scan-item", "hidden", "grant", "visible"]
                self.assertEqual(steps, expected[:{"scan": 1, "visible-before": 3}.get(failure, 5)])

    def test_mongodb_reruns_one_task_and_requires_all_latest_automatic_proofs(self):
        source = {"id": 20, "node_id": 21, "full_name": ONLINE.MONGODB_SOURCE, "item_type": "collection"}
        pg_source = {"id": 5, "node_id": 9}
        target = {"id": 22, "node_id": 9, "full_name": "public." + ONLINE.MONGODB_TARGET, "item_type": "table", "fingerprint": "ods-fingerprint"}
        access = {"proof": {"ods_target_access": {"fingerprint": target["fingerprint"]}}}
        calls, proofs, owned = [], [], []
        executions = iter(["mongo-first", "mongo-rerun"])
        def request(method, path, expected, payload=None):
            calls.append((method, path, payload))
            if method == "POST" and path == "/api/v1/transfer/task-definitions":
                self.assertTrue(payload["auto_scan_metadata"])
                query = payload["config"]["source"]["query"]
                self.assertEqual(query["language"], "mql")
                self.assertEqual(json.loads(query["statement"]), {"aggregate": "activities", "pipeline": [{"$project": {"_id": 0, **{f"source_{target}": "$" + source for source, target in ONLINE.MONGODB_FIELDS}}}]})
                self.assertIn("/engine/3/path/public?", payload["config"]["target"]["parent_locator"])
                self.assertEqual([(field["source"], field["target"]) for field in payload["config"]["transforms"][0]["fields"]], [(f"source_{target}", target) for _, target in ONLINE.MONGODB_FIELDS])
                return SimpleNamespace(payload={"id": 30})
            if method == "POST" and path == "/api/v1/transfer/task-definitions/30/start":
                return SimpleNamespace(payload={"execution_id": next(executions)})
            if method == "GET" and path.startswith("/api/v1/transfer/executions/"):
                return SimpleNamespace(payload=self.mongodb_execution(path.rsplit("/", 1)[1]))
            if method == "GET" and path == ONLINE.fixture_table_catalog_route(3, ONLINE.MONGODB_TARGET):
                return SimpleNamespace(payload=target)
            raise AssertionError("unexpected call (manual scans/collects forbidden): " + method + " " + path)
        def proof(client, item_id, field, expected, timeout):
            proofs.append(expected)
            source_field = next(iter(expected))[1]
            return {"nodes": [{"item_id": 20, "field_name": source_field, "schema_snapshot_hash": "sha256:mongo", "engine_id": 4},
                              {"item_id": 22, "field_name": field, "schema_snapshot_hash": "sha256:ods", "engine_id": 3}]}
        with patch.object(ONLINE, "grant_mongodb_ods_read", return_value=target) as grant, patch.object(ONLINE.time, "sleep"), patch.object(ONLINE, "wait_field_graph", side_effect=proof):
            report = ONLINE.run_mongodb_lineage(SimpleNamespace(request=request), 4, 3, source, pg_source, "run-name", 30, owned, access=access, identity={})
        grant.assert_called_once()
        self.assertEqual(grant.call_args.args[4]["execution_id"], "mongo-first")
        self.assertEqual(owned, [30])
        self.assertEqual([call[1] for call in calls if call[0] == "POST"], ["/api/v1/transfer/task-definitions", "/api/v1/transfer/task-definitions/30/start", "/api/v1/transfer/task-definitions/30/start"])
        self.assertEqual(len(proofs), 12)
        self.assertEqual(report["execution_ids"], ["mongo-first", "mongo-rerun"])
        self.assertTrue(report["automatic_collection_verified"])
        self.assertTrue(report["rerun_verified"])
        self.assertEqual(access["proof"]["ods_target_access"]["latest_lineage_execution_id"], "mongo-rerun")
        self.assertEqual(report["expected_edges"], sorted((20, source, 22, target, "direct", "mongo-rerun") for source, target in ONLINE.MONGODB_FIELDS))

    def test_mongodb_engine_projection_and_distinct_engine_requirement(self):
        engine = {"id": 4, "name": "mongo", "resource_type": "mongodb", "lifecycle_state": "active", "connection_status": "online"}
        client = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=[engine]))
        self.assertEqual(ONLINE.validate_engine(client, 4, "mongo", "mongodb", ONLINE.time.monotonic() + 1)["engine_type"], "mongodb")
        with self.assertRaisesRegex(ONLINE.SuiteError, "distinct Engine"):
            ONLINE.run_mongodb_lineage(client, 4, 4, {}, {}, "run-name", 30, [], access={}, identity={})

    @staticmethod
    def execution_with_snapshots():
        return {"metadata": {"lineage_facts": {
            "schema_version": "addp.lineage-facts/v1",
            "inputs": [{"port": "source", "schema_snapshot": {"hash": "sha256:source", "fields": [{"name": "id"}]}}],
            "outputs": [{"port": "target", "schema_snapshot": {"hash": "sha256:target", "fields": [{"name": "id"}]}}],
            "operations": [{"field_lineage_status": "complete"}],
        }}}

    def test_owner_schemas_are_required_and_meta_must_use_the_same_snapshots(self):
        execution = self.execution_with_snapshots()
        self.assertEqual(ONLINE.execution_schema_hashes(execution), ("sha256:source", "sha256:target"))
        for resource in ("inputs", "outputs"):
            with self.subTest(resource=resource):
                execution = self.execution_with_snapshots()
                execution["metadata"]["lineage_facts"][resource][0]["schema_snapshot"]["fields"] = []
                with self.assertRaisesRegex(ONLINE.SuiteError, "frozen source/target schema"):
                    ONLINE.execution_schema_hashes(execution)
        execution = self.execution_with_snapshots()
        execution["metadata"]["lineage_facts"]["operations"][0]["field_lineage_status"] = "unavailable"
        with self.assertRaisesRegex(ONLINE.SuiteError, "complete field lineage"):
            ONLINE.execution_schema_hashes(execution)
        graph = self.field_graph()
        ONLINE.validate_graph_snapshots(graph, {5: "sha256:table-5", 7: "sha256:table-7", 11: "sha256:table-11"})
        with self.assertRaisesRegex(ONLINE.SuiteError, "frozen execution schemas"):
            ONLINE.validate_graph_snapshots(graph, {5: "wrong", 7: "sha256:table-7", 11: "sha256:table-11"})

    @staticmethod
    def query_execution(identifier, bindings, target, rows):
        # Match ExecutionWithDevTask: Observe removes snapshots/operations,
        # while the owner's durable write outputs are projected at top level.
        return {"execution_id": identifier, "rows_affected": rows,
                "outputs": {"execution_id": identifier, "target_locator": target, "row_count": rows},
                "metadata": {"lineage_facts": {"schema_version": "addp.lineage-facts/v1",
                    "inputs": [{"port": "input." + key, "locator": ONLINE.canonical_table_locator(locator)} for key, locator in bindings.items()],
                    "outputs": [{"port": "target", "locator": target, "write_mode": "replace"}],
                    "operations": None}}}

    def test_orchestrated_child_rejects_wrong_owner_parent_and_task(self):
        child = {"parent_execution_id": "parent", "module": "develop", "task_type": "query", "source": "orchestrator", "source_task_id": "8", "tenant_id": 2, "status": "success"}
        ONLINE.validate_orchestrated_child(child, "parent", "develop", 8)
        for key, value in {"parent_execution_id": "older-parent", "module": "orchestrator", "task_type": "sync", "source_task_id": "9", "source": "manual", "status": "failed"}.items():
            with self.subTest(key=key), self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_orchestrated_child(dict(child, **{key: value}), "parent", "develop", 8)

    def test_readset_identity_uses_native_paths_and_not_selector_item_ids(self):
        uri = "addp://engine/3/path/public/ods?type=table"
        self.assertEqual(ONLINE.canonical_table_locator(uri + "&item_id=22"), uri)
        self.assertEqual(ONLINE.canonical_table_locator(uri), uri)
        for invalid in ("opaque", uri.replace("engine/3", "engine/0"), uri.replace("type=table", "type=collection"), uri + "#field", "addp://engine/3/path/public?type=table"):
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.canonical_table_locator(invalid)

    def test_query_safe_projection_rejects_wrong_readset_and_write_outputs(self):
        bindings, target = {"ods": "addp://engine/3/path/public/ods?type=table&item_id=22"}, "addp://engine/3/path/public/dim?type=table&item_id=23"
        def proof():
            return self.query_execution("query", bindings, target, 3)
        ONLINE.validate_query_facts(proof(), bindings, target, 3)
        for mutate in (
            lambda value: value.update(rows_affected=6),
            lambda value: value["outputs"].update(target_locator="other"),
            lambda value: value["outputs"].update(execution_id="older-query"),
            lambda value: value["outputs"].update(row_count=6),
            lambda value: value["metadata"]["lineage_facts"]["inputs"].clear(),
            lambda value: value["metadata"]["lineage_facts"]["inputs"][0].update(locator="wrong-engine"),
            lambda value: value["metadata"]["lineage_facts"]["outputs"][0].update(write_mode="append"),
            lambda value: value["metadata"]["lineage_facts"]["outputs"][0].update(locator="wrong-target"),
        ):
            execution = proof()
            mutate(execution)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_query_facts(execution, bindings, target, 3)
        legacy = proof()
        legacy["metadata"]["outputs"] = legacy.pop("outputs")
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.validate_query_facts(legacy, bindings, target, 3)

    def test_chain_graph_hashes_reject_mixed_sources_fields_and_unknown_items(self):
        hashes = {20: "sha256:mongo", 22: "sha256:ods"}
        allowed = {20, 22, 23, 24}
        graph = {"nodes": [{"item_id": 22, "schema_snapshot_hash": "sha256:ods"}, {"item_id": 23, "schema_snapshot_hash": "sha256:dim"}]}
        ONLINE.merge_graph_snapshots(graph, hashes, allowed)
        self.assertEqual(hashes[23], "sha256:dim")
        for item, snapshot in ((22, "other-read-schema"), (23, "other-target-schema"), (99, "sha256:unknown"), (24, "")):
            with self.subTest(item=item), self.assertRaises(ONLINE.SuiteError):
                ONLINE.merge_graph_snapshots({"nodes": [{"item_id": item, "schema_snapshot_hash": snapshot}]}, hashes, allowed)

    def test_parent_safe_projection_requires_identity_and_only_child_uuid_references(self):
        parent = {"execution_id": str(uuid.uuid4()), "module": "orchestrator", "task_type": "orchestration",
                  "source_task_id": "10", "status": "success", "metadata": {"step_results": {
                      key: {"status": "success", "result": {"execution_id": str(uuid.uuid4())}}
                      for key in ("ods", "dim", "dwd")}}}
        before = copy.deepcopy(parent)
        ONLINE.validate_orchestrated_parent(parent, parent["execution_id"], 10)
        self.assertEqual(parent, before)
        broken = [dict(parent, **{key: value}) for key, value in {
            "execution_id": "other", "module": "transfer", "task_type": "sync", "source_task_id": "11",
            "status": "failed", "tenant_id": 2, "execution_config": {"private": "secret"},
            "execution_authorization_id": 9}.items()]
        for field in ("lineage_facts", "unknown"):
            value = copy.deepcopy(parent)
            value["metadata"][field] = {}
            broken.append(value)
        for identifier in (None, 2, "not-a-uuid", str(uuid.UUID(int=0)), str(uuid.uuid4()).upper()):
            value = copy.deepcopy(parent)
            value["metadata"]["step_results"]["ods"]["result"]["execution_id"] = identifier
            broken.append(value)
        for section, field in (("result", "outputs"), (None, "raw_response")):
            value = copy.deepcopy(parent)
            step = value["metadata"]["step_results"]["ods"]
            (step[section] if section else step)[field] = {"private": "secret"}
            broken.append(value)
        for value in broken:
            with self.subTest(parent=value), self.assertRaises(ONLINE.SuiteError):
                ONLINE.validate_orchestrated_parent(value, parent["execution_id"], 10)

    def test_dim_read_orchestration_verifies_real_query_and_parent(self):
        parent, child = (str(uuid.uuid4()) for _ in range(2))
        paths = []
        client = Mock()
        client.request.side_effect = [
            SimpleNamespace(payload={"id": 40, "tenant_id": 2}),
            SimpleNamespace(payload={"id": 41, "tenant_id": 2}),
            SimpleNamespace(payload={"execution_id": parent, "status": "pending"}),
            SimpleNamespace(payload={"execution_id": child, "parent_execution_id": parent, "module": "develop",
                                     "source": "orchestrator", "source_task_id": "40", "task_type": "query", "status": "success"}),
            SimpleNamespace(payload={"execution_id": child, "status": "success",
                                     "metadata": {"result": {"columns": ["activity_id"], "rows_count": 0,
                                                             "summary": {"preview_rows": []}}}}),
        ]
        observed = {"execution_id": parent, "module": "orchestrator", "task_type": "orchestration", "source_task_id": "41", "status": "success",
                    "metadata": {"step_results": {"dim_read": {"status": "success", "result": {"execution_id": child}}}}}
        with patch.object(ONLINE, "wait_owner_execution", return_value=observed) as wait:
            proof = ONLINE.verify_dim_read_orchestration(client, 3, 2, "run", 30, paths)
        wait.assert_called_once_with(client, "orchestrator", parent, 30)
        self.assertEqual(proof, {"parent_execution_id": parent, "query_execution_id": child, "row_count": 0})
        self.assertEqual(paths, ["/api/v1/develop/task-definitions/40", "/api/v1/orchestrator/orchestrations/41"])
        query = client.request.call_args_list[0].args[3]["content"]
        self.assertEqual(query["query"], f"SELECT activity_id FROM public.{ONLINE.DIM_TARGET}")
        self.assertNotIn("target_locator", query)
        self.assertEqual(client.request.call_args.args, ("GET", f"/api/v1/develop/executions/{child}/result", (200,)))

    def test_fixture_table_grant_is_revoked_and_receipt_survives_downstream_failure(self):
        for table, filename, evidence_key, outcome in (
            (ONLINE.DIM_TARGET, "dim-table-access.json", "orchestrated_read", "passed"),
            (ONLINE.DWD_TARGET, "dwd-table-access.json", "orchestrated_chain", "passed"),
            (ONLINE.DWD_TARGET, "dwd-table-access.json", "orchestrated_chain", "child_failed"),
            (ONLINE.DWD_TARGET, "dwd-table-access.json", "orchestrated_chain", "wrong_item"),
        ):
            with self.subTest(table=table, outcome=outcome), tempfile.TemporaryDirectory() as directory:
                scanned = {"id": 24, "engine_id": 3, "full_name": f"public.{table}", "item_type": "table", "fingerprint": "fixture-fp"}
                target = ONLINE.REGISTRATION.ExactRecordGrants.target(3, "public", table, "table", "schema")
                route = ONLINE.fixture_table_catalog_route(3, table)
                preview = ONLINE.fixture_table_preview_route(ONLINE.SUPPORT.build_item_locator(3, scanned))
                grant_id = str(uuid.uuid4())
                other_target = ONLINE.DIM_TARGET if table == ONLINE.DWD_TARGET else ONLINE.DWD_TARGET
                other = {"target": ONLINE.REGISTRATION.ExactRecordGrants.target(3, "public", other_target, "table", "schema"), "request_id": "other"}
                exact = {"target": target, "request_id": grant_id}
                client, grants = Mock(), Mock(pending=[other, exact])
                grants.target.return_value = target
                grants.grant.return_value = {"request_id": grant_id, "item_fingerprint": scanned["fingerprint"], "boundary_hash": "a" * 64}
                client.request.side_effect = [SimpleNamespace(payload={}), SimpleNamespace(payload=dict(scanned, id=99 if outcome == "wrong_item" else 24)),
                                              SimpleNamespace(payload={}), SimpleNamespace(payload={})]
                with patch.dict(os.environ, {"ADDP_ONLINE_TEST_RUN_ID": "test-run", "ADDP_ONLINE_ARTIFACT_DIR": directory}), patch.object(
                    ONLINE, "read_scanned_fixture_item", return_value=scanned) as read:
                    with self.assertRaisesRegex(ONLINE.SuiteError, "scanned DataItem" if outcome == "wrong_item" else "downstream failure"):
                        with ONLINE.fixture_table_read_access(client, grants, 2, 3, "scan", "a" * 40, table) as proof:
                            if outcome == "passed":
                                proof[evidence_key] = {"parent_execution_id": "verified-parent"}
                            raise ONLINE.SuiteError("downstream failure")
                read.assert_called_once_with(2, 3, "scan", table)
                grants.grant.assert_called_once_with(3, "public", table, "table", namespace_term="schema")
                grants.cleanup.assert_called_once_with(rows=[exact])
                self.assertEqual(client.request.call_args_list, [call("GET", route, (404,)), call("GET", route, (200,)),
                                                                call("GET", route, (404,)), call("GET", preview, (403,))])
                receipt = json.loads((Path(directory) / filename).read_text())
                self.assertTrue(receipt["grant_revoked"])
                self.assertTrue(receipt["read_denied_after_revoke"])
                self.assertTrue(receipt["preview_denied_after_revoke"])
                self.assertEqual(receipt["item_id"], 24)
                self.assertEqual(receipt["result"], "passed" if outcome == "passed" else "incomplete")
                self.assertEqual(evidence_key in receipt, outcome == "passed")
                self.assertEqual("visible_after_grant" in receipt, outcome != "wrong_item")

    def test_chain_reruns_same_definition_and_only_observes_latest_owner_proofs(self):
        items = {"public." + ONLINE.MONGODB_TARGET: {"id": 22, "full_name": "public." + ONLINE.MONGODB_TARGET, "item_type": "table"},
                 "public." + ONLINE.DIM_TARGET: {"id": 23, "full_name": "public." + ONLINE.DIM_TARGET, "item_type": "table"},
                 "public." + ONLINE.DWD_TARGET: {"id": 24, "full_name": "public." + ONLINE.DWD_TARGET, "item_type": "table"}}
        locators = {key: ONLINE.SUPPORT.build_item_locator(3, value) for key, value in items.items()}
        ods, dim, dwd = (locators["public." + table] for table in (ONLINE.MONGODB_TARGET, ONLINE.DIM_TARGET, ONLINE.DWD_TARGET))
        mongodb = {"target_locator": ods, "target_item_id": 22, "task_id": 7, "source_item_id": 20, "source_engine_id": 4,
                   "source_locator": self.mongodb_execution()["metadata"]["lineage_facts"]["inputs"][0]["locator"], "source_schema_snapshot_hash": "sha256:mongo"}
        created, starts, proofs, paths = [], [], [], []
        identifiers = {(key, str(round_id)): str(uuid.uuid5(uuid.NAMESPACE_URL, f"etl-{key}-{round_id}"))
                       for key in ("root", "ods", "dim", "dwd") for round_id in range(1, 4)}
        identities = {identifier: identity for identity, identifier in identifiers.items()}
        scan_requests = []
        def request(method, path, status, body=None):
            if path == "/api/v1/meta/scan/run/manual":
                self.assertEqual((method, status, len(starts)), ("POST", (201,), 2))
                self.assertEqual(body, {"engine_id": 3, "item_id": 24, "scan_depth": "deep",
                                        "trigger_type": "manual", "force": True})
                scan_requests.append(body)
                return SimpleNamespace(payload={"execution_id": "schema-scan"})
            if path == "/api/v1/meta/executions/schema-scan":
                self.assertEqual((method, status), ("GET", (200,)))
                return SimpleNamespace(payload={"status": "success"})
            if method == "GET":
                if status == (404,):
                    self.assertIn("field_name=person_nickname", path)
                    return SimpleNamespace(payload={})
                self.assertTrue(path.startswith("/api/v1/monitor/executions/by-execution-id/"))
                if path.endswith("/events"):
                    identifier = path.removesuffix("/events").rsplit("/", 1)[1]
                    self.assertIn(identities[identifier][0], ("dim", "dwd"))
                    return SimpleNamespace(payload=self.query_events(identifier))
                identifier = path.rsplit("/", 1)[1]
                key, round_id = identities[identifier]
                module, task = {"ods": ("transfer", 7), "dim": ("develop", 8), "dwd": ("develop", 9)}[key]
                return SimpleNamespace(payload={"execution_id": identifier, "module": module, "source_task_id": str(task), "source": "orchestrator", "parent_execution_id": identifiers["root", round_id], "status": "success", "task_type": "sync" if key == "ods" else "query"})
            if method == "POST" and path.endswith("/execute"):
                starts.append(path)
                return SimpleNamespace(payload={"execution_id": identifiers["root", str(len(starts))], "status": "pending"})
            self.assertEqual(method, "POST")
            created.append((path, body))
            return SimpleNamespace(payload={"id": 7 + len(created), "tenant_id": 2})
        def owner(client, module, identifier, timeout):
            key, round_id = identities[identifier]
            if module == "orchestrator":
                return {"execution_id": identifier, "module": "orchestrator", "task_type": "orchestration", "status": "success",
                        "source_task_id": "10", "completed_at": "2026-10-05T00:00:0" + round_id + "Z",
                        "metadata": {"step_results": {key: {"status": "success", "result": {"execution_id": identifiers[key, round_id]}} for key in ("ods", "dim", "dwd")}}}
            if module == "transfer":
                execution, task = self.mongodb_execution(identifier), 7
            else:
                is_dim = key == "dim"
                bindings = {"ods": ods} if is_dim else {"ods": ods, "dim": dim}
                execution = self.query_execution(identifier, bindings, dim if is_dim else dwd, 3 if is_dim else 2)
                task = 8 if is_dim else 9
            execution.update(module=module, parent_execution_id=identifiers["root", round_id], source="orchestrator", source_task_id=str(task), tenant_id=2, status="success", task_type="sync" if module == "transfer" else "query")
            if module == "transfer":
                return {key: value for key, value in dict(execution, task_id=task).items() if key in {"execution_id", "task_id", "status", "records_read", "records_written", "metadata"}}
            return execution
        hashes = {20: "sha256:mongo", 22: "sha256:ods", 23: "sha256:dim", 24: "sha256:dwd"}
        def graph(client, item_id, field, expected, timeout):
            if len(starts) == 3:
                hashes[24] = "sha256:evolved"
            proofs.append((field, expected))
            identities = {(edge[0], edge[1]) for edge in expected} | {(edge[2], edge[3]) for edge in expected}
            return {"nodes": [{"item_id": item, "field_name": name, "schema_snapshot_hash": hashes[item], "engine_id": 4 if item == 20 else 3} for item, name in identities]}
        with patch.object(ONLINE, "find_item", side_effect=lambda client, engine, full_name, kind: items[full_name]), patch.object(ONLINE, "wait_owner_execution", side_effect=owner), patch.object(ONLINE, "wait_field_graph", side_effect=graph), patch.object(ONLINE, "wait_resource_chain") as resource, patch.object(ONLINE, "evolve_fixture") as evolve, patch.object(ONLINE, "verify_unproven_schema", return_value={"schema_snapshot_hash": "sha256:evolved", "field_graphs": {}}) as unproven, patch.object(ONLINE, "verify_historical_schema", return_value={}) as history:
            dwd_access = {"item_id": 24}
            with self.assertRaisesRegex(ONLINE.SuiteError, "authorized DWD DataItem"):
                ONLINE.run_orchestrated_lineage(SimpleNamespace(request=request), 3, 2, mongodb, "run-name", 30, paths, dwd_access={"item_id": 99})
            report = ONLINE.run_orchestrated_lineage(SimpleNamespace(request=request), 3, 2, mongodb, "run-name", 30, paths, dwd_access=dwd_access)
        self.assertEqual(dwd_access["orchestrated_chain"], report["rounds"][0])
        self.assertEqual(len(created), 3)
        self.assertEqual(starts, ["/api/v1/orchestrator/orchestrations/10/execute"] * 3)
        self.assertEqual(len(paths), 3)
        self.assertEqual(resource.call_count, 3)
        self.assertEqual(len(scan_requests), 1)
        self.assertEqual(report["schema_evolution"]["scan_execution_id"], "schema-scan")
        evolve.assert_called_once_with()
        unproven.assert_called_once_with(unittest.mock.ANY, 24, "sha256:dwd")
        self.assertEqual([call.args[-1] for call in history.call_args_list], ["stale", "closed"])
        self.assertTrue(all(call.args[3] == "2026-10-05T00:00:02Z" for call in history.call_args_list))
        self.assertTrue(all(call.args[2][24] == "sha256:dwd" for call in history.call_args_list))
        self.assertEqual(len(proofs), 36)
        date = next(expected for field, expected in reversed(proofs) if field == "activity_date")
        self.assertEqual({edge[5] for edge in date}, {identifiers[key, "3"] for key in ("ods", "dim", "dwd")})
        self.assertEqual(len(date), 3)
        self.assertIn((23, "activity_date", 24, "activity_date", "derived", identifiers["dwd", "3"]), date)
        self.assertTrue(any(field == "person_display_name" for field, _ in proofs))
        self.assertEqual(mongodb["latest_execution_id"], identifiers["ods", "3"])
        self.assertEqual(report["schema_evolution"]["old_hash"], "sha256:dwd")
        self.assertEqual(report["schema_evolution"]["new_hash"], "sha256:evolved")
        self.assertEqual([value["parent_execution_id"] for value in report["rounds"]], [identifiers["root", str(round_id)] for round_id in range(1, 4)])
        steps = created[2][1]["steps"]
        self.assertEqual([(step["provider"], step["task_type"], step["depends_on"]) for step in steps], [("transfer", "sync", []), ("develop", "query", ["ods"]), ("develop", "query", ["dim"])])

    def test_resource_chain_rejects_stale_or_fabricated_parent_evidence(self):
        expected = {(20, 22, "child")}
        edge = {"source": {"item_id": 20}, "target": {"item_id": 22}, "evidence": {"execution_id": "parent"}, "status": "active", "granularity": "item"}
        client = SimpleNamespace(request=Mock(return_value=SimpleNamespace(payload={"truncated": False, "edges": [edge]})))
        with patch.object(ONLINE.time, "monotonic", side_effect=[0, 0, 2]), patch.object(ONLINE.time, "sleep"), self.assertRaisesRegex(ONLINE.SuiteError, "actual latest"):
            ONLINE.wait_resource_chain(client, 22, expected, 1)
        edge["evidence"]["execution_id"] = "child"
        with patch.object(ONLINE.time, "monotonic", return_value=0):
            ONLINE.wait_resource_chain(client, 22, expected, 1)

    def test_cleanup_definitions_checks_all_owners_and_never_retries_unknown_delete(self):
        paths = ["/api/v1/develop/task-definitions/8", "/api/v1/orchestrator/orchestrations/10"]
        calls = []
        def request(method, path, status):
            calls.append((method, path, status))
            if method == "DELETE" and path.endswith("/10"):
                raise ONLINE.SuiteError("unknown deletion")
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.cleanup_definitions(SimpleNamespace(request=request), paths)
        self.assertEqual(calls, [("DELETE", "/api/v1/orchestrator/orchestrations/10", (200,)), ("DELETE", "/api/v1/develop/task-definitions/8", (200,)), ("GET", "/api/v1/develop/task-definitions/8", (404,))])


if __name__ == "__main__":
    unittest.main()
