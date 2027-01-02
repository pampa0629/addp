"""Knowledge peer of the isolated Git acceptance. No external DSNs or shared state."""

import asyncio
import json
import secrets
import sys
from contextlib import AsyncExitStack
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
from uuid import uuid4

import psycopg
from psycopg.conninfo import conninfo_to_dict, make_conninfo

import git_sync
from access import require_library_member
from provision import install_database, install_search
from search import SearchIndex


class ServiceToken:
    async def token(self, tenant):
        if tenant != self.tenant:
            raise PermissionError
        return "isolated-test-service"


async def run(config):
    owner = conninfo_to_dict(config["dsn"])
    assert owner["host"] == "127.0.0.1" and owner["dbname"] == "addp_test"
    tenant, engine = config["tenant"], config["engine"]
    password = secrets.token_hex(24)
    with psycopg.connect(**owner) as installer:
        install_database(installer, password)
    infra = Path(__file__).resolve().parents[3] / "scripts/infra"
    with psycopg.connect(**owner, autocommit=True) as installer:
        for script in ("install-knowledge-execution-scope.sql", "install-knowledge-git-sync.sql"):
            installer.execute((infra / script).read_text())
    dsn = make_conninfo(config["dsn"], user="addp_knowledge", password=password)
    endpoint = f"http://127.0.0.1:{int(config['search_port'])}"
    admin = SearchIndex(endpoint, config["search_key"], 0)
    async with admin.client:
        index = SearchIndex(endpoint, await install_search(admin), 0)
    settings = SimpleNamespace(dsn=dsn, profile="", security_url="", security_enabled=False, system_url=config["system"])
    tokens = ServiceToken()
    tokens.tenant = tenant
    state = SimpleNamespace(settings=settings, runtime_tokens=tokens, index=index, parser=None, inference=None,
                            security_tokens=None)
    async with index.client, await psycopg.AsyncConnection.connect(dsn, autocommit=True) as db:
        async def rows(query, args=()):
            return await (await db.execute(query, args)).fetchall()

        scopes = []
        for name in ("A", "B"):
            (library,), = await rows("INSERT INTO library(tenant,name,owner_membership) VALUES (%s,%s,%s) RETURNING id",
                                     (tenant, name, config["owner"]))
            await db.execute("INSERT INTO library_member VALUES (%s,%s,%s,'editor')",
                             (tenant, library, config["membership"]))
            generation = uuid4()
            await db.execute("""INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,
                                  source_format,state,profile,git_blob,git_link)
                                 VALUES (%s,%s,%s,%s,%s,'seed','markdown','active','',%s,%s)""",
                             (tenant, library, engine, config["item"], generation, config["blob"], generation))
            async with db.transaction():
                await require_library_member(db, tenant, library, config["membership"], True, lock=True)
                (revision,), = await rows("""INSERT INTO knowledge_git_publication(tenant,library,engine,item,
                    git_link,initial_generation,item_fingerprint,source_format,configured_by,configured_membership)
                    VALUES (%s,%s,%s,%s,%s,%s,%s,'markdown',%s,%s) RETURNING revision""",
                    (tenant, library, engine, config["item"], generation, generation, config["fp"],
                     config["editor"], config["membership"]))
            scopes.append(dict(revision=str(revision), library_id=library, initial_generation=str(generation),
                               item_id=config["item"], item_fingerprint=config["fp"], source_format="markdown",
                               connection_version=1))
        print(json.dumps(scopes))
        a, b = (s["library_id"] for s in scopes)
        initial = config["blob"]
        # Observe completed sweeps, including negative cases. No fabricated NOTIFY or sleeps.
        done = asyncio.Queue()
        sweep = git_sync.sweep

        async def observed(state, worker, targets=None):
            await sweep(state, worker, targets)
            await done.put(targets)

        async def next_stage(expected):
            line = await asyncio.to_thread(sys.stdin.readline)
            if not line:
                raise SystemExit(1)
            request = json.loads(line)
            assert request["stage"] == expected
            return request["blob"]

        async def events(expected):
            assert await asyncio.wait_for(done.get(), 15) == expected

        async def check(left, right, results):
            active = await rows("SELECT library,git_blob FROM pdf_generation WHERE state='active' ORDER BY library")
            assert active == [(a, left), (b, right)], active
            with psycopg.connect(**owner) as audit:
                history = audit.execute("""SELECT (execution_config->>'library_id')::bigint,trigger_type,status,
                     metadata->>'result' FROM common.task_executions WHERE task_type='knowledge_git_sync'
                     ORDER BY id""").fetchall()
                assert history == results, history
                issued, released = audit.execute("""SELECT count(DISTINCT metadata->>'authorization_id'),
                    bool_and(lease_token IS NULL AND lease_owner IS NULL AND lease_expires_at IS NULL)
                    FROM common.task_executions WHERE task_type='knowledge_git_sync'""").fetchone()
                assert issued == len(results) and released

        await next_stage("startup")
        async with AsyncExitStack() as stack:
            stack.enter_context(patch.object(git_sync, "sweep", observed))
            await stack.enter_async_context(git_sync.git_sync_worker(state))
            await events(None)
            history = [(a, "scheduled", "success", "unchanged")]
            await check(initial, initial, history)
            print(json.dumps("startup"))
            await next_stage("departed")
            deleted = await db.execute("DELETE FROM library_member WHERE tenant=%s AND membership=%s",
                                       (tenant, config["membership"]))
            assert deleted.rowcount == 2
            print(json.dumps("departed"))
            first = await next_stage("only-a")
            await events({(tenant, engine)})
            history.append((a, "event", "success", "published"))
            await check(first, initial, history)
            assert len(await index.search_library(tenant, a, "orchidplum")) == 1
            assert not await index.search_library(tenant, b, "orchidplum")
            print(json.dumps("only-a"))
            replacement = await next_stage("a-replaced")
            await events({(tenant, engine)})
            history.append((a, "event", "success", "published"))
            await check(replacement, initial, history)
            assert not await index.search_tenant(tenant, "orchidplum")
            assert len(await index.search_library(tenant, a, "jadehorizon")) == 1
            assert not await index.search_library(tenant, b, "jadehorizon")
            print(json.dumps("a-replaced"))
            second = await next_stage("only-b")
            await events({(tenant, engine)})
            history.append((b, "event", "success", "published"))
            await check(replacement, second, history)
            assert len(await index.search_library(tenant, b, "silvercedar")) == 1
            assert not await index.search_library(tenant, a, "silvercedar")
            print(json.dumps("only-b"))
            await next_stage("both-revoked")
            await events({(tenant, engine)})
            await check(replacement, second, history)
            # Exercise the fallback directly instead of waiting for its five-minute timer.
            await sweep(state, uuid4())
            await check(replacement, second, history)
            assert not await index.search_tenant(tenant, "quartzforest")
            print(json.dumps("both-revoked"))


if __name__ == "__main__":
    asyncio.run(run(json.loads(sys.stdin.readline())))
