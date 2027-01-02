"""Fresh local installs only. PostgreSQL fixtures are rolled back in their entirety."""

import os
import secrets
import tempfile
import unittest
import uuid
from pathlib import Path
from unittest.mock import patch

import httpx
import psycopg
from psycopg import sql
from psycopg.conninfo import conninfo_to_dict
from migrations import MIGRATION_ROOT, migrate_database
from provision import install_database, install_search, provision
from search import SearchIndex


def isolated_install_dsn():
    """Return a DSN only when role creation is isolated from shared test DBs."""
    dsn = os.getenv("KNOWLEDGE_POSTGRES_TEST_DSN")
    if not dsn:
        return None
    try:
        database = conninfo_to_dict(dsn).get("dbname")
    except (TypeError, ValueError):
        return None
    if database in {"addp_test", "addp_iam_test"}:
        return None
    return dsn


class TestInstaller(unittest.IsolatedAsyncioTestCase):
    @unittest.skipUnless(isolated_install_dsn(), "requires isolated disposable PostgreSQL for role installation")
    def test_private_tables_and_runtime_grants(self):
        with psycopg.connect(isolated_install_dsn(), autocommit=True) as db:
            with db.transaction(force_rollback=True):
                install_database(db, secrets.token_hex(32))
                with self.assertRaises(psycopg.errors.DuplicateObject), db.transaction():
                    install_database(db, secrets.token_hex(32))
                db.execute("SET LOCAL ROLE addp_knowledge")
                self.assertEqual(db.execute("SELECT current_schema()").fetchone(), ("knowledge",))
                db.execute("INSERT INTO library(tenant,name,owner_membership) VALUES (1,'test',7)")
                self.assertEqual(db.execute(
                    "SELECT owner_membership FROM library WHERE tenant=1 AND id=1 FOR UPDATE"
                ).fetchone(), (7,))
                self.assertEqual(db.execute(
                    "UPDATE library SET name='renamed' WHERE tenant=1 AND id=1 RETURNING id,name"
                ).fetchone(), (1, "renamed"))
                db.execute("INSERT INTO library_member(tenant,library,membership) VALUES (1,1,8)")
                db.execute("UPDATE library_member SET role='editor' WHERE membership=8")
                db.execute("INSERT INTO library_directory(tenant,library,name) VALUES (1,1,'docs')")
                db.execute(
                    "INSERT INTO library_document_directory(tenant,library,engine,item,directory) "
                    "VALUES (1,1,4,7,1)"
                )
                db.execute("INSERT INTO library_join_request(tenant,library,membership) VALUES (1,1,9)")
                db.execute("DELETE FROM library_member WHERE membership=8")
                db.execute("UPDATE pdf_generation SET state='retired' WHERE false")
                for table in (
                    "knowledge_protection_checkpoint", "knowledge_protection_projection",
                    "knowledge_git_publication", "knowledge_generation_protection", "knowledge_batch", "knowledge_search_cursor", "knowledge_index_delivery",
                ):
                    db.execute(sql.SQL("SELECT count(*) FROM {} ").format(sql.Identifier(table)))
                for query in (
                    "DELETE FROM knowledge_git_publication",
                    "UPDATE knowledge_git_publication SET item=3",
                    "INSERT INTO knowledge_git_publication(revision) VALUES (gen_random_uuid())",
                    "DELETE FROM knowledge_index_delivery",
                    "UPDATE knowledge_index_delivery SET operation='write'",
                    "UPDATE library SET tenant=2",
                    "UPDATE library SET id=DEFAULT",
                    "UPDATE library SET owner_membership=8",
                    "DELETE FROM library",
                    "CREATE TABLE knowledge.forbidden(i int)",
                    "ALTER TABLE knowledge.library ADD forbidden int",
                ):
                    with self.assertRaises(psycopg.errors.InsufficientPrivilege), db.transaction():
                        db.execute(query)
            self.assertEqual(db.execute(
                "SELECT to_regnamespace('knowledge'),to_regrole('addp_knowledge')"
            ).fetchone(), (None, None))

    @unittest.skipUnless(os.getenv("KNOWLEDGE_POSTGRES_TEST_DSN"), "requires disposable PostgreSQL")
    def test_migrate_existing_schema_is_idempotent(self):
        schema = "knowledge_migration_" + uuid.uuid4().hex[:12]
        with psycopg.connect(os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True) as db:
            with db.transaction(force_rollback=True):
                db.execute(sql.SQL("CREATE SCHEMA {} ").format(sql.Identifier(schema)))
                db.execute(sql.SQL("SET LOCAL search_path = {}, pg_temp").format(sql.Identifier(schema)))
                db.execute("""
                    CREATE TABLE library (
                        tenant bigint NOT NULL, id bigint GENERATED ALWAYS AS IDENTITY,
                        name text NOT NULL, owner_membership bigint NOT NULL, PRIMARY KEY (tenant,id)
                    );
                    CREATE TABLE library_member (
                        tenant bigint NOT NULL, library bigint NOT NULL, membership bigint NOT NULL,
                        PRIMARY KEY (tenant, library, membership), FOREIGN KEY (tenant,library) REFERENCES library(tenant,id)
                    );
                    CREATE TABLE pdf_generation (
                        tenant bigint NOT NULL, library bigint NOT NULL, engine bigint NOT NULL, item bigint NOT NULL,
                        generation uuid PRIMARY KEY, digest text NOT NULL,
                        state text NOT NULL CHECK (state IN ('building', 'active', 'retired')),
                        writer_open boolean NOT NULL DEFAULT true, profile text NOT NULL,
                        model_version bigint, deployment text, parts jsonb,
                        FOREIGN KEY (tenant,library) REFERENCES library(tenant,id)
                    );
                    CREATE UNIQUE INDEX one_current ON pdf_generation(tenant,library,engine,item)
                        WHERE state <> 'retired';
                    INSERT INTO library(tenant,name,owner_membership) VALUES (1,'old',7);
                    INSERT INTO library_member(tenant,library,membership) VALUES (1,1,8);
                    INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile)
                    VALUES (1,1,49,1,gen_random_uuid(),repeat('a',64),'active','');
                """)
                self.assertEqual(migrate_database(db, schema=schema), 11)
                self.assertEqual(db.execute(
                    "SELECT is_nullable FROM information_schema.columns WHERE table_schema=current_schema() "
                    "AND table_name='pdf_generation' AND column_name='git_blob'"
                ).fetchone(), ("YES",))
                self.assertEqual(db.execute("SELECT digest,git_blob FROM pdf_generation").fetchone(), ("a" * 64, None))
                first_history = db.execute(
                    "SELECT version,filename,sha256 FROM schema_migrations ORDER BY version"
                ).fetchall()
                self.assertEqual([row[0] for row in first_history], [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11])
                self.assertEqual(db.execute("SELECT role FROM library_member").fetchone(), ("viewer",))
                self.assertEqual(db.execute(
                    "SELECT column_default,is_nullable FROM information_schema.columns "
                    "WHERE table_schema=current_schema() AND table_name='library_member' AND column_name='role'"
                ).fetchone(), ("'viewer'::text", "NO"))
                self.assertEqual(db.execute(
                    "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() "
                        "AND table_name IN ('library_join_request','library_directory','library_document_directory')"
                ).fetchone(), (3,))
                self.assertEqual(db.execute(
                    "SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() "
                    "AND table_name='pdf_generation' AND column_name='failure_code'"
                ).fetchone(), (1,))
                self.assertEqual(db.execute(
                    "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() "
                    "AND table_name IN ('knowledge_protection_checkpoint', 'knowledge_protection_projection', "
                    "'knowledge_generation_protection', 'knowledge_batch', 'knowledge_search_cursor')"
                ).fetchone(), (5,))
                generation = uuid.uuid4()
                db.execute("INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile) "
                           "VALUES(1,1,4,7,%s,'old','failed','')", (generation,))
                receipt = "INSERT INTO knowledge_index_delivery VALUES(%s,'write',%s,%s,%s)"
                for uid, stamp in ((-1, "time"), (None, "time"), (0, None)):
                    with self.assertRaises(psycopg.errors.CheckViolation), db.transaction():
                        db.execute(receipt, (generation, "a" * 64, uid, stamp))
                db.execute(receipt, (generation, "a" * 64, 0, "2027-01-01T01:00:00.123456789Z"))
                with self.assertRaises(psycopg.errors.UniqueViolation), db.transaction():
                    db.execute(receipt, (generation, "a" * 64, None, None))
                predicate = db.execute(
                    "SELECT pg_get_expr(i.indpred, i.indrelid) FROM pg_index i "
                    "JOIN pg_class c ON c.oid=i.indexrelid WHERE c.oid='one_current'::regclass"
                ).fetchone()[0]
                self.assertIn("git_predecessor IS NULL", predicate)
                self.assertIn("building", predicate)
                self.assertIn("active", predicate)
                self.assertNotIn("failed", predicate)
                self.assertNotIn("retired", predicate)
                self.assertEqual(migrate_database(db, schema=schema), 11)
                self.assertEqual(db.execute(
                    "SELECT task_uid,enqueued_at FROM knowledge_index_delivery"
                ).fetchall(), [(0, "2027-01-01T01:00:00.123456789Z")])
                self.assertEqual(db.execute(
                    "SELECT version,filename,sha256 FROM schema_migrations ORDER BY version"
                ).fetchall(), first_history)

    @unittest.skipUnless(os.getenv("KNOWLEDGE_POSTGRES_TEST_DSN"), "requires disposable PostgreSQL")
    def test_git_refresh_migration_preserves_published_link_and_single_current_index(self):
        schema = "knowledge_upgrade_" + uuid.uuid4().hex[:12]
        with psycopg.connect(os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True) as db:
            with db.transaction(force_rollback=True), tempfile.TemporaryDirectory() as previous:
                db.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
                db.execute(sql.SQL("SET LOCAL search_path = {}, pg_temp").format(sql.Identifier(schema)))
                db.execute(Path("schema.sql").read_text())
                for migration in MIGRATION_ROOT.glob("*.sql"):
                    if int(migration.name[:6]) <= 10:
                        (Path(previous) / migration.name).write_bytes(migration.read_bytes())
                self.assertEqual(migrate_database(db, Path(previous), schema), 10)
                db.execute("INSERT INTO library(tenant,name,owner_membership) VALUES(1,'docs',7)")
                link, old, candidate = uuid.uuid4(), uuid.uuid4(), uuid.uuid4()
                db.execute(
                    """INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile,
                           source_format,git_link,git_blob,writer_open)
                       VALUES(1,1,4,7,%s,'old','active','','markdown',%s,repeat('a',40),false)""", (old, link))
                revision = db.execute(
                    """INSERT INTO knowledge_git_publication(tenant,library,engine,item,git_link,initial_generation,
                           item_fingerprint,source_format,configured_by,configured_membership)
                       VALUES(1,1,4,7,%s,%s,repeat('b',64),'markdown',1,7) RETURNING revision""", (link, old)
                ).fetchone()[0]
                self.assertEqual(migrate_database(db, schema=schema), 11)
                insert = """INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile,
                                source_format,git_link,git_blob,git_predecessor)
                            VALUES(1,1,4,7,%s,'new','building','','markdown',%s,repeat('c',40),%s)"""
                with self.assertRaises(psycopg.errors.UniqueViolation), db.transaction():
                    db.execute(insert, (candidate, link, None))
                db.execute(insert, (candidate, link, old))
                with self.assertRaises(psycopg.errors.UniqueViolation), db.transaction():
                    db.execute("UPDATE pdf_generation SET state='active',git_predecessor=NULL WHERE generation=%s",
                               (candidate,))
                self.assertEqual(db.execute(
                    """SELECT revision,generation,git_predecessor FROM pdf_generation JOIN knowledge_git_publication
                       USING (tenant,library,engine,item,git_link) WHERE state='active'"""
                ).fetchall(), [(revision, old, None)])

    async def test_config_collision_before_connect(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
            k: secrets.token_hex(16) for k in ("POSTGRES_USER", "POSTGRES_PASSWORD", "MEILISEARCH_MASTER_KEY")
        }), patch("provision.psycopg.connect") as connect:
            target = Path(directory, "runtime.env")
            target.write_text("existing")
            with self.assertRaises(FileExistsError):
                await provision(1234, 5678, target)
            connect.assert_not_called()
            self.assertEqual(target.read_text(), "existing")

    async def test_existing_key_or_index_never_reconfigured(self):
        for exists in (True, False):
            def handle(req):
                if req.url.path.startswith("/keys/"):
                    return httpx.Response(200) if exists else httpx.Response(404, json={"code": "api_key_not_found"})
                if req.method == "POST" and req.url.path == "/indexes":
                    return httpx.Response(202, json={"taskUid": 42})
                if req.url.path == "/tasks/42":
                    return httpx.Response(200, json={"uid": 42, "status": "failed", "error": {"code": "index_already_exists"}})
                self.fail("installer tried to update existing resources")

            admin = SearchIndex("http://search.invalid", secrets.token_hex(16), 0)
            async with admin.client:
                with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                  new=httpx.MockTransport(handle).handle_async_request):
                    with self.assertRaises(RuntimeError):
                        await install_search(admin)
