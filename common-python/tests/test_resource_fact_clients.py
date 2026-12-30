import asyncio

from addp_common.client.manager import ManagerClient
from addp_common.client.meta import MetaClient


async def _assert_manager_search_unwraps_canonical_data(monkeypatch):
    client = ManagerClient(base_url="http://manager")

    async def fake_get(path, params=None):
        assert path == "/api/v1/manager/search"
        assert "tenant_id" not in params and "page" not in params
        assert params["engine_id"] == 8
        return {"data": {"exhausted": True, "page_size": 5, "results": [{"locator": "addp://fact"}]}}

    monkeypatch.setattr(client, "get", fake_get)
    try:
        result = await client.search(q="roads", engine_id=8, page_size=5)
    finally:
        await client.close()

    assert result == {"exhausted": True, "page_size": 5, "results": [{"locator": "addp://fact"}]}


def test_manager_search_unwraps_canonical_data(monkeypatch):
    asyncio.run(_assert_manager_search_unwraps_canonical_data(monkeypatch))


async def _assert_manager_reads_resource_facts(monkeypatch):
    client = ManagerClient(base_url="http://manager")

    async def fake_get(path, params=None):
        assert path == "/api/v1/manager/resource-facts"
        assert params == {"locator": "addp://fact"}
        return {
            "locator": "addp://fact",
            "source_engine_type": "mongodb",
            "fields": [{"name": "activity.name", "type": "string"}],
        }

    monkeypatch.setattr(client, "get", fake_get)
    try:
        result = await client.get_resource_facts("addp://fact")
    finally:
        await client.close()

    assert result["source_engine_type"] == "mongodb"
    assert result["fields"] == [{"name": "activity.name", "type": "string"}]


def test_manager_reads_resource_facts(monkeypatch):
    asyncio.run(_assert_manager_reads_resource_facts(monkeypatch))


async def _assert_meta_client_reads_resource_ancestors(monkeypatch):
    client = MetaClient(base_url="http://meta")

    async def fake_get(path, params=None):
        assert path == "/api/v1/meta/resource-tree/8/ancestors"
        assert params == {"locator": "addp://fact"}
        return {"target_locator": "addp://fact", "ancestors": []}

    monkeypatch.setattr(client, "get", fake_get)
    try:
        result = await client.get_resource_tree_ancestors(8, "addp://fact")
    finally:
        await client.close()

    assert result["target_locator"] == "addp://fact"


def test_meta_client_reads_resource_ancestors(monkeypatch):
    asyncio.run(_assert_meta_client_reads_resource_ancestors(monkeypatch))


async def _assert_meta_client_reads_resource_children(monkeypatch):
    client = MetaClient(base_url="http://meta")

    async def fake_get(path, params=None):
        assert path == "/api/v1/meta/resource-tree/11/node"
        assert params == {"locator": "addp://engine/11/path/Outdoor?type=database&node_id=276"}
        return {"locator": params["locator"], "children": []}

    monkeypatch.setattr(client, "get", fake_get)
    try:
        result = await client.get_resource_tree_node(
            11,
            "addp://engine/11/path/Outdoor?type=database&node_id=276",
        )
    finally:
        await client.close()

    assert result["children"] == []


def test_meta_client_reads_resource_children(monkeypatch):
    asyncio.run(_assert_meta_client_reads_resource_children(monkeypatch))


async def _assert_meta_client_reads_item_batch(monkeypatch):
    client = MetaClient(base_url="http://meta")

    async def fake_post(path, json=None, **kwargs):
        assert path == "/api/v1/meta/items/batch"
        assert json == {"item_ids": [7, 9]}
        return [{"id": 7}, {"id": 9}]

    monkeypatch.setattr(client, "post", fake_post)
    try:
        result = await client.get_items_by_ids([7, 9])
    finally:
        await client.close()

    assert [item["id"] for item in result] == [7, 9]


def test_meta_client_reads_item_batch(monkeypatch):
    asyncio.run(_assert_meta_client_reads_item_batch(monkeypatch))
