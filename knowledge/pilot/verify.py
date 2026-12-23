"""Isolated two-user test. Only synthetic source material enters the model."""

import argparse
import asyncio
import json
import secrets
import sys
import unittest
from dataclasses import replace
from functools import partial
from hashlib import sha256
from io import BytesIO
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "backend"))

import httpx
import psycopg
from addp_common.auth import AuthorizationContext
from addp_common.client.inference import SCHEMA_VERSION, InferenceClient
from fixtures import database, docreader, local_server, setup_search, storage
from flow import Document, Knowledge
from reader import read_pdf
from search import SearchIndex

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "weknora"))
from verify_reader import sample_pdf

DOC = Document(1, 7, 23, 41)
OBJECT = "reservoir/manual.pdf"
MODEL = "paraphrase-multilingual-MiniLM-L12-v2"


class SourceFixture:
    """Only this test owner has S3 access. Keep the read and management decisions separate."""

    def __init__(self, s3):
        self.s3 = s3
        self.readers = {101}
        self.editors = {101}
        self.protected = False
        self.reads = 0

    def put(self, data):
        receipt = self.s3.put_object(
            "business", OBJECT, BytesIO(data), len(data), content_type="application/pdf"
        )
        self.etag, self.digest = receipt.etag, sha256(data).hexdigest()

    def original(self):
        obj = self.s3.get_object("business", OBJECT)
        try:
            return obj.read()
        finally:
            obj.close()
            obj.release_conn()


class Session:
    def __init__(self, source, principal, tenant=1):
        self.source = source
        self.user = AuthorizationContext(principal_id=principal, tenant_id=tenant)

    async def require_unlink(self, doc):
        if self.user.principal_id not in self.source.editors or doc.library not in (7, 8):
            raise PermissionError

    async def require_library(self, doc, operation):
        if doc.library not in (7, 8):
            raise PermissionError
        if operation == "index":
            await self.require_unlink(doc)

    async def current_digest(self, doc, operation):
        # The second principal has metadata only until granted content access.
        if (
            doc not in (DOC, replace(DOC, library=8))
            or self.user.principal_id not in self.source.readers
            or self.source.protected
        ):
            raise PermissionError
        if operation == "index":
            await self.require_unlink(doc)
        if self.source.s3.stat_object("business", OBJECT).etag != self.source.etag:
            raise PermissionError("unobserved source version")
        return self.source.digest

    async def read(self, doc, operation="read"):
        await self.current_digest(doc, operation)
        self.source.reads += 1
        return self.source.original()


class LocalModel:
    """Test discovery and service identity with real, offline transformer inference."""

    def __init__(self, model):
        from transformers import AutoModel, AutoTokenizer

        self.tokenizer = AutoTokenizer.from_pretrained(model, local_files_only=True)
        self.model = AutoModel.from_pretrained(model, local_files_only=True).eval()
        self.calls = 0
        self.version = 1
        self.test_identity = secrets.token_hex(20)

    async def token(self, tenant):
        if tenant != DOC.tenant:
            raise PermissionError
        return self.test_identity

    def transport(self, request):
        if request.headers["Authorization"] != "Bearer " + self.test_identity:
            raise PermissionError
        if request.method == "GET" and request.url.path == "/api/v1/system/runtime/engine-descriptors":
            return httpx.Response(
                200,
                json={
                    "total": 1,
                    "data": [
                        {
                            "engine_type": "inference_runtime",
                            "is_builtin": True,
                            "lifecycle_state": "active",
                            "capabilities": {
                                "schema_version": "engine.capabilities/v1",
                                "compute": {"inference": {"supported": True, "runtime_api": SCHEMA_VERSION}},
                            },
                            "runtime_endpoint": {"protocol": "https", "host": "model.invalid", "port": 443},
                        }
                    ],
                },
            )
        body = json.loads(request.content)
        if (
            request.method != "POST"
            or request.url.path != "/api/v1/inference/internal/embeddings"
            or body["tenant_id"] != DOC.tenant
            or body["model_profile_id"] != MODEL
        ):
            raise ValueError("unexpected inference request")
        self.calls += 1
        tokens = self.tokenizer(
            [v["text"] for v in body["inputs"]],
            return_tensors="pt",
            padding=True,
            truncation=True,
            max_length=128,
        )
        import torch

        with torch.inference_mode():
            hidden = self.model(**tokens).last_hidden_state
            mask = tokens["attention_mask"].unsqueeze(-1)
            pooled = (hidden * mask).sum(1) / mask.sum(1)
            vectors = torch.nn.functional.normalize(pooled, dim=1)
        return httpx.Response(
            200,
            json={
                "schema_version": SCHEMA_VERSION,
                "usage": {},
                "dimension": vectors.shape[1],
                "vectors": vectors.tolist(),
                "deployment_id": MODEL,
                "profile_version": self.version,
            },
        )


