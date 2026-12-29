"""Minimal, deterministic LAS 2.0 ASCII table reader for the format protocol.

The reader deliberately accepts the first supported LAS profile only.  Binary
LAS point clouds are identified by the existing ``LASF`` header and are left to
the point-cloud format provider.  This module handles a text LAS well-log file
with ``WRAP.NO`` and a numeric ``~Ascii`` section.
"""

from __future__ import annotations

import io
import json
import math
from dataclasses import dataclass
from typing import Any

from flask import Response, request


FORMAT_ID = "well_log_las"
PLUGIN_ID = "geology.well-log-las"
VERSION = "1.0.0"
PROTOCOL = "addp.format.table/v1"


class LasError(ValueError):
    """Input is not in the supported LAS profile."""


@dataclass(frozen=True)
class Curve:
    name: str
    unit: str
    description: str


@dataclass(frozen=True)
class LasDocument:
    well_name: str
    depth_unit: str
    null_value: float | None
    step: float | None
    curves: tuple[Curve, ...]
    rows: tuple[tuple[float | None, ...], ...]


def _decode(raw: bytes) -> str:
    if not raw:
        raise LasError("empty LAS input")
    # LAS 2.0 ASCII files are commonly ASCII, but latin-1 preserves vendor
    # descriptions without making identification depend on a locale.
    try:
        return raw.decode("utf-8-sig")
    except UnicodeDecodeError:
        return raw.decode("latin-1")


def _section_name(line: str) -> str | None:
    stripped = line.strip()
    if not stripped.startswith("~"):
        return None
    return stripped[1:].split()[0].lower()


def _header_value(line: str) -> tuple[str, str, str] | None:
    stripped = line.strip()
    if not stripped or stripped.startswith("#") or stripped.startswith("~"):
        return None
    body, _, description = stripped.partition(":")
    token = body.split(None, 1)[0] if body.split() else ""
    if not token:
        return None
    if "." in token:
        mnemonic, unit = token.split(".", 1)
    else:
        mnemonic, unit = token, ""
    rest = body[len(token):].strip()
    return mnemonic.strip().upper(), unit.strip(), (rest or description).strip()


def _number(text: str) -> float:
    value = float(text)
    if not math.isfinite(value):
        raise ValueError(text)
    return value


def parse_las(raw: bytes, *, include_rows: bool) -> LasDocument:
    text = _decode(raw)
    lines = text.splitlines()
    sections: dict[str, list[str]] = {}
    current: str | None = None
    for line in lines:
        name = _section_name(line)
        if name is not None:
            current = name
            sections.setdefault(name, [])
            continue
        if current is not None:
            sections[current].append(line)

    version_lines = [_header_value(line) for line in sections.get("version", [])]
    version = {item[0]: item[2] for item in version_lines if item}
    version_value = version.get("VERS", "").split()
    if not version_value or version_value[0] != "2.0":
        raise LasError("only LAS version 2.0 is supported")
    wrap = {item[0]: item[2] for item in (_header_value(line) for line in sections.get("version", [])) if item}
    if wrap.get("WRAP", "NO").upper() != "NO":
        raise LasError("wrapped LAS data is not supported")

    curves = []
    for line in sections.get("curve", []):
        item = _header_value(line)
        if item and item[0] not in {"#", "CURVE"}:
            curves.append(Curve(item[0], item[1], item[2]))
    if not curves or "ascii" not in sections:
        raise LasError("LAS curve and ASCII sections are required")

    well: dict[str, tuple[str, str]] = {}
    for line in sections.get("well", []):
        item = _header_value(line)
        if item:
            well[item[0]] = (item[1], item[2])
    null_value = None
    if "NULL" in well:
        try:
            null_value = _number(well["NULL"][1])
        except ValueError as exc:
            raise LasError("invalid NULL value") from exc
    step = None
    if "STEP" in well and well["STEP"][1]:
        try:
            step = _number(well["STEP"][1])
        except ValueError as exc:
            raise LasError("invalid STEP value") from exc

    parsed_rows: list[tuple[float | None, ...]] = []
    expected = len(curves)
    for line in sections["ascii"]:
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        values = stripped.split()
        if len(values) != expected:
            raise LasError("LAS ASCII row has an unexpected column count")
        row: list[float | None] = []
        for value in values:
            try:
                number = _number(value)
            except ValueError as exc:
                raise LasError("LAS ASCII row contains a non-numeric value") from exc
            row.append(None if null_value is not None and number == null_value else number)
        parsed_rows.append(tuple(row))
    if not parsed_rows:
        raise LasError("LAS ASCII section has no data rows")

    well_name = well.get("WELL", ("", ""))[1]
    return LasDocument(
        well_name=well_name,
        depth_unit=curves[0].unit,
        null_value=null_value,
        step=step,
        curves=tuple(curves),
        rows=tuple(parsed_rows) if include_rows else (),
    )


