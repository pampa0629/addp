"""Grid-preserving binary segmentation. Only Inference interprets model tensors."""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import math
import re
from typing import Callable

import numpy as np
from osgeo import gdal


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

    def validate(self):
        if (not all(isinstance(v, str) and v.strip() for v in (self.profile_id, self.deployment_id, self.label))
                or type(self.profile_version) is not int or self.profile_version < 1
                or not re.fullmatch(r"[0-9a-f]{64}", self.digest)
                or type(self.width) is not int or type(self.step) is not int
                or not 0 < self.step <= self.width <= 1024 or (self.width - self.step) % 2
                or not valid_threshold(self.threshold)):
            raise ValueError("invalid semantic segmentation profile")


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


def _window(ds, x, y, model):
    border = (model.width - model.step) // 2
    xs = _reflect(x - border, model.width, ds.RasterXSize)
    ys = _reflect(y - border, model.width, ds.RasterYSize)
    left, top = int(xs.min()), int(ys.min())
    pixels = ds.ReadAsArray(left, top, int(xs.max()) - left + 1, int(ys.max()) - top + 1)
    return pixels[:, (ys-top)[:, None], xs-left].transpose(1, 2, 0).tobytes()


def _blocks(width, height, step):
    for y in range(0, height, step):
        for x in range(0, width, step):
            yield x, y, min(step, width-x), min(step, height-y)


def segment(source, folder: Path, model: Model, scale: int, threshold: float,
            predict: Callable[[Model, bytes], tuple[Model, np.ndarray]], check: Callable[[], None]):
    """Compute one bounded window at a time, with global pixel alignment at both resamplings."""
    model.validate()
    if type(scale) is not int or scale not in (1, 2, 4) or not valid_threshold(threshold):
        raise ValueError("invalid working scale or threshold")
    width, height = source.RasterXSize, source.RasterYSize
    w, h = (width + scale - 1)//scale, (height + scale - 1)//scale
    # A VRT fixes the global source extent. Independently rounding source rectangles
    # per window shifts odd-sized grids and creates seams.
    work = gdal.Translate("", source, format="VRT", width=w, height=h, resampleAlg="average",
                          overviewLevel="NONE") if scale != 1 else source
    scores = _grid(source, folder / "probability.tif", w, h, gdal.GDT_Float32)
    border = (model.width - model.step)//2
    count = 0
    for x, y, dx, dy in _blocks(w, h, model.step):
        check()
        actual, tile = predict(model, _window(work, x, y, model))
        if (actual != model or not isinstance(tile, np.ndarray) or tile.dtype != np.float32
                or tile.shape != (model.width, model.width)
                or not np.isfinite(tile).all() or tile.min() < 0 or tile.max() > 1):
            raise ValueError("inconsistent inference result")
        scores.GetRasterBand(1).WriteArray(tile[border:border+dy, border:border+dx], x, y)
        count += 1
    scores.FlushCache()
    restored = gdal.Translate("", scores, format="VRT", width=width, height=height,
                              resampleAlg="bilinear") if scale != 1 else scores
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
    band = classes = restored = scores = None
    return output, count
