"""Document lists hide generations without current Security evidence."""

import unittest
from types import SimpleNamespace
from unittest.mock import patch
from uuid import uuid4

from addp_common.auth import AuthorizationContext
from main import documents


class _Result:
    def __init__(self, row=None, rows=()):
        self.row = row
        self.rows = list(rows)

    async def fetchone(self):
        return self.row

    async def fetchall(self):
        return self.rows


class _Database:
    def __init__(self, owner=21):
        self.owner = owner
        self.calls = []

    async def execute(self, statement, params=()):
        statement = statement.strip()
        self.calls.append((statement, params))
        if statement.startswith("SELECT owner_membership FROM library"):
            return _Result((self.owner,))
        if statement.startswith("SELECT g.engine,g.item,generation,g.state,d.directory,d.name"):
            return _Result(rows=((4, 7, uuid4(), "active", None, None),))
        raise AssertionError(statement)


class _Meta:
    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def get(self, path):
        raise AssertionError(f"single item lookup should not be used: {path}")

    async def get_items_by_ids(self, item_ids):
        assert item_ids == [7]
        return [{
            "id": 7,
            "tenant_id": 1,
            "engine_id": 4,
            "item_type": "object",
            "full_name": "business/manual.pdf",
            "attributes": {"item": {"format": "pdf", "data_type": "document", "layout": "single"}},
        }]


class _Access:
    def __init__(self, owner=21):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.settings = SimpleNamespace(secret="secret", search_key="key", meta_url="https://meta.invalid")
        self._token = "token"
        self.db = _Database(owner)
        self.protection = SimpleNamespace(enabled=True)
        self.protection_checks = 0
        self.verified_generations = []

    async def library(self, library, write):
        return None

    async def require_permission(self, permission):
        return None

    async def require_protected_generation(self, doc, generation):
        self.protection_checks += 1
        self.verified_generations.append(generation)
        if self.protection_checks >= 2:
            raise PermissionError("protected generation projection is withdrawn")


class TestDocumentListProtectionContract(unittest.IsolatedAsyncioTestCase):
    async def test_withdrawn_projection_is_omitted(self):
        access = _Access()
        with patch("main.MetaClient", return_value=_Meta()):
            page = await documents(9, SimpleNamespace(access=access), limit=20)

        self.assertEqual(page.data, [])
        self.assertEqual(access.protection_checks, 2)


    async def test_filters_are_bound_to_database_query_and_meta_format(self):
        access = _Access()
        with patch("main.MetaClient", return_value=_Meta()):
            page = await documents(9, SimpleNamespace(access=access), limit=20, status="active", format="pdf")

        self.assertEqual(page.data, [])
        generation_calls = [params for statement, params in access.db.calls if statement.startswith("SELECT g.engine,g.item,generation,g.state")]
        self.assertEqual(generation_calls[0][2], ["active"])
        self.assertEqual(generation_calls[0][3:5], ("pdf", "pdf"))

    async def test_non_owner_uses_internal_generation_binding(self):
        access = _Access(owner=99)
        with patch("main.MetaClient", return_value=_Meta()):
            page = await documents(9, SimpleNamespace(access=access), limit=20)

        self.assertEqual(page.data, [])
        self.assertEqual(access.protection_checks, 2)
        self.assertTrue(all(generation is not None for generation in access.verified_generations))


if __name__ == "__main__":
    unittest.main()
