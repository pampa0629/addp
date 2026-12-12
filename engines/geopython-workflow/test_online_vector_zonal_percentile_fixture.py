"""Actual GPKG oracle and accurate rejection tests; no Hosted claims."""
import hashlib
import io
import importlib
import json
import math
from pathlib import Path
import shutil
import subprocess
import sys
import os
from unittest.mock import Mock
import pytest
from workflow_engine import execute_workflow,GeoPythonWorkflowRunner
from addp_common.workflow_runtime.errors import WorkflowExecutionError
f=importlib.import_module('business.scripts.online-vector-zonal-percentile-fixture')
m=importlib.import_module('scripts.test.vector-zonal-percentile-persistence-online')

@pytest.mark.parametrize('variant', [
    'percentile', 'percentiles', 'weighted', 'weighted-stddev',
    'area-weighted', 'area-weighted-stddev',
])
def test_vector_zonal_rejects_other_formats_using_ogr_driver_api(variant, monkeypatch, tmp_path):
    from osgeo import ogr

    fixture = importlib.import_module(f'business.scripts.online-vector-zonal-{variant}-fixture')
    # GDAL 3.8 exposes GetName() on the OGR driver returned by ogr.Open().
    driver = Mock(spec_set=['GetName'])
    driver.GetName.return_value = 'GeoJSON'
    dataset = Mock(spec_set=['GetDriver', 'GetLayerCount'])
    dataset.GetDriver.return_value = driver
    dataset.GetLayerCount.return_value = 1
    monkeypatch.setattr(ogr, 'Open', lambda path, mode: dataset)
    path = tmp_path / 'zones.gpkg'
    if variant.startswith('area-weighted'):
        with pytest.raises(fixture.FixtureError, match='source GeoPackage inventory differs'):
            fixture.verify_source_vector(path, path.name)
    else:
        with pytest.raises(fixture.FixtureError, match='exactly one GeoPackage layer required'):
            fixture.verify_vector(path, [], [], 4326)
    driver.GetName.assert_called_once_with()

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
def vector_zonal_sources(tmp_path_factory):
    root=tmp_path_factory.mktemp('vector-zonal-percentile');(root/'outputs').mkdir();(root/'.addp-online-owner').write_text('owned');(root/'.addp-publication').mkdir(mode=0o700)
    initial=f.seed(root);expected=f.oracle();(root/f.ORACLE).write_bytes(f.encoded(expected));previews={}
    for name in f.CASES:
        dag=m.definition({n:n for n in f.SOURCES},'parent',name);localize(dag,root,root/'outputs'/name)
        result=execute_workflow(dag);assert result['status']=='success',result
        previews[name]=json.loads(result['final_result'])
    return root,initial,expected,previews

def test_vector_zonal_percentile_sixteen_real_gpkgs_complete_independent_oracle_and_raw_archive(vector_zonal_sources,tmp_path):
    root,initial,expected,previews=vector_zonal_sources;report=f.verify(root,list(f.CASES),expected)
    assert report['sources']==initial['sources'] and report['full_gpkg_checks']==16
    archive=f.archive_files(root/'outputs',tmp_path,list(f.CASES),{},'vector-zonal-percentile-gpkgs')
    for name in f.CASES:
        m.validate_preview(previews[name],expected[name],name)
        assert (tmp_path/archive[name]['path']).read_bytes()==(root/'outputs'/name).read_bytes()
    assert expected['empty-zones.gpkg']==[] and all(r['properties']['zonal_percentile_value_1'] is None for r in expected['invalid-values.gpkg'])
    assert expected['p50-odd.gpkg'][0]['properties']['zonal_percentile_value_1']==0.
    assert expected['p50-even.gpkg'][0]['properties']['zonal_percentile_value_1']==2.5
    assert expected['p33-touched.gpkg'][5]['properties']['zonal_total_count']>0 and expected['p33-center.gpkg'][5]['properties']['zonal_total_count']==0
    assert expected['p25.gpkg'][6]['properties']['zonal_percentile_value_1']==0.


