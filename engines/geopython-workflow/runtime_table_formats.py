"""Expose the existing GeoPython table codecs through the external table protocol.

The workflow operators use a source access plan and therefore cannot be called
directly by the HTTP format host, which receives an already authorized byte
stream.  This adapter deliberately reuses their bounded native readers and
value conversion helpers against an in-memory stream.  It does not introduce a
second Feather or ORC parser.
"""

from __future__ import annotations

import base64
from datetime import date, datetime, timedelta, timezone
import hashlib
import io
import json
import math
from typing import Any

from flask import Response


MAX_INPUT_BYTES = 256 * 1024 * 1024
MAX_RESPONSE_BYTES = 16 * 1024 * 1024
MAX_BATCH_ROWS = 2000


class RuntimeTableRejected(ValueError):
    """The source or request is outside the format's supported profile."""


class _BytesSource(io.BytesIO):
    def __init__(self, payload: bytes):
        super().__init__(payload)
        self.size = len(payload)


def _source_version(payload: bytes) -> str:
    return hashlib.sha256(payload).hexdigest()


def _bounded_payload(payload: bytes) -> bytes:
    if not isinstance(payload, (bytes, bytearray)) or not 4 <= len(payload) <= MAX_INPUT_BYTES:
        raise RuntimeTableRejected("runtime table source exceeds the byte budget")
    return bytes(payload)


def _module(format_id: str):
    if format_id == "feather":
        from operators import feather_table

        return feather_table
    if format_id == "orc":
        from operators import orc_table

        return orc_table
    raise RuntimeTableRejected("unsupported runtime table format")


def _readers(format_id: str, payload: bytes, columns=None):
    module = _module(format_id)
    source = _BytesSource(_bounded_payload(payload))
    try:
        if format_id == "feather":
            reader, fields = module._reader(source)
        else:
            reader, fields = module._reader(source, columns)
    except Exception as exc:
        raise RuntimeTableRejected(str(exc)) from exc
    return module, source, reader, fields


def _inspect(format_id: str, payload: bytes) -> dict[str, Any]:
    module, source, reader, fields = _readers(format_id, payload)
    try:
        if format_id == "feather":
            total = 0
            for index in range(reader.num_record_batches):
                total += module._batch(reader, index).num_rows
            format_info = {
                "version": 2,
                "record_batches": reader.num_record_batches,
                "validation": "batch_structure",
            }
        else:
            total = len(reader)
            format_info = {
                "schema": str(reader.schema),
                "compression": reader.compression.name,
                "stripes": reader.num_of_stripes,
                "validation": "footer",
            }
    except Exception as exc:
        raise RuntimeTableRejected(str(exc)) from exc
    finally:
        source.close()
    format_info["source_version"] = _source_version(payload)
    return {"table": {"fields": fields, "row_count": total, "size_bytes": len(payload)}, "format_info": format_info}


def _feather_rows(module, reader, fields, offset: int, limit: int | None) -> list[dict[str, Any]]:
    rows: list[dict[str, Any]] = []
    for index in range(reader.num_record_batches):
        batch = module._batch(reader, index)
        if offset >= batch.num_rows:
            offset -= batch.num_rows
            continue
        take = batch.num_rows - offset if limit is None else min(limit - len(rows), batch.num_rows - offset)
        for position in range(offset, offset + take):
            rows.append({field["name"]: module._value(batch.column(column)[position], field)
                         for column, field in enumerate(fields)})
        offset = 0
        if limit is not None and len(rows) >= limit:
            break
    return rows


def _orc_rows(module, reader, fields, offset: int, limit: int | None) -> list[dict[str, Any]]:
    # Some pyorc builds cannot use row-index seeking on a byte stream whose
    # footer was decoded from an HTTP request. Sequentially consume the bounded
    # prefix instead. The source itself is already capped at 256 MiB.
    if offset:
        reader.read(min(offset, len(reader)))
    remaining = max(0, len(reader) - offset)
    if limit is not None:
        remaining = min(remaining, limit)
    rows: list[dict[str, Any]] = []
    budget = [0] if any(field["type"] in {"json", "array"} for field in fields) else None
    for raw in reader.read(remaining):
        if raw is None:
            raise RuntimeTableRejected("ORC NULL root structs are not flat table rows")
        values = raw if isinstance(raw, dict) else dict(zip((field["name"] for field in fields), raw))
        row = {field["name"]: module._value(values[field["name"]], field, budget) for field in fields}
        if len(json.dumps(row, ensure_ascii=False, allow_nan=False).encode()) > MAX_RESPONSE_BYTES:
            raise RuntimeTableRejected("ORC response exceeds byte budget")
        rows.append(row)
    return rows


