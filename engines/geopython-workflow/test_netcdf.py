"""Independent classic-CDF bytes, not a GDAL round-trip fixture."""
import hashlib
import json
import os
from pathlib import Path
import struct
from unittest.mock import patch

import numpy as np
import pytest

from operators import netcdf
from test_raster_compute import source_plan


@pytest.fixture(scope='session')
def nc4_tools(tmp_path_factory):
    """Compile only private test tools; the standard gate supplies native libraries."""
    from operators import _native_process
    root=Path(__file__).resolve().parent
    work=tmp_path_factory.mktemp('netcdf4-native')
    flags=_native_process.run(['pkg-config','--cflags','--libs','hdf5','netcdf'],capture_output=True,text=True,check=True).stdout.split()
    for name,source,extra in [('preflight',root/'native/netcdf_preflight.c',[]),('fixture',root/'tests/netcdf_fixture.c',['-lhdf5_hl'])]:
        _native_process.run(['cc','-std=c11','-D_POSIX_C_SOURCE=200809L','-Wall','-Wextra','-Werror',str(source),'-o',str(work/name),*flags,*extra],capture_output=True,text=True,check=True)
    return work


def nc4_source(nc4_tools,tmp_path,kind='int32'):
    from operators import _native_process
    path=tmp_path/'input.nc'
    _native_process.run([str(nc4_tools/'fixture'),'create',str(path),kind],capture_output=True,text=True,check=True,timeout=30)
    return path


@pytest.mark.parametrize('kind',['int32','int64','uint64','contiguous','classic_model','projected'])
def test_netcdf4_composition_and_raw_windows(nc4_tools,tmp_path,monkeypatch,kind):
    from operators import _native_process
    path=nc4_source(nc4_tools,tmp_path,kind)
    completed=_native_process.run([str(nc4_tools/'preflight'),str(path)],capture_output=True,text=True,timeout=30)
    assert completed.returncode==0,completed.stderr
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    original=path.read_bytes();plan=source_plan(path,'netcdf');report=netcdf.inspect(plan)
    assert report['format_info']['encoding']=='NetCDF-4'
    assert report['format_info']['composition']=={'profile':'root_numeric_v1','complete':True}
    variable = next(c['native'] for c in report['container']['children'] if c['name'] == '/temperature')
    assert variable['preview']['view'] == ('projected_map' if kind == 'projected' else 'index_heatmap')
    for layer in (0,1):
        result=netcdf.read_slice(plan,report['format_info']['source_version'],dict(variable='/temperature',indices=[layer],x=0,y=0,width=4,height=3))
        base=9007199254740993 if kind=='int64' else 18446744073709551580 if kind=='uint64' else 0
        fill='18446744073709551615' if kind=='uint64' else '-9999'
        assert result['values']==[[fill if layer==0 and y==1 and x==2 else str(base+layer*12+y*4+x) for x in range(4)] for y in range(3)]
        assert result['valid']==[[not(layer==0 and y==1 and x==2) for x in range(4)] for y in range(3)]
        if kind=='projected':assert result['spatial']['transform']==[499995.,10.,0.,2999995.,0.,10.]
        else:assert result['spatial'] is None
        assert result['variable']['attributes']['scale_factor']['values']==['0.5']
    assert path.read_bytes()==original


@pytest.mark.parametrize('mode',['backref_i32le','backref_i32be','backref_u32le','backref_u32be'])
def test_netcdf4_reverse_reference_integer_encoding(nc4_tools,tmp_path,monkeypatch,mode):
    from operators import _native_process
    path=nc4_source(nc4_tools,tmp_path)
    _native_process.run([str(nc4_tools/'fixture'),mode,str(path)],capture_output=True,text=True,check=True,timeout=30)
    checked=_native_process.run([str(nc4_tools/'preflight'),str(path)],capture_output=True,text=True,timeout=30)
    assert checked.returncode==0,checked.stderr
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    plan=source_plan(path,'netcdf');info=netcdf.inspect(plan)
    result=netcdf.read_slice(plan,info['format_info']['source_version'],dict(variable='/temperature',indices=[0],x=0,y=0,width=4,height=3))
    assert result['values']==[['0','1','2','3'],['4','5','-9999','7'],['8','9','10','11']]
    assert result['valid']==[[True]*4,[True,True,False,True],[True]*4]


@pytest.mark.parametrize('mode',['external_link','soft_link','alias','group','reference_attr','external_raw','virtual',
    'unknown_filter','oversized_chunk','missing_dimensions','missing_backrefs','wrong_dimid','dangling_dimension',
    'vlen_text_attribute','oversized_attribute','compound','enum','vlen','multiple_scales','wrong_backref','duplicate_backrefs',
    'backref_negative','backref_overflow','backref_i64','backref_float'])
def test_netcdf4_rejects_incomplete_composition_before_gdal(nc4_tools,tmp_path,monkeypatch,mode):
    from operators import _native_process
    path=nc4_source(nc4_tools,tmp_path)
    _native_process.run([str(nc4_tools/'fixture'),mode,str(path),str(tmp_path/'absent')],capture_output=True,text=True,check=True,timeout=30)
    completed=_native_process.run([str(nc4_tools/'preflight'),str(path)],capture_output=True,text=True,timeout=30)
    assert completed.returncode==1 and not completed.stdout and 'profile rejected' in completed.stderr,completed.stderr
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    with patch.object(netcdf.gdal,'OpenEx') as opened:
        with pytest.raises(ValueError):netcdf.inspect(source_plan(path,'netcdf'))
        opened.assert_not_called()


