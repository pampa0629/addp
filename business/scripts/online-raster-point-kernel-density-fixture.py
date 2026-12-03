#!/usr/bin/env python3
"""Owned point-density sources, independent exhaustive rational oracle and immutable original COGs."""
from __future__ import annotations
from fractions import Fraction as Q
import hashlib
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
SUITE='raster-point-kernel-density-persistence'
PREFIX='raster-point-kernel-density'
RUNTIME='addp-raster-point-kernel-density-runtime'
ORACLE=PREFIX+'-expected.json'
CASES={
 'base.cog.tif':('template.tif','points.gpkg',4.,'quartic'),
 'reversed.cog.tif':('template.tif','reversed.gpkg',4.,'quartic'),
 'triplicated.cog.tif':('template.tif','triplicated.gpkg',4.,'quartic'),
 'coincident.cog.tif':('profile.tif','coincident.gpkg',1.,'quartic'),
 'below.cog.tif':('one.tif','boundary.gpkg',0.9999999999999999,'quartic'),
 'boundary.cog.tif':('one.tif','boundary.gpkg',1.,'quartic'),
 'above.cog.tif':('one.tif','boundary.gpkg',1.0000000000000002,'quartic'),
 'outside.cog.tif':('template.tif','outside.gpkg',1.,'quartic'),
 'partial.cog.tif':('template.tif','points.gpkg',.5,'quartic'),
 'empty.cog.tif':('template.tif','empty.gpkg',4.,'quartic'),
 'invalid-template.cog.tif':('invalid.tif','points.gpkg',4.,'quartic'),
 'mask-alpha.cog.tif':('coverage.tif','points.gpkg',4.,'quartic'),
 'rectangular-block.cog.tif':('rectangular.tif','points.gpkg',4.,'quartic'),
 'rotated-sheared-block.cog.tif':('sheared.tif','points.gpkg',4.,'quartic'),
 'foot.cog.tif':('foot.tif','foot.gpkg',1.5,'quartic'),
 'survey-foot.cog.tif':('survey.tif','survey.gpkg',1.5,'quartic'),
 'default-uniform.cog.tif':('template.tif','points.gpkg',4.,None),
 'explicit-uniform.cog.tif':('template.tif','points.gpkg',4.,'uniform'),
}
CONTROLS=(('base.cog.tif','reversed.cog.tif'),('base.cog.tif','invalid-template.cog.tif'),('base.cog.tif','mask-alpha.cog.tif'),('default-uniform.cog.tif','explicit-uniform.cog.tif'))
SCALE_CONTROL=('base.cog.tif','triplicated.cog.tif',3)
FAILURES=('radius_null','radius_true','radius_false','radius_zero','radius_negative','radius_string','radius_array','radius_object',
 'null_geometry','empty_geometry','line','multipoint','z_point','outside_z_point','different_crs','geographic',
 'method_null','method_true','method_false','method_zero','method_fraction','method_case','method_unknown','method_empty','method_array','method_object')
RASTERS=('template.tif','invalid.tif','coverage.tif','rectangular.tif','sheared.tif','foot.tif','survey.tif','geographic.tif','one.tif','profile.tif')
VECTORS=('points.gpkg','reversed.gpkg','triplicated.gpkg','coincident.gpkg','boundary.gpkg','outside.gpkg','empty.gpkg','foot.gpkg','survey.gpkg',
 'null_geometry.gpkg','empty_geometry.gpkg','line.gpkg','multipoint.gpkg','z_point.gpkg','outside_z_point.gpkg','different_crs.gpkg','geographic.gpkg')
SOURCES=RASTERS+VECTORS

class FixtureError(RuntimeError):pass
def command(args,**kwargs):return subprocess.run(args,check=True,capture_output=True,text=True,timeout=150,**kwargs).stdout.strip()
if sys.argv[1:2]!=['--worker']:
 sys.path.insert(0,str(Path(__file__).resolve().parents[2]))
 from scripts.utils.online_nfs_fixture import NFSExport,FixtureError,run_private_publication_oracle
 import importlib
 archive_files=importlib.import_module('business.scripts.online-raster-zonal-percentile-fixture').archive_files

