import io

import pyarrow.ipc as ipc
from flask import Flask

from well_log_las import handle, parse_las, register_routes


LAS = b"""~Version
 VERS. 2.0 : CWLS LOG ASCII STANDARD - VERSION 2.0
 WRAP. NO : ONE LINE PER DEPTH STEP
~Well
 STRT.M 1000 : START DEPTH
 STOP.M 1002 : STOP DEPTH
 STEP.M 1 : STEP
 NULL. -999.25 : NULL VALUE
 WELL. Demo-1 : WELL NAME
~Curve
 DEPT.M : Depth
 GR.API : Gamma Ray
 RHOB.G/C3 : Bulk Density
~Ascii
 1000 50 -999.25
 1001 51 2.45
 1002 52 2.50
"""


def test_parse_las_preserves_well_facts_and_nulls():
    document = parse_las(LAS, include_rows=True)
    assert document.well_name == "Demo-1"
    assert document.depth_unit == "M"
    assert document.step == 1
    assert document.rows[0] == (1000.0, 50.0, None)


def test_protocol_routes_probe_inspect_and_windowed_read():
    app = Flask("well-log-las-test")
    register_routes(app, "/reader")
    client = app.test_client()

    response = client.post("/reader/probe", data=LAS, content_type="application/octet-stream")
    assert response.status_code == 200
    assert response.get_json() == {"matched": True}

    response = client.post("/reader/inspect", data=LAS, content_type="application/octet-stream")
    assert response.status_code == 200
    payload = response.get_json()
    assert payload["table"]["row_count"] == 3
    assert [field["name"] for field in payload["table"]["fields"]] == ["DEPT", "GR", "RHOB"]
    assert payload["format_info"]["well_log_las"]["curve_units"] == {"DEPT": "M", "GR": "API", "RHOB": "G/C3"}

    response = client.post("/reader/read?offset=1&limit=2", data=LAS, content_type="application/octet-stream")
    assert response.status_code == 200
    reader = ipc.open_stream(io.BytesIO(response.data))
    table = reader.read_all()
    assert table.column_names == ["DEPT", "GR", "RHOB"]
    assert table.to_pylist() == [
        {"DEPT": 1001.0, "GR": 51.0, "RHOB": 2.45},
        {"DEPT": 1002.0, "GR": 52.0, "RHOB": 2.5},
    ]


def test_probe_rejects_binary_las_signature():
    app = Flask("well-log-las-test")
    register_routes(app, "/reader")
    response = app.test_client().post(
        "/reader/probe", data=b"LASF" + b"\0" * 400, content_type="application/octet-stream"
    )
    assert response.get_json() == {"matched": False}


def test_inspect_rejects_unsupported_profile():
    app = Flask("well-log-las-test")
    register_routes(app, "/reader")
    response = app.test_client().post(
        "/reader/inspect", data=b"not a LAS file", content_type="application/octet-stream"
    )
    assert response.status_code == 400


def test_invalid_window_returns_bad_request():
    app = Flask("well-log-las-test")
    register_routes(app, "/reader")
    response = app.test_client().post(
        "/reader/read?offset=-1", data=LAS, content_type="application/octet-stream"
    )
    assert response.status_code == 400
