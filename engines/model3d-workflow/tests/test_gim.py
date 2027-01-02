import base64
import struct
import subprocess

import libarchive
import pytest

from api_server import app
import gim_reader as gim

ROWS = [
    ("Cbm/project.cbm", b"SUBSYSTEM = line.cbm\n"),
    ("Cbm/line.cbm", b"ENTITYNAME=F1System\nSECTION0=group.cbm\nSECTION1=other.cbm"),
    ("Cbm/group.cbm", b"ENTITYNAME=F4System\nTOWER=t.cbm\nSUBDEVICE0=acc.cbm\nSUBDEVICE1=w.cbm"),
    ("Cbm/other.cbm", b"ENTITYNAME=F4System\nTOWER0=T.cbm\nSUBDEVICE0=W.cbm\nSUBDEVICE1=missing.cbm"),
    ("Cbm/t.cbm", b"ENTITYNAME=TOWER_DEVICE"),
    ("Cbm/acc.cbm", b"ENTITYNAME=TOWER_DEVICE"),
    ("Cbm/w.cbm", b"ENTITYNAME=WIRE"),
]


def archive(tmp_path, rows=ROWS):
    path = tmp_path / "fixture.7z"
    with libarchive.file_writer(str(path), "7zip") as writer:
        for name, body in rows:
            writer.add_file_from_memory(name, len(body), body)
    return b"GIMPKGT" + bytes(48) + path.read_bytes()


def request(data, name="gim_inspect", **overrides):
    body = {"params": {}, "binary_payload": {"content_type": "application/octet-stream",
            "encoding": "base64", "data": base64.b64encode(data).decode()}}
    body.update(overrides)
    return app.test_client().post(f"/api/operators/{name}/invoke", json=body)


def test_direct_operations_and_graph(tmp_path):
    raw = archive(tmp_path)
    assert request(raw, "gim_probe").json["result"] == {"outcome": "matched"}
    assert request(raw).json["result"] == {"outcome": "matched", "summary": {
        "envelope": "GIMPKGT", "project_kind": "line", "file_count": 7,
        "expanded_bytes": sum(len(data) for _, data in ROWS), "cbm_count": 7,
        "node_count": 7, "edge_count": 8, "missing_child_count": 1, "tower_count": 1, "wire_count": 1,
    }}


def test_envelope_boundaries(tmp_path):
    raw = archive(tmp_path)
    for bad in (raw[55:], b"PK" + raw[2:], raw[:74], raw[:-1], raw + b"junk",
                raw[:7] + gim.MAGIC + raw[7:], raw[:63] + bytes([raw[63] ^ 1]) + raw[64:],
                raw[:-1] + bytes([raw[-1] ^ 1])):
        with pytest.raises(gim.InvalidPackage):
            gim.inspect(bad)
    assert request(raw[:-1], "gim_probe").json["result"] == {"outcome": "not_matched"}
    assert request(raw[:61] + b"\x02" + raw[62:]).json["result"] == {"outcome": "unsupported"}


@pytest.mark.parametrize("rows", [
    ROWS[:1], ROWS[1:], ROWS + [("Cbm/../bad", b"x")], ROWS + [("cbm/LINE.cbm", b"x")],
    ROWS + [("/outside", b"x")], ROWS + [("nested", gim.MAGIC)],
    [("Cbm/project.cbm", b"SUBSYSTEM=../line.cbm")] + ROWS[1:],
    [("Cbm/project.cbm", b"SUBSYSTEM=line.cbm\nSUBSYSTEM=second.cbm")] + ROWS[1:],
    ROWS[:1] + [("Cbm/line.cbm", b"ENTITYNAME=unknown")],
])
def test_reject_ambiguous_or_unsupported(tmp_path, rows):
    with pytest.raises((gim.InvalidPackage, gim.Unsupported)):
        gim.inspect(archive(tmp_path, rows))


def test_resource_limits(tmp_path, monkeypatch):
    assert request(archive(tmp_path, ROWS + [("Mod/large", b"x" * 120000)])).json["result"] == {
        "outcome": "limit_exceeded"}
    raw = archive(tmp_path)
    with monkeypatch.context() as m:
        m.setattr(gim, "MAX_FILES", 2)
        with pytest.raises(gim.Limit):
            gim.inspect(raw)
    monkeypatch.setattr(gim, "MAX_EXPANDED", 12)
    with pytest.raises(gim.Limit):
        gim.inspect(raw)


