"""Exercise the T4 independent byte verifier with real GDAL and local S3 transport."""
import base64
import importlib.util
import hashlib
import math
import importlib
import json
from pathlib import Path
from subprocess import CompletedProcess
import struct
import time
from unittest.mock import patch

from osgeo import gdal, osr
import pytest

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('online_raster_fixture', ROOT / 'business/scripts/online-raster-minio-fixture.py')
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)
capacity_spec = importlib.util.spec_from_file_location('capacity_raster_fixture', ROOT / 'business/scripts/online-raster-capacity-fixture.py')
capacity_fixture = importlib.util.module_from_spec(capacity_spec)
capacity_spec.loader.exec_module(capacity_fixture)


@pytest.fixture
def capacity_source(tmp_path, monkeypatch):
    import numpy as np
    monkeypatch.setattr(capacity_fixture, 'SIZE', 64)
    path = tmp_path/'capacity-source.tif'
    source = gdal.GetDriverByName('GTiff').Create(str(path),64,64,4,gdal.GDT_UInt16)
    reference = osr.SpatialReference(); reference.ImportFromEPSG(32617)
    source.SetGeoTransform(capacity_fixture.TRANSFORM); source.SetProjection(reference.ExportToWkt())
    arrays = []
    for index in range(4):
        values = (np.arange(4096).reshape(64,64)+1+index*100).astype(np.uint16)
        values[:2,:2] = 0  # Entire first output cell is invalid.
        values[index*2+4,5] = 0  # Independent per-band holes exclude joint contributors.
        if index == 3: values[-1,-1] = 0
        source.GetRasterBand(index+1).WriteArray(values)
        source.GetRasterBand(index+1).SetNoDataValue(0)
        arrays.append(values)
    source = None
    expected = np.full((32,32),np.nan)
    # Deliberately scalar and independent of the strip/vectorized verifier.
    for row in range(32):
        for column in range(32):
            contributors = []
            for y in (row*2,row*2+1):
                for x in (column*2,column*2+1):
                    values = [int(array[y,x]) for array in arrays]
                    if all(value != 0 for value in values): contributors.append(sum(values)*2+1)
            if contributors: expected[row,column] = sum(contributors)/len(contributors)
    yield gdal.Open(str(path)), expected


def capacity_cog(tmp_path, expected, *, corruption=None):
    values = expected.copy()
    if corruption == 'last-pixel': values[-1,-1] += 1
    if corruption == 'nodata-mask': values[0,0] = 0
    path = tmp_path/'capacity-computed.tif'
    output = gdal.GetDriverByName('GTiff').Create(str(path),32,32,1,gdal.GDT_Float64)
    reference = osr.SpatialReference(); reference.ImportFromEPSG(32617)
    output.SetGeoTransform((600001 if corruption=='shifted-grid' else 600000,20,0,4000020,0,-20))
    output.SetProjection(reference.ExportToWkt())
    band=output.GetRasterBand(1); band.SetNoDataValue(float('nan')); band.WriteArray(values)
    output.BuildOverviews('NEAREST',[2,4,8,16])
    if corruption == 'overview':
        band.GetOverview(3).WriteRaster(1,1,1,1,struct.pack('<d',-1),buf_type=gdal.GDT_Float64)
    band=output=None
    cog_path=tmp_path/'capacity-output.cog.tif'
    converted=gdal.Translate(str(cog_path),str(path),format='COG',creationOptions=['BLOCKSIZE=128','OVERVIEWS=FORCE_USE_EXISTING'])
    converted=None
    return cog_path


def test_capacity_full_pixel_mask_and_all_pyramids_use_independent_scalar_oracle(capacity_source,tmp_path):
    import numpy as np
    source, expected = capacity_source
    np.testing.assert_allclose(capacity_fixture.expected_rows(source,0,32),expected,equal_nan=True)
    facts = capacity_fixture.verify_file(source,capacity_cog(tmp_path,expected))
    assert facts['full_pixel_and_mask_verification'] and facts['cog_valid']
    assert facts['valid_pixels'] == 1023
    assert facts['overview_sizes'] == [[16,16],[8,8],[4,4],[2,2]]
    assert type(facts['size_bytes']) is int and facts['size_bytes']>0


@pytest.mark.parametrize('corruption',['last-pixel','nodata-mask','shifted-grid','overview'])
def test_capacity_verifier_rejects_final_pixel_mask_grid_and_deepest_overview_corruption(capacity_source,tmp_path,corruption):
    source, expected = capacity_source
    with pytest.raises(capacity_fixture.shared.FixtureError):
        capacity_fixture.verify_file(source,capacity_cog(tmp_path,expected,corruption=corruption))


@pytest.fixture
def capacity_directory_source(tmp_path,monkeypatch):
    import numpy as np
    size=1026
    monkeypatch.setattr(capacity_fixture,'SIZE',size)
    root=tmp_path/'secrets';(root/'public-source').mkdir(parents=True)
    path=root/'public-source'/capacity_fixture.SOURCE_NAME
    dataset=gdal.GetDriverByName('GTiff').Create(str(path),size,size,4,gdal.GDT_UInt16)
    projection=osr.SpatialReference();projection.ImportFromEPSG(32617)
    dataset.SetProjection(projection.ExportToWkt());dataset.SetGeoTransform(capacity_fixture.TRANSFORM)
    for index in range(1,5):
        rows,columns=np.indices((size,size));values=((columns+rows*7+index*100)%60000+1).astype(np.uint16)
        values[index*2+1,index*2+1]=0;values[-1,index*2+1]=0
        band=dataset.GetRasterBand(index);band.WriteArray(values);band.SetNoDataValue(0)
        band.SetColorInterpretation(gdal.GCI_GrayIndex if index==1 else gdal.GCI_Undefined)
    band=dataset=None
    original=capacity_fixture.digest(path)
    tiles=capacity_fixture.prepare_mosaic_source(root)
    assert len(tiles)==4 and all(f['full_pixel_and_mask_verification'] for f in tiles.values())
    source=gdal.Open(str(path))
    yield root,source,original
    source=None
    assert capacity_fixture.digest(path)==original


