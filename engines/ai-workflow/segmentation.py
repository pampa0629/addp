"""Grid-preserving semantic and instance segmentation. Only Inference interprets model tensors."""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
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


PROMPT_TARGETS = ("building", "road", "tree", "car")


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


def _grid(source, path, width, height, dtype):
    ds = gdal.GetDriverByName("GTiff").Create(str(path), width, height, 1, dtype,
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


def _blocks(width, height, step):
    for y in range(0, height, step):
        for x in range(0, width, step):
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


def _instances(source, folder, planes, threshold, spec, check):
    width, height = source.RasterXSize, source.RasterYSize
    _, h, w = planes.shape
    mask = planes[0] >= threshold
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
    labels = _decode(mask, planes[1], spec)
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
    model.validate()
    if type(scale) is not int or scale not in (1, 2, 4):
        raise ValueError("invalid working scale")
    width, height = source.RasterXSize, source.RasterYSize
    w, h = (width + scale - 1)//scale, (height + scale - 1)//scale
    if model.instance and w*h > MAX_INSTANCE_PIXELS:
        raise ValueError("instance working grid too large")
    if multi_view and (not model.instance or regions is not None):
        raise ValueError("multiple views require a complete instance grid")
    planes, count = _predict_scale(source, folder, model, w, h, predict, check, regions, multi_view)
    if multi_view:
        from scipy.ndimage import zoom

        # Only the foreground benefits from the wider field of view. Coarse
        # markers can collapse adjacent roofs into one watershed seed.
        cw, ch = (w+1)//2, (h+1)//2
        coarse, extra = _predict_scale(source, folder, model, cw, ch, predict, check, None, True)
        check()
        # Small objects can disappear at the coarser scale. Let that view
        # contribute half of an increase, but only a third of a decrease.
        delta = zoom(coarse[0], (h/ch, w/cw), order=1, grid_mode=True, mode="nearest")
        delta -= planes[0]
        delta /= np.where(delta < 0, np.float32(3), np.float32(2))
        planes[0] += delta
        count += extra
    return planes, count


def _predict_scale(source, folder, model, w, h, predict, check, regions, multi_view):
    width, height = source.RasterXSize, source.RasterYSize
    # A VRT fixes the global source extent. Independently rounding source rectangles
    # per window shifts odd-sized grids and creates seams.
    work = gdal.Translate("", source, format="VRT", width=w, height=h, resampleAlg="average",
                          overviewLevel="NONE") if (w, h) != (width, height) else source
    shape = (model.width, model.width)
    if model.instance:
        planes = np.empty((2, h, w), dtype=np.float32)
        shape = (2, *shape)
    else:
        scores = _grid(source, folder / "probability.tif", w, h, gdal.GDT_Float32)
    border = (model.width - model.step)//2
    count = 0
    for turns in range(4 if multi_view else 1):
        # A strided view puts the predicted core directly back in native order.
        if model.instance:
            view = np.rot90(planes, turns, axes=(1, 2))
        cols, rows = (h, w) if turns % 2 else (w, h)
        blocks = (_blocks(cols, rows, model.step) if regions is None else
                  _region_blocks(w, h, model.step, width, height, regions))
        for x, y, dx, dy in blocks:
            check()
            actual, tile = predict(model, _window(work, x, y, model, turns))
            if (actual != model or not isinstance(tile, np.ndarray) or tile.dtype != np.float32
                    or tile.shape != shape
                    or not np.isfinite(tile).all() or tile.min() < 0 or tile.max() > 1):
                raise ValueError("inconsistent inference result")
            core = tile[..., border:border+dy, border:border+dx]
            if not model.instance:
                scores.GetRasterBand(1).WriteArray(core, x, y)
            elif turns:
                view[:, y:y+dy, x:x+dx] += core
            else:
                view[:, y:y+dy, x:x+dx] = core
            count += 1
    if model.instance:
        if multi_view:
            planes *= .25
        return planes, count
    scores.FlushCache()
    # SAM masks are discrete labels. Interpolating them erodes small cars and narrow gaps.
    resampling = "nearest" if isinstance(model, PromptModel) else "bilinear"
    restored = gdal.Translate("", scores, format="VRT", width=width, height=height,
                              resampleAlg=resampling) if (w, h) != (width, height) else scores
    return restored, count


def segment(source, folder, model, scale, threshold, predict, check, *, multi_view=False):
    if not valid_threshold(threshold):
        raise ValueError("invalid threshold")
    restored, count = predict_grid(source, folder, model, scale, predict, check, multi_view=multi_view)
    if model.instance:
        return _instances(source, folder, restored, threshold, model.instance, check), count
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
    return output, count
