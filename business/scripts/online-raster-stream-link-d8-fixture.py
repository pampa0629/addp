#!/usr/bin/env python3
"""Owned NFS fixture and independent whole-pixel oracle for D8 stream link."""
from __future__ import annotations
from functools import lru_cache
import hashlib
import importlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

SUITE = 'raster-stream-link-d8-persistence'
RUNTIME = 'addp-raster-stream-link-d8-runtime'
SOURCE_ARCHIVE = 'stream-link-d8-sources'
COG_ARCHIVE = 'stream-link-d8-cogs'
CASES = {'links.cog.tif':('directions.tif','streams.tif',2,2,'direct'),
         'threshold.cog.tif':('directions.tif',None,2,1,'threshold'),
         'dem-links.cog.tif':('dem.tif',None,2,1,'direction'),
         'filled-links.cog.tif':('bowl.tif',None,2,1,'fill'),
         'empty-links.cog.tif':('directions.tif','empty-streams.tif',2,2,'empty'),
         'invalid-links.cog.tif':('directions.tif','streams.tif',3,3,'invalid')}
TARGETS=tuple(CASES)
SOURCES=('directions.tif','streams.tif','empty-streams.tif','dem.tif','bowl.tif',
         'broken-streams.tif','nonbinary-streams.tif','coverage-streams.tif','shifted-streams.tif',
         'code.tif','code-streams.tif','cycle.tif')
TRANSFORM=(500000.,2.,0.,3000000.,0.,-3.)
WIDTH,HEIGHT=519,515
FIRST_ROW=508
NEIGHBOURS=((-1,-1,32),(-1,0,64),(-1,1,128),(0,-1,16),(0,1,1),(1,-1,8),(1,0,4),(1,1,2))


class FixtureError(RuntimeError):
    pass


def command(args, **kwargs):
    try:
        return subprocess.run(args, check=True, capture_output=True, text=True, timeout=120, **kwargs).stdout.strip()
    except subprocess.CalledProcessError as error:
        # Keep the worker's actual verification failure; stdout and stdin may
        # contain fixture state and are deliberately excluded from diagnostics.
        detail = (error.stderr or '').strip()[-4000:] or 'no stderr diagnostic'
        raise FixtureError(f'fixture command failed (exit {error.returncode}): {detail}') from error


if sys.argv[1:2] != ['--worker']:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
    from scripts.utils.online_nfs_fixture import NFSExport, FixtureError, run_runtime_worker
    archive_files = importlib.import_module('business.scripts.online-raster-zonal-percentile-fixture').archive_files


def guard(env=os.environ):
    return NFSExport('stream-link-d8', command).guard(env)


def owned_root(secret):
    return NFSExport('stream-link-d8', command).owned_root(secret, os.environ['ADDP_ONLINE_TEST_RUN_ID'])


def digest(path):
    if path.is_symlink() or not path.is_file() or path.stat().st_size <= 0:
        raise FixtureError('expected a positive-size ordinary owned file')
    return {'sha256': hashlib.sha256(path.read_bytes()).hexdigest(), 'size_bytes': path.stat().st_size}


def point(x, y):
    a,b,c,d,e,f = TRANSFORM
    return a+b*x+c*y, d+e*x+f*y


def crs():
    from osgeo import osr
    result=osr.SpatialReference();result.ImportFromEPSG(3857);return result


def direction_arrays():
    import numpy as np
    values=np.full((HEIGHT,WIDTH),np.nan);values[FIRST_ROW:,:]=1.;values[FIRST_ROW:,-1]=0
    alpha=np.full(values.shape,255.);mask=np.full(values.shape,255,np.uint8)
    # Every removed centre's western predecessor becomes a legal open zero.
    for row,col in ((510,100),(511,200),(512,300),(513,400),(514,510)):
        values[row,col-1]=0
    values[510,100]=np.nan;values[511,200]=np.inf
    values[512,300]=3;alpha[512,300]=0
    values[513,400]=3;alpha[513,400]=np.nan
    values[514,510]=3;mask[514,510]=0
    # Two rank-2 branches make rank 3 across the 512 seam; later rank-1
    # tributaries must not uplinks it. All river edges reach the right outlet.
    for (row,col),code in { (1,1):2,(1,3):8,(2,2):2,(5,1):128,(5,3):32,(4,2):128,
            (2,4):8,(3,3):1,(3,4):1,(3,5):1,(3,6):1,(3,7):1,(3,8):0,(2,6):4}.items():
        values[FIRST_ROW+row,510+col]=code
    # Diagonal crossings stay separate; the third outlet is a one-cell confluence.
    for cell,code in {(508,20):0,(508,21):0,(509,20):128,(509,21):32,
                      (508,40):0,(509,39):128,(509,41):32}.items():values[cell]=code
    alpha[511,515]=128
    return values,alpha,mask