def test_reject_other_inputs_and_missing_dependency(monkeypatch):
    for overrides in ({"params": {"path": "local"}}, {"params": {"access_plan": {}}},
                      {"binary_payload": None}, {"binary_payload": {"content_type": "application/octet-stream",
                                                                   "encoding": "base64", "data": "$"}}):
        assert request(b"test", **overrides).status_code == 400
    with monkeypatch.context() as m:
        m.setattr(gim, "MAX_REQUEST", 10)
        assert request(b"test").status_code == 413
    monkeypatch.setattr(gim, "available", lambda: False)
    ops = app.test_client().get("/api/operators").json["operators"]
    assert len(ops) == 27 and not any(op["name"] in gim.OPERATORS for op in ops)
    assert request(b"test").status_code == 404


def test_timeout_and_isolation(monkeypatch):
    def hang(command, **options):
        assert "-I" in command and set(options["env"]) == {"LC_ALL"}
        assert options["input"] == b"private"
        raise subprocess.TimeoutExpired(command, 10)
    monkeypatch.setattr(subprocess, "run", hang)
    response = request(b"private")
    assert response.status_code == 504 and b"private" not in response.data


def test_inventory_only_returns_allowlisted_fields(tmp_path):
    rows = ROWS.copy()
    rows[4] = ("Cbm/t.cbm", b"ENTITYNAME=TOWER_DEVICE\nBASEFAMILY=t.fam")
    rows[6] = ("Cbm/w.cbm", b"ENTITYNAME=WIRE\nBASEFAMILY=w.fam")
    rows.extend([("Cbm/t.fam", b"TOWERNUMBER = number = N27\nTOWERHEIGHT=45\nOWNER=private"),
                 ("Cbm/w.fam", b"PHASE = phase = B\nBUNDLENUMBER=2\nSTART=private")])
    raw = archive(tmp_path, rows)
    response = request(raw, "gim_inventory")
    assert response.status_code == 200 and b"private" not in response.data
    result = response.json["result"]["inventory"]
    assert [(r["kind"], r["values"]) for r in result] == [("tower", ["N27", "", "45"]), ("wire", ["B", "2", ""])]
    assert len(set(r["id"] for r in result)) == 2
    assert b"N27" not in request(raw).data
    history = app.test_client().get("/api/executions/" + response.json["execution_id"])
    assert history.status_code == 200 and b"N27" not in history.data


def line_rows():
    unit = "1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1"
    link = f"SOLIDMODELS.NUM=1\nTRANSFORMMATRIX0={unit}\nSOLIDMODEL0="
    return [
        ("Cbm/project.cbm", b"SUBSYSTEM=line.cbm"),
        ("Cbm/line.cbm", b"ENTITYNAME=F1System\nSECTION0=section.cbm"),
        ("Cbm/section.cbm", b"ENTITYNAME=F2System\nSTRAINSECTION0=a.cbm\nSTRAINSECTION1=b.cbm"),
        ("Cbm/a.cbm", b"ENTITYNAME=F3System\nGROUP0=g.cbm\nGROUP1=h.cbm"),
        ("Cbm/b.cbm", b"ENTITYNAME=F3System\nGROUP0=g.cbm"),
        ("Cbm/g.cbm", b"ENTITYNAME=F4System\nGROUPTYPE=TOWER\nBLHA=1,2,3,4\nTOWER=t.cbm\n"
                      b"STRING0.STRING=s.cbm\nMODLEG=0,0,0,0"),
        ("Cbm/s.cbm", b"ENTITYNAME=TOWER_DEVICE"),
        ("Cbm/t.cbm", f"ENTITYNAME=TOWER_DEVICE\nBASEFAMILY=t.fam\nOBJECTMODELPOINTER=t.dev\nTRANSFORMMATRIX={unit}".encode()),
        ("Cbm/t.fam", b"TOWERNUMBER=T01\nNOMINALHEIGHT=12"),
        ("Dev/t.dev", ("DEVICETYPE=TOWER\n" + link + "t.phm").encode()),
        ("Phm/t.phm", (link + "t.mod").encode()),
        ("Mod/t.mod", b"HNum,1\nH,12000,Body1,Leg1\nBody1\nP,1,0,0,16000\nP,2,0,0,4000\n"
                      b"Leg1\nP,3,0,0,4000\nP,4,500,0,1000\nSubLeg1\nHSubLeg1,0\n"
                      b"P,5,500,0,1000\nP,6,700,0,0\nR,1,2\nR,3,4\nR,5,6"),
        ("Cbm/h.cbm", b"ENTITYNAME=F4System\nGROUPTYPE=WIRE\nWIRETYPE=CONDUCTOR\nISJUMPER=1\n"
                      b"SUBDEVICE0=w.cbm\nBACKSTRING=s.cbm\nFRONTSTRING=s.cbm"),
        ("Cbm/w.cbm", b"ENTITYNAME=WIRE\nBASEFAMILY=w.fam\nPOINT0.BLHA=1,2,3,4\nPOINT1.BLHA=1,2,3,4"),
        ("Cbm/w.fam", "起始杆塔=T01\n终止杆塔=T02\nOWNER=private".encode()),
    ]


