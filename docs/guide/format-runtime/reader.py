"""Standalone WSGI example. Requires Flask and PyArrow, no ADDP package."""
import math
import os
import re

import pyarrow as pa
from flask import Flask, Response, abort, jsonify, request

app = Flask(__name__)
app.config["MAX_CONTENT_LENGTH"] = 1024 * 1024
DIGEST = os.environ["FORMAT_ARTIFACT_DIGEST"]
if not re.fullmatch(r"sha256:[0-9a-f]{64}", DIGEST):
    raise ValueError("Provide the digest of the deployed artifact")

PROTOCOL = "addp.format.table/v1"
DESCRIPTOR = {
    "id": "field.sample", "version": "1", "format": "field_sample",
    "data_type": "table", "layouts": ["single"],
    "identification": {"extensions": [".field"]},
}
MAGIC = b"FIELD/1\n"


@app.get("/api/formats")
def inventory():
    return jsonify(format_plugins=[{
        "plugin_id": DESCRIPTOR["id"], "version": DESCRIPTOR["version"],
        "manifest_digest": DIGEST, "protocol": PROTOCOL,
        "manifest": {"protocol": PROTOCOL, "descriptor": DESCRIPTOR},
    }])


@app.post("/api/formats/field_sample/<digest>/<operation>")
def parse(digest, operation):
    if digest != DIGEST or operation not in {"probe", "inspect", "read"}:
        abort(404)
    if request.mimetype != "application/octet-stream":
        abort(415)
    if operation == "probe":
        prefix = request.stream.read(8193)
        if len(prefix) > 8192:
            abort(400)
        return jsonify(matched=prefix.startswith(MAGIC))
    body = request.get_data()
    if not body.startswith(MAGIC):
        abort(400)
    try:
        values = [None if line == b"NA" else float(line)
                  for line in body[len(MAGIC):].splitlines()]
        if any(value is not None and not math.isfinite(value) for value in values):
            abort(400)
    except ValueError:
        abort(400)
    if operation == "inspect":
        return jsonify(table={"name": "field_sample", "row_count": len(values), "fields": [
            {"name": "DEPTH", "type": "double", "nullable": True, "ordinal_position": 1}
        ]}, format_info={"field_sample": {"unit": "m"}})
    if set(request.args) - {"offset", "limit"} or "offset" not in request.args:
        abort(400)
    for key in request.args:
        if len(request.args.getlist(key)) != 1 or not re.fullmatch("[0-9]{1,19}", request.args[key]):
            abort(400)
    offset = int(request.args["offset"])
    limit = int(request.args["limit"]) if "limit" in request.args else None
    if limit == 0:
        abort(400)
    window = values[offset:][:limit]
    table = pa.table({"DEPTH": pa.array(window, type=pa.float64())})
    sink = pa.BufferOutputStream()
    with pa.ipc.new_stream(sink, table.schema) as stream:
        stream.write_table(table, max_chunksize=1024)
    return Response(sink.getvalue().to_pybytes(), content_type="application/vnd.apache.arrow.stream")