@pytest.mark.parametrize('variant', ['percentile', 'weighted', 'weighted-stddev'])
def test_private_tiff_classified_geopackage(variant, tmp_path):
    from datetime import datetime, timedelta, timezone
    from uuid import uuid4
    from addp_common.workflow_runtime.admission import AdmissionLimits, ExecutionAdmission
    from private_files import FileManifest, PrivateFileError, PrivateFiles

    fixture = importlib.import_module(f'business.scripts.online-vector-zonal-{variant}-fixture')
    suite = importlib.import_module(f'scripts.test.vector-zonal-{variant}-persistence-online')
    root = tmp_path / 'source'
    (root / 'outputs').mkdir(parents=True)
    (root / '.addp-online-owner').write_text('owned')
    fixture.seed(root)
    name = 'classified.gpkg'
    dag = suite.definition({n: n for n in fixture.SOURCES}, 'output', name)
    inputs = []
    payloads = []
    for task in dag['tasks']:
        if task['operator'] != 'raster_load':
            continue
        data = (root / task['params'].pop('locator')).read_bytes()
        payloads.append(data)
        inputs.append({'node_id': task['id'], 'format': 'tiff', 'size_bytes': str(len(data)),
                       'sha256': hashlib.sha256(data).hexdigest()})
    assert [item['node_id'] for item in inputs] == (
        ['values'] if variant == 'percentile' else ['values', 'weights']
    )
    save = dag['tasks'][-1]['params']
    del save['target_parent_locator'], save['target_name']
    raw = {
        'schema_version': 'addp.workflow.private-files/v2', 'tenant_id': '2',
        'execution_id': str(uuid4()), 'attempt': 1, 'authorization_id': '101',
        'scope_digest': 'a' * 64, 'deadline': (datetime.now(timezone.utc) + timedelta(seconds=45)).isoformat(),
        'workflow_json': json.dumps(dag), 'outputs': ['save'],
        'inputs': inputs,
    }
    # TIFF-only inputs can produce COGs, but cannot mix them with the GeoPackage.
    cog = {'id': 'surface', 'operator': 'raster_save', 'depends_on': ['values'],
           'params': {'input_raster': {'$ref': 'values'}, 'profile': 'cog'}}
    cog_tasks = [*dag['tasks'][:-1], cog]

    def manifest(tasks, outputs):
        return FileManifest.parse({**raw, 'workflow_json': json.dumps({'tasks': tasks}), 'outputs': outputs})

    assert manifest(cog_tasks, ['surface']).output_formats == ('tiff',)
    if len(inputs) == 2:
        third = {'id': 'extra', 'operator': 'raster_load', 'params': {}, 'depends_on': []}
        with pytest.raises(PrivateFileError, match='WORKFLOW_MISMATCH'):
            FileManifest.parse({**raw, 'inputs': [*inputs, {**inputs[0], 'node_id': 'extra'}],
                                'workflow_json': json.dumps({'tasks': [third, *cog_tasks]}),
                                'outputs': ['surface']})
    with pytest.raises(PrivateFileError, match='WORKFLOW_MISMATCH'):
        manifest(cog_tasks, ['save'])
    with pytest.raises(PrivateFileError, match='WORKFLOW_MISMATCH'):
        manifest([*dag['tasks'], cog], ['save', 'surface'])
    with pytest.raises(PrivateFileError, match='WORKFLOW_MISMATCH'):
        manifest([*dag['tasks'], {**dag['tasks'][-1], 'id': 'other'}], ['save', 'other'])
    for forbidden in ({'write_mode': 'overwrite'}, {'target_name': 'external.tif'},
                      {'access_plan': {}}, {'profile': 'geotiff'}):
        invalid = {**cog, 'params': {**cog['params'], **forbidden}}
        with pytest.raises(PrivateFileError, match='WORKFLOW_MISMATCH'):
            manifest([*cog_tasks[:-1], invalid], ['surface'])
    with pytest.raises(PrivateFileError, match='WORKFLOW_MISMATCH'):
        manifest(dag['tasks'][:-1], [])

    creator = ('develop-service-principal', '2')
    files = PrivateFiles(FileManifest.parse(raw), creator, parent=tmp_path)
    try:
        for ordinal, payload in enumerate(payloads):
            files.put_input(creator, ordinal, io.BytesIO(payload))
        bounds = AdmissionLimits(1, 1)
        files.start(creator, 'en', admission=ExecutionAdmission(bounds, bounds), cache_bytes=64 << 20)
        assert files.worker.wait(45) and files.worker.stopped()
        status = files.status(creator)
        assert status['execution']['status'] == 'success', status
        assert [output['node_id'] for output in status['outputs']] == ['save']
        fixture.verify_vector(files.directory / 'output-0.gpkg', fixture.oracle()[name], fixture.schema(name),
                              3857, name=name, ordered=False)
    finally:
        assert files.cleanup(creator) == {'cleanup': 'passed'}
    assert not files.directory.exists()