def _inspect(document: LasDocument) -> dict[str, Any]:
    fields = [
        {"name": curve.name, "type": "double", "nullable": True, "ordinal_position": index + 1}
        for index, curve in enumerate(document.curves)
    ]
    return {
        "table": {"name": FORMAT_ID, "kind": "well_log", "row_count": len(document.rows), "fields": fields},
        "format_info": {
            FORMAT_ID: {
                "well_name": document.well_name,
                "depth_unit": document.depth_unit,
                "null_value": document.null_value,
                "step": document.step,
                "curve_units": {curve.name: curve.unit for curve in document.curves},
            }
        },
    }


def _arrow(rows: tuple[tuple[float | None, ...], ...], curves: tuple[Curve, ...]) -> bytes:
    import pyarrow as pa
    import pyarrow.ipc as ipc

    columns = []
    for index in range(len(curves)):
        columns.append(pa.array([row[index] for row in rows], type=pa.float64()))
    table = pa.table(columns, names=[curve.name for curve in curves])
    stream = io.BytesIO()
    with ipc.new_stream(stream, table.schema) as writer:
        writer.write_table(table)
    return stream.getvalue()


def _json(payload: dict[str, Any]) -> Response:
    return Response(json.dumps(payload, ensure_ascii=False, separators=(",", ":")), content_type="application/json")


def handle(operation: str) -> Response:
    try:
        raw = request.get_data(cache=False)
        if operation == "probe":
            # Probe receives a prefix. It must never require the data section.
            text = _decode(raw)
            lowered = text.lower()
            matched = "~version" in lowered and "vers. 2.0" in lowered and "~curve" in lowered and "~ascii" in lowered
            return _json({"matched": matched})
        document = parse_las(raw, include_rows=True)
        if operation == "inspect":
            return _json(_inspect(document))
        if operation != "read":
            return Response(status=404)
        try:
            offset = int(request.args.get("offset", "0"))
            limit = request.args.get("limit")
            limit_value = None if limit is None else int(limit)
            if offset < 0 or (limit_value is not None and limit_value <= 0):
                raise ValueError
        except ValueError as exc:
            raise LasError("invalid offset or limit") from exc
        end = None if limit_value is None else offset + limit_value
        rows = document.rows[offset:end]
        return Response(_arrow(rows, document.curves), content_type="application/vnd.apache.arrow.stream")
    except (LasError, UnicodeError, ValueError):
        if operation == "probe":
            return _json({"matched": False})
        return Response(status=400)


def register_routes(app: Any, prefix: str = "/api/local-format-readers/well_log_las") -> None:
    """Register the in-process endpoint used by the GeoPython host declaration."""

    for operation in ("probe", "inspect", "read"):
        app.add_url_rule(f"{prefix}/{operation}", f"local_well_log_las_{operation}",
                         lambda operation=operation: handle(operation), methods=["POST"])