def encoded(value):return (json.dumps(value,allow_nan=False,sort_keys=True)+'\n').encode()
def digest(path):
 if path.is_symlink()or not path.is_file()or path.stat().st_size<=0:raise FixtureError('positive ordinary file required')
 return {'size_bytes':path.stat().st_size,'sha256':hashlib.sha256(path.read_bytes()).hexdigest()}
def guard(env=os.environ):return NFSExport(PREFIX,command, publication_staging=True).guard(env)
def owned_root(secret):return NFSExport(PREFIX,command, publication_staging=True).owned_root(secret,os.environ['ADDP_ONLINE_TEST_RUN_ID'])
def raster_spec(name):
 if name not in RASTERS:raise FixtureError('unknown template')
 return {'shape':(2,515)if name=='rectangular.tif'else(515,2)if name=='sheared.tif'else(1,1)if name=='one.tif'else(1,3)if name=='profile.tif'else(9,9),
  'grid':(-.25,.5,0.,.5,0.,-1.)if name=='profile.tif'else(-.5,1.,0.,.5,0.,-1.)if name=='one.tif'else(0.,2.,0.,9.,0.,-3.)if name=='rectangular.tif'else(0.,1.,.25,9.,-.25,-1.)if name=='rotated.tif'else(0.,1.,.5,9.,.25,-1.)if name=='sheared.tif'else(0.,1.,0.,9.,0.,-1.),
  'epsg':2222 if name=='foot.tif'else 2277 if name=='survey.tif'else 4326 if name=='geographic.tif'else 3857}
def source_arrays(name):
 import numpy as np
 spec=raster_spec(name);h,w=spec['shape'];row,col=np.indices((h,w));values=(row*3+col).astype(float);alpha=np.full((h,w),128.);mask=np.full((h,w),255,np.uint8)
 if name=='invalid.tif':values[:]=-9999.
 if name=='coverage.tif':mask[:]=0;alpha[:]=0;values[:]=-9999.;values[0,0]=np.nan;alpha[0,1]=np.nan
 return np.stack([values,np.full((h,w),42.),alpha]),mask

def vector_crs(name):return 2222 if name=='foot.gpkg'else 2277 if name=='survey.gpkg'else 4326 if name in('geographic.gpkg','different_crs.gpkg')else 3857
def vector_spec(name):
 from shapely import from_wkt
 from shapely.geometry import Point
 rows=[Point(.5,8.5),Point(2.5,8.5),Point(1.5,6.5),Point(1029.,7.5),Point(257.75,-505.375)]
 if name=='reversed.gpkg':rows=rows[::-1]
 if name=='triplicated.gpkg':rows=rows*3
 if name=='coincident.gpkg':rows=[Point(0.,0.)]*3
 if name=='boundary.gpkg':rows=[Point(-1.,0.),Point(1.,0.)]
 if name=='outside.gpkg':rows=[Point(-.25,8.5)]
 if name=='empty.gpkg':rows=[]
 special={'null_geometry.gpkg':None,'empty_geometry.gpkg':'POINT EMPTY','line.gpkg':'LINESTRING(0 0,1 1)',
  'multipoint.gpkg':'MULTIPOINT((0 0),(1 1))','z_point.gpkg':'POINT Z(0.5 8.5 2)','outside_z_point.gpkg':'POINT Z(999 999 2)'}
 if name in special:rows=[None if special[name]is None else from_wkt(special[name])]
 return [(geometry,{'height_value':(-4. if i%2 else 0.),'source_row':i+1,'label':'source-'+str(i+1)})for i,geometry in enumerate(rows)]
def vector_schema(name):return [('height_value','Real'),('source_row','Integer64'),('label','String')]

