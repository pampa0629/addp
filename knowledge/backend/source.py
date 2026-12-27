"""受控 Business 原件读取适配器。

Knowledge 只依赖 SourceReader。Manager 是一种可选适配器，未来 System/Business
Source 服务可以实现同一内部契约。适配器必须在每次读取时使用当前普通用户令牌，
由持有源访问能力的一方复核 Meta、System 和 Security 状态。
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Protocol

import httpx
from addp_common.client.manager import ManagerClient
from addp_common.httptrace.client import trace_transport

MAX_BYTES = 8 * 1024 * 1024


class SourceReader(Protocol):
    async def read(self, *, token: str, locator: str, storage_ref: str, source_format: str) -> bytes: ...


@dataclass(frozen=True)
class ManagerSourceReader:
    """现有 Manager storage-stream 的适配器。

    该类保留现有 Manager 的引擎复核和用户绑定流读取语义。Knowledge 访问层不再
    直接依赖 Manager 客户端，Manager 缺席时可替换成其他 SourceReader。
    """

    base_url: str

    async def read(self, *, token: str, locator: str, storage_ref: str, source_format: str) -> bytes:
        async with ManagerClient(self.base_url, user_token=token) as manager:
            engines = (await manager.get_engines())["data"]
            # locator 已由 Meta 生成并由调用方绑定到当前 DataItem。Manager 仍负责
            # 引擎类型和当前源权限的最终复核。
            engine_id = _locator_engine_id(locator)
            matches = [e for e in engines if type(e.get("id")) is int and e["id"] == engine_id]
            if len(matches) != 1 or matches[0].get("engine_type") != "rustfs":
                raise PermissionError
        return await _read_stream(self.base_url, token, locator, storage_ref, source_format)


@dataclass(frozen=True)
class InternalSourceReader:
    """System/Business Source 内部读取端点的适配器。

    端点必须把 token 作为当前普通用户凭据处理，并在实际打开前复核源授权、
    Security 保护投影和原件版本。Knowledge 不保存业务存储密钥，也不把响应缓存。
    """

    base_url: str
    path: str = "/api/v1/system/knowledge/source-stream"

    async def read(self, *, token: str, locator: str, storage_ref: str, source_format: str) -> bytes:
        return await _read_stream(self.base_url, token, locator, storage_ref, source_format, self.path)


class UnavailableSourceReader:
    async def read(self, *, token: str, locator: str, storage_ref: str, source_format: str) -> bytes:
        raise RuntimeError("No protected document source configured")


def _locator_engine_id(locator: str) -> int:
    prefix = "addp://engine/"
    if not locator.startswith(prefix):
        raise PermissionError
    rest = locator[len(prefix) :]
    value = rest.split("/", 1)[0]
    if not value.isdigit() or int(value) <= 0:
        raise PermissionError
    return int(value)


async def _read_stream(
    base_url: str, token: str, locator: str, storage_ref: str, source_format: str,
    path: str = "/api/v1/manager/storage-stream",
) -> bytes:
    if type(source_format) is not str or source_format not in {"pdf", "text", "markdown"}:
        raise PermissionError
    if not isinstance(locator, str) or not locator or not isinstance(storage_ref, str) or not storage_ref:
        raise PermissionError
    origin = base_url
    async with (
        httpx.AsyncClient(
            base_url=origin, transport=trace_transport(origin), trust_env=False, timeout=30
        ) as client,
        client.stream(
            "GET",
            path,
            params={"locator": locator, "storage_ref": storage_ref},
            headers={"Authorization": "Bearer " + token, "Accept-Encoding": "identity"},
        ) as response,
    ):
        response.raise_for_status()
        try:
            size = int(response.headers.get("content-length", "0"))
        except (TypeError, ValueError) as exc:
            raise PermissionError from exc
        if response.status_code != 200 or not 0 < size <= MAX_BYTES or "content-range" in response.headers:
            raise PermissionError
        data = bytearray()
        async for block in response.aiter_bytes(65536):
            if len(data) + len(block) > size:
                raise PermissionError
            data.extend(block)
        if len(data) != size:
            raise PermissionError
    body = bytes(data)
    # Meta's canonical format is the authority.  The source reference is only
    # a locator and must not become a second extension/MIME based registry.
    if source_format == "pdf":
        if not body.startswith(b"%PDF-"):
            raise PermissionError
    elif source_format in {"text", "markdown"}:
        # A Meta text fact cannot authorize a PDF response merely because the
        # PDF bytes are also valid UTF-8.  Reject the conflicting signature
        # before any parser or index boundary sees the response.
        if body.startswith(b"%PDF-"):
            raise PermissionError
        try:
            body.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise PermissionError from exc
    else:
        raise PermissionError
    return body
