"""Grid-preserving semantic and instance segmentation. Only Inference interprets model tensors."""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import hashlib
import math
import re
from typing import Callable

import numpy as np
from osgeo import gdal


@dataclass(frozen=True)
class InstanceSpec:
    marker: str
    threshold: float
    min_pixels: int

    def validate(self):
        if (self.marker not in ("center", "distance") or not valid_threshold(self.threshold)
                or type(self.min_pixels) is not int or not 0 < self.min_pixels < 1 << 31):
            raise ValueError("invalid instance marker")


@dataclass(frozen=True)
class Model:
    profile_id: str
    profile_version: int
    deployment_id: str
    digest: str
    label: str
    width: int
    step: int
    threshold: float
    instance: InstanceSpec | None = None

    def validate(self):
        if self.instance is not None:
            self.instance.validate()
        validate_image_model(self)
        if not isinstance(self.label, str) or not self.label.strip():
            raise ValueError("invalid semantic segmentation profile")


BUILDING_INSTANCES = "building_instances"
MAX_PROMPT_MASKS = 64
PROMPT_TARGETS = ("building", BUILDING_INSTANCES, "road", "tree", "car")


@dataclass(frozen=True)
class PromptModel:
    profile_id: str
    profile_version: int
    deployment_id: str
    label: str
    width = 1024
    step = 832
    threshold = .5
    instance = None

    @property
    def labeled(self):
        return self.label == BUILDING_INSTANCES

    def validate(self):
        if (self.label not in PROMPT_TARGETS
                or not all(isinstance(v, str) and v.strip() for v in (self.profile_id, self.deployment_id))
                or type(self.profile_version) is not int or self.profile_version < 1):
            raise ValueError("invalid batch segmentation profile")


def validate_image_model(model):
    if (not all(isinstance(v, str) and v.strip() for v in (model.profile_id, model.deployment_id))
            or type(model.profile_version) is not int or model.profile_version < 1
            or not re.fullmatch(r"[0-9a-f]{64}", model.digest)
            or type(model.width) is not int or type(model.step) is not int
            or not 0 < model.step <= model.width <= 1024 or (model.width - model.step) % 2
            or not valid_threshold(model.threshold)):
        raise ValueError("invalid image model")


def valid_threshold(value):
    return type(value) in (int, float) and 0 < value < 1


def open_rgb(path: Path):
    source = gdal.OpenEx(str(path), gdal.OF_RASTER | gdal.OF_READONLY, allowed_drivers=["GTiff"],
                         open_options=["GEOREF_SOURCES=INTERNAL"])
    if source is None or source.RasterCount != 3 or source.GetFileList() != [str(path)]:
        raise ValueError("expected one RGB GeoTIFF")
    crs = source.GetSpatialRef()
    transform = source.GetGeoTransform(can_return_null=True)
    if (crs is None or not (crs.IsProjected() or crs.IsGeographic()) or crs.Validate() != 0
            or transform is None or not all(map(math.isfinite, transform))
            or gdal.InvGeoTransform(transform) is None):
        raise ValueError("invalid spatial reference")
    for i, color in enumerate((gdal.GCI_RedBand, gdal.GCI_GreenBand, gdal.GCI_BlueBand), 1):
        band = source.GetRasterBand(i)
        if band.DataType != gdal.GDT_Byte or band.GetColorInterpretation() != color:
            raise ValueError("expected byte RGB bands in order")
    return source


def _grid(source, path, width, height, dtype, bands=1):
    ds = gdal.GetDriverByName("GTiff").Create(str(path), width, height, bands, dtype,
                                             options=["TILED=YES", "COMPRESS=DEFLATE"])
    ds.SetSpatialRef(source.GetSpatialRef())
    a, b, c, d, e, f = source.GetGeoTransform()
    rx, ry = source.RasterXSize / width, source.RasterYSize / height
    ds.SetGeoTransform((a, b*rx, c*ry, d, e*rx, f*ry))
    return ds


def _reflect(start, size, length):
    # Mirror across the first/last pixel centre, including tiny edge rasters.
    if length == 1:
        return np.zeros(size, dtype=int)
    period = 2 * (length - 1)
    pos = np.arange(start, start + size) % period
    return np.minimum(pos, period - pos)


