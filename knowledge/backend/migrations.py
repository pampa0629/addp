"""Immutable, transactional migrations for the private Knowledge schema."""

from __future__ import annotations

import hashlib
import re
from pathlib import Path

from psycopg import sql

MIGRATION_ROOT = Path(__file__).with_name("migrations")
_MIGRATION_NAME = re.compile(r"^(\d{6})_[a-z0-9_]+\.sql$")


def migration_catalog(root: Path = MIGRATION_ROOT):
    """Return the ordered migration catalog with content digests."""
    files = sorted(root.iterdir())
    catalog = []
    for expected, path in enumerate(files, 1):
        match = _MIGRATION_NAME.fullmatch(path.name) if path.is_file() else None
        if not match or int(match.group(1)) != expected:
            raise ValueError("knowledge_migration_catalog_invalid")
        catalog.append((expected, path.name, hashlib.sha256(path.read_bytes()).hexdigest(), path.read_text()))
    if not catalog:
        raise ValueError("knowledge_migration_catalog_empty")
    return catalog


def _history_rows(db):
    return db.execute(
        "SELECT version, filename, sha256 FROM schema_migrations ORDER BY version"
    ).fetchall()


def migrate_database(db, root: Path = MIGRATION_ROOT, schema: str = "knowledge") -> int:
    """Apply all pending Knowledge migrations in the caller's transaction.

    The schema is selected and checked inside the caller's transaction. The
    migration history is immutable and a changed or missing earlier entry is
    rejected before any schema change is attempted.
    """
    if not re.fullmatch(r"[a-z][a-z0-9_]*", schema):
        raise ValueError("knowledge_schema_invalid")
    if db.execute("SELECT to_regnamespace(%s)", (schema,)).fetchone()[0] is None:
        raise ValueError("knowledge_schema_missing")
    if db.execute("SELECT to_regclass(%s)", (f"{schema}.library",)).fetchone()[0] is None:
        raise ValueError("knowledge_schema_uninitialized")
    db.execute(sql.SQL("SET LOCAL search_path = {}, pg_temp").format(sql.Identifier(schema)))
    catalog = migration_catalog(root)
    db.execute(
        "SELECT pg_advisory_xact_lock(hashtextextended(%s, 0))",
        (f"addp.schema/{schema}",),
    )
    db.execute(
        """
        CREATE TABLE IF NOT EXISTS schema_migrations (
            version bigint PRIMARY KEY CHECK (version > 0),
            filename text NOT NULL,
            sha256 text NOT NULL CHECK (length(sha256) = 64),
            applied_at timestamptz NOT NULL DEFAULT clock_timestamp()
        )
        """
    )
    applied = _history_rows(db)
    expected = [entry[:3] for entry in catalog[: len(applied)]]
    if [tuple(row) for row in applied] != expected:
        raise ValueError("knowledge_migration_history_mismatch")
    for version, filename, digest, migration in catalog[len(applied):]:
        db.execute(migration)
        db.execute(
            "INSERT INTO schema_migrations(version, filename, sha256) VALUES (%s, %s, %s)",
            (version, filename, digest),
        )
    return len(catalog)


def grant_runtime_privileges(db, role: str = "addp_knowledge") -> None:
    """Grant only the current Knowledge runtime table and sequence privileges."""
    identifier = sql.Identifier(role)
    db.execute(sql.SQL("GRANT USAGE ON SCHEMA knowledge TO {} ").format(identifier))
    # PostgreSQL requires UPDATE on at least one column for SELECT ... FOR UPDATE.
    # Membership changes lock this row. Only rename may change a library column.
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE (name) ON library TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON library_member TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE ON library_join_request TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON library_directory TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT USAGE ON SEQUENCE library_directory_id_seq TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON library_document_directory TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON pdf_generation TO {} ").format(identifier))
    db.execute(sql.SQL(
        "GRANT SELECT, INSERT (tenant,library,engine,item,git_link,initial_generation,item_fingerprint,"
        "source_format,configured_by,configured_membership), UPDATE (stopped_at,stopped_by) "
        "ON knowledge_git_publication TO {}"
    ).format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON knowledge_batch TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON knowledge_protection_checkpoint TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON knowledge_protection_projection TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON knowledge_generation_protection TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE, DELETE ON knowledge_search_cursor TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT SELECT, INSERT, UPDATE (task_uid, enqueued_at) ON knowledge_index_delivery TO {} ").format(identifier))
    db.execute(sql.SQL("GRANT USAGE ON SEQUENCE library_id_seq TO {} ").format(identifier))
