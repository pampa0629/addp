#!/usr/bin/env python3
"""Owned faces/raster sources and independent complete GeoPackage percentile oracle."""
from __future__ import annotations
from collections import deque
from fractions import Fraction
import hashlib
import importlib
import json
import math
import os
from pathlib import Path
import re
import statistics
import subprocess
import sys
import tempfile

SUITE='vector-zonal-percentiles-persistence'
PREFIX='vector-zonal-percentiles'
RUNTIME='addp-vector-zonal-percentiles-runtime'
WIDTH,HEIGHT=519,515
GRID=(100.,2.,.25,200.,.125,-3.)
TRANSFORM=GRID
ORACLE=PREFIX + '-expected.json'
BASE_COLUMNS=('total_count','valid_count','invalid_count','sum','min','max','mean','stddev')
PERCENTILES=(0.,25.,33.3,50.,75.,100.)
CASES={
 'original.gpkg':('values.tif','zones.gpkg',None,False,'zonal_'),
 'batch.gpkg':('values.tif','zones.gpkg',(0.,25.,33.3,50.,75.,100.),False,'zonal_'),
 'p0.gpkg':('values.tif','zones.gpkg',(0.,),False,'zonal_'),
 'p25.gpkg':('values.tif','zones.gpkg',(25.,),False,'zonal_'),
 'p33.gpkg':('values.tif','zones.gpkg',(33.3,),False,'zonal_'),
 'p50.gpkg':('values.tif','zones.gpkg',(50.,),False,'zonal_'),
 'p75.gpkg':('values.tif','zones.gpkg',(75.,),False,'zonal_'),
 'p100.gpkg':('values.tif','zones.gpkg',(100.,),False,'zonal_'),
 'touched.gpkg':('values.tif','zones.gpkg',(0.,25.,33.3,50.,75.,100.),True,'zonal_'),
 'custom.gpkg':('values.tif','zones.gpkg',(0.,25.,33.3,50.,75.,100.),False,'custom_'),
 'empty-prefix.gpkg':('values.tif','zones.gpkg',(0.,25.,33.3,50.,75.,100.),False,''),
 'classified.gpkg':('values.tif',None,(0.,25.,33.3,50.,75.,100.),False,'zonal_'),
 'int64.gpkg':('int64.tif','small.gpkg',(0.,25.,33.3,50.,75.,100.),False,'zonal_'),
 'uint64.gpkg':('uint64.tif','small.gpkg',(0.,25.,33.3,50.,75.,100.),False,'zonal_'),
 'invalid-values.gpkg':('invalid.tif','small.gpkg',(0.,25.,33.3,50.,75.,100.),False,'zonal_'),
 'empty-zones.gpkg':('values.tif','empty.gpkg',(0.,25.,33.3,50.,75.,100.),False,'zonal_'),
}
FAILURES=('list_null','list_empty','scalar_number','scalar_boolean','scalar_string','scalar_object',
 'item_null','item_boolean','item_string','item_list','item_object','item_low','item_high','duplicate','descending',
 'band_zero','band_high','band_boolean','band_string','complex','alpha','touched_numeric','touched_null','prefix_null','prefix_boolean',
 'collision_stats','collision_percentile','collision_value','collision_later_percentile','collision_later_value',
 'different_crs','missing_crs','missing_grid','singular_grid',
 'weights_conflict','weighted_stddev_conflict','area_conflict','area_stddev_conflict','frequency_conflict','frequency_null_conflict')
RASTERS=('values.tif','int64.tif','uint64.tif','invalid.tif','weights.tif','complex.tif','missing_crs.tif','missing_grid.tif','singular_grid.tif')
VECTORS=('zones.gpkg','small.gpkg','different-crs.gpkg','empty.gpkg')
SOURCES=RASTERS+VECTORS
CONTROLS=('p0.gpkg','p25.gpkg','p33.gpkg','p50.gpkg','p75.gpkg','p100.gpkg')

class FixtureError(RuntimeError):pass