async def exercise(kb, source, model):
    test = unittest.TestCase()
    alice, bob = Session(source, 101), Session(source, 102)
    data = sample_pdf()
    source.put(data)
    question = "Which day should we check reservoir levels?"
    with test.assertRaises(PermissionError):
        await kb.link(bob, DOC)
    test.assertEqual((source.reads, model.calls), (0, 0))

    machine = Session(source, 101)
    machine.user = replace(machine.user, principal_type="service_principal")
    with test.assertRaises(PermissionError):
        await kb.link(machine, DOC)
    generation = await kb.link(alice, DOC)
    hits = await kb.search(alice, DOC, question)
    test.assertEqual(len(hits), 1)
    hit = hits[0]
    test.assertIn("Friday", hit.text)
    test.assertEqual((hit.page, len(hit.bbox)), (1, 4))
    test.assertEqual((await kb.open(alice, hit.citation))[0], data)
    test.assertEqual((source.reads, model.calls), (2, 2))
    print("PASS 01  PDF → DocReader → 384D → Meilisearch → page 1 and original bytes")

    before = (source.reads, model.calls)
    with patch.object(kb.index, "search", side_effect=AssertionError("unauthorized search")):
        test.assertEqual(await kb.search(bob, DOC, question), [])
        with test.assertRaises(PermissionError):
            await kb.open(bob, hit.citation)
        with test.assertRaises(PermissionError):
            await kb.search(Session(source, 101, 2), DOC, question)
        test.assertEqual(await kb.search(alice, replace(DOC, library=8), question), [])
    test.assertEqual(before, (source.reads, model.calls))
    print("PASS 02  metadata-only, wrong tenant and unrelated library cannot recall content")

    with patch.object(kb.index, "search", return_value=["unrelated_0"]), test.assertRaises(PermissionError):
        await kb.search(alice, DOC, question)
    with test.assertRaises(PermissionError):
        await kb.open(alice, replace(hit.citation, part=-1))

    source.readers.add(102)
    test.assertEqual((await kb.search(bob, DOC, question))[0], hit)
    test.assertEqual((await kb.open(bob, hit.citation))[0], data)
    with test.assertRaises(PermissionError):
        await kb.unlink(bob, DOC, generation)
    with test.assertRaises(PermissionError):
        await kb.link(bob, DOC)

    search = kb.index.search

    async def revoke_after_search(*args):
        result = await search(*args)
        test.assertTrue(result)
        source.readers.remove(102)
        return result

    with patch.object(kb.index, "search", revoke_after_search), test.assertRaises(PermissionError):
        await kb.search(bob, DOC, question)
    test.assertEqual(await kb.search(bob, DOC, question), [])
    with test.assertRaises(PermissionError):
        await kb.open(bob, hit.citation)

    async def revoke_on_open(doc):
        data = source.original()
        source.readers.remove(102)
        return data

    source.readers.add(102)
    with patch.object(bob, "read", revoke_on_open), test.assertRaises(PermissionError):
        await kb.open(bob, hit.citation)
    source.protected = True
    test.assertEqual(await kb.search(alice, DOC, question), [])
    with test.assertRaises(PermissionError):
        await kb.open(alice, hit.citation)
    source.protected = False
    model.version += 1
    with test.assertRaises(ValueError):
        await kb.search(alice, DOC, question)
    model.version -= 1
    print("PASS 03  grant, revoke during search, old citation, protection and model change")

    replacement = sample_pdf("Check the reservoir every Monday.")
    source.put(replacement)
    test.assertEqual(await kb.search(alice, DOC, question), [])
    with test.assertRaises(PermissionError):
        await kb.open(alice, hit.citation)
    current = await kb.link(alice, DOC, replacing=generation)
    with test.assertRaises(PermissionError):
        await kb.link(alice, DOC, replacing=generation)
    await kb.unlink(alice, DOC, generation)
    fresh = (await kb.search(alice, DOC, question))[0]
    test.assertIn("Monday", fresh.text)
    with test.assertRaises(PermissionError):
        await kb.open(alice, hit.citation)
    test.assertEqual((await kb.open(alice, fresh.citation))[0], replacement)
    print("PASS 04  replacement blocks old results, old citation and delayed unlink")

    other = replace(DOC, library=8)
    await kb.link(alice, other)
    await kb.unlink(alice, DOC, current)
    with patch.object(kb.index, "remove", side_effect=OSError("unavailable")), test.assertRaises(OSError):
        await kb.collect(DOC)
    test.assertEqual(await kb.search(alice, DOC, question), [])
    with test.assertRaises(PermissionError):
        await kb.open(alice, fresh.citation)
    await kb.collect(DOC)
    test.assertIn("Monday", (await kb.search(alice, other, question))[0].text)
    test.assertEqual(source.original(), replacement)
    test.assertEqual(
        [obj.object_name for obj in source.s3.list_objects("business", recursive=True)], [OBJECT]
    )
    print("PASS 05  unlink fails closed during cleanup outage, other library and original survive")

    write = kb.index.write

    async def detach_during_write(doc, pending, *args):
        await kb.unlink(alice, doc, pending)
        await kb.collect(DOC)
        await write(doc, pending, *args)

    with patch.object(kb.index, "write", detach_during_write), test.assertRaises(PermissionError):
        await kb.link(alice, DOC)
    await kb.collect(DOC)
    test.assertEqual(await kb.search(alice, DOC, question), [])
    test.assertEqual((await (await kb.db.execute("SELECT count(*) FROM pdf_generation")).fetchone())[0], 1)
    test.assertEqual(source.original(), replacement)
    print("PASS 06  late writer cannot publish after unlink")

    parse = kb.parser

    async def revoke_before_embedding(*args):
        parts = await parse(*args)
        source.readers.remove(101)
        return parts

    calls = model.calls
    with patch.object(kb, "parser", revoke_before_embedding), test.assertRaises(PermissionError):
        await kb.link(alice, DOC)
    test.assertEqual(model.calls, calls)
    source.readers.add(101)
    test.assertEqual(await kb.search(alice, DOC, question), [])

    async def revoke_before_publication(*args):
        await write(*args)
        source.readers.remove(101)

    with patch.object(kb.index, "write", revoke_before_publication), test.assertRaises(PermissionError):
        await kb.link(alice, DOC)
    source.readers.add(101)
    test.assertEqual(await kb.search(alice, DOC, question), [])
    await kb.collect(DOC)
    # Inspect physical search state independently of Knowledge's live authorization filter.
    response = await kb.index.client.post(
        kb.index.path + "/search", json={"q": "", "attributesToRetrieve": ["id", "library"]}
    )
    test.assertEqual([item["library"] for item in response.raise_for_status().json()["hits"]], [8])
    test.assertEqual(source.original(), replacement)
    print("PASS 07  pre-model and pre-publication revocation; only the second library remains indexed")

    with (
        patch.object(alice, "current_digest", side_effect=OSError("authority offline")),
        test.assertRaises(OSError),
    ):
        await kb.search(alice, other, question)
    citation = (await kb.search(alice, other, question))[0].citation
    with patch.object(alice, "read", return_value=data), test.assertRaises(PermissionError):
        await kb.open(alice, citation)
    with (
        patch.object(alice, "read", return_value=data),
        test.assertRaisesRegex(RuntimeError, "parser rejected document"),
    ):
        await kb.link(alice, DOC)
    test.assertEqual(await kb.search(alice, DOC, question), [])
    await kb.collect(DOC)
    test.assertEqual(source.original(), replacement)
    print("PASS 08  authority offline or unexpected original bytes cannot release content")