def test_project_paths_evidence_and_parts(tmp_path):
    raw = archive(tmp_path, line_rows())
    response = request(raw, "gim_inventory")
    assert response.status_code == 200
    assert all(field not in response.data for field in (b"private", b"BLHA", b".cbm", b".dev"))
    result = response.json["result"]
    tower, wire = [r["id"] for r in result["inventory"]]
    detail = result["details"][tower]
    assert detail["paths"] == [[0, 0], [0, 1]]
    assert detail["strings"] == 1
    assert detail["parts"]["body"] == [0, 0, 16000, 0, 0, 4000]
    assert result["details"][wire] == {"paths": [[0, 0]], "type": "jumper", "ends": [tower, tower],
                                        "declared": ["T01", "T02"]}
    assert "details" not in gim.inspect(raw)


@pytest.mark.parametrize("before,after", [
    (b"POINT0.BLHA=1", b"POINT0.BLHA=9"),
    (b"BACKSTRING=s", b"BACKSTRING=absent"),
    (b"TOWER=t.cbm", b"TOWER=t.cbm\nTOWER1=s.cbm"),
])
def test_ambiguous_or_incomplete_links_are_not_guessed(tmp_path, before, after):
    result = gim.inspect(archive(tmp_path, [(p, v.replace(before, after)) for p, v in line_rows()]), True)
    assert all("ends" not in d for d in result["details"].values())


@pytest.mark.parametrize("before,after", [
    (b"R,1,2", b"R,1,9"), (b"NOMINALHEIGHT=12", b"NOMINALHEIGHT=14"),
    (b"TOWER\nSOLIDMODELS.NUM=1", b"TOWER\nSOLIDMODELS.NUM=2"),
    (b"0,0,16000", b"0,0,nan"), (b"t.mod", b"../t.mod"),
])
def test_incomplete_templates_keep_inventory_without_guessing_geometry(tmp_path, before, after):
    result = gim.inspect(archive(tmp_path, [(p, v.replace(before, after)) for p, v in line_rows()]), True)
    assert len(result["inventory"]) == 2
    assert all("parts" not in d for d in result["details"].values())


def test_local_layout_is_content_only_and_independent_of_template(tmp_path):
    rows = line_rows()
    rows[4] = (rows[4][0], rows[4][1] + b"\nGROUP1=x.cbm")
    rows.extend([("Cbm/x.cbm", b"ENTITYNAME=F4System\nGROUPTYPE=TOWER\nBLHA=1.001,1.999,6,4\nTOWER=z.cbm"),
                 ("Cbm/z.cbm", b"ENTITYNAME=TOWER_DEVICE")])
    raw = archive(tmp_path, rows)
    response = request(raw, "gim_inventory")
    assert response.status_code == 200
    details = response.json["result"]["details"]
    assert details[gim._object_id("cbm/t.cbm")]["offset_dm"] == [0, 0, 0]
    assert details[gim._object_id("cbm/z.cbm")]["offset_dm"] == [-1112, 1112, 30]
    assert b"offset_dm" not in request(raw).data
    assert all(key not in response.data for key in [b"BLHA", b"1.001", b"1.999", b".cbm"])
    history = app.test_client().get("/api/executions/" + response.json["execution_id"])
    assert history.status_code == 200 and b"offset_dm" not in history.data


