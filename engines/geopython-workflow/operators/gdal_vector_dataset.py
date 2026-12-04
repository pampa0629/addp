"""Stateless GDAL vector dataset batch operators for format providers."""

from __future__ import annotations

import base64
from contextlib import ExitStack
import datetime as dt
from functools import wraps
import hashlib
import json
import math
import os
import re
import shutil
import stat
import sys
import tempfile
import time
import xml.parsers.expat
from xml.etree import ElementTree
import zipfile
from pathlib import Path
from typing import Any
from urllib.parse import urlsplit

from . import _native_process

from osgeo import gdal, ogr, osr
from shapely import from_wkb, get_srid, set_srid, to_wkb

from addp_common.workflow_access import (
    WorkflowAccessError,
    publish_target_file,
    require_source_plan,
    require_target_plan,
    stage_source_directory,
    stage_source_file,
)

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, register_operator


BATCH_PROTOCOL = "gdal.vector-batch/v1"
DETECTION_SCHEMA = "gdal.vector-dataset.detect/v1"
INSPECTION_SCHEMA = "gdal.vector-dataset.inspect/v1"
DETECT_OPERATORS = ("vector_dataset.detect",)
INSPECT_OPERATORS = ("vector_dataset.inspect",)
FILEGDB_SYSTEM_TABLES = frozenset({
    "GDB_DBTune",
    "GDB_ItemRelationshipTypes",
    "GDB_ItemRelationships",
    "GDB_ItemTypes",
    "GDB_Items",
    "GDB_SpatialRefs",
    "GDB_SystemCatalog",
})
READ_OPERATORS = (
    "vector_dataset.read_open",
    "vector_dataset.read_batch",
    "vector_dataset.read_close",
)

SOURCE_DRIVERS = {
    "filegdb": "OpenFileGDB", "pgeo": "PGeo",
    "kml": "LIBKML", "kmz": "LIBKML", "gml": "GML", "topojson": "TopoJSON",
}
VECTOR_EXCHANGE_FORMATS = {"kml", "kmz", "gml", "topojson"}
KMZ_MAX_BYTES = 128 * 1024 * 1024
KML_NATIVE_FIELDS = {
    "ID": "id", "NAME": "Name", "DESCRIPTION": "Description",
    "TIMESTAMP": "timestamp", "BEGIN": "begin", "END": "end",
    "ALTITUDEMODE": "altitudeMode", "TESSELLATE": "tessellate",
    "EXTRUDE": "extrude", "VISIBILITY": "visibility", "DRAWORDER": "drawOrder",
    "ICON": "icon", "SNIPPET": "snippet", "HEADING": "heading", "TILT": "tilt",
    "ROLL": "roll", "CAMERA_LONGITUDE": "camera_longitude",
    "CAMERA_LATITUDE": "camera_latitude", "CAMERA_ALTITUDE": "camera_altitude",
    "CAMERA_ALTITUDEMODE": "camera_altitudemode",
}
WRITE_OPERATORS = (
    "vector_dataset.write_open",
    "vector_dataset.write_batch",
    "vector_dataset.write_close",
    "vector_dataset.write_abort",
)

gdal.UseExceptions()


def detect(access_plan: dict[str, Any]) -> dict[str, Any]:
    plan = require_source_plan({"access_plan": access_plan})
    source = plan["source"]
    if source.get("kind") != "file" or source.get("format") != "access":
        raise ValueError("GDAL MDB detector requires an access file source")
    _required_driver("PGeo", writable=False)
    with tempfile.TemporaryDirectory(prefix="addp-gdal-vector-detect-") as temp_dir:
        path = stage_source_file(plan, Path(temp_dir))
        try:
            dataset = gdal.OpenEx(str(path), gdal.OF_VECTOR, allowed_drivers=["PGeo"])
        except RuntimeError:
            dataset = None
        detected_format = "pgeo" if dataset is not None else "access"
        driver_name = dataset.GetDriver().GetDescription() if dataset is not None and dataset.GetDriver() else ""
        dataset = None
    return {
        "schema_version": DETECTION_SCHEMA,
        "candidate_format": "access",
        "format": detected_format,
        "evidence": {"driver": driver_name},
    }


def inspect(access_plan: dict[str, Any], child_limit: int = 100) -> dict[str, Any]:
    if isinstance(child_limit, bool) or not isinstance(child_limit, int) or child_limit <= 0 or child_limit > 1000:
        raise ValueError("child_limit must be an integer between 1 and 1000")
    plan = require_source_plan({"access_plan": access_plan})
    opened_source = _opened_source(plan, inspect_empty_filegdb=True)
    with opened_source as dataset:
        layer_count = 0 if opened_source.empty_filegdb else dataset.GetLayerCount()
        children: list[dict[str, Any]] = []
        valid_child_count = 0
        skipped_layer_count = 0
        for index in range(layer_count):
            try:
                layer = dataset.GetLayerByIndex(index)
                if layer is None:
                    if plan["source"]["format"] in VECTOR_EXCHANGE_FORMATS:
                        raise ValueError(f"vector exchange layer {index} could not be read")
                    skipped_layer_count += 1
                    continue
                fields, spatial = opened_source.describe_layer(layer)
                row_count = layer.GetFeatureCount(force=1)
            except RuntimeError:
                if plan["source"]["format"] in VECTOR_EXCHANGE_FORMATS:
                    raise
                skipped_layer_count += 1
                continue
            valid_child_count += 1
            if len(children) >= child_limit:
                continue
            geometry = _primary_geometry(spatial)
            native: dict[str, Any] = {"table": layer.GetName()}
            if geometry:
                native.update({
                    "geometry_column": geometry.get("name"),
                    "geometry_type": geometry.get("geometry_type"),
                    "dimension": geometry.get("dimension"),
                })
                if geometry.get("srid"):
                    native["srid"] = geometry["srid"]
            children.append({
                "name": layer.GetName(),
                "child_kind": "feature_class" if geometry else "table",
                "data_type": "table",
                "row_count": row_count,
                "column_count": len(fields),
                "native": native,
            })
        driver = dataset.GetDriver()
        source_format = plan["source"]["format"]
        return {
            "schema_version": INSPECTION_SCHEMA,
            "format": source_format,
            "container": {
                "child_count": valid_child_count,
                "default_child": children[0]["name"] if children else "",
                "resource_count": 1,
                "children": children,
            },
            "format_info": {
                "driver": driver.GetDescription() if driver is not None else "",
                "gdal_version": gdal.VersionInfo("RELEASE_NAME"),
                "layer_count": layer_count,
                "skipped_layer_count": skipped_layer_count,
                "children_truncated": valid_child_count > len(children),
            },
        }


