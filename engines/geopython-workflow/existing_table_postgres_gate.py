"""Run only through make test-develop-postgres DEVELOP_POSTGRES_TEST_ARGS=--geopython-table."""
from dataclasses import replace
import os
import uuid

import geopandas as gpd
import pandas as pd
import psycopg2
from psycopg2 import sql
import pytest
from shapely.geometry import LineString, Point

from operators._postgres_existing import ExistingTable, PublicationUnknown, write_existing


def _connect():
    if os.environ.get("ADDP_TEST_VERIFIED_GEO_TABLE") != "1":
        pytest.fail("requires verified Develop PostgreSQL gate")
    return psycopg2.connect(os.environ["DEVELOP_POSTGRES_TEST_DSN"])


@pytest.fixture
def target():
    db = _connect()
    control = _connect()
    control.autocommit = True
    schema = "geo_test_" + uuid.uuid4().hex
    with control.cursor() as cur:
        cur.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
        try:
            cur.execute(sql.SQL("SET search_path TO {}, public").format(sql.Identifier(schema)))
            cur.execute("CREATE TABLE results(id bigint PRIMARY KEY, label text NOT NULL)")
            cur.execute("INSERT INTO results VALUES(1,'original')")
            cur.execute("CREATE VIEW result_names AS SELECT label FROM results")

            def plan(name="results", mode="overwrite"):
                cur.execute("""SELECT (pg_catalog.pg_control_system()).system_identifier, d.oid, n.oid, c.oid FROM pg_catalog.pg_class c
                            JOIN pg_catalog.pg_namespace n ON c.relnamespace=n.oid
                            JOIN pg_catalog.pg_database d ON d.datname=current_database()
                            WHERE c.relname=%s AND n.nspname=%s""", (name, schema))
                return ExistingTable(schema, name, *cur.fetchone(), mode)

            yield db, cur, plan
        finally:
            db.close()
            cur.execute(sql.SQL("DROP SCHEMA {} CASCADE").format(sql.Identifier(schema)))
            control.close()


def _rows(cur):
    cur.execute("SELECT id,label FROM results ORDER BY id")
    return cur.fetchall()


def _allow(_):
    return True


def test_append_and_overwrite_preserve_relation_and_dependent_view(target):
    db, cur, plan = target
    before = plan()
    frame = pd.DataFrame({"label": ["new"], "id": [2]})
    assert write_existing(db, replace(before, mode="append"), frame, _allow) == 1
    assert _rows(cur) == [(1, "original"), (2, "new")]
    assert write_existing(db, before, frame, _allow) == 1
    assert plan() == before
    cur.execute("SELECT label FROM result_names")
    assert cur.fetchall() == [("new",)]


def test_postgis_typed_geometry_and_srid(target):
    db, cur, plan = target
    cur.execute("CREATE TABLE locations(id integer PRIMARY KEY, shape geometry(Point,4326))")
    dst = plan("locations")
    frame = gpd.GeoDataFrame({"id": [1, 2], "shape": [Point(7, 9), None]}, geometry="shape", crs=4326)
    assert write_existing(db, dst, frame, _allow) == 2
    with pytest.raises(ValueError, match="srid"):
        write_existing(db, dst, frame.set_crs(3857, allow_override=True), _allow)
    with pytest.raises(psycopg2.Error):
        write_existing(db, dst, frame.set_geometry(gpd.GeoSeries([LineString([(0, 1), (2, 3)]), None], crs=4326)), _allow)
    cur.execute("SELECT ST_AsText(shape), ST_SRID(shape) FROM locations ORDER BY id")
    assert cur.fetchall() == [("POINT(7 9)", 4326), (None, None)]


@pytest.mark.parametrize("reject_at", [1, 2, 3, 4, 5])
def test_revocation_before_lock_delete_batches_and_commit(target, reject_at):
    db, cur, plan = target
    dst = plan()
    calls = []

    def current(value):
        assert value == dst
        calls.append(value)
        return len(calls) < reject_at

    with pytest.raises(PermissionError):
        write_existing(db, dst, pd.DataFrame({"id": range(513), "label": "new"}), current)
    assert len(calls) == reject_at
    assert _rows(cur) == [(1, "original")]


def test_constraint_failure_does_not_leave_partial_overwrite(target):
    db, cur, plan = target
    with pytest.raises(psycopg2.errors.UniqueViolation):
        write_existing(db, plan(), pd.DataFrame({"id": [*range(512), 0], "label": "new"}), _allow)
    assert _rows(cur) == [(1, "original")]


def test_missing_or_replaced_table_is_never_created_or_rebound(target):
    db, cur, plan = target
    before = plan()
    frame = pd.DataFrame({"id": [2], "label": ["new"]})
    cur.execute("ALTER TABLE results RENAME TO old_results")
    with pytest.raises(psycopg2.errors.UndefinedTable):
        write_existing(db, before, frame, _allow)
    cur.execute("CREATE TABLE results (LIKE old_results INCLUDING ALL)")
    with pytest.raises(ValueError, match="changed"):
        write_existing(db, before, frame, _allow)
    assert _rows(cur) == []


