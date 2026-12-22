"""Bounded NetCDF inspection and raw numeric windows, solely via GDAL."""
from __future__ import annotations

import hashlib
import json
import math
import os
from pathlib import Path
import struct
import sys
import tempfile
from contextlib import contextmanager

from osgeo import gdal, osr
from addp_common.workflow_access import require_source_plan, stage_source_file

# The isolated child executes this file directly. Importing the operators
# package here would register all GIS and table operators for every window.
if __name__ == "__main__":
    import _native_process
else:
    from . import _native_process
    from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, register_operator

SCHEMA = "gdal.netcdf.inspect/v1"
SLICE_SCHEMA = "gdal.netcdf.slice/v1"
MAX_BYTES = 128 * 1024 * 1024
MAX_VARIABLES = 256
MAX_DIMENSIONS = 8
MAX_ATTRIBUTE_ELEMENTS = 4096
MAX_ATTRIBUTE_BYTES = 65536
MAX_CELLS = 4096
MAX_SIDE = 128
MAX_RESTORE_WINDOWS = 9


class SliceSelectionError(ValueError):
    pass


class SourceChanged(ValueError):
    pass


def _native_environment():
    env=dict(os.environ)
    for key in ('HDF5_VOL_CONNECTOR','HDF5_DRIVER','HDF5_PLUGIN_PATH','NCRCENV_HOME','NCRCENV_RC'):
        env.pop(key,None)
    env.update(HDF5_PLUGIN_PRELOAD='::',NCRCENV_IGNORE='1')
    return env


def _composition(path):
    binary=os.environ.get('GEOPYTHON_NETCDF_PREFLIGHT_BIN')
    if not binary or not Path(binary).is_file():
        raise ValueError('NetCDF-4 composition checker is unavailable')
    checked=_native_process.run([binary,str(path)],env=_native_environment(),capture_output=True,text=True,timeout=30)
    if checked.returncode!=0:
        raise ValueError('NetCDF-4 is outside the supported self-contained root numeric profile')
    result=json.loads(checked.stdout)
    if (not isinstance(result,dict) or set(result)!={'schema','profile','complete'}
            or result['schema']!='addp.netcdf4.composition/v1' or result['profile']!='root_numeric_v1'
            or result['complete'] is not True):
        raise ValueError('NetCDF-4 composition evidence is incomplete')
    return {'profile':result['profile'],'complete':True}


def _integer(value, name, low, high):
    if isinstance(value, bool) or not isinstance(value, int) or not low <= value <= high:
        raise SliceSelectionError(f"{name} outside supported bounds")
    return value


@contextmanager
def _source(access_plan, source_version=None):
    plan = require_source_plan({"access_plan": access_plan})
    if plan["source"].get("kind") != "file" or plan["source"].get("format") != "netcdf":
        raise ValueError("NetCDF requires an exact single file source plan")
    with tempfile.TemporaryDirectory(prefix="addp-netcdf-") as work:
        staged = stage_source_file(plan, Path(work), max_bytes=MAX_BYTES)
        path = Path(work) / "input.nc"
        staged.rename(path)
        with path.open("rb") as stream:
            signature = stream.read(8)
        classic=signature[:4] in (b"CDF\x01", b"CDF\x02", b"CDF\x05")
        if not classic and signature!=b'\x89HDF\r\n\x1a\n':
            raise ValueError('unsupported NetCDF encoding')
        with path.open("rb") as stream:
            version = "sha256:" + hashlib.file_digest(stream, "sha256").hexdigest()
        if source_version is not None and version != source_version:
            raise SourceChanged("NetCDF source changed; refresh metadata")
        facts={'encoding':f'CDF-{signature[3]}'} if classic else {'encoding':'NetCDF-4','composition':_composition(path)}
        with gdal.config_options({"GDAL_PAM_ENABLED": "NO", "GDAL_DISABLE_READDIR_ON_OPEN": "EMPTY_DIR", "GDAL_NETCDF_ASSUME_LONGLAT": "NO"}):
            dataset = gdal.OpenEx(f'NETCDF:"{path}"', gdal.OF_MULTIDIM_RASTER | gdal.OF_READONLY, allowed_drivers=["netCDF"])
            if dataset is None:
                raise ValueError("invalid NetCDF")
            try:
                yield dataset, version, facts
            finally:
                dataset = None