def read_open(protocol: str, access_plan: dict[str, Any], layer: str) -> dict[str, Any]:
    _require_protocol(protocol)
    plan = require_source_plan({"access_plan": access_plan})
    opened_source = _opened_source(plan)
    with opened_source as dataset:
        source_layer = _required_layer(dataset, layer)
        fields, spatial = opened_source.describe_layer(source_layer)
        return {
            "protocol": BATCH_PROTOCOL,
            "fields": fields,
            "spatial": spatial,
            "row_count": source_layer.GetFeatureCount(force=1),
        }


def read_batch(
    protocol: str,
    access_plan: dict[str, Any],
    layer: str,
    offset: int,
    limit: int,
) -> dict[str, Any]:
    _require_protocol(protocol)
    if isinstance(offset, bool) or not isinstance(offset, int) or offset < 0:
        raise ValueError("offset must be a non-negative integer")
    if isinstance(limit, bool) or not isinstance(limit, int) or limit <= 0:
        raise ValueError("limit must be a positive integer")
    plan = require_source_plan({"access_plan": access_plan})
    opened_source = _opened_source(plan)
    with opened_source as dataset:
        source_layer = _required_layer(dataset, layer)
        fields, spatial = opened_source.describe_layer(source_layer)
        try:
            seek_result = source_layer.SetNextByIndex(offset)
        except RuntimeError:
            seek_result = ogr.OGRERR_FAILURE
        if seek_result != ogr.OGRERR_NONE:
            source_layer.ResetReading()
            for _ in range(offset):
                if source_layer.GetNextFeature() is None:
                    return {"protocol": BATCH_PROTOCOL, "rows": []}
        geometry_field = spatial.get("primary_geometry_column")
        fid_column = source_layer.GetFIDColumn()
        srid = spatial.get("srid") or 0
        rows: list[dict[str, Any]] = []
        for _ in range(limit):
            feature = source_layer.GetNextFeature()
            if feature is None:
                break
            rows.append(_feature_row(feature, fields, geometry_field, srid, fid_column))
        return {"protocol": BATCH_PROTOCOL, "rows": rows}


def read_close(protocol: str, access_plan: dict[str, Any], layer: str) -> dict[str, Any]:
    _require_protocol(protocol)
    require_source_plan({"access_plan": access_plan})
    _require_text(layer, "layer")
    return {"protocol": BATCH_PROTOCOL, "closed": True}


def write_open(
    protocol: str,
    access_plan: dict[str, Any],
    layer: str,
    fields: list[dict[str, Any]],
    spatial: dict[str, Any] | None = None,
) -> dict[str, Any]:
    _require_protocol(protocol)
    plan = require_target_plan({"access_plan": access_plan})
    target = plan["target"]
    if target.get("format") != "filegdb":
        raise ValueError("GDAL vector writer supports filegdb target only")
    path, workspace = _filegdb_write_path(target)
    if workspace is not None:
        _validate_archive_layer(fields, spatial)
        _prepare_filegdb_workspace(workspace)
    try:
        return _create_filegdb(path, target, layer, fields, spatial, archive=workspace is not None)
    except Exception:
        if workspace is not None:
            shutil.rmtree(workspace)
        raise


def _create_filegdb(path, target, layer, fields, spatial, *, archive):
    if path.exists():
        if target["write_mode"] == "create":
            raise WorkflowAccessError(f"target directory already exists: {path}")
        shutil.rmtree(path)
    path.parent.mkdir(parents=True, exist_ok=True)

    driver = _required_driver("OpenFileGDB", writable=True)
    dataset = driver.Create(str(path), 0, 0, 0, gdal.GDT_Unknown)
    if dataset is None:
        raise RuntimeError(f"create FileGDB failed: {path}")
    try:
        layer_name = _require_text(layer, "layer")
        spatial = spatial if isinstance(spatial, dict) else {}
        primary_geometry = _primary_geometry(spatial)
        geometry_type = _ogr_geometry_type(primary_geometry.get("geometry_type")) if primary_geometry else ogr.wkbNone
        reference = _archive_spatial_reference(spatial) if archive else _spatial_reference(spatial)
        target_layer = dataset.CreateLayer(layer_name, srs=reference, geom_type=geometry_type)
        if target_layer is None:
            raise RuntimeError(f"create FileGDB layer failed: {layer_name}")
        geometry_field = primary_geometry.get("name")
        fid_column = target_layer.GetFIDColumn()
        if archive:
            attribute_names = [field["name"] for field in fields if field["name"] != geometry_field]
            reserved = {fid_column.casefold(), target_layer.GetGeometryColumn().casefold()}
            folded = {name.casefold() for name in attribute_names}
            if len(folded) != len(attribute_names) or folded & reserved:
                raise ValueError("FileGDB export has conflicting field names")
        for field in fields:
            if (
                not isinstance(field, dict)
                or field.get("type") == "geometry"
                or field.get("name") == geometry_field
                or _same_field_name(field.get("name"), fid_column)
            ):
                continue
            if target_layer.CreateField(_ogr_field_definition(field)) != ogr.OGRERR_NONE:
                raise RuntimeError(f"create FileGDB field failed: {field.get('name')}")
            if archive:
                definition = target_layer.GetLayerDefn()
                if definition.GetFieldDefn(definition.GetFieldCount() - 1).GetName() != field["name"]:
                    raise ValueError("FileGDB export would change an attribute field name")
    finally:
        dataset = None
    return {"protocol": BATCH_PROTOCOL, "created": True, **({} if archive else {"path": str(path)})}


def write_batch(
    protocol: str,
    access_plan: dict[str, Any],
    layer: str,
    fields: list[dict[str, Any]],
    spatial: dict[str, Any] | None,
    offset: int,
    rows: list[dict[str, Any]],
) -> dict[str, Any]:
    _require_protocol(protocol)
    plan = require_target_plan({"access_plan": access_plan})
    path, workspace = _filegdb_write_path(plan["target"])
    dataset = gdal.OpenEx(str(path), gdal.OF_VECTOR | gdal.OF_UPDATE, allowed_drivers=["OpenFileGDB"])
    if dataset is None:
        raise RuntimeError(f"open FileGDB target failed: {path}")
    try:
        target_layer = _required_layer(dataset, layer)
        current_count = target_layer.GetFeatureCount(force=1)
        if current_count != offset:
            raise RuntimeError(f"FileGDB target row count {current_count} does not match batch offset {offset}")
        primary = _primary_geometry(spatial or {})
        geometry_field = primary.get("name")
        srs = _archive_spatial_reference(spatial or {}) if workspace is not None else _spatial_reference(spatial or {})
        strict_srid = primary.get("srid", 0) if workspace is not None else None
        if target_layer.StartTransaction() != ogr.OGRERR_NONE:
            raise RuntimeError("start FileGDB batch transaction failed")
        try:
            for row in rows:
                _append_feature(target_layer, row, fields, geometry_field, srs, archive_srid=strict_srid)
            if target_layer.CommitTransaction() != ogr.OGRERR_NONE:
                raise RuntimeError("commit FileGDB batch transaction failed")
        except Exception:
            try:
                target_layer.RollbackTransaction()
            except RuntimeError:
                pass
            raise
    finally:
        dataset = None
    return {"protocol": BATCH_PROTOCOL, "written": len(rows), "offset": offset}