def effective(values,alpha,mask):
    import numpy as np
    return np.where(np.isfinite(values)&(values!=-9999)&np.isfinite(alpha)&(alpha>0)&(mask!=0),values,np.nan)


def binary_values():
    import numpy as np
    values,alpha,mask=direction_arrays();valid=np.isfinite(effective(values,alpha,mask))
    result=np.where(valid,0.,np.nan)
    for row,col in ((1,1),(1,3),(2,2),(5,1),(5,3),(4,2),(2,4),(3,3),(3,4),(3,5),(3,6),(3,7),(3,8),(2,6)):
        result[FIRST_ROW+row,510+col]=1
    for cell in ((508,20),(508,21),(509,20),(509,21),(508,40),(509,39),(509,41)):result[cell]=1
    # Hidden nonbinary values are excluded by each source's native validity.
    result[511,200]=np.inf;result[512,300]=result[513,400]=result[514,510]=3
    return result,alpha,mask


def dem_values(filled=False):
    import numpy as np
    result=np.full((HEIGHT,WIDTH),np.nan)
    result[FIRST_ROW:,:]=np.arange(WIDTH,0,-1,dtype=float)
    if filled:result[FIRST_ROW+1:-1,1:-1]=-2
    return result


def seed(root):
    import numpy as np
    from osgeo import gdal
    if any((root/name).exists() for name in SOURCES) or list((root/'outputs').iterdir()):
        raise FixtureError('refusing to overwrite existing fixture data')
    for name in SOURCES:
        values,alpha,mask=binary_values() if 'streams' in name else direction_arrays()
        if name in ('dem.tif','bowl.tif'):
            values=dem_values(name=='bowl.tif');alpha[:]=255;mask[:]=255
        elif name=='cycle.tif':values[509,10]=1;values[509,11]=16
        elif name=='empty-streams.tif':values=np.where(np.isfinite(effective(values,alpha,mask)),0.,np.nan)
        elif name=='broken-streams.tif':values[511,514]=0
        elif name=='nonbinary-streams.tif':values[509,100]=2
        elif name=='coverage-streams.tif':values[509,100]=np.nan
        elif name=='code-streams.tif':
            values[:]=np.nan;values[509,100]=1;alpha[:]=255;mask[:]=255
        if name=='code.tif':
            dataset=gdal.GetDriverByName('GTiff').Create(str(root/name),WIDTH,HEIGHT,2,gdal.GDT_UInt64,['TILED=YES','COMPRESS=DEFLATE'])
            dataset.SetProjection(crs().ExportToWkt());dataset.SetGeoTransform(TRANSFORM)
            for index in (1,2):
                data=np.full((HEIGHT,WIDTH),2**53,dtype=np.uint64)
                if index==2:data[509,100]=2**53+1
                band=dataset.GetRasterBand(index);band.WriteArray(data);band.SetNoDataValueAsUInt64(2**53);band=None
            dataset=None;continue
        dataset=gdal.GetDriverByName('GTiff').Create(str(root/name),WIDTH,HEIGHT,4,gdal.GDT_Float64,['TILED=YES','COMPRESS=DEFLATE'])
        dataset.SetProjection(crs().ExportToWkt())
        dataset.SetGeoTransform((500001.,2.,0.,3000000.,0.,-3.) if name=='shifted-streams.tif' else TRANSFORM)
        # Band 1 is deliberately unsuitable as direction and differs from the
        # selected river mask. Band 3 is all NoData for the all-invalid chain.
        for index,data in enumerate((np.full(values.shape,.25),np.where(np.isnan(values),-9999,values),np.full(values.shape,-9999.),alpha),1):
            band=dataset.GetRasterBand(index);band.WriteArray(data);band.SetNoDataValue(-9999);band=None
        dataset.GetRasterBand(2).SetUnitType('metre' if name in ('dem.tif','bowl.tif') else 'classification')
        dataset.GetRasterBand(4).SetColorInterpretation(gdal.GCI_AlphaBand)
        with gdal.config_option('GDAL_TIFF_INTERNAL_MASK','YES'):dataset.CreateMaskBand(gdal.GMF_PER_DATASET)
        dataset.GetRasterBand(1).GetMaskBand().WriteArray(mask)
        if dataset.GetFileList()!=[str(root/name)]:raise FixtureError('source must be self-contained')
        dataset=None
    return {'sources':{name:digest(root/name) for name in SOURCES}}