# GDAL returns native-endian buffers. Keep integer samples in their original
# width, including unsigned 64-bit values that cannot round-trip via double.
_NUMERIC_FORMATS = {
    "Byte": "B", "Int8": "b", "UInt16": "H", "Int16": "h",
    "UInt32": "I", "Int32": "i", "UInt64": "Q", "Int64": "q",
    "Float16": "e", "Float32": "f", "Float64": "d",
}


def _unpack(raw, kind, count):
    code = _NUMERIC_FORMATS.get(kind)
    if code is None:
        raise ValueError("unsupported NetCDF numeric type")
    if raw is None or len(raw) != count * struct.calcsize("=" + code):
        raise ValueError("incomplete NetCDF numeric storage")
    return struct.unpack(f"={count}{code}", raw)


def _read_numeric(array, starts, counts, strides=None):
    kind = array.GetDataType()
    raw = array.Read(array_start_idx=starts, count=counts, array_step=strides, buffer_datatype=kind)
    return _unpack(raw, _type_name(kind), math.prod(counts))


def _numeric_text(number):
    if isinstance(number, int):
        return str(number)
    if math.isnan(number):
        return "NaN"
    if math.isinf(number):
        return "Infinity" if number > 0 else "-Infinity"
    return repr(number)


def _type_name(kind):
    if kind.GetClass() == gdal.GEDTC_NUMERIC:
        return gdal.GetDataTypeName(kind.GetNumericDataType())
    return kind.GetName() or "String"


def _attributes(owner, selected=None):
    result = {}
    for attribute in owner.GetAttributes(["SHOW_ALL=YES"]) or []:
        if selected is not None and attribute.GetName() not in selected:
            continue
        if len(result) >= 256 or attribute.GetTotalElementsCount() > MAX_ATTRIBUTE_ELEMENTS:
            raise ValueError("NetCDF attributes exceed inspection budget")
        kind = attribute.GetDataType()
        if kind.GetClass() == gdal.GEDTC_STRING:
            values = attribute.ReadAsStringArray()
        elif kind.GetClass() == gdal.GEDTC_NUMERIC:
            raw = _unpack(attribute.ReadAsRaw(), _type_name(kind), attribute.GetTotalElementsCount())
            values = [_numeric_text(v) for v in raw]
        else:
            raise ValueError("NetCDF compound attribute types are unsupported")
        result[attribute.GetName()] = {"type": _type_name(kind), "values": list(values)}
        if len(json.dumps(result, ensure_ascii=False).encode()) > MAX_ATTRIBUTE_BYTES:
            raise ValueError("NetCDF attribute bytes exceed inspection budget")
    return result


def _valid_mask(values, attributes):
    """Interpret explicit storage-domain declarations without numeric promotion.

    GDAL reads both the pixels and attributes, but its mask implementation can
    round 64-bit integer declarations through double. Python scalar comparison
    keeps integer/float comparisons exact, including mixed attribute types.
    """
    def numbers(name, count=None):
        attribute = attributes.get(name)
        if attribute is None:
            return []
        code = _NUMERIC_FORMATS.get(attribute["type"])
        text = attribute["values"]
        if code is None or not text or (count is not None and len(text) != count):
            raise ValueError(f"NetCDF mask has an invalid {name} declaration")
        convert = float if code in "efd" else int
        return [convert(value) for value in text]

    missing = set(numbers("_FillValue", 1) + numbers("missing_value"))
    low, high = numbers("valid_min", 1), numbers("valid_max", 1)
    bounds = numbers("valid_range", 2)
    if bounds:
        if low or high:
            raise ValueError("NetCDF mask valid_range conflicts with valid_min/valid_max")
        low, high = bounds[:1], bounds[1:]
    if any(isinstance(v, float) and math.isnan(v) for v in low + high):
        raise ValueError("NetCDF mask bounds cannot be NaN")
    if low and high and low[0] > high[0]:
        raise ValueError("NetCDF mask bounds are reversed")
    return [
        not (isinstance(value, float) and math.isnan(value))
        and value not in missing
        and (not low or value >= low[0])
        and (not high or value <= high[0])
        for value in values
    ]