def write_close(
    protocol: str,
    access_plan: dict[str, Any],
    layer: str,
    fields: list[dict[str, Any]],
    spatial: dict[str, Any] | None,
    expected_row_count: int,
) -> dict[str, Any]:
    del fields
    _require_protocol(protocol)
    plan = require_target_plan({"access_plan": access_plan})
    path, workspace = _filegdb_write_path(plan["target"])
    try:
        reference = _archive_spatial_reference(spatial or {}) if workspace is not None else None
        extent = _completed_filegdb_extent(path, layer, expected_row_count, reference)
        if workspace is not None:
            output = workspace / plan["target"]["name"]
            _zip_filegdb(path, output)
            publish_target_file(output, plan)
        return {"protocol": BATCH_PROTOCOL, "closed": True, "row_count": expected_row_count, "extent": extent}
    finally:
        if workspace is not None and workspace.is_dir():
            shutil.rmtree(workspace)


def _completed_filegdb_extent(path: Path, layer: str, expected_row_count: int, source_crs) -> list[float]:
    dataset = gdal.OpenEx(str(path), gdal.OF_VECTOR, allowed_drivers=["OpenFileGDB"])
    if dataset is None:
        raise RuntimeError("open completed FileGDB failed")
    try:
        target_layer = _required_layer(dataset, layer)
        row_count = target_layer.GetFeatureCount(force=1)
        if row_count != expected_row_count:
            raise RuntimeError(f"FileGDB target row count {row_count} does not match expected {expected_row_count}")
        if source_crs is not None:
            output_crs = target_layer.GetSpatialRef()
            if output_crs is None:
                raise RuntimeError("FileGDB output is missing the source CRS")
            output_crs = output_crs.Clone()
            for reference in (output_crs, source_crs):
                reference.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
            if not output_crs.IsSame(source_crs):
                raise RuntimeError("FileGDB output changed the source CRS")
        return _layer_extent(target_layer)
    finally:
        dataset = None


def write_abort(
    protocol: str,
    access_plan: dict[str, Any],
    layer: str,
    fields: list[dict[str, Any]],
    spatial: dict[str, Any] | None,
) -> dict[str, Any]:
    del layer, fields, spatial
    _require_protocol(protocol)
    plan = require_target_plan({"access_plan": access_plan})
    path, workspace = _filegdb_write_path(plan["target"])
    root = workspace if workspace is not None else path
    if root.exists():
        shutil.rmtree(root)
    return {"protocol": BATCH_PROTOCOL, "aborted": True}


class _opened_source:
    def __init__(self, plan: dict[str, Any], *, inspect_empty_filegdb: bool = False):
        self.plan = plan
        self.inspect_empty_filegdb = inspect_empty_filegdb
        self.empty_filegdb = False
        self.stack = ExitStack()
        self.dataset = None
        self.kml_boolean_fields: set[str] = set()

    def describe_layer(self, layer):
        return _describe_layer(layer, source_format=self.plan["source"]["format"],
                               kml_boolean_fields=self.kml_boolean_fields)

    def __enter__(self):
        source = self.plan["source"]
        try:
            work_dir = Path(self.stack.enter_context(tempfile.TemporaryDirectory(prefix="addp-gdal-vector-")))
            source_format = source.get("format")
            driver_name = SOURCE_DRIVERS.get(source_format)
            if not driver_name:
                raise ValueError(f"unsupported GDAL vector source format: {source_format}")
            expected_kind = "directory" if source_format == "filegdb" else "file"
            if source.get("kind") != expected_kind:
                raise ValueError(f"{source_format} source requires {expected_kind} access")
            if expected_kind == "directory":
                path = stage_source_directory(self.plan, work_dir)
            else:
                path = stage_source_file(self.plan, work_dir, max_bytes=KMZ_MAX_BYTES if source_format == "kmz" else None)
            if source_format in ("kml", "kmz", "gml"):
                # Mounted access points to the original source. GML may create
                # .gfs sidecars or discover adjacent schemas: isolate that too.
                xml_format = "kml" if source_format == "kmz" else source_format
                isolated_path = work_dir / ("dataset." + xml_format)
                if source_format == "kmz":
                    _extract_single_kml(path, isolated_path)
                else:
                    shutil.copyfile(path, isolated_path)
                path = isolated_path
                custom_fields, self.kml_boolean_fields = _validate_vector_xml(path, xml_format)
                if xml_format == "kml":
                    self.stack.enter_context(gdal.config_options(_kml_read_options(custom_fields)))
            elif source_format == "topojson":
                _validate_topology(path)
            _required_driver(driver_name, writable=False)
            try:
                open_options = ["DOWNLOAD_SCHEMA=NO", "USE_SCHEMA_IMPORT=NO"] if source_format == "gml" else []
                self.dataset = gdal.OpenEx(str(path), gdal.OF_VECTOR, allowed_drivers=[driver_name], open_options=open_options)
            except RuntimeError:
                if not (self.inspect_empty_filegdb and driver_name == "OpenFileGDB"):
                    raise
                self.dataset = _open_empty_filegdb(path)
                if self.dataset is None:
                    raise
                self.empty_filegdb = True
            if self.dataset is None:
                raise RuntimeError(f"open {source.get('format')} dataset failed: {path}")
            return self.dataset
        except Exception:
            self.stack.close()
            raise

    def __exit__(self, exc_type, exc_value, traceback):
        self.dataset = None
        self.stack.close()


def _open_empty_filegdb(path: Path):
    """Confirm a FileGDB has only its internal tables before treating it as empty."""
    try:
        dataset = gdal.OpenEx(
            str(path),
            gdal.OF_VECTOR,
            allowed_drivers=["OpenFileGDB"],
            open_options=["LIST_ALL_TABLES=YES"],
        )
    except RuntimeError:
        return None
    if dataset is None:
        return None
    layer_names = {
        dataset.GetLayerByIndex(index).GetName()
        for index in range(dataset.GetLayerCount())
    }
    return dataset if layer_names == FILEGDB_SYSTEM_TABLES else None


