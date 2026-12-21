"""Private PostgreSQL transaction for one already authorized, existing table.

No operator registration or connection lookup here. The owning execution must
supply a dedicated idle connection and a live decision for the frozen target.
"""
from dataclasses import dataclass
from datetime import date, datetime
from decimal import Decimal
from itertools import islice
from typing import Callable

import geopandas as gpd
import numpy as np
import pandas as pd
import shapely
from psycopg2 import IntegrityError, extensions, sql
from psycopg2.extras import execute_values


@dataclass(frozen=True)
class ExistingTable:
    schema: str
    name: str
    system_identifier: int
    database_oid: int
    schema_oid: int
    table_oid: int
    mode: str


class PublicationUnknown(RuntimeError):
    """No evidence of either commit or rollback. Never replay this operation."""


def _check(plan, current):
    if current(plan) is not True:
        raise PermissionError("table_write_not_current")


def _validate_plan(plan):
    if not isinstance(plan, ExistingTable) or plan.mode not in ("append", "overwrite"):
        raise ValueError("existing_table_mode")
    if type(plan.system_identifier) is not int or not plan.system_identifier:
        raise ValueError("existing_table_identity")
    if any(type(oid) is not int or oid <= 0 for oid in (plan.database_oid, plan.schema_oid, plan.table_oid)):
        raise ValueError("existing_table_identity")
    for name in (plan.schema, plan.name):
        if not isinstance(name, str) or not name or name.strip() != name or "\0" in name or len(name.encode()) > 63:
            raise ValueError("existing_table_name")
    if plan.schema.lower().startswith("pg_") or plan.schema.lower() in ("information_schema", "addp_transfer", "addp_transfer_cdc_stage"):
        raise ValueError("existing_table_schema")


def _locked_columns(cursor, plan, table):
    # Never follow a search path, a view, an inheritance tree or a replacement.
    cursor.execute("SET LOCAL search_path TO pg_catalog")
    cursor.execute(sql.SQL("LOCK TABLE ONLY {} IN EXCLUSIVE MODE NOWAIT").format(table))
    cursor.execute("""
        SELECT (pg_catalog.pg_control_system()).system_identifier, d.oid, n.oid, c.oid
          FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
          JOIN pg_database d ON d.datname=current_database()
         WHERE n.nspname=%s AND c.relname=%s AND c.relkind='r' AND c.relpersistence='p'
           AND NOT c.relispartition AND NOT c.relrowsecurity
           AND NOT EXISTS (SELECT FROM pg_inherits WHERE inhparent=c.oid OR inhrelid=c.oid)
           AND NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid=c.oid AND NOT tgisinternal AND tgenabled<>'D')
           AND NOT EXISTS (SELECT FROM pg_rewrite WHERE ev_class=c.oid)
           AND NOT EXISTS (SELECT FROM pg_constraint WHERE contype='f' AND (conrelid=c.oid OR confrelid=c.oid))
           AND NOT EXISTS (SELECT FROM pg_index WHERE indrelid=c.oid AND (indexprs IS NOT NULL OR indpred IS NOT NULL))
           AND NOT EXISTS (SELECT FROM pg_constraint k JOIN pg_depend dep ON dep.objid=k.oid
                            WHERE k.conrelid=c.oid AND k.contype='c' AND dep.classid='pg_constraint'::regclass
                              AND dep.refclassid='pg_proc'::regclass)
    """, (plan.schema, plan.name))
    if cursor.fetchone() != (plan.system_identifier, plan.database_oid, plan.schema_oid, plan.table_oid):
        raise ValueError("existing_table_changed_or_unsafe")
    cursor.execute("""
        SELECT a.attname, t.typname, ns.nspname, a.attidentity, a.attgenerated,
               ext.extname, a.atttypmod
          FROM pg_attribute a JOIN pg_type t ON a.atttypid=t.oid
          JOIN pg_namespace ns ON ns.oid=t.typnamespace
          LEFT JOIN pg_depend dep ON dep.classid='pg_type'::regclass AND dep.objid=t.oid
              AND dep.refclassid='pg_extension'::regclass AND dep.deptype='e'
          LEFT JOIN pg_extension ext ON ext.oid=dep.refobjid AND ext.extname='postgis'
         WHERE a.attrelid=%s AND a.attnum>0 AND NOT a.attisdropped
         ORDER BY a.attnum
    """, (plan.table_oid,))
    return cursor.fetchall()