def command(args,**kwargs):return subprocess.run(args,check=True,capture_output=True,text=True,timeout=120,**kwargs).stdout.strip()
if sys.argv[1:2]!=['--worker']:
    sys.path.insert(0,str(Path(__file__).resolve().parents[2]))
    from scripts.utils.online_nfs_fixture import NFSExport,FixtureError,run_private_publication_oracle
    archive_files=importlib.import_module('business.scripts.online-raster-zonal-percentile-fixture').archive_files

def guard(env=os.environ):return NFSExport(PREFIX,command,publication_staging=True).guard(env)
def owned_root(secret):return NFSExport(PREFIX,command,publication_staging=True).owned_root(secret,os.environ['ADDP_ONLINE_TEST_RUN_ID'])
def encoded(value):return (json.dumps(value,allow_nan=False,sort_keys=True)+'\n').encode()
def digest(path):
    if path.is_symlink() or not path.is_file() or path.stat().st_size<=0:raise FixtureError('expected a positive ordinary file')
    return {'size_bytes':path.stat().st_size,'sha256':hashlib.sha256(path.read_bytes()).hexdigest()}
def main_arrays():
    import numpy as np
    y,x=np.indices((HEIGHT,WIDTH));values=x+2.*y-17
    values[0,1]=-9999;values[1,0]=np.nan
    values[50,50:53]=[-8.,0.,5.];values[60,60:64]=[-8.,0.,5.,11.]
    values[508,508]=np.inf;values[510,510]=-np.inf;values[200:207,200:207]=-9999
    alpha=np.full(values.shape,255.);alpha[0,0]=128;alpha[509,509]=0
    alpha[511,511]=np.nan;alpha[512,512]=-1;alpha[507,507]=np.inf
    mask=np.full(values.shape,255,dtype=np.uint8);mask[508,510]=0
    return values,alpha,mask


def world(shape):
    from shapely.affinity import affine_transform
    a,b,c,d,e,f=TRANSFORM
    return affine_transform(shape,[b,c,e,f,a,d])


def pixel_faces():
    from shapely.geometry import Polygon,MultiPolygon,box
    return [Polygon(box(.125,.125,518.875,514.875).exterior.coords,
                [box(200.125,200.125,206.875,206.875).exterior.coords]),
        box(500.125,499.125,517.875,514.875),
        MultiPolygon([box(8.125,6.125,12.875,10.875),box(510.125,6.125,515.875,10.875)]),
        box(200.125,200.125,206.875,206.875),box(1000.125,1000.125,1001.875,1001.875),
        box(30.125,20.125,30.25,24.875),box(17.125,.125,17.875,.875),
        box(500.125,499.125,517.875,514.875),box(-3.875,-4.875,3.875,4.875),
        box(50.125,50.125,52.875,50.875),box(60.125,60.125,63.875,60.875)]


def properties():
    return [{'source_row':i+1,'label':name,'occupied_mean':-i,'p_percentile_1':100+i,'v_percentile_value_1':200+i,'q_percentile_3':300+i,'r_percentile_value_3':400+i}
        for i,name in enumerate(('whole-with-hole','overlap','multipart','all-invalid','outside','thin','zero','duplicate','partial-outside','odd','even'))]

def source_arrays(name):
    import numpy as np
    dtype,nodata,crs,grid='Float64',-9999.,3857,GRID
    if name in('values.tif','weights.tif'):
        values,alpha,mask=main_arrays()
        if name=='weights.tif':values[:]=1.;alpha[:]=128.;mask[:]=255
    else:
        values=np.tile(np.array([[-8.,0.,5.,11.,nodata,nodata,nodata,nodata]]),(3,1))
        values[2]=nodata;values[2,0]=0.
        mask=np.full(values.shape,255,np.uint8);alpha=np.full(values.shape,128.)
        if name=='odd.tif':values[:,3]=nodata
        if name=='invalid.tif':values[:]=nodata
        if name in ('int64.tif','uint64.tif'):
            dtype='Int64' if name=='int64.tif' else 'UInt64';nodata=2**63-1 if dtype=='Int64' else 2**64-1
            values=np.tile(np.array([[nodata,nodata-1,0,12,6,2,8,4]],dtype=dtype.lower()),(3,1));alpha=np.full(values.shape,128,dtype=values.dtype)
        if name=='complex.tif':dtype='CFloat64';values=values.astype(complex);values[:]=1+2j
        if name=='missing_crs.tif':crs=None
        if name=='missing_grid.tif':grid=None
        if name=='singular_grid.tif':grid=(100.,1.,2.,200.,2.,4.)
    first=np.zeros(values.shape,dtype=values.dtype)
    return np.stack([first,values,alpha.astype(values.dtype)]),mask,dtype,nodata,crs,grid