def _required_driver(name: str, *, writable: bool):
    driver = gdal.GetDriverByName(name)
    if driver is None:
        raise RuntimeError(f"GDAL driver is unavailable: {name}")
    if writable and driver.GetMetadataItem(gdal.DCAP_CREATE) != "YES":
        raise RuntimeError(f"GDAL driver is not writable: {name}")
    return driver


def _required_layer(dataset, name: str):
    layer_name = _require_text(name, "layer")
    layer = dataset.GetLayerByName(layer_name)
    if layer is None:
        available = [dataset.GetLayerByIndex(index).GetName() for index in range(dataset.GetLayerCount())]
        raise ValueError(f"layer not found: {layer_name}; available={available}")
    return layer


def _extract_single_kml(path: Path, destination: Path) -> None:
    try:
        with zipfile.ZipFile(path) as archive:
            members = archive.infolist()
            if len(members) != 1:
                raise ValueError("KMZ requires exactly one KML member")
            member = members[0]
            name = member.filename
            file_type = stat.S_IFMT(member.external_attr >> 16)
            if (
                name != member.orig_filename or "/" in name or "\\" in name
                or not name.lower().endswith(".kml") or file_type not in (0, stat.S_IFREG)
            ):
                raise ValueError("KMZ requires a regular KML member in the root directory")
            if member.flag_bits & 1 or member.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED):
                raise ValueError("KMZ member encryption or compression is unsupported")
            if not 0 < member.file_size <= KMZ_MAX_BYTES:
                raise ValueError("KMZ KML member exceeds the byte budget or is empty")
            with archive.open(member) as src, destination.open("xb") as dst:
                shutil.copyfileobj(src, dst, length=65536)
                if dst.tell() != member.file_size:
                    raise ValueError("KMZ member length does not match its declaration")
    except zipfile.BadZipFile as exc:
        raise ValueError("invalid KMZ archive") from exc


def _kml_read_options(custom_fields: set[str]) -> dict[str, str]:
    options = {"LIBKML_EXTERNAL_STYLE": "NO", "LIBKML_WRAPDATELINE": "NO"}
    for option, name in KML_NATIVE_FIELDS.items():
        while name.casefold() in custom_fields:
            name = f"kml:{name}"
        options[f"LIBKML_{option}_FIELD"] = name
    return options


def _validate_vector_xml(path: Path, source_format: str) -> tuple[set[str], set[str]]:
    """Validate the staged file before GDAL can resolve any XML dependencies."""
    parser = xml.parsers.expat.ParserCreate(namespace_separator="}")
    custom_fields: set[str] = set()
    schemas: set[str] = set()
    schema_references: set[str] = set()
    kml_tree = ElementTree.TreeBuilder() if source_format == "kml" else None

    def reject_declaration(*args):
        raise ValueError("vector XML DTD and entity declarations are unsupported")

    def start_element(name, attributes):
        local_name = name.rsplit("}", 1)[-1]
        if kml_tree is not None:
            if local_name in {
                "Model", "GroundOverlay", "ScreenOverlay", "PhotoOverlay", "NetworkLink", "Track", "MultiTrack",
            }:
                raise ValueError(f"KML {local_name} is unsupported by the simple-feature reader")
            if local_name in {"SimpleField", "Data"} and (field_name := attributes.get("name")):
                custom_fields.add(field_name.casefold())
            elif local_name == "Schema" and (schema_id := attributes.get("id")):
                if schema_id in schemas:
                    raise ValueError("duplicate KML Schema id")
                schemas.add(schema_id)
            elif local_name == "SchemaData":
                reference = attributes.get("schemaUrl", "")
                if not reference.startswith("#") or len(reference) == 1:
                    raise ValueError("KML SchemaData requires a same-file Schema reference")
                schema_references.add(reference[1:])
            kml_tree.start(_expat_to_et_name(name), {
                _expat_to_et_name(key): value for key, value in attributes.items()
            })
        for attribute, value in attributes.items():
            if source_format == "gml" and attribute.rsplit("}", 1)[-1] == "srsName" and value.strip():
                if not re.fullmatch(
                    r"(?:EPSG:\d+|urn:(?:x-)?ogc:def:crs:EPSG:[^:]*:\d+|"
                    r"https?://www\.opengis\.net/def/crs/EPSG/[^/]+/\d+|"
                    r"https?://www\.opengis\.net/gml/srs/epsg\.xml#\d+|"
                    r"OGC:CRS84|urn:ogc:def:crs:OGC:[^:]*:CRS84)", value.strip(), re.IGNORECASE,
                ):
                    raise ValueError("GML external or unsupported CRS references are unsupported")
            if attribute == "http://www.w3.org/1999/xlink}href" and value.strip():
                raise ValueError("vector XML XLink dependencies are unsupported")
            if attribute in {
                "http://www.w3.org/2001/XMLSchema-instance}schemaLocation",
                "http://www.w3.org/2001/XMLSchema-instance}noNamespaceSchemaLocation",
            } and value.strip():
                # Keep ordinary schema annotations; DOWNLOAD_SCHEMA=NO prevents
                # network retrieval. Relative basenames cannot escape staging.
                locations = value.split()
                if attribute.endswith("}schemaLocation"):
                    if len(locations) % 2:
                        raise ValueError("invalid XML schemaLocation")
                    locations = locations[1::2]
                for location in locations:
                    uri = urlsplit(location)
                    if uri.scheme in {"http", "https"} and uri.netloc:
                        continue
                    if uri.scheme or uri.netloc or "/" in location or "\\" in location or location in {".", ".."}:
                        raise ValueError("vector XML external schema paths are unsupported")

    parser.StartDoctypeDeclHandler = reject_declaration
    parser.EntityDeclHandler = reject_declaration
    parser.ExternalEntityRefHandler = reject_declaration
    parser.StartElementHandler = start_element
    if kml_tree is not None:
        parser.EndElementHandler = lambda name: kml_tree.end(_expat_to_et_name(name))
        parser.CharacterDataHandler = kml_tree.data
    with path.open("rb") as stream:
        while chunk := stream.read(65536):
            parser.Parse(chunk, False)
        parser.Parse(b"", True)
    if schema_references - schemas:
        raise ValueError("KML SchemaData references an unknown Schema")
    boolean_fields = _normalize_kml_booleans(path, kml_tree.close()) if kml_tree is not None else set()
    return custom_fields, boolean_fields


def _expat_to_et_name(name: str) -> str:
    return f"{{{name}" if "}" in name else name