def test_netcdf4_gdal_created_product_smoke(nc4_tools,tmp_path,monkeypatch):
    from osgeo import gdal
    path=tmp_path/'gdal-created.nc'
    ds=gdal.GetDriverByName('netCDF').CreateMultiDimensional(str(path),options=['FORMAT=NC4'])
    root=ds.GetRootGroup();y=root.CreateDimension('y','','',2);x=root.CreateDimension('x','','',3)
    grid=root.CreateMDArray('grid',[y,x],gdal.ExtendedDataType.Create(gdal.GDT_Int32))
    grid.Write(np.arange(6,dtype=np.int32).reshape(2,3))
    grid=None;x=None;y=None;root=None;ds=None
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    plan=source_plan(path,'netcdf');report=netcdf.inspect(plan)
    sliced=netcdf.read_slice(plan,report['format_info']['source_version'],dict(variable='/grid',indices=[],x=0,y=0,width=3,height=2))
    assert sliced['values']==[['0','1','2'],['3','4','5']] and sliced['valid']==[[True]*3]*2


def test_netcdf4_native_dispatch_drift_and_cleanup(nc4_tools,tmp_path,monkeypatch):
    from operators import get_operator
    path=nc4_source(nc4_tools,tmp_path,'uint64');private=tmp_path/'private';private.mkdir()
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    monkeypatch.setenv('TMPDIR',str(private));monkeypatch.setenv('HDF5_DRIVER','untrusted-driver')
    monkeypatch.setenv('HDF5_VOL_CONNECTOR','untrusted-connector')
    original=path.read_bytes();plan=source_plan(path,'netcdf')
    info=get_operator('netcdf.inspect')(access_plan=plan)
    selection=dict(variable='/temperature',indices=[0],x=0,y=0,width=4,height=3)
    result=get_operator('netcdf.read_slice')(access_plan=plan,source_version=info['format_info']['source_version'],selection=selection)
    assert result['values'][1][2]=='18446744073709551615' and result['valid'][1][2] is False
    path.write_bytes(original[:-1]+bytes([original[-1]^1]))
    changed=get_operator('netcdf.read_slice')(access_plan=plan,source_version=info['format_info']['source_version'],selection=selection)
    assert changed['error_code']=='NETCDF_SOURCE_CHANGED'
    path.write_bytes(original)
    assert not list(private.iterdir())


def test_netcdf4_missing_checker_fails_closed_without_gdal(nc4_tools,tmp_path,monkeypatch):
    path=nc4_source(nc4_tools,tmp_path)
    monkeypatch.delenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',raising=False)
    with patch.object(netcdf.gdal,'OpenEx') as opened:
        with pytest.raises(ValueError,match='checker is unavailable'):netcdf.inspect(source_plan(path,'netcdf'))
        opened.assert_not_called()


@pytest.mark.parametrize('kind',['float32','float64'])
def test_netcdf4_floating_values_and_nan_mask(nc4_tools,tmp_path,monkeypatch,kind):
    path=nc4_source(nc4_tools,tmp_path,kind)
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    plan=source_plan(path,'netcdf');info=netcdf.inspect(plan)
    result=netcdf.read_slice(plan,info['format_info']['source_version'],dict(variable='/temperature',indices=[0],x=0,y=0,width=4,height=3))
    assert result['variable']['type']==('Float32' if kind=='float32' else 'Float64')
    assert result['values']==[['0.25','1.25','2.25','NaN'],['4.25','5.25','-9999.0','7.25'],['8.25','9.25','10.25','11.25']]
    assert result['valid']==[[True,True,True,False],[True,True,False,True],[True]*4]


@pytest.mark.parametrize('change',[{'complete':1},{'complete':False},{'profile':'unproved'},{'schema':'unknown'},{'extra':True}])
def test_netcdf4_incomplete_checker_proof_never_reaches_gdal(nc4_tools,tmp_path,monkeypatch,change):
    from types import SimpleNamespace
    path=nc4_source(nc4_tools,tmp_path)
    monkeypatch.setenv('GEOPYTHON_NETCDF_PREFLIGHT_BIN',str(nc4_tools/'preflight'))
    proof=dict(schema='addp.netcdf4.composition/v1',profile='root_numeric_v1',complete=True);proof.update(change)
    with patch.object(netcdf._native_process,'run',return_value=SimpleNamespace(returncode=0,stdout=json.dumps(proof))):
        with patch.object(netcdf.gdal,'OpenEx') as opened:
            with pytest.raises(ValueError,match='evidence is incomplete'):netcdf.inspect(source_plan(path,'netcdf'))
            opened.assert_not_called()


def classic_dataset(path, dimensions, variables, version=1, global_attributes=()):
    wide = version == 5
    number = lambda n: struct.pack('>Q' if wide else '>I', n)
    word = lambda n: struct.pack('>I', n)
    types = {1:'b',3:'h',4:'i',5:'f',6:'d',7:'B',8:'H',9:'I',10:'q',11:'Q'}
    def text(s):
        raw=s.encode();return number(len(raw))+raw+b'\0'*((-len(raw))%4)
    def attrs(items):
        if not items:return word(0)+number(0)
        out=word(12)+number(len(items))
        for name,kind,value in items:
            raw=value.encode() if kind==2 else struct.pack('>'+types[kind]*len(value),*value)
            count=len(raw) if kind==2 else len(value)
            out+=text(name)+word(kind)+number(count)+raw+b'\0'*((-len(raw))%4)
        return out
    data=[]
    for variable in variables:
        raw=struct.pack('>'+types[variable['type']]*len(variable['values']),*variable['values'])
        data.append(raw+b'\0'*((-len(raw))%4))
    def header(begins):
        out=(b'CDF'+bytes([version])+number(0)+word(10)+number(len(dimensions))
             +b''.join(text(name)+number(size) for name,size in dimensions)+attrs(global_attributes)+word(11)+number(len(variables)))
        for v,raw,begin in zip(variables,data,begins):
            out+=(text(v['name'])+number(len(v['dims']))+b''.join(number(i) for i in v['dims'])+attrs(v.get('attrs',()))
                +word(v['type'])+number(len(raw))+(struct.pack('>Q',begin) if version in (2,5) else word(begin)))
        return out
    initial=header([0]*len(variables));begins=[];position=len(initial)
    for raw in data:begins.append(position);position+=len(raw)
    path.write_bytes(header(begins)+b''.join(data))


