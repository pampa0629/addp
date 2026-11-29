"""Actual GPKG oracle and accurate rejection tests; no Hosted claims."""
import copy
import importlib
import json
import math
from pathlib import Path
import shutil
import subprocess
import sys
import os
import pytest
from workflow_engine import execute_workflow,GeoPythonWorkflowRunner
from addp_common.workflow_runtime.errors import WorkflowExecutionError
f=importlib.import_module('business.scripts.online-raster-sample-points-fixture')
m=importlib.import_module('scripts.test.raster-sample-points-persistence-online')

def validate_preview(preview,expected,name):
 if not isinstance(preview,dict)or preview.get('type')!='FeatureCollection'or len(m.array(preview.get('features'),'features'))!=len(expected):raise f.FixtureError('complete point projection differs')
 for feature,wanted in zip(preview['features'],expected):
  geometry=m.obj(feature.get('geometry'),'geometry')
  if feature.get('type')!='Feature'or geometry.get('type')!='Point'or geometry.get('coordinates')!=wanted['geometry_coordinates']:raise f.FixtureError('exact point projection/order differs')
  try:f.validate_properties(m.obj(feature.get('properties'),'properties'),wanted['properties'],name)
  except f.FixtureError as error:raise f.FixtureError(str(error))from error

def localize(dag,root,target):
    for task in dag['tasks']:
        p=task['params']
        if task['operator']=='load':
            source=root/p.pop('locator');p.update(connection_info={'mount_path':str(root)},path=source.name)
        elif task['operator']=='raster_load':
            source=root/p.pop('locator');fmt='tiff' if source.suffix=='.tif' else 'geopackage' if source.suffix=='.gpkg' else 'geojson'
            p['access_plan']={'schema_version':'addp.workflow.access-plan/v1','source':{'kind':'file','format':fmt,'access':{'method':'mounted_path','path':str(source)}}}
        elif task['operator']=='save':p.pop('target_parent_locator');p.pop('target_name');p.update(connection_info={'mount_path':str(target.parent)},path=target.name)

@pytest.fixture(scope='module')
def sample_sources(tmp_path_factory):
 root=tmp_path_factory.mktemp('sample-points');(root/'outputs').mkdir();(root/'.addp-online-owner').write_text('raster-sample-points-123-1')
 initial=f.seed(root);expected=f.oracle();(root/f.ORACLE).write_bytes(f.encoded(expected));previews={}
 for name in f.CASES:
  dag=m.definition({n:n for n in f.SOURCES},'parent',name);localize(dag,root,root/'outputs'/name)
  result=execute_workflow(dag);assert result['status']=='success',result
  previews[name]=json.loads(result['final_result'])
 return root,initial,expected,previews

def test_sample_hosted_sixteen_complete_gpkgs_and_raw_archive(sample_sources,tmp_path):
 root,initial,expected,previews=sample_sources;report=f.verify(root,list(f.CASES),expected)
 assert report['sources']==initial['sources']and report['full_gpkg_checks']==16
 archive=f.archive_files(root/'outputs',tmp_path,list(f.CASES),{},'raster-sample-points-gpkgs')
 for name in f.CASES:
  validate_preview(previews[name],expected[name],name)
  assert(tmp_path/archive[name]['path']).read_bytes()==(root/'outputs'/name).read_bytes()
 assert expected['empty.gpkg']==[]
 assert{row['properties']['sample_status']for row in expected['base.gpkg']}=={'ok','outside','nodata'}
 assert all(row['properties']['sample_status']=='nodata'for row in expected['all-nodata.gpkg'])
 assert all(row['properties']['sample_status']=='outside'for row in expected['all-outside.gpkg'])
 assert expected['int64.gpkg'][2]['properties']['sample_value']==float(2**53+2)
 assert expected['uint64.gpkg'][3]['properties']['sample_value']==float(2**60)
 assert expected['duplicates.gpkg'][0]['geometry_wkb']==expected['duplicates.gpkg'][1]['geometry_wkb']