def _normalize_kml_booleans(path: Path, root: ElementTree.Element) -> set[str]:
    namespace, delimiter, _ = root.tag.rpartition("}")
    prefix = namespace + delimiter
    by_schema: dict[str, set[str]] = {}
    boolean_fields: set[str] = set()
    other_fields = {name.casefold() for data in root.iter(prefix + "Data") if (name := data.get("name"))}
    for schema in root.iter(prefix + "Schema"):
        declared_booleans: set[str] = set()
        for field in schema.findall(prefix + "SimpleField"):
            name = field.get("name")
            if not name:
                continue
            if field.get("type") == "bool":
                declared_booleans.add(name)
                boolean_fields.add(name.casefold())
            else:
                other_fields.add(name.casefold())
        if schema_id := schema.get("id"):
            by_schema[f"#{schema_id}"] = declared_booleans
    if boolean_fields & other_fields:
        raise ValueError("conflicting KML boolean and non-boolean declarations")
    if not boolean_fields:
        return boolean_fields
    changed = False
    for data in root.iter(prefix + "SchemaData"):
        names = by_schema.get(data.get("schemaUrl"))
        if not names:
            continue
        for value in data.findall(prefix + "SimpleData"):
            if value.get("name") not in names:
                continue
            literal = (value.text or "").strip()
            canonical = {"true": "1", "false": "0", "1": "1", "0": "0"}.get(literal)
            if canonical is None or len(value):
                raise ValueError("invalid KML boolean value")
            if value.text != canonical:
                value.text = canonical
                changed = True
    if changed:
        ElementTree.ElementTree(root).write(path, encoding="utf-8", xml_declaration=True)
    return boolean_fields


def _validate_topology(path: Path) -> None:
    """Reject unsupported dimensions and bad arc references that OGR skips."""
    with path.open("r", encoding="utf-8-sig") as stream:
        topology = json.load(stream)
    if not isinstance(topology, dict) or topology.get("type") != "Topology":
        raise ValueError("TopoJSON requires a Topology root")
    arcs, objects = topology.get("arcs"), topology.get("objects")
    if not isinstance(arcs, list) or not isinstance(objects, dict):
        raise ValueError("TopoJSON requires objects and arcs")
    transform = topology.get("transform")

    def position(value, *, quantized=False):
        if not isinstance(value, list) or len(value) != 2:
            raise ValueError("TopoJSON reader supports two-dimensional positions only")
        for number in value:
            if isinstance(number, bool) or not isinstance(number, (int, float)) or not math.isfinite(number):
                raise ValueError("TopoJSON positions must contain finite numbers")
            if quantized and not isinstance(number, int):
                raise ValueError("quantized TopoJSON positions must be integers")

    if transform is not None:
        if not isinstance(transform, dict):
            raise ValueError("invalid TopoJSON transform")
        position(transform.get("scale"))
        position(transform.get("translate"))
    for arc in arcs:
        if not isinstance(arc, list) or len(arc) < 2:
            raise ValueError("TopoJSON arcs require at least two positions")
        for value in arc:
            position(value, quantized=transform is not None)

    def references(value, depth):
        if not isinstance(value, list) or not value:
            raise ValueError("invalid TopoJSON arc references")
        for item in value:
            if depth:
                references(item, depth - 1)
            elif isinstance(item, bool) or not isinstance(item, int) or not 0 <= (item if item >= 0 else ~item) < len(arcs):
                raise ValueError("TopoJSON arc reference is out of range")

    def geometry(value, *, nested=False):
        if value is None:
            raise ValueError("null TopoJSON geometry objects are unsupported")
        if not isinstance(value, dict):
            raise ValueError("invalid TopoJSON geometry")
        kind = value.get("type")
        if kind == "GeometryCollection":
            if nested:
                raise ValueError("nested TopoJSON geometry collections are unsupported")
            children = value.get("geometries")
            if not isinstance(children, list):
                raise ValueError("invalid TopoJSON geometry collection")
            for child in children:
                geometry(child, nested=True)
        elif kind == "Point":
            position(value.get("coordinates"), quantized=transform is not None)
        elif kind == "MultiPoint":
            coordinates = value.get("coordinates")
            if not isinstance(coordinates, list):
                raise ValueError("invalid TopoJSON MultiPoint")
            for coordinate in coordinates:
                position(coordinate, quantized=transform is not None)
        elif kind in {"LineString", "MultiLineString", "Polygon", "MultiPolygon"}:
            references(value.get("arcs"), {"LineString": 0, "MultiLineString": 1, "Polygon": 1, "MultiPolygon": 2}[kind])
        else:
            raise ValueError(f"unsupported TopoJSON geometry type: {kind}")

    for value in objects.values():
        geometry(value)


def _describe_layer(layer, *, source_format: str, kml_boolean_fields: set[str]) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    definition = layer.GetLayerDefn()
    if source_format in VECTOR_EXCHANGE_FORMATS and definition.GetGeomFieldCount() > 1:
        raise ValueError("vector exchange layers with multiple geometry fields are unsupported")
    fields: list[dict[str, Any]] = []
    fid_column = layer.GetFIDColumn()
    if fid_column and all(
        not _same_field_name(fid_column, definition.GetFieldDefn(index).GetName())
        for index in range(definition.GetFieldCount())
    ):
        fid64 = layer.GetMetadataItem(ogr.OLMD_FID64) == "YES"
        fields.append({
            "name": fid_column,
            "type": "bigint" if fid64 else "int",
            "native_type": "FID64" if fid64 else "FID",
            "nullable": False,
            "ordinal_position": 1,
        })
    fields.extend(
        _field_info(definition.GetFieldDefn(index), len(fields) + index + 1, kml_boolean_fields)
        for index in range(definition.GetFieldCount())
    )
    if ogr.GT_Flatten(definition.GetGeomType()) == ogr.wkbNone:
        return fields, {}
    geometry_name = layer.GetGeometryColumn() or "geometry"
    existing_names = {field["name"].casefold() for field in fields}
    base_geometry_name = geometry_name
    suffix = 1
    while geometry_name.casefold() in existing_names:
        geometry_name = f"{base_geometry_name}_{suffix}"
        suffix += 1
    geometry_type = _geometry_type_name(definition.GetGeomType())
    fields.append({
        "name": geometry_name,
        "type": "geometry",
        "native_type": ogr.GeometryTypeToName(definition.GetGeomType()),
        "nullable": True,
        "ordinal_position": len(fields) + 1,
    })
    # TopoJSON supports projected positions but defines no CRS declaration.
    # The driver's implicit WGS84 is not evidence about the source coordinates.
    srs = None if source_format == "topojson" else layer.GetSpatialRef()
    srid = _authority_code(srs)
    geometry_column: dict[str, Any] = {
        "name": geometry_name,
        "geometry_type": geometry_type,
        "dimension": 3 if ogr.GT_HasZ(definition.GetGeomType()) else 2,
        "nullable": True,
    }
    spatial: dict[str, Any] = {
        "geometry_columns": [geometry_column],
        "primary_geometry_column": geometry_name,
        "extent": _layer_extent(layer),
    }
    if srid > 0:
        spatial["srid"] = srid
        spatial["crs_ref"] = f"epsg:{srid}"
        geometry_column["srid"] = srid
        geometry_column["crs_ref"] = f"epsg:{srid}"
    if srs is not None:
        definition_text = srs.ExportToWkt()
        if definition_text:
            crs_id = spatial.get("crs_ref") or "gdal:wkt"
            spatial["crs_ref"] = crs_id
            geometry_column["crs_ref"] = crs_id
            spatial["crs_definitions"] = [{
                "id": crs_id,
                "definition_encoding": "wkt",
                "definition": definition_text,
                "source": "gdal_vector_dataset",
            }]
    return fields, spatial