def vector_rows(name):
    from shapely.geometry import box
    if name=='empty.gpkg':return []
    if name=='zones.gpkg':faces=pixel_faces()
    elif name=='small.gpkg':faces=[box(.125,.125,3.875,.875),box(4.125,1.125,7.875,1.875),box(.125,2.125,.875,2.875),box(100.125,100.125,101.875,101.875)]
    elif name=='different-crs.gpkg':faces=[box(-1.,-1.,1.,1.)]
    else:raise FixtureError('unknown vector source')
    return list(zip(properties()[:len(faces)],[face if name=='different-crs.gpkg' else world(face) for face in faces]))

def seed(root):
    from osgeo import gdal,ogr,osr
    if any((root/n).exists() for n in (*SOURCES,ORACLE)) or list((root/'outputs').iterdir()):raise FixtureError('refusing to overwrite source or previous result')
    for name in RASTERS:
        data,mask,dtype,nodata,crs,grid=source_arrays(name)
        ds=gdal.GetDriverByName('GTiff').Create(str(root/name),data.shape[2],data.shape[1],3,getattr(gdal,'GDT_'+dtype),options=['COMPRESS=DEFLATE','TILED=YES','BLOCKXSIZE=512','BLOCKYSIZE=512'])
        if crs:
            reference=osr.SpatialReference();reference.ImportFromEPSG(crs);ds.SetProjection(reference.ExportToWkt())
        if grid:ds.SetGeoTransform(grid)
        for index,values in enumerate(data,1):
            band=ds.GetRasterBand(index);band.WriteArray(values)
            if dtype=='Int64':band.SetNoDataValueAsInt64(nodata)
            elif dtype=='UInt64':band.SetNoDataValueAsUInt64(nodata)
            else:band.SetNoDataValue(nodata)
            band.SetScale(17.);band.SetOffset(500.)
        ds.GetRasterBand(3).SetColorInterpretation(gdal.GCI_AlphaBand)
        with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):ds.CreateMaskBand(gdal.GMF_PER_DATASET)
        ds.GetRasterBand(1).GetMaskBand().WriteArray(mask);band=ds=None
    for name in VECTORS:
        ds = ogr.GetDriverByName('GPKG').CreateDataSource(str(root / name))
        reference = osr.SpatialReference()
        reference.ImportFromEPSG(4326 if name == 'different-crs.gpkg' else 3857)
        layer = ds.CreateLayer('zones', reference, ogr.wkbPolygon if name == 'empty.gpkg' else ogr.wkbUnknown,
                               options=['FID=_source_pk'])
        for key in properties()[0]:
            field = ogr.FieldDefn(key, ogr.OFTString if key == 'label' else ogr.OFTInteger)
            if layer.CreateField(field) != ogr.OGRERR_NONE:
                raise FixtureError('source vector field write failed')
        for values, shape in vector_rows(name):
            feature = ogr.Feature(layer.GetLayerDefn())
            feature.SetGeometry(ogr.CreateGeometryFromWkb(shape.wkb))
            for key, value in values.items():
                feature.SetField(key, value)
            if layer.CreateFeature(feature) != ogr.OGRERR_NONE:
                raise FixtureError('source vector feature write failed')
            feature = None
        layer = ds = None
    return {'sources':{n:digest(root/n) for n in SOURCES}}

def valid_pixels(name):
    import numpy as np
    data,mask,_,nodata,_,_=source_arrays(name)
    return np.isfinite(data[1])&(data[1]!=nodata)&np.isfinite(data[2])&(data[2]>0)&(mask!=0)

def population(name,covered):
    values=source_arrays(name)[0][1];samples=sorted(float(v) for v in values[covered&valid_pixels(name)])
    total=int(covered.sum());count=len(samples)
    base=dict(zip(BASE_COLUMNS,[total,count,total-count,*([math.fsum(samples),samples[0],samples[-1],statistics.fmean(samples),statistics.pstdev(samples)]if samples else[None]*5)]))
    return base,samples