def seed(root):
 import numpy as np
 from osgeo import gdal,ogr,osr
 if any((root/n).exists()for n in (*SOURCES,ORACLE))or list((root/'outputs').iterdir()):raise FixtureError('refusing to overwrite owned sources or old results')
 for name in RASTERS:
  spec=raster_spec(name);data,mask=source_arrays(name);h,w=spec['shape'];ds=gdal.GetDriverByName('GTiff').Create(str(root/name),w,h,3,gdal.GDT_Float64,['TILED=YES','COMPRESS=DEFLATE'])
  crs=osr.SpatialReference();crs.ImportFromEPSG(spec['epsg']);ds.SetProjection(crs.ExportToWkt());ds.SetGeoTransform(spec['grid'])
  for i,a in enumerate(data,1):
   band=ds.GetRasterBand(i);band.WriteArray(a);band.SetNoDataValue(-9999.);band.SetScale(17.);band.SetOffset(500.);band.SetUnitType('ft')
  ds.GetRasterBand(3).SetColorInterpretation(gdal.GCI_AlphaBand)
  with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):ds.CreateMaskBand(gdal.GMF_PER_DATASET)
  ds.GetRasterBand(1).GetMaskBand().WriteArray(mask);band=ds=None
 for name in VECTORS:
  ds=ogr.GetDriverByName('GPKG').CreateDataSource(str(root/name));crs=osr.SpatialReference();crs.ImportFromEPSG(vector_crs(name));layer=ds.CreateLayer('points',crs,ogr.wkbUnknown,options=['GEOMETRY_NAME=shape','SPATIAL_INDEX=NO','FID=_source_pk'])
  for key,typ in vector_schema(name):layer.CreateField(ogr.FieldDefn(key,{'String':ogr.OFTString,'Integer64':ogr.OFTInteger64,'Real':ogr.OFTReal}[typ]))
  for geometry,props in vector_spec(name):
   feature=ogr.Feature(layer.GetLayerDefn())
   if geometry is not None:feature.SetGeometry(ogr.CreateGeometryFromWkb(geometry.wkb))
   for k,v in props.items():
    if v is None:feature.SetFieldNull(k)
    else:feature.SetField(k,v)
   if layer.CreateFeature(feature)!=ogr.OGRERR_NONE:raise FixtureError('source insert failed')
   feature=None
  layer=ds=None
 return {'sources':{n:digest(root/n)for n in SOURCES}}

def artifact_expectation(name):
 spec=raster_spec(CASES[name][0]);h,w=spec['shape'];a,b,c,d,e,f=spec['grid'];corners=[(a+b*x+c*y,d+e*x+f*y)for x,y in((0,0),(w,0),(0,h),(w,h))]
 return {'width':w,'height':h,'band_count':1,'source_crs':'EPSG:'+str(spec['epsg']),'extent_srid':spec['epsg'],'transform':list(spec['grid']),'band_nodata':None,'extent':[min(p[0]for p in corners),min(p[1]for p in corners),max(p[0]for p in corners),max(p[1]for p in corners)]}

def oracle():
 """Exhaustive exact containment and expanded 2000-digit kernel, independent of product."""
 from pyproj import CRS
 from decimal import Decimal,localcontext
 def decimal(q):return Decimal(q.numerator)/Decimal(q.denominator)
 results={}
 with localcontext()as context:
  context.prec=2000
  for name,(template,points,radius,method)in CASES.items():
   spec=raster_spec(template);h,w=spec['shape'];a,b,c,d,e,f=map(Q,spec['grid']);factor=Q(CRS.from_epsg(spec['epsg']).axis_info[0].unit_conversion_factor);limit=Q(radius)**2;answer=[]
   samples=[(Q(shape.x),Q(shape.y))for shape,_ in vector_spec(points)]
   denominator=Decimal.from_float(math.pi)*Decimal.from_float(radius)**(6 if method=='quartic'else 2)
   for row in range(h):
    line=[]
    for col in range(w):
     u,v=Q(2*col+1,2),Q(2*row+1,2);x,y=a+b*u+c*v,d+e*u+f*v
     distances=[((px-x)**2+(py-y)**2)*factor**2 for px,py in samples]
     numerator=3*sum((decimal(limit-distance)**2 for distance in distances if distance<=limit),Decimal(0))if method=='quartic'else Decimal(sum(distance<=limit for distance in distances))
     line.append(float(numerator/denominator))
    answer.append(line)
   results[name]=answer
 return results