def _field_info(definition, ordinal: int, kml_boolean_fields: set[str]) -> dict[str, Any]:
    field_type = definition.GetType()
    name = definition.GetName()
    kml_boolean = name.casefold() in kml_boolean_fields
    result = {
        "name": name,
        "type": "bool" if kml_boolean else _addp_field_type(field_type, definition.GetSubType()),
        "native_type": "bool" if kml_boolean else definition.GetFieldTypeName(field_type),
        "nullable": bool(definition.IsNullable()),
        "ordinal_position": ordinal,
    }
    if definition.GetWidth() > 0:
        result["size"] = definition.GetWidth()
        result["precision"] = definition.GetWidth()
    if definition.GetPrecision() > 0:
        result["scale"] = definition.GetPrecision()
    return result


def _addp_field_type(field_type: int, subtype: int) -> str:
    if subtype == ogr.OFSTBoolean:
        return "bool"
    return {
        ogr.OFTInteger: "int",
        ogr.OFTInteger64: "bigint",
        ogr.OFTReal: "double",
        ogr.OFTBinary: "bytes",
        ogr.OFTDate: "date",
        ogr.OFTTime: "time",
        ogr.OFTDateTime: "timestamp",
        ogr.OFTStringList: "array",
        ogr.OFTIntegerList: "array",
        ogr.OFTInteger64List: "array",
        ogr.OFTRealList: "array",
    }.get(field_type, "string")


def _feature_row(
    feature,
    fields: list[dict[str, Any]],
    geometry_field: str | None,
    srid: int,
    fid_column: str | None = None,
) -> dict[str, Any]:
    row: dict[str, Any] = {}
    for field in fields:
        name = field["name"]
        if field["type"] == "geometry":
            continue
        if _same_field_name(name, fid_column):
            row[name] = feature.GetFID()
            continue
        index = feature.GetFieldIndex(name)
        if index < 0 or not feature.IsFieldSetAndNotNull(index):
            row[name] = None
            continue
        value = feature.GetField(index)
        if isinstance(value, (dt.date, dt.datetime, dt.time)):
            value = value.isoformat()
        elif field["type"] == "bool":
            value = bool(value)
        elif field["type"] == "bytes" and isinstance(value, (bytes, bytearray, memoryview)):
            value = base64.b64encode(bytes(value)).decode("ascii")
        row[name] = value
    geometry = feature.GetGeometryRef()
    if geometry_field:
        row[geometry_field] = (
            None
            if _is_missing_geometry(geometry)
            else base64.b64encode(_ewkb(geometry, srid)).decode("ascii")
        )
    return row


def _ewkb(geometry, srid: int) -> bytes:
    shape = from_wkb(bytes(geometry.ExportToWkb()))
    if srid > 0:
        shape = set_srid(shape, srid)
    return to_wkb(shape, hex=False, include_srid=srid > 0, flavor="extended", output_dimension=3)


def _append_feature(layer, row: dict[str, Any], fields: list[dict[str, Any]], geometry_field: str | None, srs, *, archive_srid=None) -> None:
    feature = ogr.Feature(layer.GetLayerDefn())
    try:
        fid_column = layer.GetFIDColumn()
        for field in fields:
            name = field.get("name")
            if not name or field.get("type") == "geometry" or name == geometry_field:
                continue
            value = row.get(name)
            if value is None:
                continue
            if _same_field_name(name, fid_column):
                if isinstance(value, bool) or not isinstance(value, int):
                    raise ValueError(f"FileGDB feature id {name} must be an integer")
                feature.SetFID(value)
                continue
            if field.get("type") in {"json", "array"} and not isinstance(value, str):
                value = json.dumps(value, ensure_ascii=False, separators=(",", ":"))
            elif field.get("type") == "bytes" and isinstance(value, str):
                value = base64.b64decode(value)
            feature.SetField(name, value)
        if geometry_field and row.get(geometry_field) is not None:
            encoded = row[geometry_field]
            ewkb = base64.b64decode(encoded) if isinstance(encoded, str) else bytes(encoded)
            shape = from_wkb(ewkb)
            if archive_srid is not None:
                type_word = int.from_bytes(ewkb[1:5], "little" if ewkb[0] == 1 else "big")
                if shape.has_z or getattr(shape, "has_m", False) or type_word & 0xc0000000:
                    raise ValueError("FileGDB export requires XY geometry")
                if shape.is_empty or (archive_srid > 0 and get_srid(shape) != archive_srid):
                    raise ValueError("FileGDB export cannot preserve empty geometry or mismatched SRID")
            geometry = ogr.CreateGeometryFromWkb(to_wkb(shape, hex=False, include_srid=False, flavor="iso", output_dimension=3))
            if srs is not None:
                geometry.AssignSpatialReference(srs)
            feature.SetGeometry(geometry)
        if layer.CreateFeature(feature) != ogr.OGRERR_NONE:
            raise RuntimeError("append FileGDB feature failed")
    finally:
        feature = None


def _same_field_name(left: Any, right: Any) -> bool:
    return bool(left and right and str(left).casefold() == str(right).casefold())


def _ogr_field_definition(field: dict[str, Any]):
    name = _require_text(field.get("name"), "field.name")
    field_type = {
        "bool": ogr.OFTInteger,
        "int": ogr.OFTInteger,
        "bigint": ogr.OFTInteger64,
        "float": ogr.OFTReal,
        "double": ogr.OFTReal,
        "decimal": ogr.OFTReal,
        "bytes": ogr.OFTBinary,
        "date": ogr.OFTDate,
        "time": ogr.OFTTime,
        "timestamp": ogr.OFTDateTime,
    }.get(field.get("type"), ogr.OFTString)
    definition = ogr.FieldDefn(name, field_type)
    if field.get("type") == "bool":
        definition.SetSubType(ogr.OFSTBoolean)
    if isinstance(field.get("size"), int) and field["size"] > 0:
        definition.SetWidth(field["size"])
    if isinstance(field.get("scale"), int) and field["scale"] > 0:
        definition.SetPrecision(field["scale"])
    definition.SetNullable(bool(field.get("nullable", True)))
    return definition