def summary(base,samples,percentiles):
    row=dict(base);count=len(samples)
    for index,p in enumerate(percentiles or(),1):
        value=None
        if count:
            position=(count-1)*Fraction(float(p))/100;low=position.numerator//position.denominator;weight=position-low
            value=float(Fraction(samples[low])*(1-weight)+Fraction(samples[low+bool(weight)])*weight)
        row[f'percentile_{index}']=float(p);row[f'percentile_value_{index}']=value
    return row

def statistic_columns(name):return [*BASE_COLUMNS,*[k for i in range(1,len(CASES[name][2]or())+1)for k in(f'percentile_{i}',f'percentile_value_{i}')]]

def class_rules():return [{'min':-100,'max':512,'class':-3},{'min':512,'max':1024,'class':0},{'min':1024,'max':2048,'class':7}]

def classified_rows():
    import numpy as np
    import shapely
    from shapely.geometry import box
    values=source_arrays('values.tif')[0][1];valid=valid_pixels('values.tif')
    codes=np.where(values<512,-3,np.where(values<1024,0,7));seen=np.zeros(values.shape,dtype=bool);rows=[]
    for y,x in zip(*np.where(valid)):
        if seen[y,x]:continue
        seen[y,x]=True;pending=deque([(y,x)]);members=[]
        while pending:
            r,c=pending.popleft();members.append((r,c))
            for rr,cc in ((r-1,c),(r+1,c),(r,c-1),(r,c+1)):
                if 0<=rr<HEIGHT and 0<=cc<WIDTH and valid[rr,cc] and not seen[rr,cc] and codes[rr,cc]==codes[y,x]:seen[rr,cc]=True;pending.append((rr,cc))
        covered=np.zeros(values.shape,dtype=bool);rr,cc=zip(*members);covered[rr,cc]=True;strips=[]
        for r in range(HEIGHT):
            edges=np.diff(np.pad(covered[r].astype(int),(1,1)))
            strips.extend(box(int(a),r,int(b),r+1) for a,b in zip(np.flatnonzero(edges==1),np.flatnonzero(edges==-1)))
        rows.append(({'class_value':int(codes[y,x])},world(shapely.union_all(strips)),covered))
    return rows

def schema(name):
    _,vector,p,_,prefix=CASES[name]
    attrs=[('class_value','Integer64')] if vector is None else [(key,'String' if key=='label' else 'Integer') for key in properties()[0]]
    return attrs+[(prefix+key,'Integer64' if i<3 else 'Real') for i,key in enumerate(statistic_columns(name))]

def oracle():
    import numpy as np
    import shapely
    from shapely.affinity import affine_transform
    results={};populations={}
    for name,(raster,vector,p,touched,prefix) in CASES.items():
        key=(raster,vector,touched)
        if key not in populations:
            if vector is None:rows=classified_rows()
            else:
                data=source_arrays(raster)[0];y,x=np.indices(data.shape[1:]);centers=shapely.points(x+.5,y+.5);cells=shapely.box(x,y,x+1,y+1) if touched else None
                # Independent inverse of our binary affine, not product/GDAL coverage.
                a,b,c,d,e,f=GRID;det=b*f-c*e
                inverse=[f/det,-c/det,-e/det,b/det,(c*d-f*a)/det,(e*a-b*d)/det];rows=[]
                for props,shape in vector_rows(vector):
                    pixel=affine_transform(shape,inverse)
                    covered=shapely.area(shapely.intersection(cells,pixel))>0 if touched else shapely.contains(pixel,centers)
                    rows.append((props,shape,covered))
            populations[key]=[(props,shape,*population(raster,covered))for props,shape,covered in rows]
        results[name]=[{'properties':dict(props,**{prefix+k:v for k,v in summary(base,samples,p).items()}),'geometry_wkb':shape.wkb_hex} for props,shape,base,samples in populations[key]]
    return results