def _description(array, light=False):
    dimensions = array.GetDimensions()
    if len(dimensions) > MAX_DIMENSIONS:
        raise ValueError("NetCDF dimension count exceeds budget")
    kind = array.GetDataType()
    numeric = kind.GetClass() == gdal.GEDTC_NUMERIC and not gdal.DataTypeIsComplex(kind.GetNumericDataType())
    attributes = _attributes(array, {"flag_values", "flag_masks", "flag_meanings", "formula_terms", "mesh", "coordinates", "positive", "bounds", "climatology", "ancillary_variables", "grid_mapping_name", "units", "calendar", "standard_name", "long_name", "axis", "grid_mapping", "scale_factor", "add_offset", "_FillValue", "missing_value", "valid_min", "valid_max", "valid_range", "_Unsigned"} if light else None)
    unsigned = attributes.get("_Unsigned", {}).get("values", [])
    numeric = numeric and not (len(unsigned) == 1 and str(unsigned[0]).strip().lower() == "true")
    return {
        "name": array.GetFullName(),
        "value_mode": "raw_storage",
        "type": _type_name(kind),
        "dimensions": [{"name": d.GetFullName(), "size": str(d.GetSize()), "axis_type": d.GetType(), "direction": d.GetDirection()} for d in dimensions],
        "attributes": attributes,
        "attributes_coverage": "selected" if light else "complete",
        "slice_supported": bool(numeric and len(dimensions) >= 2 and all(d.GetSize() > 0 for d in dimensions)),
    }


def _catalog(dataset, *, preview_profiles=False):
    group = dataset.GetRootGroup()
    if group.GetGroupNames():
        raise ValueError("nested NetCDF groups are outside the supported profile")
    names = group.GetMDArrayNames(["SHOW_ALL=YES"]) or []
    if len(names) > MAX_VARIABLES:
        raise ValueError("NetCDF variable count exceeds inspection budget")
    variables = []
    for name in names:
        array = group.OpenMDArray(name)
        if array is None:
            raise ValueError("NetCDF variable cannot be opened")
        variables.append(_description(array, light=True))
    dimensions = [{"name": d.GetFullName(), "size": str(d.GetSize()), "axis_type": d.GetType(), "direction": d.GetDirection()} for d in group.GetDimensions()]
    if len(dimensions) > 256:
        raise ValueError("NetCDF dimensions exceed inspection budget")
    if preview_profiles:
        _preview_profiles(group, variables)
    if len(json.dumps(variables, ensure_ascii=False).encode()) > 256 * 1024:
        raise ValueError("NetCDF variable index exceeds byte budget")
    return group, variables, dimensions


def _attribute_text(description, name):
    values = description["attributes"].get(name, {}).get("values", [])
    return values[0].strip() if len(values) == 1 and isinstance(values[0], str) else ""


def _axis_values(axis, attributes):
    kind = axis.GetDataType()
    if kind.GetClass() != gdal.GEDTC_NUMERIC or _type_name(kind) not in _NUMERIC_FORMATS:
        return None
    size = axis.GetDimensions()[0].GetSize()
    if not 2 <= size <= MAX_CELLS:
        return None
    try:
        raw = _read_numeric(axis, [0], [size])
        if not all(map(math.isfinite, raw)) or not all(_valid_mask(raw, attributes)):
            return None
    except ValueError:
        return None
    return list(map(float, raw))


