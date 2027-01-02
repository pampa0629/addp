"""Knowledge peer of the isolated Git acceptance. No external DSNs or shared state."""

import asyncio
import json
import os
import secrets
import sys
from contextlib import AsyncExitStack
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
from uuid import UUID, uuid4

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


def runtime(dsn, system, tenant, index):
    settings = SimpleNamespace(dsn=dsn, profile="", security_url="", security_enabled=False, system_url=system)
    tokens = ServiceToken()
    tokens.tenant = tenant
    return SimpleNamespace(settings=settings, runtime_tokens=tokens, index=index, parser=None, inference=None,
                           security_tokens=None)


async def crash_after_write(config):
    # The subprocess has only runtime credentials. Exit without finally blocks
    # after the real search task completed, before the generation was activated.
    index = SearchIndex(config["endpoint"], config["key"], 0)
    state = runtime(config["dsn"], config["system"], config["tenant"], index)
    write = index.write

    async def crash(*args, **kwargs):
        await write(*args, **kwargs)
        os._exit(73)

    async with index.client:
        with patch.object(index, "write", crash):
            await git_sync.sweep(state, uuid4())
    raise AssertionError("worker did not reach the crash point")


async def run(config):
    owner = conninfo_to_dict(config["dsn"])
    assert owner["host"] == "127.0.0.1" and owner["dbname"] == "addp_test"
    tenant, engine = config["tenant"], config["engine"]
    password = secrets.token_hex(24)
    with psycopg.connect(**owner) as installer:
        install_database(installer, password)
    infra = Path(__file__).resolve().parents[3] / "scripts/infra"
    with psycopg.connect(**owner, autocommit=True) as installer:
        for script in ("install-knowledge-execution-scope.sql", "install-knowledge-git-sync.sql",
                       "install-knowledge-git-history.sql"):
            installer.execute((infra / script).read_text())
    dsn = make_conninfo(config["dsn"], user="addp_knowledge", password=password)
    endpoint = f"http://127.0.0.1:{int(config['search_port'])}"
    admin = SearchIndex(endpoint, config["search_key"], 0)
    async with admin.client:
        key = await install_search(admin)
        index = SearchIndex(endpoint, key, 0)
    state = runtime(dsn, config["system"], tenant, index)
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

        async def events(expected, timeout=30):
            assert await asyncio.wait_for(done.get(), timeout) == expected

        target = {(tenant, engine)}
        written = asyncio.Queue()
        resume = asyncio.Event()
        write = index.write

        async def pause_write(doc, generation, *args, **kwargs):
            await write(doc, generation, *args, **kwargs)
            await written.put(generation)
            await asyncio.wait_for(resume.wait(), 30)

        async def candidate(stage, term):
            blob = await next_stage(stage)
            job = await asyncio.wait_for(written.get(), 30)
            assert await rows("SELECT state,git_blob FROM pdf_generation WHERE generation=%s",
                              (job,)) == [("building", blob)]
            assert await index.search_library(tenant, a, term) == [job.hex + "_0"]
            return blob

        async def check(left, right, results):
            active = await rows("SELECT library,git_blob FROM pdf_generation WHERE state='active' ORDER BY library")
            assert active == [(a, left), (b, right)], active
            for scope in scopes:
                library = scope["library_id"]
                params = (tenant, library, engine, config["item"], scope["revision"])
                query = "SELECT trigger_type,status,result FROM git_sync_history(%s,%s,%s,%s,%s)"
                visible = await rows(query, params)
                assert visible == [r[1:] for r in reversed(results) if r[0] == library][:20], visible
                for i in range(4):
                    wrong = list(params)
                    wrong[i] += 1
                    assert not await rows(query, wrong)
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
            with patch.object(index, "write", pause_write):
                print(json.dumps("a-replaced"))
                winner = await candidate("competing-workers", "coppervalley")
                # Independent connections race the live writer, which cannot
                # finish until every competitor has returned.
                await asyncio.gather(*(sweep(state, uuid4(), target) for _ in range(6)))
                resume.set()
                await events(target)
                history.append((a, "event", "success", "published"))
                await check(winner, initial, history)
                assert written.empty()
                resume.clear()
                print(json.dumps("competing-workers"))

                await candidate("burst-writing", "pineharbor")
                print(json.dumps("burst-writing"))
                latest = await next_stage("burst-finished")
                resume.set()
                await events(target)
                await events(target)
                history.extend([(a, "event", "failed", "failed"), (a, "event", "success", "published")])
                await check(latest, initial, history)
                assert written.qsize() == 1
                published = written.get_nowait()
                assert await index.search_library(tenant, a, "indigofjord") == [published.hex + "_0"]
                for term in ("coppervalley", "pineharbor", "lilacmeadow"):
                    assert not await index.search_tenant(tenant, term), term
                resume.clear()
                print(json.dumps("burst-finished"))

                await candidate("revoke-writing", "saffronhill")
                print(json.dumps("revoke-writing"))
                await next_stage("revoked-in-flight")
                resume.set()
                await events(target)
                history.append((a, "event", "failed", "failed"))
                await check(latest, initial, history)
                assert await index.search_library(tenant, a, "indigofjord") == [published.hex + "_0"]
                assert not await index.search_tenant(tenant, "saffronhill"), "revoked candidate left in search"
            print(json.dumps("revoked-in-flight"))
            second = await next_stage("only-b")
            await events({(tenant, engine)})
            history.append((b, "event", "success", "published"))
            await check(latest, second, history)
            assert len(await index.search_library(tenant, b, "silvercedar")) == 1
            assert not await index.search_library(tenant, a, "silvercedar")

        # Only the test coordinator remains alive. The new Worker will start
        # with a changed source, so the interrupted attempt has a real receipt.
        print(json.dumps("only-b"))
        interrupted = await next_stage("worker-crashed")
        child = await asyncio.create_subprocess_exec(
            sys.executable, __file__, "--crash", stdin=asyncio.subprocess.PIPE
        )
        try:
            fixture = dict(endpoint=endpoint, key=key, dsn=dsn, system=config["system"], tenant=tenant)
            await asyncio.wait_for(child.communicate(json.dumps(fixture).encode()), 30)
            assert child.returncode == 73
        finally:
            if child.returncode is None:
                child.kill()
                await child.wait()
        with psycopg.connect(**owner) as audit:
            (job, token, remaining), = audit.execute("""SELECT execution_id,lease_token,
                extract(epoch FROM lease_expires_at-clock_timestamp()) FROM common.task_executions
                WHERE task_type='knowledge_git_sync' AND status='running'""").fetchall()
        assert 0 < remaining <= 60
        assert await index.search_library(tenant, b, "crimsonridge") == [UUID(job).hex + "_0"]
        assert await rows("SELECT claim_git_sync(%s,%s,'scheduled')", (scopes[1]["revision"], uuid4())) == [(None,)]
        print(json.dumps("worker-crashed"))
        await asyncio.sleep(float(remaining))
        await next_stage("recovered")

        dropped = asyncio.Event()
        hints = git_sync.scan_hints

        async def lose_once(db, timeout):
            batch = await hints(db, timeout)
            if batch and not dropped.is_set():
                assert batch == target
                dropped.set()
                return set()
            return batch

        async with AsyncExitStack() as stack:
            stack.enter_context(patch.object(git_sync, "sweep", observed))
            stack.enter_context(patch.object(git_sync, "scan_hints", lose_once))
            await stack.enter_async_context(git_sync.git_sync_worker(state))
            await events(None)
            history.extend([(b, "scheduled", "timeout", None), (b, "scheduled", "success", "published")])
            await check(latest, interrupted, history)
            assert await rows("SELECT step_git_sync(%s,%s,'renew')", (job, token)) == [(False,)]
            assert await rows("SELECT state,writer_open,failure_code FROM pdf_generation WHERE generation=%s",
                              (job,)) == [("failed", False, "index_write_reconciled")]
            (active,), = await rows("SELECT generation FROM pdf_generation WHERE library=%s AND state='active'", (b,))
            assert active != UUID(job)
            assert await index.search_library(tenant, b, "crimsonridge") == [active.hex + "_0"]
            print(json.dumps("recovered"))

            missed = await next_stage("notification-dropped")
            await asyncio.wait_for(dropped.wait(), 30)
            await check(latest, interrupted, history)
            print(json.dumps("notification-dropped"))
            await next_stage("scheduled-recovery")
            await events(None, timeout=330)
            history.append((b, "scheduled", "success", "published"))
            await check(latest, missed, history)
            assert len(await index.search_library(tenant, b, "azureglacier")) == 1
            assert not await index.search_tenant(tenant, "crimsonridge")
            print(json.dumps("scheduled-recovery"))
            await next_stage("both-revoked")
            await events({(tenant, engine)})
            await check(latest, missed, history)
            # Exercise the fallback directly instead of waiting for its five-minute timer.
            await sweep(state, uuid4())
            await check(latest, missed, history)
            assert not await index.search_tenant(tenant, "quartzforest")
            print(json.dumps("both-revoked"))


if __name__ == "__main__":
    entry = crash_after_write if sys.argv[1:] == ["--crash"] else run
    asyncio.run(entry(json.loads(sys.stdin.readline())))