def validate_properties(actual,wanted,name):
    if set(actual)!=set(wanted):raise FixtureError('complete properties/schema differ')
    prefix=CASES[name][4];p=CASES[name][2]
    numeric={prefix+k:k for k in statistic_columns(name)}
    for key,target in wanted.items():
        value=actual[key];stat=numeric.get(key)
        if target is None:
            if value is not None:raise FixtureError('null was replaced')
        elif stat is None or stat in BASE_COLUMNS[:3]:
            if type(value)!=type(target) or value!=target:raise FixtureError('original property or exact count differs')
        elif type(value) not in (int,float) or not math.isfinite(value):raise FixtureError('nonnumeric or nonfinite statistic')
        elif stat in('min','max')or(stat.startswith('percentile_')and not stat.startswith('percentile_value_'))or(stat.startswith('percentile_value_')and(target==0 or p[int(stat.rsplit('_',1)[1])-1]in(0,50,100))):
            if value!=target:raise FixtureError('exact percentile or endpoint differs')
        elif not math.isclose(value,target,rel_tol=4e-15 if stat.startswith('percentile_value_') else 1e-12,abs_tol=0. if stat.startswith('percentile_value_') else 1e-12):raise FixtureError('independent complete statistic differs')

def verify_vector(path,expected,expected_schema,crs_code,*,name=None,ordered=True):
    from osgeo import ogr,osr
    from shapely import wkb
    ds=ogr.Open(str(path),0)
    if ds is None or ds.GetDriver().GetName()!='GPKG' or ds.GetLayerCount()!=1:raise FixtureError('exactly one GeoPackage layer required')
    layer=ds.GetLayer(0);crs=layer.GetSpatialRef();reference=osr.SpatialReference();reference.ImportFromEPSG(crs_code)
    if crs is None:raise FixtureError('vector CRS missing')
    crs.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER);reference.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
    if not crs.IsSame(reference):raise FixtureError('vector CRS changed')
    definition=layer.GetLayerDefn();actual_schema=[(definition.GetFieldDefn(i).GetName(),definition.GetFieldDefn(i).GetTypeName()) for i in range(definition.GetFieldCount())]
    if actual_schema!=expected_schema:raise FixtureError('field names/order/types changed: '+str(actual_schema))
    remaining=list(expected);count=0;records=[]
    for feature in layer:
        geometry=feature.GetGeometryRef()
        if geometry is None or geometry.GetGeometryType() not in (ogr.wkbPolygon,ogr.wkbMultiPolygon):raise FixtureError('two dimensional polygon required')
        shape=wkb.loads(bytes(geometry.ExportToWkb()))
        if shape.is_empty or not shape.is_valid or shape.has_z:raise FixtureError('invalid output geometry')
        props={key:feature.GetField(key) for key,_ in expected_schema}
        matches=[i for i,row in enumerate(remaining) if shape.equals(wkb.loads(row['geometry_wkb'],hex=True)) and (not ordered or i==0)]
        if not ordered:matches=[i for i in matches if all(props.get(k)==v for k,v in remaining[i]['properties'].items() if k=='class_value')]
        if len(matches)!=1:raise FixtureError('full geometry/order/unique membership differs')
        wanted=remaining.pop(matches[0])['properties']
        if name:validate_properties(props,wanted,name)
        elif props!=wanted:raise FixtureError('source properties changed')
        records.append(props);count+=1
    if remaining:raise FixtureError('missing features')
    fact={'layer_name':layer.GetName(),'feature_count':count,'schema':[list(v) for v in actual_schema],'crs':'EPSG:'+str(crs_code),'complete_geometry_attributes_statistics_verified':True}
    ds=None;return fact,records

