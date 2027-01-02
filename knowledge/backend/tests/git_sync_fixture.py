"""Exercise the installed routines in the test's own random schema.

The platform gate covers grants with real service logins. This fixture uses no
roles or shared schemas and delegates Git I/O to the test's local repository.
"""

import json
from pathlib import Path

import httpx


async def install(db):
    schema = (await (await db.execute("SELECT current_schema()")).fetchone())[0]
    assert schema.startswith("kb_test_") and schema.replace("_", "").isalnum()
    await db.execute("""
        CREATE TABLE engines(id bigint,tenant_id bigint,connection_version bigint,engine_type text,
            lifecycle_state text,deleted_at timestamptz);
        INSERT INTO engines VALUES (4,1,1,'git','active',NULL);
        CREATE TABLE task_executions(
            tenant_id bigint,execution_id text PRIMARY KEY,module text,source text,task_type text,
            source_task_id text,execution_boundary text,trigger_type text,max_attempts int,
            execution_config jsonb,metadata jsonb,status text,created_at timestamptz,updated_at timestamptz,
            started_at timestamptz,attempt int,lease_owner text,lease_token uuid,lease_expires_at timestamptz,
            completed_at timestamptz,execution_time_ms bigint,progress int);
    """)
    root = Path(__file__).resolve().parents[3]
    sources = root / "system/backend/internal/migration/sql/000380_knowledge_git_sources.up.sql"
    await db.execute(sources.read_text().replace("system.", schema + "."))
    ddl = (root / "scripts/infra/install-knowledge-git-sync.sql").read_text()
    routines = ddl[ddl.index("CREATE FUNCTION knowledge.git_sync_scope"):ddl.rindex("DO $$")]
    history = (root / "scripts/infra/install-knowledge-git-history.sql").read_text()
    routines += history[history.index("CREATE FUNCTION"):history.index("ALTER FUNCTION")]
    for owner in ("knowledge", "common", "system"):
        routines = routines.replace(owner + ".", schema + ".")
    await db.execute(routines)


async def approve(db, revision):
    await db.execute("""
        INSERT INTO knowledge_git_sources(revision,tenant_id,library_id,engine_id,item_id,
           initial_generation,item_fingerprint,source_format,connection_version,boundary_hash,
           issuer_id,issuer_membership_id,issued_at,reason)
        SELECT revision,tenant,library,engine,item,initial_generation,item_fingerprint,source_format,
           1,repeat('a',64),100,101,clock_timestamp(),'test'
        FROM knowledge_git_publication WHERE revision=%s
    """, (revision,))


async def access(test, request):
    test.assertEqual(request.headers["authorization"], "Bearer " + test.service_token)
    params = json.loads(request.content)
    operation = params["operation"]
    test.assertEqual(set(params) - {"authorization_id"}, {"operation", "execution_id", "lease_token"})
    entry = test.git("ls-tree", "main", "--", "README.md").split()
    blob = entry[2].decode() if entry else ""
    op = {"read": "snapshot", "probe": "check", "issue": "issue"}[operation]
    row = await (await test.db.execute(
        "SELECT knowledge_git_access(1,33,%s,%s,%s,%s,%s)",
        (params["execution_id"], params["lease_token"], params.get("authorization_id"), op, blob),
    )).fetchone()
    if not row[0]:
        return httpx.Response(403)
    if operation == "issue":
        return httpx.Response(201, json={"authorization_id": row[0]["authorization_id"]})
    if not blob:
        return httpx.Response(409)
    if operation == "probe":
        return httpx.Response(204, headers={"X-ADDP-Git-Blob": blob})
    return httpx.Response(200, headers={"X-ADDP-Git-Blob": blob}, content=test.git("cat-file", "blob", blob))