def _parse_timestamp(value: str) -> datetime:
    text = str(value)
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    # Arrow IPC uses microseconds here.  Native ORC may report nanoseconds.
    if "." in text:
        head, fraction = text.split(".", 1)
        suffix = ""
        for marker in ("+", "-"):
            position = fraction.find(marker)
            if position > 0:
                suffix = fraction[position:]
                fraction = fraction[:position]
                break
        text = f"{head}.{fraction[:6].ljust(6, '0')}{suffix}"
    parsed = datetime.fromisoformat(text)
    return parsed if parsed.tzinfo is not None else parsed.replace(tzinfo=timezone.utc)


def _feather_timestamp(value: str, field: dict[str, Any]) -> datetime:
    ticks = int(value)
    unit = field.get("temporal", {}).get("unit", "us")
    scale = {"s": 1_000_000, "ms": 1_000, "us": 1, "ns": 0.001}.get(unit)
    if scale is None:
        raise RuntimeTableRejected("unsupported Feather timestamp unit")
    micros = int(ticks * scale)
    return datetime(1970, 1, 1, tzinfo=timezone.utc) + timedelta(microseconds=micros)


def _arrow_stream(fields: list[dict[str, Any]], rows: list[dict[str, Any]]) -> bytes:
    try:
        import pyarrow as pa
        import pyarrow.ipc as ipc
    except Exception as exc:
        raise RuntimeTableRejected("Arrow IPC is unavailable") from exc

    arrays = []
    arrow_fields = []
    for field in fields:
        kind = field["type"]
        values = [row.get(field["name"]) for row in rows]
        if kind == "bool":
            arrow_type = pa.bool_()
        elif kind in {"int", "bigint"}:
            arrow_type = pa.int64()
            values = [None if value is None else int(value) for value in values]
        elif kind in {"float", "double"}:
            arrow_type = pa.float64()
            values = [None if value is None else float(value) for value in values]
        elif kind == "bytes":
            arrow_type = pa.binary()
            values = [None if value is None else base64.b64decode(value, validate=True) for value in values]
        elif kind == "date":
            arrow_type = pa.date32()
            values = [None if value is None else date.fromisoformat(str(value)) for value in values]
        elif kind == "timestamp":
            arrow_type = pa.timestamp("us", tz="UTC")
            values = [None if value is None else _parse_timestamp(value) for value in values]
        else:
            arrow_type = pa.string()
            values = [None if value is None else (
                json.dumps(value, ensure_ascii=False, separators=(",", ":"))
                if kind in {"json", "array", "mixed", "unknown"} else str(value)
            ) for value in values]
        if any(isinstance(value, float) and not math.isfinite(value) for value in values if value is not None):
            raise RuntimeTableRejected("runtime table contains a non-finite value")
        arrays.append(pa.array(values, type=arrow_type))
        arrow_fields.append(pa.field(field["name"], arrow_type, nullable=bool(field.get("nullable", True))))
    table = pa.Table.from_arrays(arrays, schema=pa.schema(arrow_fields))
    output = io.BytesIO()
    with ipc.new_stream(output, table.schema) as writer:
        writer.write_table(table)
    data = output.getvalue()
    if len(data) > MAX_RESPONSE_BYTES:
        raise RuntimeTableRejected("runtime table response exceeds byte budget")
    return data


def probe(format_id: str, payload: bytes) -> bool:
    payload = bytes(payload[:8192])
    if format_id == "feather":
        return payload.startswith(b"ARROW1")
    if format_id == "orc":
        return payload.startswith(b"ORC")
    return False


def handle(format_id: str, operation: str, payload: bytes, query: dict[str, str]) -> Response:
    try:
        if operation == "probe":
            return Response(
                json.dumps({"matched": probe(format_id, payload)}, separators=(",", ":")),
                content_type="application/json",
            )
        if operation == "inspect":
            return Response(
                json.dumps(_inspect(format_id, payload), ensure_ascii=False, separators=(",", ":")),
                content_type="application/json",
            )
        if operation != "read":
            return Response(status=404)
        try:
            offset = int(query.get("offset", "0"))
            limit_value = query.get("limit")
            limit = None if limit_value in (None, "") else int(limit_value)
        except (TypeError, ValueError) as exc:
            raise RuntimeTableRejected("invalid runtime table window") from exc
        if offset < 0 or (limit is not None and limit <= 0):
            raise RuntimeTableRejected("invalid runtime table window")
        module, source, reader, fields = _readers(format_id, payload)
        try:
            rows = (_feather_rows(module, reader, fields, offset, limit) if format_id == "feather"
                    else _orc_rows(module, reader, fields, offset, limit))
        finally:
            source.close()
        return Response(_arrow_stream(fields, rows), content_type="application/vnd.apache.arrow.stream")
    except RuntimeTableRejected:
        return Response(status=400)
    except Exception:
        return Response(status=500)


SUPPORTED_RUNTIME_TABLE_FORMATS = frozenset({"feather", "orc"})
