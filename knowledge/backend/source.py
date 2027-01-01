"""受控 Business 原件读取适配器。

Knowledge 只依赖 SourceReader。Manager 是一种可选适配器，未来 System/Business
Source 服务可以实现同一内部契约。适配器必须在每次读取时使用当前普通用户令牌，
由持有源访问能力的一方复核 Meta、System 和 Security 状态。
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Protocol

import httpx
from addp_common.httptrace.client import trace_transport

MAX_BYTES = 8 * 1024 * 1024


class SourceAuthorizationRequired(PermissionError):
    """The caller can see the catalog item but cannot read its source bytes.

    This distinction is intentionally kept at the SourceReader boundary.  The
    Knowledge service must not turn a source denial into a generic unavailable
    response, and it must never retry through another storage adapter.  A
    caller can use the stable error code to start the System data-read request
    flow once that public contract is available.
    """

    error_code = "source_authorization_required"


class SourceAuthorizationBoundaryChanged(PermissionError):
    """The catalog item's current source authorization boundary is stale.

    This is a per-document condition. A library search must hide that document
    and continue checking the other indexed documents instead of turning one
    stale authorization fact into an unavailable response for the whole
    library.
    """

    error_code = "authorization_boundary_changed"


class SourceReader(Protocol):
    async def read(self, *, token: str, locator: str, storage_ref: str, source_format: str) -> bytes: ...


@dataclass(frozen=True)
class ManagerSourceReader:
    """现有 Manager storage-stream 的适配器。

    Manager 的 storage-stream 是受控读取的唯一适配入口。它从 locator 解析当前
    Meta DataItem，复核租户、来源权限、保护状态和实际存储 Provider，并在打开
    内容前再次核验。Knowledge 不复制引擎注册表、连接信息或存储凭据，也不按
    ``engine_type`` 做本地白名单，从而复用 MinIO/RustFS object、NFS file 等
    已注册且具备内容读取能力的存储引擎。
    """

    base_url: str

    async def read(self, *, token: str, locator: str, storage_ref: str, source_format: str) -> bytes:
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
        if response.status_code in (401, 403):
            raise SourceAuthorizationRequired
        return await read_document_response(response, source_format)


async def read_document_response(response: httpx.Response, source_format: str) -> bytes:
    """Validate the complete bounded response for both online and leased reads."""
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