def classic_fixture(path, version=1, values=None):
    values=list(range(24)) if values is None else list(values);values[6]=-9999
    kind=10 if version==5 else 4
    classic_dataset(path,[('time',2),('y',3),('x',4)],
        [dict(name='temperature',type=kind,dims=[0,1,2],values=values,attrs=[('_FillValue',kind,[-9999]),('units',2,'K')])],
        version,[('title',2,'synthetic classic grid')])
    return np.array(values).reshape(2,3,4)


def test_classic_native_slice_works_without_unrelated_operators(tmp_path, monkeypatch):
    # Only the isolated process sees this guard. A package-wide registration
    # would load the unrelated table and geometry operators on every read.
    path = tmp_path / "source.nc"
    classic_fixture(path)
    for name in ("pandas", "numpy"):
        (tmp_path / f"{name}.py").write_text("raise ImportError('not part of NetCDF slicing')\n")
    monkeypatch.setenv("PYTHONPATH", str(tmp_path) + os.pathsep + os.environ.get("PYTHONPATH", ""))
    result = netcdf.OPERATORS["netcdf.read_slice"]["function"](
        access_plan=source_plan(path, "netcdf"),
        source_version="sha256:" + hashlib.sha256(path.read_bytes()).hexdigest(),
        selection=dict(variable="/temperature", indices=[1], x=0, y=0, width=1, height=1),
    )
    assert result["values"] == [["12"]]
    assert result["valid"] == [[True]]


@pytest.mark.parametrize("raw", [None, bytes(7), bytes(9)])
def test_netcdf_rejects_incomplete_or_oversized_native_buffer(tmp_path, monkeypatch, raw):
    from osgeo import gdal

    path = tmp_path / "source.nc"
    classic_fixture(path)
    plan = source_plan(path, "netcdf")
    version = netcdf.inspect(plan)["format_info"]["source_version"]
    monkeypatch.setattr(gdal.MDArray, "Read", lambda *args, **kwargs: raw)
    with pytest.raises(ValueError, match="incomplete NetCDF numeric storage"):
        netcdf.read_slice(plan, version, dict(variable="/temperature", indices=[1], x=0, y=0, width=2, height=1))


@pytest.mark.parametrize('version',[1,2,5])
def test_classic_metadata_and_exact_slice(tmp_path,version):
    path=tmp_path/'input.nc'
    expected=classic_fixture(path,version, [9007199254740993+i for i in range(24)] if version==5 else None)
    original=path.read_bytes()
    with patch('operators.netcdf.tempfile.TemporaryDirectory', wraps=netcdf.tempfile.TemporaryDirectory) as temporary:
        report=netcdf.inspect(source_plan(path,'netcdf'))
        assert report['format_info']['source_version']=='sha256:'+hashlib.sha256(original).hexdigest()
        assert report['format_info']['encoding']==f'CDF-{version}'
        assert report['container']['child_count']==1
        variable=report['container']['children'][0]['native']
        assert variable['name']=='/temperature' and variable['slice_supported'] is True
        assert variable['type']==('Int64' if version==5 else 'Int32')
        assert [(d['name'],d['size']) for d in variable['dimensions']]==[('/time','2'),('/y','3'),('/x','4')]
        selection={'variable':'/temperature','indices':[0],'x':1,'y':1,'width':3,'height':2}
        result=netcdf.read_slice(source_plan(path,'netcdf'),report['format_info']['source_version'],selection)
        assert result['values']==[[str(int(v)) for v in row] for row in expected[0,1:,1:]]
        assert result['valid']==[[True,False,True],[True,True,True]]
        assert result['spatial'] is None and result['value_mode']=='raw_storage'
        selection['indices']=[1]
        result2=netcdf.read_slice(source_plan(path,'netcdf'),report['format_info']['source_version'],selection)
        assert result2['values']==[[str(int(v)) for v in row] for row in expected[1,1:,1:]]
        assert result2['valid']==[[True]*3]*2
    assert path.read_bytes()==original


@pytest.mark.parametrize('change',[
 {'variable':'NETCDF:/etc/passwd:secret'}, {'indices':[]}, {'indices':[2]}, {'indices':[False]},
 {'x':-1}, {'x':4}, {'y':3}, {'width':0}, {'width':129}, {'height':3}, {'extra':1}, {'axes':['/x','/x']}, {'axes':['/missing','/x']}, {'axes':None},
])
def test_classic_rejects_invalid_selection(tmp_path,change):
    path=tmp_path/'input.nc';classic_fixture(path);plan=source_plan(path,'netcdf');version=netcdf.inspect(plan)['format_info']['source_version']
    selection={'variable':'/temperature','indices':[0],'x':1,'y':1,'width':3,'height':2};selection.update(change)
    with pytest.raises(ValueError):netcdf.read_slice(plan,version,selection)


