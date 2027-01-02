"""One leased keyword document on private pipes. No listener or user credentials."""

import asyncio
import sys

import psycopg
from addp_common.client.service_token import OAuthServiceTokenSource

from batch_document import prepare_from_executor
from main import Settings, configured_reader
from protection import ProjectionStore
from search import SearchIndex


async def publish(reader, writer):
    config = Settings.load()
    if not config.secret or not config.search_key or not config.dsn or not config.system_url or not config.search_url:
        raise RuntimeError("missing Knowledge worker configuration")
    if config.security_enabled and not config.security_url:
        raise RuntimeError("missing protection endpoint")

    async def parse_pdf(*args):
        return await configured_reader(config)(*args)

    async with (
        await psycopg.AsyncConnection.connect(config.dsn, autocommit=True, connect_timeout=5) as db,
        OAuthServiceTokenSource(config.system_url, "addp-knowledge", config.secret) as tokens,
    ):
        index = SearchIndex(config.search_url, config.search_key, config.dimensions)
        async with index.client:
            await prepare_from_executor(
                reader, writer, None, db=db, origin=config.system_url, tokens=tokens,
                parser=parse_pdf, protection=ProjectionStore(db, config.security_url, tokens, config.security_enabled),
                index=index, publish=True,
            )


if __name__ == "__main__":
    try:
        asyncio.run(publish(sys.stdin.buffer, sys.stdout.buffer))
    except Exception:
        # Never echo request bodies, lease material or external diagnostics.
        sys.exit(1)