@pytest.mark.parametrize('problem',f.FAILURES)
@pytest.mark.parametrize('language',['zh-cn','en'])
def test_vector_zonal_percentile_forty_eight_exact_submitted_failures_and_no_output(vector_zonal_sources,tmp_path,monkeypatch,problem,language):
    import workflow_engine
    root,initial,expected,_=vector_zonal_sources
    dag=m.definition({n:n for n in f.SOURCES},'parent','p25.gpkg',invalid=problem,language=language);target=tmp_path/'failed.gpkg';localize(dag,root,target)
    workspaces=[];original=workflow_engine._execute_operator
    def track(name,params):
        if name=='raster_vector_zonal_statistics':workspaces.append(params['input_raster'].workspace)
        return original(name,params)
    monkeypatch.setattr(workflow_engine,'_execute_operator',track)
    with pytest.raises(WorkflowExecutionError) as error:GeoPythonWorkflowRunner(language=language).execute(dag)
    assert error.value.error_code=='INVALID_PARAMS' and str(error.value)=='任务 analysis 执行失败: '+m.MESSAGES[problem][language=='en']
    diagnostic = error.value.diagnostic
    assert diagnostic['schema_version'] == 'addp.execution-failure/v3'
    assert diagnostic['stage'] == 'execution' and diagnostic['reason'].startswith('operator_vector_zonal_')
    node_index, = (i for i, task in enumerate(dag['tasks'], 1) if task['id'] == 'analysis')
    assert diagnostic['operator']['node_index'] == node_index
    assert diagnostic['operator']['operator_id'] == 'raster_vector_zonal_statistics'
    if problem not in m.ENTRY_PARAMETERS:
        assert diagnostic == m.node_diagnostic(problem, dag)
    assert workspaces and all(not p.exists() for p in workspaces) and not target.exists()
    assert f.verify(root,list(f.CASES),expected)['sources']==initial['sources']

@pytest.mark.parametrize('fault',['percentile','one-ulp','geometry','count','null','property','schema','source-mask','sidecar'])
def test_vector_zonal_percentile_real_physical_corruption_is_rejected(vector_zonal_sources,tmp_path,fault):
    from osgeo import ogr,gdal
    import numpy as np
    original,_,expected,_=vector_zonal_sources;root=tmp_path/'changed';shutil.copytree(original,root)
    if fault=='source-mask':
        ds=gdal.Open(str(root/'values.tif'),gdal.GA_Update);ds.GetRasterBand(1).GetMaskBand().WriteArray(np.zeros((1,1),np.uint8),10,10);ds=None
    elif fault=='sidecar':(root/'outputs'/'unrequested.gpkg').write_bytes(b'bad')
    else:
        ds=ogr.Open(str(root/'outputs'/'p50-even.gpkg'),1);layer=ds.GetLayer(0)
        if fault=='schema':
            # CreateField invalidates Features using the old layer definition.
            # This branch must not fetch a Feature, including for cleanup.
            before_schema=[(layer.GetLayerDefn().GetFieldDefn(i).GetName(),layer.GetLayerDefn().GetFieldDefn(i).GetType()) for i in range(layer.GetLayerDefn().GetFieldCount())]
            assert layer.CreateField(ogr.FieldDefn('unexpected',ogr.OFTString))==ogr.OGRERR_NONE
        else:
            feature=layer.GetNextFeature();assert feature is not None
            if fault in ('percentile','one-ulp'):feature.SetField('zonal_percentile_value_1',3.5 if fault=='percentile' else math.nextafter(2.5,math.inf))
            elif fault=='geometry':feature.SetGeometry(ogr.CreateGeometryFromWkt('POLYGON ((0 0,1 0,1 1,0 0))'))
            elif fault=='count':feature.SetField('zonal_valid_count',99)
            elif fault=='null':feature.SetFieldNull('zonal_percentile_value_1')
            else:feature.SetField('label','changed')
            assert layer.SetFeature(feature)==ogr.OGRERR_NONE
            feature=None
        layer=ds=None
        if fault=='schema':
            reopened=ogr.Open(str(root/'outputs'/'p50-even.gpkg'),0);layer=reopened.GetLayer(0)
            actual_schema=[(layer.GetLayerDefn().GetFieldDefn(i).GetName(),layer.GetLayerDefn().GetFieldDefn(i).GetType()) for i in range(layer.GetLayerDefn().GetFieldCount())]
            assert actual_schema==before_schema+[('unexpected',ogr.OFTString)]
            layer=reopened=None
    reason={'percentile':'exact percentile','one-ulp':'exact percentile','geometry':'full geometry','count':'exact count','null':'nonnumeric or nonfinite statistic','property':'original property','schema':'field names/order/types','source-mask':'complete source pixels','sidecar':'unexpected output'}[fault]
    with pytest.raises(f.FixtureError,match=reason):f.verify(root,list(f.CASES),expected)


