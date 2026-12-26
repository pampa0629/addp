"""One-time local Knowledge setup. Never imported by the application."""

import argparse
import asyncio
import os
import re
import secrets
from pathlib import Path
from tempfile import NamedTemporaryFile

import psycopg
from psycopg import sql
from migrations import grant_runtime_privileges, migrate_database
from search import INDEX, SearchIndex

KEY_UID = "21e181de-03cb-441d-9051-16bcb05f346e"
ACTIONS = ["search", "documents.add", "documents.delete", "tasks.get"]


async def install_search(admin):
    # Existing indexes must never be reconfigured, even if another installer wins a race.
    previous = await admin.client.get("/keys/" + KEY_UID)
    if previous.status_code != 404 or previous.json().get("code") != "api_key_not_found":
        raise RuntimeError("cannot reserve Knowledge key")
    created = await admin.client.post("/indexes", json={"uid": INDEX, "primaryKey": "id"})
    await admin.wait(created.raise_for_status().json()["taskUid"])
    settings = {
        "filterableAttributes": ["tenant", "library", "engine", "item", "generation"],
        "searchableAttributes": ["text"],
    }
    if admin.dimensions:
        settings["embedders"] = {"pdf": {"source": "userProvided", "dimensions": admin.dimensions}}
    await admin.submit("PATCH", "/settings", settings)
    spec = {"uid": KEY_UID, "name": "ADDP Knowledge", "actions": ACTIONS, "indexes": [INDEX], "expiresAt": None}
    key = (await admin.client.post("/keys", json=spec)).raise_for_status().json()
    if (key["uid"] != KEY_UID or key["indexes"] != [INDEX] or set(key["actions"]) != set(ACTIONS)
            or key["expiresAt"] is not None or not re.fullmatch("[0-9a-f]{64}", key["key"])):
        raise RuntimeError("invalid Knowledge key")
    return key["key"]


def install_database(db, password):
    # Never alter an existing role or schema. The caller owns the transaction.
    verifier = db.pgconn.encrypt_password(password.encode(), b"addp_knowledge", b"scram-sha-256")
    db.execute(sql.SQL("CREATE ROLE addp_knowledge LOGIN NOINHERIT PASSWORD {}").format(
        sql.Literal(verifier.decode())
    ))
    db.execute("CREATE SCHEMA knowledge")
    db.execute("SET LOCAL search_path = knowledge, pg_temp")
    db.execute(Path(__file__).with_name("schema.sql").read_text())
    migrate_database(db)
    db.execute("ALTER ROLE addp_knowledge SET search_path = knowledge, pg_temp")
    grant_runtime_privileges(db)
    if db.execute("""
        SELECT has_database_privilege('addp_knowledge', current_database(), 'CREATE')
            OR EXISTS (SELECT FROM pg_namespace WHERE has_schema_privilege('addp_knowledge', oid, 'CREATE'))
    """).fetchone()[0]:
        raise RuntimeError("inherited schema creation privilege")


def write_config(file, port, password, key):
    file.write(f"KNOWLEDGE_DSN=postgresql://addp_knowledge:{password}@127.0.0.1:{port}/addp\n")
    file.write(f"KNOWLEDGE_SEARCH_KEY={key}\n")
    file.write(f"KNOWLEDGE_SERVICE_CLIENT_SECRET={secrets.token_hex(32)}\n")
    file.flush()
    os.fsync(file.fileno())


async def provision(pg_port, search_port, output):
    if not (0 < pg_port <= 65535 and 0 < search_port <= 65535):
        raise ValueError("invalid port")
    env = os.environ
    if any(not env.get(k) for k in ("POSTGRES_USER", "POSTGRES_PASSWORD", "MEILISEARCH_MASTER_KEY")):
        raise ValueError("missing installer credentials")
    if os.path.lexists(output):
        raise FileExistsError(output)
    password = secrets.token_hex(32)
    admin = SearchIndex(f"http://127.0.0.1:{search_port}", env["MEILISEARCH_MASTER_KEY"], 0)
    async with admin.client:
        with psycopg.connect(
            host="127.0.0.1", hostaddr="127.0.0.1", port=pg_port, dbname="addp", user=env["POSTGRES_USER"],
            password=env["POSTGRES_PASSWORD"], connect_timeout=5, options="-csearch_path=pg_catalog",
        ) as db:
            install_database(db, password)
            key = await install_search(admin)
            with NamedTemporaryFile(mode="w", dir=output.parent) as file:
                write_config(file, pg_port, password, key)
                os.link(file.name, output)


def migrate_existing(pg_port):
    """Upgrade an already provisioned Knowledge schema using Infra credentials."""
    env = os.environ
    if any(not env.get(k) for k in ("POSTGRES_USER", "POSTGRES_PASSWORD")):
        raise ValueError("missing installer credentials")
    with psycopg.connect(
        host="127.0.0.1", hostaddr="127.0.0.1", port=pg_port, dbname="addp", user=env["POSTGRES_USER"],
        password=env["POSTGRES_PASSWORD"], connect_timeout=5, options="-csearch_path=pg_catalog",
    ) as db:
        db.execute("SET LOCAL search_path = knowledge, pg_temp")
        migrate_database(db)
        grant_runtime_privileges(db)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--postgres-port", type=int, required=True)
    parser.add_argument("--meili-port", type=int)
    parser.add_argument("--output", type=Path)
    parser.add_argument("--migrate", action="store_true", help="upgrade an existing Knowledge schema")
    args = parser.parse_args()
    try:
        if args.migrate:
            if args.output is not None or args.meili_port is not None:
                parser.error("--migrate only accepts --postgres-port")
            migrate_existing(args.postgres_port)
        else:
            if args.output is None or args.meili_port is None:
                parser.error("provision requires --meili-port and --output")
            asyncio.run(provision(args.postgres_port, args.meili_port, args.output))
    except Exception as exc:
        # Database and HTTP error text may include sensitive values.
        raise SystemExit(f"Knowledge setup failed ({type(exc).__name__}). Inspect resources before retrying.") from None
    print("Knowledge resources prepared. Runtime configuration is not active yet.")
