"""Actual native workflow files, independent full oracle and rejection barriers."""
import copy
import hashlib
import importlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import pytest
sys.path.insert(0,str(Path(__file__).resolve().parents[2]))
from workflow_engine import execute_workflow,GeoPythonWorkflowRunner
from addp_common.workflow_runtime.errors import WorkflowExecutionError
f=importlib.import_module('business.scripts.online-raster-sample-lines-fixture')
m=importlib.import_module('scripts.test.raster-sample-lines-persistence-online')

def localize(dag,root,target):
 for task in dag['tasks']:
  p=task['params']
  if task['operator']=='raster_load':
   source=root/p.pop('locator');p['access_plan']={'schema_version':'addp.workflow.access-plan/v1','source':{'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(source)}}}
  elif task['operator']=='load':p['path']=p.pop('locator');p['connection_info']={'mount_path':str(root)}
  elif task['operator']=='save':p.pop('target_parent_locator');p.pop('target_name');p.update(connection_info={'mount_path':str(target.parent)},path=target.name)

@pytest.fixture(scope='module')
def complete_sources(tmp_path_factory):
 root=tmp_path_factory.mktemp('raster-sample-lines');(root/'outputs').mkdir();(root/'.addp-online-owner').write_text('raster-sample-lines-123-1')
 initial=f.seed(root);expected=json.loads(f.encoded(f.oracle()));(root/f.ORACLE).write_bytes(f.encoded(expected));previews={}
 for name in f.CASES:
  dag=m.definition({n:n for n in f.SOURCES},'parent',name);localize(dag,root,root/'outputs'/name)
  result=execute_workflow(dag);assert result['status']=='success',result;previews[name]=json.loads(result['final_result'])
  proof=f.verify(root,list(previews),expected);assert proof['sources']==initial['sources']and proof['full_gpkg_checks']==len(previews)
 return root,initial,expected,previews

def test_sixteen_complete_gpkgs_independent_oracle_and_raw_archives(complete_sources,tmp_path):
 root,initial,expected,previews=complete_sources;assert len(expected)==16
 proof=f.verify(root,list(f.CASES),expected);assert proof['full_gpkg_checks']==16 and proof['sources']==initial['sources']
 archives=f.archive_files(root/'outputs',tmp_path,list(f.CASES),{},f.PREFIX+'-gpkgs');assert len(archives)==16
 for name in f.CASES:
  m.validate_preview(previews[name],expected[name],name)
  assert (tmp_path/archives[name]['path']).read_bytes()==(root/'outputs'/name).read_bytes()and archives[name]['size_bytes']>0

@pytest.mark.parametrize('problem',f.FAILURES)
@pytest.mark.parametrize('language',['zh-cn','en'])
def test_exact_bilingual_failures_publish_nothing_and_remove_workspaces(complete_sources,tmp_path,monkeypatch,problem,language):
 import workflow_engine
 root,initial,expected,_=complete_sources;name=next(iter(f.CASES));dag=m.definition({n:n for n in f.SOURCES},'parent',name,invalid=problem,language=language);target=tmp_path/'failed.gpkg';localize(dag,root,target)
 work=[];original=workflow_engine._execute_operator
 def track(operator,params):
  if operator=='raster_sample_lines':work.append(params['input_raster'].workspace)
  return original(operator,params)
 monkeypatch.setattr(workflow_engine,'_execute_operator',track)
 with pytest.raises(WorkflowExecutionError)as error:GeoPythonWorkflowRunner(language=language).execute(dag)
 assert error.value.error_code=='INVALID_PARAMS' and str(error.value)=='任务 sample 执行失败: '+m.MESSAGES[problem][language=='en']
 groups = (
  ('operator_raster_sample_band', 'band', {'band_zero', 'band_high', 'band_boolean', 'band_string', 'band_null'}),
  ('operator_raster_sample_alpha', 'band', {'alpha'}),
  ('operator_raster_line_sample_method', 'method', {'method_null', 'method_unknown'}),
  ('operator_raster_line_sample_spacing', 'spacing_metres', {'spacing_zero', 'spacing_negative', 'spacing_boolean', 'spacing_string', 'spacing_null', 'spacing_list'}),
  ('operator_raster_line_sample_id', 'id_field', {'id_geometry', 'id_null', 'id_unknown', 'id_duplicate'}),
  ('operator_raster_line_sample_crs', '', {'different_crs', 'geographic'}),
  ('operator_raster_line_sample_geometry', 'input_gdf', {'point', 'polygon', 'multiline', 'zero_line', 'z_line'}),
  ('operator_raster_line_sample_columns', 'input_gdf', {'collision_distance', 'collision_value', 'collision_status'}),
 )
 (reason, parameter), = ((reason, parameter) for reason, parameter, cases in groups if problem in cases)
 index, = (idx for idx, task in enumerate(dag['tasks'], 1) if task['id'] == 'sample')
 operator = {'operator_id': 'raster_sample_lines', 'node_index': index}
 if parameter:
  operator['parameter'] = parameter
 assert error.value.diagnostic == {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
                                   'reason': reason, 'operator': operator}
 assert work and all(not w.exists()for w in work)and not target.exists()and list(tmp_path.iterdir())==[]
 assert f.verify(root,list(f.CASES),expected)['sources']==initial['sources']

@pytest.mark.parametrize('fault',['value','fid','geometry','row','source','sidecar','type'])
def test_real_physical_corruption_and_source_or_extra_files_are_rejected(complete_sources,tmp_path,fault):
 from osgeo import ogr,gdal
 root,_,expected,_=complete_sources;dest=tmp_path/'mutated';shutil.copytree(root,dest);name='business-fid.gpkg';path=dest/'outputs'/name
 if fault=='sidecar':(dest/'outputs'/'unrequested.gpkg').write_bytes(b'extra')
 elif fault=='source':
  ds=gdal.Open(str(dest/'values.tif'),gdal.GA_Update);ds.GetRasterBand(2).Fill(999);ds=None
 else:
  ds=ogr.Open(str(path),1);layer=ds.GetLayer(0);feature=next(iter(layer))
  if fault=='row':layer.DeleteFeature(feature.GetFID())
  elif fault=='type':
   feature=None  # Release the old field definition before changing the layer schema.
   field=ogr.FieldDefn('unexpected',ogr.OFTString);layer.CreateField(field)
  else:
   if fault=='fid':feature.SetField('fid',123)
   elif fault=='geometry':feature.SetGeometry(ogr.CreateGeometryFromWkt('POINT(0 0)'if 'sample-lines'in f.PREFIX else'POLYGON((0 0,1 0,0 1,0 0))'))
   else:feature.SetField('sample_value',999)
   layer.SetFeature(feature)
  feature=layer=ds=None
 with pytest.raises(f.FixtureError):f.verify(dest,list(f.CASES),expected)

def test_archive_existing_bytes_are_not_repaired_or_overwritten(complete_sources,tmp_path):
 root,_,_,_=complete_sources;files=f.archive_files(root/'outputs',tmp_path,list(f.CASES),{},f.PREFIX+'-gpkgs');name=next(iter(files));p=tmp_path/files[name]['path'];p.chmod(0o644);p.write_bytes(p.read_bytes()+b'changed');changed=p.read_bytes()
 with pytest.raises(f.FixtureError):f.archive_files(root/'outputs',tmp_path,list(f.CASES),files,f.PREFIX+'-gpkgs')
 assert p.read_bytes()==changed

@pytest.mark.parametrize('scope', [f.LINE_SCOPE, f.PROFILE_SCOPE], ids=['line-sampling','elevation-profile'])
def test_worker_stdin_frozen_source_run_scope_poison_and_cleanup(tmp_path,scope):
 script=Path(f.__file__).read_text();sha=hashlib.sha256(script.encode()).hexdigest()
 scratch=tmp_path.resolve();root=scratch/('addp-'+scope.PREFIX+'-owned')
 root.mkdir();(root/'outputs').mkdir();(root/'.addp-online-owner').write_text(scope.PREFIX+'-123-1')
 env={**os.environ,'TMPDIR':str(scratch)}
 mode = ['--elevation-profile'] if scope is f.PROFILE_SCOPE else []
 def call(action,*names):return subprocess.run([sys.executable,'-','--worker',action,str(root),*mode,*names],input=script.encode(),cwd=tmp_path,env=env,capture_output=True)
 seeded=call('seed');assert seeded.returncode==0,seeded.stderr
 baseline=call('oracle',sha);assert baseline.returncode==0,baseline.stderr;anchor=json.loads(baseline.stdout)['oracle_sha256']
 assert call('verify',anchor,sha).returncode==0
 original = f.archive_files(root, tmp_path, [scope.ORACLE], {}, scope.PREFIX + '-oracle')[scope.ORACLE]
 assert all(not part.startswith('.') for part in Path(original['path']).parts)
 assert original['sha256'] == anchor
 assert (tmp_path / original['path']).read_bytes() == (root / scope.ORACLE).read_bytes()
 residual=scratch/'addp-raster-execution-leftover';residual.mkdir()
 failure=call('verify',anchor,sha)
 assert failure.returncode==1 and b'Runtime execution workspace residual' in failure.stderr
 residual.rmdir()
 assert call('verify',anchor,'b'*64).returncode!=0
 (root/'.addp-online-owner').write_text(scope.PREFIX+'-124-1');assert call('verify',anchor,sha).returncode!=0;(root/'.addp-online-owner').write_text(scope.PREFIX+'-123-1')
 (root/scope.ORACLE).chmod(0o644);assert call('verify',anchor,sha).returncode!=0
 (root/scope.ORACLE).write_bytes(b'{}');assert call('verify',anchor,sha).returncode!=0
 assert json.loads(call('cleanup-oracle').stdout)['oracle_cache_removed']is True

def test_oracle_is_independent_of_product_computation_and_readers(monkeypatch):
 import operators.raster_compute as c
 def forbidden(*a,**kw):raise AssertionError('product cannot define expected output')
 for name in('raster_sample_lines','_blocks','_open','_vector_zone_blocks','_sample_point_groups'):
  if hasattr(c,name):monkeypatch.setattr(c,name,forbidden)
 assert set(f.oracle())==set(f.CASES)


@pytest.fixture(scope='module')
def elevation_profile_sources(tmp_path_factory):
    root = tmp_path_factory.mktemp('elevation-profile')
    (root/'outputs').mkdir()
    (root/'.addp-online-owner').write_text(f.PROFILE_PREFIX+'-123-1')
    scope = f.PROFILE_SCOPE
    initial = f.seed(root, scope)
    expected = f.oracle(scope)
    (root/scope.ORACLE).write_bytes(f.encoded(expected))
    previews = {}
    sources = {name: name for name in scope.SOURCES}
    for name in scope.CASES:
        dag = m.definition(sources, 'parent', name, scope=scope)
        localize(dag, root, root/'outputs'/name)
        result = execute_workflow(dag)
        assert result['status'] == 'success', result
        previews[name] = json.loads(result['final_result'])
        proof = f.verify(root, list(previews), expected, scope)
        assert proof['sources'] == initial['sources'] and proof['full_gpkg_checks'] == len(previews)
    return root, initial, expected, previews


def test_elevation_profile_complete_gpkg_archive_and_gap_segments(elevation_profile_sources, tmp_path):
    root, initial, expected, previews = elevation_profile_sources
    scope = f.PROFILE_SCOPE
    observed = f.verify(root, list(scope.CASES), expected, scope)
    assert observed['full_gpkg_checks'] == 16 and observed['sources'] == initial['sources']
    assert observed['targets']['cell.gpkg']['profile_segments'] == [
        [[1, 2.], [1, 4.]], [[1, 8.], [1, 10.], [1, 12.], [1, 14.]]
    ]
    assert observed['targets']['default-cell.gpkg']['profile_segments'] == observed['targets']['cell.gpkg']['profile_segments']
    assert observed['targets']['all-invalid.gpkg']['profile_segments'] == []
    assert observed['targets']['empty.gpkg']['feature_count'] == 0
    assert observed['targets']['business-fid.gpkg']['storage_fid_column'].casefold() != 'fid'
    for name in ('nodata-gap.gpkg', 'mask-gap.gpkg', 'alpha-gap.gpkg'):
        rows = [row['properties'] for row in expected[name]]
        assert [row['sample_status'] for row in rows[:5]] == ['outside','ok','ok','nodata','ok']
        assert [row['elevation_m'] for row in rows[:5]] == [None,-12.,0.,None,30.]
    supports = [row['properties'] for row in expected['bilinear-gap.gpkg']]
    assert [row['sample_status'] for row in supports[:5]] == ['ok','nodata','nodata','ok','ok']
    assert supports[6]['elevation_m'] == 0.
    archives = f.archive_files(root/'outputs', tmp_path, list(scope.CASES), {}, scope.PREFIX+'-gpkgs')
    assert len(archives) == 16
    for name in scope.CASES:
        m.validate_preview(previews[name], expected[name], name)
        raw = (root/'outputs'/name).read_bytes()
        assert (tmp_path/archives[name]['path']).read_bytes() == raw
        assert (archives[name]['size_bytes'], archives[name]['sha256']) == (len(raw), hashlib.sha256(raw).hexdigest())


@pytest.mark.parametrize('problem', [problem for problem in f.PROFILE_FAILURES if problem not in m.PROFILE_ENTRY_PARAMETERS])
@pytest.mark.parametrize('language', ['zh-cn','en'])
def test_elevation_profile_exact_bilingual_node_rejections(elevation_profile_sources, tmp_path, monkeypatch,
                                                         problem, language):
    import workflow_engine
    root, initial, expected, _ = elevation_profile_sources
    scope = f.PROFILE_SCOPE
    dag = m.definition({name: name for name in scope.SOURCES}, 'parent', 'cell.gpkg',
                       invalid=problem, language=language, scope=scope)
    target = tmp_path/'failed.gpkg'
    localize(dag, root, target)
    workspaces = []
    original = workflow_engine._execute_operator

    def track(operator, params):
        if operator == 'raster_elevation_profile':
            workspaces.append(params['input_raster'].workspace)
        return original(operator, params)

    monkeypatch.setattr(workflow_engine, '_execute_operator', track)
    with pytest.raises(WorkflowExecutionError) as error:
        GeoPythonWorkflowRunner(language=language).execute(dag)
    assert error.value.error_code == 'INVALID_PARAMS'
    assert str(error.value) == '任务 sample 执行失败: '+m.PROFILE_MESSAGES[problem][language == 'en']
    assert error.value.diagnostic == m.node_diagnostic(problem, dag)
    assert workspaces and all(not workspace.exists() for workspace in workspaces)
    assert list(tmp_path.iterdir()) == []
    assert f.verify(root,list(scope.CASES),expected,scope)['sources'] == initial['sources']


@pytest.mark.parametrize('column,value', [('elevation_m', 0.), ('sample_status', 'ok'), ('distance_m', 7.)])
def test_elevation_profile_actual_gpkg_gap_corruption_is_rejected(elevation_profile_sources,tmp_path,column,value):
    from osgeo import ogr
    root, _, expected, _ = elevation_profile_sources
    name = 'cell.gpkg'
    output = tmp_path/name
    shutil.copyfile(root/'outputs'/name, output)
    dataset = ogr.Open(str(output),1)
    layer = dataset.GetLayer(0)
    for row in layer:
        if row.GetField('sample_status') == 'nodata':
            row.SetField(column,value)
            assert layer.SetFeature(row) == ogr.OGRERR_NONE
            break
    else:
        pytest.fail('the actual GeoPackage has no NoData gap to corrupt')
    row = layer = dataset = None
    with pytest.raises(f.FixtureError):
        f.verify_profile_segments(output, f.verify(root,[*f.PROFILE_CASES],expected,f.PROFILE_SCOPE)['targets'][name],
                                  expected[name])