def _coordinate_role(group, variable):
    """Classify a bound 1-D coordinate; keep coordinates in the current Runtime request."""
    units = _attribute_text(variable, "units").lower()
    standard = _attribute_text(variable, "standard_name")
    axis = _attribute_text(variable, "axis")
    positive = _attribute_text(variable, "positive").lower()
    interval, _, epoch = units.partition(" since ")
    if epoch and interval in ("seconds", "minutes", "hours", "days", "months", "years", "second", "minute", "hour", "day", "month", "year") and axis in ("", "T") and standard in ("", "time"):
        return "time", False, None
    if units in ("degrees_east", "degree_east", "degrees_e", "degree_e", "degreese", "degreee") and axis in ("", "X") and standard in ("", "longitude"):
        role = "longitude"
    elif units in ("degrees_north", "degree_north", "degrees_n", "degree_n", "degreesn", "degreen") and axis in ("", "Y") and standard in ("", "latitude"):
        role = "latitude"
    elif (standard in ("", "depth") and axis in ("", "Z") and positive in ("", "down") and
          ((units == "km_downward" and variable["name"].lower() == "/depth") or
           (units in ("m", "meter", "metre", "meters", "metres", "km", "kilometer", "kilometre", "kilometers", "kilometres") and
            (standard == "depth" or positive == "down")))):
        role = "depth"
    else:
        return "index", False, None
    attrs = variable["attributes"]
    if not 2 <= int(variable["dimensions"][0]["size"]) <= MAX_CELLS or any(k in attrs for k in ("scale_factor", "add_offset", "_Unsigned", "formula_terms")):
        return "index", False, None
    coord = group.OpenMDArrayFromFullname(variable["name"])
    values = _axis_values(coord, attrs)
    if values is None:
        return "index", False, None
    steps = [b - a for a, b in zip(values, values[1:])]
    if not (all(s > 0 for s in steps) or all(s < 0 for s in steps)):
        return "index", False, None
    low, high = min(values), max(values)
    step = abs(steps[0])
    regular = all(math.isclose(s, steps[0], abs_tol=1e-7, rel_tol=0) for s in steps)
    if role == "latitude":
        if low < -90 or high > 90:
            return "index", False, None
        global_axis = regular and ((low == -90 and high == 90) or
                                   (math.isclose(low - step / 2, -90) and math.isclose(high + step / 2, 90)))
    elif role == "longitude":
        if high - low > 360:
            return "index", False, None
        global_axis = regular and math.isclose(high - low + step, 360)
    else:
        if not units.startswith("k"):
            values = [v * 0.001 for v in values]
        global_axis = min(values) >= 0 and max(values) < 6371
    return role, global_axis, values



def _recommended_view(group, variable, dims, roles, coordinates, by_name):
    declared = {"/" + name.lstrip("/") for name in _attribute_text(variable, "coordinates").split()}
    if not declared.issubset(dims) or "mesh" in variable["attributes"] or len(set(dims)) != len(dims):
        return "index_heatmap"
    mapping = _attribute_text(variable, "grid_mapping")
    if roles.count("longitude") == roles.count("latitude") == 1:
        declaration = by_name.get("/" + mapping.lstrip("/"))
        if mapping and (not declaration or _attribute_text(declaration, "grid_mapping_name") != "latitude_longitude"):
            return "index_heatmap"
        mantle_quantity = _attribute_text(variable, "units").casefold() == "dvs, (%), relative to prem"
        if (mantle_quantity and len(roles) == 3 and roles.count("depth") == 1
                and variable["type"] in {"Float32", "Float64"}
                and not {"flag_values", "flag_masks", "flag_meanings", "scale_factor", "add_offset", "_Unsigned",
                         "formula_terms"}.intersection(variable["attributes"])):
            if all(coordinates[dims[roles.index(role)]][1] for role in ("depth", "latitude", "longitude")):
                return "mantle_sections"
        return "geographic_map"
    if mapping:
        array = group.OpenMDArrayFromFullname(variable["name"])
        spatial = _spatial(group, array, array.GetDimensions(), 0, 0, 1, 1)
        if spatial:
            crs = osr.SpatialReference(wkt=spatial["crs_wkt"])
            if crs.IsProjected():
                roles[-2:] = ["y", "x"]
                return "projected_map"
    return "index_heatmap"


def _preview_profiles(group, variables):
    by_name = {v["name"]: v for v in variables}
    coordinates = {v["name"]: _coordinate_role(group, v) for v in variables
                   if len(v["dimensions"]) == 1 and v["dimensions"][0]["name"] == v["name"]}
    auxiliary = set(coordinates)
    for variable in variables:
        for key in ("bounds", "climatology", "coordinates", "grid_mapping", "ancillary_variables"):
            auxiliary.update("/" + name.lstrip("/") for name in _attribute_text(variable, key).split())
    for variable in variables:
        if variable["name"] in auxiliary or not variable["slice_supported"]:
            continue
        dims = [dim["name"] for dim in variable["dimensions"]]
        roles = [coordinates.get(name, ("index", False, None))[0] for name in dims]
        view = _recommended_view(group, variable, dims, roles, coordinates, by_name)
        variable["preview"] = {"view": view, "axis_roles": roles}
    return coordinates