def _primary_geometry(spatial: dict[str, Any]) -> dict[str, Any]:
    columns = spatial.get("geometry_columns")
    if not isinstance(columns, list):
        return {}
    primary = spatial.get("primary_geometry_column")
    for column in columns:
        if isinstance(column, dict) and column.get("name") == primary:
            return column
    return columns[0] if columns and isinstance(columns[0], dict) else {}


def _spatial_reference(spatial: dict[str, Any]):
    srid = spatial.get("srid") or _primary_geometry(spatial).get("srid")
    reference = osr.SpatialReference()
    if isinstance(srid, int) and srid > 0 and reference.ImportFromEPSG(srid) == ogr.OGRERR_NONE:
        return reference
    definitions = spatial.get("crs_definitions")
    if isinstance(definitions, list):
        for definition in definitions:
            if isinstance(definition, dict) and definition.get("definition"):
                if reference.ImportFromWkt(definition["definition"]) == ogr.OGRERR_NONE:
                    return reference
    return None


def _authority_code(srs) -> int:
    if srs is None:
        return 0
    try:
        code = srs.GetAuthorityCode(None)
        if code:
            return int(code)
    except (TypeError, ValueError, RuntimeError):
        pass
    try:
        srs.AutoIdentifyEPSG()
    except RuntimeError:
        pass
    try:
        code = srs.GetAuthorityCode(None)
        if code:
            return int(code)
        for match, confidence in srs.FindMatches():
            if confidence != 100 or match.GetAuthorityName(None) != "EPSG":
                continue
            code = match.GetAuthorityCode(None)
            if code:
                return int(code)
        return 0
    except (TypeError, ValueError, RuntimeError):
        return 0


def _is_missing_geometry(geometry) -> bool:
    if geometry is None or geometry.IsEmpty():
        return True
    envelope = geometry.GetEnvelope()
    return any(
        not math.isfinite(value) or abs(value) >= sys.float_info.max / 2
        for value in envelope
    )


def _geometry_type_name(geometry_type: int) -> str:
    flat = ogr.GT_Flatten(geometry_type)
    return {
        ogr.wkbPoint: "Point",
        ogr.wkbLineString: "LineString",
        ogr.wkbPolygon: "Polygon",
        ogr.wkbMultiPoint: "MultiPoint",
        ogr.wkbMultiLineString: "MultiLineString",
        ogr.wkbMultiPolygon: "MultiPolygon",
        ogr.wkbGeometryCollection: "GeometryCollection",
    }.get(flat, "Geometry")


def _ogr_geometry_type(name: Any) -> int:
    normalized = str(name or "Geometry").replace(" ", "").lower()
    return {
        "point": ogr.wkbPoint,
        "linestring": ogr.wkbLineString,
        "polygon": ogr.wkbPolygon,
        "multipoint": ogr.wkbMultiPoint,
        "multilinestring": ogr.wkbMultiLineString,
        "multipolygon": ogr.wkbMultiPolygon,
        "geometrycollection": ogr.wkbGeometryCollection,
    }.get(normalized, ogr.wkbUnknown)


def _layer_extent(layer) -> list[float]:
    extent = layer.GetExtent(force=1)
    return [] if extent is None else [extent[0], extent[2], extent[1], extent[3]]


def _filegdb_write_path(target: dict[str, Any]) -> tuple[Path, Path | None]:
    access = target["access"]
    if target["kind"] == "directory" and access["method"] == "mounted_path":
        return _mounted_target_path(target), None
    name = target["name"]
    if (target["format"] != "filegdb" or target["kind"] != "file" or access["method"] != "object_store"
            or target["write_mode"] != "create" or target.get("content_type") != "application/zip"
            or not name.endswith(".gdb.zip") or len(name) <= len(".gdb.zip")
            or "/" in name or "\\" in name or access["object"].rsplit("/", 1)[-1] != name):
        raise WorkflowAccessError("invalid FileGDB archive target")
    identity = json.dumps([access["endpoint"], access["bucket"], access["object"]], separators=(",", ":"))
    workspace = Path(tempfile.gettempdir()) / "addp-filegdb-exports" / hashlib.sha256(identity.encode()).hexdigest()
    if workspace.is_symlink() or workspace.parent.is_symlink():
        raise WorkflowAccessError("invalid FileGDB archive workspace")
    if workspace.parent.exists():
        root = workspace.parent.stat()
        if not stat.S_ISDIR(root.st_mode) or root.st_uid != os.geteuid() or stat.S_IMODE(root.st_mode) != 0o700:
            raise WorkflowAccessError("invalid private FileGDB archive workspace")
    return workspace / name.removesuffix(".zip"), workspace


def _prepare_filegdb_workspace(workspace: Path) -> None:
    root = workspace.parent
    root.mkdir(mode=0o700, exist_ok=True)
    # An interrupted native process can leave a workspace behind. Expire old
    # execution-owned directories without following links or touching exports.
    cutoff = time.time() - 24 * 60 * 60
    for child in root.iterdir():
        if not re.fullmatch(r"[0-9a-f]{64}", child.name):
            continue
        try:
            info = child.lstat()
        except FileNotFoundError:
            continue
        if stat.S_ISDIR(info.st_mode) and info.st_mtime < cutoff:
            shutil.rmtree(child, ignore_errors=True)
    workspace.mkdir(mode=0o700)


def _archive_spatial_reference(spatial: dict[str, Any]):
    primary = _primary_geometry(spatial)
    reference_id = primary.get("crs_ref") or spatial.get("crs_ref")
    srid = primary.get("srid") or spatial.get("srid")
    reference = osr.SpatialReference()
    for definition in spatial.get("crs_definitions") or []:
        if not reference_id or definition.get("id") != reference_id:
            continue
        encoding = definition.get("definition_encoding")
        value = definition.get("definition")
        if encoding == "wkt" and value and reference.ImportFromWkt(value) == ogr.OGRERR_NONE:
            return reference
        raise ValueError("FileGDB export could not read the source CRS definition")
    if isinstance(srid, int) and srid > 0 and reference_id in (None, "", f"EPSG:{srid}"):
        if reference.ImportFromEPSG(srid) == ogr.OGRERR_NONE:
            return reference
    raise ValueError("FileGDB export requires a known source CRS")