def test_classic_source_drift_and_no_sidecar_authority(tmp_path):
    path=tmp_path/'input.nc';classic_fixture(path);plan=source_plan(path,'netcdf');version=netcdf.inspect(plan)['format_info']['source_version']
    path.with_suffix('.nc.aux.xml').write_text('<PAMDataset><SRS>EPSG:4326</SRS></PAMDataset>')
    selection={'variable':'/temperature','indices':[0],'x':0,'y':0,'width':4,'height':3}
    assert netcdf.read_slice(plan,version,selection)['spatial'] is None
    classic_fixture(path,values=list(range(100,124)))
    with pytest.raises(netcdf.SourceChanged):netcdf.read_slice(plan,version,selection)


@pytest.mark.parametrize('raw',[b'\x89HDF\r\n\x1a\n',b'CDF\x03',b'CDF\x01',b'not netcdf'])
def test_non_classic_and_truncation_rejected_before_native(tmp_path,raw):
    path=tmp_path/'invalid.nc';path.write_bytes(raw)
    with pytest.raises((ValueError,RuntimeError)):netcdf.inspect(source_plan(path,'netcdf'))


def test_snapshot_byte_budget_and_cleanup(tmp_path,monkeypatch):
    path=tmp_path/'input.nc';classic_fixture(path);before=path.read_bytes();monkeypatch.setattr(netcdf,'MAX_BYTES',len(before)-1)
    with pytest.raises(ValueError,match='budget'):netcdf.inspect(source_plan(path,'netcdf'))
    assert path.read_bytes()==before


def test_explicit_crs_regular_axes_and_nonlinear_unknown(tmp_path):
    from osgeo import osr
    reference=osr.SpatialReference();reference.ImportFromEPSG(32650)
    variables=[
      dict(name='temperature',type=4,dims=[0,1],values=list(range(12)),attrs=[('grid_mapping',2,'crs'),('scale_factor',6,[.5]),('add_offset',6,[273.15])]),
      dict(name='y',type=6,dims=[0],values=[3000000.,3000010.,3000020.],attrs=[('axis',2,'Y'),('standard_name',2,'projection_y_coordinate'),('units',2,'m')]),
      dict(name='x',type=6,dims=[1],values=[500000.,500010.,500020.,500030.],attrs=[('axis',2,'X'),('standard_name',2,'projection_x_coordinate'),('units',2,'m')]),
      dict(name='crs',type=4,dims=[],values=[0],attrs=[('spatial_ref',2,reference.ExportToWkt()),('grid_mapping_name',2,'transverse_mercator')]),
    ]
    path=tmp_path/'grid.nc';classic_dataset(path,[('y',3),('x',4)],variables)
    plan=source_plan(path,'netcdf');report=netcdf.inspect(plan)
    selection=dict(variable='/temperature',indices=[],x=1,y=1,width=2,height=2)
    result=netcdf.read_slice(plan,report['format_info']['source_version'],selection)
    assert result['values']==[['5','6'],['9','10']]
    assert result['variable']['attributes']['scale_factor']['values']==['0.5']
    assert result['spatial']['transform']==[500005.,10.,0.,3000005.,0.,10.]
    assert result['spatial']['footprint']['geometry']['type']=='Polygon'
    variables[2]['values']=[500000.,500010.,500021.,500030.]
    classic_dataset(path,[('y',3),('x',4)],variables)
    version=netcdf.inspect(plan)['format_info']['source_version']
    assert netcdf.read_slice(plan,version,selection)['spatial'] is None
    variables[2]['values']=[500000.,500010.,500020.,500030.]
    variables[3]['attrs']=[]
    classic_dataset(path,[('y',3),('x',4)],variables)
    version=netcdf.inspect(plan)['format_info']['source_version']
    assert netcdf.read_slice(plan,version,selection)['spatial'] is None
    variables[3]['attrs']=[('spatial_ref',2,reference.ExportToWkt())]
    # An invalid coordinate cannot authorize location; it does not change the
    # separately preserved data-variable values/mask.
    for declaration in [('_FillValue',6,[3000010.]), ('valid_min',6,[float('nan')])]:
        variables[1]['attrs'].append(declaration)
        classic_dataset(path,[('y',3),('x',4)],variables)
        version=netcdf.inspect(plan)['format_info']['source_version']
        result=netcdf.read_slice(plan,version,selection)
        assert result['spatial'] is None
        assert result['values']==[['5','6'],['9','10']]
        assert result['valid']==[[True,True],[True,True]]
        variables[1]['attrs'].pop()


def test_cdf5_uint64_mask_and_value_are_exact(tmp_path):
    path=tmp_path/'uint.nc';blank=18446744073709551615
    values=[9007199254740993,18446744073709551614,blank,1]
    classic_dataset(path,[('y',2),('x',2)],[dict(name='count',type=11,dims=[0,1],values=values,attrs=[('_FillValue',11,[blank])])],version=5)
    plan=source_plan(path,'netcdf');report=netcdf.inspect(plan)
    result=netcdf.read_slice(plan,report['format_info']['source_version'],dict(variable='/count',indices=[],x=0,y=0,width=2,height=2))
    assert result['values']==[[str(v) for v in values[:2]],[str(v) for v in values[2:]]]
    assert result['valid']==[[True,True],[False,True]]
    assert result['variable']['attributes']['_FillValue']['values']==[str(blank)]


