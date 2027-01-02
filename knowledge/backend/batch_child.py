"""One leased keyword document on private pipes. No listener or user credentials."""

import asyncio
import sys

import psycopg
from addp_common.client.service_token import OAuthServiceTokenSource

from batch_document import prepare_from_executor
from main import Settings, configured_reader
from protection import ProjectionStore
from search import SearchIndex


async def publish(reader, writer, *, check_only=False):
    config = Settings.load()
    if not all(value.strip() for value in (
        config.secret, config.search_key, config.dsn, config.system_url, config.meta_url, config.search_url,
    )):
        raise RuntimeError("missing Knowledge worker configuration")
    if config.security_enabled and not config.security_url.strip():
        raise RuntimeError("missing protection endpoint")

    if config.reader or config.port:
        configured_reader(config)

    async def parse_pdf(*args):
        return await configured_reader(config)(*args)

    # Construct the same clients in preflight to check the service credential
    # and endpoints without requesting tokens, opening a DB or reading a file.
    async with OAuthServiceTokenSource(config.system_url, "addp-knowledge", config.secret) as tokens:
        index = SearchIndex(config.search_url, config.search_key, config.dimensions)
        async with index.client:
            if check_only:
                return
            async with await psycopg.AsyncConnection.connect(config.dsn, autocommit=True, connect_timeout=5) as db:
                await prepare_from_executor(
                    reader, writer, None, db=db, origin=config.system_url, tokens=tokens,
                    parser=parse_pdf, protection=ProjectionStore(db, config.security_url, tokens, config.security_enabled),
                    index=index, publish=True,
                )


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["--check"]:
            asyncio.run(publish(None, None, check_only=True))
        elif len(sys.argv) == 1:
            asyncio.run(publish(sys.stdin.buffer, sys.stdout.buffer))
        else:
            sys.exit(1)
    except Exception:
        # Never echo request bodies, lease material or external diagnostics.
        sys.exit(1)