@lru_cache(maxsize=6)
def expected_directions(name):
    import numpy as np
    if name not in CASES:raise FixtureError('unknown exact stream link target')
    if name=='invalid-links.cog.tif':return np.full((HEIGHT,WIDTH),np.nan)
    if CASES[name][4] not in ('direction','fill'):
        result=effective(*direction_arrays());result.flags.writeable=False;return result
    values=dem_values()
    if name=='filled-links.cog.tif':values[FIRST_ROW+1:-1,1:-1]=1.
    result=np.full(values.shape,np.nan);result[FIRST_ROW:,:]=1.;result[FIRST_ROW:,-1]=0
    # Interior filled flats take the horizontal shortest centre path to the
    # right open edge. Only the perimeter has a strict-downhill slope choice.
    if name=='filled-links.cog.tif':
        import math
        for row,col in np.argwhere(np.isfinite(values)):
            if row not in (FIRST_ROW,HEIGHT-1) and col not in (0,WIDTH-1):continue
            candidates=[]
            for dy,dx,code in NEIGHBOURS:
                y,x=row+dy,col+dx
                if 0<=y<HEIGHT and 0<=x<WIDTH and values[y,x]<values[row,col]:
                    candidates.append((-(values[row,col]-values[y,x])/math.hypot(dx*2,dy*3),y,x,code))
            result[row,col]=min(candidates)[-1] if candidates else 0
    result.flags.writeable=False;return result


def incoming_cells(directions,selected):
    # Scalar fixture-only reverse adjacency. No production graph is imported.
    import numpy as np
    incoming={int(row*WIDTH+col):[] for row,col in np.argwhere(selected)}
    for cell in incoming:
        row,col=divmod(cell,WIDTH);code=directions[row,col]
        if code==0:continue
        step=next(((dy,dx) for dy,dx,value in NEIGHBOURS if value==code),None)
        if step is None:raise FixtureError('oracle invalid direction')
        y,x=row+step[0],col+step[1];target=y*WIDTH+x
        if not (0<=y<HEIGHT and 0<=x<WIDTH and target in incoming):raise FixtureError('oracle stream break')
        incoming[target].append(cell)
    return incoming


def backward_oracle(directions):
    # Independent reverse DFS for the accumulation threshold, not link labels.
    import numpy as np
    valid=np.isfinite(directions);incoming=incoming_cells(directions,valid)
    memo={};active=set()
    for origin in incoming:
        stack=[(origin,False)]
        while stack:
            cell,expanded=stack.pop()
            if cell in memo:continue
            if expanded:
                memo[cell]=sum(memo[d]+1 for d in incoming[cell]);active.remove(cell)
            else:
                if cell in active:raise FixtureError('oracle direction cycle')
                active.add(cell);stack.append((cell,True));stack.extend((d,False) for d in incoming[cell] if d not in memo)
    result=np.where(valid,0.,np.nan)
    for cell,value in memo.items():result.flat[cell]=value
    result.flags.writeable=False;return result


def walk_oracle(directions,streams):
    # Each river origin walks upstream independently to its unique segment start.
    # This uses neither the production indegree queue nor forward label propagation.
    import numpy as np
    valid=np.isfinite(directions);incoming=incoming_cells(directions,valid&(streams==1))
    starts={cell:index+1 for index,cell in enumerate(sorted(c for c,donors in incoming.items() if len(donors)!=1))}
    result=np.where(valid,0.,np.nan)
    for origin in incoming:
        cell=origin;seen=set()
        while cell not in starts:
            if cell in seen:raise FixtureError('oracle river cycle')
            seen.add(cell);cell=incoming[cell][0]
        result.flat[origin]=starts[cell]
    result.flags.writeable=False;return result


@lru_cache(maxsize=6)
def expected_streams(name):
    import numpy as np
    directions=expected_directions(name);stage=CASES[name][4]
    if stage in ('threshold','direction','fill'):
        return np.where(np.isfinite(directions),np.where(backward_oracle(directions)>=2,1.,0.),np.nan)
    if stage=='invalid':return np.full(directions.shape,np.nan)
    values=effective(*binary_values())
    return np.where(np.isfinite(directions),0.,np.nan) if stage=='empty' else values