def test_native_operator_dispatch_and_temporary_files_are_cleaned(tmp_path,monkeypatch):
    from operators import get_operator
    isolated = tmp_path/'native-tmp';isolated.mkdir();monkeypatch.setenv('TMPDIR', str(isolated))
    path=tmp_path/'source.nc';classic_fixture(path);plan=source_plan(path,'netcdf')
    report=get_operator('netcdf.inspect')(access_plan=plan)
    assert report['format_info']['scan_complete'] is True
    result=get_operator('netcdf.read_slice')(access_plan=plan,source_version=report['format_info']['source_version'],selection=dict(variable='/temperature',indices=[1],x=0,y=0,width=4,height=3))
    assert result['values'][0]==['12','13','14','15']
    assert result['valid']==[[True]*4]*3
    assert not list(isolated.iterdir())


def test_hosted_independent_classic_sources_match_native_and_exact_oracle(tmp_path):
    import importlib.util
    module_path=Path(__file__).resolve().parents[2]/'business/scripts/online-netcdf-fixture.py'
    spec=importlib.util.spec_from_file_location('netcdf_online_fixture',module_path);fixture=importlib.util.module_from_spec(spec);spec.loader.exec_module(fixture)
    for source in fixture.sources():
        path=tmp_path/source['name'];path.write_bytes(fixture.source_bytes(source))
        plan=source_plan(path,'netcdf');report=netcdf.inspect(plan)
        assert len(report['container']['children'])==(5 if source['projected'] else 2)
        for layer in (0,1):
            result=netcdf.read_slice(plan,report['format_info']['source_version'],dict(variable='/temperature',indices=[layer],x=0,y=0,width=4,height=3))
            assert result['values']==fixture.expected_values(source,layer)
            assert result['valid']==[[not(layer==0 and y==1 and x==2) for x in range(4)] for y in range(3)]
            assert (result['spatial'] is not None)==source['projected']


def test_netcdf_float_fill_nan_and_valid_range_preserve_raw_mask(tmp_path):
    path=tmp_path/'float.nc'
    classic_dataset(path,[('y',2),('x',3)],[dict(name='values',type=6,dims=[0,1],values=[float('nan'),1.25,-9,10,11,0],attrs=[('_FillValue',6,[float('nan')]),('valid_range',6,[0,10]),('scale_factor',6,[.5])])])
    plan=source_plan(path,'netcdf');version=netcdf.inspect(plan)['format_info']['source_version']
    result=netcdf.read_slice(plan,version,dict(variable='/values',indices=[],x=0,y=0,width=3,height=2))
    assert result['values']==[['NaN','1.25','-9.0'],['10.0','11.0','0.0']]
    assert result['valid']==[[False,True,False],[True,False,True]]


def test_netcdf_native_invalid_selection_returns_stable_rejection(tmp_path):
    from operators import get_operator
    path=tmp_path/'source.nc';classic_fixture(path);plan=source_plan(path,'netcdf')
    version=netcdf.inspect(plan)['format_info']['source_version']
    result=get_operator('netcdf.read_slice')(access_plan=plan,source_version=version,selection=dict(variable='/temperature',indices=[2],x=0,y=0,width=4,height=3))
    assert result['error_code']=='NETCDF_SLICE_INVALID'


def test_int64_attributes_use_the_existing_raw_api_not_newer_helpers(tmp_path, monkeypatch):
    from osgeo import gdal
    # GDAL 3.8.4 has ReadAsRaw, but no Attribute.ReadAsInt64Array.
    monkeypatch.delattr(gdal.Attribute, 'ReadAsInt64Array', raising=False)
    path = tmp_path / 'int64-attribute.nc'
    classic_fixture(path, version=5)
    result = netcdf.inspect(source_plan(path, 'netcdf'))
    attribute = result['container']['children'][0]['native']['attributes']['_FillValue']
    assert attribute == {'type': 'Int64', 'values': ['-9999']}


def test_numeric_attribute_storage_values_do_not_use_string_or_double_conversion(tmp_path, monkeypatch):
    from osgeo import gdal
    original_strings = gdal.Attribute.ReadAsStringArray
    def strings_only(attribute, *args, **kwargs):
        assert attribute.GetDataType().GetClass() == gdal.GEDTC_STRING
        return original_strings(attribute, *args, **kwargs)
    def forbidden(*args, **kwargs):
        raise AssertionError('numeric attributes must use their declared native storage type')
    monkeypatch.setattr(gdal.Attribute, 'ReadAsStringArray', strings_only)
    monkeypatch.setattr(gdal.Attribute, 'ReadAsDoubleArray', forbidden)
    monkeypatch.setattr(gdal.Attribute, 'ReadAsInt64Array', forbidden, raising=False)
    cases = [(1, [-128, 127]), (3, [-32768, 32767]), (4, [-2147483648, 2147483647]),
             (5, [-1.25, .5]), (6, [-273.15, .5]), (7, [0, 255]),
             (8, [0, 65535]), (9, [0, 4294967295]),
             (10, [-9223372036854775808, 9223372036854775807]),
             (11, [9007199254740993, 18446744073709551615])]
    attrs = [(f'number{kind}', kind, values) for kind, values in cases]
    path = tmp_path / 'typed-attributes.nc'
    classic_dataset(path, [('y', 2), ('x', 2)],
                    [dict(name='data', type=4, dims=[0, 1], values=[0, 1, 2, 3],
                          attrs=[('units', 2, 'K')])], version=5, global_attributes=attrs)
    report = netcdf.inspect(source_plan(path, 'netcdf'))
    for kind, values in cases:
        assert report['format_info']['attributes'][f'number{kind}']['values'] == [str(v) for v in values]


