"""单文件、单列、只读的 ADDP 格式插件示例。"""
import math
import os
import re

import pyarrow as pa
from flask import Flask, Response, abort, jsonify, request

# 1. 格式声明。新格式使用自己的插件 ID、格式 ID 和扩展名。
PLUGIN_ID = "field.sample"
VERSION = "2"
FORMAT_ID = "field_sample"
EXTENSION = ".field"
HEADER = b"FIELD/1"
COLUMN = "DEPTH"
UNIT = "m"


# 2. 内容识别。扩展名只提供候选，文件头必须完整匹配。
def matches(prefix):
    return prefix.startswith((HEADER + b"\n", HEADER + b"\r\n"))


# 3. 解析原始数据。检查元数据和分页读取共用同一套规则。
def decode(body):
    if not matches(body):
        raise ValueError("文件头不匹配")
    values = []
    for line in body.splitlines()[1:]:
        if line == b"NA":
            values.append(None)
        else:
            value = float(line)
            if not math.isfinite(value):
                raise ValueError("数值必须有限")
            values.append(value)
    return values


# 以下是 addp.format.table/v1 的 HTTP 与 Arrow 适配。
PROTOCOL = "addp.format.table/v1"
if __name__ == "__main__":
    # 本地演示以 reader.py 本身为制品。部署时由发布方提供实际制品摘要。
    import hashlib
    from pathlib import Path
    DIGEST = "sha256:" + hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
else:
    DIGEST = os.environ["FORMAT_ARTIFACT_DIGEST"]
if not re.fullmatch(r"sha256:[0-9a-f]{64}", DIGEST):
    raise ValueError("FORMAT_ARTIFACT_DIGEST 应为 sha256: 加 64 位小写十六进制摘要")

app = Flask(__name__)
app.config["MAX_CONTENT_LENGTH"] = 1024 * 1024


@app.get("/api/formats")
def inventory():
    descriptor = {
        "id": PLUGIN_ID, "version": VERSION, "format": FORMAT_ID,
        "data_type": "table", "layouts": ["single"],
        "identification": {"extensions": [EXTENSION]},
    }
    return jsonify(format_plugins=[{
        "plugin_id": PLUGIN_ID, "version": VERSION,
        "manifest_digest": DIGEST, "protocol": PROTOCOL,
        "manifest": {"protocol": PROTOCOL, "descriptor": descriptor},
    }])


@app.post(f"/api/formats/{FORMAT_ID}/<digest>/<operation>")
def parse(digest, operation):
    if digest != DIGEST or operation not in {"probe", "inspect", "read"}:
        abort(404)
    if request.mimetype != "application/octet-stream":
        abort(415)
    if operation == "probe":
        prefix = request.stream.read(8193)
        if len(prefix) > 8192:
            abort(400)
        return jsonify(matched=matches(prefix))

    try:
        values = decode(request.get_data())
    except ValueError:
        abort(400)
    if operation == "inspect":
        field = {"name": COLUMN, "type": "double", "nullable": True, "ordinal_position": 1}
        return jsonify(table={"name": FORMAT_ID, "row_count": len(values), "fields": [field]},
                       format_info={"unit": UNIT})

    if set(request.args) - {"offset", "limit"} or "offset" not in request.args:
        abort(400)
    for key in request.args:
        if len(request.args.getlist(key)) != 1 or not re.fullmatch("[0-9]{1,19}", request.args[key]):
            abort(400)
    offset = int(request.args["offset"])
    limit = int(request.args["limit"]) if "limit" in request.args else None
    if limit == 0:
        abort(400)
    stop = offset + limit if limit is not None else None
    window = values[offset:stop]
    table = pa.table({COLUMN: pa.array(window, type=pa.float64())})
    sink = pa.BufferOutputStream()
    with pa.ipc.new_stream(sink, table.schema) as stream:
        stream.write_table(table, max_chunksize=1024)
    return Response(sink.getvalue().to_pybytes(), content_type="application/vnd.apache.arrow.stream")


if __name__ == "__main__":
    from waitress import create_server

    server = create_server(app, host="127.0.0.1", port=0)
    print(f"本地清单 http://127.0.0.1:{server.effective_port}/api/formats", flush=True)
    print("按 Ctrl+C 退出", flush=True)
    server.run()