@lru_cache(maxsize=6)
def expected_pixels(name):
    return walk_oracle(expected_directions(name),expected_streams(name))


DIRECT_STARTS=((508,40),(509,20),(509,21),(509,39),(509,41),(509,511),(509,513),
               (510,512),(510,514),(510,516),(511,513),(511,516),(512,512),(513,511),(513,513))


def link_evidence(actual,name):
    import numpy as np
    expected=expected_pixels(name);directions=expected_directions(name);streams=expected_streams(name)
    if not np.array_equal(actual,expected,equal_nan=True):raise FixtureError('independent complete stream links differ')
    if np.any(actual[np.isfinite(directions)&(streams==0)]!=0):raise FixtureError('nonriver centres must be valid zero')
    incoming=incoming_cells(directions,np.isfinite(directions)&(streams==1))
    starts=sorted(cell for cell,donors in incoming.items() if len(donors)!=1)
    ids,counts=np.unique(actual[streams==1],return_counts=True)
    if ids.tolist()!=list(range(1,len(starts)+1)) or int(counts.sum())!=len(incoming):
        raise FixtureError('link IDs or unique river coverage differ')
    if any(actual.flat[cell]!=index+1 for index,cell in enumerate(starts)):
        raise FixtureError('start row/column numbering differs')
    if name=='links.cog.tif':
        if [divmod(cell,WIDTH) for cell in starts]!=list(DIRECT_STARTS):raise FixtureError('hand-computed starts differ')
        facts={(510,512):8,(512,512):13,(511,513):11,(511,514):11,(511,515):11,
               (511,516):12,(511,517):12,(511,518):12,(508,40):1,
               (508,21):2,(509,20):2,(508,20):3,(509,21):3}
        if any(actual[cell]!=value for cell,value in facts.items()):raise FixtureError('confluence, crossing or terminal ownership differs')
        if counts.tolist()!=[1,2,2,1,1,1,1,1,1,1,3,3,1,1,1]:raise FixtureError('hand-computed link coverage differs')
    return {'stream_links_verified':True,'start_order_verified':True,'unique_coverage_verified':True,
            'stream_closure_verified':True,'confluence_verified':True,'zero_background_verified':True,
            'river_pixels':int((streams==1).sum()),'zero_pixels':int((np.isfinite(directions)&(streams==0)).sum()),
            'link_count':len(starts),'link_ids':ids.astype(int).tolist(),'link_pixel_counts':counts.astype(int).tolist(),
            'start_coordinates':[list(divmod(cell,WIDTH)) for cell in starts]}


def artifact_expectation(name):
    if name not in CASES:raise FixtureError('unknown exact stream link target')
    corners=[point(x,y) for x,y in ((0,0),(WIDTH,0),(0,HEIGHT),(WIDTH,HEIGHT))]
    return {'width':WIDTH,'height':HEIGHT,'band_count':1,'source_crs':'EPSG:3857','extent_srid':3857,
        'transform':list(TRANSFORM),'band_nodata':None,
        'extent':[min(p[0] for p in corners),min(p[1] for p in corners),max(p[0] for p in corners),max(p[1] for p in corners)]}