def pilot_reader(source, port):
    import os

    return (
        ["go", "test", "-mod=readonly", "-count=1", "-run", "^TestPilotPDF$", "./cmd/addp-reader"],
        source,
        dict(
            os.environ,
            GOWORK="off",
            GRPC_AUTH_TOKEN="",
            GRPC_TLS_ENABLED="false",
            ADDP_DOCREADER_ADDRESS=f"127.0.0.1:{port}",
        ),
    )


async def exercise_keyword(kb, source, admin):
    test = unittest.TestCase()
    alice, bob = Session(source, 101), Session(source, 102)
    data = sample_pdf()
    source.put(data)
    generation = await kb.link(alice, DOC)
    test.assertEqual(await kb.search(bob, DOC, "Friday"), [])
    source.readers.add(102)
    hits = await kb.search(bob, DOC, "Friday")
    test.assertEqual(len(hits), 1)
    hit = hits[0]
    test.assertEqual(hit.page, 1)
    test.assertIn("Friday", hit.text)
    test.assertEqual(await kb.search(bob, DOC, "Monday"), [])
    test.assertEqual((await kb.open(bob, hit.citation))[0], data)
    print("PASS 01  PDF → DocReader → keyword-only Meilisearch → page 1 and original bytes")
    # Enabling a userProvided embedder must not require vectors for existing
    # keyword-only documents, or for new ones after inference is turned off.
    await admin.submit("PATCH", "/settings", {"embedders": {"pdf": {"source": "userProvided", "dimensions": 2}}})
    test.assertEqual(await kb.search(bob, DOC, "Friday"), hits)
    old = generation
    generation = await kb.link(alice, DOC, replacing=old)
    await kb.collect(DOC)
    test.assertEqual(await kb.index.search(DOC, old, "Friday", None), [])
    hit = (await kb.search(bob, DOC, "Friday"))[0]
    test.assertEqual(hit.citation.generation, generation)
    print("PASS 02  text-only generations before and after enabling the embedder")
    source.readers.remove(102)
    with test.assertRaises(PermissionError):
        await kb.open(bob, hit.citation)
    source.protected = True
    test.assertEqual(await kb.search(alice, DOC, "Friday"), [])
    with test.assertRaises(PermissionError):
        await kb.open(alice, hit.citation)
    await kb.unlink(alice, DOC, generation)
    await kb.collect(DOC)
    test.assertEqual(await kb.index.search(DOC, generation, "Friday", None), [])
    test.assertEqual(source.original(), data)
    print("PASS 03  revocation, protection, index cleanup and original preservation")