def _read_mask_fixture(path, kind, values, attrs, version=5):
    classic_dataset(path, [('y', 2), ('x', len(values) // 2)],
                    [dict(name='data', type=kind, dims=[0, 1], values=values, attrs=attrs)], version=version)
    plan = source_plan(path, 'netcdf')
    report = netcdf.inspect(plan)
    return netcdf.read_slice(plan, report['format_info']['source_version'],
                             dict(variable='/data', indices=[], x=0, y=0, width=len(values) // 2, height=2))


@pytest.mark.parametrize('kind,values,fill', [
    (1, [-128, -127, 126, 127], -128),
    (3, [-32768, -32767, 32766, 32767], -32768),
    (4, [-2147483648, -2147483647, 2147483646, 2147483647], -2147483648),
    (5, [-1.25, -.5, .5, 1.25], -1.25),
    (6, [-1.25, -.5, .5, 1.25], -1.25),
    (7, [0, 1, 254, 255], 0),
    (8, [0, 1, 65534, 65535], 0),
    (9, [0, 1, 4294967294, 4294967295], 0),
    (10, [-9223372036854775808, -9223372036854775807, 9007199254740993, 9223372036854775807], -9223372036854775808),
    (11, [18446744073709551615, 18446744073709551614, 9007199254740993, 0], 18446744073709551615),
])
def test_native_mask_uses_exact_storage_without_gdal_mask(tmp_path, monkeypatch, kind, values, fill):
    from osgeo import gdal
    def forbidden(*args, **kwargs):
        raise AssertionError('NetCDF masks must use one native-type implementation, not GDAL GetMask')
    monkeypatch.setattr(gdal.MDArray, 'GetMask', forbidden)
    result = _read_mask_fixture(tmp_path / 'mask.nc', kind, values, [('_FillValue', kind, [fill])])
    assert result['values'] == [[str(v) for v in values[:2]], [str(v) for v in values[2:]]]
    assert result['valid'] == [[False, True], [True, True]]


@pytest.mark.parametrize('kind,base', [(10, -9007199254740996), (10, 9007199254740992), (11, 18446744073709551610)])
@pytest.mark.parametrize('range_style', ['valid_range', 'min_max'])
def test_native_mask_large_integer_bounds_and_multiple_missing_values(tmp_path, kind, base, range_style):
    values = [base + i for i in range(6)]
    bounds = [('valid_range', kind, [base + 1, base + 4])] if range_style == 'valid_range' else [
        ('valid_min', kind, [base + 1]), ('valid_max', kind, [base + 4])]
    result = _read_mask_fixture(tmp_path / 'range.nc', kind, values,
                               bounds + [('missing_value', kind, [base + 2, base + 3])])
    assert result['values'] == [[str(v) for v in values[:3]], [str(v) for v in values[3:]]]
    assert result['valid'] == [[False, True, False], [False, True, False]]


@pytest.mark.parametrize('version', [1, 2, 5])
def test_native_mask_float_nan_infinity_raw_scale_and_exact_window(tmp_path, version):
    values = [float('nan'), -9., -1., 0., 1., 2., float('inf'), -float('inf')]
    result = _read_mask_fixture(tmp_path / 'float-mask.nc', 6, values,
                               [('missing_value', 6, [-9., 1.]), ('valid_range', 6, [-1., 2.]),
                                ('scale_factor', 6, [.5]), ('add_offset', 6, [100.])], version)
    assert result['values'] == [['NaN', '-9.0', '-1.0', '0.0'], ['1.0', '2.0', 'Infinity', '-Infinity']]
    assert result['valid'] == [[False, False, True, True], [False, True, False, False]]
    path = tmp_path / 'float-mask.nc';plan = source_plan(path, 'netcdf')
    result = netcdf.read_slice(plan, result['source_version'], dict(variable='/data', indices=[], x=2, y=0, width=2, height=2))
    assert result['values'] == [['-1.0', '0.0'], ['Infinity', '-Infinity']]
    assert result['valid'] == [[True, True], [False, False]]


@pytest.mark.parametrize('attrs', [
    [('_FillValue', 4, [1, 2])],
    [('missing_value', 2, 'not-a-number')], [('valid_min', 4, [0, 1])],
    [('valid_range', 4, [0])], [('valid_range', 4, [3, 1])],
    [('valid_min', 4, [3]), ('valid_max', 4, [1])],
    [('valid_range', 4, [0, 3]), ('valid_min', 4, [1])],
    [('valid_range', 4, [0, 3]), ('valid_max', 4, [2])],
    [('valid_min', 6, [float('nan')])],
])
def test_native_mask_rejects_ambiguous_declarations(tmp_path, attrs):
    with pytest.raises(ValueError, match='mask'):
        _read_mask_fixture(tmp_path / 'bad-mask.nc', 4, [0, 1, 2, 3], attrs)


@pytest.mark.parametrize('name', ['_FillValue', 'missing_value', 'valid_min', 'valid_max', 'valid_range'])
def test_native_mask_rejects_empty_attribute_descriptors(name):
    # GDAL exposes a zero-length numeric NetCDF attribute as scalar rather
    # than preserving its length. This only proves our descriptor validation,
    # not detection of that malformed source encoding via the GDAL API.
    with pytest.raises(ValueError, match='mask'):
        netcdf._valid_mask(np.array([[0, 1]]), {name: {'type': 'Int32', 'values': []}})


def test_native_mask_exact_mixed_numeric_declarations_do_not_coerce(tmp_path):
    # Exact mathematical comparison; casting this Float64 marker to Float32
    # would discard a real value. Integers must likewise never pass via double.
    result = _read_mask_fixture(tmp_path / 'mixed.nc', 5, [.1, .5, 1., 2.], [('missing_value', 6, [.1])])
    assert result['valid'] == [[True, True], [True, True]]
    result = _read_mask_fixture(tmp_path / 'int-mixed.nc', 10, [9007199254740992, 9007199254740993, 0, 1],
                               [('missing_value', 6, [9007199254740992.])])
    assert result['valid'] == [[False, True], [True, True]]


def test_native_mask_does_not_guess_undeclared_fill_or_mask_infinities(tmp_path):
    result = _read_mask_fixture(tmp_path / 'no-fill.nc', 11, [18446744073709551615, 0, 1, 2], [])
    assert result['valid'] == [[True, True], [True, True]]
    result = _read_mask_fixture(tmp_path / 'infinities.nc', 6, [float('nan'), float('inf'), -float('inf'), 0.], [])
    assert result['valid'] == [[False, True], [True, True]]


def test_native_mask_coordinate_axes_share_the_same_implementation(tmp_path, monkeypatch):
    from osgeo import gdal
    def forbidden(*args, **kwargs):
        raise AssertionError('coordinate axes cannot use a second mask implementation')
    monkeypatch.setattr(gdal.MDArray, 'GetMask', forbidden)
    test_explicit_crs_regular_axes_and_nonlinear_unknown(tmp_path)


def test_variable_preview_uses_bound_coordinates_and_quantity(tmp_path):
    path = tmp_path / 'unnamed.nc'
    dimensions = [('lon', 4), ('depth', 2), ('lat', 3)]
    variables = [
        dict(name='lon', type=5, dims=[0], values=[90, 0, -90, -180], attrs=[('units', 2, 'degrees_east')]),
        dict(name='depth', type=5, dims=[1], values=[400, 400.01], attrs=[('units', 2, 'km_downward')]),
        dict(name='lat', type=5, dims=[2], values=[-90, 0, 90], attrs=[('units', 2, 'degrees_north')]),
        dict(name='anomaly', type=5, dims=[0, 1, 2], values=list(range(24)), attrs=[('units', 2, 'dvs, (%), relative to PREM')]),
        dict(name='temperature', type=5, dims=[0, 1, 2], values=list(range(24)), attrs=[('units', 2, 'degrees_celsius')]),
    ]

    def views():
        classic_dataset(path, dimensions, variables)
        children = netcdf.inspect(source_plan(path, 'netcdf'))['container']['children']
        return {c['name']: c['native']['preview'] for c in children if 'preview' in c['native']}

    profiles = views()
    assert profiles == {
        '/anomaly': {'view': 'mantle_sections', 'axis_roles': ['longitude', 'depth', 'latitude']},
        '/temperature': {'view': 'geographic_map', 'axis_roles': ['longitude', 'depth', 'latitude']},
    }
    plan = source_plan(path, 'netcdf')
    version = netcdf.inspect(plan)['format_info']['source_version']
    selection = dict(variable='/anomaly', axes=['/lat', '/lon'], strides=[2, 2],
                     indices=[1], x=0, y=0, width=2, height=2)
    result = netcdf.read_slice(plan, version, selection)
    assert result['values'] == [['3.0', '15.0'], ['5.0', '17.0']]
    assert result['globe']['batch_supported'] is True
    assert result['globe']['latitude'] == [-90, 0, 90]
    assert result['globe']['longitude'] == [90, 0, -90, -180]
    assert result['globe']['depth'][1] == float(np.float32(400.01))
    zonal = netcdf.read_slice(plan, version, {**selection, 'axes': ['/depth', '/lon'],
                                             'strides': [1, 2], 'indices': [1]})
    meridional = netcdf.read_slice(plan, version, {**selection, 'axes': ['/depth', '/lat'],
                                                  'strides': [1, 2], 'indices': [2]})
    assert zonal['values'] == [['1.0', '13.0'], ['4.0', '16.0']]
    assert meridional['values'] == [['12.0', '14.0'], ['15.0', '17.0']]
    assert zonal['globe'] == meridional['globe'] == result['globe']
    curtain = dict(variable='/anomaly', curtain={'depth_indices': [1, 0],
                                                 'columns': [[1, 0], [2, 2], [0, 3], [1, 0]]})
    wall = netcdf.read_slice(plan, version, curtain)
    assert wall['selection'] == curtain
    assert wall['values'] == [['4.0', '17.0', '21.0', '4.0'], ['1.0', '14.0', '18.0', '1.0']]
    assert all(all(row) for row in wall['valid'])
    assert 'globe' not in wall and wall['spatial'] is None
    batch = {'batch': [selection, curtain, zonal['selection'], meridional['selection']]}
    with patch.object(netcdf, 'stage_source_file', wraps=netcdf.stage_source_file) as stage, \
            patch.object(netcdf, '_preview_profiles', wraps=netcdf._preview_profiles) as profiles_read:
        assert netcdf.read_slice(plan, version, batch) == {
            'format': 'netcdf', 'schema_version': 'gdal.netcdf.batch/v1',
            'source_version': version, 'slices': [result, wall, zonal, meridional]}
        assert stage.call_count == profiles_read.call_count == 1
    with pytest.raises(netcdf.SourceChanged):
        netcdf.read_slice(plan, 'sha256:' + '0' * 64, batch)
    with patch.object(netcdf, 'stage_source_file') as stage:
        for invalid in [[], [selection], [selection] * 5, [selection, batch],
                        [selection, dict(selection, variable='/temperature')],
                        [dict(selection, width=64, height=64)] * 4]:
            with pytest.raises(netcdf.SliceSelectionError):
                netcdf.read_slice(plan, version, {'batch': invalid})
        stage.assert_not_called()
    with pytest.raises(netcdf.SliceSelectionError):
        netcdf.read_slice(plan, version, {'batch': [selection, dict(selection, y=99)]})
    for change in [{'depth_indices': [0, 0]}, {'depth_indices': [0, 2]},
                   {'columns': [[0, 0], [1, 4], [1, 2]]}, {'columns': [[0, 0], [1, 0]]}]:
        with pytest.raises(netcdf.SliceSelectionError):
            netcdf.read_slice(plan, version, {**curtain, 'curtain': {**curtain['curtain'], **change}})
    with pytest.raises(netcdf.SliceSelectionError):
        netcdf.read_slice(plan, version, {**curtain, 'variable': '/temperature'})

    for change in [{'variable': '/temperature'}, {'axes': ['/lon', '/lat']},
                   {'width': 3}, {'strides': [0, 1]}, {'strides': None}]:
        with pytest.raises(netcdf.SliceSelectionError):
            netcdf.read_slice(plan, version, {**selection, **change})
    dimensions.append(('t', 1))
    variables.append(dict(name='series', type=5, dims=[3, 0, 1, 2], values=list(range(24)),
                          attrs=[('units', 2, 'dvs, (%), relative to PREM')]))
    assert views()['/series']['view'] == 'geographic_map'
    variables[3]['attrs'].append(('scale_factor', 5, [0.1]))
    assert views()['/anomaly']['view'] == 'geographic_map'
    variables[3]['attrs'].pop()
    variables[0]['values'] = [-180, -60, 60, 180]
    assert views()['/anomaly']['view'] == 'geographic_map'
    variables[0]['values'] = [0, 1, 2, 3]
    assert views()['/anomaly']['view'] == 'geographic_map'
    variables[2]['attrs'].append(('axis', 2, 'X'))
    assert views()['/anomaly']['view'] == 'index_heatmap'

@pytest.mark.parametrize('row,col', [(0, 1), (1, 0), (0, 2), (2, 0), (1, 2), (2, 1)])
def test_netcdf_named_slice_exact_order_and_mask(tmp_path, row, col):
    path = tmp_path / 'axes.nc'
    data = classic_fixture(path)
    plan = source_plan(path, 'netcdf')
    version = netcdf.inspect(plan)['format_info']['source_version']
    names = ['/time', '/y', '/x']
    fixed = next(i for i in range(3) if i not in (row, col))
    expected = np.take(np.transpose(data, (row, col, fixed)), 1, axis=2)
    selection = dict(variable='/temperature', axes=[names[row], names[col]], indices=[1],
                     x=1, y=0, width=expected.shape[1] - 1, height=expected.shape[0])
    result = netcdf.read_slice(plan, version, selection)
    np.testing.assert_array_equal(np.array(result['values'], dtype=int), expected[:, 1:])
    np.testing.assert_array_equal(result['valid'], expected[:, 1:] != -9999)
    assert result['selection'] == selection and result['spatial'] is None


def test_globe_restore_batch_binds_actual_axes_and_complete_column(tmp_path):
    path = tmp_path / 'restore.nc'
    dimensions = [('lon', 4), ('depth', 303), ('lat', 3)]
    variables = [
        dict(name='lon', type=5, dims=[0], values=[90, 0, -90, -180], attrs=[('units', 2, 'degrees_east')]),
        dict(name='depth', type=5, dims=[1], values=list(range(303)), attrs=[('units', 2, 'km_downward')]),
        dict(name='lat', type=5, dims=[2], values=[-90, 0, 90], attrs=[('units', 2, 'degrees_north')]),
        dict(name='anomaly', type=5, dims=[0, 1, 2], values=list(range(3636)), attrs=[('units', 2, 'dvs, (%), relative to PREM')]),
        dict(name='other', type=5, dims=[0, 1, 2], values=list(range(3636)), attrs=[('units', 2, 'degrees_celsius')]),
    ]
    classic_dataset(path, dimensions, variables)
    plan = source_plan(path, 'netcdf')
    version = netcdf.inspect(plan)['format_info']['source_version']
    plane = dict(variable='/anomaly', axes=['/lat', '/lon'], indices=[44], x=0, y=0, width=4, height=3, strides=[1, 1])
    point = dict(variable='/anomaly', axes=['/lat', '/lon'], indices=[44], x=2, y=1, width=1, height=1)
    column = [dict(point, axes=['/depth', '/lon'], indices=[1], y=y, height=h) for y, h in [(0, 128), (128, 128), (256, 47)]]
    windows = [plane, point, *column]
    for col, width, index in [('/lon', 4, 1), ('/lat', 3, 2)]:
        section = dict(plane, axes=['/depth', col], indices=[index], width=width, height=61, strides=[5, 1])
        windows.extend([section, dict(section, y=302, height=1)])
    expected = [netcdf.read_slice(plan, version, w) for w in windows]
    assert expected[1]['values'][0] == expected[2]['values'][44]
    for n in (5, 9):
        with patch.object(netcdf, 'stage_source_file', wraps=netcdf.stage_source_file) as stage:
            assert netcdf.read_slice(plan, version, {'batch': windows[:n]})['slices'] == expected[:n]
            assert stage.call_count == 1
    with patch.object(netcdf, '_read_window') as read:
        for bad in [windows + [point], windows[:-1], [point]*5, [dict(w, variable='/other') for w in windows],
                    [dict(plane, strides=[2, 2]), *windows[1:]], [plane, dict(point, x=3), *windows[2:]],
                    [*windows[:4], dict(windows[4], height=46)], [*windows[:-1], dict(windows[-1], y=301)]]:
            with pytest.raises(netcdf.SliceSelectionError):
                netcdf.read_slice(plan, version, {'batch': bad})
        with pytest.raises(netcdf.SourceChanged):
            netcdf.read_slice(plan, 'sha256:' + '0'*64, {'batch': windows})
        read.assert_not_called()