def _validate_archive_layer(fields, spatial) -> None:
    spatial = spatial or {}
    columns = spatial.get("geometry_columns") or []
    primary = _primary_geometry(spatial)
    geometry = _ogr_geometry_type(primary.get("geometry_type"))
    if (len(columns) != 1 or not primary.get("name") or primary.get("dimension") != 2
            or geometry in {ogr.wkbUnknown, ogr.wkbGeometryCollection}):
        raise ValueError("FileGDB export requires one declared XY geometry column and a known source CRS")
    geometry_fields = [field["name"] for field in fields if field.get("type") == "geometry"]
    if geometry_fields != [primary["name"]]:
        raise ValueError("FileGDB export geometry field does not match the source layer")
    if any(field.get("type") not in {"geometry", "string", "int", "bool", "float", "double"} for field in fields):
        raise ValueError("FileGDB export contains an unsupported attribute type")


def _zip_filegdb(root: Path, output: Path) -> None:
    members = sorted(root.iterdir())
    if not members or any(member.is_symlink() or not member.is_file() for member in members):
        raise WorkflowAccessError("FileGDB output has invalid directory members")
    with zipfile.ZipFile(output, "x", compression=zipfile.ZIP_DEFLATED) as archive:
        archive.write(root, root.name)
        for member in members:
            archive.write(member, f"{root.name}/{member.name}")


def _mounted_target_path(target: dict[str, Any]) -> Path:
    access = target.get("access")
    if not isinstance(access, dict) or access.get("method") != "mounted_path":
        raise WorkflowAccessError("stateless GDAL vector writer currently requires mounted_path target")
    path = Path(_require_text(access.get("path"), "access_plan.target.access.path"))
    if path.suffix.lower() != ".gdb":
        raise WorkflowAccessError("FileGDB target path must end with .gdb")
    return path


def _require_protocol(protocol: str) -> None:
    if protocol != BATCH_PROTOCOL:
        raise ValueError(f"protocol must be {BATCH_PROTOCOL}")


def _require_text(value: Any, name: str) -> str:
    text = value.strip() if isinstance(value, str) else ""
    if not text:
        raise ValueError(f"{name} is required")
    return text


def _param(name: str, data_type: str, description: str, *, required: bool = True, default: Any = None) -> OperatorParam:
    return OperatorParam(
        name=name,
        type="param",
        data_type=data_type,
        required=required,
        default=default,
        description=description,
    )


def _metadata(name: str, effects: list[str], params: list[OperatorParam]) -> OperatorMetadata:
    return OperatorMetadata(
        name=name,
        type=OperatorType.GENERAL,
        category=OperatorCategory.COMMON_IO,
        description=name,
        brief_description="GDAL vector dataset batch protocol",
        execution_modes=["direct"],
        effects=effects,
        overview="由 ADDP 格式 Provider 调用的 GDAL vector dataset 批处理算子。",
        params=params,
        use_cases=["MDB 格式识别", "FileGDB child 读取", "FileGDB child 写出", "PGeo / KML / KMZ / GML / TopoJSON child 只读"],
        notes=["仅供受控 direct 调用", "geometry 固定 EWKB", "Runtime 不解析 locator"],
        workflow_example={},
        attributes={"protocol": BATCH_PROTOCOL, "runtime_session": "stateless"},
    )


_ACCESS_PLAN_PARAM = _param("access_plan", "object", "addp.workflow.access-plan/v1")
_PROTOCOL_PARAM = _param("protocol", "string", BATCH_PROTOCOL)
_LAYER_PARAM = _param("layer", "string", "由容器 child 解析得到的真实入口")
_FIELDS_PARAM = _param("fields", "object", "ADDP FieldInfo 数组")
_SPATIAL_PARAM = _param("spatial", "object", "ADDP SpatialInfo", required=False)


_NATIVE_FUNCTIONS = {function.__name__: function for function in (
    detect, inspect, read_open, read_batch, read_close,
    write_open, write_batch, write_close, write_abort,
)}


def _native_process_main():
    """Only the fixed batch operations are exposed to the private stdin protocol."""
    request = json.load(sys.stdin)
    try:
        result = _NATIVE_FUNCTIONS[request["operation"]](**request["params"])
        response = {"result": result}
    except Exception as exc:
        response = {"error": str(exc)}
    print(json.dumps(response, ensure_ascii=False, allow_nan=False))


def _register_native_operator(metadata, function):
    @wraps(function)
    def invoke(**params):
        # A fresh interpreter must initialize PROJ/SQLite, not the forked HTTP
        # worker. Use this route on every platform, as vector tiles already do.
        # Access-plan credentials are sent on stdin, never in process arguments.
        completed = _native_process.run([
            sys.executable, "-c",
            "from operators.gdal_vector_dataset import _native_process_main; _native_process_main()",
        ], input=json.dumps({"operation": function.__name__, "params": params}, allow_nan=False),
            capture_output=True, text=True, timeout=600)
        if completed.returncode != 0:
            raise RuntimeError(f"GDAL vector operation process exited with code {completed.returncode}")
        response = json.loads(completed.stdout)
        if "error" in response:
            raise ValueError(response["error"])
        return response["result"]

    return register_operator(metadata, invoke)


OPERATORS = dict([
    _register_native_operator(_metadata(DETECT_OPERATORS[0], ["read"], [_ACCESS_PLAN_PARAM]), detect),
    _register_native_operator(_metadata(INSPECT_OPERATORS[0], ["read"], [
        _ACCESS_PLAN_PARAM,
        _param("child_limit", "int", "最多返回的轻量 child 数量", required=False, default=100),
    ]), inspect),
    _register_native_operator(_metadata(READ_OPERATORS[0], ["read"], [_PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM]), read_open),
    _register_native_operator(_metadata(READ_OPERATORS[1], ["read"], [
        _PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM,
        _param("offset", "int", "逻辑起始行"),
        _param("limit", "int", "本批最大行数"),
    ]), read_batch),
    _register_native_operator(_metadata(READ_OPERATORS[2], ["read"], [_PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM]), read_close),
    _register_native_operator(_metadata(WRITE_OPERATORS[0], ["write", "ddl"], [
        _PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM, _FIELDS_PARAM, _SPATIAL_PARAM,
    ]), write_open),
    _register_native_operator(_metadata(WRITE_OPERATORS[1], ["write"], [
        _PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM, _FIELDS_PARAM, _SPATIAL_PARAM,
        _param("offset", "int", "目标当前行数"),
        _param("rows", "object", "BatchData 行数组"),
    ]), write_batch),
    _register_native_operator(_metadata(WRITE_OPERATORS[2], ["write"], [
        _PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM, _FIELDS_PARAM, _SPATIAL_PARAM,
        _param("expected_row_count", "int", "提交时预期总行数"),
    ]), write_close),
    _register_native_operator(_metadata(WRITE_OPERATORS[3], ["write", "ddl"], [
        _PROTOCOL_PARAM, _ACCESS_PLAN_PARAM, _LAYER_PARAM, _FIELDS_PARAM, _SPATIAL_PARAM,
    ]), write_abort),
])