async def run(args):
    model = LocalModel(args.model) if args.model else None
    key = secrets.token_hex(24)
    with (
        database(args.pg_bin) as db,
        storage(args.rustfs) as s3,
        docreader(args.source) as port,
        local_server(
            args.meili, ["--http-addr", "{address}", "--no-analytics"], MEILI_MASTER_KEY=key
        ) as address,
    ):
        index = await setup_search(address, key, model.model.config.hidden_size if model else 0)
        async with (
            await psycopg.AsyncConnection.connect(db.info.dsn, autocommit=True) as conn,
            index.client,
        ):
            reader = partial(read_pdf, *pilot_reader(args.source, port))
            if model is None:
                admin = SearchIndex("http://" + address, key, 0)
                async with admin.client:
                    await exercise_keyword(Knowledge(conn, reader, None, "", index), SourceFixture(s3), admin)
                return
            async with InferenceClient(
                "https://system.invalid", model, transport=httpx.MockTransport(model.transport)
            ) as inference:
                await exercise(Knowledge(conn, reader, inference, MODEL, index), SourceFixture(s3), model)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("source", "pg-bin", "rustfs", "meili"):
        parser.add_argument("--" + name, type=lambda p: Path(p).resolve(strict=True), required=True)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--model", type=lambda p: Path(p).resolve(strict=True))
    mode.add_argument("--keyword-only", action="store_true")
    asyncio.run(run(parser.parse_args()))