def inspect(access_plan):
    with _source(access_plan) as (dataset, version, facts):
        group, variables, dimensions = _catalog(dataset, preview_profiles=True)
        children = [{"name": v["name"], "child_kind": "array", "data_type": "media" if v["slice_supported"] else "unknown", "format": "netcdf", "native": v} for v in variables]
        return {"schema_version": SCHEMA, "format": "netcdf", "container": {"child_count": len(children), "resource_count": 1, "children": children},
                "format_info": {"driver": "netCDF", **facts, "scan_complete": True, "source_version": version, "dimensions": dimensions, "attributes": _attributes(group), "value_mode": "raw_storage"}}


def _validate_globe_restore(windows, dimensions, sizes, profile):
    """Reconstruct the only extended plan from verified axes, layer and cell."""
    if profile.get("view") != "mantle_sections":
        raise SliceSelectionError("Extended batch requires verified mantle coordinates")
    roles = profile["axis_roles"]
    z, lat, lon = (roles.index(role) for role in ("depth", "latitude", "longitude"))
    plane, point = windows[:2]
    x, y = point["x"], point["y"]
    variable = plane["variable"]
    names = [dim.GetFullName() for dim in dimensions]

    def sampled(row, col, index):
        sy, sx = ((sizes[i] + 63) // 64 for i in (row, col))
        return dict(variable=variable, axes=[names[row], names[col]], indices=[index],
                    x=0, y=0, width=(sizes[col]+sx-1)//sx, height=(sizes[row]+sy-1)//sy,
                    strides=[sy, sx])

    overview = sampled(lat, lon, plane["indices"][0])
    expected = [overview, dict(variable=variable, axes=overview["axes"], indices=overview["indices"],
                               x=x, y=y, width=1, height=1)]
    if sizes[z] > 3 * MAX_SIDE:
        raise SliceSelectionError("Extended batch requires a complete depth column")
    for offset in range(0, sizes[z], MAX_SIDE):
        expected.append(dict(variable=variable, axes=[names[z], names[lon]], indices=[y],
                             x=x, y=offset, width=1, height=min(MAX_SIDE, sizes[z]-offset)))
    if len(windows) > len(expected):
        for col, index in ((lon, y), (lat, x)):
            section = sampled(z, col, index)
            expected.append(section)
            if (section["height"]-1)*section["strides"][0] != sizes[z]-1:
                expected.append(dict(section, y=sizes[z]-1, height=1))
    if windows != expected:
        raise SliceSelectionError("Invalid NetCDF globe restore windows")


def read_slice(access_plan, source_version, selection):
    if not isinstance(source_version, str) or len(source_version) != 71 or not source_version.startswith("sha256:"):
        raise ValueError("NetCDF preview requires the scanned source version")
    batch = isinstance(selection, dict) and "batch" in selection
    windows = selection["batch"] if batch else [selection]
    if batch and (set(selection) != {"batch"} or not isinstance(windows, list) or not 2 <= len(windows) <= MAX_RESTORE_WINDOWS):
        raise SliceSelectionError("Invalid NetCDF batch size")
    cells = sum(_window_cells(window) for window in windows)
    variable = windows[0]["variable"]
    if cells > 3 * MAX_CELLS or any(window["variable"] != variable for window in windows):
        raise SliceSelectionError("NetCDF batch requires one variable and at most 12288 cells")
    if len(windows) > 4:
        if (any("curtain" in w for w in windows) or "strides" not in windows[0]
                or "strides" in windows[1] or "strides" in windows[2]
                or not isinstance(windows[0]["indices"], list) or len(windows[0]["indices"]) != 1):
            raise SliceSelectionError("Extended batch requires a globe restore plan")
    with _source(access_plan, source_version) as (dataset, version, _):
        group, variables, _ = _catalog(dataset)
        matches = [v for v in variables if v["name"] == variable]
        if len(matches) != 1 or not matches[0]["slice_supported"]:
            raise SliceSelectionError("NetCDF variable has no supported numeric two-dimensional slice")
        array = group.OpenMDArrayFromFullname(variable)
        description = _description(array)
        dimensions = array.GetDimensions()
        sizes = [d.GetSize() for d in dimensions]
        sampled = any("curtain" in w or "strides" in w for w in windows)
        coordinates = _preview_profiles(group, variables) if sampled else {}
        profile = matches[0].get("preview", {})
        if len(windows) > 4:
            _validate_globe_restore(windows, dimensions, sizes, profile)
        slices = [_read_window(w, version, group, array, description, dimensions, sizes, coordinates, profile)
                  for w in windows]
        if not batch:
            return slices[0]
        return {"format": "netcdf", "schema_version": "gdal.netcdf.batch/v1",
                "source_version": version, "slices": slices}


def _window_cells(selection):
    if not isinstance(selection, dict):
        raise SliceSelectionError("NetCDF requires a slice selection")
    curtain = "curtain" in selection
    if (curtain and set(selection) != {"variable", "curtain"} or
            not curtain and set(selection).difference({"axes", "strides"}) != {"variable", "indices", "x", "y", "width", "height"}):
        raise SliceSelectionError("NetCDF slice requires an exact window or mantle curtain")
    if curtain:
        layers, columns = _curtain_shape(selection["curtain"])
        return len(layers) * len(columns)
    width = _integer(selection["width"], "width", 1, MAX_SIDE)
    height = _integer(selection["height"], "height", 1, MAX_SIDE)
    if width * height > MAX_CELLS:
        raise SliceSelectionError("NetCDF window exceeds cell budget")
    return width * height


def _read_window(selection, version, group, array, description, dimensions, sizes, coordinates, profile):
    if "curtain" in selection:
        values = _read_curtain(array, sizes, profile, selection["curtain"])
        return _slice_result(selection, version, description, values)
    row, col = len(sizes) - 2, len(sizes) - 1
    if "axes" in selection:
        names = [dimension.GetFullName() for dimension in dimensions]
        axes = selection["axes"]
        if (not isinstance(axes, list) or len(axes) != 2 or axes[0] == axes[1] or
                any(not isinstance(name, str) or names.count(name) != 1 for name in axes)):
            raise SliceSelectionError("NetCDF requires two distinct bound dimensions")
        row, col = (names.index(name) for name in axes)
    strides = [1] * len(sizes)
    globe = None
    if "strides" in selection:
        roles = profile.get("axis_roles", [])
        section_axes = (("latitude", "longitude"), ("depth", "longitude"), ("depth", "latitude"))
        if profile.get("view") != "mantle_sections" or (roles[row], roles[col]) not in section_axes:
            raise SliceSelectionError("NetCDF globe sampling requires a verified mantle section")
        requested = selection["strides"]
        if not isinstance(requested, list) or len(requested) != 2:
            raise SliceSelectionError("NetCDF sampling requires two integer strides")
        strides[row] = _integer(requested[0], "row stride", 1, sizes[row] - 1)
        strides[col] = _integer(requested[1], "column stride", 1, sizes[col] - 1)
        globe = {role: coordinates[dimensions[roles.index(role)].GetFullName()][2]
                 for role in ("depth", "latitude", "longitude")}
        globe["batch_supported"] = True
    fixed = [i for i in range(len(sizes)) if i not in (row, col)]
    indices = selection["indices"]
    if not isinstance(indices, list) or len(indices) != len(sizes) - 2:
        raise SliceSelectionError("every fixed dimension requires one explicit index")
    starts, counts = [0] * len(sizes), [1] * len(sizes)
    for position, index in zip(fixed, indices):
        starts[position] = _integer(index, "dimension index", 0, sizes[position] - 1)
    x = _integer(selection["x"], "x", 0, sizes[col] - 1)
    y = _integer(selection["y"], "y", 0, sizes[row] - 1)
    width = _integer(selection["width"], "width", 1, min(MAX_SIDE, (sizes[col] - 1 - x) // strides[col] + 1))
    height = _integer(selection["height"], "height", 1, min(MAX_SIDE, (sizes[row] - 1 - y) // strides[row] + 1))
    starts[row], starts[col] = y, x
    counts[row], counts[col] = height, width
    # Fixed dimensions have count one. The last varying GDAL axis is fastest.
    values = _read_numeric(array, starts, counts, strides)
    if row > col:
        values = [v for i in range(height) for v in values[i::height]]
    spatial = _spatial(group, array, dimensions, x, y, width, height) if globe is None and (row, col) == (len(sizes) - 2, len(sizes) - 1) else None
    return _slice_result(selection, version, description, values, spatial, globe)


def _curtain_shape(curtain):
    if not isinstance(curtain, dict) or set(curtain) != {"depth_indices", "columns"}:
        raise SliceSelectionError("NetCDF curtain requires a verified mantle variable and exact coordinates")
    layers, columns = curtain["depth_indices"], curtain["columns"]
    if (not isinstance(layers, list) or not isinstance(columns, list) or not 2 <= len(layers) <= MAX_SIDE or
            not 3 <= len(columns) <= 96 or len(layers) * len(columns) > MAX_CELLS):
        raise SliceSelectionError("NetCDF curtain exceeds cell budget")
    return layers, columns


def _read_curtain(array, sizes, profile, curtain):
    if profile.get("view") != "mantle_sections":
        raise SliceSelectionError("NetCDF curtain requires a verified mantle variable")
    layers, columns = _curtain_shape(curtain)
    roles = profile["axis_roles"]
    z, y, x = (roles.index(role) for role in ("depth", "latitude", "longitude"))
    layers = [_integer(index, "curtain depth index", 0, sizes[z] - 1) for index in layers]
    if len(set(layers)) != len(layers):
        raise SliceSelectionError("NetCDF curtain depth indices must be distinct")
    points = []
    for pair in columns:
        if not isinstance(pair, list) or len(pair) != 2:
            raise SliceSelectionError("NetCDF curtain columns require latitude and longitude indices")
        points.append((_integer(pair[0], "curtain latitude index", 0, sizes[y] - 1),
                       _integer(pair[1], "curtain longitude index", 0, sizes[x] - 1)))

    first_layer = min(layers)
    offsets = [layer - first_layer for layer in layers]
    starts, counts = [0, 0, 0], [1, 1, 1]
    starts[z], counts[z] = first_layer, max(layers) - first_layer + 1
    profiles = {}
    for latitude, longitude in dict.fromkeys(points):
        starts[y], starts[x] = latitude, longitude
        column = _read_numeric(array, starts, counts)
        profiles[(latitude, longitude)] = [column[offset] for offset in offsets]
    return [profiles[point][i] for i in range(len(layers)) for point in points]


def _slice_result(selection, version, description, values, spatial=None, globe=None):
    width = len(selection["curtain"]["columns"]) if "curtain" in selection else selection["width"]
    mask = _valid_mask(values, description["attributes"])
    rows = range(0, len(values), width)
    return {"schema_version": SLICE_SCHEMA, "format": "netcdf", "source_version": version, "selection": selection,
            "variable": description, "values": [[_numeric_text(v) for v in values[i:i + width]] for i in rows],
            "valid": [mask[i:i + width] for i in rows],
            "value_mode": "raw_storage", "spatial": spatial,
            **({"globe": globe} if globe is not None else {})}


def _spatial(group, array, dimensions, x, y, width, height):
    # The declared mapping must exist in this exact file; never infer WGS84
    # from coordinate names or let PAM/sidecars supply a projection.
    mapping = _attributes(array).get("grid_mapping", {}).get("values", [])
    if len(mapping) != 1 or not isinstance(mapping[0], str):
        return None
    name = mapping[0]
    if not name or name not in (group.GetMDArrayNames(["SHOW_ALL=YES"]) or []):
        return None
    declaration = group.OpenMDArray(name)
    attrs = _attributes(declaration)
    wkts = [attrs[k]["values"][0] for k in ("crs_wkt", "spatial_ref") if k in attrs and len(attrs[k]["values"]) == 1]
    if not wkts or any(not isinstance(w, str) for w in wkts):
        return None
    source = osr.SpatialReference()
    try:
        source.ImportFromWkt(wkts[0])
        for wkt in wkts[1:]:
            other = osr.SpatialReference(); other.ImportFromWkt(wkt)
            if not source.IsSame(other):
                return None
        source.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
        coordinates = []
        for dimension in dimensions[-2:]:
            axis = dimension.GetIndexingVariable()
            if axis is None or axis.GetDimensionCount() != 1 or dimension.GetSize() > 4096 or dimension.GetSize() < 2:
                return None
            # Only a declared horizontal axis participates in georeferencing.
            if dimension.GetType() not in ("HORIZONTAL_X", "HORIZONTAL_Y"):
                return None
            axis_attrs = _attributes(axis)
            # Coordinates must already be in the declared CRS unit. Do not
            # infer unit conversion or apply packed coordinate values silently.
            unit = axis_attrs.get("units", {}).get("values", [])
            expected_units = {"m", "metre", "meter", "metres", "meters"} if source.IsProjected() and source.GetLinearUnits() == 1.0 else set()
            if source.IsGeographic() and math.isclose(source.GetAngularUnits(), math.pi / 180, rel_tol=0, abs_tol=1e-15):
                expected_units = {"degrees_east", "degree_east", "degrees_E", "degree_E"} if dimension.GetType() == "HORIZONTAL_X" else {"degrees_north", "degree_north", "degrees_N", "degree_N"}
            if len(unit) != 1 or unit[0] not in expected_units or any(k in axis_attrs for k in ("scale_factor", "add_offset", "_Unsigned")):
                return None
            values = _axis_values(axis, axis_attrs)
            if values is None:
                return None
            step = values[1] - values[0]
            if (not math.isfinite(step) or step == 0 or
                    any(v != values[0] + step * i for i, v in enumerate(values))):
                return None
            coordinates.append((float(values[0]), float(step)))
        if dimensions[-2].GetType() != "HORIZONTAL_Y" or dimensions[-1].GetType() != "HORIZONTAL_X":
            return None
        (y0, dy), (x0, dx) = coordinates
        transform = [x0 + (x - .5)*dx, dx, 0., y0 + (y - .5)*dy, 0., dy]
        corners = [[transform[0] + ix*dx, transform[3] + iy*dy] for ix, iy in ((0,0),(width,0),(width,height),(0,height),(0,0))]
        geographic = osr.SpatialReference(); geographic.ImportFromEPSG(4326)
        geographic.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
        conversion = osr.CoordinateTransformation(source, geographic)
        lonlat = [list(conversion.TransformPoint(*point)[:2]) for point in corners]
        if not all(math.isfinite(v) for point in lonlat for v in point) or not all(-180 <= a <= 180 and -90 <= b <= 90 for a,b in lonlat):
            return None
        return {"crs_wkt": source.ExportToWkt(), "transform": transform,
                "footprint": {"type": "Feature", "properties": {}, "geometry": {"type": "Polygon", "coordinates": [lonlat]}}}
    except RuntimeError:
        # Unsupported coordinates do not invalidate the separately preserved raw grid.
        return None


def _native_main():
    request = json.load(sys.stdin)
    try:
        operation = {"inspect": inspect, "read_slice": read_slice}[request["operation"]]
        response = {"result": operation(**request["params"])}
    except SliceSelectionError:
        response = {"error_code": "NETCDF_SLICE_INVALID"}
    except SourceChanged:
        response = {"error_code": "NETCDF_SOURCE_CHANGED"}
    except Exception as exc:
        response = {"error": str(exc)}
    print(json.dumps(response, ensure_ascii=False, allow_nan=False))


def _register(name, function, params):
    metadata = OperatorMetadata(name=name, type=OperatorType.GENERAL, category=OperatorCategory.COMMON_IO,
        description=name, brief_description="NetCDF self-contained single-file read", execution_modes=["direct"], effects=["read"],
        params=[OperatorParam(name="access_plan", type="param", data_type="object", description="Authorized source-only plan", required=True), *params],
        overview="受控NetCDF单文件只读", use_cases=["变量和维度查看", "有界原始值切片"],
        notes=["CDF-1/2/5 and validated NetCDF-4 root numeric profile", "No implicit coordinate system or time conversion"], workflow_example={})
    def invoke(**kwargs):
        completed = _native_process.run([sys.executable, str(Path(__file__).resolve())],
            input=json.dumps({"operation": function.__name__, "params": kwargs}, allow_nan=False), env=_native_environment(), capture_output=True, text=True, timeout=120)
        if completed.returncode != 0:
            raise RuntimeError("NetCDF native process failed")
        response = json.loads(completed.stdout)
        if response.get("error_code") in {"NETCDF_SOURCE_CHANGED", "NETCDF_SLICE_INVALID"}:
            return {"schema_version": SLICE_SCHEMA, "error_code": response["error_code"]}
        if "error" in response:
            raise ValueError(response["error"])
        return response["result"]
    return register_operator(metadata, invoke)


if __name__ == "__main__":
    _native_main()
else:
    OPERATORS = dict([
        _register("netcdf.inspect", inspect, []),
        _register("netcdf.read_slice", read_slice, [
            OperatorParam(name="source_version", type="param", data_type="string", description="Scanned source content SHA256", required=True),
            OperatorParam(name="selection", type="param", data_type="object", description="Bounded window or batch of 2 to 4 windows on one variable (up to 9 for globe restore only, 12288 cells total)", required=True),
        ]),
    ])
