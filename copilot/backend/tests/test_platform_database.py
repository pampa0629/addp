import asyncio
import os
import subprocess
import sys
from unittest.mock import AsyncMock, Mock, call

import pytest
from sqlalchemy import make_url

from addp_common.infra.database import DatabaseConfig, open_async_database, open_sync_database, platform_target


def test_unknown_platform_provider_rejected_before_engine_creation(monkeypatch):
    monkeypatch.setenv("ADDP_INFRA_DATABASE_PROVIDER", "unimplemented")
    with pytest.raises(ValueError, match="unsupported platform database provider 'unimplemented'"):
        open_sync_database(DatabaseConfig("invalid", 5432, "unused", None, "unused"))


def test_platform_session_against_postgres():
    dsn = os.environ.get("COPILOT_POSTGRES_TEST_DSN")
    if not dsn:
        pytest.skip("set COPILOT_POSTGRES_TEST_DSN and use make test-copilot")
    target = make_url(dsn)
    # The fresh process binds the same engine imported by Copilot at startup.
    subprocess.run(
        [
            sys.executable, "-c",
            "from database import open_runtime; from sqlalchemy import text; engine = open_runtime()\n"
            "with engine.connect() as connection:\n"
            "    name, zone = connection.execute(text(\"SELECT current_database(), current_setting('TimeZone')\")).one()\n"
            "    assert (name, zone) == (engine.url.database, 'Asia/Tokyo'), (name, zone)\n",
        ],
        check=True,
        timeout=20,
        env={
            **os.environ,
            "POSTGRES_HOST": target.host,
            "POSTGRES_PORT": str(target.port),
            "ADDP_DATABASE_RUNTIME_USER": target.username,
            "ADDP_DATABASE_RUNTIME_PASSWORD": target.password,
            "POSTGRES_DB": target.database,
            "ADDP_INFRA_DATABASE_PROVIDER": "postgres",
            "TZ": "Asia/Tokyo",
        },
    )


@pytest.mark.parametrize("selected", ["mysql", "oceanbase"])
@pytest.mark.parametrize("asynchronous", [True, False])
def test_mysql_protocol_deployment_binding(monkeypatch, selected, asynchronous):
    from addp_common.infra import database as infra
    monkeypatch.setenv("ADDP_INFRA_DATABASE_PROVIDER", selected)
    monkeypatch.setenv("ADDP_MYSQL_HOST", "odp.invalid")
    monkeypatch.setenv("ADDP_MYSQL_PORT", "2883")
    monkeypatch.setenv("ADDP_MYSQL_SSLMODE", "disable")
    monkeypatch.setenv("TZ", "Asia/Shanghai")
    for role in ("DEPLOY", "RUNTIME"):
        monkeypatch.setenv(f"ADDP_DATABASE_{role}_USER", role.lower())
        monkeypatch.setenv(f"ADDP_DATABASE_{role}_PASSWORD", "fixture")
    assert platform_target("agent", installation=True).user == "deploy"
    target = platform_target("copilot")
    assert target == DatabaseConfig("odp.invalid", 2883, "runtime", "fixture", "copilot")
    init = infra._mysql_args(selected)["init_command"]
    assert "collation_connection" not in init
    assert "READ-COMMITTED" in init and "Asia/Shanghai" in init
    assert ("ob_read_consistency=3" in init) == (selected == "oceanbase")
    listen = Mock()
    monkeypatch.setattr(infra.event, "listens_for", listen)
    engine = open_async_database(target) if asynchronous else open_sync_database(target)
    sync = engine.sync_engine if asynchronous else engine
    assert sync.url.drivername == ("mysql+aiomysql" if asynchronous else "mysql+pymysql")
    listen.assert_called_with(sync, "connect")
    verify = listen.return_value.call_args.args[0]
    for product, version in (("mysql", "8.0.46"), ("oceanbase", "5.7.25-OceanBase_CE-v4.4.2.1")):
        connection = Mock()
        cursor = connection.cursor.return_value
        cursor.fetchone.return_value = (version,)
        if product == selected:
            verify(connection, None)
        else:
            with pytest.raises(ValueError, match="does not match"):
                verify(connection, None)
        commands = [call("SELECT VERSION()")]
        if product == selected == "oceanbase":
            commands.append(call("SET SESSION collation_connection='utf8mb4_0900_bin'"))
        assert cursor.execute.call_args_list == commands
        cursor.close.assert_called_once()


@pytest.mark.parametrize("failure", ["acquire", "commit", "release", "lost", None])
def test_mysql_migration_session(failure):
    from addp_common.infra.schema import prepare_schema

    conn = Mock()
    conn.dialect.name = "mysql"
    conn.invalidate = AsyncMock()
    conn.execute = AsyncMock(return_value=Mock())
    conn.execute.return_value.one_or_none.return_value = (0, 0)
    conn.commit = AsyncMock(side_effect=[None, OSError("commit response lost") if failure == "commit" else None])
    acquire = OSError("acquire response lost") if failure == "acquire" else 1
    release = {"release": OSError("release response lost"), "lost": 0, "commit": None}.get(failure, 1)
    conn.scalar = AsyncMock(side_effect=["copilot", acquire, 1, release])
    apply = AsyncMock()
    work = prepare_schema(conn, "copilot", 1, apply)
    if failure is None:
        asyncio.run(work)
        conn.invalidate.assert_not_awaited()
    else:
        error = RuntimeError if failure == "lost" else OSError
        with pytest.raises(error, match="lock lost" if failure == "lost" else failure + " response lost"):
            asyncio.run(work)
        conn.invalidate.assert_awaited_once()
    queries = [str(call.args[0]) for call in conn.scalar.await_args_list]
    assert sum("GET_LOCK(" in sql for sql in queries) == 1
    assert sum("RELEASE_LOCK(" in sql for sql in queries) == (failure not in ("acquire", "commit"))
    if failure == "acquire":
        apply.assert_not_awaited()
    else:
        apply.assert_awaited_once_with(conn, 0)
    assert conn.commit.await_count == (0 if failure == "acquire" else 2)