def verify(root,names,expectations):
    import numpy as np
    from osgeo import gdal,osr
    if len(set(names))!=len(names) or any(n not in CASES for n in names):raise FixtureError('unexpected target names')
    if set(p.name for p in root.iterdir())!={*SOURCES,'outputs','.addp-online-owner','.addp-publication',ORACLE}:raise FixtureError('unexpected source sidecar/private file')
    stage = root/'.addp-publication'
    if stage.is_symlink() or not stage.is_dir() or any(stage.iterdir()):
        raise FixtureError('file publication staging leaked a private entry')
    if set(p.name for p in (root/'outputs').iterdir())!=set(names):raise FixtureError('unexpected output or failed target')
    result={'sources':{},'targets':{},'full_gpkg_checks':len(names),'full_source_pixels_verified':True,'full_source_vectors_verified':True};records={}
    for name in RASTERS:
        data,mask,dtype,nodata,crs,grid=source_arrays(name);ds=gdal.Open(str(root/name))
        if ds is None or ds.GetDriver().ShortName!='GTiff' or ds.RasterCount!=3 or (ds.RasterYSize,ds.RasterXSize)!=mask.shape or ds.GetFileList()!=[str(root/name)] or ds.GetGeoTransform(can_return_null=True)!=grid:raise FixtureError('source grid/type/inventory changed')
        reference=osr.SpatialReference()
        if crs:
            reference.ImportFromEPSG(crs)
            if not ds.GetProjection() or not osr.SpatialReference(wkt=ds.GetProjection()).IsSame(reference):raise FixtureError('source CRS changed')
        elif ds.GetProjection():raise FixtureError('missing CRS fabricated')
        for index,values in enumerate(data,1):
            band=ds.GetRasterBand(index)
            if band.DataType!=getattr(gdal,'GDT_'+dtype) or (band.GetNoDataValueAsInt64()if dtype=='Int64'else band.GetNoDataValueAsUInt64()if dtype=='UInt64'else band.GetNoDataValue())!=nodata or band.GetScale()!=17. or band.GetOffset()!=500. or band.GetColorInterpretation()!=(gdal.GCI_AlphaBand if index==3 else gdal.GCI_GrayIndex if index==1 else gdal.GCI_Undefined) or not np.array_equal(band.ReadAsArray(),values,equal_nan=True) or not np.array_equal(band.GetMaskBand().ReadAsArray(),mask):raise FixtureError('complete source pixels/mask/NoData/scale changed')
        band=ds=None;result['sources'][name]=digest(root/name)
    attrs=[(key,'String' if key=='label' else 'Integer') for key in properties()[0]]
    for name in VECTORS:
        expected=[{'properties':p,'geometry_wkb':s.wkb_hex} for p,s in vector_rows(name)]
        verify_vector(root/name,expected,attrs,4326 if name=='different-crs.gpkg' else 3857);result['sources'][name]=digest(root/name)
    for name in names:
        path=root/'outputs'/name
        if gdal.IdentifyDriver(str(path)).ShortName!='GPKG':raise FixtureError('GeoPackage driver required')
        fact,records[name]=verify_vector(path,expectations[name],schema(name),3857,name=name,ordered=name!='classified.gpkg')
        result['targets'][name]={**digest(path),**fact}
    if 'original.gpkg' in records:
        baseline=[{k:row['zonal_'+k] for k in BASE_COLUMNS} for row in records['original.gpkg']]
        for name,case in CASES.items():
            if name in records and case[0]=='values.tif' and case[1]=='zones.gpkg' and not case[3]:
                if [{k:row[case[4]+k] for k in BASE_COLUMNS} for row in records[name]]!=baseline:raise FixtureError('percentile changed original eight fields')
    compared=[]
    for index,name in enumerate(CONTROLS,1):
        if 'batch.gpkg'in records and name in records:
            batch=[(row['source_row'],row[f'zonal_percentile_{index}'],row[f'zonal_percentile_value_{index}'])for row in records['batch.gpkg']]
            single=[(row['source_row'],row['zonal_percentile_1'],row['zonal_percentile_value_1'])for row in records[name]]
            if batch!=single:raise FixtureError('actual batch and single percentile GeoPackages differ')
            compared.append(name)
    result['actual_single_controls_verified']=compared
    return result

def oracle_scope(root,script_sha):
 marker=root/'.addp-online-owner'
 if root.is_symlink()or root.resolve()!=root or marker.is_symlink()or not marker.is_file()or not re.fullmatch(PREFIX+r'-[0-9]+-[0-9]+',marker.read_text()):raise FixtureError('invalid owned oracle root/run')
 return {'root':str(root),'run_id':marker.read_text(),'fixture_sha256':script_sha,'source_files':{n:digest(root/n)for n in SOURCES}}