@pytest.mark.parametrize('problem',f.FAILURES)
@pytest.mark.parametrize('language',['zh-cn','en'])
def test_sample_hosted_thirty_six_exact_failures_no_output_or_workspace(sample_sources,tmp_path,monkeypatch,problem,language):
 import workflow_engine
 root,initial,expected,_=sample_sources
 dag=m.definition({n:n for n in f.SOURCES},'parent','base.gpkg',invalid=problem,language=language);target=tmp_path/'failed.gpkg';localize(dag,root,target)
 workspaces=[];original=workflow_engine._execute_operator
 def track(name,params):
  if name=='raster_sample_points':workspaces.append(params['input_raster'].workspace)
  return original(name,params)
 monkeypatch.setattr(workflow_engine,'_execute_operator',track)
 with pytest.raises(WorkflowExecutionError)as error:GeoPythonWorkflowRunner(language=language).execute(dag)
 assert error.value.error_code=='INVALID_PARAMS' and error.value.diagnostic==m.node_diagnostic(problem,dag)
 assert str(error.value)=='任务 sample 执行失败: '+m.MESSAGES[problem][language=='en']
 assert workspaces and all(not p.exists()for p in workspaces)and not target.exists()
 assert f.verify(root,list(f.CASES),expected)['sources']==initial['sources']

@pytest.mark.parametrize(('name', 'language', 'invalid'),
                         [(name, 'zh-cn', None) for name in f.CASES] +
                         [('base.gpkg', language, 'alpha') for language in ('zh-cn', 'en')])
def test_sample_hosted_private_files_match_independent_oracle(sample_sources, tmp_path, name, language, invalid):
    import hashlib
    import io
    from datetime import datetime, timedelta, timezone
    from addp_common.workflow_runtime.admission import AdmissionLimits, ExecutionAdmission
    from private_files import FileManifest, PrivateFiles
    from test_private_files import CREATOR, _manifest

    root, initial, expected, _ = sample_sources
    dag = m.definition({source: source for source in f.SOURCES}, 'parent', name, invalid=invalid, language=language)
    sources = []
    for task, file_format in zip(dag['tasks'], ('tiff', 'geopackage')):
        data = (root/task['params'].pop('locator')).read_bytes()
        sources.append((task['id'], file_format, data))
    save = dag['tasks'][-1]['params']
    for key in ('target_parent_locator', 'target_name'):
        save.pop(key)
    raw, _ = _manifest(tmp_path)
    raw.update(deadline=(datetime.now(timezone.utc)+timedelta(seconds=45)).isoformat(),
               workflow_json=json.dumps(dag), outputs=['save'],
               inputs=[{'node_id': node, 'format': fmt, 'size_bytes': str(len(data)),
                        'sha256': hashlib.sha256(data).hexdigest()} for node, fmt, data in sources])
    manifest = FileManifest.parse(raw)
    files = PrivateFiles(manifest, CREATOR, parent=tmp_path)
    bounds = AdmissionLimits(1, 1)
    try:
        for index, (_, _, data) in enumerate(sources):
            files.put_input(CREATOR, index, io.BytesIO(data))
        files.start(CREATOR, language, admission=ExecutionAdmission(bounds, bounds), cache_bytes=64 << 20)
        assert files.worker.wait(30) and files.worker.stopped()
        status = files.status(CREATOR)
        execution = status['execution']
        assert 'error' not in execution and str(tmp_path) not in json.dumps(execution)
        if invalid:
            assert execution['status'] == 'failed' and execution['error_code'] == 'INVALID_PARAMS'
            assert execution['diagnostic'] == m.node_diagnostic(invalid, dag)
            assert execution['task_order'][-1] == 'sample' and 'save' not in execution['all_results']
            assert status['outputs'] == [] and not files.output_path(0).exists()
        else:
            assert execution['status'] == 'success' and len(status['outputs']) == 1
            assert execution['all_results']['sample'] == {'runtime_type': 'geodataframe', 'row_count': len(expected[name])}
            with files.open_output(CREATOR, 0) as stream:
                data = stream.read()
            assert status['outputs'][0] == {'node_id': 'save', 'size_bytes': str(len(data)),
                                            'sha256': hashlib.sha256(data).hexdigest()}
            observed = f.verify_vector(files.output_path(0), expected[name], f.schema(name), f.vector_crs(f.CASES[name][1]))
            assert observed['feature_count'] == len(expected[name])
        assert {source: f.digest(root/source) for source in f.SOURCES} == initial['sources']
    finally:
        assert files.cleanup(CREATOR) == {'cleanup': 'passed'}
        assert not files.directory.exists()