def _prepare_frame(cursor, frame, columns):
    names = [c[0] for c in columns]
    if not names or not frame.columns.is_unique or set(frame.columns) != set(names):
        raise ValueError("existing_table_fields")
    geometry = None
    for name, kind, namespace, identity, generated, extension, modifier in columns:
        if identity or generated:
            raise ValueError("existing_table_generated")
        if namespace == "pg_catalog" and kind in _TYPES:
            continue
        if kind != "geometry" or extension != "postgis" or geometry is not None or modifier < 0:
            raise ValueError("existing_table_type")
        if not isinstance(frame, gpd.GeoDataFrame) or frame.geometry.name != name or frame.crs is None:
            raise ValueError("existing_table_geometry")
        cursor.execute(sql.SQL("SELECT {}.postgis_typmod_srid(%s)").format(sql.Identifier(namespace)), (modifier,))
        srid = cursor.fetchone()[0]
        if srid <= 0 or frame.crs.to_epsg() != srid:
            raise ValueError("existing_table_srid")
        geometry = name
    return names, geometry


_TYPES = {
    "int2": (int,), "int4": (int,), "int8": (int,),
    "float4": (float, int), "float8": (float, int), "numeric": (Decimal, int),
    "text": (str,), "varchar": (str,), "bool": (bool,), "bytea": (bytes,),
    "date": (date,), "timestamp": (datetime,), "timestamptz": (datetime,),
}


def _value(value, kind):
    if value is None or value is pd.NA or value is pd.NaT:
        return None
    if isinstance(value, np.generic):
        value = value.item()
    if isinstance(value, float) and np.isnan(value):
        return None
    if isinstance(value, pd.Timestamp):
        if value.nanosecond:
            raise ValueError("existing_table_timestamp_precision")
        value = value.to_pydatetime()
    if type(value) not in _TYPES[kind]:
        raise ValueError("existing_table_value_type")
    if isinstance(value, datetime) and (value.utcoffset() is not None) != (kind == "timestamptz"):
        raise ValueError("existing_table_timezone")
    return value


def write_existing(connection, plan: ExistingTable, frame: pd.DataFrame,
                   current: Callable[[ExistingTable], bool]) -> int:
    """Return the inserted count only after a confirmed commit."""
    _validate_plan(plan)
    if connection.autocommit or connection.get_transaction_status() != extensions.TRANSACTION_STATUS_IDLE:
        raise ValueError("existing_table_requires_idle_connection")
    _check(plan, current)
    table = sql.Identifier(plan.schema, plan.name)
    try:
        with connection.cursor() as cursor:
            columns = _locked_columns(cursor, plan, table)
            names, geometry = _prepare_frame(cursor, frame, columns)
            srid = frame.crs.to_epsg() if geometry is not None else None
            if plan.mode == "overwrite":
                _check(plan, current)
                cursor.execute(sql.SQL("DELETE FROM ONLY {}").format(table))
            prefix = sql.SQL("INSERT INTO {} ({}) VALUES ").format(
                table, sql.SQL(",").join(map(sql.Identifier, names)))
            statement = prefix.as_string(cursor).replace("%", "%%") + "%s"
            rows = frame[names].itertuples(index=False, name=None)
            inserted = 0
            while batch := list(islice(rows, 512)):
                values = [tuple(shapely.to_wkb(shapely.set_srid(v, srid), hex=True, include_srid=True)
                                if c[0] == geometry else _value(v, c[1])
                                for v, c in zip(row, columns)) for row in batch]
                _check(plan, current)
                execute_values(cursor, statement, values, page_size=len(batch))
                if cursor.rowcount != len(batch):
                    raise RuntimeError("existing_table_incomplete_insert")
                inserted += cursor.rowcount
            _check(plan, current)
    except BaseException:
        connection.rollback()
        raise
    try:
        connection.commit()
    except IntegrityError:
        # A deferred constraint was rejected by the server at COMMIT.
        connection.rollback()
        raise
    except BaseException as exc:
        raise PublicationUnknown("existing_table_commit_unknown") from exc
    return inserted