def test_layout_does_not_guess_overlaps_or_distant_positions():
    origin = (0, 179.999, 10, 0)
    assert gim._local_offsets({"a": origin, "b": (0, -179.999, 11, 0)})["b"] == (2224, 0, 10)
    for other in [(0, 179.999, 10, 1), (4, 179.999, 10, 0), (0, 90, 10, 0)]:
        assert not gim._local_offsets({"a": origin, "b": other})


def attachment_rows():
    rows = dict(line_rows())
    rows["Cbm/g.cbm"] += b"\nSTRING0.GPOINT=arm1"
    rows["Mod/t.mod"] += b"\nG,C,arm1,1000,0,15000"
    prefix = b"1,0,0,0,0,1,0,0,0,0,1,0,"
    rows["Cbm/s.cbm"] += b"\nTRANSFORMMATRIX=" + prefix + b"1,0,15,1"
    rows["Cbm/w.cbm"] += b"\nSPLIT=2\nKVALUE=0.0017"
    for i in range(2):
        for j in range(2):
            rows["Cbm/w.cbm"] += f"\nPOINT{i}.MATRIX{j}=".encode() + prefix + f"{1+j/4},{i},13,1".encode()
    return rows


def test_wire_matrix_pairing_and_template_evidence(tmp_path):
    rows = attachment_rows()
    rows["Mod/t.mod"] = rows["Mod/t.mod"].replace(b"arm1,1000", b"arm1,-1000")
    raw = archive(tmp_path, list(rows.items()))
    response = request(raw, "gim_inventory")
    detail = response.json["result"]["details"][gim._object_id("cbm/w.cbm")]
    assert detail["k_value"] == "0.0017"
    assert detail["attachments"][0] == {
        "anchor_mm": [1000, 0, 15000], "template_mm": [-1000, 0, 15000], "name": "arm1",
        "tips_mm": [[1000, 0, 13000], [1250, 0, 13000]],
    }
    assert detail["attachments"][1]["tips_mm"][1] == [1250, 1000, 13000]
    assert b"attachments" not in request(raw).data
    history = app.test_client().get("/api/executions/" + response.json["execution_id"])
    assert history.status_code == 200 and b"arm1" not in history.data


@pytest.mark.parametrize("before,after", [
    (b"POINT1.MATRIX1=", b"POINT1.MATRIX2="),
    (b"1.25,1,13,1", b"nan,1,13,1"),
    (b"1.25,1,13,1", b"501,1,13,1"),
    (b"1.25,1,13,1", b"1.0,1,13,1"),
    (b"1.25,1,13,1", b"1.25,1,13,0"),
    (b"TRANSFORMMATRIX=1,", b"TRANSFORMMATRIX=2,"),
    (b"STRING0.GPOINT=arm1", b"STRING0.GPOINT=../private"),
    (b"SPLIT=2", b"SPLIT=1"),
    (b"STRING0.STRING=s.cbm", b"STRING0.STRING=s.cbm\nSTRING1.STRING=s.cbm"),
])
def test_bad_mount_keeps_tower_link_without_partial_wire(tmp_path, before, after):
    contents = [(p, v.replace(before, after)) for p, v in attachment_rows().items()]
    result = gim.inspect(archive(tmp_path, contents), True)
    detail = result["details"][gim._object_id("cbm/w.cbm")]
    assert len(detail["ends"]) == 2 and "attachments" not in detail


def test_tower_and_template_share_selected_foot_plane(tmp_path):
    rows = attachment_rows()
    rows["Mod/t.mod"] = rows["Mod/t.mod"].replace(b"700,0,0", b"700,0,1000")
    details = gim.inspect(archive(tmp_path, list(rows.items())), True)["details"]
    assert details[gim._object_id("cbm/t.cbm")]["parts"]["feet"][-1] == 0
    assert details[gim._object_id("cbm/w.cbm")]["attachments"][0]["template_mm"][2] == 14000