@pytest.mark.parametrize('fault',['value','one-ulp','status','geometry','null','property','schema','source-mask','sidecar','deleted'])
def test_sample_hosted_real_corruption_rejected(sample_sources,tmp_path,fault):
 from osgeo import ogr,gdal
 import numpy as np
 original,_,expected,_=sample_sources;root=tmp_path/'changed';shutil.copytree(original,root)
 if fault=='source-mask':
  ds=gdal.Open(str(root/'values.tif'),gdal.GA_Update);ds.GetRasterBand(1).GetMaskBand().WriteArray(np.zeros((1,1),np.uint8),0,0);ds=None
 elif fault=='sidecar':(root/'outputs'/'unrequested.gpkg').write_bytes(b'bad')
 elif fault=='deleted':(root/'outputs'/'base.gpkg').unlink()
 else:
  ds=ogr.Open(str(root/'outputs'/'base.gpkg'),1);layer=ds.GetLayer(0)
  if fault=='schema':assert layer.CreateField(ogr.FieldDefn('unexpected',ogr.OFTString))==ogr.OGRERR_NONE
  else:
   feature=layer.GetNextFeature()
   if fault in ('value','one-ulp'):feature.SetField('sample_value',99. if fault=='value'else math.nextafter(-3.,math.inf))
   elif fault=='status':feature.SetField('sample_status','outside')
   elif fault=='null':feature.SetFieldNull('sample_value')
   elif fault=='geometry':feature.SetGeometry(ogr.CreateGeometryFromWkt('POINT (0 0)'))
   else:feature.SetField('label','changed')
   assert layer.SetFeature(feature)==ogr.OGRERR_NONE;feature=None
  layer=ds=None
 with pytest.raises(f.FixtureError):f.verify(root,list(f.CASES),expected)

@pytest.mark.parametrize('fault',['changed','deleted','manifest','extra'])
def test_sample_hosted_archive_never_repairs(sample_sources,tmp_path,fault):
 root,_,_,_=sample_sources;receipts=f.archive_files(root/'outputs',tmp_path,list(f.CASES),{},'raster-sample-points-gpkgs');path=tmp_path/receipts['base.gpkg']['path']
 if fault=='changed':path.chmod(0o644);path.write_bytes(path.read_bytes()+b' ')
 elif fault=='deleted':path.unlink()
 elif fault=='manifest':(tmp_path/'raster-sample-points-gpkgs-manifest.json').write_text('{}')
 else:(path.parent/'extra.gpkg').write_bytes(b'extra')
 with pytest.raises(f.FixtureError):f.archive_files(root/'outputs',tmp_path,list(f.CASES),receipts,'raster-sample-points-gpkgs')

def test_sample_hosted_oracle_does_not_call_product_inverse_or_reader(monkeypatch):
 from operators import raster_compute
 def forbidden(*a,**k):raise AssertionError('product cannot create oracle')
 for name in ('raster_sample_points','_sample_point_groups','_blocks'):monkeypatch.setattr(raster_compute,name,forbidden)
 assert len(f.oracle())==16

def test_sample_hosted_worker_stdin_scope_poison_and_cleanup(tmp_path):
 import hashlib
 scratch=tmp_path.resolve()
 root=scratch/('addp-'+f.PREFIX+'-owned');root.mkdir();(root/'outputs').mkdir();(root/'.addp-online-owner').write_text('raster-sample-points-123-1')
 script=Path(f.__file__).read_bytes();sha=hashlib.sha256(script).hexdigest();env=os.environ.copy();env.pop('PYTHONPATH',None)
 env['TMPDIR']=str(scratch)
 def call(action,*names):return subprocess.run([sys.executable,'-','--worker',action,str(root),*names],input=script,cwd=tmp_path,env=env,capture_output=True)
 assert call('seed').returncode==0
 result=call('oracle',sha);assert result.returncode==0,result.stderr.decode();anchor=json.loads(result.stdout)['oracle_sha256']
 assert call('verify',anchor,sha).returncode==0
 original = f.archive_files(root, tmp_path, [f.ORACLE], {}, f.PREFIX + '-oracle')[f.ORACLE]
 assert all(not part.startswith('.') for part in Path(original['path']).parts)
 assert original['sha256'] == anchor
 assert (tmp_path / original['path']).read_bytes() == (root / f.ORACLE).read_bytes()
 residual=scratch/'addp-raster-execution-leftover';residual.mkdir()
 failure=call('verify',anchor,sha)
 assert failure.returncode==1 and b'Runtime execution workspace residual' in failure.stderr
 residual.rmdir()
 assert call('verify',anchor,'b'*64).returncode!=0
 (root/'.addp-online-owner').write_text('raster-sample-points-124-1')
 assert call('verify',anchor,sha).returncode!=0
 (root/'.addp-online-owner').write_text('raster-sample-points-123-1')
 (root/f.ORACLE).chmod(0o644);assert call('verify',anchor,sha).returncode!=0
 (root/f.ORACLE).write_bytes(b'{}');assert call('verify',anchor,sha).returncode!=0
 assert json.loads(call('cleanup-oracle').stdout)['oracle_cache_removed']is True

