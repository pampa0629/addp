"""Library search keeps source checks ahead of plaintext loading.

These tests use only in-memory doubles. They protect the request-bound access
boundary without starting services or reading a business object.
"""

import unittest
from uuid import uuid4

from addp_common.auth import AuthorizationContext
from flow import Knowledge
from source import SourceAuthorizationBoundaryChanged


class _Result:
    def __init__(self, row=None, rows=()):
        self._row = row
        self._rows = rows

    async def fetchone(self):
        return self._row

    async def fetchall(self):
        return list(self._rows)


class _Database:
    autocommit = True

    def __init__(self, generation, document_parts, extra_generations=(), retire_on_active_check=False):
        self.blobs = {}
        self.generations = [(generation, document_parts)] + list(extra_generations)
        self.statements = []
        self.parameters = []
        self.retire_on_active_check = retire_on_active_check

    async def execute(self, statement, params=()):
        self.statements.append(statement)
        self.parameters.append(params)
        if statement.startswith("SELECT generation,engine,item,git_blob,source_format FROM pdf_generation"):
            requested = set(params[2:])
            return _Result(
                rows=tuple(
                    (generation, 4, 7 + index, self.blobs.get(generation), "pdf")
                    for index, (generation, _) in enumerate(self.generations)
                    if generation in requested
                )
            )
        if statement.startswith("SELECT parts FROM pdf_generation"):
            generation = params[-1]
            for current, parts in self.generations:
                if current == generation:
                    return _Result((parts,))
            return _Result()
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            if self.retire_on_active_check:
                self.retire_on_active_check = False
                return _Result()
            return _Result((1,))
        raise AssertionError(f"unexpected SQL: {statement}")


class _Index:
    def __init__(self, candidates, pages=None):
        self.candidates = candidates
        self.pages = pages
        self.calls = []

    async def search_library(self, tenant, library, query, limit=20, offset=0):
        self.calls.append((tenant, library, query, limit, offset))
        if self.pages is not None:
            return list(self.pages.get(offset, ()))
        return list(self.candidates) if offset == 0 else []


class _Access:
    def __init__(self, digest, fail_after=None):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.digest = digest
        self.calls = 0
        self.fail_after = fail_after
        self.source_checks = 0

    async def authorize_document(self, doc, allowed_formats):
        self.calls += 1
        if self.fail_after is not None and self.calls > self.fail_after:
            raise PermissionError("source revoked")
        return "pdf"

    async def check_source_read(self, doc, source_format):
        self.source_checks += 1
        return None

    async def current_digest(self, doc, operation):
        self.calls += 1
        if self.fail_after is not None and self.calls > self.fail_after:
            raise PermissionError("source revoked")
        return self.digest

    async def require_library(self, doc, operation):
        return None


class _SelectiveAccess(_Access):
    def __init__(self, digest, denied_items=()):
        super().__init__(digest)
        self.denied_items = set(denied_items)

    async def authorize_document(self, doc, allowed_formats):
        self.calls += 1
        if doc.item in self.denied_items:
            raise PermissionError("source revoked")
        return "pdf"


class _MembershipRevokedAccess(_Access):
    """The library membership disappears between candidate and delivery checks."""

    def __init__(self, digest):
        super().__init__(digest)
        self.library_checks = 0

    async def require_library(self, doc, operation):
        self.library_checks += 1
        if self.library_checks > 2:
            raise PermissionError("library membership revoked")

    async def authorize_document(self, doc, allowed_formats):
        # Mirror RequestAccess.authorize_document, which rechecks membership
        # before consulting Meta for each candidate and again before delivery.
        await self.require_library(doc, "read")
        return await super().authorize_document(doc, allowed_formats)


class _DeniedMembershipAccess(_Access):
    async def require_library(self, doc, operation):
        raise PermissionError("library membership missing")


def _parts():
    return [{"text": "protected text", "location": {"page": 1, "bbox": [0, 0, 1, 1]}}]