def _window(ds, x, y, model, turns):
    # Map the full core (even a partial edge tile) from the rotated view back
    # to source pixels. Reflect first, then rotate just this square RGB window.
    if turns % 2:
        x, y = y, x
    if turns in (1, 2):
        x = ds.RasterXSize - x - model.step
    if turns in (2, 3):
        y = ds.RasterYSize - y - model.step
    border = (model.width - model.step) // 2
    xs = _reflect(x - border, model.width, ds.RasterXSize)
    ys = _reflect(y - border, model.width, ds.RasterYSize)
    left, top = int(xs.min()), int(ys.min())
    pixels = ds.ReadAsArray(left, top, int(xs.max()) - left + 1, int(ys.max()) - top + 1)
    rgb = pixels[:, (ys-top)[:, None], xs-left].transpose(1, 2, 0)
    return (np.rot90(rgb, turns) if turns else rgb).tobytes()


def _blocks(width, height, step, start=0, stop=None):
    columns = math.ceil(width/step)
    for i in range(start, columns * math.ceil(height/step) if stop is None else stop):
        row, column = divmod(i, columns)
        x, y = column * step, row * step
        yield x, y, min(step, width-x), min(step, height-y)


def _region_blocks(w, h, step, width, height, regions):
    # Keep the original tile origins. Include the adjacent samples used by
    # bilinear restoration and evaluate shared tiles only once.
    needed = np.zeros(((h+step-1)//step, (w+step-1)//step), dtype=bool)
    for left, top, right, bottom in regions:
        x0, y0 = max(0, left*w//width-1), max(0, top*h//height-1)
        x1, y1 = right*w//width+1, bottom*h//height+1
        needed[y0//step:y1//step+1, x0//step:x1//step+1] = True
    for row, flags in enumerate(needed):
        y = row * step
        for col in np.flatnonzero(flags):
            x = int(col) * step
            yield x, y, min(step, w-x), min(step, h-y)


# Watershed and seed reconstruction require the complete working grid. The
# semantic path remains tiled and does not allocate these arrays.
MAX_INSTANCE_PIXELS = 4 << 20


def _decode(mask, seeds, spec):
    from scipy import ndimage
    from skimage.morphology import h_maxima
    from skimage.segmentation import watershed

    seeds[~mask] = 0
    if spec.marker == "center":
        peaks = h_maxima(seeds, spec.threshold, footprint=ndimage.generate_binary_structure(2, 1))
    else:
        peaks = seeds > spec.threshold
    markers, count = ndimage.label(mask & peaks)
    if not count:
        return markers
    labels = watershed(-ndimage.distance_transform_edt(mask), markers, mask=mask)
    keep = np.bincount(labels.ravel()) >= spec.min_pixels
    keep[0] = False
    # Dense positive IDs are local to this raster. Never merge deleted seeds.
    mapping = np.cumsum(keep, dtype=np.int32)
    mapping[~keep] = 0
    return mapping[labels]


def _instances(source, folder, mask, decode, check):
    width, height = source.RasterXSize, source.RasterYSize
    h, w = mask.shape
    masks = [source.GetRasterBand(i).GetMaskBand() for i in (1, 2, 3)]

    def blocks():
        for x, y, dx, dy in _blocks(width, height, 512):
            check()
            # Map source pixel centres using the actual odd-sized grid extent.
            xs = ((2*np.arange(x, x+dx)+1)*w)//(2*width)
            ys = ((2*np.arange(y, y+dy)+1)*h)//(2*height)
            invalid = np.zeros((dy, dx), dtype=bool)
            for band in masks:
                invalid |= band.ReadAsArray(x, y, dx, dy) == 0
            yield x, y, xs, ys, invalid

    # A narrow NoData gap cannot be allowed to join objects at coarse scale.
    for _, _, xs, ys, invalid in blocks():
        iy, ix = np.nonzero(invalid)
        mask[ys[iy], xs[ix]] = False
    labels = decode(mask)
    output = folder / "instances.tif"
    ds = _grid(source, output, width, height, gdal.GDT_Int32)
    band = ds.GetRasterBand(1)
    band.SetNoDataValue(-1)
    for x, y, xs, ys, invalid in blocks():
        values = labels[ys[:, None], xs]
        values[invalid] = -1
        band.WriteArray(values, x, y)
    ds.FlushCache()
    band = ds = None
    return output


def predict_grid(source, folder: Path, model: Model | PromptModel, scale: int,
                 predict: Callable[[Model | PromptModel, bytes], tuple[Model | PromptModel, np.ndarray]], check: Callable[[], None], regions=None, *, multi_view=False):
    """Compute one bounded window at a time, with global pixel alignment at both resamplings."""
    result, count, _ = _run_grid(source, folder, model, scale, predict, check, regions, multi_view)
    return result, count


def _checkpoint_hash(ds, identity, completed, check, *, max_score, destination=None):
    """Hash logical cells in bounded chunks, independent of GeoTIFF compression."""
    digest = hashlib.sha256(f"{identity}/{completed}".encode())
    for i in range(1, ds.RasterCount + 1):
        band = ds.GetRasterBand(i)
        for n, (x, y, dx, dy) in enumerate(_blocks(ds.RasterXSize, ds.RasterYSize, 512)):
            if n % 32 == 0:
                check()
            data = band.ReadAsArray(x, y, dx, dy)
            if not np.isfinite(data).all() or data.min() < 0 or data.max() > max_score:
                raise ValueError("invalid partition scores")
            digest.update(data.astype(data.dtype.newbyteorder("<"), copy=False).tobytes())
            if destination is not None:
                destination.GetRasterBand(i).WriteArray(data, x, y)
    return digest.hexdigest()


def _resume(previous, target, identity, completed, max_score, check):
    saved = gdal.OpenEx(str(previous), gdal.OF_RASTER | gdal.OF_READONLY, allowed_drivers=["GTiff"],
                        open_options=["GEOREF_SOURCES=INTERNAL"])
    if (saved is None or saved.GetFileList() != [str(previous)]
            or saved.RasterXSize != target.RasterXSize or saved.RasterYSize != target.RasterYSize
            or saved.RasterCount != target.RasterCount
            or any(saved.GetRasterBand(i).DataType != target.GetRasterBand(i).DataType
                   for i in range(1, target.RasterCount+1))
            or saved.GetGeoTransform() != target.GetGeoTransform()
            or saved.GetSpatialRef() is None or not saved.GetSpatialRef().IsSame(target.GetSpatialRef())
            or saved.GetMetadataItem("ADDP_SEGMENT_ID") != identity
            or saved.GetMetadataItem("ADDP_COMPLETED") != str(completed)):
        raise ValueError("incorrect segmentation partition")
    checksum = _checkpoint_hash(saved, identity, completed, check, max_score=max_score, destination=target)
    if saved.GetMetadataItem("ADDP_CHECKSUM") != checksum:
        raise ValueError("segmentation partition checksum mismatch")


def _seam_pairs(left, right):
    """Match local IDs only with strict majority overlap in their shared strip."""
    size = MAX_PROMPT_MASKS + 1
    counts = np.bincount((left.astype(np.int32)*size + right).ravel(),
                         minlength=size*size).reshape(size, size)
    union = counts.sum(0) + counts.sum(1)[:, None] - counts
    # Non-overlapping instance IDs imply at most one IoU > 1/2 per row or column.
    a, b = np.nonzero((counts >= 30) & (2*counts > union))
    foreground = (a > 0) & (b > 0)
    return zip(a[foreground], b[foreground])


def _stitch_buildings(atlas, model, w, h, check):
    """Keep overlaps until the final partition. Number components after masking NoData."""
    n, step = model.width, model.step
    overlap = n - step
    border = overlap // 2
    columns = math.ceil(w / step)
    parent = np.arange(columns * math.ceil(h / step) * MAX_PROMPT_MASKS + 1, dtype=np.int32)
    output = np.zeros((h, w), dtype=np.int32)
    band = atlas.GetRasterBand(1)

    def root(i):
        while parent[i] != i:
            parent[i] = parent[parent[i]]
            i = parent[i]
        return i

    for index, (x, y, dx, dy) in enumerate(_blocks(w, h, step)):
        check()
        u, v = x//step*n, y//step*n
        tile = band.ReadAsArray(u, v, n, n)
        offset = index * MAX_PROMPT_MASKS
        if x:
            left = band.ReadAsArray(u-overlap, v, overlap, n)
            for a, b in _seam_pairs(left, tile[:, :overlap]):
                parent[root(offset+b)] = root(offset-MAX_PROMPT_MASKS+a)
        if y:
            above = band.ReadAsArray(u, v-overlap, n, overlap)
            for a, b in _seam_pairs(above, tile[:overlap]):
                parent[root(offset+b)] = root(offset-columns*MAX_PROMPT_MASKS+a)
        core = tile[border:border+dy, border:border+dx].astype(np.int32)
        output[y:y+dy, x:x+dx] = np.where(core, core+offset, 0)
    for i in range(1, len(parent)):
        parent[i] = root(i)
    return parent[output]


def _run_grid(source, folder, model, scale, predict, check, regions, multi_view,
              partition=None, previous=None, tenant_id=None, threshold=None):
    model.validate()
    if type(scale) is not int or scale not in (1, 2, 4):
        raise ValueError("invalid working scale")
    width, height = source.RasterXSize, source.RasterYSize
    w, h = (width + scale - 1)//scale, (height + scale - 1)//scale
    labeled = isinstance(model, PromptModel) and model.labeled
    if labeled and regions is not None:
        raise ValueError("building instances require a complete grid")
    if (model.instance or labeled) and w*h > MAX_INSTANCE_PIXELS:
        raise ValueError("instance working grid too large")
    if multi_view and (not model.instance or regions is not None):
        raise ValueError("multiple views require a complete instance grid")
    if (previous is not None) != (partition is not None and partition.index > 1):
        raise ValueError("incorrect segmentation input")
    if partition and regions is not None:
        raise ValueError("partitioned review is not supported")

    def windows(cols, rows):
        return math.ceil(cols/model.step) * math.ceil(rows/model.step) * (4 if multi_view else 1)

    cw, ch = (w+1)//2, (h+1)//2
    fine = windows(w, h)
    total = fine + (windows(cw, ch) if multi_view else 0)
    start, stop = partition.bounds(total) if partition else (0, total)
    summary = partition.summary(total) if partition else {}
    partial = stop < total
    prompt = isinstance(model, PromptModel)
    path = folder / "probability.tif"
    scores = None
    max_score = 4 if multi_view else 1
    if labeled:
        # Store whole windows, including both sides of each seam. No model replay on resume.
        if total * model.width**2 > 128 << 20:
            raise ValueError("building window grid too large")
        max_score = MAX_PROMPT_MASKS
        scores = _grid(source, path, math.ceil(w/model.step)*model.width,
                       math.ceil(h/model.step)*model.width, gdal.GDT_Byte)
    elif not model.instance or partition:
        bands = 4 if multi_view else (2 if model.instance else 1)
        scores = _grid(source, path, w, h, gdal.GDT_Byte if prompt else gdal.GDT_Float32, bands)
    if partition:
        check()
        algorithm = f"segmentation/v1/{model.width}/{model.step}"
        identity = partition.identity(source, tenant_id, model, scale, None, threshold, multi_view, algorithm)
        if previous is not None:
            _resume(previous, scores, identity, partition.index-1, max_score, check)

    # Instance directions can straddle a partition boundary. Persist unaveraged
    # sums in native order. The coarse planes occupy the top left of bands 3/4.
    if model.instance:
        if previous is not None:
            planes = scores.ReadAsArray()
        else:
            planes = np.zeros((4 if multi_view and partition else 2, h, w), np.float32)
        target = planes[:2]
    else:
        target = scores
    count = _predict_scale(source, model, w, h, predict, check, regions, multi_view, target, start, min(fine, stop))
    if multi_view and stop > fine:
        coarse = planes[2:, :ch, :cw] if partition else np.zeros((2, ch, cw), np.float32)
        count += _predict_scale(source, model, cw, ch, predict, check, None, True, coarse,
                                max(0, start-fine), stop-fine)
    if partition and count != stop-start:
        raise ValueError("incomplete segmentation partition")
    if partial:
        if model.instance:
            scores.WriteArray(planes)
        checksum = _checkpoint_hash(scores, identity, partition.index, check, max_score=max_score)
        scores.SetMetadataItem("ADDP_SEGMENT_ID", identity)
        scores.SetMetadataItem("ADDP_COMPLETED", str(partition.index))
        scores.SetMetadataItem("ADDP_CHECKSUM", checksum)
        scores.FlushCache()
        target = scores = None
        if path.stat().st_size > 512 << 20:
            raise ValueError("segmentation partition too large")
        check()
        return path, count, summary
    if multi_view:
        from scipy.ndimage import zoom
        check()
        target *= .25
        coarse *= .25
        # Fuse only foreground. Coarse seeds can collapse adjacent buildings.
        delta = zoom(coarse[0], (h/ch, w/cw), order=1, grid_mode=True, mode="nearest")
        delta -= target[0]
        delta /= np.where(delta < 0, np.float32(3), np.float32(2))
        target[0] += delta
    if labeled:
        return _stitch_buildings(scores, model, w, h, check), count, summary
    if model.instance:
        return target, count, summary
    scores.FlushCache()
    # Restore the full extent exactly once, after the last partition.
    restored = gdal.Translate("", scores, format="VRT", width=width, height=height,
                              resampleAlg="nearest" if prompt else "bilinear") if (w, h) != (width, height) else scores
    return restored, count, summary


def _predict_scale(source, model, w, h, predict, check, regions, multi_view, target, start, stop):
    if start >= stop:
        return 0
    width, height = source.RasterXSize, source.RasterYSize
    # A VRT fixes the global source extent. Independently rounding source rectangles
    # per window shifts odd-sized grids and creates seams.
    work = gdal.Translate("", source, format="VRT", width=w, height=h, resampleAlg="average",
                          overviewLevel="NONE") if (w, h) != (width, height) else source
    shape = (model.width, model.width)
    if model.instance:
        shape = (2, *shape)
    border = (model.width - model.step)//2
    count = 0
    offset = 0
    labeled = isinstance(model, PromptModel) and model.labeled
    for turns in range(4 if multi_view else 1):
        # A strided view puts the predicted core directly back in native order.
        if model.instance:
            view = np.rot90(target, turns, axes=(1, 2))
        cols, rows = (h, w) if turns % 2 else (w, h)
        if regions is None:
            size = math.ceil(cols/model.step) * math.ceil(rows/model.step)
            blocks = _blocks(cols, rows, model.step, max(0, start-offset), min(size, stop-offset))
            offset += size
        else:
            blocks = _region_blocks(w, h, model.step, width, height, regions)
        for x, y, dx, dy in blocks:
            check()
            actual, tile = predict(model, _window(work, x, y, model, turns))
            if (actual != model or not isinstance(tile, np.ndarray) or tile.dtype != np.float32
                    or tile.shape != shape
                    or not np.isfinite(tile).all() or tile.min() < 0 or tile.max() > (MAX_PROMPT_MASKS if labeled else 1)):
                raise ValueError("inconsistent inference result")
            if labeled:
                if not np.equal(tile, np.floor(tile)).all():
                    raise ValueError("invalid building window labels")
                target.GetRasterBand(1).WriteArray(tile, x//model.step*model.width, y//model.step*model.width)
                count += 1
                continue
            core = tile[..., border:border+dy, border:border+dx]
            if not model.instance:
                if isinstance(model, PromptModel) and not np.all((core == 0) | (core == 1)):
                    raise ValueError("invalid prompt mask")
                target.GetRasterBand(1).WriteArray(core, x, y)
            elif turns:
                view[:, y:y+dy, x:x+dx] += core
            else:
                view[:, y:y+dy, x:x+dx] = core
            count += 1
    return count


def segment(source, folder, model, scale, threshold, predict, check, *, multi_view=False,
            partition=None, previous=None, tenant_id=None):
    if not valid_threshold(threshold):
        raise ValueError("invalid threshold")
    restored, count, summary = _run_grid(source, folder, model, scale, predict, check, None, multi_view,
                                         partition, previous, tenant_id, threshold)
    if not summary.get("complete", True):
        return restored, count, summary
    if isinstance(model, PromptModel) and model.labeled:
        from skimage.measure import label
        summary["nodata"] = -1
        return _instances(source, folder, restored, lambda ids: label(ids, connectivity=1), check), count, summary
    if model.instance:
        summary["nodata"] = -1
        return _instances(source, folder, restored[0] >= threshold,
                          lambda mask: _decode(mask, restored[1], model.instance), check), count, summary
    summary["nodata"] = 255
    width, height = source.RasterXSize, source.RasterYSize
    output = folder / "classes.tif"
    classes = _grid(source, output, width, height, gdal.GDT_Byte)
    band = classes.GetRasterBand(1)
    band.SetNoDataValue(255)
    masks = [source.GetRasterBand(i).GetMaskBand() for i in (1, 2, 3)]
    for x, y, dx, dy in _blocks(width, height, 512):
        check()
        values = restored.ReadAsArray(x, y, dx, dy)
        labels = (values >= threshold).astype(np.uint8)
        for mask in masks:
            labels[mask.ReadAsArray(x, y, dx, dy) == 0] = 255
        band.WriteArray(labels, x, y)
    classes.FlushCache()
    band = classes = restored = None
    return output, count, summary
