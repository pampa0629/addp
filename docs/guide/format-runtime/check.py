"""Offline protocol check using the same WSGI app as deployment."""
import os

import pyarrow as pa

os.environ["FORMAT_ARTIFACT_DIGEST"] = "sha256:" + "a" * 64
from reader import app

client = app.test_client()
report, = client.get("/api/formats").get_json()["format_plugins"]
assert report["manifest"]["descriptor"]["identification"]["extensions"] == [".field"]
base = "/api/formats/field_sample/" + report["manifest_digest"] + "/"
sample = b"FIELD/1\n0\nNA\n1.25\n"


def post(operation, data=sample):
    return client.post(base + operation, data=data, content_type="application/octet-stream")


assert post("probe").get_json() == {"matched": True}
assert post("probe", b"wrong").get_json() == {"matched": False}
assert post("probe", b"x" * 8193).status_code == 400
assert post("inspect").get_json()["table"]["row_count"] == 3
assert post("read?offset=0&limit=0").status_code == 400
assert post("read?offset=0&offset=1").status_code == 400
for query, expected in [("offset=0", [0.0, None, 1.25]), ("offset=1&limit=1", [None]),
                        ("offset=2&limit=10", [1.25]), ("offset=4", [])]:
    response = post("read?" + query)
    assert response.mimetype == "application/vnd.apache.arrow.stream"
    table = pa.ipc.open_stream(response.data).read_all()
    assert table.schema == pa.schema([("DEPTH", pa.float64())])
    assert table.column("DEPTH").to_pylist() == expected
print("PASS: discovery, probe, inspection and four Arrow windows")
