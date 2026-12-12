"""Approved observer boundaries, exact two-layer facts and immutable rejection evidence."""
import copy,importlib,json,os,tempfile,unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
m=importlib.import_module('scripts.utils.online_raster_lineage')
IDENTIFIER='12345678-1234-1234-1234-123456789abc'
EXPECTED={'schema_version':'addp.lineage-facts/v1','inputs':[{'port':'input.source','locator':'addp://engine/3/path/dem.tif?type=file&item_id=10'}],
          'outputs':[{'port':'output.save','locator':'addp://engine/3/path/outputs/tpi.cog.tif?type=file','write_mode':'create'}],
          'operations':[{'kind':'derive','operator':'raster_save','input_ports':['input.source'],'output_ports':['output.save']}]}
PUBLIC={**EXPECTED,'operations':None}

class RasterLineageTest(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory();self.addCleanup(self.temp.cleanup);self.root=Path(self.temp.name);self.secret=self.root/'secret';self.secret.mkdir(mode=0o700);self.artifacts=self.root/'artifacts';self.artifacts.mkdir()
        self.env={'ONLINE_SUITE':'raster-tpi-persistence','ADDP_ONLINE_TEST_RUN_ID':'tpi-123-1','ADDP_ONLINE_TEST':'1','GITHUB_RUN_ID':'123','GITHUB_RUN_ATTEMPT':'1','ADDP_ONLINE_ARTIFACT_DIR':str(self.artifacts),'POSTGRES_USER':'addp','POSTGRES_PASSWORD':'private'}
        self.container={'Id':'a'*64,'Config':{'Labels':{'com.docker.compose.project':'addp-infra','com.docker.compose.service':'postgres','com.docker.compose.project.working_dir':str(m.ROOT)},'Env':['POSTGRES_DB=addp_online','POSTGRES_USER=addp','POSTGRES_PASSWORD=private']},'State':{'Running':True,'StartedAt':'2026-10-28T01:00:00Z'}}
        self.owner={'schema':'addp.raster-lineage-owner/v1','suite':'raster-tpi-persistence','run_id':'tpi-123-1','container_id':'a'*64,'started_at':self.container['State']['StartedAt'],'postgres_user':'addp'}
        self.path=self.secret/m.RECEIPT;self.path.write_text(json.dumps(self.owner));self.path.chmod(0o600)
        self.value={'execution_id':IDENTIFIER,'tenant_id':2,'principal_id':33,'triggered_by':33,'module':'develop','task_type':'workflow','status':'success','workflow_matches':True,'facts':copy.deepcopy(EXPECTED)}

    def read(self,value=None,container=None,result=None,identifier=IDENTIFIER,tenant=2,principal=33,workflow=None):
        with patch.dict(os.environ,self.env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-tpi-persistence','tpi-123-1')),patch.object(m,'inspect',return_value=container or self.container),patch.object(m.subprocess,'run',return_value=result or SimpleNamespace(returncode=0,stdout=json.dumps(value or self.value))) as run:
            answer=m.read_current(os.environ,identifier,tenant,principal,workflow or {'tasks':[]});self.command=run.call_args;return answer

    def collect(self,raw=EXPECTED,public=PUBLIC,reader=None,name='tpi.cog.tif'):
        return m.collect(self.env,'raster-tpi-persistence',IDENTIFIER,name,EXPECTED,{'metadata':{'lineage_facts':copy.deepcopy(public)}},2,33,{'tasks':[]},reader or (lambda *args:copy.deepcopy(raw)))

    def test_d8_admission_only_observes_the_owned_user_attempt_and_original_grant(self):
        env = dict(self.env, ONLINE_SUITE='raster-flow-length-d8-persistence')
        with patch.object(m, '_owned_execution_observer', return_value=self.owner), \
             patch.object(m, '_query', return_value={'execution_id':IDENTIFIER}) as read:
            for args in [(self.env,IDENTIFIER,2,33),(env,IDENTIFIER,1,33),(env,IDENTIFIER,2,0),(env,'bad',2,33)]:
                with self.assertRaises(m.SuiteError):
                    m.read_d8_admission(*args)
            read.assert_not_called()
            m.read_d8_admission(env, IDENTIFIER, 2, 33)
            owner,sql,values = read.call_args.args
            self.assertEqual(owner,self.owner)
            self.assertEqual(values,dict(execution_id=IDENTIFIER,tenant_id=2,principal_id=33))
            for guard in ('BEGIN READ ONLY', 'e.tenant_id=', 'e.actor_principal_id=', 'e.created_at>=',
                          'e.execution_authorization_id=a.id', 'expected_attempt', 'c.create_grant_request_id',
                          'g.recipient_id=a.actor_principal_id', 'engine_access_grant_revocations',
                          'g.expires_at<=CURRENT_TIMESTAMP', 'p.released_at IS NOT NULL'):
                self.assertIn(guard,sql)
            read.return_value={'execution_id':'another'}
            with self.assertRaises(m.SuiteError):
                m.read_d8_admission(env, IDENTIFIER, 2, 33)

    def test_scoped_fixtures_check_the_localized_message_only_as_a_boolean(self):
        message = '点位栅格采样不能选择alpha作为数据波段'
        result = {**self.value, 'status': 'failed', 'facts': None}
        for suite in ('raster-flow-length-d8-persistence', 'raster-sample-points-persistence',
                      'raster-sample-points-bilinear-persistence', 'raster-sample-lines-persistence',
                      'vector-zonal-percentile-persistence',
                      'vector-zonal-percentiles-persistence',
                      'vector-zonal-weighted-persistence',
                      'vector-zonal-weighted-stddev-persistence',
                      'vector-zonal-area-weighted-stddev-persistence',
                      'vector-zonal-area-weighted-persistence',
                      'raster-interpolate-idw-persistence',
                      'raster-interpolate-idw-min-points-persistence',
                      'raster-interpolate-idw-max-points-persistence',
                      'raster-interpolate-idw-power-persistence',
                      'raster-point-density-persistence',
                      'raster-point-density-weighted-persistence',
                      'raster-point-kernel-density-persistence',
                      'raster-line-density-persistence',
                      'raster-line-density-weighted-persistence',
                      'raster-line-kernel-density-persistence',
                      'vector-zonal-class-frequency-persistence'):
            env = dict(self.env, ONLINE_SUITE=suite)
            for matches in (True, False):
                with self.subTest(suite=suite, matches=matches), patch.object(m, '_owned_execution_observer', return_value=self.owner), \
                     patch.object(m, '_query', return_value={**result, 'message_matches': matches}) as read:
                    if matches:
                        receipt = m.read_failed_execution(env, IDENTIFIER, 2, 33, {'tasks': []}, expected_message=message)
                        self.assertIs(receipt['localized_message_matches'], True)
                        self.assertNotIn(message, json.dumps(receipt, ensure_ascii=False))
                    else:
                        with self.assertRaisesRegex(m.SuiteError, 'stored sample node message differs'):
                            m.read_failed_execution(env, IDENTIFIER, 2, 33, {'tasks': []}, expected_message=message)
                    self.assertIn("error_details->>'message' = :'message'", read.call_args.args[1])
                    self.assertEqual(read.call_args.args[2]['message'], message)
        with self.assertRaisesRegex(m.SuiteError, 'scoped raster or zonal fixture'):
            m.read_failed_execution({**env, 'ONLINE_SUITE': 'raster-focal-percentile-persistence'},
                                    IDENTIFIER, 2, 33, {'tasks': []}, expected_message=message)

    def test_spi_approved_suite_keeps_two_source_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-spi-persistence'],'spi-lineage')
        expected=copy.deepcopy(EXPECTED)
        expected['inputs'][0]['port']='input.area'
        expected['inputs'].append({'port':'input.slope','locator':'addp://engine/3/path/slope.tif?type=file&item_id=11'})
        expected['operations'][0]['input_ports']=['input.area','input.slope']
        public={**expected,'operations':None}
        m.validate(expected,expected,public=False);m.validate(public,expected,public=True)
        missing=copy.deepcopy(expected);missing['inputs'].pop()
        with self.assertRaises(m.SuiteError):m.validate(missing,expected,public=False)
        with self.assertRaises(m.SuiteError):m.validate(public,expected,public=False)

    def test_public_null_and_complete_internal_are_both_required(self):
        receipt=self.collect();self.assertEqual(receipt['path'],'tpi-lineage/tpi.cog.tif.json')
        m.verify_archive(self.env,'raster-tpi-persistence',[{'name':'tpi.cog.tif','lineage_evidence':receipt}])

    def test_public_cannot_expose_operations_or_omit_them(self):
        for ops in ([],EXPECTED['operations'],'missing'):
            value=copy.deepcopy(PUBLIC)
            if ops=='missing':value.pop('operations')
            else:value['operations']=ops
            with self.subTest(ops=ops),self.assertRaises(m.SuiteError):m.validate(value,EXPECTED,public=True)

    def test_internal_null_empty_missing_extra_and_wrong_operation_rejected(self):
        for fault in ('null','empty','missing','extra','kind','operator','source-port','output-port','duplicate-port'):
            value=copy.deepcopy(EXPECTED)
            if fault=='null':value['operations']=None
            elif fault=='empty':value['operations']=[]
            elif fault=='missing':value.pop('operations')
            elif fault=='extra':value['operations']*=2
            elif fault in ('kind','operator'):value['operations'][0][fault]='wrong'
            elif fault=='source-port':value['operations'][0]['input_ports']=['input.foreign']
            elif fault=='output-port':value['operations'][0]['output_ports']=['output.foreign']
            else:value['operations'][0]['input_ports']*=2
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.validate(value,EXPECTED,public=False)

    def test_resource_role_source_target_create_schema_and_duplicates_rejected_in_both_layers(self):
        for public in (True,False):
            for fault in ('source','source-port','target','mode','schema','duplicate','missing','extra'):
                value=copy.deepcopy(PUBLIC if public else EXPECTED)
                if fault=='source':value['inputs'][0]['locator']='foreign'
                elif fault=='source-port':value['inputs'][0]['port']='input.foreign'
                elif fault=='target':value['outputs'][0]['locator']='foreign'
                elif fault=='mode':value['outputs'][0]['write_mode']='replace'
                elif fault=='schema':value['schema_version']='other'
                elif fault=='duplicate':value['inputs']*=2
                elif fault=='missing':value['inputs']=[]
                else:value['private']='NEVER_ARCHIVE'
                with self.subTest(public=public,fault=fault),self.assertRaises(m.SuiteError):m.validate(value,EXPECTED,public=public)

    def test_rejection_archives_closed_public_and_internal_before_validation(self):
        bad=copy.deepcopy(EXPECTED);bad['operations']=None;bad['secret']='NEVER_ARCHIVE'
        with self.assertRaises(m.SuiteError):self.collect(raw=bad)
        text=(self.artifacts/'tpi-lineage/tpi.cog.tif.json').read_text();self.assertNotIn('NEVER_ARCHIVE',text)
        value=json.loads(text);self.assertEqual(value['actual_internal']['operations'],{'invalid_type':'NoneType'});self.assertEqual(value['actual_public']['operations'],{'invalid_type':'NoneType'})

    def test_read_error_archived_and_never_treated_as_internal_success(self):
        def fail(*args):raise ValueError('NEVER_ARCHIVE')
        with self.assertRaises(m.SuiteError):self.collect(reader=fail)
        text=(self.artifacts/'tpi-lineage/tpi.cog.tif.json').read_text();self.assertNotIn('NEVER_ARCHIVE',text);self.assertEqual(json.loads(text)['read_error'],'ValueError')

    def test_unexpected_contract_string_is_fingerprinted_not_exposed(self):
        value=copy.deepcopy(EXPECTED);value['inputs'][0]['locator']='NEVER_ARCHIVE';self.assertNotIn('NEVER_ARCHIVE',json.dumps(m.closed(value,EXPECTED)))

    def test_archive_cannot_be_replaced_or_have_extra_files(self):
        receipt=self.collect();case={'name':'tpi.cog.tif','lineage_evidence':receipt};p=self.artifacts/receipt['path'];original=p.read_bytes();p.write_bytes(original+b' ')
        with self.assertRaises(m.SuiteError):m.verify_archive(self.env,'raster-tpi-persistence',[case])
        p.write_bytes(original);(p.parent/'extra').touch()
        with self.assertRaises(m.SuiteError):m.verify_archive(self.env,'raster-tpi-persistence',[case])
        with self.assertRaises(FileExistsError):self.collect()

    def test_archive_file_and_directory_symlinks_rejected(self):
        receipt=self.collect();case={'name':'tpi.cog.tif','lineage_evidence':receipt};p=self.artifacts/receipt['path'];p.unlink();p.symlink_to(self.path)
        with self.assertRaises(m.SuiteError):m.verify_archive(self.env,'raster-tpi-persistence',[case])
        p.unlink();p.parent.rmdir();p.parent.symlink_to(self.secret,target_is_directory=True)
        with self.assertRaises(m.SuiteError):self.collect()

    def test_only_approved_suites_and_exact_run_are_admitted(self):
        for key,value in [('ONLINE_SUITE','raster-workflow'),('ADDP_ONLINE_TEST_RUN_ID','tpi-old-1'),('ADDP_ONLINE_TEST','0'),('ADDP_ONLINE_OWNER_MANAGED','1')]:
            with patch.dict(os.environ,{**self.env,key:value},clear=True),patch.object(m.BASE.HOSTED,'deployment_secret',return_value=self.secret),self.subTest(key=key),self.assertRaises(m.SuiteError):m.boundary(os.environ)
        with patch.dict(os.environ,self.env,clear=True),patch.object(m.BASE.HOSTED,'deployment_secret',return_value=self.secret):self.assertEqual(m.boundary(os.environ)[1:2],('raster-tpi-persistence',))

    def test_suites_with_full_raster_prefix_require_the_exact_hosted_run(self):
        for prefix in ('raster-focal-percentiles', 'raster-focal-square-seven',
                       'raster-sample-points', 'raster-sample-points-bilinear', 'raster-sample-lines',
                       'raster-interpolate-idw', 'raster-interpolate-idw-min-points',
                       'raster-interpolate-idw-max-points', 'raster-interpolate-idw-power',
                       'raster-point-density', 'raster-point-kernel-density', 'raster-point-density-weighted',
                       'raster-line-density', 'raster-line-kernel-density', 'raster-line-density-weighted'):
            suite = prefix + '-persistence'
            run_id = prefix + '-123-1'
            env = {**self.env, 'ONLINE_SUITE': suite, 'ADDP_ONLINE_TEST_RUN_ID': run_id}
            with self.subTest(suite=suite), patch.object(m.BASE.HOSTED, 'deployment_secret', return_value=self.secret):
                with patch.dict(os.environ, env, clear=True):
                    self.assertEqual(m.boundary(os.environ), (self.secret, suite, run_id))
                with patch.dict(os.environ, {**env, 'ADDP_ONLINE_TEST_RUN_ID': run_id.removeprefix('raster-')}, clear=True):
                    with self.assertRaisesRegex(m.SuiteError, 'observer Run ID differs'):
                        m.boundary(os.environ)

    def test_tri_is_only_an_additional_closed_suite_and_not_a_cross_suite_receipt(self):
        for suite,prefix in [('raster-cut-fill-persistence','cut-fill'),('raster-tpi-persistence','tpi'),('raster-tri-persistence','tri'),('raster-roughness-persistence','roughness'),('raster-surface-area-persistence','surface-area'),('raster-line-of-sight-persistence','line-of-sight'),('raster-viewshed-persistence','viewshed'),('raster-sight-orthogonal-persistence','sight-orthogonal'),('raster-twi-persistence','twi')]:
            env={**self.env,'ONLINE_SUITE':suite,'ADDP_ONLINE_TEST_RUN_ID':prefix+'-123-1'}
            with patch.dict(os.environ,env,clear=True),patch.object(m.BASE.HOSTED,'deployment_secret',return_value=self.secret):self.assertEqual(m.boundary(os.environ)[1:],(suite,prefix+'-123-1'))
            with patch.dict(os.environ,{**env,'ADDP_ONLINE_TEST_RUN_ID':'wrong-123-1'},clear=True),patch.object(m.BASE.HOSTED,'deployment_secret',return_value=self.secret),self.assertRaises(m.SuiteError):m.boundary(os.environ)

    def test_tri_read_and_closed_archive_require_its_own_receipt(self):
        env={**self.env,'ONLINE_SUITE':'raster-tri-persistence','ADDP_ONLINE_TEST_RUN_ID':'tri-123-1'}
        expected=copy.deepcopy(EXPECTED);expected['outputs'][0]['locator']=expected['outputs'][0]['locator'].replace('tpi.cog','tri.cog')
        public={**copy.deepcopy(expected),'operations':None};value={**self.value,'facts':expected}
        with patch.dict(os.environ,env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-tri-persistence','tri-123-1')),patch.object(m,'inspect',return_value=self.container),patch.object(m.subprocess,'run',return_value=SimpleNamespace(returncode=0,stdout=json.dumps(value)))as query:
            with self.assertRaises(m.SuiteError):m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]})
            query.assert_not_called()
            self.path.write_text(json.dumps({**self.owner,'suite':'raster-tri-persistence','run_id':'tri-123-1'}))
            actual=m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]});self.assertEqual(actual,expected)
            self.assertIn('BEGIN READ ONLY;',query.call_args.kwargs['input'])
            proof=m.collect(env,'raster-tri-persistence',IDENTIFIER,'tri.cog.tif',expected,{'metadata':{'lineage_facts':public}},2,33,{'tasks':[]},lambda *args:actual)
            self.assertEqual(proof['path'],'tri-lineage/tri.cog.tif.json')
            m.verify_archive(env,'raster-tri-persistence',[{'name':'tri.cog.tif','lineage_evidence':proof}])

    def test_roughness_read_and_closed_archive_require_its_own_receipt(self):
        env={**self.env,'ONLINE_SUITE':'raster-roughness-persistence','ADDP_ONLINE_TEST_RUN_ID':'roughness-123-1'}
        expected=copy.deepcopy(EXPECTED);expected['outputs'][0]['locator']=expected['outputs'][0]['locator'].replace('tpi.cog','roughness.cog')
        public={**copy.deepcopy(expected),'operations':None};value={**self.value,'facts':expected}
        with patch.dict(os.environ,env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-roughness-persistence','roughness-123-1')),patch.object(m,'inspect',return_value=self.container),patch.object(m.subprocess,'run',return_value=SimpleNamespace(returncode=0,stdout=json.dumps(value)))as query:
            with self.assertRaises(m.SuiteError):m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]})
            query.assert_not_called()
            self.path.write_text(json.dumps({**self.owner,'suite':'raster-roughness-persistence','run_id':'roughness-123-1'}))
            actual=m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]});self.assertEqual(actual,expected)
            self.assertIn('BEGIN READ ONLY;',query.call_args.kwargs['input'])
            proof=m.collect(env,'raster-roughness-persistence',IDENTIFIER,'roughness.cog.tif',expected,{'metadata':{'lineage_facts':public}},2,33,{'tasks':[]},lambda *args:actual)
            self.assertEqual(proof['path'],'roughness-lineage/roughness.cog.tif.json')
            m.verify_archive(env,'raster-roughness-persistence',[{'name':'roughness.cog.tif','lineage_evidence':proof}])


    def test_sieve_read_and_closed_archive_require_its_own_receipt(self):
        env={**self.env,'ONLINE_SUITE':'raster-sieve-persistence','ADDP_ONLINE_TEST_RUN_ID':'sieve-123-1'}
        expected=copy.deepcopy(EXPECTED);expected['outputs'][0]['locator']=expected['outputs'][0]['locator'].replace('tpi.cog','sieve.cog')
        public={**copy.deepcopy(expected),'operations':None};value={**self.value,'facts':expected}
        with patch.dict(os.environ,env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-sieve-persistence','sieve-123-1')),patch.object(m,'inspect',return_value=self.container),patch.object(m.subprocess,'run',return_value=SimpleNamespace(returncode=0,stdout=json.dumps(value)))as query:
            with self.assertRaises(m.SuiteError):m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]})
            query.assert_not_called()
            self.path.write_text(json.dumps({**self.owner,'suite':'raster-sieve-persistence','run_id':'sieve-123-1'}))
            actual=m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]});self.assertEqual(actual,expected)
            self.assertIn('BEGIN READ ONLY;',query.call_args.kwargs['input'])
            proof=m.collect(env,'raster-sieve-persistence',IDENTIFIER,'sieve.cog.tif',expected,{'metadata':{'lineage_facts':public}},2,33,{'tasks':[]},lambda *args:actual)
            self.assertEqual(proof['path'],'sieve-lineage/sieve.cog.tif.json')
            m.verify_archive(env,'raster-sieve-persistence',[{'name':'sieve.cog.tif','lineage_evidence':proof}])

    def test_twi_read_and_closed_archive_require_its_own_receipt(self):
        env={**self.env,'ONLINE_SUITE':'raster-twi-persistence','ADDP_ONLINE_TEST_RUN_ID':'twi-123-1'}
        expected=copy.deepcopy(EXPECTED);expected['outputs'][0]['locator']=expected['outputs'][0]['locator'].replace('tpi.cog','twi.cog')
        public={**copy.deepcopy(expected),'operations':None};value={**self.value,'facts':expected}
        with patch.dict(os.environ,env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-twi-persistence','twi-123-1')),patch.object(m,'inspect',return_value=self.container),patch.object(m.subprocess,'run',return_value=SimpleNamespace(returncode=0,stdout=json.dumps(value)))as query:
            with self.assertRaises(m.SuiteError):m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]})
            query.assert_not_called()
            self.path.write_text(json.dumps({**self.owner,'suite':'raster-twi-persistence','run_id':'twi-123-1'}))
            actual=m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]});self.assertEqual(actual,expected)
            self.assertIn('BEGIN READ ONLY;',query.call_args.kwargs['input'])
            proof=m.collect(env,'raster-twi-persistence',IDENTIFIER,'twi.cog.tif',expected,{'metadata':{'lineage_facts':public}},2,33,{'tasks':[]},lambda *args:actual)
            self.assertEqual(proof['path'],'twi-lineage/twi.cog.tif.json')
            m.verify_archive(env,'raster-twi-persistence',[{'name':'twi.cog.tif','lineage_evidence':proof}])


    def test_surface_area_read_and_closed_archive_require_its_own_receipt(self):
        env={**self.env,'ONLINE_SUITE':'raster-surface-area-persistence','ADDP_ONLINE_TEST_RUN_ID':'surface-area-123-1'}
        expected=copy.deepcopy(EXPECTED);expected['outputs'][0]['locator']=expected['outputs'][0]['locator'].replace('tpi.cog.tif','surface-area.csv');expected['operations'][0]['operator']='save'
        public={**copy.deepcopy(expected),'operations':None};value={**self.value,'facts':expected}
        with patch.dict(os.environ,env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-surface-area-persistence','surface-area-123-1')),patch.object(m,'inspect',return_value=self.container),patch.object(m.subprocess,'run',return_value=SimpleNamespace(returncode=0,stdout=json.dumps(value)))as query:
            with self.assertRaises(m.SuiteError):m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]})
            query.assert_not_called()
            self.path.write_text(json.dumps({**self.owner,'suite':'raster-surface-area-persistence','run_id':'surface-area-123-1'}))
            actual=m.read_current(os.environ,IDENTIFIER,2,33,{'tasks':[]});self.assertEqual(actual,expected)
            self.assertIn('BEGIN READ ONLY;',query.call_args.kwargs['input'])
            proof=m.collect(env,'raster-surface-area-persistence',IDENTIFIER,'surface-area.csv',expected,{'metadata':{'lineage_facts':public}},2,33,{'tasks':[]},lambda *args:actual)
            self.assertEqual(proof['path'],'surface-area-lineage/surface-area.csv.json')
            m.verify_archive(env,'raster-surface-area-persistence',[{'name':'surface-area.csv','lineage_evidence':proof}])



    def test_personal_environment_rejected_before_docker(self):
        with patch.dict(os.environ,{},clear=True),patch.object(m,'inspect') as inspected,self.assertRaises(Exception):m.prepare()
        inspected.assert_not_called()

    def test_registered_d8_prefix_is_admitted_with_exact_run_and_attempt(self):
        for prefix in ('stream-shreve-d8', 'flow-accumulation-weighted-d8', 'flow-accumulation-area-d8',
                       'distance-to-stream-d8', 'hand-d8', 'watershed-d8', 'subcatchments-d8',
                       'stream-link-d8', 'snap-pour-points', 'stream-to-vector-d8'):
            suite=f'raster-{prefix}-persistence'
            run=f'{prefix}-123-1'
            env={**self.env,'ONLINE_SUITE':suite,'ADDP_ONLINE_TEST_RUN_ID':run}
            with self.subTest(suite=suite),patch.object(m.BASE.HOSTED,'deployment_secret',return_value=self.secret):
                with patch.dict(os.environ,env,clear=True):
                    self.assertEqual(m.boundary(os.environ),(self.secret,suite,run))
                for changes in ({'ADDP_ONLINE_TEST_RUN_ID':f'{prefix}-123-2'},
                                {'ADDP_ONLINE_TEST_RUN_ID':f'{prefix}-abc-1','GITHUB_RUN_ID':'abc'},
                                {'ONLINE_SUITE':f'raster-{prefix}-foreign-persistence'}):
                    with patch.dict(os.environ,{**env,**changes},clear=True),self.assertRaises(m.SuiteError):
                        m.boundary(os.environ)

    def test_prepare_receipt_is_private_immutable_and_contains_no_credentials(self):
        self.path.unlink()
        with patch.dict(os.environ,self.env,clear=True),patch.object(m,'boundary',return_value=(self.secret,'raster-tpi-persistence','tpi-123-1')),patch.object(m,'inspect',return_value=self.container):
            m.prepare();self.assertEqual(self.path.stat().st_mode&0o777,0o600);text=self.path.read_text();self.assertNotIn('private',text);self.assertNotIn('PASSWORD',text)
            with self.assertRaises(FileExistsError):m.prepare()

    def test_fixed_read_only_query_quotes_variables_and_bounds_output(self):
        self.assertEqual(self.read(workflow={'tasks':[{"note":"'; DELETE FROM common.task_executions;--"}]}),EXPECTED)
        args=self.command.args[0];sql=self.command.kwargs['input'];self.assertIn('BEGIN READ ONLY;',sql);self.assertIn('statement_timeout',sql);self.assertIn('LIMIT 1',sql);self.assertNotIn('DELETE',sql);self.assertIn('workflow_matches',sql);self.assertNotIn('POSTGRES_PASSWORD',' '.join(args));self.assertEqual(self.command.kwargs['timeout'],8)

    def test_invalid_execution_user_or_tenant_cannot_read(self):
        for kwargs in ({'identifier':"x';DELETE"},{'tenant':1},{'tenant':True},{'principal':0},{'principal':True}):
            with self.subTest(kwargs=kwargs),self.assertRaises(m.SuiteError):self.read(**kwargs)

    def test_current_execution_identity_and_workflow_are_required(self):
        for key,value in [('execution_id','foreign'),('tenant_id',3),('tenant_id',True),('principal_id',34),('triggered_by',34),('module','meta'),('task_type','query'),('status','running'),('workflow_matches',False),('workflow_matches',1)]:
            changed=copy.deepcopy(self.value);changed[key]=value
            with self.subTest(key=key,value=value),self.assertRaises(m.SuiteError):self.read(value=changed)

    def test_failed_focal_execution_uses_its_own_identity_and_cannot_publish_lineage(self):
        suite = 'raster-focal-circle-persistence'
        run = 'focal-circle-123-1'
        self.path.write_text(json.dumps({**self.owner, 'suite': suite, 'run_id': run}))
        env = {**self.env, 'ONLINE_SUITE': suite, 'ADDP_ONLINE_TEST_RUN_ID': run}
        row = {**self.value, 'status': 'failed', 'facts': None}
        with (patch.object(m, 'boundary', return_value=(self.secret, suite, run)),
              patch.object(m, 'inspect', return_value=self.container),
              patch.object(m.subprocess, 'run') as query):
            def read(value):
                query.return_value = SimpleNamespace(returncode=0, stdout=json.dumps(value))
                return m.read_failed_execution(env, IDENTIFIER, 2, 33, {'tasks': []})

            self.assertEqual(read(row), {key: value for key, value in row.items() if key != 'facts'})
            self.assertIn('status=failed', query.call_args.args[0])
            self.assertIn("AND status=:'status'", query.call_args.kwargs['input'])
            self.assertIn("metadata->'lineage_facts' IS NULL THEN NULL", query.call_args.kwargs['input'])
            for changes in ({'tenant_id': 3}, {'principal_id': 34}, {'workflow_matches': False},
                            {'status': 'success'}, {'facts': EXPECTED}):
                with self.subTest(changes=changes), self.assertRaises(m.SuiteError):
                    read({**row, **changes})
            query.reset_mock()
            with self.assertRaisesRegex(m.SuiteError, 'approved Hosted suite'):
                m.read_failed_execution(self.env, IDENTIFIER, 2, 33, {'tasks': []})
            query.assert_not_called()

    def test_square_inventory_is_bound_to_actual_fixture_run_and_rejects_extra_executions(self):
        suite = 'raster-focal-square-seven-persistence'
        run = 'raster-focal-square-seven-123-1'
        env = {**self.env, 'ONLINE_SUITE': suite, 'ADDP_ONLINE_TEST_RUN_ID': run}
        self.path.write_text(json.dumps({**self.owner, 'suite': suite, 'run_id': run}))
        with (patch.dict(os.environ, env, clear=True),
              patch.object(m.BASE.HOSTED, 'deployment_secret', return_value=self.secret),
              patch.object(m, 'inspect', return_value=self.container),
              patch.object(m.subprocess, 'run') as query):
            query.return_value = SimpleNamespace(returncode=0, stdout=json.dumps({'execution_ids': [IDENTIFIER]}))
            m.check_execution_inventory(os.environ, 2, [IDENTIFIER])
            self.assertIn('limit=69', query.call_args.args[0])
            sql = query.call_args.kwargs['input']
            self.assertIn('BEGIN READ ONLY', sql)
            self.assertIn("tenant_id=:'tenant_id'::integer", sql)
            query.return_value = SimpleNamespace(returncode=0, stdout=json.dumps({'execution_ids': [IDENTIFIER, 'extra']}))
            with self.assertRaisesRegex(m.SuiteError, 'changed the current Develop execution inventory'):
                m.check_execution_inventory(os.environ, 2, [IDENTIFIER])
            query.reset_mock()
            with patch.dict(os.environ, {'ADDP_ONLINE_TEST_RUN_ID': 'focal-square-seven-123-1'}):
                with self.assertRaisesRegex(m.SuiteError, 'observer Run ID differs'):
                    m.check_execution_inventory(os.environ, 2, [IDENTIFIER])
            query.assert_not_called()

    def test_container_identity_restart_labels_and_database_cannot_change(self):
        for fault in ('id','restart','project','service','root','database','stopped'):
            c=copy.deepcopy(self.container)
            if fault=='id':c['Id']='b'*64
            elif fault=='restart':c['State']['StartedAt']='2026-10-28T02:00:00Z'
            elif fault=='database':c['Config']['Env'][0]='POSTGRES_DB=addp'
            elif fault=='stopped':c['State']['Running']=False
            else:c['Config']['Labels'][{'project':'com.docker.compose.project','service':'com.docker.compose.service','root':'com.docker.compose.project.working_dir'}[fault]]='foreign'
            with self.subTest(fault=fault),self.assertRaises(Exception):self.read(container=c)

    def test_private_receipt_scope_mode_and_symlink_cannot_change(self):
        for key,value in [('run_id','old'),('suite','raster-workflow'),('schema','old'),('postgres_user','foreign')]:
            changed={**self.owner,key:value};self.path.write_text(json.dumps(changed))
            with self.subTest(key=key),self.assertRaises(Exception):self.read()
        self.path.write_text(json.dumps(self.owner));self.path.chmod(0o644)
        with self.assertRaises(m.SuiteError):self.read()
        self.path.unlink();self.path.symlink_to(self.root/'missing')
        with self.assertRaises(m.SuiteError):self.read()

    def test_sql_failure_empty_malformed_and_oversized_results_fail_closed(self):
        for result in (SimpleNamespace(returncode=1,stdout='NEVER_ARCHIVE'),SimpleNamespace(returncode=0,stdout=''),SimpleNamespace(returncode=0,stdout='null'),SimpleNamespace(returncode=0,stdout='{}'),SimpleNamespace(returncode=0,stdout='x'*40001)):
            with self.subTest(result=result),self.assertRaises(Exception):self.read(result=result)


    def test_zonal_percentile_approved_two_role_csv_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-zonal-percentile-persistence'], 'zonal-percentile-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.values', 'locator': 'values'}, {'port': 'input.zones', 'locator': 'zones'}]
        expected['operations'][0].update(operator='save', input_ports=['input.values', 'input.zones'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'zones', 'values'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)
    def test_zonal_class_frequency_approved_two_role_csv_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-zonal-class-frequency-persistence'], 'zonal-class-frequency-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.values', 'locator': 'values'}, {'port': 'input.zones', 'locator': 'zones'}]
        expected['operations'][0].update(operator='save', input_ports=['input.values', 'input.zones'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'zones', 'values'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)
    def test_zonal_weighted_approved_three_role_csv_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-zonal-weighted-persistence'], 'zonal-weighted-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.values', 'locator': 'values'}, {'port': 'input.zones', 'locator': 'zones'}, {'port':'input.weights','locator':'weights'}]
        expected['operations'][0].update(operator='save', input_ports=['input.values', 'input.weights', 'input.zones'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'zones', 'values'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)
    def test_zonal_weighted_stddev_approved_three_role_csv_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-zonal-weighted-stddev-persistence'], 'zonal-weighted-stddev-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.values', 'locator': 'values'}, {'port': 'input.zones', 'locator': 'zones'}, {'port':'input.weights','locator':'weights'}]
        expected['operations'][0].update(operator='save', input_ports=['input.values', 'input.weights', 'input.zones'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'zones', 'values'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)
    def test_vector_zonal_percentile_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['vector-zonal-percentile-persistence'], 'vector-zonal-percentile-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.faces', 'locator': 'faces'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.faces', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'faces'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_sample_points_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-sample-points-persistence'], 'raster-sample-points-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.points', 'locator': 'points'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.points', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'points'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_sample_points_bilinear_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-sample-points-bilinear-persistence'], 'raster-sample-points-bilinear-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.points', 'locator': 'points'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.points', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'points'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)
    def test_vector_zonal_class_frequency_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['vector-zonal-class-frequency-persistence'], 'vector-zonal-class-frequency-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.points', 'locator': 'points'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.points', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'points'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)
    def test_raster_sample_lines_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['raster-sample-lines-persistence'], 'raster-sample-lines-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.points', 'locator': 'points'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.points', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'points'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_vector_zonal_weighted_approved_three_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['vector-zonal-weighted-persistence'], 'vector-zonal-weighted-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.faces', 'locator': 'faces'}, {'port': 'input.values', 'locator': 'values'}, {'port':'input.weights','locator':'weights'}]
        expected['operations'][0].update(operator='save', input_ports=['input.faces', 'input.values', 'input.weights'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'faces'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_vector_zonal_weighted_stddev_approved_three_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['vector-zonal-weighted-stddev-persistence'], 'vector-zonal-weighted-stddev-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.faces', 'locator': 'faces'}, {'port': 'input.values', 'locator': 'values'}, {'port':'input.weights','locator':'weights'}]
        expected['operations'][0].update(operator='save', input_ports=['input.faces', 'input.values', 'input.weights'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'faces'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_vector_zonal_area_weighted_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['vector-zonal-area-weighted-persistence'], 'vector-zonal-area-weighted-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.faces', 'locator': 'faces'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.faces', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'faces'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_vector_zonal_area_weighted_stddev_approved_two_role_gpkg_facts_preserve_internal_and_public_boundaries(self):
        self.assertEqual(m.SUITES['vector-zonal-area-weighted-stddev-persistence'], 'vector-zonal-area-weighted-stddev-lineage')
        expected = copy.deepcopy(EXPECTED)
        expected['inputs'] = [{'port': 'input.faces', 'locator': 'faces'}, {'port': 'input.values', 'locator': 'values'}]
        expected['operations'][0].update(operator='save', input_ports=['input.faces', 'input.values'])
        m.validate(expected, expected, public=False)
        m.validate({**expected, 'operations': None}, expected, public=True)
        for fault in ('swap', 'missing', 'duplicate', 'operation'):
            changed = copy.deepcopy(expected)
            if fault == 'swap': changed['inputs'][0]['locator'], changed['inputs'][1]['locator'] = 'values', 'faces'
            elif fault == 'missing': changed['inputs'].pop()
            elif fault == 'duplicate': changed['inputs'].append(changed['inputs'][0])
            else: changed['operations'][0]['operator'] = 'raster_save'
            with self.subTest(fault=fault), self.assertRaises(m.SuiteError): m.validate(changed, expected, public=False)

    def test_variety_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-variety-persistence'],'variety-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_circle_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-circle-persistence'],'circle-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_orthogonal_circle_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-circle-orthogonal-persistence'],'circle-orthogonal-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_weighted_circle_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-circle-weighted-persistence'],'circle-weighted-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_boundary_two_rounds_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-boundary-clean-two-rounds-persistence'],'boundary-two-rounds-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_region_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-region-group-persistence'],'region-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_weighted_mean_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-weighted-mean-persistence'],'weighted_mean-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_weighted_stddev_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-weighted-stddev-persistence'],'weighted_stddev-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_weighted_sum_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-focal-weighted-sum-persistence'],'weighted_sum-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_proximity_rectangular_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-proximity-rectangular-persistence'],'proximity_rectangular-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_proximity_orthogonal_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-proximity-orthogonal-persistence'],'proximity_orthogonal-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

    def test_protected_sieve_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-sieve-protected-persistence'],'sieve-protected-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)


    def test_area_sieve_approved_single_source_current_raster_save_and_hidden_public_operation(self):
        self.assertEqual(m.SUITES['raster-sieve-area-persistence'],'sieve-area-lineage')
        m.validate(EXPECTED,EXPECTED,public=False);m.validate(PUBLIC,EXPECTED,public=True)
        changed=copy.deepcopy(EXPECTED);changed['operations'][0]['operator']='save'
        with self.assertRaises(m.SuiteError):m.validate(changed,EXPECTED,public=False)

if __name__=='__main__':unittest.main()