def test_other_writer_fails_before_touching_target(target):
    db, cur, plan = target
    dst = plan()
    other = _connect()
    try:
        with other.cursor() as holder:
            holder.execute(sql.SQL("LOCK TABLE {} IN EXCLUSIVE MODE").format(sql.Identifier(dst.schema, dst.name)))
            with pytest.raises(psycopg2.errors.LockNotAvailable):
                write_existing(db, dst, pd.DataFrame({"id": [2], "label": ["new"]}), _allow)
    finally:
        other.close()
    assert _rows(cur) == [(1, "original")]


def test_lost_commit_reply_never_replays_append(target):
    db, cur, plan = target

    class LostReply:
        def __getattr__(self, key):
            return getattr(db, key)

        def commit(self):
            db.commit()
            raise ConnectionError("reply lost")

    with pytest.raises(PublicationUnknown):
        write_existing(LostReply(), plan(mode="append"), pd.DataFrame({"id": [2], "label": ["new"]}), _allow)
    assert _rows(cur) == [(1, "original"), (2, "new")]


@pytest.mark.parametrize("frame", [
    pd.DataFrame({"id": [1], "missing": ["x"]}),
    pd.DataFrame({"id": ["42"], "label": ["x"]}),
    pd.DataFrame({"id": [1], "label": ["x"], "extra": [1]}),
])
def test_reject_field_or_value_drift_without_changing_data(target, frame):
    db, cur, plan = target
    with pytest.raises(ValueError):
        write_existing(db, plan(), frame, _allow)
    assert _rows(cur) == [(1, "original")]


def test_deferred_constraint_rejection_is_not_an_unknown_commit(target):
    db, cur, plan = target
    cur.execute("ALTER TABLE results ADD UNIQUE(label) DEFERRABLE INITIALLY DEFERRED")
    with pytest.raises(psycopg2.errors.UniqueViolation):
        write_existing(db, plan(), pd.DataFrame({"id": [2, 3], "label": "same"}), _allow)
    assert _rows(cur) == [(1, "original")]


def test_reject_foreign_key_side_effects(target):
    db, cur, plan = target
    cur.execute("CREATE TABLE child(id bigint REFERENCES results(id) ON DELETE CASCADE)")
    cur.execute("INSERT INTO child VALUES(1)")
    with pytest.raises(ValueError, match="unsafe"):
        write_existing(db, plan(), pd.DataFrame({"id": [2], "label": "replacement"}), _allow)
    assert _rows(cur) == [(1, "original")]
    cur.execute("SELECT id FROM child")
    assert cur.fetchall() == [(1,)]


@pytest.mark.parametrize("field", ["system_identifier", "database_oid", "schema_oid"])
def test_other_cluster_database_or_namespace_is_not_the_frozen_target(target, field):
    db, cur, plan = target
    dst = plan()
    changed = replace(dst, **{field: getattr(dst, field) + 1})
    with pytest.raises(ValueError, match="changed"):
        write_existing(db, changed, pd.DataFrame({"id": [2], "label": ["new"]}), _allow)
    assert _rows(cur) == [(1, "original")]


def test_unavailable_decision_before_commit_rolls_back_append(target):
    db, cur, plan = target
    decisions = iter((True, True, None))
    with pytest.raises(PermissionError, match="not_current"):
        write_existing(db, plan(mode="append"), pd.DataFrame({"id": [2], "label": ["new"]}),
                       lambda _: next(decisions))
    assert _rows(cur) == [(1, "original")]


def test_trigger_cannot_extend_the_write_to_a_second_table(target):
    db, cur, plan = target
    cur.execute("CREATE TABLE side_effect(id bigint)")
    cur.execute("""CREATE FUNCTION record_id() RETURNS trigger LANGUAGE plpgsql AS
                $$ BEGIN INSERT INTO side_effect VALUES (NEW.id); RETURN NEW; END $$""")
    cur.execute("CREATE TRIGGER log_id AFTER INSERT ON results FOR EACH ROW EXECUTE FUNCTION record_id()")
    with pytest.raises(ValueError, match="unsafe"):
        write_existing(db, plan(mode="append"), pd.DataFrame({"id": [2], "label": ["new"]}), _allow)
    assert _rows(cur) == [(1, "original")]
    cur.execute("SELECT id FROM side_effect")
    assert cur.fetchall() == []


def test_quoted_identifiers_bind_exact_table_and_columns(target):
    db, cur, plan = target
    name = 'Case% "quoted".table'
    cur.execute(sql.SQL('CREATE TABLE {} ("a%s" integer)').format(sql.Identifier(name)))
    assert write_existing(db, plan(name), pd.DataFrame({"a%s": [2]}), _allow) == 1
    cur.execute(sql.SQL('SELECT "a%s" FROM {}').format(sql.Identifier(name)))
    assert cur.fetchall() == [(2,)]
    assert _rows(cur) == [(1, "original")]
