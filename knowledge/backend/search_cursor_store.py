"""Infra-backed state store for Knowledge search continuation cursors."""

from __future__ import annotations

from datetime import datetime, timezone
from typing import Any

from psycopg.types.json import Jsonb

from search_cursor import SearchCursor


class PostgresSearchCursorStateStore:
    """Persist opaque cursor state in the private Knowledge PostgreSQL schema.

    The connection is the request-scoped async connection already owned by
    Knowledge.  The table stores a random handle and validated technical state
    only.  It never receives a query string, document text, token or grant.
    """

    def __init__(self, db: Any) -> None:
        self.db = db

    async def put(self, handle: bytes, cursor: SearchCursor) -> None:
        expires_at = datetime.fromtimestamp(cursor.expires_at, timezone.utc)
        await self.db.execute(
            """
            INSERT INTO knowledge_search_cursor(handle, state, expires_at)
            VALUES (%s, %s, %s)
            ON CONFLICT (handle) DO UPDATE SET
                state = EXCLUDED.state,
                expires_at = EXCLUDED.expires_at
            """,
            (handle, Jsonb(cursor.to_record()), expires_at),
        )

    async def get(self, handle: bytes) -> SearchCursor | None:
        row = await (
            await self.db.execute(
                """
                SELECT state
                FROM knowledge_search_cursor
                WHERE handle=%s AND expires_at > clock_timestamp()
                """,
                (handle,),
            )
        ).fetchone()
        if row is None:
            await self.delete(handle)
            return None
        return SearchCursor.from_record(row[0])

    async def delete(self, handle: bytes) -> None:
        await self.db.execute("DELETE FROM knowledge_search_cursor WHERE handle=%s", (handle,))

    async def purge_expired(self, *, limit: int = 1000) -> int:
        if type(limit) is not int or not 1 <= limit <= 10000:
            raise ValueError("search cursor purge limit is invalid")
        result = await self.db.execute(
            """
            DELETE FROM knowledge_search_cursor
            WHERE handle IN (
                SELECT handle FROM knowledge_search_cursor
                WHERE expires_at <= clock_timestamp()
                ORDER BY expires_at
                LIMIT %s
            )
            """,
            (limit,),
        )
        return result.rowcount