def worker(action, root, names):
    if action == 'seed' and not names: return seed(root)
    if action == 'cleanup-oracle':
        path = root/ORACLE
        if path.is_symlink(): raise FixtureError('oracle symlink')
        path.unlink(missing_ok=True); return {'oracle_cache_removed': not path.exists()}
    if action == 'oracle' and len(names)==1 and re.fullmatch('[0-9a-f]{64}',names[0]):
        expectations = oracle(); raw = encoded({'schema':'addp.vector-zonal-percentiles-oracle/v1','scope':oracle_scope(root,names[0]),'expectations':expectations})
        with (root/ORACLE).open('xb') as stream: stream.write(raw)
        (root/ORACLE).chmod(0o444); anchor = hashlib.sha256(raw).hexdigest(); names=[]
    elif action == 'verify' and len(names)>=2 and all(re.fullmatch('[0-9a-f]{64}',v)for v in names[:2]):
        anchor, script_sha, names = names[0], names[1], names[2:]; path = root/ORACLE
        if path.is_symlink() or not path.is_file() or hashlib.sha256(path.read_bytes()).hexdigest() != anchor: raise FixtureError('oracle cache hash changed')
        envelope = json.loads(path.read_bytes())
        if envelope.get('schema')!='addp.vector-zonal-percentiles-oracle/v1' or envelope.get('scope')!=oracle_scope(root,script_sha):raise FixtureError('oracle root/run/source/script scope changed')
        if path.stat().st_mode & 0o222:raise FixtureError('oracle cache became writable')
        expectations = envelope['expectations']
        if set(expectations) != set(CASES): raise FixtureError('oracle scope changed')
    else: raise FixtureError('unknown oracle action or anchor')
    if any(path.name.startswith(('addp-raster-', 'addp-workflow-')) for path in Path(tempfile.gettempdir()).iterdir()):
        raise FixtureError('oracle execution workspace residual')
    result = {**verify(root, names, expectations), 'runtime_workspaces_removed': True, 'oracle_sha256': anchor}
    if action == 'oracle': result['expectations'] = expectations
    return result

def runtime_worker(action, root, names=()): return run_private_publication_oracle(command, RUNTIME, SUITE, Path(__file__), action, root, names)


def main(action):
    secret = guard()
    if action in {'start', 'stop'}: return NFSExport(PREFIX, command, publication_staging=True).lifecycle(action, secret, os.environ['ADDP_ONLINE_TEST_RUN_ID'])
    root = owned_root(secret); state = secret/(PREFIX+'-source.json')
    args = sys.argv[2:]; script_sha=hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
    if action=='oracle':args=[script_sha]
    if action == 'verify': args = [os.environ['ADDP_ONLINE_VECTOR_ZONAL_PERCENTILES_ORACLE_SHA256'],script_sha,*args]
    result = runtime_worker(action, root, args)
    if action == 'seed':
        with state.open('xb') as stream: stream.write(encoded(result))
    elif action != 'cleanup-oracle':
        if result['sources'] != json.loads(state.read_bytes())['sources']: raise FixtureError('source file changed')
        artifacts = Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR'])
        history = secret/(PREFIX+'-archives.json'); old = json.loads(history.read_bytes()) if history.exists() else {'sources': {}, 'targets': {}, 'oracle': {}}
        if action != 'oracle' and not history.is_file(): raise FixtureError('source archive history missing')
        result['archived_oracle']=archive_files(root,artifacts,[ORACLE],old['oracle'],PREFIX+'-oracle')
        result['archived_sources'] = archive_files(root, artifacts, SOURCES, old['sources'], 'vector-zonal-percentiles-sources')
        result['archived_gpkgs'] = archive_files(root/'outputs', artifacts, sys.argv[2:], old['targets'], 'vector-zonal-percentiles-gpkgs')
        history.write_bytes(encoded({'sources': result['archived_sources'], 'targets': result['archived_gpkgs'],'oracle':result['archived_oracle']}))
    return result

if __name__ == '__main__':
    try:
        result = worker(sys.argv[2], Path(sys.argv[3]), sys.argv[4:]) if sys.argv[1:2] == ['--worker'] else main(sys.argv[1])
        print(json.dumps(result, allow_nan=False, sort_keys=True))
    except Exception as error:
        print(f'zonal multi-percentile fixture failed: {type(error).__name__}: {error}', file=sys.stderr); raise SystemExit(1)
