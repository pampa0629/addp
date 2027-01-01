"""Meilisearch transport scoped to a single Knowledge-owned index."""

import asyncio
from datetime import datetime

import httpx


INDEX = "knowledge_pdf"


class IndexTaskFailed(RuntimeError):
    """Submission did not start, or a matching task reached failed or canceled."""


def _task(response, key, *, kind=None, enqueued=None, correlation=None):
    try:
        task = response.raise_for_status().json()
        if not isinstance(task, dict) or type(task.get(key)) is not int or task[key] < 0:
            raise ValueError
        if kind is not None:
            stamp = task.get("enqueuedAt")
            if (task.get("indexUid") != INDEX or task.get("type") != kind
                    or not isinstance(stamp, str) or datetime.fromisoformat(stamp).tzinfo is None
                    or (enqueued is not None and stamp != enqueued)
                    or (correlation is not None and task.get("customMetadata") != correlation)):
                raise ValueError
        return task
    except ValueError:
        raise RuntimeError("invalid index task identity") from None


class SearchIndex:
    def __init__(self, endpoint, key, dimensions):
        self.client = httpx.AsyncClient(
            base_url=endpoint, headers={"Authorization": "Bearer " + key}, trust_env=False, timeout=15
        )
        self.dimensions = dimensions
        self.path = "/indexes/" + INDEX

    async def submit(self, method, suffix, body, *, kind=None, correlation=None):
        params = {"customMetadata": correlation} if correlation is not None else None
        try:
            response = await self.client.request(method, self.path + suffix, params=params, json=body)
        except (httpx.ConnectError, httpx.ConnectTimeout, httpx.PoolTimeout) as exc:
            # Only the initial request failed before sending. The same errors
            # during polling must keep the original write unresolved.
            raise IndexTaskFailed("index connection unavailable") from exc
        task = _task(response, "taskUid", kind=kind)
        await self.wait(task["taskUid"], kind=kind, enqueued=task.get("enqueuedAt"), correlation=correlation)

    async def wait(self, uid, *, kind=None, enqueued=None, correlation=None):
        if type(uid) is not int or uid < 0:
            raise RuntimeError("invalid index task id")
        async with asyncio.timeout(30):
            while True:
                response = await self.client.get(f"/tasks/{uid}")
                receipt = _task(response, "uid", kind=kind, enqueued=enqueued, correlation=correlation)
                if receipt["uid"] != uid:
                    raise RuntimeError("index task id mismatch")
                status = receipt.get("status")
                if status == "succeeded":
                    return
                if status in ("failed", "canceled"):
                    raise IndexTaskFailed("index task did not succeed")
                if status not in ("enqueued", "processing"):
                    raise RuntimeError("unknown index task status")
                await asyncio.sleep(0.05)

    async def write(self, doc, generation, parts, vectors):
        if vectors is not None and len(vectors) != len(parts):
            raise IndexTaskFailed("missing document vectors")
        await self.submit(
            "POST",
            "/documents",
            [
                {
                    "id": f"{generation.hex}_{i}",
                    "tenant": doc.tenant,
                    "library": doc.library,
                    "engine": doc.engine,
                    "item": doc.item,
                    "generation": generation.hex,
                    "text": part["text"],
                    # userProvided requires an explicit opt-out, including on documents
                    # indexed before the embedder is configured.
                    "_vectors": {"pdf": vectors[i] if vectors is not None else None},
                }
                for i, part in enumerate(parts)
            ],
            kind="documentAdditionOrUpdate",
            correlation=str(generation),
        )

    async def search(self, doc, generation, query, vector):
        # All interpolated values have been checked as positive integers or database UUIDs.
        scoped = (
            f"tenant = {doc.tenant} AND library = {doc.library} AND engine = {doc.engine} "
            f'AND item = {doc.item} AND generation = "{generation.hex}"'
        )
        body = {"q": query, "filter": scoped, "attributesToRetrieve": ["id"], "limit": 5}
        if vector is not None:
            body.update(vector=vector, hybrid={"semanticRatio": 0.65, "embedder": "pdf"})
        response = await self.client.post(self.path + "/search", json=body)
        return [row["id"] for row in response.raise_for_status().json()["hits"]]

    async def search_library(self, tenant, library, query, limit=20, offset=0):
        """Search all indexed generations in one tenant library.

        Candidate IDs are revalidated against the Knowledge database and the
        current source grant by the caller before any passage is returned.
        """
        if any(type(value) is not int or value <= 0 for value in (tenant, library, limit)):
            raise ValueError("invalid library search scope")
        if limit > 20:
            raise ValueError("library search limit exceeded")
        if type(offset) is not int or offset < 0:
            raise ValueError("invalid library search offset")
        body = {
            "q": query,
            "filter": f"tenant = {tenant} AND library = {library}",
            "attributesToRetrieve": ["id"],
            "limit": limit,
            "offset": offset,
        }
        response = await self.client.post(self.path + "/search", json=body)
        return [row["id"] for row in response.raise_for_status().json()["hits"]]

    async def search_tenant(self, tenant, query, limit=20, offset=0):
        """Search all indexed generations in one tenant.

        The Knowledge service rechecks library membership, Meta visibility,
        Security projection and active generation state before returning any
        passage. This method only performs candidate discovery in Meilisearch.
        """
        if type(tenant) is not int or tenant <= 0:
            raise ValueError("invalid tenant search scope")
        if type(limit) is not int or limit <= 0 or limit > 20:
            raise ValueError("tenant search limit exceeded")
        if type(offset) is not int or offset < 0:
            raise ValueError("invalid tenant search offset")
        body = {
            "q": query,
            "filter": f"tenant = {tenant}",
            "attributesToRetrieve": ["id"],
            "limit": limit,
            "offset": offset,
        }
        response = await self.client.post(self.path + "/search", json=body)
        return [row["id"] for row in response.raise_for_status().json()["hits"]]

    async def remove(self, generation):
        await self.submit("POST", "/documents/delete", {"filter": f'generation = "{generation.hex}"'},
                          kind="documentDeletion", correlation=str(generation))