class TestLibrarySearchContract(unittest.IsolatedAsyncioTestCase):
    async def test_search_forwards_requested_limit_and_offset(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(
            access, 1, 9, "missing", limit=3, offset=40
        )

        self.assertEqual(hits, [])
        self.assertEqual(index.calls, [(1, 9, "missing", 3, 40)])

    async def test_search_rejects_invalid_pagination(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([])
        access = _Access("a" * 64)
        service = Knowledge(db, None, None, "", index)

        with self.assertRaises(ValueError):
            await service.search_library(access, 1, 9, "query", limit=0)
        with self.assertRaises(ValueError):
            await service.search_library(access, 1, 9, "query", offset=-1)

    async def test_no_candidates_does_not_load_plaintext_parts(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "missing")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 0)
        self.assertFalse(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_missing_library_membership_is_rejected_before_index_search(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _DeniedMembershipAccess("a" * 64)

        with self.assertRaises(PermissionError):
            await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(index.calls, [])
        self.assertEqual(db.statements, [])

    async def test_revoked_candidate_is_rejected_before_parts_load(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64, fail_after=0)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 1)
        self.assertFalse(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_revocation_after_parts_load_filters_delivery(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64, fail_after=1)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 2)
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)

    async def test_malformed_generation_parts_are_skipped_fail_closed(self):
        generation = uuid4()
        db = _Database(generation, None)
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 1)

    async def test_empty_part_text_is_skipped_fail_closed(self):
        generation = uuid4()
        db = _Database(generation, [{"text": "  ", "location": {"page": 1}}])
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])

    async def test_malformed_citation_shape_is_skipped_fail_closed(self):
        generation = uuid4()
        db = _Database(
            generation,
            [{"text": "protected text", "location": {"page": 1, "bbox": [0, 0, 2, 1]}}],
        )
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])

    async def test_authorized_candidate_loads_parts_once(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].text, "protected text")
        self.assertEqual(access.calls, 2)
        self.assertEqual(access.source_checks, 2)
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)

    async def test_source_revoke_after_candidate_load_filters_delivery(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        async def revoke_after_candidate(doc, source_format):
            access.source_checks += 1
            if access.source_checks > 1:
                raise PermissionError("source revoked")

        access.check_source_read = revoke_after_candidate
        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.source_checks, 2)

    async def test_git_unbound_changed_and_changed_during_search_skip_only_stale_hits(self):
        for stored, probes, loads in ((None, ["b"], 1), ("a", ["b"], 1), ("a", ["a", "b"], 2)):
            with self.subTest(stored=stored, probes=probes):
                stale, valid = uuid4(), uuid4()
                db = _Database(stale, _parts(), ((valid, _parts()),))
                db.blobs[stale] = stored
                index = _Index([f"{stale.hex}_0", f"{valid.hex}_0"])
                access = _Access("a" * 64)
                versions = iter(probes)

                async def check_source_read(doc, source_format):
                    return next(versions) if doc.item == 7 else None

                access.check_source_read = check_source_read
                page = await Knowledge(db, None, None, "", index).search_library_page(access, 1, 9, "query")
                self.assertTrue(page.stale_index)
                self.assertEqual([hit.citation.generation for hit in page.hits], [valid])
                self.assertEqual(sum(q.startswith("SELECT parts ") for q in db.statements), loads)

    async def test_stale_source_boundary_skips_one_document_and_keeps_other_hits(self):
        stale = uuid4()
        authorized = uuid4()
        db = _Database(stale, _parts(), ((authorized, _parts()),))
        index = _Index([f"{stale.hex}_0", f"{authorized.hex}_0"])
        access = _Access("a" * 64)

        async def check_source_read(doc, source_format):
            access.source_checks += 1
            if doc.item == 7:
                raise SourceAuthorizationBoundaryChanged

        access.check_source_read = check_source_read
        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].citation.generation, authorized)

    async def test_all_stale_source_boundaries_return_empty_without_unavailable_error(self):
        first = uuid4()
        second = uuid4()
        db = _Database(first, _parts(), ((second, _parts()),))
        index = _Index([f"{first.hex}_0", f"{second.hex}_0"])
        access = _Access("a" * 64)

        async def check_source_read(doc, source_format):
            access.source_checks += 1
            raise SourceAuthorizationBoundaryChanged

        access.check_source_read = check_source_read
        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.source_checks, 2)
        self.assertFalse(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_library_search_fetches_only_index_candidates_from_database(self):
        generation = uuid4()
        unrelated = uuid4()
        db = _Database(generation, _parts(), ((unrelated, _parts()),))
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        lookup_index = next(
            index for index, statement in enumerate(db.statements)
            if statement.startswith("SELECT generation,engine,item,git_blob,source_format")
        )
        # The query is parameterized per Meilisearch page.  It must not scan
        # unrelated active generations in the same library.
        self.assertIn("generation IN (%s)", db.statements[lookup_index])
        self.assertEqual(db.parameters[lookup_index][2:], (generation,))

    async def test_library_search_does_not_reopen_original_source(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        async def unexpected_source_read(*args, **kwargs):
            raise AssertionError("library search must use Meta authorization without source reads")

        access.current_digest = unexpected_source_read
        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(len(hits), 1)

    async def test_revoked_page_is_skipped_and_later_authorized_page_is_loaded(self):
        revoked = uuid4()
        authorized = uuid4()
        db = _Database(revoked, _parts(), ((authorized, _parts()),))
        index = _Index(
            [],
            pages={
                0: [f"{revoked.hex}_0"] + [f"stale-{index}_0" for index in range(19)],
                20: [f"{authorized.hex}_0"],
            },
        )
        access = _SelectiveAccess("a" * 64, denied_items=(7,))

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].citation.generation, authorized)
        self.assertEqual([call[-1] for call in index.calls], [0, 20])
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)

    async def test_retired_generation_is_filtered_before_delivery(self):
        generation = uuid4()
        db = _Database(generation, _parts(), retire_on_active_check=True)
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)

    async def test_library_search_page_reports_cursor_position_until_index_is_exhausted(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([], pages={0: [f"{generation.hex}_0"], 1: []})
        access = _Access("a" * 64)
        service = Knowledge(db, None, None, "", index)

        first = await service.search_library_page(access, 1, 9, "query", limit=1)
        self.assertEqual(len(first.hits), 1)
        self.assertEqual(first.next_offset, 1)
        self.assertFalse(first.exhausted)

        second = await service.search_library_page(access, 1, 9, "query", limit=1, offset=first.next_offset)
        self.assertEqual(second.hits, [])
        self.assertEqual(second.next_offset, 1)
        self.assertTrue(second.exhausted)
        self.assertEqual([call[-1] for call in index.calls], [0, 1])

    async def test_library_search_page_empty_index_is_exhausted(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([], pages={0: []})
        access = _Access("a" * 64)

        page = await Knowledge(db, None, None, "", index).search_library_page(
            access, 1, 9, "missing", limit=5
        )

        self.assertEqual(page.hits, [])
        self.assertEqual(page.next_offset, 0)
        self.assertTrue(page.exhausted)

    async def test_library_membership_revocation_filters_loaded_candidate_before_delivery(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _MembershipRevokedAccess("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.library_checks, 3)
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)


if __name__ == "__main__":
    unittest.main()