def verify_sources(root):
 import numpy as np
 from osgeo import gdal,ogr,osr
 for name in RASTERS:
  spec=raster_spec(name);data,mask=source_arrays(name);ds=gdal.Open(str(root/name));crs=osr.SpatialReference();crs.ImportFromEPSG(spec['epsg']);crs.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER);actual=ds.GetSpatialRef();actual.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
  if ds is None or ds.GetDriver().ShortName!='GTiff'or ds.RasterCount!=3 or(ds.RasterYSize,ds.RasterXSize)!=spec['shape']or ds.GetGeoTransform()!=spec['grid']or not actual.IsSame(crs)or ds.GetFileList()!=[str(root/name)]:raise FixtureError('template grid/CRS/inventory changed: '+name)
  for i,a in enumerate(data,1):
   band=ds.GetRasterBand(i)
   if band.DataType!=gdal.GDT_Float64 or band.GetNoDataValue()!=-9999. or band.GetScale()!=17. or band.GetOffset()!=500. or band.GetUnitType()!='ft'or band.GetColorInterpretation()!=(gdal.GCI_AlphaBand if i==3 else gdal.GCI_GrayIndex if i==1 else gdal.GCI_Undefined)or not np.array_equal(band.ReadAsArray(),a,equal_nan=True)or not np.array_equal(band.GetMaskBand().ReadAsArray(),mask):raise FixtureError('full template pixel/mask/alpha/scale/unit changed')
  band=ds=None
 for name in VECTORS:
  ds=ogr.Open(str(root/name));layer=ds.GetLayer(0);crs=osr.SpatialReference();crs.ImportFromEPSG(vector_crs(name));actual=layer.GetSpatialRef();actual.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER);crs.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER);definition=layer.GetLayerDefn();schema=[(definition.GetFieldDefn(i).GetName(),definition.GetFieldDefn(i).GetTypeName())for i in range(definition.GetFieldCount())];rows=vector_spec(name)
  if ds.GetLayerCount()!=1 or not actual.IsSame(crs)or layer.GetGeometryColumn()!='shape'or layer.GetFIDColumn()!='_source_pk'or schema!=vector_schema(name)or layer.GetFeatureCount()!=len(rows):raise FixtureError('source point schema/CRS changed')
  for feature,(geometry,props)in zip(layer,rows):
   actual=feature.GetGeometryRef()
   if (actual is None)!=(geometry is None)or(actual is not None and bytes(actual.ExportToWkb())!=geometry.wkb):raise FixtureError('source point full geometry/order changed')
   if {k:feature.GetField(k)for k,_ in schema}!=props:raise FixtureError('source point full attributes changed')
  feature=layer=ds=None
 return {n:digest(root/n)for n in SOURCES}