def verify(root,names):
    import numpy as np
    from osgeo import gdal,osr
    from osgeo_utils.samples.validate_cloud_optimized_geotiff import validate
    if len(set(names))!=len(names) or any(name not in TARGETS for name in names):raise FixtureError('invalid exact stream link target inventory')
    if sorted(p.name for p in root.iterdir())!=sorted([*SOURCES,'outputs','.addp-online-owner']):raise FixtureError('unexpected source sidecar or temporary file')
    if sorted(p.name for p in (root/'outputs').iterdir())!=sorted(names):raise FixtureError('unexpected output, sidecar or temporary file')
    result={'sources':{name:digest(root/name) for name in SOURCES},'targets':{}}
    for name in names:
        path=root/'outputs'/name;fact=digest(path);dataset=gdal.Open(str(path))
        if dataset is None or dataset.GetDriver().ShortName!='GTiff' or dataset.RasterCount!=1:raise FixtureError('expected one-band GeoTIFF')
        if (dataset.RasterXSize,dataset.RasterYSize,dataset.GetGeoTransform())!=(WIDTH,HEIGHT,TRANSFORM):raise FixtureError('source grid changed')
        actual_crs=osr.SpatialReference(wkt=dataset.GetProjection())
        if not actual_crs.IsSame(crs()):raise FixtureError('source CRS changed')
        band=dataset.GetRasterBand(1);actual=band.ReadAsArray();expected=expected_pixels(name)
        if band.DataType!=gdal.GDT_Float64 or band.GetNoDataValue() is None or not np.isnan(band.GetNoDataValue()):raise FixtureError('Float64 or NaN NoData changed')
        if not np.array_equal(actual,expected,equal_nan=True):raise FixtureError('complete pixel values differ')
        if not np.array_equal(band.GetMaskBand().ReadAsArray(),np.where(np.isfinite(expected),255,0)):raise FixtureError('complete pixel mask differs')
        if validate(dataset,full_check=True)[1]:raise FixtureError('COG full layout validation failed')
        if band.GetOverviewCount()<1:raise FixtureError('expected COG overviews for cross-block image')
        if band.GetColorTable() is not None or band.GetUnitType()!='' or band.GetScale() is not None or band.GetOffset() is not None:raise FixtureError('source unit/scale/offset/color metadata leaked')
        for index in range(band.GetOverviewCount()):
            overview=band.GetOverview(index).ReadAsArray();valid=np.isfinite(overview)
            if not set(np.unique(overview[valid]))<=set(np.unique(expected[np.isfinite(expected)])):raise FixtureError('overview invented a stream link links')
        result['targets'][name]={**fact,'cog_valid':True,'has_overviews':True,'full_pixel_and_mask_verification':True,
            'valid_pixels':int(np.isfinite(expected).sum()),**link_evidence(actual,name)}
        band=dataset=None
    return result


def worker(action, root, names):
    if action not in {'seed','verify'}:raise FixtureError('unknown worker action')
    if action=='verify' and list(Path(tempfile.gettempdir()).glob('addp-raster-*')):
        raise FixtureError('Runtime raster execution workspace has residuals')
    return seed(root) if action=='seed' else {**verify(root,names),'runtime_workspaces_removed':True}


def runtime_worker(action, root, names=()):
    return run_runtime_worker(command,RUNTIME,SUITE,Path(__file__),action,root,names)


def main(action):
    secret=guard()
    if action in {'start','stop'}:
        return NFSExport('stream-link-d8',command).lifecycle(action,secret,os.environ['ADDP_ONLINE_TEST_RUN_ID'])
    root=owned_root(secret)
    if action not in {'seed', 'verify'}:
        raise FixtureError('unknown fixture action')
    state = secret/'stream-link-d8-source.json'
    names = sys.argv[2:] if action == 'verify' else []
    result = runtime_worker(action, root, names)
    previous = json.loads(state.read_bytes()) if action == 'verify' else {'sources': {}, 'targets': {}}
    if action == 'verify' and result['sources'] != previous['source_facts']:
        raise FixtureError('source file changed')
    if set(result['sources']) != set(SOURCES) or set(result.get('targets', {})) != set(names):
        raise FixtureError('physical source or COG inventory differs')
    artifacts = Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR'])
    archives = {}
    for category, source, allowed, prefix in (
        ('sources', root, SOURCES, SOURCE_ARCHIVE),
        ('targets', root/'outputs', names, COG_ARCHIVE),
    ):
        receipts = archive_files(source, artifacts, allowed, previous[category], prefix)
        for name, receipt in receipts.items():
            fact = result[category][name]
            if receipt != {'path': prefix+'/'+name, 'size_bytes': fact['size_bytes'], 'sha256': fact['sha256']}:
                raise FixtureError('archived bytes differ from independently verified file')
        archives[category] = receipts
    with state.open('x' if action == 'seed' else 'w') as stream:
        json.dump({**archives, 'source_facts': result['sources']}, stream)
    return {**result, 'archived_sources': archives['sources'], 'archived_cogs': archives['targets']}


if __name__=='__main__':
    try:
        result=worker(sys.argv[2],Path(sys.argv[3]),sys.argv[4:]) if sys.argv[1:2]==['--worker'] else main(sys.argv[1])
        print(json.dumps(result,sort_keys=True))
    except Exception as error:
        print(f'Raster D8 stream link fixture failed: {type(error).__name__}: {error}',file=sys.stderr);raise SystemExit(1)