@pytest.mark.parametrize('u,v,expected',[(0.,0.,(0,0)),(1.,2.,(2,1)),(5.,2.,None),(1.,4.,None),(-.25,1.,None),(4.999,3.999,(3,4))])
def test_sample_hosted_independent_half_open_cell_witness(u,v,expected):
 from shapely.geometry import Point
 for grid in (f.GRID,(100.,-2.,0.,200.,0.,3.),(100.,2.,.5,200.,.25,-3.)):
  assert f.cell(Point(*f.xy(grid,u,v)),grid,5,4,u,v)==expected

@pytest.mark.parametrize('fault',['left-neighbor','right-neighbor','drop-alpha','scale-value','fill-outside','overwrite-null'])
def test_sample_hosted_semantic_mutations_cannot_change_frozen_expectations(sample_sources,tmp_path,fault):
 from osgeo import ogr
 original,_,expected,_=sample_sources;root=tmp_path/'mutated';shutil.copytree(original,root)
 name='boundaries.gpkg'if 'neighbor'in fault else 'coverage.gpkg'if fault=='drop-alpha'else 'base.gpkg'
 rows=expected[name];index=2 if fault=='drop-alpha'else next(i for i,row in enumerate(rows)if row['properties']['sample_status']==('outside'if fault=='fill-outside'else'nodata'if fault in ('drop-alpha','overwrite-null')else'ok'))
 ds=ogr.Open(str(root/'outputs'/name),1);layer=ds.GetLayer(0);feature=list(layer)[index]
 value=feature.GetField('sample_value')
 if fault in ('drop-alpha','fill-outside','overwrite-null'):feature.SetField('sample_value',0.);feature.SetField('sample_status','ok')
 else:feature.SetField('sample_value',value+(-1 if fault=='left-neighbor'else 1)if'neighbor'in fault else value*17+500)
 assert layer.SetFeature(feature)==ogr.OGRERR_NONE;feature=None;layer=ds=None
 with pytest.raises(f.FixtureError):f.verify(root,list(f.CASES),expected)

def test_sample_hosted_real_host_archive_history_reuses_frozen_receipt(tmp_path,monkeypatch):
 root=tmp_path/'root';root.mkdir();(root/'outputs').mkdir();(root/'.addp-online-owner').write_text('raster-sample-points-123-1')
 secret=tmp_path/'secret';secret.mkdir();artifact=tmp_path/'artifact';artifact.mkdir()
 scratch=tmp_path/'runtime-tmp';scratch.mkdir();monkeypatch.setattr(f.tempfile,'gettempdir',lambda:str(scratch))
 monkeypatch.setenv('ADDP_ONLINE_ARTIFACT_DIR',str(artifact));monkeypatch.setattr(f,'guard',lambda:secret);monkeypatch.setattr(f,'owned_root',lambda _:root)
 monkeypatch.setattr(f,'runtime_worker',lambda action,root,names:f.worker(action,root,names))
 monkeypatch.setattr(sys,'argv',['fixture','seed']);f.main('seed')
 monkeypatch.setattr(sys,'argv',['fixture','oracle']);baseline=f.main('oracle')
 monkeypatch.setenv('ADDP_ONLINE_RASTER_SAMPLE_POINTS_ORACLE_SHA256',baseline['oracle_sha256'])
 monkeypatch.setattr(sys,'argv',['fixture','verify']);again=f.main('verify')
 assert baseline['archived_oracle']==again['archived_oracle']
 assert baseline['archived_sources']==again['archived_sources']
 residual=scratch/'addp-raster-leaked';residual.mkdir()
 with pytest.raises(f.FixtureError,match='workspace residual'):f.main('verify')
 residual.rmdir()
 cached=artifact/again['archived_oracle'][f.ORACLE]['path'];cached.chmod(0o644);cached.write_bytes(cached.read_bytes()+b' ')
 with pytest.raises(f.FixtureError,match='archived bytes changed'):f.main('verify')