def overview_count(name):
 h,w=raster_spec(CASES[name][0])['shape'];count=0
 while max(h,w)>128:h,w=max(1,h//2),max(1,w//2);count+=1
 return count

def nearest_overviews(dataset,expected):
    import numpy as np
    band=dataset.GetRasterBand(1);previous=expected;h,w=expected.shape;dimensions=[]
    while max(h,w)>128:w,h=max(1,w//2),max(1,h//2);dimensions.append((w,h))
    if band.GetOverviewCount()!=len(dimensions):raise FixtureError('incorrect exact overview count')
    for i,shape in enumerate(dimensions):
        level=band.GetOverview(i)
        if (level.XSize,level.YSize)!=shape:raise FixtureError('overview dimensions differ')
        ys=np.floor(.5+np.arange(shape[1])*previous.shape[0]/shape[1]).astype(int);xs=np.floor(.5+np.arange(shape[0])*previous.shape[1]/shape[0]).astype(int);wanted=previous[np.ix_(ys,xs)]
        if not np.array_equal(level.ReadAsArray(),wanted,equal_nan=True) or not np.array_equal(level.GetMaskBand().ReadAsArray()!=0,np.isfinite(wanted)):raise FixtureError('complete nearest overview pixels or mask differ')
        previous=wanted
    level=band=None

def verify(root,names,expectations):
 import numpy as np
 from osgeo import gdal,osr
 from osgeo_utils.samples.validate_cloud_optimized_geotiff import validate
 if len(set(names))!=len(names)or any(n not in CASES for n in names):raise FixtureError('unknown output inventory')
 allowed={*SOURCES,'outputs','.addp-online-owner',ORACLE}
 stage=root/'.addp-publication'
 if stage.exists():
  if stage.is_symlink() or not stage.is_dir() or stage.stat().st_uid!=root.stat().st_uid or stage.stat().st_mode & 0o7777 != 0o700 or any(stage.iterdir()):
   raise FixtureError('publication staging must be owned, private and empty')
  allowed.add(stage.name)
 if {p.name for p in root.iterdir()}!=allowed or {p.name for p in(root/'outputs').iterdir()}!=set(names):raise FixtureError('unexpected private file or output')
 records={}
 result={'sources':verify_sources(root),'targets':{},'full_cog_checks':len(names),'full_source_pixels_verified':True,'full_source_vectors_verified':True}
 for name in names:
  spec=raster_spec(CASES[name][0]);wanted=np.array(expectations[name],dtype=np.float64);path=root/'outputs'/name;ds=gdal.Open(str(path));band=ds.GetRasterBand(1);reference=osr.SpatialReference();reference.ImportFromEPSG(spec['epsg']);reference.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER);actual_crs=ds.GetSpatialRef();actual_crs.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
  if ds.GetFileList()!=[str(path)]or ds.RasterCount!=1 or(ds.RasterYSize,ds.RasterXSize)!=spec['shape']or ds.GetGeoTransform()!=spec['grid']or not actual_crs.IsSame(reference)or ds.GetMetadata('IMAGE_STRUCTURE').get('LAYOUT')!='COG'or band.DataType!=gdal.GDT_Float64 or not math.isnan(band.GetNoDataValue())or band.GetScale()is not None or band.GetOffset()is not None or band.GetUnitType()!='points/m2':raise FixtureError('COG/grid/CRS/type/NaN/template metadata differs')
  actual=band.ReadAsArray()
  if not np.array_equal(actual,wanted,equal_nan=True)or not np.array_equal(actual==0,wanted==0)or not np.array_equal(band.GetMaskBand().ReadAsArray()!=0,np.isfinite(wanted)):raise FixtureError('complete independent density values/mask/zero differ')
  records[name]=actual.copy()
  nearest_overviews(ds,wanted)
  _,errors,_=validate(ds,full_check=True)
  if errors:raise FixtureError('COG layout invalid')
  band=ds=None;result['targets'][name]={'method':CASES[name][3]or'uniform',**digest(path),'cog_valid':True,'full_pixel_and_mask_verification':True,'independent_scalar_oracle_verified':True,'template_mask_ignored_verified':True,'nearest_overviews_verified':True,'legal_zero_verified':True,'kernel_and_uniform_methods_verified':True,'unit_points_per_square_metre_verified':True,'overview_count':overview_count(name),'has_overviews':bool(overview_count(name))}
 controls=[]
 for left,right in CONTROLS:
  if left in records and right in records:
   if not np.array_equal(records[left],records[right],equal_nan=True):raise FixtureError('actual point-order or template-isolation COGs differ')
   controls.append([left,right])
 result['actual_control_pairs_verified']=controls
 left,right,multiple=SCALE_CONTROL;scale_proof=None
 if left in records and right in records:
  # Product results are rounded once; compare within one final Float64 rounding of count-scaled density.
  # Exact per-pixel oracle equality above remains mandatory for both actual saved files.
  if not np.allclose(records[right],records[left]*multiple,rtol=3e-16,atol=0):raise FixtureError('actual triplicated point density differs')
  scale_proof=list(SCALE_CONTROL)
 result['actual_scale_control_verified']=scale_proof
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
        expectations = oracle(); raw = encoded({'schema':'addp.point-kernel-density-oracle/v1','scope':oracle_scope(root,names[0]),'expectations':expectations})
        with (root/ORACLE).open('xb') as stream: stream.write(raw)
        (root/ORACLE).chmod(0o444); anchor = hashlib.sha256(raw).hexdigest(); names=[]
    elif action == 'verify' and len(names)>=2 and all(re.fullmatch('[0-9a-f]{64}',v)for v in names[:2]):
        anchor, script_sha, names = names[0], names[1], names[2:]; path = root/ORACLE
        if path.is_symlink() or not path.is_file() or hashlib.sha256(path.read_bytes()).hexdigest() != anchor: raise FixtureError('oracle cache hash changed')
        envelope = json.loads(path.read_bytes())
        if envelope.get('schema')!='addp.point-kernel-density-oracle/v1' or envelope.get('scope')!=oracle_scope(root,script_sha):raise FixtureError('oracle root/run/source/script scope changed')
        if path.stat().st_mode & 0o222:raise FixtureError('oracle cache became writable')
        expectations = envelope['expectations']
        if set(expectations) != set(CASES): raise FixtureError('oracle scope changed')
    else: raise FixtureError('unknown oracle action or anchor')
    # Hosted binds the validated NFS root at its original path under /tmp.
    if any(candidate != root for candidate in Path(tempfile.gettempdir()).resolve().glob('addp-raster-*')):
        raise FixtureError('Runtime execution workspace residual')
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
    if action == 'verify': args = [os.environ['ADDP_ONLINE_RASTER_POINT_KERNEL_DENSITY_ORACLE_SHA256'],script_sha,*args]
    result = runtime_worker(action, root, args)
    if action == 'seed':
        with state.open('xb') as stream: stream.write(encoded(result))
    elif action != 'cleanup-oracle':
        if result['sources'] != json.loads(state.read_bytes())['sources']: raise FixtureError('source file changed')
        artifacts = Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR'])
        history = secret/(PREFIX+'-archives.json'); old = json.loads(history.read_bytes()) if history.exists() else {'sources': {}, 'targets': {}, 'oracle': {}}
        if action != 'oracle' and not history.is_file(): raise FixtureError('source archive history missing')
        result['archived_oracle']=archive_files(root,artifacts,[ORACLE],old['oracle'],PREFIX+'-oracle')
        result['archived_sources'] = archive_files(root, artifacts, SOURCES, old['sources'], 'raster-point-kernel-density-sources')
        result['archived_cogs'] = archive_files(root/'outputs', artifacts, sys.argv[2:], old['targets'], 'raster-point-kernel-density-cogs')
        history.write_bytes(encoded({'sources': result['archived_sources'], 'targets': result['archived_cogs'],'oracle':result['archived_oracle']}))
    return result

if __name__ == '__main__':
    try:
        result = worker(sys.argv[2], Path(sys.argv[3]), sys.argv[4:]) if sys.argv[1:2] == ['--worker'] else main(sys.argv[1])
        print(json.dumps(result, allow_nan=False, sort_keys=True))
    except Exception as error:
        print(f'Point-density fixture failed: {type(error).__name__}: {error}', file=sys.stderr); raise SystemExit(1)