def test_vector_zonal_percentile_schema_change_has_no_live_feature(vector_zonal_sources,tmp_path,monkeypatch):
    """OGR schema changes invalidate live Features; reject before native damage."""
    import weakref
    from osgeo import ogr
    original_next=ogr.Layer.GetNextFeature;original_create=ogr.Layer.CreateField
    observed=[];changes=[]
    def next_feature(layer,*args,**kwargs):
        feature=original_next(layer,*args,**kwargs)
        if feature is not None:observed.append((int(layer.this),weakref.ref(feature)))
        return feature
    def create_field(layer,definition,*args,**kwargs):
        live=sum(reference() is not None for owner,reference in observed if owner==int(layer.this))
        assert live==0,'schema mutation would invalidate a live OGR Feature'
        changes.append((definition.GetName(),definition.GetType(),live))
        return original_create(layer,definition,*args,**kwargs)
    monkeypatch.setattr(ogr.Layer,'GetNextFeature',next_feature)
    monkeypatch.setattr(ogr.Layer,'CreateField',create_field)
    test_vector_zonal_percentile_real_physical_corruption_is_rejected(vector_zonal_sources,tmp_path,'schema')
    assert changes==[('unexpected',ogr.OFTString,0)]


@pytest.mark.parametrize('fault',['changed','deleted','manifest','extra'])
def test_vector_zonal_percentile_gpkg_archive_never_repairs_or_overwrites(vector_zonal_sources,tmp_path,fault):
    root,_,_,_=vector_zonal_sources;receipts=f.archive_files(root/'outputs',tmp_path,list(f.CASES),{},'vector-zonal-percentile-gpkgs');path=tmp_path/receipts['p25.gpkg']['path']
    if fault=='changed':path.chmod(0o644);path.write_bytes(path.read_bytes()+b' ')
    elif fault=='deleted':path.unlink()
    elif fault=='manifest':(tmp_path/'vector-zonal-percentile-gpkgs-manifest.json').write_text('{}')
    else:(path.parent/'extra.gpkg').write_bytes(b'extra')
    with pytest.raises(f.FixtureError):f.archive_files(root/'outputs',tmp_path,list(f.CASES),receipts,'vector-zonal-percentile-gpkgs')

def test_vector_zonal_percentile_worker_stdin_frozen_oracle_poison_and_cleanup(tmp_path):
    root=tmp_path/'source';root.mkdir();(root/'outputs').mkdir();(root/'.addp-online-owner').write_text('owned');(root/'.addp-publication').mkdir(mode=0o700)
    script=Path(f.__file__).read_bytes();env=os.environ.copy();env.pop('PYTHONPATH',None)
    scratch=tmp_path/'runtime-tmp';scratch.mkdir();env['TMPDIR']=str(scratch)
    def call(action,*names):return subprocess.run([sys.executable,'-','--worker',action,str(root),*names],input=script,cwd=tmp_path,env=env,capture_output=True)
    assert call('seed').returncode==0
    result=call('oracle');assert result.returncode==0,result.stderr.decode();anchor=json.loads(result.stdout)['oracle_sha256']
    assert call('verify',anchor).returncode==0
    (root/f.ORACLE).chmod(0o644);(root/f.ORACLE).write_bytes(b'{}')
    result=call('verify',anchor);assert result.returncode!=0 and b'oracle cache hash changed' in result.stderr
    assert json.loads(call('cleanup-oracle').stdout)['oracle_cache_removed'] is True