def directory_capacity_result(root,tmp_path,leaf_concurrency=1):
    from operators.raster_operators import build_raster_mosaic
    target=tmp_path/'capacity-mosaic-l1-r1'
    result=build_raster_mosaic(
        access_plan={'source':{'root_uri':str(root/capacity_fixture.MOSAIC_SOURCE_PREFIX),'recursive':True,'include_patterns':['*.tif']},
                     'target':{'dataset_root_uri':str(target),'dataset_name':target.name}},
        placement={'mode':'detached'},cog={'compression':'DEFLATE','blocksize':512,'overview_resampling':'NEAREST',
            'leaf_concurrency':leaf_concurrency,'num_threads':1,'leaf_retry_attempts':1},
        overview={'enabled':True,'max_pixels':(capacity_fixture.SIZE//2)**2,'resampling':'NEAREST'},tiles={'enabled':False})
    assert result['stage_timings']['leaf_cog']['generated_count']==4
    assert result['stage_timings']['leaf_cog']['concurrency']==leaf_concurrency
    return target


@pytest.mark.parametrize('leaf_concurrency',[1,4])
def test_capacity_directory_all_bands_global_base_grid_and_full_pyramids(capacity_directory_source,tmp_path,leaf_concurrency):
    root,source,_=capacity_directory_source
    target=directory_capacity_result(root,tmp_path,leaf_concurrency)
    sizes={p.relative_to(target).as_posix():p.stat().st_size for p in target.rglob('*') if p.is_file()}
    facts=capacity_fixture.verify_mosaic_directory(source,target,target.name,sizes)
    assert facts['object_count']==7 and len(facts['rasters'])==5
    assert facts['physical_size_bytes']==facts['object_size_bytes']==sum(sizes.values())>0
    overview=facts['rasters']['overviews/overview.cog.tif']
    assert (overview['width'],overview['height'],overview['band_count'])==(513,513,4)
    assert overview['overview_sizes']==[[256,256]]
    assert all(r['cog_valid'] and r['full_pixel_and_mask_verification'] for r in facts['rasters'].values())


@pytest.mark.parametrize('fault',['last-band-pixel','independent-mask','grid','pyramid','missing','extra','index-binding','manifest-grid','object-float'])
def test_capacity_directory_oracle_rejects_corrupt_components_and_scope(capacity_directory_source,tmp_path,fault):
    root,source,_=capacity_directory_source;target=directory_capacity_result(root,tmp_path)
    if fault in ('last-band-pixel','independent-mask','grid','pyramid'):
        path=target/'overviews/overview.cog.tif';intermediate=tmp_path/'changed.tif'
        dataset=gdal.Translate(str(intermediate),str(path),format='GTiff',creationOptions=['COPY_SRC_OVERVIEWS=YES'])
        if fault=='last-band-pixel':dataset.GetRasterBand(4).WriteRaster(512,512,1,1,struct.pack('<H',65534),buf_type=gdal.GDT_UInt16)
        elif fault=='independent-mask':dataset.GetRasterBand(3).SetNoDataValue(65535)
        elif fault=='grid':
            gt=list(dataset.GetGeoTransform());gt[0]+=10;dataset.SetGeoTransform(gt)
        else:dataset.GetRasterBand(4).GetOverview(0).WriteRaster(255,255,1,1,struct.pack('<H',65534),buf_type=gdal.GDT_UInt16)
        dataset=None;path.unlink()
        converted=gdal.Translate(str(path),str(intermediate),format='COG',creationOptions=['BLOCKSIZE=512','OVERVIEWS=FORCE_USE_EXISTING'])
        converted=None
    elif fault=='missing':(target/'index/source-index.json').unlink()
    elif fault=='extra':(target/'keep.txt').write_text('unexpected')
    elif fault=='index-binding':
        path=target/'index/source-index.json';payload=json.loads(path.read_text())
        payload['leaves'][0]['source_ref']=payload['leaves'][1]['source_ref'];path.write_text(json.dumps(payload))
    elif fault=='manifest-grid':
        path=target/'mosaic.addp.json';payload=json.loads(path.read_text())
        payload['summary']['vrt_width']+=1;path.write_text(json.dumps(payload))
    sizes={p.relative_to(target).as_posix():p.stat().st_size for p in target.rglob('*') if p.is_file()}
    if fault=='object-float':sizes['mosaic.addp.json']=float(sizes['mosaic.addp.json'])
    with pytest.raises(capacity_fixture.shared.FixtureError):capacity_fixture.verify_mosaic_directory(source,target,target.name,sizes)


class LocalMinio:
    objects = {}

    def __init__(self, endpoint, **kwargs): self.endpoint = endpoint
    def make_bucket(self, bucket): pass
    def fput_object(self, bucket, name, path, **kwargs): self.objects[self.endpoint, bucket, name] = Path(path).read_bytes()
    def fget_object(self, bucket, name, path): Path(path).write_bytes(self.objects[self.endpoint, bucket, name])
    def list_objects(self, bucket, **kwargs):
        return [type('Object', (), {'object_name': name}) for endpoint, bucket_name, name in self.objects if (endpoint, bucket_name) == (self.endpoint, bucket)]


def assert_physical_size(evidence, name):
    stored = LocalMinio.objects['target', 'raster-target', name]
    assert type(evidence['size_bytes']) is int
    assert evidence['size_bytes'] == len(stored) > 0
    assert evidence['sha256'] == hashlib.sha256(stored).hexdigest()


@pytest.fixture
def physical(tmp_path):
    config = tmp_path / 'fixture.json'
    config.write_text(json.dumps({role: {'endpoint': role, 'bucket': 'raster-' + role, 'access_key': 'test', 'secret_key': 'test'} for role in fixture.MINIO_ROLES}))
    LocalMinio.objects = {}
    with patch('minio.Minio', LocalMinio), patch.object(fixture, 'provision_target_writer', return_value={'writer_is_root': False, 'error_code': 'AccessDenied'}):
        seeded = fixture.worker('seed', config)
        assert seeded['seeded']
        fixture.private_json(config.with_name('raster-source-sha256.json'), seeded['source_sha256'])
        yield config


@pytest.fixture
def terrain_artifacts(physical,tmp_path,monkeypatch):
    from operators.raster_compute import (raster_workspace,raster_load,raster_slope,raster_aspect,
        raster_hillshade,raster_build_overviews,raster_save)
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    def verify_manifest(action):
        evidence = fixture.worker(action, physical)
        with patch.object(scene.subprocess, 'run', return_value=CompletedProcess([], 0, json.dumps(evidence), '')):
            assert scene.physical(ROOT, {}, action) == evidence
        return evidence
    for name in fixture.preterrain_target_names():
        LocalMinio.objects['target','raster-target',name]=('earlier-'+name).encode()
    baseline=verify_manifest('prepare-terrain')
    assert set(baseline['preserved_sha256'])==fixture.preterrain_target_names()
    fixture.private_json(physical.with_name('raster-terrain-baseline.json'),baseline['preserved_sha256'])
    source=tmp_path/'terrain-source.tif'
    source.write_bytes(LocalMinio.objects['source','raster-source','mosaic-a.tif'])
    for case,operation in zip(fixture.TERRAIN_CASES,(raster_slope,raster_aspect,raster_hillshade)):
        output=tmp_path/(case+'.cog.tif')
        with raster_workspace():
            loaded=raster_load({'schema_version':'addp.workflow.access-plan/v1','source':{
                'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(source)}}})
            result=operation(loaded,'metre')
            result=raster_build_overviews(result,[2],'nearest')
            artifact=raster_save(result,{'schema_version':'addp.workflow.access-plan/v1','target':{
                'kind':'file','format':'tiff','name':output.name,'write_mode':'create',
                'access':{'method':'mounted_path','path':str(output)}}},profile='cog',blocksize=128)
        assert artifact['size_bytes']==output.stat().st_size>0
        LocalMinio.objects['target','raster-target',output.name]=output.read_bytes()
        proof=verify_manifest('verify-'+case)
        assert proof['terrain'][case]['size_bytes']==artifact['size_bytes']
    return physical


def test_dem_hosted_physical_oracle_checks_all_pixels_pyramids_prior_and_sources(terrain_artifacts,tmp_path,monkeypatch):
    evidence=fixture.worker('verify-dem-contour',terrain_artifacts)
    assert evidence['source_unchanged'] and len(evidence['preserved_sha256'])==45
    assert set(evidence['terrain'])==set(fixture.TERRAIN_CASES)
    monkeypatch.syspath_prepend(str(ROOT))
    scene=importlib.import_module('scripts.test.raster-workflow-online')
    with patch.object(scene.subprocess, 'run', return_value=CompletedProcess([], 0, json.dumps(evidence), '')):
        assert scene.physical(ROOT, {}, 'verify-dem-contour') == evidence
    from operators.raster_compute import raster_workspace,raster_load,raster_contour
    source=tmp_path/'contour-source.tif';source.write_bytes(LocalMinio.objects['source','raster-source','mosaic-a.tif'])
    with raster_workspace():
        loaded=raster_load({'schema_version':'addp.workflow.access-plan/v1','source':{
            'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(source)}}})
        result=json.loads(raster_contour(loaded,'metre',levels=list(fixture.TERRAIN_CONTOUR_LEVELS)).to_json())
    assert scene.validate_terrain_contour({'metadata':{'result':{'summary':{'has_result':True},'final_result':result}}})==result


@pytest.mark.parametrize('fault',['pixel','overview','grid','source','prior','unexpected','missing'])
def test_dem_hosted_oracle_rejects_corruption_and_preservation_faults(terrain_artifacts,tmp_path,fault):
    if fault=='source':LocalMinio.objects['source','raster-source','mosaic-a.tif']+=b'changed'
    elif fault=='prior':LocalMinio.objects['target','raster-target','result.cog.tif']+=b'changed'
    elif fault=='unexpected':LocalMinio.objects['target','raster-target','extra.tif']=b'unexpected'
    elif fault=='missing':del LocalMinio.objects['target','raster-target','dem-aspect.cog.tif']
    else:
        src=tmp_path/'correct.tif';src.write_bytes(LocalMinio.objects['target','raster-target','dem-slope.cog.tif'])
        edit=tmp_path/'edit.tif';dataset=gdal.Translate(str(edit),str(src),format='GTiff',creationOptions=['COPY_SRC_OVERVIEWS=YES'])
        if fault=='grid':dataset.SetGeoTransform((1,1,0,256,0,-1))
        elif fault=='pixel':dataset.GetRasterBand(1).WriteRaster(50,50,1,1,struct.pack('<d',-5),buf_type=gdal.GDT_Float64)
        else:dataset.GetRasterBand(1).GetOverview(0).WriteRaster(10,10,1,1,struct.pack('<d',-5),buf_type=gdal.GDT_Float64)
        dataset=None
        cog=tmp_path/'changed.cog.tif';dataset=gdal.Translate(str(cog),str(edit),format='COG',creationOptions=['BLOCKSIZE=128','OVERVIEWS=FORCE_USE_EXISTING']);dataset=None
        LocalMinio.objects['target','raster-target','dem-slope.cog.tif']=cog.read_bytes()
    with pytest.raises(fixture.FixtureError):fixture.worker('verify-dem-contour',terrain_artifacts)


def target(tmp_path, factor=1, cog=True, crs=4326, corrupt=False, nodata=float('nan')):
    size = fixture.SIZE
    path = tmp_path / 'computed.tif'
    dataset = gdal.GetDriverByName('GTiff').Create(str(path), size, size, 1, gdal.GDT_Float64)
    dataset.SetGeoTransform(fixture.TRANSFORM)
    reference = osr.SpatialReference(); reference.ImportFromEPSG(crs)
    dataset.SetProjection(reference.ExportToWkt())
    band = dataset.GetRasterBand(1)
    band.SetNoDataValue(nodata)
    values = [float('nan')] + [float(factor * value) for value in range(2, size * size + 1)]
    if corrupt: values[-1] += 1
    band.WriteRaster(0, 0, size, size, struct.pack(f'<{len(values)}d', *values), buf_type=gdal.GDT_Float64)
    dataset = None
    if cog:
        cog_path = tmp_path / 'cog.tif'
        result = gdal.Translate(str(cog_path), str(path), format='COG', creationOptions=['BLOCKSIZE=128', 'COMPRESS=DEFLATE'])
        result = None
        path = cog_path
    LocalMinio.objects['target', 'raster-target', 'result.cog.tif'] = path.read_bytes()


def spatial_target(tmp_path, overlap, *, wrong_overlap=False, corrupt=False, crs=3857, transform=None):
    from operators.raster_compute import (raster_workspace, raster_load, raster_reproject,
        raster_band_math, raster_clip, raster_mosaic, raster_save)
    source = tmp_path / 'spatial.tif'
    source.write_bytes(LocalMinio.objects['source', 'raster-source', 'spatial.tif'])
    path = tmp_path / f'mosaic-{overlap}.cog.tif'
    with raster_workspace():
        loaded = raster_load({'schema_version': 'addp.workflow.access-plan/v1', 'source': {
            'kind': 'file', 'format': 'tiff', 'access': {'method': 'mounted_path', 'path': str(source)}}})
        projected = raster_reproject(loaded, 'EPSG:3857', [1, 1], 'nearest')
        left = raster_clip(raster_band_math(projected, 'b2-b1'), 'EPSG:3857', bbox=[0, 0, 160, 256])
        right = raster_clip(raster_band_math(projected, 'b2+b1'), 'EPSG:3857', bbox=[96, 0, 256, 256])
        mosaic = raster_mosaic([left, right], 'EPSG:3857', [1, 1],
            ('last' if overlap == 'first' else 'first') if wrong_overlap else overlap)
        raster_save(mosaic, {'schema_version': 'addp.workflow.access-plan/v1', 'target': {
            'kind': 'file', 'format': 'tiff', 'name': path.name, 'write_mode': 'create',
            'access': {'method': 'mounted_path', 'path': str(path)}}}, profile='cog', blocksize=128)
    if corrupt or crs != 3857 or transform is not None:
        edited = tmp_path / 'edited.tif'
        dataset = gdal.Translate(str(edited), str(path), format='GTiff')
        if corrupt:
            dataset.GetRasterBand(1).WriteRaster(159, 128, 1, 1, struct.pack('<d', -1), buf_type=gdal.GDT_Float64)
        if crs != 3857:
            reference = osr.SpatialReference(); reference.ImportFromEPSG(crs)
            dataset.SetProjection(reference.ExportToWkt())
        if transform is not None: dataset.SetGeoTransform(transform)
        dataset = None
        dataset = gdal.Translate(str(path), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
        dataset = None
    LocalMinio.objects['target', 'raster-target', path.name] = path.read_bytes()


def test_real_reproject_clip_mosaic_outputs_pass_independent_all_pixel_oracle(physical, tmp_path):
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first')
    first = fixture.worker('verify-mosaic-first', physical)
    assert_physical_size(first, 'mosaic-first.cog.tif')
    assert (first['valid_pixels'], first['invalid_pixels'], first['overlap']) == (65534, 2, 'first')
    spatial_target(tmp_path, 'last')
    last = fixture.worker('verify-mosaic-last', physical)
    assert_physical_size(last, 'mosaic-last.cog.tif')
    assert last['sha256'] != first['sha256']
    assert last['first_sha256'] == first['sha256']
    assert last['baseline_sha256'] == first['baseline_sha256']


@pytest.mark.parametrize('case_name', fixture.ANALYSIS_CASES)
def test_async_analysis_json_matches_independent_fixture_oracle(physical, tmp_path, monkeypatch, case_name):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    source = tmp_path / 'source.tif'
    original = LocalMinio.objects['source', 'raster-source', 'source.tif']
    source.write_bytes(original)
    definition = scene.analysis_workflow('source-locator', case_name)
    definition['tasks'][0]['params'] = {'access_plan': {'schema_version': 'addp.workflow.access-plan/v1',
        'source': {'kind': 'file', 'format': 'tiff', 'access': {'method': 'mounted_path', 'path': str(source)}}}}
    client = api_server.app.test_client()
    response = client.post('/api/workflow', json={'workflow_def': definition, 'input_data': {}, 'runtime': {
        'tenant_id': 7, 'execution_authorization': {'id': 1, 'effects': ['read']}}})
    assert response.status_code == 202
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        status = client.get('/api/executions/' + response.json['execution_id']).json
        if status['status'] in ('success', 'failed'): break
        time.sleep(.01)
    assert status['status'] == 'success', status
    numeric = json.loads(status['result'])
    # The oracle uses only Python statistics and deterministic pixel formulas.
    scene.validate_analysis({'metadata': {'result': {'summary': {'has_result': True}, 'final_result': numeric}}},
        fixture.analysis_expectations()[case_name])
    assert source.read_bytes() == original


def test_analysis_physical_verification_keeps_all_cog_hashes_and_rejects_extra_objects(physical, tmp_path):
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first')
    first = fixture.worker('verify-mosaic-first', physical)
    assert_physical_size(first, 'mosaic-first.cog.tif')
    spatial_target(tmp_path, 'last')
    last = fixture.worker('verify-mosaic-last', physical)
    assert_physical_size(last, 'mosaic-last.cog.tif')
    result = fixture.worker('verify-analysis', physical)
    assert result['sha256'] == last['baseline_sha256']
    assert result['first_sha256'] == first['sha256']
    assert result['last_sha256'] == last['sha256']
    LocalMinio.objects['target', 'raster-target', 'analysis.json'] = b'{}'
    with pytest.raises(fixture.FixtureError, match='unexpected'): fixture.worker('verify-analysis', physical)


@pytest.mark.parametrize('kwargs', [{'wrong_overlap': True}, {'corrupt': True}, {'crs': 4326},
                                   {'transform': (0, 2, 0, 256, 0, -1)}])
def test_spatial_oracle_rejects_wrong_seam_pixels_crs_and_grid(physical, tmp_path, kwargs):
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first', **kwargs)
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-mosaic-first', physical)


def test_spatial_verification_rejects_changes_to_prior_artifacts_and_source(physical, tmp_path):
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first')
    target(tmp_path, factor=1)
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-mosaic-first', physical)
    target(tmp_path, factor=3)
    source = tmp_path / 'changed.tif'
    source.write_bytes(LocalMinio.objects['source', 'raster-source', 'spatial.tif'])
    dataset = gdal.Open(str(source), gdal.GA_Update)
    dataset.GetRasterBand(1).WriteRaster(127, 127, 1, 1, struct.pack('<d', 1), buf_type=gdal.GDT_Float64)
    dataset = None
    LocalMinio.objects['source', 'raster-source', 'spatial.tif'] = source.read_bytes()
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-mosaic-first', physical)


def test_source_metadata_only_change_and_missing_fingerprint_are_rejected(physical, tmp_path):
    target(tmp_path)
    source = tmp_path / 'metadata-change.tif'
    source.write_bytes(LocalMinio.objects['source', 'raster-source', 'source.tif'])
    dataset = gdal.Open(str(source), gdal.GA_Update)
    dataset.SetMetadataItem('fixture_change', 'metadata only')
    dataset = None
    LocalMinio.objects['source', 'raster-source', 'source.tif'] = source.read_bytes()
    with pytest.raises(fixture.FixtureError, match='source bytes'): fixture.worker('verify-create', physical)
    physical.with_name('raster-source-sha256.json').unlink()
    with pytest.raises(fixture.FixtureError, match='fingerprints are missing'): fixture.worker('verify-create', physical)


def test_independent_fixture_verifies_create_replace_pixels_and_cog(physical, tmp_path):
    target(tmp_path)
    created = fixture.worker('verify-create', physical)
    assert_physical_size(created, 'result.cog.tif')
    assert created['valid_pixels'] == fixture.SIZE ** 2 - 1
    assert created['cog_valid'] and created['source_unchanged']
    target(tmp_path, factor=3)
    replaced = fixture.worker('verify-replace', physical)
    assert_physical_size(replaced, 'result.cog.tif')
    assert replaced['sha256'] != created['sha256']
    assert replaced['factor'] == 3


@pytest.mark.parametrize('kwargs', [{'cog': False}, {'crs': 3857}, {'corrupt': True}, {'nodata': -9999}, {'factor': 3}])
def test_independent_fixture_rejects_incorrect_persisted_bytes(physical, tmp_path, kwargs):
    target(tmp_path, **kwargs)
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-create', physical)


def test_independent_fixture_rejects_source_changes_and_partial_objects(physical, tmp_path):
    target(tmp_path)
    LocalMinio.objects['target', 'raster-target', 'partial.tmp'] = b'partial'
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-create', physical)
    del LocalMinio.objects['target', 'raster-target', 'partial.tmp']
    source_path = tmp_path / 'source.tif'
    source_path.write_bytes(LocalMinio.objects['source', 'raster-source', 'source.tif'])
    source = gdal.Open(str(source_path), gdal.GA_Update)
    source.GetRasterBand(1).SetNoDataValue(-8888)
    source = None
    LocalMinio.objects['source', 'raster-source', 'source.tif'] = source_path.read_bytes()
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-create', physical)


@pytest.mark.parametrize('case_name', fixture.GRID_CASES)
def test_async_grid_outputs_pass_independent_pixel_and_alpha_oracle(physical, tmp_path, monkeypatch, case_name):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    # Reuse the complete persistence protocol rather than testing a second DAG.
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first')
    spatial_target(tmp_path, 'last')
    for prior in fixture.GRID_CASES[:fixture.GRID_CASES.index(case_name)]:
        grid_target(tmp_path, scene, api_server, prior)
    result, output = grid_target(tmp_path, scene, api_server, case_name)
    evidence = fixture.worker('verify-' + case_name, physical)
    assert_physical_size(evidence, case_name+'.cog.tif')
    expected = fixture.grid_expectation(case_name)
    assert evidence['has_overviews'] is (case_name=='clip-polygon')
    assert evidence['valid_pixels'] == expected['valid_pixels']
    assert evidence['invalid_pixels'] == expected['width'] * expected['height'] - expected['valid_pixels']
    assert result['band_count'] == expected['band_count']
    if case_name == 'clip-polygon':
        from operators.raster_compute import raster_workspace, raster_load, raster_statistics, raster_band_math
        with raster_workspace():
            raster = raster_load(source_access_plan(output))
            assert raster_statistics(raster)['valid_count'] == 26623
            assert raster_statistics(raster_band_math(raster, 'b1*2'))['valid_count'] == 26623


def source_access_plan(path):
    return {'schema_version': 'addp.workflow.access-plan/v1', 'source': {
        'kind': 'file', 'format': 'tiff', 'access': {'method': 'mounted_path', 'path': str(path)}}}


def single_source_execution(tmp_path, scene, api_server, case_name):
    source_name = (fixture.NON_COG_SOURCE if case_name == 'validate-cog-invalid' else
                   'build-overviews.cog.tif' if case_name == 'info-overviews' else
                   'to-cog.cog.tif' if case_name == 'validate-cog-valid' else fixture.footprint_source_name(case_name) if case_name in fixture.FOOTPRINT_CASES else fixture.aggregate_config(case_name)['source_name'] if case_name in fixture.AGGREGATE_CASES else 'source.tif')
    role = 'target' if source_name.endswith('.cog.tif') else 'source'
    source = tmp_path / ('utility-source-' + source_name)
    original = LocalMinio.objects[role, 'raster-' + role, source_name]
    source.write_bytes(original)
    if case_name in fixture.FOOTPRINT_CASES:
        definition = scene.footprint_workflow('source-locator', case_name)
    else:
        definition = (scene.outside_workflow if case_name in fixture.OUTSIDE_CASES else scene.aggregate_workflow if case_name in fixture.AGGREGATE_CASES else scene.reclass_workflow if case_name in fixture.RECLASS_CASES else scene.utility_workflow)(
            'source-locator', 2, case_name)
    output = tmp_path / (case_name + '.cog.tif')
    plan = source_access_plan(source)
    if case_name in fixture.UTILITY_CASES + fixture.RECLASS_CASES + fixture.AGGREGATE_CASES + fixture.OUTSIDE_CASES:
        plan['target'] = {'kind': 'file', 'format': 'tiff', 'name': output.name, 'write_mode': 'create',
            'access': {'method': 'mounted_path', 'path': str(output)}}
    if case_name == 'to-cog':
        params = definition['tasks'][0]['params']
        options = {key: params[key] for key in ('blocksize', 'overview_resampling')}
        params.clear()
        params.update(access_plan=plan, options=options)
    else:
        definition['tasks'][0]['params'] = {'access_plan': {key: value for key, value in plan.items() if key != 'target'}}
        if case_name in fixture.UTILITY_CASES + fixture.RECLASS_CASES + fixture.AGGREGATE_CASES + fixture.OUTSIDE_CASES:
            params = definition['tasks'][-1]['params']
            for key in ('target_parent_locator', 'target_name', 'write_mode'): params.pop(key)
            params['access_plan'] = {key: value for key, value in plan.items() if key != 'source'}
    client = api_server.app.test_client()
    response = client.post('/api/workflow', json={'workflow_def': definition, 'input_data': {}, 'runtime': {
        'tenant_id': 7, 'execution_authorization': {'id': 1, 'effects': ['read', 'write'] if case_name in fixture.UTILITY_CASES + fixture.RECLASS_CASES + fixture.AGGREGATE_CASES + fixture.OUTSIDE_CASES else ['read']}}})
    assert response.status_code == 202
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        status = client.get('/api/executions/' + response.json['execution_id']).json
        if status['status'] in ('success', 'failed'): break
        time.sleep(.01)
    assert status['status'] == 'success', status
    assert source.read_bytes() == original
    result = json.loads(status['result'])
    if case_name in fixture.UTILITY_CASES + fixture.RECLASS_CASES + fixture.AGGREGATE_CASES + fixture.OUTSIDE_CASES:
        assert result['size_bytes'] == output.stat().st_size > 0
        LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    return result, output


def grid_target(tmp_path, scene, api_server, case_name):
    multiband = case_name in fixture.MULTIBAND_CASES
    joint = case_name.endswith('-joint')
    source_name = fixture.multiband_source_name(case_name) if multiband else 'spatial.tif'
    source = tmp_path / source_name
    source.write_bytes(LocalMinio.objects['target' if joint else 'source', 'raster-target' if joint else 'raster-source', source_name])
    original = source.read_bytes()
    output = tmp_path / (case_name + '.cog.tif')
    definition = (scene.multiband_workflow if multiband else scene.grid_workflow)('source-locator', 2, case_name)
    definition['tasks'][0]['params'] = {'access_plan': source_access_plan(source)}
    definition['tasks'][-1]['params'] = {'input_raster': {'$ref': 'grid', 'port': 'default'},
        'profile': 'cog', 'blocksize': 128, 'access_plan': {'schema_version': 'addp.workflow.access-plan/v1',
            'target': {'kind': 'file', 'format': 'tiff', 'name': output.name, 'write_mode': 'create',
                       'access': {'method': 'mounted_path', 'path': str(output)}}}}
    client = api_server.app.test_client()
    response = client.post('/api/workflow', json={'workflow_def': definition, 'input_data': {}, 'runtime': {
        'tenant_id': 7, 'execution_authorization': {'id': 1, 'effects': ['read', 'write']}}})
    assert response.status_code == 202
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        status = client.get('/api/executions/' + response.json['execution_id']).json
        if status['status'] in ('success', 'failed'): break
        time.sleep(.01)
    assert status['status'] == 'success', status
    assert source.read_bytes() == original
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    return json.loads(status['result']), output


@pytest.mark.parametrize('fault', ['pixel', 'hole', 'alpha', 'nodata', 'crs', 'grid', 'extra'])
def test_grid_oracle_rejects_corrupt_pixels_masks_georeferencing_and_extra_objects(physical, tmp_path, monkeypatch, fault):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first')
    spatial_target(tmp_path, 'last')
    for case in fixture.GRID_CASES:
        _, output = grid_target(tmp_path, scene, api_server, case)
    edited = tmp_path / 'changed-polygon.tif'
    ds = gdal.Translate(str(edited), str(output), format='GTiff')
    if fault == 'pixel': ds.GetRasterBand(1).WriteRaster(0, 0, 1, 1, struct.pack('<d', -1), buf_type=gdal.GDT_Float64)
    if fault == 'hole': ds.GetRasterBand(1).WriteRaster(40, 140, 1, 1, struct.pack('<d', 1), buf_type=gdal.GDT_Float64)
    if fault == 'alpha': ds.GetRasterBand(2).WriteRaster(40, 140, 1, 1, struct.pack('<d', 255), buf_type=gdal.GDT_Float64)
    if fault == 'nodata': ds.GetRasterBand(1).DeleteNoDataValue()
    if fault == 'crs':
        crs = osr.SpatialReference(); crs.ImportFromEPSG(3857); ds.SetProjection(crs.ExportToWkt())
    if fault == 'grid': ds.SetGeoTransform((0,1,0,192,0,-1))
    ds = None
    ds = gdal.Translate(str(output), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
    ds = None
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    if fault == 'extra': LocalMinio.objects['target', 'raster-target', 'partial.tmp'] = b'partial'
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-clip-polygon', physical)


def multiband_targets(tmp_path, scene, api_server, until='multiband-average-joint'):
    target(tmp_path, factor=3)
    spatial_target(tmp_path, 'first')
    spatial_target(tmp_path, 'last')
    for case in fixture.GRID_CASES:
        grid_target(tmp_path, scene, api_server, case)
    evidence = []
    for case in fixture.MULTIBAND_CASES[:fixture.MULTIBAND_CASES.index(until)+1]:
        _, output = grid_target(tmp_path, scene, api_server, case)
        evidence.append(fixture.worker('verify-' + case, tmp_path / 'fixture.json'))
    return evidence, tmp_path / 'multiband-joint.cog.tif'


def test_async_multiband_save_reload_joint_math_passes_independent_all_pixel_oracle(physical, tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    evidence, output = multiband_targets(tmp_path, scene, api_server)
    assert_physical_size(evidence[0], 'multiband-alpha.cog.tif')
    assert_physical_size(evidence[1], 'multiband-joint.cog.tif')
    assert evidence[0]['band_valid_pixels'] == [16382, 16382]
    assert evidence[0]['partial_alpha_pixels'] == 3
    assert evidence[1]['band_valid_pixels'] == [16381]
    assert evidence[1]['preserved_sha256']['multiband-alpha.cog.tif'] == evidence[0]['sha256']
    from operators.raster_compute import raster_workspace, raster_load, raster_statistics
    with raster_workspace():
        stats = raster_statistics(raster_load(source_access_plan(output)))
        assert (stats['valid_count'], stats['invalid_count'], stats['min']) == (16381, 3, 0.)


@pytest.mark.parametrize('fault', ['first-hole', 'second-hole', 'alpha', 'zero', 'joint-hole', 'nodata', 'extra'])
def test_multiband_oracle_rejects_corrupt_independent_holes_alpha_joint_mask_and_artifacts(physical, tmp_path, monkeypatch, fault):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    _, joint_path = multiband_targets(tmp_path, scene, api_server)
    joint = fault == 'joint-hole'
    output = joint_path if joint else tmp_path / 'multiband-alpha.cog.tif'
    edited = tmp_path / 'corrupt-multiband.tif'
    dataset = gdal.Translate(str(edited), str(output), format='GTiff')
    if fault == 'first-hole': dataset.GetRasterBand(1).WriteRaster(0, 0, 1, 1, struct.pack('<d', 1), buf_type=gdal.GDT_Float64)
    if fault == 'second-hole': dataset.GetRasterBand(2).WriteRaster(1, 0, 1, 1, struct.pack('<d', 1), buf_type=gdal.GDT_Float64)
    if fault == 'alpha': dataset.GetRasterBand(3).WriteRaster(3, 0, 1, 1, struct.pack('<d', 255), buf_type=gdal.GDT_Float64)
    if fault == 'zero': dataset.GetRasterBand(1).WriteRaster(4, 0, 1, 1, struct.pack('<d', float('nan')), buf_type=gdal.GDT_Float64)
    if fault == 'joint-hole': dataset.GetRasterBand(1).WriteRaster(1, 0, 1, 1, struct.pack('<d', 1), buf_type=gdal.GDT_Float64)
    if fault == 'nodata': dataset.GetRasterBand(2).DeleteNoDataValue()
    dataset = None
    dataset = gdal.Translate(str(output), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
    dataset = None
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    if fault == 'extra': LocalMinio.objects['target', 'raster-target', 'partial.tmp'] = b'partial'
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-multiband-average-joint', physical)


def test_async_average_multiband_saved_then_reloaded_math_passes_independent_area_oracle(physical, tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    evidence, _ = multiband_targets(tmp_path, scene, api_server)
    average, joint = evidence[2:]
    assert average['band_valid_pixels'] == [16382, 16382]
    assert average['partial_alpha_pixels'] == 0
    assert joint['band_valid_pixels'] == [16381]
    assert joint['preserved_sha256']['multiband-average.cog.tif'] == average['sha256']
    dataset = gdal.Open(str(tmp_path / 'multiband-average.cog.tif'))
    first = dataset.GetRasterBand(1).ReadRaster(5, 0, 2, 1, buf_type=gdal.GDT_Float64)
    second = dataset.GetRasterBand(2).ReadRaster(5, 0, 2, 1, buf_type=gdal.GDT_Float64)
    assert struct.unpack('<2d', first) == pytest.approx([88., 308/3], rel=1e-10, abs=1e-8)
    assert struct.unpack('<2d', second) == pytest.approx([168., 608/3], rel=1e-10, abs=1e-8)
    dataset = None
    dataset = gdal.Open(str(tmp_path / 'multiband-average-joint.cog.tif'))
    assert struct.unpack('<d', dataset.GetRasterBand(1).ReadRaster(5, 0, 1, 1, buf_type=gdal.GDT_Float64))[0] == pytest.approx(256.)


@pytest.mark.parametrize('fault', ['nearest', 'early-math', 'band-hole', 'transparent', 'alpha', 'zero', 'nodata'])
def test_average_oracle_rejects_wrong_kernel_early_joint_mask_and_saved_band_facts(physical, tmp_path, monkeypatch, fault):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    multiband_targets(tmp_path, scene, api_server)
    joint = fault == 'early-math'
    output = tmp_path / ('multiband-average-joint.cog.tif' if joint else 'multiband-average.cog.tif')
    edited = tmp_path / 'corrupt-average.tif'
    dataset = gdal.Translate(str(edited), str(output), format='GTiff')
    band, column, value = 1, 3, 60.
    if fault == 'early-math': column, value = 5, 258.
    if fault == 'band-hole': band, column, value = 2, 5, 172.
    if fault == 'transparent': column, value = 2, 1e6
    if fault == 'alpha': band, column, value = 3, 3, 128.
    if fault == 'zero': column, value = 4, float('nan')
    if fault == 'nodata': dataset.GetRasterBand(2).DeleteNoDataValue()
    else: dataset.GetRasterBand(band).WriteRaster(column, 0, 1, 1, struct.pack('<d', value), buf_type=gdal.GDT_Float64)
    dataset = None
    dataset = gdal.Translate(str(output), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
    dataset = None
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    with pytest.raises(fixture.FixtureError, match='multiband|NoData'):
        fixture.worker('verify-multiband-average-joint', physical)


def test_async_bilinear_saved_then_reloaded_math_passes_independent_neighbour_oracle(physical, tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    evidence, _ = multiband_targets(tmp_path, scene, api_server, until='multiband-bilinear-joint')
    bilinear, joint = evidence[4:]
    assert bilinear['band_valid_pixels'] == [262104, 262104]
    assert bilinear['partial_alpha_pixels'] == 64
    assert joint['band_valid_pixels'] == [262080]
    assert bilinear['has_overviews'] and joint['has_overviews']
    assert joint['preserved_sha256']['multiband-bilinear.cog.tif'] == bilinear['sha256']
    dataset = gdal.Open(str(tmp_path / 'multiband-bilinear.cog.tif'))
    for band, expected in ((1, 1120/13), (2, 2168/13)):
        actual = struct.unpack('<d', dataset.GetRasterBand(band).ReadRaster(22, 1, 1, 1, buf_type=gdal.GDT_Float64))[0]
        assert actual == pytest.approx(expected, rel=1e-10, abs=1e-8)
    dataset = None
    dataset = gdal.Open(str(tmp_path / 'multiband-bilinear-joint.cog.tif'))
    actual = struct.unpack('<d', dataset.GetRasterBand(1).ReadRaster(22, 1, 1, 1, buf_type=gdal.GDT_Float64))[0]
    assert actual == pytest.approx(3288/13, rel=1e-10, abs=1e-8)


@pytest.mark.parametrize('fault', ['nearest', 'early-math', 'central-hole', 'band-hole', 'transparent', 'alpha', 'zero', 'nodata'])
def test_bilinear_oracle_rejects_wrong_kernel_central_fill_joint_mask_and_saved_facts(physical, tmp_path, monkeypatch, fault):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    multiband_targets(tmp_path, scene, api_server, until='multiband-bilinear-joint')
    output = tmp_path / ('multiband-bilinear-joint.cog.tif' if fault == 'early-math' else 'multiband-bilinear.cog.tif')
    edited = tmp_path / 'corrupt-bilinear.tif'
    dataset = gdal.Translate(str(edited), str(output), format='GTiff')
    band, column, value = 1, 13, 48.
    if fault == 'early-math': column, value = 22, 253.2
    if fault == 'central-hole': column, value = 20, 123.
    if fault == 'band-hole': column, value = 22, 70.
    if fault == 'transparent': column, value = 8, 1e6
    if fault == 'alpha': band, value = 3, 255.
    if fault == 'zero': column, value = 17, float('nan')
    if fault == 'nodata': dataset.GetRasterBand(2).DeleteNoDataValue()
    else: dataset.GetRasterBand(band).WriteRaster(column, 1, 1, 1, struct.pack('<d', value), buf_type=gdal.GDT_Float64)
    dataset = None
    dataset = gdal.Translate(str(output), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
    dataset = None
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    with pytest.raises(fixture.FixtureError, match='multiband|NoData'):
        fixture.worker('verify-multiband-bilinear-joint', physical)


def test_async_fractional_average_saved_reload_passes_independent_area_oracle(physical, tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    evidence, _ = multiband_targets(tmp_path, scene, api_server, until='multiband-average-fractional-joint')
    average, joint = evidence[6:]
    assert average['band_valid_pixels'] == [29239, 29239]
    assert average['partial_alpha_pixels'] == 0
    assert joint['band_valid_pixels'] == [29238]
    assert average['has_overviews'] and joint['has_overviews']
    assert len(joint['preserved_sha256']) == 13
    assert joint['preserved_sha256']['multiband-average-fractional.cog.tif'] == average['sha256']
    dataset = gdal.Open(str(tmp_path / 'multiband-average-fractional.cog.tif'))
    for band, column, expected in ((1, 4, 211179/4064), (1, 5, 19239/1024),
                                  (1, 7, 4370448/50317), (2, 7, 8564056/51341)):
        actual = struct.unpack('<d', dataset.GetRasterBand(band).ReadRaster(column, 0, 1, 1, buf_type=gdal.GDT_Float64))[0]
        assert actual == pytest.approx(expected, rel=1e-10, abs=1e-8)
    dataset = None
    dataset = gdal.Open(str(tmp_path / 'multiband-average-fractional-joint.cog.tif'))
    actual = struct.unpack('<d', dataset.GetRasterBand(1).ReadRaster(7, 0, 1, 1, buf_type=gdal.GDT_Float64))[0]
    assert actual == pytest.approx(4370448/50317+8564056/51341, rel=1e-10, abs=1e-8)


@pytest.mark.parametrize('fault', ['equal-weight', 'early-math', 'band-hole', 'transparent', 'alpha', 'zero-contribution', 'nodata'])
def test_fractional_oracle_rejects_wrong_weights_joint_mask_and_saved_band_facts(physical, tmp_path, monkeypatch, fault):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    multiband_targets(tmp_path, scene, api_server, until='multiband-average-fractional-joint')
    output = tmp_path / ('multiband-average-fractional-joint.cog.tif' if fault == 'early-math' else 'multiband-average-fractional.cog.tif')
    edited = tmp_path / 'corrupt-fractional.tif'
    dataset = gdal.Translate(str(edited), str(output), format='GTiff')
    band, column, value = 1, 4, 54.
    if fault == 'early-math': column, value = 7, 4596762/18061
    if fault == 'band-hole': band, column, value = 2, 2, 22.
    if fault == 'transparent': column, value = 3, 1e6
    if fault == 'alpha': band, column, value = 3, 4, 128.
    if fault == 'zero-contribution': column, value = 5, 3509/64
    if fault == 'nodata': dataset.GetRasterBand(2).DeleteNoDataValue()
    else: dataset.GetRasterBand(band).WriteRaster(column, 0, 1, 1, struct.pack('<d', value), buf_type=gdal.GDT_Float64)
    dataset = None
    dataset = gdal.Translate(str(output), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
    dataset = None
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    with pytest.raises(fixture.FixtureError, match='multiband|NoData'):
        fixture.worker('verify-multiband-average-fractional-joint', physical)


def test_async_finite_average_saved_reload_matches_nan_results_and_independent_area_oracle(physical, tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    evidence, _ = multiband_targets(tmp_path, scene, api_server, until='multiband-average-finite-joint')
    average, joint = evidence[8:]
    assert average['band_nodata'] == -9999. and average['band_nodata_is_nan'] is False
    assert joint['band_nodata'] is None and joint['band_nodata_is_nan'] is True
    assert average['band_valid_pixels'] == [29239, 29239]
    assert joint['band_valid_pixels'] == [29238]
    assert average['partial_alpha_pixels'] == 0
    assert average['has_overviews'] and joint['has_overviews']
    assert len(joint['preserved_sha256']) == 15
    assert joint['preserved_sha256']['multiband-average-finite.cog.tif'] == average['sha256']
    source = gdal.Open(str(tmp_path / 'multiband-average-finite.tif'))
    for band, column in ((1, 0), (2, 2)):
        assert source.GetRasterBand(band).GetNoDataValue() == -9999.
        assert struct.unpack('<d', source.GetRasterBand(band).ReadRaster(column, 0, 1, 1, buf_type=gdal.GDT_Float64))[0] == -9999.
    source = None
    for suffix in ('', '-joint'):
        finite = gdal.Open(str(tmp_path / ('multiband-average-finite'+suffix+'.cog.tif')))
        nan = gdal.Open(str(tmp_path / ('multiband-average-fractional'+suffix+'.cog.tif')))
        for index in range(1, finite.RasterCount+1):
            nodata = finite.GetRasterBand(index).GetNoDataValue()
            assert math.isnan(nodata) if suffix else nodata == -9999.
            count = finite.RasterXSize*finite.RasterYSize
            actual = struct.unpack(f'<{count}d', finite.GetRasterBand(index).ReadRaster(buf_type=gdal.GDT_Float64))
            expected = struct.unpack(f'<{count}d', nan.GetRasterBand(index).ReadRaster(buf_type=gdal.GDT_Float64))
            assert all((math.isnan(a) if suffix else a == -9999.) if math.isnan(b) else a == pytest.approx(b, rel=1e-10, abs=1e-8)
                       for a, b in zip(actual, expected))
        finite = nan = None


@pytest.mark.parametrize('fault', ['source-hole', 'source-nodata'])
def test_finite_source_verifier_checks_pixels_and_declaration_even_with_matching_hash(physical, tmp_path, fault):
    source = tmp_path / 'multiband-average-finite.tif'
    source.write_bytes(LocalMinio.objects['source', 'raster-source', source.name])
    dataset = gdal.Open(str(source), gdal.GA_Update)
    if fault == 'source-hole':
        dataset.GetRasterBand(1).WriteRaster(0, 0, 1, 1, struct.pack('<d', 0.), buf_type=gdal.GDT_Float64)
    else:
        dataset.GetRasterBand(1).SetNoDataValue(float('nan'))
    dataset = None
    LocalMinio.objects['source', 'raster-source', source.name] = source.read_bytes()
    fingerprint_path = physical.with_name('raster-source-sha256.json')
    fingerprints = json.loads(fingerprint_path.read_text())
    fingerprints['source/' + source.name] = hashlib.sha256(source.read_bytes()).hexdigest()
    fingerprint_path.write_text(json.dumps(fingerprints))
    with pytest.raises(fixture.FixtureError, match='source pixels/NoData'):
        fixture.worker('verify-create', physical)


@pytest.mark.parametrize('fault', ['saved-hole', 'saved-nodata', 'joint-mask'])
def test_finite_oracle_rejects_lost_persisted_holes_nodata_and_joint_validity(physical, tmp_path, monkeypatch, fault):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    multiband_targets(tmp_path, scene, api_server, until='multiband-average-finite-joint')
    output = tmp_path / ('multiband-average-finite-joint.cog.tif' if fault == 'joint-mask' else 'multiband-average-finite.cog.tif')
    edited = tmp_path / 'corrupt-finite.tif'
    dataset = gdal.Translate(str(edited), str(output), format='GTiff')
    if fault == 'saved-nodata': dataset.GetRasterBand(2).DeleteNoDataValue()
    else:
        dataset.GetRasterBand(1).WriteRaster(0, 0, 1, 1, struct.pack('<d', 255/32 if fault == 'joint-mask' else 0.), buf_type=gdal.GDT_Float64)
    dataset = None
    dataset = gdal.Translate(str(output), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
    dataset = None
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    with pytest.raises(fixture.FixtureError, match='multiband|NoData'):
        fixture.worker('verify-multiband-average-finite-joint', physical)


@pytest.fixture(scope='module')
def utility_baseline_cache():
    return {}


@pytest.fixture
def utility_artifacts(physical, tmp_path, monkeypatch, utility_baseline_cache):
    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    source_hashes = {key: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items()}
    if not utility_baseline_cache:
        multiband_targets(tmp_path, scene, api_server, fixture.MULTIBAND_CASES[-1])
        utility_baseline_cache.update(sources=source_hashes,
            targets={key: value for key, value in LocalMinio.objects.items() if key[0] == 'target'})
    else:
        # Reuse immutable, already validated baseline bytes only for identical
        # source fingerprints; each test still computes both utility outputs.
        assert source_hashes == utility_baseline_cache['sources']
        LocalMinio.objects.update(utility_baseline_cache['targets'])
    for case in fixture.UTILITY_CASES:
        result, output = single_source_execution(tmp_path, scene, api_server, case)
        evidence = fixture.worker('verify-' + case, physical)
        assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
        assert evidence['band_valid_pixels'] == [65535, 65535]
        assert evidence['overview_sizes'] == ([[128, 128], [64, 64]] if case == 'build-overviews' else [[128, 128]])
    return scene, api_server, physical


def test_async_utility_save_reload_info_and_cog_verdicts_match_physical_oracle(utility_artifacts, tmp_path):
    scene, api_server, physical = utility_artifacts
    before = {key: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items()}
    evidence = fixture.worker('verify-utility-queries', physical)
    for case in fixture.UTILITY_JSON_CASES:
        result, _ = single_source_execution(tmp_path, scene, api_server, case)
        execution = {'metadata': {'result': {'summary': {'has_result': True}, 'final_result': result}}}
        assert scene.validate_utility_json(execution, case, evidence) == result
    assert {key: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items()} == before


@pytest.mark.parametrize('fault', ['base-pixel', 'second-band', 'overview-pixel', 'overview-hole', 'missing-level', 'extra'])
def test_utility_physical_oracle_rejects_pixels_levels_masks_and_partial_artifacts(utility_artifacts, tmp_path, fault):
    _, _, physical = utility_artifacts
    if fault == 'extra':
        LocalMinio.objects['target', 'raster-target', 'partial-upload.tif'] = b'partial'
    else:
        name = 'build-overviews.cog.tif'
        source = tmp_path / 'corrupt-utility-source.tif'
        source.write_bytes(LocalMinio.objects['target', 'raster-target', name])
        edited = tmp_path / 'corrupt-utility.tif'
        ds = gdal.Translate(str(edited), str(source), format='GTiff', creationOptions=['TILED=YES', 'COPY_SRC_OVERVIEWS=YES'])
        if fault == 'missing-level':
            ds.BuildOverviews('NONE', [])
        else:
            band = ds.GetRasterBand(2 if fault in ('second-band', 'overview-pixel', 'overview-hole') else 1)
            if fault.startswith('overview-'): band = band.GetOverview(1)
            position = 0 if fault == 'overview-hole' else 1
            band.WriteRaster(position, position, 1, 1, struct.pack('<d', 123), buf_type=gdal.GDT_Float64)
            band = None
        ds = None
        changed = tmp_path / 'corrupt-utility.cog.tif'
        ds = gdal.Translate(str(changed), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
        ds = None
        LocalMinio.objects['target', 'raster-target', name] = changed.read_bytes()
    with pytest.raises(fixture.FixtureError): fixture.worker('verify-utility-queries', physical)


def multisource_execution(tmp_path, api_server, case_name, definition, bindings):
    sources = []
    for task, (role,name) in zip(definition['tasks'], bindings):
        source = tmp_path / (case_name + '-' + name)
        original = LocalMinio.objects[role, 'raster-' + role, name]
        source.write_bytes(original)
        task['params'] = {'access_plan': source_access_plan(source)}
        sources.append((source, original))
    output = tmp_path / (case_name + '.cog.tif')
    params = definition['tasks'][-1]['params']
    for key in ('target_parent_locator', 'target_name', 'write_mode'):
        params.pop(key)
    params['access_plan'] = {'schema_version': 'addp.workflow.access-plan/v1', 'target': {
        'kind': 'file', 'format': 'tiff', 'name': output.name, 'write_mode': 'create',
        'access': {'method': 'mounted_path', 'path': str(output)}}}
    client = api_server.app.test_client()
    response = client.post('/api/workflow', json={'workflow_def': definition, 'input_data': {}, 'runtime': {
        'tenant_id': 7, 'execution_authorization': {'id': 1, 'effects': ['read', 'write']}}})
    assert response.status_code == 202
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        status = client.get('/api/executions/' + response.json['execution_id']).json
        if status['status'] in ('success', 'failed'):
            break
        time.sleep(.01)
    assert status['status'] == 'success', status
    assert all(source.read_bytes() == original for source, original in sources)
    result = json.loads(status['result'])
    assert result['size_bytes'] == output.stat().st_size > 0
    LocalMinio.objects['target', 'raster-target', output.name] = output.read_bytes()
    return result, output



def foundation_execution(tmp_path, scene, api_server, case_name):
    return multisource_execution(tmp_path, api_server, case_name,
        scene.foundation_workflow('source-locator','reference-locator',2,case_name),
        [('source','spatial.tif'),('target','mosaic-first.cog.tif')])

@pytest.fixture
def foundation_artifacts(utility_artifacts, tmp_path):
    scene, api_server, physical = utility_artifacts
    preserved = {key[2]: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items() if key[0] == 'target'}
    for case in fixture.FOUNDATION_CASES:
        result, output = foundation_execution(tmp_path, scene, api_server, case)
        evidence = fixture.worker('verify-' + case, physical)
        assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
        assert evidence['preserved_sha256'] == preserved
        assert evidence['band_valid_pixels'] == [65534] * result['band_count']
        assert evidence['color_interpretations'] == (['Red', 'Green', 'Blue'] if case == 'multiraster-rgb' else ['Gray'])
        preserved[output.name] = evidence['sha256']
    return physical


def test_async_multiraster_weighted_rgb_match_independent_physical_oracle(foundation_artifacts):
    evidence = fixture.worker('verify-multiraster-rgb', foundation_artifacts)
    assert len(evidence['preserved_sha256']) == 19
    assert evidence['invalid_pixels'] == 2
    assert evidence['overview_sizes'] == [[128, 128]]


@pytest.fixture
def reclass_artifacts(foundation_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    preserved = {key[2]: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items() if key[0] == 'target'}
    for case in fixture.RECLASS_CASES:
        result, output = single_source_execution(tmp_path, scene, api_server, case)
        evidence = fixture.worker('verify-' + case, foundation_artifacts)
        assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
        assert evidence['preserved_sha256'] == preserved
        assert evidence['band_valid_pixels'] == [fixture.reclass_expectation(case)['valid_pixels']]
        preserved[output.name] = evidence['sha256']
    return foundation_artifacts


def test_async_reclassification_default_and_keep_match_physical_oracle(reclass_artifacts):
    evidence = fixture.worker('verify-reclassify-keep', reclass_artifacts)
    assert len(evidence['preserved_sha256']) == 21
    assert evidence['band_valid_pixels'] == [65535]
    assert evidence['overview_sizes'] == [[128, 128]]


@pytest.fixture
def aggregate_artifacts(reclass_artifacts,tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    preserved = {key[2]:hashlib.sha256(value).hexdigest() for key,value in LocalMinio.objects.items() if key[0]=='target'}
    for case in fixture.AGGREGATE_SINGLE_BAND_CASES:
        result,output = single_source_execution(tmp_path,scene,api_server,case)
        evidence = fixture.worker('verify-'+case,reclass_artifacts)
        assert evidence['size_bytes']==result['size_bytes']==output.stat().st_size>0
        assert evidence['preserved_sha256']==preserved
        assert evidence['band_valid_pixels']==[4472] and evidence['invalid_pixels']==0
        assert evidence['overview_sizes']==[[43,26]]
        preserved[output.name]=evidence['sha256']
    return reclass_artifacts


def test_async_aggregation_partial_groups_and_source_nodata_match_physical_oracle(aggregate_artifacts):
    evidence = fixture.worker('verify-aggregate-max',aggregate_artifacts)
    assert len(evidence['preserved_sha256'])==25
    assert evidence['valid_pixels']==4472
    assert list(fixture.aggregate_pixels('aggregate-sum'))[-1]==131072.
    assert list(fixture.aggregate_pixels('aggregate-mean'))[-1]==131072.


@pytest.mark.parametrize('method', ['mean', 'sum', 'min', 'max'])
@pytest.mark.parametrize('source_name,factors', [
    ('multiband.tif', [2, 2]),
    (fixture.ROTATED_SOURCE, [3, 5]),
])
def test_async_multiband_aggregation_preserves_independent_validity_rotation_and_edge_groups(
        physical, tmp_path, monkeypatch, method, source_name, factors):
    """Exercise raw alpha-bearing input through the real async DAG and COG writer."""
    from osgeo_utils.samples.validate_cloud_optimized_geotiff import validate
    import api_server

    monkeypatch.syspath_prepend(str(ROOT))
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    source = tmp_path/source_name
    original = LocalMinio.objects['source', 'raster-source', source_name]
    source.write_bytes(original)
    output = tmp_path/('multiband-aggregate-'+method+'.cog.tif')
    definition = scene.aggregate_workflow('source-locator', 2, 'aggregate-'+method)
    # Keep the source alpha for aggregation itself to evaluate, without band selection.
    definition['tasks'] = [task for task in definition['tasks'] if task['id'] != 'select']
    definition['tasks'][0]['params'] = {'access_plan': source_access_plan(source)}
    aggregate = definition['tasks'][1]
    aggregate['depends_on'] = ['load']
    aggregate['params'].update(input_raster={'$ref': 'load', 'port': 'default'}, factors=factors)
    save = definition['tasks'][-1]['params']
    for key in ('target_parent_locator', 'target_name', 'write_mode'):
        save.pop(key)
    save['access_plan'] = {'schema_version': 'addp.workflow.access-plan/v1', 'target': {
        'kind': 'file', 'format': 'tiff', 'name': output.name, 'write_mode': 'create',
        'access': {'method': 'mounted_path', 'path': str(output)}}}
    client = api_server.app.test_client()
    response = client.post('/api/workflow', json={'workflow_def': definition, 'input_data': {},
        'runtime': {'tenant_id': 7, 'execution_authorization': {'id': 1, 'effects': ['read', 'write']}}})
    assert response.status_code == 202
    deadline = time.monotonic()+10
    while time.monotonic() < deadline:
        status = client.get('/api/executions/'+response.json['execution_id']).json
        if status['status'] in ('success', 'failed'):
            break
        time.sleep(.01)
    assert status['status'] == 'success', status
    artifact = json.loads(status['result'])
    assert type(artifact['size_bytes']) is int and artifact['size_bytes'] == output.stat().st_size > 0
    assert source.read_bytes() == original

    factor_x, factor_y = factors
    width, height = math.ceil(fixture.SIZE/factor_x), math.ceil(fixture.SIZE/factor_y)
    transform = fixture.ROTATED_TRANSFORM if source_name == fixture.ROTATED_SOURCE else fixture.TRANSFORM
    expected_transform = (transform[0], transform[1]*factor_x, transform[2]*factor_y,
                          transform[3], transform[4]*factor_x, transform[5]*factor_y)
    dataset = gdal.Open(str(output))
    assert (dataset.RasterXSize, dataset.RasterYSize, dataset.RasterCount) == (width, height, 2)
    assert dataset.GetGeoTransform() == pytest.approx(expected_transform)
    reference = osr.SpatialReference(); reference.ImportFromEPSG(4326)
    assert osr.SpatialReference(dataset.GetProjection()).IsSame(reference)
    assert dataset.GetMetadataItem('LAYOUT', 'IMAGE_STRUCTURE') == 'COG'
    assert not validate(dataset, full_check=True)[1]
    assert (artifact['width'], artifact['height'], artifact['band_count']) == (width, height, 2)
    assert artifact['transform'] == pytest.approx(expected_transform)
    assert artifact['source_crs'] == 'EPSG:4326'
    for band_index in (1, 2):
        expected = []
        # Scalar fixture formulas are independent of product masks and grouped reduction.
        for row in range(height):
            for column in range(width):
                values = []
                for y in range(row*factor_y, min((row+1)*factor_y, fixture.SIZE)):
                    for x in range(column*factor_x, min((column+1)*factor_x, fixture.SIZE)):
                        cell = (y//2)*(fixture.SIZE//2)+x//2
                        if cell in (band_index-1, 2):
                            continue  # Independent band NoData or shared alpha=0.
                        values.append(0. if cell == 4 else float(band_index*(cell+1)))
                expected.append(None if not values else math.fsum(values)/len(values) if method == 'mean'
                    else math.fsum(values) if method == 'sum' else min(values) if method == 'min' else max(values))
        band = dataset.GetRasterBand(band_index)
        assert band.DataType == gdal.GDT_Float64 and math.isnan(band.GetNoDataValue())
        assert band.GetColorInterpretation() != gdal.GCI_AlphaBand
        assert band.GetOverviewCount() == 1
        assert artifact['bands'][band_index-1]['overviews'] == [[width//2, height//2]]
        for level, sampled in ((1, band), (2, band.GetOverview(0))):
            sample_width, sample_height = width//level, height//level
            assert (sampled.XSize, sampled.YSize) == (sample_width, sample_height)
            # These even grids use the existing fixture's origin-anchored nearest oracle.
            wanted = [expected[row*level*width+column*level]
                for row in range(sample_height) for column in range(sample_width)] if level > 1 else expected
            actual = struct.unpack(f'<{len(wanted)}d', sampled.ReadRaster(buf_type=gdal.GDT_Float64))
            assert all(math.isnan(value) if target is None else math.isclose(value, target, rel_tol=1e-12, abs_tol=1e-9)
                       for value, target in zip(actual, wanted)), 'aggregation pixels differ from scalar oracle'
            assert sampled.GetMaskBand().ReadRaster(buf_type=gdal.GDT_Byte) == bytes(
                0 if value is None else 255 for value in wanted)
        if factors == [2, 2]:
            assert sum(value is None for value in expected) == 2
            assert expected[band_index-1] is None and expected[2] is None
            assert expected[4] == 0.  # Valid zero is retained, partial alpha does not scale values.
            assert expected[2-band_index] == 2.*(4 if method == 'sum' else 1)
    dataset = None


@pytest.mark.parametrize('fault', ['joint-mask', 'ignore-alpha', 'scale-partial-alpha', 'drop-zero'])
def test_async_multiband_aggregation_oracle_rejects_validity_regressions(physical, tmp_path, monkeypatch, fault):
    import numpy as np
    from operators import raster_compute

    original_blocks = raster_compute._blocks

    def corrupted_blocks(dataset, indices, *, window=None, native=False):
        requested = [1, 2] if fault == 'joint-mask' else indices
        for x, y, arrays, masks in original_blocks(dataset, requested, window=window, native=native):
            if fault == 'joint-mask':
                shared = masks[0] & masks[1]
                arrays, masks = [arrays[index-1] for index in indices], [shared for _ in indices]
            elif fault == 'ignore-alpha':
                masks = [np.isfinite(values) for values in arrays]
            elif fault == 'drop-zero':
                masks = [mask & (values != 0) for values, mask in zip(arrays, masks)]
            else:
                height, width = arrays[0].shape
                alpha = np.frombuffer(dataset.GetRasterBand(3).ReadRaster(x, y, width, height,
                    buf_type=gdal.GDT_Float64), dtype=np.float64).reshape(height, width)
                arrays = [values*(alpha/255.) for values in arrays]
            yield x, y, arrays, masks

    monkeypatch.setattr(raster_compute, '_blocks', corrupted_blocks)
    with pytest.raises(AssertionError, match='aggregation pixels differ from scalar oracle'):
        test_async_multiband_aggregation_preserves_independent_validity_rotation_and_edge_groups(
            physical, tmp_path, monkeypatch, 'mean', 'multiband.tif', [2, 2])


def test_aggregation_physical_oracle_rejects_pixels_edge_validity_and_preservation_faults(aggregate_artifacts,tmp_path):
    baseline = dict(LocalMinio.objects)
    try:
        for fault in ['interior','edge','nodata-average','overview','mask','prior','extra','source']:
            LocalMinio.objects.clear()
            LocalMinio.objects.update(baseline)
            if fault=='extra':
                LocalMinio.objects['target','raster-target','partial.tif']=b'partial'
            elif fault in ('source','prior'):
                key = ('source','raster-source','source.tif') if fault=='source' else ('target','raster-target','reclassify-keep.cog.tif')
                LocalMinio.objects[key]+=b'changed'
            else:
                name = 'aggregate-mean.cog.tif'
                original = tmp_path/'aggregate-original.tif'
                original.write_bytes(LocalMinio.objects['target','raster-target',name])
                edited = tmp_path/'aggregate-corrupt.tif'
                dataset = gdal.Translate(str(edited),str(original),format='GTiff')
                band = dataset.GetRasterBand(1)
                x,y = (85,51) if fault=='edge' else (0,0) if fault=='nodata-average' else (1,1)
                if fault=='mask':
                    with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):
                        dataset.CreateMaskBand(gdal.GMF_PER_DATASET)
                    mask = bytearray([255]*4472)
                    mask[87]=0
                    band.GetMaskBand().WriteRaster(0,0,86,52,bytes(mask),buf_type=gdal.GDT_Byte)
                elif fault!='overview':
                    value = next(fixture.aggregate_pixels('aggregate-mean'))*14/15 if fault=='nodata-average' else 123.
                    band.WriteRaster(x,y,1,1,struct.pack('<d',value),buf_type=gdal.GDT_Float64)
                dataset.BuildOverviews('NEAREST',[2])
                if fault=='overview':
                    band.GetOverview(0).WriteRaster(1,0,1,1,struct.pack('<d',123.),buf_type=gdal.GDT_Float64)
                band = dataset = None
                output = gdal.Translate(str(original),str(edited),format='COG',creationOptions=['BLOCKSIZE=128'])
                output = None
                LocalMinio.objects['target','raster-target',name]=original.read_bytes()
            if fault=='prior':
                evidence=fixture.worker('verify-aggregate-max',aggregate_artifacts)
                assert evidence['preserved_sha256']['reclassify-keep.cog.tif'] != hashlib.sha256(
                    baseline['target','raster-target','reclassify-keep.cog.tif']).hexdigest()
            else:
                try:
                    fixture.worker('verify-aggregate-max',aggregate_artifacts)
                except fixture.FixtureError:
                    pass
                else:
                    pytest.fail('Physical oracle accepted corruption: '+fault)

    finally:
        LocalMinio.objects.clear()
        LocalMinio.objects.update(baseline)


def test_min_max_public_dag_artifacts_reject_method_group_edge_nodata_and_overview_mutation(aggregate_artifacts, tmp_path):
    baseline = dict(LocalMinio.objects)
    for method in ('min','max'):
        name = 'aggregate-'+method+'.cog.tif'
        for fault in ('wrong-method','interior','edge','nodata','overview'):
            try:
                LocalMinio.objects.clear(); LocalMinio.objects.update(baseline)
                target_key = ('target','raster-target',name)
                if fault == 'wrong-method':
                    opposite = 'aggregate-'+('max' if method == 'min' else 'min')+'.cog.tif'
                    LocalMinio.objects[target_key] = baseline['target','raster-target',opposite]
                else:
                    original, edited = tmp_path/'original.tif', tmp_path/'edited.tif'
                    original.write_bytes(baseline[target_key])
                    dataset = gdal.Translate(str(edited),str(original),format='GTiff')
                    band = dataset.GetRasterBand(1)
                    x,y = (85,51) if fault == 'edge' else (0,0) if fault == 'nodata' else (1,1)
                    if fault != 'overview': band.WriteRaster(x,y,1,1,struct.pack('<d',-9999. if fault == 'nodata' else 123.),buf_type=gdal.GDT_Float64)
                    dataset.BuildOverviews('NEAREST',[2])
                    if fault == 'overview': band.GetOverview(0).WriteRaster(1,0,1,1,struct.pack('<d',123.),buf_type=gdal.GDT_Float64)
                    band = dataset = None
                    output = gdal.Translate(str(original),str(edited),format='COG',creationOptions=['BLOCKSIZE=128']); output = None
                    LocalMinio.objects[target_key] = original.read_bytes()
                with pytest.raises(fixture.FixtureError): fixture.worker('verify-aggregate-max',aggregate_artifacts)
            finally:
                LocalMinio.objects.clear(); LocalMinio.objects.update(baseline)


@pytest.mark.parametrize('fault', ['gap', 'zero-class', 'source-nodata', 'kept-value', 'overview', 'nodata', 'extra', 'source'])
def test_reclassification_physical_oracle_rejects_gap_class_validity_and_preservation_faults(reclass_artifacts, tmp_path, fault):
    if fault == 'extra':
        LocalMinio.objects['target', 'raster-target', 'partial.tif'] = b'partial'
    elif fault == 'source':
        key = ('source', 'raster-source', 'source.tif')
        LocalMinio.objects[key] += b'changed'
    else:
        name = ('reclassify-keep' if fault in ('kept-value', 'source-nodata') else 'reclassify-nodata') + '.cog.tif'
        source = tmp_path / 'reclass-corrupt-source.tif'
        source.write_bytes(LocalMinio.objects['target', 'raster-target', name])
        edited = tmp_path / 'reclass-corrupt.tif'
        dataset = gdal.Translate(str(edited), str(source), format='GTiff')
        band = dataset.GetRasterBand(1)
        if fault == 'nodata':
            band.DeleteNoDataValue()
        elif fault == 'overview':
            dataset.BuildOverviews('NEAREST', [2])
            band.GetOverview(0).WriteRaster(1, 0, 1, 1, struct.pack('<d', 123.), buf_type=gdal.GDT_Float64)
        else:
            position = 1 if fault == 'zero-class' else 0 if fault == 'source-nodata' else 511
            band.WriteRaster(position % 256, position // 256, 1, 1, struct.pack('<d', 123.), buf_type=gdal.GDT_Float64)
        band = None
        dataset = None
        dataset = gdal.Translate(str(source), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
        dataset = None
        LocalMinio.objects['target', 'raster-target', name] = source.read_bytes()
    with pytest.raises(fixture.FixtureError):
        fixture.worker('verify-reclassify-keep', reclass_artifacts)


@pytest.mark.parametrize('fault', ['weighted-pixel', 'rgb-green', 'rgb-hole', 'rgb-colour', 'overview', 'nodata', 'grid', 'extra', 'source'])
def test_multiraster_physical_oracle_rejects_value_colour_mask_grid_and_source_faults(foundation_artifacts, tmp_path, fault):
    if fault == 'extra':
        LocalMinio.objects['target', 'raster-target', 'partial.tif'] = b'partial'
    elif fault == 'source':
        key = ('source', 'raster-source', 'spatial.tif')
        LocalMinio.objects[key] = LocalMinio.objects[key] + b'changed'
    else:
        name = 'multiraster-weighted.cog.tif' if fault == 'weighted-pixel' else 'multiraster-rgb.cog.tif'
        source = tmp_path / 'multiraster-corrupt-source.tif'
        source.write_bytes(LocalMinio.objects['target', 'raster-target', name])
        edited = tmp_path / 'multiraster-corrupt.tif'
        ds = gdal.Translate(str(edited), str(source), format='GTiff', creationOptions=['TILED=YES', 'COPY_SRC_OVERVIEWS=YES'])
        if fault == 'rgb-colour':
            ds.GetRasterBand(1).SetColorInterpretation(gdal.GCI_BlueBand)
            ds.GetRasterBand(3).SetColorInterpretation(gdal.GCI_RedBand)
        elif fault == 'nodata':
            ds.GetRasterBand(2).DeleteNoDataValue()
        elif fault == 'grid':
            transform = list(ds.GetGeoTransform())
            transform[0] += 1
            ds.SetGeoTransform(transform)
        else:
            band = ds.GetRasterBand(2 if fault in ('rgb-green', 'rgb-hole', 'overview') else 1)
            if fault == 'overview': band = band.GetOverview(0)
            position = 0 if fault == 'rgb-hole' else 1
            band.WriteRaster(position, position, 1, 1, struct.pack('<d', 123), buf_type=gdal.GDT_Float64)
            band = None
        ds = None
        changed = tmp_path / 'multiraster-corrupt.cog.tif'
        ds = gdal.Translate(str(changed), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
        ds = None
        LocalMinio.objects['target', 'raster-target', name] = changed.read_bytes()
    with pytest.raises(fixture.FixtureError):
        fixture.worker('verify-multiraster-rgb', foundation_artifacts)


class ManagerLocalMinio(LocalMinio):
    def stat_object(self, bucket, name):
        from minio.error import S3Error
        key = (self.endpoint, bucket, name)
        if key not in self.objects:
            raise S3Error('NoSuchKey', 'missing', name, '', '', None)
        return type('Stat', (), {'size': len(self.objects[key])})

    def list_objects(self, bucket, prefix='', **kwargs):
        return [value for value in super().list_objects(bucket, **kwargs) if value.object_name.startswith(prefix)]


@pytest.fixture
def manager_physical(tmp_path):
    config = tmp_path / 'manager-raster-fixture.json'
    config.write_text(json.dumps({
        'source': {'endpoint': 'source', 'bucket': 'business', 'object': 'raster/source.tif', 'access_key': 'test', 'secret_key': 'test'},
        'infra': {'endpoint': 'infra', 'access_key': 'test', 'secret_key': 'test'},
    }))
    LocalMinio.objects = {}
    with patch('minio.Minio', ManagerLocalMinio):
        seeded = fixture.manager_worker('seed', config)
        fixture.private_json(tmp_path / 'manager-raster-source.json', seeded)
        yield config


def manager_target(config, *, cog=True, corrupt=None):
    source = config.parent / 'source.tif'
    source.write_bytes(LocalMinio.objects['source', 'business', 'raster/source.tif'])
    dataset = gdal.Open(str(source), gdal.GA_Update)
    if corrupt == 'pixels':
        band = dataset.GetRasterBand(2)
        band.WriteRaster(255, 255, 1, 1, struct.pack('<d', -2.), buf_type=gdal.GDT_Float64)
        band = None
    elif corrupt == 'nodata':
        dataset.GetRasterBand(1).SetNoDataValue(-1.)
    elif corrupt == 'grid':
        dataset.SetGeoTransform((109, .01, 0, 20.32, 0, -.01))
    elif corrupt == 'crs':
        crs = osr.SpatialReference(); crs.ImportFromEPSG(3857)
        dataset.SetProjection(crs.ExportToWkt())
    dataset = None
    output = config.parent / 'result.tif'
    result = gdal.Translate(str(output), str(source), format='COG' if cog else 'GTiff',
                            creationOptions=['BLOCKSIZE=128', 'COMPRESS=DEFLATE'] if cog else [])
    result = None
    raw = output.read_bytes()
    fingerprint = 'e' * 64
    key = f'tenant_42/cog/{fingerprint}/source.cog.tif'
    LocalMinio.objects['infra', 'manager', key] = raw
    request = {'tenant_id': 42, 'fingerprint': fingerprint,
               'locator': f'addp-infra://object/manager/{key}?type=object',
               'size_bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}
    fixture.private_json(config.parent / 'manager-raster-request.json', request)
    return request, key


def test_manager_cog_physical_bytes_and_delete(manager_physical):
    request, key = manager_target(manager_physical)
    evidence = fixture.manager_worker('verify', manager_physical)
    assert evidence == {'cog_valid': True, 'source_unchanged': True, 'pixels_verified': 131072,
                        'size_bytes': request['size_bytes'], 'sha256': request['sha256']}
    with pytest.raises(fixture.FixtureError, match='still exists physically'):
        fixture.manager_worker('deleted', manager_physical)
    del LocalMinio.objects['infra', 'manager', key]
    assert fixture.manager_worker('deleted', manager_physical) == {
        'object_deleted': True, 'source_unchanged': True, 'residual_objects': 0}


@pytest.mark.parametrize('corrupt', ['pixels', 'nodata', 'grid', 'crs'])
def test_manager_cog_rejects_corrupted_raster(manager_physical, corrupt):
    manager_target(manager_physical, corrupt=corrupt)
    with pytest.raises(fixture.FixtureError, match='changed'):
        fixture.manager_worker('verify', manager_physical)


@pytest.mark.parametrize('field', ['size_bytes', 'sha256', 'locator'])
def test_manager_cog_rejects_size_hash_or_foreign_locator(manager_physical, field):
    request, _ = manager_target(manager_physical)
    request[field] = request[field] + 1 if field == 'size_bytes' else 'foreign'
    (manager_physical.parent / 'manager-raster-request.json').unlink()
    fixture.private_json(manager_physical.parent / 'manager-raster-request.json', request)
    with pytest.raises(fixture.FixtureError):
        fixture.manager_worker('verify', manager_physical)


@pytest.mark.parametrize(('original', 'replacement'), [
    ('://object/', '://minio/'),
    ('/manager/', '/standard/'),
    ('tenant_42/', 'tenant_43/'),
    ('e' * 64, 'f' * 64),
])
def test_manager_cog_rejects_engine_specific_or_foreign_reference(manager_physical, original, replacement):
    request, _ = manager_target(manager_physical)
    request['locator'] = request['locator'].replace(original, replacement, 1)
    path = manager_physical.parent / 'manager-raster-request.json'
    path.unlink()
    fixture.private_json(path, request)
    with pytest.raises(fixture.FixtureError, match='output is not owned by this run'):
        fixture.manager_worker('verify', manager_physical)


def test_manager_cog_rejects_source_modification(manager_physical):
    manager_target(manager_physical)
    LocalMinio.objects['source', 'business', 'raster/source.tif'] += b'changed'
    with pytest.raises(fixture.FixtureError, match='source changed'):
        fixture.manager_worker('verify', manager_physical)
    with pytest.raises(fixture.FixtureError, match='source changed'):
        fixture.manager_worker('deleted', manager_physical)


def test_manager_cog_rejects_non_cog_layout(manager_physical):
    manager_target(manager_physical, cog=False)
    with pytest.raises(fixture.FixtureError, match='not a valid COG'):
        fixture.manager_worker('verify', manager_physical)


def test_manager_grd_full_numeric_sources_and_no_generated_route(manager_physical):
    report=fixture.manager_worker('grd-source',manager_physical)
    assert report['source_unchanged']
    assert [s['case'] for s in report['grd_sources']]==['v1','v2','surfer6','surfer6-ascii']
    for facts in report['grd_sources']:
        assert facts['pixels_verified']==15 and facts['valid_pixels']==14
        assert facts['dtype']==('Float32' if facts['case']=='surfer6' else 'Float64') and facts['grid_verified'] and facts['crs_absent']
    fixture.private_json(manager_physical.parent/'manager-raster-request.json',{'source_format':'grd','source_case':'v1'})
    with pytest.raises(fixture.FixtureError,match='read-only'):
        fixture.manager_worker('verify',manager_physical)


@pytest.mark.parametrize('case',['v1','v2','surfer6','surfer6-ascii'])
def test_manager_grd_rejects_changed_source_even_with_rewritten_hash(manager_physical,case):
    import struct
    key=('source','business','raster/grd-'+case+'.grd')
    raw=bytearray(LocalMinio.objects[key])
    if case=='surfer6-ascii':raw=raw.replace(b'-12 ',b'-11 ',1)
    else:struct.pack_into('<f' if case=='surfer6' else '<d',raw,56 if case=='surfer6' else 100,99.)
    LocalMinio.objects[key]=bytes(raw)
    path=manager_physical.parent/'manager-raster-source.json'
    receipt=json.loads(path.read_text())
    for facts in receipt['grd_sources']:
        if facts['case']==case:facts['sha256']=hashlib.sha256(raw).hexdigest()
    path.write_text(json.dumps(receipt))
    with pytest.raises(fixture.FixtureError,match='complete numeric fixture'):
        fixture.manager_worker('grd-source',manager_physical)


def manager_img_target(config, case, corrupt=None, source_format='img'):
    extension = 'img' if source_format == 'img' else 'jp2'
    source = config.parent / f'{case}.{extension}'
    source.write_bytes(LocalMinio.objects['source', 'business', f'raster/{source_format}-{case}.{extension}'])
    output = config.parent / f'{case}.cog.tif'
    dataset = gdal.Open(str(source))
    working = config.parent / f'{case}-working.tif'
    intermediate = gdal.Translate(str(working), dataset, format='GTiff')
    dataset = None
    if corrupt == 'pixels': intermediate.GetRasterBand(2).WriteRaster(255, 255, 1, 1, bytes([17]))
    if corrupt == 'nodata': intermediate.GetRasterBand(1).SetNoDataValue(1)
    if corrupt == 'grid': intermediate.SetGeoTransform((109., 1., 0., 20., 0., -1.))
    if corrupt == 'crs':
        crs = osr.SpatialReference();crs.ImportFromEPSG(3857);intermediate.SetSpatialRef(crs)
    target = gdal.Translate(str(output), intermediate, format='GTiff' if corrupt == 'layout' else 'COG',
                            outputType=gdal.GDT_UInt16 if corrupt == 'dtype' else gdal.GDT_Byte,
                            creationOptions=[] if corrupt == 'layout' else ['BLOCKSIZE=128', 'COMPRESS=DEFLATE'])
    target = intermediate = None
    raw = output.read_bytes();fingerprint = ('a' if case == 'wgs84' else 'b') * 64
    key = f'tenant_42/cog/{fingerprint}/{case}.cog.tif'
    LocalMinio.objects['infra', 'manager', key] = raw
    request = {'source_format': source_format, 'source_case': case, 'tenant_id': 42, 'fingerprint': fingerprint,
               'locator': f'addp-infra://object/manager/{key}?type=object', 'size_bytes': len(raw),
               'sha256': hashlib.sha256(raw).hexdigest()}
    fixture.private_json(config.parent / 'manager-raster-request.json', request)
    return request, key


@pytest.mark.parametrize('case', ['wgs84', 'utm50n'])
@pytest.mark.parametrize('source_format',['img','jpeg2000'])
def test_manager_img_real_hfa_cog_full_pixels_and_delete(manager_physical, case, source_format):
    seed = fixture.manager_worker(source_format+'-source', manager_physical)
    assert seed['source_unchanged']
    assert [s['case'] for s in seed[source_format+'_sources']] == (['wgs84','utm50n','unlocated'] if source_format=='img' else ['wgs84','utm50n','unlocated','codestream'])
    request, key = manager_img_target(manager_physical, case, source_format=source_format)
    evidence = fixture.manager_worker('verify', manager_physical)
    assert evidence == {'cog_valid': True, 'source_unchanged': True, 'pixels_verified': 196608,
                        'size_bytes': request['size_bytes'], 'sha256': request['sha256'], 'source_case': case}
    with pytest.raises(fixture.FixtureError, match='still exists physically'):
        fixture.manager_worker('deleted', manager_physical)
    del LocalMinio.objects['infra', 'manager', key]
    assert fixture.manager_worker('deleted', manager_physical) == {'object_deleted': True, 'source_unchanged': True, 'residual_objects': 0}


@pytest.mark.parametrize('case', ['wgs84', 'utm50n'])
@pytest.mark.parametrize('corrupt', ['pixels', 'nodata', 'grid', 'crs', 'layout', 'dtype'])
@pytest.mark.parametrize('source_format',['img','jpeg2000'])
def test_manager_img_oracle_rejects_corrupted_cog(manager_physical, case, corrupt, source_format):
    manager_img_target(manager_physical, case, corrupt, source_format)
    with pytest.raises(fixture.FixtureError): fixture.manager_worker('verify', manager_physical)


def test_manager_img_rejects_source_changes_and_unknown_case(manager_physical):
    request, _ = manager_img_target(manager_physical, 'wgs84')
    request['source_case'] = 'unlocated'
    (manager_physical.parent / 'manager-raster-request.json').unlink()
    fixture.private_json(manager_physical.parent / 'manager-raster-request.json', request)
    with pytest.raises(fixture.FixtureError, match='located source case'):
        fixture.manager_worker('verify', manager_physical)
    LocalMinio.objects['source', 'business', 'raster/img-unlocated.img'] += b'changed'
    for action in ('img-source', 'verify', 'deleted'):
        with pytest.raises(fixture.FixtureError, match='source changed'):
            fixture.manager_worker(action, manager_physical)


@pytest.fixture
def multiband_aggregate_artifacts(aggregate_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    preserved = {key[2]: hashlib.sha256(value).hexdigest()
        for key, value in LocalMinio.objects.items() if key[0] == 'target'}
    for case in fixture.AGGREGATE_MULTIBAND_CASES:
        result, output = single_source_execution(tmp_path, scene, api_server, case)
        evidence = fixture.worker('verify-'+case, aggregate_artifacts)
        assert_physical_size(evidence, output.name)
        assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
        assert evidence['preserved_sha256'] == preserved
        assert evidence['band_valid_pixels'] == fixture.aggregate_expectation(case)['band_valid_pixels']
        assert evidence['color_interpretations'] == ['Gray', 'Undefined']
        preserved[output.name] = evidence['sha256']
    return aggregate_artifacts


def test_hosted_multiband_aggregation_dags_pass_full_pixel_mask_and_cog_oracle(multiband_aggregate_artifacts):
    evidence = fixture.worker('verify-aggregate-rotated-sum', multiband_aggregate_artifacts)
    assert len(evidence['preserved_sha256']) == 27
    assert evidence['band_valid_pixels'] == [4472, 4472]
    assert evidence['overview_sizes'] == [[43, 26]]


@pytest.mark.parametrize('case_name', fixture.AGGREGATE_MULTIBAND_CASES)
@pytest.mark.parametrize('fault', ['second-band-pixel', 'independent-mask', 'alpha-band', 'overview', 'rotation'])
def test_hosted_multiband_aggregation_physical_oracle_rejects_persisted_corruption(
        multiband_aggregate_artifacts, tmp_path, case_name, fault):
    baseline = dict(LocalMinio.objects)
    name = case_name+'.cog.tif'
    original = tmp_path/'aggregate-original.tif'
    original.write_bytes(baseline['target', 'raster-target', name])
    edited_path = tmp_path/'aggregate-edited.tif'
    edited = gdal.Translate(str(edited_path), str(original), format='GTiff', creationOptions=['TILED=YES'])
    if fault == 'second-band-pixel':
        edited.GetRasterBand(2).WriteRaster(0, 0, 1, 1, struct.pack('<d', -12345.), buf_type=gdal.GDT_Float64)
    if fault == 'independent-mask':
        edited.GetRasterBand(2).WriteRaster(0, 0, 1, 1, struct.pack('<d', float('nan')), buf_type=gdal.GDT_Float64)
    if fault == 'alpha-band':
        edited.GetRasterBand(2).SetColorInterpretation(gdal.GCI_AlphaBand)
    if fault == 'rotation':
        transform = list(edited.GetGeoTransform()); transform[2] += .01
        edited.SetGeoTransform(transform)
    edited.BuildOverviews('NEAREST', [2])
    if fault == 'overview':
        edited.GetRasterBand(2).GetOverview(0).WriteRaster(0, 0, 1, 1,
            struct.pack('<d', -12345.), buf_type=gdal.GDT_Float64)
    edited = None
    changed_path = tmp_path/'aggregate-changed.cog.tif'
    changed = gdal.Translate(str(changed_path), str(edited_path), format='COG',
        creationOptions=['BLOCKSIZE=128', 'OVERVIEWS=FORCE_USE_EXISTING'])
    changed = None
    LocalMinio.objects['target', 'raster-target', name] = changed_path.read_bytes()
    try:
        with pytest.raises(fixture.FixtureError):
            fixture.worker('verify-aggregate-rotated-sum', multiband_aggregate_artifacts)
    finally:
        LocalMinio.objects = baseline


@pytest.fixture
def outside_artifacts(multiband_aggregate_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    preserved = {key[2]: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items() if key[0] == 'target'}
    result, output = single_source_execution(tmp_path, scene, api_server, 'clip-outside')
    evidence = fixture.worker('verify-clip-outside', multiband_aggregate_artifacts)
    assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
    assert evidence['preserved_sha256'] == preserved and len(preserved) == 28
    assert evidence['band_valid_pixels'] == [53247, 53247]
    assert evidence['invalid_pixels'] == 12289
    assert evidence['color_interpretations'] == ['Gray', 'Undefined', 'Alpha']
    assert evidence['overview_sizes'] == [[128, 128]]
    assert result['width'] == result['height'] == 256 and result['band_count'] == 3
    assert result['transform'] == list(fixture.TRANSFORM)
    assert len([key for key in LocalMinio.objects if key[0] == 'target']) == 29
    return multiband_aggregate_artifacts


def test_async_outside_clipping_hole_alpha_full_grid_match_physical_oracle(outside_artifacts):
    evidence = fixture.worker('verify-clip-outside', outside_artifacts)
    assert evidence['valid_pixels'] == 53247
    pixels = list(fixture.outside_pixels('clip-outside'))
    assert pixels[0] is None
    assert pixels[80 * 256 + 80] is None
    assert pixels[120 * 256 + 120] == 120 * 256 + 121
    assert pixels[20 * 256 + 20] == 20 * 256 + 21


def test_outside_physical_oracle_rejects_hole_coverage_alpha_masks_and_preservation(outside_artifacts, tmp_path):
    baseline = dict(LocalMinio.objects)
    try:
        for fault in ('inside', 'hole', 'source-nodata', 'alpha', 'band-two', 'overview', 'mask', 'grid', 'prior', 'extra', 'source'):
            LocalMinio.objects.clear()
            LocalMinio.objects.update(baseline)
            name = 'clip-outside.cog.tif'
            if fault == 'extra':
                LocalMinio.objects['target', 'raster-target', 'partial.tif'] = b'partial'
            elif fault in ('source', 'prior'):
                key = ('source', 'raster-source', 'source.tif') if fault == 'source' else ('target', 'raster-target', 'aggregate-sum.cog.tif')
                LocalMinio.objects[key] += b'changed'
            else:
                original = tmp_path / 'outside-original.tif'
                original.write_bytes(baseline['target', 'raster-target', name])
                edited = tmp_path / 'outside-corrupt.tif'
                dataset = gdal.Translate(str(edited), str(original), format='GTiff')
                band = dataset.GetRasterBand(3 if fault == 'alpha' else 2 if fault == 'band-two' else 1)
                x, y = (80, 80) if fault == 'inside' else (120, 120) if fault == 'hole' else (0, 0) if fault == 'source-nodata' else (20, 20)
                if fault == 'mask':
                    with gdal.config_option('GDAL_TIFF_INTERNAL_MASK', 'YES'):
                        dataset.CreateMaskBand(gdal.GMF_PER_DATASET)
                    mask = bytearray([255] * (256 * 256))
                    mask[20 * 256 + 20] = 0
                    band.GetMaskBand().WriteRaster(0, 0, 256, 256, bytes(mask), buf_type=gdal.GDT_Byte)
                elif fault == 'grid':
                    dataset.SetGeoTransform((110, .02, 0, 20.32, 0, -.01))
                elif fault != 'overview':
                    value = float('nan') if fault == 'hole' else 0. if fault == 'alpha' else 123.
                    band.WriteRaster(x, y, 1, 1, struct.pack('<d', value), buf_type=gdal.GDT_Float64)
                dataset.BuildOverviews('NEAREST', [2])
                if fault == 'overview':
                    band.GetOverview(0).WriteRaster(10, 10, 1, 1, struct.pack('<d', 123.), buf_type=gdal.GDT_Float64)
                band = dataset = None
                output = gdal.Translate(str(original), str(edited), format='COG', creationOptions=['BLOCKSIZE=128'])
                output = None
                LocalMinio.objects['target', 'raster-target', name] = original.read_bytes()
            if fault == 'prior':
                evidence = fixture.worker('verify-clip-outside', outside_artifacts)
                assert evidence['preserved_sha256']['aggregate-sum.cog.tif'] != hashlib.sha256(
                    baseline['target', 'raster-target', 'aggregate-sum.cog.tif']).hexdigest()
            else:
                with pytest.raises(fixture.FixtureError):
                    fixture.worker('verify-clip-outside', outside_artifacts)
    finally:
        LocalMinio.objects.clear()
        LocalMinio.objects.update(baseline)



def verify_native_footprints(physical,tmp_path,last_case):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    baseline = dict(LocalMinio.objects)
    for case in fixture.FOOTPRINT_CASES:
        result, _ = single_source_execution(tmp_path, scene, api_server, case)
        execution = {'metadata': {'result': {'summary': {'has_result': True}, 'final_result': result}}}
        assert scene.validate_footprint(execution, case) == result
        assert sum(fixture.footprint_pixels(case)) == {'footprint-any':65532, 'footprint-all':65524, 'footprint-band-2':65528, 'footprint-holes':53247, 'footprint-rotated':65532, 'footprint-diagonal':4, 'footprint-pinch':14}[case]
        assert fixture.worker('verify-'+last_case, physical)['valid_pixels'] == fixture.computed_expectation(last_case)['valid_pixels']
        from shapely.geometry import shape
        geometry = shape(result['features'][0]['geometry'])
        assert geometry.is_valid
        if case in fixture.TOPOLOGY_BANDS:
            assert (len(geometry.geoms), sum(len(part.interiors) for part in geometry.geoms)) == ((4, 0) if case == 'footprint-diagonal' else (1, 2))
            source = gdal.Open(str(tmp_path / ('utility-source-' + fixture.TOPOLOGY_SOURCE)))
            assert source.RasterCount == 2 and source.GetGeoTransform() == fixture.TRANSFORM
            assert source.GetRasterBand(fixture.TOPOLOGY_BANDS[case]).GetNoDataValue() == -9999.
            source = None
        if case == 'footprint-rotated':
            source = gdal.Open(str(tmp_path / ('utility-source-' + fixture.ROTATED_SOURCE)))
            assert source.GetGeoTransform() == (110,.01,.004,20.32,.002,-.02)
            assert source.RasterCount == 3 and source.GetRasterBand(3).GetColorInterpretation() == gdal.GCI_AlphaBand
            source = None
        if case == 'footprint-holes':
            polygons = result['features'][0]['geometry']['coordinates']
            assert len(polygons) == 2 and sum(len(polygon)-1 for polygon in polygons) == 1
        assert LocalMinio.objects == baseline



def test_async_footprint_union_intersection_geojson_match_independent_cells(outside_artifacts,tmp_path):
    verify_native_footprints(outside_artifacts,tmp_path,'clip-outside')


def test_async_update_local_aligned_patch_and_independent_pixel_oracle(outside_artifacts,tmp_path):
    scene=importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    case='update-valid'
    baseline=dict(LocalMinio.objects)
    result,output=multisource_execution(tmp_path,api_server,case,
        scene.update_workflow('base-locator','patch-locator',2,case),
        [('source','source.tif'),('source','multiband.tif')])
    evidence=fixture.worker('verify-'+case,outside_artifacts)
    assert evidence['band_valid_pixels']==[65535,65536]
    assert evidence['color_interpretations']==['Gray','Undefined']
    assert evidence['overview_sizes']==[[128,128]]
    assert len(evidence['preserved_sha256'])==29
    assert evidence['size_bytes']==result['size_bytes']==output.stat().st_size>0
    assert result['width']==result['height']==256 and result['band_count']==2
    assert result['transform']==list(fixture.TRANSFORM)
    assert all(LocalMinio.objects[key]==value for key,value in baseline.items())
    assert len([key for key in LocalMinio.objects if key[0]=='target'])==30
    verify_native_footprints(outside_artifacts,tmp_path,case)
    # Reject removal of valid base data at a transparent/independently missing
    # update cell and wrong overview values using the same real byte verifier.
    key=('target','raster-target',case+'.cog.tif')
    original=LocalMinio.objects[key]
    for fault in ('transparent','independent-band','overview'):
        edited=tmp_path/'update-corrupt.tif'
        ds=gdal.Translate(str(edited),str(output),format='GTiff')
        band=ds.GetRasterBand(2 if fault=='independent-band' else 1)
        x,y=(2,0) if fault=='independent-band' else (4,0)
        if fault!='overview': band.WriteRaster(x,y,1,1,struct.pack('<d',float('nan')),buf_type=gdal.GDT_Float64)
        ds.BuildOverviews('NEAREST',[2])
        if fault=='overview': band.GetOverview(0).WriteRaster(20,20,1,1,struct.pack('<d',123.),buf_type=gdal.GDT_Float64)
        band=ds=None
        corrupt=tmp_path/'update-corrupt.cog.tif'
        ds=gdal.Translate(str(corrupt),str(edited),format='COG',creationOptions=['BLOCKSIZE=128']); ds=None
        LocalMinio.objects[key]=corrupt.read_bytes()
        with pytest.raises(fixture.FixtureError): fixture.worker('verify-'+case,outside_artifacts)
        LocalMinio.objects[key]=original


def mounted_tiles(source, output, mode, compression):
    from workflow_engine import execute_workflow
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    definition = scene.tiling_workflow('source-locator', 2, mode, compression)
    definition['tasks'][0]['params'] = {'access_plan': {
        'schema_version': 'addp.workflow.access-plan/v1', 'source': {
            'kind': 'file', 'format': 'tiff', 'access': {'method': 'mounted_path', 'path': str(source)}}}}
    params = definition['tasks'][-1]['params']
    for name in ('target_parent_locator', 'target_name', 'write_mode'):
        params.pop(name)
    params['access_plan'] = {'schema_version': 'addp.workflow.access-plan/v1', 'target': {
        'kind': 'directory', 'format': 'tiff', 'name': 'tiles', 'write_mode': mode,
        'access': {'method': 'mounted_path', 'path': str(output)}}}
    result = execute_workflow(definition)
    assert result['status'] == 'success', result
    assert 'workspace' not in json.dumps(result) and str(output.parent) not in json.dumps(result)
    return json.loads(result['final_result'])


@pytest.fixture
def independent_mosaic_artifacts(outside_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    multisource_execution(tmp_path, api_server, 'update-valid',
        scene.update_workflow('base', 'patch', 2, 'update-valid'),
        [('source', 'source.tif'), ('source', 'multiband.tif')])
    sources = {name: 'registered-' + name for name in fixture.MOSAIC_SOURCE_WINDOWS}
    preserved = {key[2]: hashlib.sha256(value).hexdigest() for key, value in LocalMinio.objects.items() if key[0] == 'target'}
    for case in fixture.MOSAIC_SOURCE_CASES:
        result, output = multisource_execution(tmp_path, api_server, case,
            scene.mosaic_source_workflow(sources, 2, case), [('source', name) for name in sources])
        evidence = fixture.worker('verify-' + case, outside_artifacts)
        assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
        assert evidence['preserved_sha256'] == preserved
        assert evidence['band_valid_pixels'] == [65534, 65533]
        assert evidence['color_interpretations'] == ['Gray', 'Undefined']
        assert evidence['overview_sizes'] == [[128, 128]]
        assert result['transform'] == [0., 1., 0., 256., 0., -1.]
        preserved[output.name] = evidence['sha256']
    assert preserved['multisource-first.cog.tif'] != preserved['multisource-last.cog.tif']
    return outside_artifacts


def test_registered_mosaic_three_distinct_files_all_pixels_masks_and_order(independent_mosaic_artifacts):
    # Hand-computed anchors are independent of the fixture's contributor selection.
    first = fixture.mosaic_source_pixels('multisource-first')
    last = fixture.mosaic_source_pixels('multisource-last')
    assert first[100 * 256 + 150] == 325751.
    assert last[100 * 256 + 150] == 225751.
    assert first[1] == last[1] == 0.
    assert fixture.mosaic_source_pixels('multisource-first', 2)[64 * 256 + 120] == -233010.
    assert fixture.mosaic_source_pixels('multisource-last', 2)[256 + 240] == 0.
    evidence = fixture.worker('verify-multisource-last', independent_mosaic_artifacts)
    assert len(evidence['preserved_sha256']) == 31
    hashes = [hashlib.sha256(LocalMinio.objects['source', 'raster-source', name]).hexdigest()
              for name in fixture.MOSAIC_SOURCE_WINDOWS]
    assert len(set(hashes)) == 3


def test_registered_mosaic_oracle_rejects_missing_inputs_order_and_physical_corruption(independent_mosaic_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    case = 'multisource-last'
    key = ('target', 'raster-target', case + '.cog.tif')
    original = LocalMinio.objects[key]
    sources = {name: 'registered-' + name for name in fixture.MOSAIC_SOURCE_WINDOWS}
    for fault in ('load_a', 'load_b', 'load_c', 'order'):
        definition = scene.mosaic_source_workflow(sources, 2, case)
        mosaic = definition['tasks'][-2]
        bindings = [('source', name) for name in sources]
        if fault == 'order':
            mosaic['params']['input_rasters'].reverse()
        else:
            removed = next(index for index, node in enumerate(definition['tasks']) if node['id'] == fault)
            definition['tasks'].pop(removed); bindings.pop(removed)
            mosaic['depends_on'].remove(fault)
            mosaic['params']['input_rasters'] = [ref for ref in mosaic['params']['input_rasters'] if ref['$ref'] != fault]
        directory = tmp_path / fault; directory.mkdir()
        multisource_execution(directory, api_server, case, definition, bindings)
        with pytest.raises(fixture.FixtureError): fixture.worker('verify-' + case, independent_mosaic_artifacts)
        LocalMinio.objects[key] = original
    for fault in ('band-2', 'nodata', 'overview', 'grid'):
        source = tmp_path / ('bad-' + fault + '.tif')
        dataset = gdal.Translate(str(source), str(tmp_path / (case + '.cog.tif')), format='GTiff')
        if fault == 'grid': dataset.SetGeoTransform((1, 1, 0, 256, 0, -1))
        else:
            band = dataset.GetRasterBand(2)
            if fault != 'overview':
                x, y = (255, 255) if fault == 'nodata' else (240, 1)
                band.WriteRaster(x, y, 1, 1, struct.pack('<d', 1.), buf_type=gdal.GDT_Float64)
        dataset.BuildOverviews('NEAREST', [2])
        if fault == 'overview':
            dataset.GetRasterBand(2).GetOverview(0).WriteRaster(10, 10, 1, 1, struct.pack('<d', 1.), buf_type=gdal.GDT_Float64)
        band = dataset = None
        cog = tmp_path / ('bad-' + fault + '.cog.tif')
        converted = gdal.Translate(str(cog), str(source), format='COG', creationOptions=['BLOCKSIZE=128']); converted = None
        LocalMinio.objects[key] = cog.read_bytes()
        with pytest.raises(fixture.FixtureError): fixture.worker('verify-' + case, independent_mosaic_artifacts)
        LocalMinio.objects[key] = original
    source_key = ('source', 'raster-source', 'mosaic-c.tif')
    source_bytes = LocalMinio.objects[source_key]
    LocalMinio.objects[source_key] = source_bytes + b'changed'
    with pytest.raises(fixture.FixtureError, match='source bytes'):
        fixture.worker('verify-' + case, independent_mosaic_artifacts)
    LocalMinio.objects[source_key] = source_bytes


def test_batch_tiles_public_dag_matches_independent_hosted_window_oracle(tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(ROOT))
    source = tmp_path/'source.tif'
    fixture.write_source_raster(source, 'source.tif', False, -9999.)
    original = source.read_bytes()
    output = tmp_path/'tiles'
    initial = {}
    for mode, compression in (('create', 'DEFLATE'), ('replace', 'NONE')):
        if mode == 'replace':
            (output/'keep.txt').write_bytes(fixture.TILE_KEEP_BYTES)
        manifest = mounted_tiles(source, output, mode, compression)
        assert manifest['completed_tiles'] == 4
        for key in fixture.TILE_WINDOWS:
            evidence = fixture.verify_tile_file(output/(key+'.tif'), key, compression)
            assert evidence['size_bytes'] == manifest['tiles'][key]['size_bytes'] > 0
            if mode == 'create':
                initial[key] = evidence
            else:
                assert evidence['sha256'] != initial[key]['sha256']
                assert evidence['size_bytes'] != initial[key]['size_bytes']
        assert source.read_bytes() == original
        assert set(path.name for path in output.iterdir()) == {key+'.tif' for key in fixture.TILE_WINDOWS} | ({'keep.txt'} if mode == 'replace' else set())
    assert (output/'keep.txt').read_bytes() == fixture.TILE_KEEP_BYTES
    # A structurally valid COG with one changed edge value must fail the independent oracle.
    bad = tmp_path/'bad.tif'
    edited = gdal.Translate(str(bad),str(output/'r160_c160.tif'),format='GTiff')
    edited.GetRasterBand(2).WriteRaster(95,95,1,1,struct.pack('<d',-5),buf_type=gdal.GDT_Float64)
    edited = None
    cog = tmp_path/'bad-cog.tif'
    edited = gdal.Translate(str(cog),str(bad),format='COG',creationOptions=['BLOCKSIZE=128', 'COMPRESS=NONE'])
    edited = None
    with pytest.raises(fixture.FixtureError,match='pixels'):
        fixture.verify_tile_file(cog,'r160_c160', 'NONE')



@pytest.fixture
def editor_mosaic_artifacts(independent_mosaic_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    case = fixture.MOSAIC_EDITOR_CASES[0]
    sources = {name: 'registered-' + name for name in fixture.MOSAIC_SOURCE_WINDOWS}
    result, output = multisource_execution(tmp_path, api_server, case,
        scene.mosaic_source_workflow(sources, 2, case), [('source', name) for name in sources])
    evidence = fixture.worker('verify-' + case, independent_mosaic_artifacts)
    assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
    assert evidence['band_valid_pixels'] == [65534, 65533]
    assert len(evidence['preserved_sha256']) == 32
    return independent_mosaic_artifacts


def test_editor_mosaic_physical_oracle_uses_complete_first_priority_pixels(editor_mosaic_artifacts):
    evidence = fixture.worker('verify-' + fixture.MOSAIC_EDITOR_CASES[0], editor_mosaic_artifacts)
    assert evidence['source_unchanged'] is True and evidence['cog_valid'] is True
    assert evidence['overview_sizes'] == [[128, 128]]
    assert fixture.mosaic_source_pixels(fixture.MOSAIC_EDITOR_CASES[0]) == fixture.mosaic_source_pixels('multisource-first')
    assert fixture.mosaic_source_pixels(fixture.MOSAIC_EDITOR_CASES[0], 2) == fixture.mosaic_source_pixels('multisource-first', 2)


@pytest.fixture
def cross_engine_mosaic_artifacts(editor_mosaic_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    case = fixture.MOSAIC_EDITOR_CASES[1]
    sources = {name: 'registered-' + name for name in fixture.MOSAIC_SOURCE_WINDOWS}
    result, output = multisource_execution(tmp_path, api_server, case,
        scene.mosaic_source_workflow(sources, 2, case),
        [(role, name) for name, role in fixture.MOSAIC_SOURCE_ROLES.items()])
    evidence = fixture.worker('verify-' + case, editor_mosaic_artifacts)
    assert evidence['size_bytes'] == result['size_bytes'] == output.stat().st_size > 0
    assert evidence['band_valid_pixels'] == [65534, 65533]
    assert len(evidence['preserved_sha256']) == 33
    return editor_mosaic_artifacts


def test_cross_engine_mosaic_checks_complete_pixels_and_all_source_endpoints(cross_engine_mosaic_artifacts):
    evidence = fixture.worker('verify-' + fixture.MOSAIC_EDITOR_CASES[1], cross_engine_mosaic_artifacts)
    assert evidence['source_unchanged'] is True and evidence['cog_valid'] is True
    assert evidence['overview_sizes'] == [[128, 128]]
    assert evidence['sha256'] != evidence['preserved_sha256'][fixture.MOSAIC_EDITOR_CASES[0] + '.cog.tif']


def test_cross_engine_seeding_keeps_the_existing_negative_cog_source_crs(physical, tmp_path):
    path = tmp_path / 'negative-cog-source.tif'
    path.write_bytes(LocalMinio.objects['source', 'raster-source', fixture.NON_COG_SOURCE])
    dataset = gdal.Open(str(path))
    reference = osr.SpatialReference(); reference.ImportFromEPSG(4326)
    assert osr.SpatialReference(dataset.GetProjection()).IsSame(reference)
    assert dataset.GetGeoTransform() == fixture.TRANSFORM


def test_cross_engine_mosaic_rejects_valid_cog_computed_from_same_named_wrong_engine(editor_mosaic_artifacts, tmp_path):
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    case = fixture.MOSAIC_EDITOR_CASES[1]
    sources = {name: 'wrong-engine-' + name for name in fixture.MOSAIC_SOURCE_WINDOWS}
    multisource_execution(tmp_path, api_server, case, scene.mosaic_source_workflow(sources, 2, case),
                          [('source', name) for name in sources])
    with pytest.raises(fixture.FixtureError, match='pixels'):
        fixture.worker('verify-' + case, editor_mosaic_artifacts)


@pytest.mark.parametrize('role,name', [('source-b', 'mosaic-b.tif'), ('source-c', 'mosaic-c.tif')])
def test_cross_engine_mosaic_rejects_changed_source_bytes(cross_engine_mosaic_artifacts, role, name):
    key = (role, 'raster-' + role, name)
    LocalMinio.objects[key] = LocalMinio.objects['source', 'raster-source', name]
    with pytest.raises(fixture.FixtureError, match='source bytes'):
        fixture.worker('verify-' + fixture.MOSAIC_EDITOR_CASES[1], cross_engine_mosaic_artifacts)


def test_batch_replace_physical_worker_preserves_unrelated_bytes_and_rejects_old_tiles(cross_engine_mosaic_artifacts, tmp_path):
    outside_artifacts = cross_engine_mosaic_artifacts
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    import api_server
    source = tmp_path/'tiling-source.tif'
    source.write_bytes(LocalMinio.objects['source', 'raster-source', 'source.tif'])
    output = tmp_path/'tiles'
    mounted_tiles(source, output, 'create', 'DEFLATE')
    for key in fixture.TILE_WINDOWS:
        LocalMinio.objects['target', 'raster-target', 'tiles-basic/'+key+'.tif'] = (output/(key+'.tif')).read_bytes()
    initial = fixture.worker('verify-tiles', outside_artifacts)
    create_bytes = {key: LocalMinio.objects['target', 'raster-target', 'tiles-basic/'+key+'.tif'] for key in fixture.TILE_WINDOWS}
    first_create = create_bytes['r0_c0']
    prepared = fixture.worker('prepare-tiles-replace', outside_artifacts)
    assert prepared['tiles'] == initial['tiles']
    assert LocalMinio.objects['target', 'raster-target', fixture.TILE_KEEP_NAME] == fixture.TILE_KEEP_BYTES
    old = LocalMinio.objects['target', 'raster-target', 'tiles-basic/r160_c160.tif']
    manifest = mounted_tiles(source, output, 'replace', 'NONE')
    for key in fixture.TILE_WINDOWS:
        LocalMinio.objects['target', 'raster-target', 'tiles-basic/'+key+'.tif'] = (output/(key+'.tif')).read_bytes()
    replaced = fixture.worker('verify-tiles-replace', outside_artifacts)
    assert replaced['preserved_sha256'] == initial['preserved_sha256']
    assert replaced['unrelated_sha256'] == prepared['unrelated_sha256']
    for key in fixture.TILE_WINDOWS:
        assert replaced['tiles'][key]['sha256'] != initial['tiles'][key]['sha256']
        assert replaced['tiles'][key]['size_bytes'] == manifest['tiles'][key]['size_bytes'] > 0
    baseline = dict(LocalMinio.objects)
    for fault in ('missing-unrelated', 'changed-unrelated', 'old-compression', 'extra-object'):
        try:
            if fault == 'missing-unrelated':
                del LocalMinio.objects['target', 'raster-target', fixture.TILE_KEEP_NAME]
            elif fault == 'changed-unrelated':
                LocalMinio.objects['target', 'raster-target', fixture.TILE_KEEP_NAME] = b'changed'
            elif fault == 'old-compression':
                LocalMinio.objects['target', 'raster-target', 'tiles-basic/r160_c160.tif'] = old
            else:
                LocalMinio.objects['target', 'raster-target', 'tiles-basic/extra.txt'] = b'extra'
            with pytest.raises((fixture.FixtureError, KeyError)):
                fixture.worker('verify-tiles-replace', outside_artifacts)
        finally:
            LocalMinio.objects.clear()
            LocalMinio.objects.update(baseline)

    confirmed_key = ('target', 'raster-target', fixture.TILE_FAILURE_PREFIX+'/r0_c0.tif')
    LocalMinio.objects[confirmed_key] = first_create
    partial = fixture.worker('verify-tiles-failure', outside_artifacts)
    assert partial['tiles'] == {'r0_c0': initial['tiles']['r0_c0']}
    assert partial['preserved_sha256'] == replaced['preserved_sha256']
    assert partial['preserved_tiles_sha256'] == {key: fact['sha256'] for key, fact in replaced['tiles'].items()}
    assert partial['unrelated_sha256'] == prepared['unrelated_sha256']
    baseline = dict(LocalMinio.objects)
    for fault in ('missing-confirmed', 'unconfirmed-object', 'changed-confirmed'):
        try:
            if fault == 'missing-confirmed':
                del LocalMinio.objects[confirmed_key]
            elif fault == 'unconfirmed-object':
                LocalMinio.objects['target', 'raster-target', fixture.TILE_FAILURE_PREFIX+'/r0_c160.tif'] = old
            else:
                LocalMinio.objects[confirmed_key] = old
            with pytest.raises((fixture.FixtureError, KeyError)):
                fixture.worker('verify-tiles-failure', outside_artifacts)
        finally:
            LocalMinio.objects.clear()
            LocalMinio.objects.update(baseline)

    for prefix, (_, count) in fixture.TILE_CLEANUP_CASES.items():
        for key in list(fixture.TILE_WINDOWS)[:count]:
            LocalMinio.objects['target','raster-target',prefix+'/'+key+'.tif'] = create_bytes[key]
        evidence = fixture.worker('verify-'+prefix, outside_artifacts)
        assert evidence['tiles'] == {key: initial['tiles'][key] for key in list(fixture.TILE_WINDOWS)[:count]}
        assert evidence['preserved_tiles_sha256'] == partial['preserved_tiles_sha256']
        assert evidence['preserved_failure_sha256'][fixture.TILE_FAILURE_PREFIX] == {'r0_c0': initial['tiles']['r0_c0']['sha256']}
        if count == 4:
            assert evidence['preserved_failure_sha256']['tiles-cleanup-mid'] == {'r0_c0': initial['tiles']['r0_c0']['sha256']}
        baseline = dict(LocalMinio.objects)
        for fault in ('missing-confirmed', 'unconfirmed-object', 'changed-confirmed', 'changed-prior'):
            try:
                key = ('target', 'raster-target', prefix+'/r0_c0.tif')
                if fault == 'missing-confirmed': del LocalMinio.objects[key]
                elif fault == 'unconfirmed-object': LocalMinio.objects['target','raster-target',prefix+'/extra.tif'] = old
                elif fault == 'changed-prior': LocalMinio.objects[confirmed_key] = old
                else: LocalMinio.objects[key] = old
                with pytest.raises((fixture.FixtureError, KeyError)): fixture.worker('verify-'+prefix, outside_artifacts)
            finally:
                LocalMinio.objects.clear(); LocalMinio.objects.update(baseline)


@pytest.mark.parametrize('failure', ['write', 'cleanup-mid', 'cleanup-final'])
def test_batch_failure_public_dag_and_physical_oracle_preserve_confirmed_prefix(tmp_path, monkeypatch, failure):
    from workflow_engine import execute_workflow
    import operators.raster_compute as compute
    scene = importlib.import_module('scripts.test.raster-workflow-online')
    source = tmp_path/'source.tif'
    fixture.write_source_raster(source, 'source.tif', False, -9999.)
    original = source.read_bytes()
    output = tmp_path/'tiles'
    definition = scene.tiling_workflow('source-locator', 2, target_name=fixture.TILE_FAILURE_PREFIX)
    definition['tasks'][0]['params'] = {'access_plan': {'schema_version': 'addp.workflow.access-plan/v1', 'source': {
        'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(source)}}}}
    params = definition['tasks'][-1]['params']
    for key in ('target_parent_locator','target_name','write_mode'): params.pop(key)
    params['access_plan'] = {'schema_version':'addp.workflow.access-plan/v1','target': {
        'kind':'directory','format':'tiff','name':'tiles','write_mode':'create',
        'access':{'method':'mounted_path','path':str(output)}}}
    publish = compute.publish_target_file
    attempted, events = [], []
    def deny_second(path, plan):
        attempted.append(plan['target']['name'])
        if failure == 'write' and len(attempted) == 2: raise OSError('AccessDenied: private storage diagnostic')
        result = publish(path, plan)
        if (failure == 'cleanup-mid' and len(attempted) == 1) or (failure == 'cleanup-final' and len(attempted) == 4):
            import sys, hashlib
            from operators import _native_process
            events.append(json.loads(_native_process.run([sys.executable, '-c', fixture.CLEANUP_OBSTACLE_SCRIPT,
                str(path.parent.parent), hashlib.sha256(path.read_bytes()).hexdigest(), str(path.stat().st_size)], capture_output=True, text=True, check=True).stdout))
        return result
    monkeypatch.setattr(compute, 'publish_target_file', deny_second)
    result = execute_workflow(definition)
    assert result['status'] == 'failed'
    manifest = json.loads(result['all_results']['save_tiles'])
    count = 4 if failure == 'cleanup-final' else 1
    assert manifest['completed_tiles'] == count
    if count < 4:
        assert manifest['publication'] == ('unknown' if failure == 'write' else 'not_attempted')
        assert manifest['failed_tile'] == fixture.TILE_FAILURE_KEY
    else:
        assert 'publication' not in manifest and 'failed_tile' not in manifest
    assert set(manifest['tiles']) == set(list(fixture.TILE_WINDOWS)[:count])
    assert set(path.name for path in output.iterdir()) == {key+'.tif' for key in manifest['tiles']}
    for key, fact in manifest['tiles'].items():
        evidence = fixture.verify_tile_file(output/(key+'.tif'), key)
        assert type(evidence['size_bytes']) is int
        assert evidence['size_bytes'] == fact['size_bytes'] > 0
    if failure != 'write':
        assert len(events) == 1 and events[0]['obstacle_created'] is True
        assert not Path(events[0]['workspace']).exists()
        assert events[0]['workspace'] not in json.dumps(result)
    assert source.read_bytes() == original
    assert 'private storage diagnostic' not in json.dumps(result)


@pytest.fixture
def contour_persistence(tmp_path):
    spec = importlib.util.spec_from_file_location('contour_fixture', ROOT / 'business/scripts/online-raster-contour-fixture.py')
    module = importlib.util.module_from_spec(spec); spec.loader.exec_module(module)
    from operators.raster_compute import raster_workspace, raster_load, raster_contour
    from operators.io_operators import save
    root = tmp_path / 'export'; root.mkdir(); (root / 'outputs').mkdir()
    initial = module.seed(root)
    source = {'schema_version': 'addp.workflow.access-plan/v1', 'source': {'kind': 'file',
        'format': 'tiff', 'access': {'method': 'mounted_path', 'path': str(root / 'dem.tif')}}}
    for name in module.TARGETS:
        with raster_workspace():
            loaded = raster_load(source)
            workspace = loaded.workspace
            params = {'levels': module.TARGETS[name]} if name == 'levels.gpkg' else {'interval': 100}
            contours = raster_contour(loaded, elevation_unit='metre', **params)
            save(contours, connection_info={'export_path': str(root)}, path='outputs/' + name, mode='replace')
        assert not workspace.exists()
    return module, root, initial


def test_contour_persistence_real_gdal_independent_plane_and_both_save_modes(contour_persistence):
    module, root, initial = contour_persistence
    actual = module.verify(root, list(module.TARGETS))
    assert actual['source'] == initial['source']
    assert [entry['feature_count'] for entry in actual['targets'].values()] == [3, 6]
    assert all(entry['crs'] == 'EPSG:3857' and entry['size_bytes'] > 0 for entry in actual['targets'].values())


@pytest.mark.parametrize('corruption', ['elevation', 'vertex', 'dimension', 'sidecar', 'inventory'])
def test_contour_persistence_oracle_rejects_real_file_corruption(contour_persistence, corruption):
    from osgeo import ogr
    module, root, _ = contour_persistence
    names = list(module.TARGETS)
    if corruption in {'elevation', 'vertex', 'dimension'}:
        file = ogr.Open(str(root / 'outputs/levels.gpkg'), 1)
        layer = file.GetLayer(0); feature = layer.GetNextFeature()
        if corruption == 'elevation': feature.SetField('elevation', 201.)
        elif corruption == 'dimension':
            geometry = feature.GetGeometryRef().Clone()
            geometry.Set3D(True)
            for index in range(geometry.GetPointCount()):
                x, y, _ = geometry.GetPoint(index)
                geometry.SetPoint(index, x, y, 123.)
            feature.SetGeometry(geometry)
        else:
            geometry = feature.GetGeometryRef(); x, y, _ = geometry.GetPoint(1)
            geometry.SetPoint_2D(1, x + .2, y)
        layer.SetFeature(feature); file = None
    elif corruption == 'sidecar': (root / 'outputs/unexpected.gpkg-wal').write_bytes(b'leftover')
    else: names = ['../levels.gpkg']
    with pytest.raises(module.FixtureError): module.verify(root, names)


@pytest.fixture
def polygonize_persistence(tmp_path):
    spec = importlib.util.spec_from_file_location('polygonize_fixture', ROOT / 'business/scripts/online-raster-polygonize-fixture.py')
    module = importlib.util.module_from_spec(spec); spec.loader.exec_module(module)
    from operators.raster_compute import raster_workspace, raster_load, raster_polygonize, raster_reclassify
    from operators.io_operators import save
    root = tmp_path / 'export'; root.mkdir(); (root / 'outputs').mkdir()
    initial = module.seed(root)
    source = {'schema_version': 'addp.workflow.access-plan/v1', 'source': {'kind': 'file',
        'format': 'tiff', 'access': {'method': 'mounted_path', 'path': str(root / 'classes.tif')}}}
    for name, connectivity in module.TARGETS.items():
        with raster_workspace():
            loaded = raster_load(source); workspace = loaded.workspace
            if name == 'reclassified.gpkg':
                loaded = raster_reclassify(loaded, [{'min': -2, 'max': 1, 'class': 10}, {'min': 1, 'max': 4, 'class': 20}], band=1, unmatched='keep')
            regions = raster_polygonize(loaded, band=1, connectivity=connectivity)
            save(regions, connection_info={'export_path': str(root)}, path='outputs/' + name, mode='replace')
        assert not workspace.exists()
    return module, root, initial


def test_polygonize_persistence_real_gdal_all_regions_and_three_chains(polygonize_persistence):
    module, root, initial = polygonize_persistence
    actual = module.verify(root, list(module.TARGETS))
    assert actual['source'] == initial['source']
    targets = actual['targets']
    assert targets['four.gpkg']['feature_count'] > targets['eight.gpkg']['feature_count']
    assert targets['four.gpkg']['hole_count'] > 0
    assert all(entry['full_region_and_cell_verification'] and entry['size_bytes'] > 0 for entry in targets.values())
    assert len({entry['area'] for entry in targets.values()}) == 1


@pytest.mark.parametrize('corruption', ['class', 'geometry', 'dimension', 'region', 'sidecar', 'inventory'])
def test_polygonize_persistence_oracle_rejects_real_file_corruption(polygonize_persistence, corruption):
    from osgeo import ogr
    module, root, _ = polygonize_persistence
    names = list(module.TARGETS)
    if corruption in {'class', 'geometry', 'dimension', 'region'}:
        file = ogr.Open(str(root / 'outputs/four.gpkg'), 1)
        layer = file.GetLayer(0); feature = layer.GetNextFeature()
        if corruption == 'class': feature.SetField('class_value', 999)
        elif corruption == 'region': layer.DeleteFeature(feature.GetFID())
        elif corruption == 'dimension':
            geometry = feature.GetGeometryRef().Clone(); geometry.Set3D(True); feature.SetGeometry(geometry)
        else:
            ring = feature.GetGeometryRef().GetGeometryRef(0).GetGeometryRef(0)
            x,y,_ = ring.GetPoint(1); ring.SetPoint_2D(1,x+.25,y)
        if corruption != 'region': layer.SetFeature(feature)
        file = None
    elif corruption == 'sidecar': (root / 'outputs/unexpected.gpkg-wal').write_bytes(b'leftover')
    else: names = ['../four.gpkg']
    with pytest.raises(module.FixtureError): module.verify(root, names)


@pytest.fixture
def rasterize_persistence(tmp_path):
    spec=importlib.util.spec_from_file_location('rasterize_fixture',ROOT/'business/scripts/online-vector-rasterize-fixture.py')
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
    from operators.raster_compute import raster_workspace,raster_load,raster_save,raster_polygonize,vector_rasterize
    from operators.io_operators import load
    root=tmp_path/'export';root.mkdir();(root/'outputs').mkdir()
    initial=module.seed(root)
    source={'schema_version':'addp.workflow.access-plan/v1','source':{'kind':'file','format':'tiff',
        'access':{'method':'mounted_path','path':str(root/'reference.tif')}}}
    faces=load(connection_info={'mount_path':str(root)},path='zones.geojson')
    for name in module.TARGETS:
        with raster_workspace():
            reference=raster_load(source);workspace=reference.workspace
            if name=='roundtrip.cog.tif':
                regions=raster_polygonize(reference,1,8);result=vector_rasterize(regions,reference,field='class_value')
            else:
                result=vector_rasterize(faces,reference,**({'field':'class_code'} if name=='field.cog.tif' else {'burn_value':-1.5,'all_touched':True}))
            target={'schema_version':'addp.workflow.access-plan/v1','target':{'kind':'file','format':'tiff','name':name,
                'write_mode':'create','access':{'method':'mounted_path','path':str(root/'outputs'/name)}}}
            artifact=raster_save(result,target,profile='cog',blocksize=128)
            assert type(artifact['size_bytes']) is int and artifact['size_bytes']==(root/'outputs'/name).stat().st_size>0
        assert not workspace.exists()
    return module,root,initial


def test_rasterize_persistence_real_gdal_three_cog_chains_and_reference_independence(rasterize_persistence):
    import numpy as np
    module,root,initial=rasterize_persistence
    actual=module.verify(root,list(module.TARGETS))
    assert actual['sources']==initial['sources'] and len(actual['targets'])==3
    assert all(f['cog_valid'] and f['full_pixel_and_mask_verification'] for f in actual['targets'].values())
    values,alpha,mask=module.source_arrays()
    invalid=(values==-999)|(alpha<=0)|(mask<=0)
    assert np.any(invalid & np.isfinite(module.expected_pixels('field.cog.tif')))
    assert not np.array_equal(np.isfinite(module.expected_pixels('field.cog.tif')),np.isfinite(module.expected_pixels('constant.cog.tif')))
    field=module.expected_pixels('field.cog.tif')
    assert 0 in field and -3.25 in field and 2.75 in field


@pytest.mark.parametrize('corruption',['value','nodata','mask','grid','sidecar','missing','extra'])
def test_rasterize_persistence_oracle_rejects_real_file_corruption(rasterize_persistence,corruption):
    import numpy as np
    module,root,_=rasterize_persistence
    path=root/'outputs'/'field.cog.tif'
    if corruption in {'value','nodata','mask','grid'}:
        ds=gdal.OpenEx(str(path),gdal.OF_RASTER|gdal.OF_UPDATE,open_options=['IGNORE_COG_LAYOUT_BREAK=YES'])
        if corruption=='value':ds.GetRasterBand(1).WriteArray(np.array([[123.]]))
        elif corruption=='nodata':ds.GetRasterBand(1).DeleteNoDataValue()
        elif corruption=='grid':ds.SetGeoTransform((0,1,0,0,0,-1))
        else:
            with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):ds.CreateMaskBand(gdal.GMF_PER_DATASET)
            ds.GetRasterBand(1).GetMaskBand().Fill(0)
        ds=None
    elif corruption=='sidecar':(root/'outputs'/'field.cog.tif.aux.xml').write_text('unexpected')
    elif corruption=='missing':path.unlink()
    else:(root/'outputs'/'extra.tif').write_bytes(path.read_bytes())
    with pytest.raises(module.FixtureError):module.verify(root,list(module.TARGETS))


@pytest.fixture
def zonal_persistence(tmp_path):
    spec=importlib.util.spec_from_file_location('zonal_fixture',ROOT/'business/scripts/online-raster-zonal-statistics-fixture.py')
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
    scene=importlib.import_module('scripts.test.raster-zonal-statistics-persistence-online')
    from workflow_engine import execute_workflow
    root=tmp_path/'export';root.mkdir();(root/'outputs').mkdir()
    initial=module.seed(root)
    for name in module.TARGETS:
        definition=scene.definition({n:n for n in module.SOURCES},'parent',name)
        # Adapt public identity nodes using the same two Runtime contracts as Develop.
        for task in definition['tasks']:
            params=task['params']
            if task['operator']=='raster_load':
                path=root/params.pop('locator')
                params['access_plan']={'schema_version':'addp.workflow.access-plan/v1','source':{
                    'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(path)}}}
            elif task['operator']=='save':
                params.pop('target_parent_locator');params['path']='outputs/'+params.pop('target_name')
                params['connection_info']={'mount_path':str(root)}
        result=execute_workflow(definition)
        assert result['status']=='success',result
        preview=json.loads(result['final_result']);scene.validate_preview(preview,name)
    return module,root,initial


def test_zonal_persistence_real_gdal_four_csv_chains_and_independent_full_tables(zonal_persistence):
    module,root,initial=zonal_persistence
    actual=module.verify(root,list(module.TARGETS))
    assert actual['sources']==initial['sources']
    assert [actual['targets'][n]['row_count'] for n in module.TARGETS]==[4,3,70,0]
    assert all(f['complete_table_verified'] and type(f['size_bytes']) is int and f['size_bytes']>0 for f in actual['targets'].values())
    assert actual['targets']['classified.csv']['null_zone_count']==1
    assert module.expected_rows('classified.csv')[0]['min']<0
    assert module.expected_rows('classified.csv')[0]['max']>0


@pytest.mark.parametrize('corruption',['value','class','count','null','nonfinite','schema','missing_row','extra_row','sidecar','missing','extra'])
def test_zonal_persistence_oracle_rejects_csv_corruption(zonal_persistence,corruption):
    import csv
    module,root,_=zonal_persistence
    path=root/'outputs'/'classified.csv'
    with path.open(newline='') as stream:rows=list(csv.DictReader(stream))
    if corruption in ('value','class','count','null','nonfinite','schema','missing_row','extra_row'):
        columns=list(module.COLUMNS)
        if corruption=='value':rows[0]['sum']='999999'
        elif corruption=='class':rows[0]['zone_value']='-2'
        elif corruption=='count':rows[0]['valid_count']='-1'
        elif corruption=='null':rows[-1]['sum']='0'
        elif corruption=='nonfinite':rows[0]['mean']='NaN'
        elif corruption=='schema':columns[0]='wrong';rows=[{'wrong':r.pop('zone_value'),**r} for r in rows]
        elif corruption=='missing_row':rows.pop()
        else:rows.append(rows[-1])
        with path.open('w',newline='') as stream:
            writer=csv.DictWriter(stream,fieldnames=columns);writer.writeheader();writer.writerows(rows)
    elif corruption=='sidecar':(root/'outputs'/'classified.csv.aux.xml').write_text('unexpected')
    elif corruption=='missing':path.unlink()
    else:(root/'outputs'/'unexpected.csv').write_bytes(path.read_bytes())
    with pytest.raises(module.FixtureError):module.verify(root,list(module.TARGETS))


@pytest.fixture(scope='module')
def focal_persistence(tmp_path_factory):
    module=importlib.import_module('business.scripts.online-raster-focal-statistics-fixture')
    scene=importlib.import_module('scripts.test.raster-focal-statistics-persistence-online')
    from workflow_engine import execute_workflow
    root=tmp_path_factory.mktemp('focal-export');(root/'outputs').mkdir()
    initial=module.seed(root)
    for name in module.TARGETS:
        definition=scene.definition({n:n for n in module.SOURCES},'parent',name)
        for task in definition['tasks']:
            params=task['params']
            if task['operator']=='raster_load':
                path=root/params.pop('locator')
                params['access_plan']={'schema_version':'addp.workflow.access-plan/v1','source':{
                    'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(path)}}}
            elif task['operator']=='raster_save':
                params.pop('target_parent_locator');target=root/'outputs'/params.pop('target_name')
                mode=params.pop('write_mode')
                params['access_plan']={'schema_version':'addp.workflow.access-plan/v1','target':{
                    'kind':'file','format':'tiff','name':target.name,'write_mode':mode,
                    'access':{'method':'mounted_path','path':str(target)}}}
        result=execute_workflow(definition)
        assert result['status']=='success',result
        artifact=json.loads(result['final_result'])
        assert type(artifact['size_bytes']) is int and artifact['size_bytes']==target.stat().st_size>0
    return module,root,initial


def test_focal_persistence_real_gdal_six_cog_chains_and_complete_pixels(focal_persistence):
    module,root,initial=focal_persistence
    actual=module.verify(root,list(module.TARGETS))
    assert actual['sources']==initial['sources']
    assert len(actual['targets'])==6
    for fact in actual['targets'].values():
        assert fact['full_pixel_and_mask_verification'] and fact['cog_valid'] and fact['has_overviews']
        assert 0<fact['valid_pixels']<module.WIDTH*module.HEIGHT
    # Separately known corner: two valid values among four existing neighbours, including partial alpha.
    assert module.expected_pixels('sum-3.cog.tif')[0,0]==-31.


@pytest.mark.parametrize('corruption',['value','seam','invalid_center','mask','crs','grid','dtype','nodata','scale','overviews','sidecar','missing','extra'])
def test_focal_persistence_oracle_rejects_corruption(focal_persistence,tmp_path,corruption):
    import shutil
    import numpy as np
    from osgeo import gdal
    module,original,_=focal_persistence
    root=tmp_path/'changed';shutil.copytree(original,root)
    path=root/'outputs'/'sum-3.cog.tif'
    if corruption in ('value','seam','invalid_center','mask','crs','grid','nodata','scale'):
        ds=gdal.OpenEx(str(path),gdal.OF_RASTER|gdal.OF_UPDATE,open_options=['IGNORE_COG_LAYOUT_BREAK=YES'])
        if corruption in ('value','seam','invalid_center'):
            x,y={'value':(0,0),'seam':(509,508),'invalid_center':(509,509)}[corruption]
            ds.GetRasterBand(1).WriteRaster(x,y,1,1,np.array([123456.],dtype=np.float64).tobytes(),buf_type=gdal.GDT_Float64)
        elif corruption=='mask':
            with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):ds.CreateMaskBand(gdal.GMF_PER_DATASET)
            ds.GetRasterBand(1).GetMaskBand().Fill(255)
        elif corruption=='crs':ds.SetProjection('')
        elif corruption=='grid':ds.SetGeoTransform((1,1,0,1,0,-1))
        elif corruption=='nodata':ds.GetRasterBand(1).SetNoDataValue(-999)
        else:ds.GetRasterBand(1).SetScale(2.)
        ds=None
    elif corruption in ('dtype','overviews'):
        alternate=root/'replacement.tif'
        ds=gdal.Translate(str(alternate),str(path),format='GTiff',outputType=gdal.GDT_Float32 if corruption=='dtype' else gdal.GDT_Float64)
        ds=None;alternate.replace(path)
    elif corruption=='sidecar':(root/'outputs'/'sum-3.cog.tif.aux.xml').write_text('unexpected')
    elif corruption=='missing':path.unlink()
    else:(root/'outputs'/'extra.tif').write_bytes(path.read_bytes())
    with pytest.raises(module.FixtureError):module.verify(root,list(module.TARGETS))


@pytest.fixture(scope='module')
def vector_zonal_persistence(tmp_path_factory):
    module=importlib.import_module('business.scripts.online-vector-zonal-statistics-fixture')
    scene=importlib.import_module('scripts.test.vector-zonal-statistics-persistence-online')
    from workflow_engine import execute_workflow
    root=tmp_path_factory.mktemp('vector-zonal-export');(root/'outputs').mkdir()
    initial=module.seed(root)
    def execute(name,invalid=None):
        definition=scene.definition({n:n for n in module.SOURCES},'parent',name,invalid=invalid)
        for task in definition['tasks']:
            params=task['params']
            if task['operator']=='raster_load':
                path=root/params.pop('locator')
                params['access_plan']={'schema_version':'addp.workflow.access-plan/v1','source':{
                    'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(path)}}}
            elif task['operator']=='load':
                params['path']=params.pop('locator');params['connection_info']={'mount_path':str(root)}
            elif task['operator']=='save':
                params.pop('target_parent_locator');params['path']='outputs/'+params.pop('target_name')
                params['connection_info']={'mount_path':str(root)}
        return execute_workflow(definition)
    for name in module.TARGETS:
        result=execute(name);assert result['status']=='success',result
    for fault in ('band','collision'):
        result=execute('center.gpkg',fault);assert result['status']=='failed',result
        assert not (root/'outputs'/f'failed-{fault}.gpkg').exists()
    return module,root,initial


def test_vector_zonal_persistence_real_gdal_three_gpkg_chains_and_full_content(vector_zonal_persistence):
    module,root,initial=vector_zonal_persistence
    actual=module.verify(root,list(module.TARGETS))
    assert actual['sources']==initial['sources']
    assert len(actual['targets'])==3
    for name,fact in actual['targets'].items():
        assert fact['complete_geometry_attributes_statistics_verified']
        assert fact['feature_count']==len(module.expected_rows(name))
        assert type(fact['size_bytes']) is int and fact['size_bytes']>0
    assert actual['targets']['center.gpkg']['feature_count']==6
    assert actual['targets']['center.gpkg']['null_zone_count']==3
    assert actual['targets']['touched.gpkg']['null_zone_count']==2
    center=module.expected_rows('center.gpkg');touched=module.expected_rows('touched.gpkg')
    assert center[-1][2][0]==0<touched[-1][2][0]
    assert center[0][2][1]>250000 and center[1][2][1]>0
    assert sorted(row[0]['class_value'] for row in module.expected_rows('classified.gpkg'))==[-3,-3,0,7]


@pytest.mark.parametrize('corruption',['value','count','null','attribute','order','geometry','crs','schema','missing_row','sidecar','missing','extra'])
def test_vector_zonal_persistence_oracle_rejects_corruption(vector_zonal_persistence,tmp_path,corruption):
    import shutil
    from osgeo import ogr
    module,original,_=vector_zonal_persistence
    root=tmp_path/'copy';shutil.copytree(original,root);path=root/'outputs/center.gpkg'
    if corruption in ('value','count','null','attribute','order','geometry','crs','schema','missing_row'):
        data=ogr.Open(str(path),1);layer=data.GetLayer(0)
        # OGR feature definitions are shared with their layer. Alter the schema
        # only before materializing features, so no stale field arrays survive.
        features=list(layer) if corruption!='schema' else []
        feature=features[0] if features else None
        if corruption=='value':feature.SetField('zonal_sum',999999.)
        elif corruption=='count':feature.SetField('zonal_valid_count',-1)
        elif corruption=='null':feature=features[3];feature.SetField('zonal_sum',0.)
        elif corruption=='attribute':feature.SetField('label','changed')
        elif corruption=='order':
            # Swap FIDs while retaining every row and its contents.
            a,b=features[:2];ida,idb=a.GetFID(),b.GetFID();layer.DeleteFeature(ida);layer.DeleteFeature(idb)
            a.SetFID(idb);b.SetFID(ida);layer.CreateFeature(a);layer.CreateFeature(b)
        elif corruption=='geometry':
            ring=feature.GetGeometryRef().GetGeometryRef(0).GetGeometryRef(0)
            x,y,_=ring.GetPoint(1);ring.SetPoint_2D(1,x+.0001,y)
        elif corruption=='crs':data.ExecuteSQL('UPDATE gpkg_geometry_columns SET srs_id=3857')
        elif corruption=='schema':layer.CreateField(ogr.FieldDefn('unexpected',ogr.OFTString))
        else:layer.DeleteFeature(feature.GetFID())
        if corruption not in ('order','crs','schema','missing_row'):layer.SetFeature(feature)
        feature=None;features=None;layer=None;data=None
    elif corruption=='sidecar':(root/'outputs/center.gpkg-wal').write_bytes(b'leftover')
    elif corruption=='missing':path.unlink()
    else:(root/'outputs/extra.gpkg').write_bytes(path.read_bytes())
    with pytest.raises(module.FixtureError):module.verify(root,list(module.TARGETS))


@pytest.fixture(scope='module')
def proximity_persistence(tmp_path_factory):
    module=importlib.import_module('business.scripts.online-raster-proximity-fixture')
    scene=importlib.import_module('scripts.test.raster-proximity-persistence-online')
    from workflow_engine import execute_workflow
    root=tmp_path_factory.mktemp('proximity-export');(root/'outputs').mkdir()
    initial=module.seed(root)
    def execute(name,invalid=None):
        definition=scene.definition({n:n for n in module.SOURCES},'parent',name,invalid=invalid)
        for task in definition['tasks']:
            params=task['params']
            if task['operator']=='raster_load':
                path=root/params.pop('locator')
                params['access_plan']={'schema_version':'addp.workflow.access-plan/v1','source':{
                    'kind':'file','format':'tiff','access':{'method':'mounted_path','path':str(path)}}}
            elif task['operator']=='raster_save':
                params.pop('target_parent_locator');target=root/'outputs'/params.pop('target_name')
                mode=params.pop('write_mode')
                params['access_plan']={'schema_version':'addp.workflow.access-plan/v1','target':{
                    'kind':'file','format':'tiff','name':target.name,'write_mode':mode,
                    'access':{'method':'mounted_path','path':str(target)}}}
        return execute_workflow(definition)
    for name in module.TARGETS:
        result=execute(name);assert result['status']=='success',result
        artifact=json.loads(result['final_result'])
        assert type(artifact['size_bytes']) is int and artifact['size_bytes']==(root/'outputs'/name).stat().st_size>0
    for fault in ('band','targets'):
        result=execute('metres.cog.tif',fault)
        assert result['status']=='failed',result
        assert not (root/'outputs'/f'failed-{fault}.cog.tif').exists()
    return module,root,initial


def test_proximity_persistence_real_gdal_two_cog_chains_and_complete_distances(proximity_persistence):
    module,root,initial=proximity_persistence
    actual=module.verify(root,list(module.TARGETS))
    assert actual['sources']==initial['sources']
    assert len(actual['targets'])==2
    for fact in actual['targets'].values():
        assert fact['full_pixel_and_mask_verification'] and fact['cog_valid'] and fact['has_overviews']
        assert 0<fact['valid_pixels']<module.WIDTH*module.HEIGHT and fact['distance_unit']=='metre'
    assert module.expected_pixels('metres.cog.tif')[0,2]==5.
    assert module.expected_pixels('feet.cog.tif')[0,2]==6*(1200/3937)


@pytest.mark.parametrize('corruption',['value','seam','invalid_center','mask','crs','grid','dtype','nodata','scale','unit','feet_conversion','overviews','sidecar','missing','extra'])
def test_proximity_persistence_oracle_rejects_corruption(proximity_persistence,tmp_path,corruption):
    import shutil
    import numpy as np
    from osgeo import gdal
    module,original,_=proximity_persistence
    root=tmp_path/'changed';shutil.copytree(original,root)
    path=root/'outputs'/'metres.cog.tif'
    if corruption=='feet_conversion':path=root/'outputs'/'feet.cog.tif'
    if corruption in ('value','seam','invalid_center','mask','crs','grid','nodata','scale','unit','feet_conversion'):
        ds=gdal.OpenEx(str(path),gdal.OF_RASTER|gdal.OF_UPDATE,open_options=['IGNORE_COG_LAYOUT_BREAK=YES'])
        if corruption in ('value','seam','invalid_center'):
            x,y={'value':(0,0),'seam':(512,514),'invalid_center':(1,0)}[corruption]
            ds.GetRasterBand(1).WriteRaster(x,y,1,1,np.array([123456.],dtype=np.float64).tobytes(),buf_type=gdal.GDT_Float64)
        elif corruption=='mask':
            with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):ds.CreateMaskBand(gdal.GMF_PER_DATASET)
            ds.GetRasterBand(1).GetMaskBand().Fill(255)
        elif corruption=='crs':ds.SetProjection('')
        elif corruption=='grid':ds.SetGeoTransform((1,1,0,1,0,-1))
        elif corruption=='nodata':ds.GetRasterBand(1).SetNoDataValue(-999)
        elif corruption=='unit':ds.GetRasterBand(1).SetUnitType('foot')
        elif corruption=='feet_conversion':ds.GetRasterBand(1).WriteArray(ds.GetRasterBand(1).ReadAsArray()*(3937/1200))
        else:ds.GetRasterBand(1).SetScale(2.)
        ds=None
    elif corruption in ('dtype','overviews'):
        alternate=root/'replacement.tif'
        ds=gdal.Translate(str(alternate),str(path),format='GTiff',outputType=gdal.GDT_Float32 if corruption=='dtype' else gdal.GDT_Float64)
        ds=None;alternate.replace(path)
    elif corruption=='sidecar':(root/'outputs'/'metres.cog.tif.aux.xml').write_text('unexpected')
    elif corruption=='missing':path.unlink()
    else:(root/'outputs'/'extra.tif').write_bytes(path.read_bytes())
    with pytest.raises(module.FixtureError):module.verify(root,list(module.TARGETS))


def test_manager_tiff_unlocated_small_cog_complete_pixels_and_source_bytes(manager_physical):
    proof=fixture.manager_worker('tiff-source',manager_physical)
    assert proof['source_unchanged'] is True and len(proof['tiff_sources'])==1
    facts=proof['tiff_sources'][0]
    assert facts['width']==240 and facts['height']==120 and facts['pixels_verified']==28800
    assert facts['valid_pixels']==28765 and facts['complete_mask_verified'] is True
    assert facts['source_srid'] is None and facts['overview_count']==0 and facts['block_size']==[512,512]
    assert facts['cog_valid'] is True and facts['cog_errors']==facts['cog_warnings']==0
    raw=LocalMinio.objects['source','business',facts['object']]
    assert len(raw)==facts['size_bytes'] and hashlib.sha256(raw).hexdigest()==facts['sha256']
    fixture.private_json(manager_physical.parent/'manager-raster-request.json',{'source_format':'tiff','source_case':'unlocated-small-cog'})
    with pytest.raises(fixture.FixtureError,match='cannot verify generated outputs'):
        fixture.manager_worker('verify',manager_physical)


@pytest.mark.parametrize('fault',['one_ulp','nan_mask','nodata','grid','crs','overview','dtype','tiles','plain_tiff'])
def test_manager_tiff_rejects_semantic_tampering_even_with_rewritten_receipt(manager_physical,tmp_path,fault):
    import numpy as np
    key=('source','business','raster/tiff-unlocated-small-cog.tif')
    original=tmp_path/'small-original.tif';original.write_bytes(LocalMinio.objects[key])
    ds=gdal.Translate('',str(original),format='MEM')
    band=ds.GetRasterBand(1)
    if fault in ('one_ulp','nan_mask'):
        values=band.ReadAsArray()
        if fault=='one_ulp':values[10,10]=np.nextafter(values[10,10],float('inf'))
        else:values[0,0]=0
        band.WriteArray(values)
    elif fault=='nodata':band.SetNoDataValue(-9999.)
    elif fault=='grid':ds.SetGeoTransform((100.,1.,0.,200.,0.,-1.))
    elif fault=='crs':
        crs=osr.SpatialReference();crs.ImportFromEPSG(4326);ds.SetSpatialRef(crs)
    elif fault=='overview':
        assert band.GetOverviewCount()==0
        assert ds.BuildOverviews('NEAREST',[2])==gdal.CE_None
        assert band.GetOverviewCount()==1
    edited=tmp_path/'small-edited.tif'
    options=['COMPRESS=DEFLATE','BLOCKSIZE='+('128' if fault=='tiles' else '512'),
             'OVERVIEWS='+('FORCE_USE_EXISTING' if fault=='overview' else 'NONE')]
    if fault=='plain_tiff':
        # A single tiled GTiff can itself be a valid COG. Add the NoData tag
        # after flushing the tile so the enlarged IFD follows the pixel data.
        out=gdal.GetDriverByName('GTiff').Create(str(edited),ds.RasterXSize,ds.RasterYSize,1,band.DataType,
            options=['TILED=YES','BLOCKXSIZE=512','BLOCKYSIZE=512','COMPRESS=DEFLATE'])
        assert out is not None
        assert out.GetRasterBand(1).WriteArray(band.ReadAsArray())==gdal.CE_None
        out.FlushCache()
        assert out.GetRasterBand(1).SetNoDataValue(band.GetNoDataValue())==gdal.CE_None
    else:
        # A redundant -ot hides MEM overviews behind Translate's VRT in GDAL
        # 3.8. Only the dtype fault should request a sample type conversion.
        type_options={'outputType':gdal.GDT_Float32} if fault=='dtype' else {}
        out=gdal.Translate(str(edited),ds,format='COG',creationOptions=options,**type_options)
    assert out is not None
    out=band=ds=None
    if fault in ('overview','plain_tiff'):
        # Prove the intended semantic fault survived serialization before
        # rewriting the receipt or asking the independent oracle to reject it.
        changed=gdal.Open(str(edited))
        assert changed is not None
        changed_band=changed.GetRasterBand(1)
        source=gdal.Open(str(original))
        source_band=source.GetRasterBand(1)
        assert source_band.GetOverviewCount()==0
        assert changed_band.DataType==source_band.DataType==gdal.GDT_Float64
        assert changed_band.GetBlockSize()==source_band.GetBlockSize()==[512,512]
        assert changed.GetSpatialRef() is None and changed.GetGeoTransform(can_return_null=True) is None
        assert math.isnan(changed_band.GetNoDataValue()) and math.isnan(source_band.GetNoDataValue())
        values=source_band.ReadAsArray()
        assert np.array_equal(changed_band.ReadAsArray(),values,equal_nan=True)
        assert np.array_equal(changed_band.GetMaskBand().ReadAsArray(),source_band.GetMaskBand().ReadAsArray())
        assert changed.GetFileList()==[str(edited)]
        if fault=='overview':
            assert changed_band.GetOverviewCount()==1
            overview=changed_band.GetOverview(0)
            assert (overview.XSize,overview.YSize)==(120,60)
            assert np.array_equal(overview.ReadAsArray(),values[::2,::2],equal_nan=True)
            assert changed.GetMetadataItem('LAYOUT','IMAGE_STRUCTURE')=='COG'
            overview=None
        else:
            assert changed_band.GetOverviewCount()==0
            tile=int(changed_band.GetMetadataItem('BLOCK_OFFSET_0_0','TIFF'))
            assert 0<tile<int(changed_band.GetMetadataItem('IFD_OFFSET','TIFF'))
            assert changed.GetMetadataItem('LAYOUT','IMAGE_STRUCTURE')!='COG'
        changed_band=changed=source_band=source=None
    raw=edited.read_bytes();LocalMinio.objects[key]=raw
    receipt_path=manager_physical.parent/'manager-raster-source.json'
    receipt=json.loads(receipt_path.read_text());receipt['tiff_sources'][0].update(sha256=hashlib.sha256(raw).hexdigest(),size_bytes=len(raw))
    receipt_path.write_text(json.dumps(receipt))
    reason='small TIFF full COG validation' if fault=='plain_tiff' else None
    with pytest.raises(fixture.FixtureError,match=reason):fixture.manager_worker('tiff-source',manager_physical)


@pytest.mark.parametrize('fault', [None, 'pixels', 'mask', 'grid', 'nodata'])
def test_manager_msk_complete_source_and_cog_oracle(manager_physical, tmp_path, fault):
    source = fixture.manager_worker('msk-source', manager_physical)
    assert source['primary_bytes_equal'] is True
    assert source['proofs']['single']['invalid_mask_pixels'] == 1
    assert source['proofs']['multi']['invalid_mask_pixels'] == 257
    sources = tmp_path / 'msk-input'; sources.mkdir()
    for name, entry in source['files'].items():
        raw = base64.b64decode(entry['base64'], validate=True)
        assert len(raw) == entry['size_bytes'] and hashlib.sha256(raw).hexdigest() == entry['sha256']
        (sources / name).write_bytes(raw)
    assert (sources / 'with-mask.tif').read_bytes() == (sources / 'without-mask.tif').read_bytes()
    assert fixture.manager_tiff_composition_facts(sources / 'without-mask.tif', masked=False)['mask_verified']
    input_path = sources / 'with-mask.tif'
    dataset = gdal.Open(str(input_path), gdal.GA_Update)
    if fault == 'pixels':
        dataset.GetRasterBand(1).WriteRaster(100, 100, 1, 1, struct.pack('<i', 1), buf_type=gdal.GDT_Int32)
    elif fault == 'mask':
        dataset.GetRasterBand(1).GetMaskBand().WriteRaster(16, 16, 1, 1, bytes([255]))
    elif fault == 'grid':
        dataset.SetGeoTransform((114., .0001, 0., 28., 0., -.0001))
    elif fault == 'nodata':
        dataset.GetRasterBand(1).SetNoDataValue(-1)
    dataset = None
    output = tmp_path / 'msk-result.tif'
    generated = gdal.Translate(str(output), str(input_path), format='COG', creationOptions=['COMPRESS=DEFLATE'])
    generated = None
    raw = output.read_bytes(); fp = 'e' * 64
    key = f'tenant_42/cog/{fp}/msk.cog.tif'
    LocalMinio.objects['infra', 'manager', key] = raw
    request = {'tenant_id': 42, 'fingerprint': fp, 'source_format': 'tiff', 'source_case': 'msk',
               'locator': f'addp-infra://object/manager/{key}?type=object',
               'size_bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}
    fixture.private_json(manager_physical.parent / 'manager-raster-request.json', request)
    if fault:
        with pytest.raises(fixture.FixtureError):
            fixture.manager_worker('verify', manager_physical)
    else:
        proof = fixture.manager_worker('verify', manager_physical)
        assert proof['cog_valid'] and proof['mask_verified'] and proof['grid_verified']
        assert proof['pixels_verified'] == 65536 and proof['invalid_mask_pixels'] == 257
        with pytest.raises(fixture.FixtureError, match='still exists'):
            fixture.manager_worker('deleted', manager_physical)
        del LocalMinio.objects['infra', 'manager', key]
        assert fixture.manager_worker('deleted', manager_physical)['object_deleted']


@pytest.mark.parametrize('fault', [None, 'missing_tfw', 'missing_pam', 'changed_tfw', 'changed_pam', 'pixels', 'nodata'])
def test_manager_tiff_four_member_sidecars_source_and_cog_oracle(manager_physical, tmp_path, fault):
    source = fixture.manager_worker('sidecars-source', manager_physical)
    assert source['primary_bytes_equal'] is True
    assert source['proofs']['single']['source_srid'] is None
    assert source['proofs']['multi']['source_srid'] == 4326
    inputs = tmp_path / 'sidecar-input'; inputs.mkdir()
    assert set(source['files']) == {'without-sidecars.tif', 'with-sidecars.tif', 'with-sidecars.hdr',
                                    'with-sidecars.tfw', 'with-sidecars.tif.aux.xml'}
    for name, entry in source['files'].items():
        raw = base64.b64decode(entry['base64'], validate=True)
        assert len(raw) == entry['size_bytes'] and hashlib.sha256(raw).hexdigest() == entry['sha256']
        (inputs / name).write_bytes(raw)
    main = inputs / 'with-sidecars.tif'
    assert main.read_bytes() == (inputs / 'without-sidecars.tif').read_bytes()
    fixture.manager_tiff_composition_facts(inputs / 'without-sidecars.tif', masked=False, located=False)
    if fault == 'missing_tfw': main.with_suffix('.tfw').unlink()
    elif fault == 'missing_pam': Path(str(main) + '.aux.xml').unlink()
    elif fault == 'changed_tfw': main.with_suffix('.tfw').write_text('0.0002\n0\n0\n-0.0001\n113.00005\n27.99995\n')
    elif fault == 'changed_pam':
        crs = osr.SpatialReference(); crs.ImportFromEPSG(3857)
        Path(str(main) + '.aux.xml').write_text('<PAMDataset><SRS>' + crs.ExportToWkt() + '</SRS></PAMDataset>')
    elif fault in ('pixels', 'nodata'):
        dataset = gdal.Open(str(main), gdal.GA_Update)
        if fault == 'pixels': dataset.GetRasterBand(1).WriteRaster(100, 100, 1, 1, struct.pack('<i', 1), buf_type=gdal.GDT_Int32)
        else: dataset.GetRasterBand(1).SetNoDataValue(-1)
        dataset = None
    output = tmp_path / 'sidecars.cog.tif'
    generated = gdal.Translate(str(output), str(main), format='COG', creationOptions=['COMPRESS=DEFLATE'])
    generated = None
    raw = output.read_bytes(); fp = 'e' * 64
    key = f'tenant_42/cog/{fp}/sidecars.cog.tif'
    LocalMinio.objects['infra', 'manager', key] = raw
    request = {'tenant_id': 42, 'fingerprint': fp, 'source_format': 'tiff', 'source_case': 'sidecars',
               'locator': f'addp-infra://object/manager/{key}?type=object',
               'size_bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}
    fixture.private_json(manager_physical.parent / 'manager-raster-request.json', request)
    if fault:
        with pytest.raises(fixture.FixtureError): fixture.manager_worker('verify', manager_physical)
    else:
        proof = fixture.manager_worker('verify', manager_physical)
        assert proof['pixels_verified'] == 65536 and proof['invalid_mask_pixels'] == 1
        assert proof['cog_valid'] and proof['grid_verified'] and proof['mask_verified']
        original = gdal.Open(str(main)); cog = gdal.Open(str(output))
        assert original.GetRasterBand(1).ReadRaster() == cog.GetRasterBand(1).ReadRaster()
        assert original.GetRasterBand(1).GetMaskBand().ReadRaster() == cog.GetRasterBand(1).GetMaskBand().ReadRaster()
        with pytest.raises(fixture.FixtureError, match='still exists'): fixture.manager_worker('deleted', manager_physical)
        del LocalMinio.objects['infra', 'manager', key]
        assert fixture.manager_worker('deleted', manager_physical)['object_deleted']
