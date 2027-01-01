"""离线模拟 ADDP 的调用顺序，不启动服务，不发送文件。"""
import hashlib
import os
from pathlib import Path

import pyarrow as pa

ROOT = Path(__file__).resolve().parent
digest = "sha256:" + hashlib.sha256((ROOT / "reader.py").read_bytes()).hexdigest()
os.environ["FORMAT_ARTIFACT_DIGEST"] = digest
from reader import app

# 样本和预期结果独立于解析器。改成自己的格式时同步替换这里的测试数据。
sample_path = ROOT / "sample.field"
sample = sample_path.read_bytes()
expected = [0.0, 0.25, None, 0.75, 1.0]
column, unit = "DEPTH", "m"
client = app.test_client()


def require(ok, message):
    if not ok:
        raise SystemExit("FAIL  " + message)


def post(operation, data=sample, status=200):
    response = client.post(base + operation, data=data, content_type="application/octet-stream")
    require(response.status_code == status, f"{operation} 预期 HTTP {status}，收到 {response.status_code}")
    return response


def read(query):
    response = post("read?" + query)
    require(response.mimetype == "application/vnd.apache.arrow.stream", "响应不是 Arrow 数据流")
    table = pa.ipc.open_stream(response.data).read_all()
    require(table.schema == pa.schema([(column, pa.float64())]), "Arrow 字段或类型不匹配")
    return table.column(column).to_pylist()


report, = client.get("/api/formats").get_json()["format_plugins"]
desc = report["manifest"]["descriptor"]
require(report["protocol"] == report["manifest"]["protocol"] == "addp.format.table/v1", "协议版本错误")
require(report["plugin_id"] == desc["id"] and report["version"] == desc["version"], "发布身份不一致")
require(report["manifest_digest"] == digest, "发布摘要不匹配")
require(desc["identification"]["extensions"] == [sample_path.suffix], "扩展名错误")
base = f"/api/formats/{desc['format']}/{digest}/"
print(f"发现  {desc['id']} v{desc['version']} → {desc['format']}")

require(post("probe", sample[:8192]).get_json() == {"matched": True}, "未识别样本")
require(post("probe", b"wrong").get_json() == {"matched": False}, "误认了无效文件头")
post("probe", b"x" * 8193, 400)
print("识别  正确样本命中，错误文件头被排除")

facts = post("inspect").get_json()
table = facts["table"]
require(table["row_count"] == len(expected), "行数错误")
require(table["fields"] == [{"name": column, "type": "double", "nullable": True, "ordinal_position": 1}],
        "字段声明错误")
require(facts["format_info"]["unit"] == unit, "单位错误")
print(f"结构  {column} · double · {unit} · {len(expected)} 行")

for offset in range(0, len(expected), 2):
    rows = read(f"offset={offset}&limit=2")
    require(rows == expected[offset:offset + 2], f"偏移 {offset} 的数据不正确")
    print(f"第 {offset // 2 + 1} 页  {rows}")
require(read("offset=0") == expected and read(f"offset={len(expected) + 1}") == [], "全量或越界读取错误")
post("inspect", b"wrong", 400)
post("read?offset=0", sample.rstrip(b"\r\n") + b"\nNaN\n", 400)
post("read?offset=0&limit=0", status=400)
post("read?offset=0&offset=1", status=400)
require(client.post(base.replace(digest, "wrong") + "probe", data=sample).status_code == 404,
        "错误的制品摘要未被拒绝")
print("PASS  发现、识别、元数据、Arrow 分页和异常输入检查通过")
print("reader.py 文件摘要", digest)
