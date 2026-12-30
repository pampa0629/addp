"""Meilisearch transport scoped to a single Knowledge-owned index."""

import asyncio

import httpx


INDEX = "knowledge_pdf"


class SearchIndex:
    def __init__(self, endpoint, key, dimensions):
        self.client = httpx.AsyncClient(
            base_url=endpoint, headers={"Authorization": "Bearer " + key}, trust_env=False, timeout=15
        )
        self.dimensions = dimensions
        self.path = "/indexes/" + INDEX

    async def submit(self, method, suffix, body):
        task = (await self.client.request(method, self.path + suffix, json=body)).raise_for_status().json()
        await self.wait(task["taskUid"])

    async def wait(self, uid):
        async with asyncio.timeout(30):
            while True:
                receipt = (await self.client.get(f"/tasks/{uid}")).raise_for_status().json()
                if receipt["status"] == "succeeded":
                    return
                if receipt["status"] not in ("enqueued", "processing"):
                    raise RuntimeError(f"index task {uid} failed")
                await asyncio.sleep(0.05)

    async def write(self, doc, generation, parts, vectors):
        if vectors is not None and len(vectors) != len(parts):
            raise ValueError("missing document vectors")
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
        await self.submit("POST", "/documents/delete", {"filter": f'generation = "{generation.hex}"'})