def string_rows():
    rows = attachment_rows()
    rows["Cbm/s.cbm"] += b"\nOBJECTMODELPOINTER=string.dev"
    rows["Mod/t.mod"] = rows["Mod/t.mod"].replace(b"arm1,1000", b"arm1,-1000")
    rows["Mod/t.mod"] += b"\nG,C,arm3,1000,0,15000\nG,C,arm2,1000,0,15000\nG,C,arm4,1000,1,15000"
    link = b"SOLIDMODELS.NUM=1\nTRANSFORMMATRIX0=1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1\nSOLIDMODEL0="
    rows["Dev/string.dev"] = (b"DEVICETYPE=STRING\nSOLIDMODELS.NUM=2\nSOLIDMODEL0=a.dev\nSOLIDMODEL1=b.dev"
                              b"\nTRANSFORMMATRIX0=0,1,0,0,-1,0,0,0,0,0,1,0,0.1,0,-1,1"
                              b"\nTRANSFORMMATRIX1=1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1")
    rows["Dev/a.dev"] = b"DEVICETYPE=INSULATOR\n" + link + b"x.phm"
    rows["Dev/b.dev"] = b"DEVICETYPE=FITTINGS\n" + link + b"x.phm"
    rows["Phm/x.phm"] = link + b"private.stl"
    rows["Mod/private.stl"] = struct.pack("<80sI12fH", b"secret", 1, 0, 0, 1, 0, 0, 0, 20, 0, 0, 0, 20, 0, 7)
    return rows


def test_string_assembly_is_shared_and_content_only(tmp_path):
    raw = archive(tmp_path, list(string_rows().items()))
    response = request(raw, "gim_inventory")
    result = response.json["result"]
    ends = result["details"][gim._object_id("cbm/w.cbm")]["attachments"]
    assert ends[0]["name"] == "arm1" and ends[0]["coincident"] == ["arm2", "arm3"]
    assert ends[0]["anchor_mm"] != ends[0]["template_mm"]
    assert ends[0]["basis"] == [1, 0, 0, 0, 1, 0, 0, 0, 1]
    library = result["gim_strings"]
    assert len(library["assemblies"]) == len(library["meshes"]) == 1
    assert ends[0]["assembly"] == ends[1]["assembly"]
    a, b = library["assemblies"][ends[0]["assembly"]]
    assert a["kind"] == "insulator" and b["kind"] == "fittings" and a["mesh"] == b["mesh"]
    assert a["pose"] == [0, 1, 0, -1, 0, 0, 0, 0, 1, 100, 0, -1000]
    mesh = library["meshes"][a["mesh"]]
    assert base64.b64decode(mesh["xyz"]) == struct.pack("<9f", 0, 0, 0, 20, 0, 0, 0, 20, 0)
    assert base64.b64decode(mesh["indices"]) == struct.pack("<3H", 0, 1, 2)
    assert b"secret" not in response.data and b"private.stl" not in response.data
    history = app.test_client().get("/api/executions/" + response.json["execution_id"])
    assert history.status_code == 200
    for body in (request(raw).data, history.data):
        assert b"gim_strings" not in body and mesh["xyz"].encode() not in body


@pytest.mark.parametrize("file,mutate", [
    ("Dev/string.dev", lambda v: v + b"\nSOLIDMODEL1=b.dev"),
    ("Dev/string.dev", lambda v: v.replace(b"NUM=2", b"NUM=129")),
    ("Dev/string.dev", lambda v: v.replace(b"0.1,0,-1", b"nan,0,-1")),
    ("Dev/b.dev", lambda v: v.replace(b"x.phm", b"missing.phm")),
    ("Dev/b.dev", lambda v: v.replace(b"FITTINGS", b"STRING")),
    ("Phm/x.phm", lambda v: v.replace(b"private.stl", b"../private.stl")),
    ("Phm/x.phm", lambda v: v.replace(b"0,0,0,1\nSOLID", b"0,0,1,1\nSOLID")),
    ("Mod/private.stl", lambda v: v[:-1]),
    ("Mod/private.stl", lambda v: v[:96] + struct.pack("<f", float("inf")) + v[100:]),
    ("Mod/private.stl", lambda v: v[:80] + struct.pack("<I", 65537) + v[84:]),
])
def test_invalid_component_omits_entire_assembly_but_keeps_links(tmp_path, file, mutate):
    rows = string_rows()
    rows[file] = mutate(rows[file])
    result = gim.inspect(archive(tmp_path, list(rows.items())), True)
    assert "gim_strings" not in result
    ends = result["details"][gim._object_id("cbm/w.cbm")]["attachments"]
    assert len(ends) == 2 and all("assembly" not in e and "basis" not in e for e in ends)
