"""Knowledge API and optional independently authorized Git synchronization."""

import base64
import hashlib
import hmac
import json
import os
from contextlib import AsyncExitStack, asynccontextmanager
from dataclasses import dataclass, field
from datetime import datetime
from functools import partial
from pathlib import Path
from typing import Annotated, Literal
from uuid import UUID

import httpx
import psycopg
from access import RequestAccess, authenticate, document_target, pdf_target, require_library_member, text_target, visible_meta_items
from addp_common import live_response
from addp_common.client.inference import InferenceClient, InferenceError
from addp_common.client.meta import MetaClient
from addp_common.client.service_token import OAuthServiceTokenSource, ServiceTokenError
from addp_common.httpmetrics.server import HTTPObservationMiddleware
from addp_common.httptrace.client import trace_transport
from authorization_permissions_generated import (
    KNOWLEDGE_LIBRARY_CREATE,
    KNOWLEDGE_LIBRARY_READ,
    KNOWLEDGE_LIBRARY_UPDATE,
)
from fastapi import APIRouter, Depends, FastAPI, Request, Response
from fastapi import Query as QueryParam
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from fastapi.security import HTTPAuthorizationCredentials, HTTPBearer
from flow import Citation, Document, Knowledge, SourceVersionChanged
from search_cursor import (
    AsyncSearchCursorCodec,
    SearchCursorChanged,
    SearchCursorContext,
    SearchCursorError,
    SearchCursorExpired,
)
from search_cursor_store import PostgresSearchCursorStateStore
from background_indexing import available_executor
from batch_admission import admit_batch
from batch_ingest import BatchPlan, BatchSource, build_batch_plan, normalize_relative_path
from batch_store import BatchStore
from batch_worker import BatchWorkerConflict
from pydantic import BaseModel, ConfigDict, Field, StringConstraints, model_validator
from reader import read_pdf
from source import (
    InternalSourceReader,
    ManagerSourceReader,
    SourceAuthorizationRequired,
    UnavailableSourceReader,
)
from protection import ProjectionStore
from git_sync import git_sync_worker
from registry import readiness, registered
from search import SearchIndex


@dataclass(frozen=True)
class Settings:
    system_url: str
    meta_url: str
    manager_url: str
    security_url: str
    security_enabled: bool
    source_url: str
    dsn: str = field(repr=False)
    profile: str
    dimensions: int
    search_url: str
    search_key: str = field(repr=False)
    secret: str = field(repr=False)
    reader: str
    port: int

    @classmethod
    def load(cls):
        env = os.environ
        return cls(
            env["SYSTEM_URL"],
            env["META_URL"],
            env.get("MANAGER_URL", ""),
            env.get("KNOWLEDGE_SECURITY_URL", ""),
            env.get("KNOWLEDGE_SECURITY_ENABLED", "").strip().lower() in {"1", "true", "yes"},
            env.get("KNOWLEDGE_SOURCE_URL", ""),
            env["KNOWLEDGE_DSN"],
            env.get("KNOWLEDGE_MODEL_PROFILE", "").strip(),
            int(env.get("KNOWLEDGE_DIMENSIONS", "0")),
            env["MEILISEARCH_URL"],
            env["KNOWLEDGE_SEARCH_KEY"],
            env.get("KNOWLEDGE_SERVICE_CLIENT_SECRET", ""),
            env.get("KNOWLEDGE_READER", ""),
            int(env.get("KNOWLEDGE_DOCREADER_PORT", "0")),
        )


def configured_reader(config):
    binary = Path(config.reader)
    if (
        not binary.is_absolute()
        or not binary.is_file()
        or not os.access(binary, os.X_OK)
        or not 1 <= config.port <= 65535
    ):
        raise RuntimeError("missing PDF reader")
    return partial(
        read_pdf,
        [str(binary)],
        str(binary.parent),
        {
            "ADDP_DOCREADER_ADDRESS": f"127.0.0.1:{config.port}",
            "GRPC_TLS_ENABLED": "false",
            "GRPC_AUTH_TOKEN": os.getenv("GRPC_AUTH_TOKEN", ""),
        },
    )


@asynccontextmanager
async def lifespan(app):
    config = Settings.load()
    backend_port = os.getenv("KNOWLEDGE_BACKEND_PORT")
    if (
        ((config.profile or backend_port is not None) and not config.secret)
        or (config.profile and config.dimensions <= 0)
        or (not config.profile and config.dimensions != 0)
        or not config.search_key
        or not config.dsn
    ):
        raise RuntimeError("missing Knowledge dependencies")
    app.state.settings = config
    app.state.parser = None
    if config.security_enabled and (not config.security_url or not config.secret):
        raise RuntimeError("Knowledge Security protection requires Security URL and service secret")
    if config.manager_url:
        app.state.source_reader = ManagerSourceReader(config.manager_url)
    elif config.source_url:
        app.state.source_reader = InternalSourceReader(config.source_url)
    else:
        app.state.source_reader = UnavailableSourceReader()
    if config.manager_url or config.source_url:
        app.state.parser = configured_reader(config)
    async with AsyncExitStack() as stack:
        app.state.index = SearchIndex(config.search_url, config.search_key, config.dimensions)
        await stack.enter_async_context(app.state.index.client)
        app.state.inference = None
        tokens = None
        if config.secret:
            tokens = await stack.enter_async_context(
                OAuthServiceTokenSource(config.system_url, "addp-knowledge", config.secret)
            )
        app.state.runtime_tokens = tokens
        app.state.security_tokens = tokens if config.security_enabled else None
        if config.profile:
            app.state.inference = await stack.enter_async_context(InferenceClient(config.system_url, tokens))
        if backend_port is not None:
            await stack.enter_async_context(registered(app, config, tokens, int(backend_port)))
        app.state.git_sync_enabled = os.getenv("KNOWLEDGE_GIT_SYNC_ENABLED", "").strip().lower() in {"1", "true", "yes"}
        if app.state.git_sync_enabled:
            await stack.enter_async_context(git_sync_worker(app.state))
        yield


app = FastAPI(title="ADDP 知识库 | Knowledge", version="1.0", lifespan=lifespan)
app.add_middleware(HTTPObservationMiddleware, module="knowledge")
bearer = HTTPBearer(auto_error=False)


@app.get("/health/live", summary="存活检查 | Liveness check", openapi_extra={"x-addp-auth-mode": "public"})
async def health_live():
    return live_response("knowledge")


@app.get(
    "/health/ready",
    summary="就绪检查 | Readiness check",
    responses={503: {"description": "未就绪 | Not ready"}},
    openapi_extra={"x-addp-auth-mode": "public"},
)
async def health_ready():
    payload, ready = readiness(app)
    return JSONResponse(payload, status_code=200 if ready else 503)


class Unauthorized(Exception):
    pass


class InvalidCursor(Exception):
    pass


class InvalidSearchFilter(Exception):
    pass


class Conflict(Exception):
    pass


class Failure(BaseModel):
    error: str
    error_code: str


ERRORS = {
    400: ("invalid_request", "请求参数无效", "Invalid request"),
    401: ("unauthorized", "请重新登录", "Sign in again"),
    403: ("forbidden", "无权使用该资源", "Access denied"),
    409: ("conflict", "版本冲突，请刷新后重试", "Version conflict. Refresh and retry"),
    410: ("search_continuation_expired", "检索游标已过期，请重新检索", "Search continuation expired. Start a new search"),
    503: ("unavailable", "知识服务暂不可用", "Knowledge service unavailable"),
}

SOURCE_AUTHORIZATION_ERROR = (
    "source_authorization_required",
    "当前账号没有原件读取权限，请向数据授权管理员申请",
    "The current account cannot read this source. Request read access from a data authorization administrator.",
)


async def failure(request: Request, exc):
    status = 503
    if isinstance(exc, Unauthorized):
        status = 401
    elif isinstance(exc, InvalidCursor):
        status = 400
    elif isinstance(exc, InvalidSearchFilter):
        status = 400
    elif isinstance(exc, SearchCursorExpired):
        status = 410
    elif isinstance(exc, SearchCursorChanged):
        status = 409
    elif isinstance(exc, SearchCursorError):
        status = 400
    elif isinstance(exc, Conflict):
        status = 409
    elif isinstance(exc, PermissionError):
        status = 403
    elif isinstance(exc, RequestValidationError):
        status = 400
    elif isinstance(exc, psycopg.errors.UniqueViolation):
        status = 409
    elif isinstance(exc, httpx.HTTPStatusError) and exc.response.status_code in (401, 403, 404):
        status = 403
    if isinstance(exc, SourceVersionChanged):
        status = 409
        code = "source_version_changed"
        zh = "原件或引用版本已变化，请重新检索。若索引已过期，请联系知识库维护者刷新索引。"
        en = "The source or citation version has changed. Search again and refresh any stale index."
    elif isinstance(exc, SourceAuthorizationRequired):
        code, zh, en = SOURCE_AUTHORIZATION_ERROR
    else:
        code, zh, en = ERRORS[status]
    message = en if request.headers.get("accept-language", "").lower().startswith("en") else zh
    return JSONResponse({"error": message, "error_code": code}, status_code=status)


for error in (
    SourceVersionChanged,
    Unauthorized,
    PermissionError,
    RequestValidationError,
    InvalidSearchFilter,
    SearchCursorError,
    httpx.HTTPError,
    psycopg.Error,
    InferenceError,
    ServiceTokenError,
    ValueError,
    Conflict,
    InvalidCursor,
    KeyError,
    RuntimeError,
    OSError,
):
    app.add_exception_handler(error, failure)


@app.middleware("http")
async def no_store(request, call_next):
    response = await call_next(request)
    response.headers["Cache-Control"] = "no-store"
    return response


class Body(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)


class LibraryInput(Body):
    name: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=120)]


class Library(BaseModel):
    id: str
    name: str


class DirectoryInput(Body):
    name: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=120)]
    parent: int | None = Field(default=None, gt=0, le=2**63 - 1)


class DirectoryRename(Body):
    name: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=120)]


class Directory(BaseModel):
    id: str
    name: str
    parent: str | None = None


class DirectoryBindingInput(Body):
    directory: Annotated[int, Field(gt=0, le=2**63 - 1)]


class DirectoryBinding(BaseModel):
    directory: str


class MemberInput(Body):
    role: str = Field(pattern="^(viewer|editor)$")


class Member(BaseModel):
    membership: str
    role: str


class JoinRequest(BaseModel):
    membership: str
    status: str


class JoinDecision(Body):
    status: str = Field(pattern="^(approved|rejected)$")


class LibraryPage(BaseModel):
    data: list[Library]
    total: int
    page: int
    page_size: int
    total_pages: int


class DocumentSummary(BaseModel):
    engine_id: int
    item_id: int
    name: str
    locator: str
    format: str = "pdf"
    status: str
    generation: UUID | None = Field(
        None, description="仅具备更新权限的库所有者或编辑者可见 | Visible to library owners and editors with update permission",
    )
    git_source: bool = Field(False, description="来自 Git 文件 | Source is a Git file")
    directory: str | None = None
    directory_name: str | None = None


class DocumentPageInfo(BaseModel):
    limit: int
    has_more: bool
    next_cursor: str | None = None


class DocumentPage(BaseModel):
    data: list[DocumentSummary]
    page: DocumentPageInfo
    service_version: str


class Query(Body):
    query: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=1024)]


class BatchSourceInput(Body):
    item: Annotated[int, Field(gt=0, le=2**63 - 1)]
    relative_path: Annotated[str, StringConstraints(min_length=1, max_length=4096)]
    source_digest: Annotated[str, StringConstraints(pattern=r"^[0-9a-f]{64}$")]


class BatchCreateInput(Body):
    entries: Annotated[list[BatchSourceInput], Field(min_length=1, max_length=100)]


class BackgroundItem(Body):
    engine_id: Annotated[int, Field(gt=0, le=2**63 - 1)]
    item: Annotated[int, Field(gt=0, le=2**63 - 1)]
    relative_path: Annotated[str, StringConstraints(min_length=1, max_length=120)]


class BackgroundSubmission(Body):
    batch: Annotated[str, StringConstraints(pattern=r"^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")]
    entries: Annotated[list[BackgroundItem], Field(min_length=1, max_length=100)]

    @model_validator(mode="after")
    def exact_selection(self):
        if (len({entry.item for entry in self.entries}) != len(self.entries)
                or len({entry.relative_path for entry in self.entries}) != len(self.entries)
                or any(len(normalize_relative_path(entry.relative_path)) != 1 for entry in self.entries)):
            raise ValueError("expected distinct files at the library root")
        return self


class BackgroundCapability(BaseModel):
    enabled: bool
    pdf: bool


class BackgroundReceipt(BaseModel):
    batch: UUID
    execution_id: UUID


class SearchQuery(Query):
    limit: Annotated[int, Field(default=20, ge=1, le=20)]
    offset: Annotated[int, Field(default=0, ge=0)]
    format: Literal["pdf", "text", "markdown"] | None = None
    directory: Annotated[int | None, Field(default=None, gt=0, le=2**63 - 1)] = None
    status: Literal["active"] | None = None


class SearchPageQuery(Query):
    limit: Annotated[int, Field(default=20, ge=1, le=20)]
    cursor: Annotated[str | None, Field(default=None, max_length=128)] = None
    format: Literal["pdf", "text", "markdown"] | None = None
    directory: Annotated[int | None, Field(default=None, gt=0, le=2**63 - 1)] = None
    status: Literal["active"] | None = None


class GitPublication(BaseModel):
    revision: UUID
    library_id: int
    engine_id: int
    item_id: int
    initial_generation: UUID
    item_fingerprint: str
    source_format: Literal["pdf", "markdown", "text"]


class GitExecution(BaseModel):
    execution_id: UUID
    trigger_type: Literal["scheduled", "event"]
    status: Literal["running", "success", "failed", "timeout"]
    result: Literal["published", "unchanged", "failed"] | None
    started_at: datetime
    duration_ms: int | None


class GitExecutionHistory(BaseModel):
    enabled: bool
    items: list[GitExecution] | None


class Revision(BaseModel):
    generation: UUID


class Passage(Revision):
    part: int
    text: str
    page: int | None = None
    # A reader may provide a page and quote without a text rectangle. Preserve
    # that page-only citation so the client can still open the source page.
    bbox: tuple[float, float, float, float] | None = None


class LibraryPassage(Passage):
    engine_id: int
    item_id: int
    format: str = "pdf"
    line_start: int | None = None
    line_end: int | None = None


class TenantPassage(Passage):
    library_id: int
    engine_id: int
    item_id: int
    format: str = "pdf"
    line_start: int | None = None
    line_end: int | None = None


class SearchPageInfo(BaseModel):
    stale_index: bool = Field(False, description="已过滤版本过期或未绑定的文档 | Stale or unbound documents were excluded")
    has_more: bool
    next_cursor: str | None = None


class LibrarySearchPage(BaseModel):
    data: list[LibraryPassage]
    page: SearchPageInfo


class TenantSearchPage(BaseModel):
    data: list[TenantPassage]
    page: SearchPageInfo


class TextPassage(Revision):
    part: int
    text: str
    line_start: int
    line_end: int


@dataclass
class Session:
    access: RequestAccess
    service: Knowledge
    cursor: AsyncSearchCursorCodec


async def session(request: Request, auth: Annotated[HTTPAuthorizationCredentials | None, Depends(bearer)]):
    if auth is None or len(request.headers.getlist("authorization")) != 1:
        raise Unauthorized
    state = request.app.state
    config = state.settings
    try:
        user = await authenticate(config.system_url, auth.credentials)
    except PermissionError as exc:
        raise Unauthorized from exc
    except httpx.HTTPStatusError as exc:
        if exc.response.status_code == 401:
            raise Unauthorized from exc
        raise
    async with await psycopg.AsyncConnection.connect(config.dsn, autocommit=True) as db:
        yield Session(
            RequestAccess(
                db, config, auth.credentials, user, request.app.state.source_reader,
                ProjectionStore(db, config.security_url, request.app.state.security_tokens, config.security_enabled),
            ),
            Knowledge(db, state.parser, state.inference, config.profile, state.index),
            AsyncSearchCursorCodec(
                config.secret or config.search_key,
                store=PostgresSearchCursorStateStore(db),
            ),
        )


Current = Annotated[Session, Depends(session)]
ID = Annotated[int, Field(gt=0, le=2**63 - 1)]
api = APIRouter(
    prefix="/api/v1/knowledge/libraries",
    tags=["知识库 | Libraries"],
    responses={
        code: {"model": Failure, "description": f"{zh} | {en}"} for code, (_, zh, en) in ERRORS.items()
    },
)
source = "/{library}/engines/{engine}/items/{item}"


def _cursor_key(settings):
    # Standalone library-only deployments do not need a service identity, but
    # cursors still need a private deployment key instead of a public constant.
    configured = settings.secret or settings.search_key
    return hashlib.sha256(configured.encode() + b"\x00knowledge.documents.cursor").digest()


def _encode_document_cursor(settings, *, user, library, limit, status, format, engine, item):
    payload = {
        "v": os.getenv("ADDP_GIT_COMMIT", "dev"),
        "tenant": user.tenant_id,
        "membership": user.tenant_membership_id,
        "library": library,
        "limit": limit,
        "status": status,
        "format": format,
        "engine": engine,
        "item": item,
    }
    raw = json.dumps(payload, separators=(",", ":"), sort_keys=True).encode()
    mac = hmac.new(_cursor_key(settings), raw, hashlib.sha256).digest()
    return base64.urlsafe_b64encode(raw + mac).rstrip(b"=").decode()


def _decode_document_cursor(settings, cursor, *, user, library, limit, status, format):
    if not isinstance(cursor, str) or not 1 <= len(cursor) <= 4096:
        raise InvalidCursor
    try:
        padded = cursor + "=" * (-len(cursor) % 4)
        blob = base64.urlsafe_b64decode(padded.encode())
        raw, mac = blob[:-32], blob[-32:]
        if not hmac.compare_digest(mac, hmac.new(_cursor_key(settings), raw, hashlib.sha256).digest()):
            raise InvalidCursor
        payload = json.loads(raw)
    except (ValueError, TypeError, json.JSONDecodeError):
        raise InvalidCursor from None
    if (
        not isinstance(payload, dict)
        or
        payload.get("v") != os.getenv("ADDP_GIT_COMMIT", "dev")
        or payload.get("tenant") != user.tenant_id
        or payload.get("membership") != user.tenant_membership_id
        or payload.get("library") != library
        or payload.get("limit") != limit
        or payload.get("status") != status
        or payload.get("format") != format
        or type(payload.get("engine")) is not int
        or type(payload.get("item")) is not int
        or payload["engine"] <= 0
        or payload["item"] <= 0
    ):
        raise InvalidCursor
    return payload["engine"], payload["item"]


async def _require_batch_access(access: RequestAccess, library: int, *, write: bool) -> None:
    await access.library(library, write, "meta.catalog.read")


async def _visible_batch_items(access: RequestAccess, library: int, plans: list[BatchPlan]) -> set[int]:
    """Resolve each distinct item once per page using the caller's current Meta projection."""
    ids = list(dict.fromkeys(entry.item for plan in plans for entry in plan.entries))
    visible = set()
    if not ids:
        return visible
    async with MetaClient(access.settings.meta_url, user_token=access._token) as meta:
        for start in range(0, len(ids), 100):
            items = await visible_meta_items(meta, ids[start:start + 100])
            for item_id, metadata in items.items():
                engine = metadata.get("engine_id")
                if type(engine) is not int or engine <= 0:
                    continue
                try:
                    document_target(
                        Document(access.user.tenant_id, library, engine, item_id),
                        metadata,
                        ("pdf", "text", "markdown"),
                    )
                except PermissionError:
                    continue
                visible.add(item_id)
    return visible


async def _require_visible_plan(access: RequestAccess, library: int, plan: BatchPlan, *, write: bool) -> None:
    visible = await _visible_batch_items(access, library, [plan])
    if not all(entry.item in visible for entry in plan.entries):
        raise PermissionError("batch contains an unavailable metadata item")
    await _require_batch_access(access, library, write=write)


def policy(*permissions):
    return {"x-addp-auth-mode": "permission", "x-addp-required-permissions": list(permissions)}


@api.get(
    "",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="列出可用知识库 | List available libraries",
    description="仅列出当前租户内本人创建或已加入的库，按编号降序。 | List owned or joined libraries in this tenant, newest ID first.",
)
async def libraries(
    ctx: Current,
    page: Annotated[int, QueryParam(ge=1, le=2**31 - 1)] = 1,
    page_size: Annotated[int, QueryParam(ge=1, le=100)] = 20,
) -> LibraryPage:
    access = ctx.access
    await access.require_permission(KNOWLEDGE_LIBRARY_READ)
    member = access.user.tenant_membership_id
    # Count and page the same membership snapshot, including when the requested page is empty.
    rows = await (
        await access.db.execute(
            """
            WITH visible AS (
                SELECT l.id, l.name FROM library l
                WHERE l.tenant=%s AND (l.owner_membership=%s OR EXISTS (
                    SELECT 1 FROM library_member m
                    WHERE m.tenant=l.tenant AND m.library=l.id AND m.membership=%s
                ))
            )
            SELECT c.total, v.id, v.name FROM (SELECT count(*) AS total FROM visible) c
            LEFT JOIN (SELECT * FROM visible ORDER BY id DESC LIMIT %s OFFSET %s) v ON true
            ORDER BY v.id DESC""",
            (access.user.tenant_id, member, member, page_size, (page - 1) * page_size),
        )
    ).fetchall()
    total = rows[0][0]
    return LibraryPage(
        data=[Library(id=str(key), name=name) for _, key, name in rows if key is not None],
        total=total,
        page=page,
        page_size=page_size,
        total_pages=(total + page_size - 1) // page_size,
    )


@api.get(
    "/{library}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="查看知识库 | Get a library",
    description="仅返回当前租户内本人创建或已加入的知识库。 | Return a library visible to the current tenant member.",
)
async def get_library(library: ID, ctx: Current) -> Library:
    access = ctx.access
    await access.require_permission(KNOWLEDGE_LIBRARY_READ)
    member = access.user.tenant_membership_id
    row = await (
        await access.db.execute(
            """
            SELECT l.id, l.name FROM library l
            WHERE l.tenant=%s AND l.id=%s AND (l.owner_membership=%s OR EXISTS (
                SELECT 1 FROM library_member m
                WHERE m.tenant=l.tenant AND m.library=l.id AND m.membership=%s
            ))
            """,
            (access.user.tenant_id, library, member, member),
        )
    ).fetchone()
    if row is None:
        raise PermissionError
    return Library(id=str(row[0]), name=row[1])


@api.patch(
    "/{library}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="重命名知识库 | Rename a library",
    description="修改当前知识库名称，不改变成员、目录或文档关联。 | Rename a library without changing its members, directories, or document links.",
)
async def rename_library(library: ID, body: LibraryInput, ctx: Current) -> Library:
    access = ctx.access
    await access.library(library, True)
    row = await (
        await access.db.execute(
            """UPDATE library SET name=%s
               WHERE tenant=%s AND id=%s
               RETURNING id,name""",
            (body.name, access.user.tenant_id, library),
        )
    ).fetchone()
    if row is None:
        raise PermissionError
    return Library(id=str(row[0]), name=row[1])


@api.post(
    "",
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_CREATE),
    summary="创建知识库 | Create a library",
    description="以当前租户成员为维护者。 | The current tenant member maintains this library.",
)
async def create(body: LibraryInput, ctx: Current) -> Library:
    access = ctx.access
    await access.require_permission(KNOWLEDGE_LIBRARY_CREATE)
    row = await (
        await access.db.execute(
            "INSERT INTO library(tenant,name,owner_membership) VALUES (%s,%s,%s) RETURNING id",
            (access.user.tenant_id, body.name, access.user.tenant_membership_id),
        )
    ).fetchone()
    return Library(id=str(row[0]), name=body.name)


@api.get(
    "/{library}/directories",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="列出知识库目录 | List library directories",
    description="返回指定父目录的直接子目录，目录始终限定在当前租户和知识库。 | List direct child directories within this tenant library.",
)
async def directories(library: ID, ctx: Current, parent: Annotated[int | None, QueryParam(gt=0)] = None) -> list[Directory]:
    access = ctx.access
    await access.directory(library, parent, False)
    rows = await (
        await access.db.execute(
            """SELECT id,name,parent FROM library_directory
               WHERE tenant=%s AND library=%s AND parent IS NOT DISTINCT FROM %s
               ORDER BY name,id""",
            (access.user.tenant_id, library, parent),
        )
    ).fetchall()
    return [Directory(id=str(row[0]), name=row[1], parent=str(row[2]) if row[2] is not None else None) for row in rows]


@api.post(
    "/{library}/directories",
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="创建知识库目录 | Create a library directory",
    description="创建当前知识库内的一级或子目录，不能跨库引用父目录。 | Create a top-level or child directory inside this library.",
)
async def create_directory(library: ID, body: DirectoryInput, ctx: Current) -> Directory:
    access = ctx.access
    await access.directory(library, body.parent, True)
    row = await (
        await access.db.execute(
            """INSERT INTO library_directory(tenant,library,parent,name)
               VALUES (%s,%s,%s,%s) RETURNING id,parent""",
            (access.user.tenant_id, library, body.parent, body.name),
        )
    ).fetchone()
    return Directory(id=str(row[0]), name=body.name, parent=str(row[1]) if row[1] is not None else None)


@api.patch(
    "/{library}/directories/{directory}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="重命名知识库目录 | Rename a library directory",
    description="只修改当前知识库内目录名称，不移动目录或改变文档归属。 | Rename a directory without moving it or changing document ownership.",
)
async def rename_directory(library: ID, directory: ID, body: DirectoryRename, ctx: Current) -> Directory:
    access = ctx.access
    await access.directory(library, directory, True)
    row = await (
        await access.db.execute(
            """UPDATE library_directory SET name=%s
               WHERE tenant=%s AND library=%s AND id=%s
               RETURNING id,name,parent""",
            (body.name, access.user.tenant_id, library, directory),
        )
    ).fetchone()
    if row is None:
        raise PermissionError
    return Directory(id=str(row[0]), name=row[1], parent=str(row[2]) if row[2] is not None else None)

@api.put(
    "/{library}/engines/{engine}/items/{item}/directory",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="绑定文档目录 | Bind a document directory",
    description=(
        "将已关联文档绑定到当前知识库目录，绑定独立于索引版本并在刷新后保留。 | "
        "Bind a linked document to a directory in this library. The binding survives generation refreshes."
    ),
)
async def bind_directory(
    library: ID, engine: ID, item: ID, body: DirectoryBindingInput, ctx: Current
) -> DirectoryBinding:
    access = ctx.access
    await access.library(library, True)
    await access.directory(library, body.directory, True)
    linked = await (
        await access.db.execute(
            """SELECT 1 FROM pdf_generation
               WHERE tenant=%s AND library=%s AND engine=%s AND item=%s
                 AND state IN ('active','building') AND git_predecessor IS NULL LIMIT 1""",
            (access.user.tenant_id, library, engine, item),
        )
    ).fetchone()
    if linked is None:
        raise Conflict("document is not linked")
    await access.db.execute(
        """INSERT INTO library_document_directory(tenant,library,engine,item,directory)
           VALUES (%s,%s,%s,%s,%s)
           ON CONFLICT (tenant,library,engine,item) DO UPDATE SET directory=EXCLUDED.directory""",
        (access.user.tenant_id, library, engine, item, body.directory),
    )
    return DirectoryBinding(directory=str(body.directory))


@api.delete(
    "/{library}/engines/{engine}/items/{item}/directory",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="解除文档目录 | Unbind a document directory",
    description=(
        "移除文档的目录归属，不影响原件或索引版本。 | "
        "Remove a document's directory binding without changing its source or index generation."
    ),
)
async def unbind_directory(library: ID, engine: ID, item: ID, ctx: Current) -> Response:
    access = ctx.access
    await access.library(library, True)
    await access.db.execute(
        """DELETE FROM library_document_directory
           WHERE tenant=%s AND library=%s AND engine=%s AND item=%s""",
        (access.user.tenant_id, library, engine, item),
    )
    return Response(status_code=204)


@api.delete(
    "/{library}/directories/{directory}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="删除知识库目录 | Delete a library directory",
    description="仅删除空目录，避免隐式移动或丢失文档归属。 | Delete only an empty directory.",
)
async def delete_directory(library: ID, directory: ID, ctx: Current) -> Response:
    access = ctx.access
    await access.directory(library, directory, True)
    children = await (
        await access.db.execute(
            "SELECT 1 FROM library_directory WHERE tenant=%s AND library=%s AND parent=%s LIMIT 1",
            (access.user.tenant_id, library, directory),
        )
    ).fetchone()
    if children:
        raise Conflict("directory is not empty")
    documents = await (
        await access.db.execute(
            """SELECT 1 FROM library_document_directory
               WHERE tenant=%s AND library=%s AND directory=%s LIMIT 1""",
            (access.user.tenant_id, library, directory),
        )
    ).fetchone()
    if documents:
        raise Conflict("directory contains documents")
    await access.db.execute(
        "DELETE FROM library_directory WHERE tenant=%s AND library=%s AND id=%s",
        (access.user.tenant_id, library, directory),
    )
    return Response(status_code=204)


@api.get(
    "/{library}/background-indexing",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "meta.catalog.read", "manager.data_item.read"),
    summary="检查后台索引能力 | Check background indexing capability",
    description="只核对维护资格与执行环境，不领取任务或读取原件。 | Check eligibility and deployment without claiming work or reading sources.",
)
async def background_capability(library: ID, ctx: Current) -> BackgroundCapability:
    access = ctx.access
    await access.library(library, True, "meta.catalog.read", "manager.data_item.read")
    executor = await available_executor(access.settings)
    return BackgroundCapability(enabled=executor is not None, pdf=bool(executor and executor.pdf))


@api.post(
    "/{library}/background-indexing",
    status_code=202,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "meta.catalog.read", "manager.data_item.read"),
    summary="提交后台索引 | Submit a background indexing batch",
    description=(
        "按已确认的库根目录文件清单核对原件并绑定一次授权。返回提交编号，实际结果请查询批次。 | "
        "Verify selected root files and bind one execution grant. Check the batch for the actual outcome."
    ),
)
async def submit_background(library: ID, body: BackgroundSubmission, ctx: Current) -> BackgroundReceipt:
    access = ctx.access
    await access.library(library, True, "meta.catalog.read", "manager.data_item.read")
    executor = await available_executor(access.settings)
    if executor is None:
        raise RuntimeError("background indexing unavailable")
    batch = UUID(body.batch)
    try:
        execution = await admit_batch(
            access, library, batch, executable=executor.admission, selections=body.entries, pdf=executor.pdf,
        )
    except BatchWorkerConflict as exc:
        raise Conflict("batch submission not confirmed") from exc
    await executor.dispatch(access.user.tenant_id, execution)
    return BackgroundReceipt(batch=batch, execution_id=execution)


@api.post(
    "/{library}/batches",
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "meta.catalog.read"),
    summary="创建批量导入批次 | Create a folder-ingest batch",
    description=(
        "只创建并持久化已规划的批次，不读取原件、不启动执行器。批次执行必须复用现有单文档关联生命周期。 | "
        "Persist a validated folder-ingest plan only. It does not read sources or start a worker."
    ),
)
async def create_batch(library: ID, body: BatchCreateInput, ctx: Current) -> dict[str, object]:
    access = ctx.access
    await _require_batch_access(access, library, write=True)
    sources = tuple(BatchSource.from_payload(entry.model_dump()) for entry in body.entries)
    plan = build_batch_plan(access.user.tenant_id, library, sources)
    await _require_visible_plan(access, library, plan, write=True)
    store = BatchStore(access.db, access.user.tenant_id, library)
    record = await store.create(plan, member=access.user.tenant_membership_id)
    return record.to_payload()


@api.get(
    "/{library}/batches",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ, "meta.catalog.read"),
    summary="列出批量导入批次 | List folder-ingest batches",
    description="仅返回最近 limit 个批次中所有数据项当前均可见的完整规划及状态。 | Return only fully visible plans and statuses among the latest limit batches.",
)
async def list_batches(
    library: ID,
    ctx: Current,
    limit: Annotated[int, QueryParam(ge=1, le=100)] = 20,
) -> dict[str, object]:
    access = ctx.access
    await _require_batch_access(access, library, write=False)
    records = await BatchStore(access.db, access.user.tenant_id, library).recent(limit)
    visible = await _visible_batch_items(access, library, [record.plan for record in records])
    await _require_batch_access(access, library, write=False)
    # State keys and paths refer to the full plan. Never return a partial record.
    return {
        "data": [
            record.to_payload() for record in records
            if all(entry.item in visible for entry in record.plan.entries)
        ],
        "limit": limit,
    }


@api.get(
    "/{library}/batches/{batch}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ, "meta.catalog.read"),
    summary="查询批量导入批次 | Get a folder-ingest batch",
    description="仅在所有数据项当前均可见时返回批次状态和规划。 | Return the plan and status only if all items are currently visible.",
)
async def get_batch(library: ID, batch: UUID, ctx: Current) -> dict[str, object]:
    access = ctx.access
    await _require_batch_access(access, library, write=False)
    record = await BatchStore(access.db, access.user.tenant_id, library).get(batch)
    await _require_visible_plan(access, library, record.plan, write=False)
    return record.to_payload()


@api.post(
    "/{library}/batches/{batch}/cancel",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "meta.catalog.read"),
    summary="请求取消批量导入 | Request batch cancellation",
    description=(
        "仅当所有数据项当前均可见时记录取消请求并将尚未开始的项目标记为 canceled。正在写入的项目保持运行，直到远端写入和清理可证实结束。 | "
        "Require visibility of all items. Record cancellation and cancel only unstarted work. In-flight writes remain running until cleanup is proven."
    ),
)
async def cancel_batch(library: ID, batch: UUID, ctx: Current) -> dict[str, object]:
    access = ctx.access
    await _require_batch_access(access, library, write=True)
    store = BatchStore(access.db, access.user.tenant_id, library)
    record = await store.get(batch)
    await _require_visible_plan(access, library, record.plan, write=True)
    try:
        updated = await store.cancel(record, member=access.user.tenant_membership_id)
    except BatchWorkerConflict as exc:
        raise Conflict("batch is already terminal") from exc
    return updated.to_payload()


@api.get(
    "/{library}/documents",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ, "meta.catalog.read"),
    summary="列出库内文档 | List library documents",
    description=(
        "仅返回当前库中同时通过 Meta 目录可见性核验的文档关联，正文和索引分块不会被读取。 | "
        "Return links visible through the current Meta catalog authorization. "
        "Original bytes and indexed passages are never read."
    ),
)
async def documents(
    library: ID,
    ctx: Current,
    limit: Annotated[int, QueryParam(ge=1, le=100)] = 20,
    cursor: Annotated[str | None, QueryParam(max_length=4096)] = None,
    status: Annotated[Literal["active", "building"] | None, QueryParam()] = None,
    format: Annotated[Literal["pdf", "text", "markdown"] | None, QueryParam()] = None,
) -> DocumentPage:
    access = ctx.access
    editable = await access.library(library, False, "meta.catalog.read")
    position = _decode_document_cursor(access.settings, cursor, user=access.user, library=library, limit=limit, status=status, format=format) if cursor else (0, 0)
    output: list[DocumentSummary] = []
    last_engine, last_item = position
    examined = 0
    exhausted = False
    async with MetaClient(access.settings.meta_url, user_token=access._token) as meta:
        while len(output) < limit and examined < 1000:
            rows = await (
                await access.db.execute(
                    """
                    SELECT g.engine,g.item,generation,g.state,b.directory,d.name
                    FROM pdf_generation g
                    LEFT JOIN library_document_directory b
                      ON b.tenant=g.tenant AND b.library=g.library
                     AND b.engine=g.engine AND b.item=g.item
                    LEFT JOIN library_directory d
                      ON d.tenant=b.tenant AND d.library=b.library AND d.id=b.directory
                    WHERE g.tenant=%s AND g.library=%s AND g.state = ANY(%s)
                      AND g.git_predecessor IS NULL
                      AND (%s::text IS NULL OR g.source_format=%s::text)
                      AND (g.engine,g.item) > (%s,%s)
                    ORDER BY g.engine,g.item LIMIT %s
                    """,
                    (access.user.tenant_id, library, [status] if status else ["building", "active"], format, format, last_engine, last_item, min(limit, 100)),
                )
            ).fetchall()
            if not rows:
                exhausted = True
                break
            metadata_by_id = await visible_meta_items(meta, [item for _, item, _, _, _, _ in rows])
            for engine, item, generation, state, directory, directory_name in rows:
                last_engine, last_item = engine, item
                examined += 1
                try:
                    metadata = metadata_by_id.get(item)
                    if metadata is None:
                        continue
                    target = document_target(
                        Document(access.user.tenant_id, library, engine, item),
                        metadata,
                        ("pdf", "text", "markdown"),
                    )
                    # Meta visibility does not prove that a Security-managed
                    # generation is still deliverable.  Hide associations
                    # whose protection projection is missing, withdrawn or
                    # expired instead of exposing stale library contents.
                    if format is not None and target["format"] != format:
                        continue
                    if getattr(getattr(access, "protection", None), "enabled", False):
                        verifier = getattr(access, "require_protected_generation", None)
                        if verifier is None:
                            raise PermissionError("protected generation verifier unavailable")
                        await verifier(
                            Document(access.user.tenant_id, library, engine, item), generation
                        )
                except (PermissionError, httpx.HTTPStatusError) as exc:
                    if isinstance(exc, httpx.HTTPStatusError) and exc.response.status_code not in (403, 404):
                        raise
                    continue
                output.append(
                    DocumentSummary(
                        engine_id=engine,
                        item_id=item,
                        name=target["storage_ref"].rsplit("/", 1)[-1],
                        locator=target["locator"],
                        format=target["format"],
                        status=state,
                        generation=generation,
                        git_source=bool(target.get("git")),
                        directory=str(directory) if directory is not None else None,
                        directory_name=directory_name,
                    )
                )
                if len(output) == limit:
                    break
            if len(rows) < min(limit, 100):
                exhausted = True
                break
        if not exhausted and examined >= 1000:
            has_more = True
        elif exhausted:
            has_more = False
        else:
            probe = await (
                await access.db.execute(
                    """
                    SELECT 1 FROM pdf_generation g
                    WHERE g.tenant=%s AND g.library=%s AND g.state = ANY(%s)
                      AND g.git_predecessor IS NULL
                      AND (%s::text IS NULL OR g.source_format=%s::text)
                      AND (g.engine,g.item) > (%s,%s) LIMIT 1
                    """,
                    (access.user.tenant_id, library, [status] if status else ["building", "active"], format, format, last_engine, last_item),
                )
            ).fetchone()
            has_more = probe is not None
    # Meta visibility can change independently of the library membership.
    # Revalidate every candidate before delivery and drop items that are no
    # longer visible or no longer satisfy the canonical format contract.
    visible: list[DocumentSummary] = []
    async with MetaClient(access.settings.meta_url, user_token=access._token) as final_meta:
        final_metadata = await visible_meta_items(final_meta, [candidate.item_id for candidate in output])
        for candidate in output:
            try:
                metadata = final_metadata.get(candidate.item_id)
                if metadata is None:
                    continue
                target = document_target(
                    Document(access.user.tenant_id, library, candidate.engine_id, candidate.item_id),
                    metadata,
                    ("pdf", "text", "markdown"),
                )
                if target["format"] != candidate.format or target["locator"] != candidate.locator:
                    continue
                if format is not None and target["format"] != format:
                    continue
                if getattr(getattr(access, "protection", None), "enabled", False):
                    verifier = getattr(access, "require_protected_generation", None)
                    if verifier is None:
                        raise PermissionError("protected generation verifier unavailable")
                    generation = candidate.generation
                    if generation is None:
                        raise PermissionError("document generation binding unavailable")
                    await verifier(
                        Document(access.user.tenant_id, library, candidate.engine_id, candidate.item_id), generation,
                    )
            except (PermissionError, httpx.HTTPStatusError) as exc:
                if isinstance(exc, httpx.HTTPStatusError) and exc.response.status_code not in (403, 404):
                    raise
                continue
            visible.append(candidate)
    # Keep the generation for both Security checks. Disclose it only when
    # maintenance was allowed both before and after the remote calls.
    still_editable = await access.library(library, False, "meta.catalog.read")
    if not (editable and still_editable):
        for candidate in visible:
            candidate.generation = None
    output = visible
    service_version = os.getenv("ADDP_GIT_COMMIT", "dev")
    return DocumentPage(
        data=output,
        page=DocumentPageInfo(
            limit=limit,
            has_more=has_more,
            next_cursor=(
                _encode_document_cursor(
                    access.settings,
                    user=access.user,
                    library=library,
                    limit=limit,
                    status=status,
                    format=format,
                    engine=last_engine,
                    item=last_item,
                )
                if has_more
                else None
            ),
        ),
        service_version=service_version,
    )


@api.put(
    "/{library}/readers/{membership}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "iam.tenant_membership.read"),
    summary="添加使用成员 | Allow a reader",
    description="仅绑定本租户的成员编号，仍须复核原件权限。 | Bind the tenant membership only. Source access is checked separately.",
)
async def allow(library: ID, membership: ID, ctx: Current) -> Response:
    access = ctx.access
    await access.library(library, True)
    await access.require_permission("iam.tenant_membership.read")
    await access.require_reader_target(membership)
    # Serialize direct grants with request submission and owner review.  A
    # pending request is promoted in the same transaction as the membership
    # grant, so the library cannot expose member+pending simultaneously.
    async with access.db.transaction():
        library_row = await (
            await access.db.execute(
                "SELECT 1 FROM library WHERE tenant=%s AND id=%s FOR UPDATE",
                (access.user.tenant_id, library),
            )
        ).fetchone()
        if library_row is None:
            raise PermissionError
        await access.db.execute(
            "INSERT INTO library_member(tenant,library,membership) VALUES (%s,%s,%s) ON CONFLICT DO NOTHING",
            (access.user.tenant_id, library, membership),
        )
        await access.db.execute(
            """UPDATE library_join_request SET status='approved',decided_at=now()
               WHERE tenant=%s AND library=%s AND membership=%s AND status='pending'""",
            (access.user.tenant_id, library, membership),
        )
    return Response(status_code=204)


@api.post(
    "/{library}/join-requests",
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="申请加入知识库 | Request library membership",
    description="申请人提交加入申请，由知识库维护者审核。 | Request access for the library owner to review.",
)
async def request_join(library: ID, ctx: Current) -> JoinRequest:
    access = ctx.access
    await access.library_exists(library)
    membership = access.user.tenant_membership_id
    # Serialize request submission with owner review on the library row.  A
    # stale request must not reset an approval that has already added the
    # member, and membership/request checks must commit as one decision.
    async with access.db.transaction():
        library_row = await (
            await access.db.execute(
                "SELECT owner_membership FROM library WHERE tenant=%s AND id=%s FOR UPDATE",
                (access.user.tenant_id, library),
            )
        ).fetchone()
        if library_row is None or library_row[0] == membership:
            raise PermissionError
        member = await (
            await access.db.execute(
                "SELECT 1 FROM library_member WHERE tenant=%s AND library=%s AND membership=%s",
                (access.user.tenant_id, library, membership),
            )
        ).fetchone()
        if member:
            raise PermissionError
        request_row = await (
            await access.db.execute(
                """SELECT status FROM library_join_request
                   WHERE tenant=%s AND library=%s AND membership=%s
                   FOR UPDATE""",
                (access.user.tenant_id, library, membership),
            )
        ).fetchone()
        # An approved request is never downgraded.  A consistent approval has
        # a member row and is already rejected above; this branch also keeps a
        # damaged legacy row from being silently rewritten.
        if request_row is not None and request_row[0] == "approved":
            raise PermissionError
        result = await access.db.execute(
            """INSERT INTO library_join_request(tenant,library,membership)
               VALUES (%s,%s,%s) ON CONFLICT (tenant,library,membership) DO UPDATE
               SET status='pending', requested_at=now(), decided_at=NULL
               RETURNING status""",
            (access.user.tenant_id, library, membership),
        )
        status = (await result.fetchone())[0]
    return JoinRequest(membership=str(membership), status=status)


@api.get(
    "/{library}/join-requests",
    response_model=list[JoinRequest],
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="查看加入申请 | List library join requests",
    description="仅知识库维护者可查看待处理申请。 | Only the library owner can review requests.",
)
async def join_requests(library: ID, ctx: Current) -> list[JoinRequest]:
    access = ctx.access
    await access.library_owner(library)
    rows = await (
        await access.db.execute(
            """SELECT membership,status FROM library_join_request
               WHERE tenant=%s AND library=%s AND status='pending'
               ORDER BY requested_at,membership""",
            (access.user.tenant_id, library),
        )
    ).fetchall()
    return [JoinRequest(membership=str(row[0]), status=row[1]) for row in rows]


@api.put(
    "/{library}/join-requests/{membership}",
    status_code=200,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "iam.tenant_membership.read"),
    summary="审核加入申请 | Review a library join request",
    description="维护者批准后加入查看成员，拒绝则保留拒绝记录。 | Approve adds a viewer, rejection keeps an audit record.",
)
async def review_join(library: ID, membership: ID, body: JoinDecision, ctx: Current) -> JoinRequest:
    access = ctx.access
    await access.library(library, True)
    await access.require_permission("iam.tenant_membership.read")
    await access.require_reader_target(membership)
    # Lock the pending request and commit the member/status changes together.
    # Without one transaction, concurrent approvals or a rejected request can
    # leave a member row and request status out of sync.
    async with access.db.transaction():
        library_row = await (
            await access.db.execute(
                "SELECT 1 FROM library WHERE tenant=%s AND id=%s FOR UPDATE",
                (access.user.tenant_id, library),
            )
        ).fetchone()
        if library_row is None:
            raise PermissionError
        row = await (
            await access.db.execute(
                """SELECT status FROM library_join_request
                   WHERE tenant=%s AND library=%s AND membership=%s
                   FOR UPDATE""",
                (access.user.tenant_id, library, membership),
            )
        ).fetchone()
        if row is None or row[0] != "pending":
            raise PermissionError
        if body.status == "approved":
            await access.db.execute(
                """INSERT INTO library_member(tenant,library,membership,role)
                   VALUES (%s,%s,%s,'viewer') ON CONFLICT DO NOTHING""",
                (access.user.tenant_id, library, membership),
            )
        await access.db.execute(
            """UPDATE library_join_request SET status=%s,decided_at=now()
               WHERE tenant=%s AND library=%s AND membership=%s""",
            (body.status, access.user.tenant_id, library, membership),
        )
    return JoinRequest(membership=str(membership), status=body.status)


@api.put(
    "/{library}/members/{membership}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE, "iam.tenant_membership.read"),
    summary="设置知识库成员角色 | Set a library member role",
    description="仅支持查看者和编辑者，组织、部门和项目组关系仍由 System 管理。 | Set viewer or editor without duplicating organization membership.",
)
async def set_member(library: ID, membership: ID, body: MemberInput, ctx: Current) -> Response:
    access = ctx.access
    await access.library(library, True)
    await access.require_permission("iam.tenant_membership.read")
    await access.require_reader_target(membership)
    await access.db.execute(
        """INSERT INTO library_member(tenant,library,membership,role) VALUES (%s,%s,%s,%s)
           ON CONFLICT (tenant,library,membership) DO UPDATE SET role=EXCLUDED.role""",
        (access.user.tenant_id, library, membership, body.role),
    )
    return Response(status_code=204)


@api.get(
    "/{library}/members",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="列出知识库成员 | List library members",
    description="返回维护者和知识库内直接成员及角色，成员身份详情仍由 System 提供。 | List the owner and direct library members with roles. System remains the source of member identity details.",
)
async def members(library: ID, ctx: Current) -> list[Member]:
    access = ctx.access
    await access.library(library, False)
    rows = await (
        await access.db.execute(
            """
            SELECT membership, role FROM (
                SELECT owner_membership AS membership, 'owner' AS role
                FROM library
                WHERE tenant=%s AND id=%s
                UNION ALL
                SELECT m.membership, m.role
                FROM library_member m
                WHERE m.tenant=%s AND m.library=%s
                  AND m.membership <> (
                      SELECT owner_membership FROM library WHERE tenant=%s AND id=%s
                  )
            ) visible
            ORDER BY membership
            """,
            (access.user.tenant_id, library, access.user.tenant_id, library, access.user.tenant_id, library),
        )
    ).fetchall()
    return [Member(membership=str(row[0]), role=row[1]) for row in rows]


@api.delete(
    "/{library}/readers/{membership}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="移除使用成员 | Remove a reader",
    description="仅移除当前库的使用资格。 | Revoke only this library membership.",
)
async def revoke(library: ID, membership: ID, ctx: Current) -> Response:
    access = ctx.access
    await access.library(library, True)
    # Serialize revocation with submissions, approvals and direct grants.  An
    # approved request is retained as rejected audit history so the member can
    # submit a fresh request after access is removed.
    async with access.db.transaction():
        library_row = await (
            await access.db.execute(
                "SELECT 1 FROM library WHERE tenant=%s AND id=%s FOR UPDATE",
                (access.user.tenant_id, library),
            )
        ).fetchone()
        if library_row is None:
            raise PermissionError
        await access.db.execute(
            "DELETE FROM library_member WHERE tenant=%s AND library=%s AND membership=%s",
            (access.user.tenant_id, library, membership),
        )
        await access.db.execute(
            """UPDATE library_join_request SET status='rejected',decided_at=now()
               WHERE tenant=%s AND library=%s AND membership=%s AND status='approved'""",
            (access.user.tenant_id, library, membership),
        )
    return Response(status_code=204)


def document(ctx, library, engine, item):
    return Document(ctx.access.user.tenant_id, library, engine, item)


async def build(ctx, doc, source_format="pdf", replacing=None, *, if_git_changed=False):
    await ctx.access.require_library(doc, "index")
    expected_blob = None
    if if_git_changed:
        expected_blob = await ctx.service.changed_git_blob(ctx.access, doc, replacing, source_format)
        if expected_blob is None:
            return Revision(generation=replacing)
    try:
        if source_format == "pdf":
            generation = await ctx.service.link(
                ctx.access, doc, replacing=replacing, expected_blob=expected_blob
            )
        else:
            generation = await ctx.service.link_text(
                ctx.access, doc, source_format, replacing=replacing, expected_blob=expected_blob
            )
        return Revision(generation=generation)
    finally:
        # A late write may have failed its final authorization check.
        await cleanup(ctx, doc)


async def cleanup(ctx, doc):
    try:
        await ctx.service.collect(doc)
    except (httpx.HTTPError, TimeoutError, RuntimeError):
        # A failed cleanup must not undo publication or resurrect withdrawn content.
        # The retired row remains durable and the next maintenance operation retries it.
        return


async def clear_directory_binding(ctx, doc):
    # DELETE is idempotent. A retry for an obsolete generation must not
    # remove a newer association's directory.
    await ctx.access.db.execute(
        """DELETE FROM library_document_directory AS d
           WHERE tenant=%s AND library=%s AND engine=%s AND item=%s
             AND NOT EXISTS (SELECT 1 FROM pdf_generation g
                WHERE (g.tenant,g.library,g.engine,g.item)=(d.tenant,d.library,d.engine,d.item)
                  AND g.state IN ('active','building') AND g.git_predecessor IS NULL)""",
        doc.key,
    )


@api.post(
    source + "/generations/{generation}/git-publication",
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="发布 Git 索引配置 | Publish a Git indexing configuration",
    description=(
        "仅登记已关联原件的同步范围，需另行批准来源许可。 | "
        "Register an existing link for indexing. Separate source approval is required."
    ),
)
async def publish_git(library: ID, engine: ID, item: ID, generation: UUID, ctx: Current) -> GitPublication:
    access = ctx.access
    doc = document(ctx, library, engine, item)
    await access.library(library, True)
    async with MetaClient(access.settings.meta_url, user_token=access._token) as meta:
        metadata = await meta.get(f"/api/v1/meta/items/{item}")
    target = document_target(doc, metadata, ("pdf", "text", "markdown"))
    fingerprint = metadata.get("fingerprint")
    if not target.get("git") or not fingerprint:
        raise Conflict("expected a Git document")
    if await ctx.service.changed_git_blob(access, doc, generation, target["format"]) is not None:
        raise SourceVersionChanged
    user = access.user
    async with access.db.transaction():
        await require_library_member(access.db, doc.tenant, library, user.tenant_membership_id, True, lock=True)
        row = await (await access.db.execute(
            """INSERT INTO knowledge_git_publication
                (tenant,library,engine,item,git_link,initial_generation,item_fingerprint,source_format,
                 configured_by,configured_membership)
               SELECT tenant,library,engine,item,git_link,generation,%s,source_format,%s,%s
               FROM pdf_generation
               WHERE tenant=%s AND library=%s AND engine=%s AND item=%s AND generation=%s
                 AND source_format=%s AND state='active' AND git_link IS NOT NULL AND git_blob IS NOT NULL
               FOR SHARE RETURNING revision""",
            (fingerprint, user.principal_id, user.tenant_membership_id, *doc.key, generation, target["format"]),
        )).fetchone()
        if not row:
            raise Conflict("document changed")
    return GitPublication(revision=row[0], library_id=library, engine_id=engine, item_id=item,
                          initial_generation=generation, item_fingerprint=fingerprint, source_format=target["format"])


@api.get(
    source + "/git-publication",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="查看当前 Git 索引配置 | Inspect the current Git indexing configuration",
    description="仅返回当前关联的配置。 | Return the configuration of the live link only.",
)
async def current_git_publication(library: ID, engine: ID, item: ID, ctx: Current) -> GitPublication | None:
    access = ctx.access
    doc = document(ctx, library, engine, item)
    await access.library(library, True)
    row = await (await access.db.execute(
        """SELECT p.revision,p.initial_generation,p.item_fingerprint,p.source_format
           FROM knowledge_git_publication p JOIN pdf_generation g
             USING (tenant,library,engine,item,git_link,source_format)
           WHERE tenant=%s AND library=%s AND engine=%s AND item=%s
             AND p.stopped_at IS NULL AND g.state='active'""", doc.key,
    )).fetchone()
    if not row:
        return None
    await access.authorize_document(doc, (row[3],))
    return GitPublication(revision=row[0], library_id=library, engine_id=engine, item_id=item,
                          initial_generation=row[1], item_fingerprint=row[2], source_format=row[3])


@api.get(
    source + "/git-publication/{revision}/executions",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="查看 Git 同步执行记录 | List Git sync executions",
    description=(
        "当前实例开关和当前配置最近 20 次执行。未安装查询函数时 items 为 null。 | "
        "Local worker switch and last 20 runs of the current publication. Null items means the projection is absent."
    ),
)
async def git_executions(
    library: ID, engine: ID, item: ID, revision: UUID, request: Request, ctx: Current
) -> GitExecutionHistory:
    publication = await current_git_publication(library, engine, item, ctx)
    if publication is None or publication.revision != revision:
        raise Conflict("publication is not current")
    db = ctx.access.db
    history = GitExecutionHistory(enabled=request.app.state.git_sync_enabled, items=None)
    async with db.transaction():
        user = ctx.access.user
        await require_library_member(db, user.tenant_id, library, user.tenant_membership_id, True, lock=True)
        installed, = await (await db.execute(
            "SELECT to_regprocedure('git_sync_history(bigint,bigint,bigint,bigint,uuid)') IS NOT NULL"
        )).fetchone()
        if installed:
            rows = await (await db.execute(
                """SELECT execution_id,trigger_type,status,result,started_at,duration_ms
                   FROM git_sync_history(%s,%s,%s,%s,%s)""",
                (user.tenant_id, library, engine, item, revision),
            )).fetchall()
            history.items = [
                GitExecution(execution_id=job, trigger_type=trigger, status=status, result=result,
                             started_at=start, duration_ms=duration)
                for job, trigger, status, result, start, duration in rows
            ]
    return history


@api.post(
    source + "/git-publication/{revision}/check",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="检查 Git 来源许可 | Check Git source approval",
    description=(
        "检查当前关联和库级许可，不打开原件或创建任务。 | "
        "Verify the current link and approval without opening content or starting a job."
    ),
)
async def check_git_publication(
    library: ID, engine: ID, item: ID, revision: UUID, request: Request, ctx: Current
) -> Response:
    publication = await current_git_publication(library, engine, item, ctx)
    if publication is None or publication.revision != revision:
        raise Conflict("publication is not current")
    tokens = request.app.state.runtime_tokens
    if tokens is None:
        return Response(status_code=503)
    origin = ctx.access.settings.system_url
    token = await tokens.token(ctx.access.user.tenant_id)
    async with httpx.AsyncClient(
        base_url=origin, transport=trace_transport(origin), trust_env=False, timeout=30
    ) as client:
        response = await client.post(
            "/api/v1/system/knowledge/git-source-checks",
            headers={"Authorization": "Bearer " + token},
            json=publication.model_dump(mode="json"),
        )
    if response.status_code == 403:
        raise PermissionError
    if response.status_code in (404, 409):
        raise Conflict("source changed")
    if response.status_code != 204:
        return Response(status_code=503)
    if await current_git_publication(library, engine, item, ctx) != publication:
        raise Conflict("publication changed")
    return Response(status_code=204)


@api.delete(
    source + "/git-publication/{revision}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="停用 Git 索引配置 | Stop a Git indexing configuration",
    description="保留审计记录，重新发布需要新许可。 | Retain history. A new publication needs fresh approval.",
)
async def stop_git_publication(library: ID, engine: ID, item: ID, revision: UUID, ctx: Current) -> Response:
    access = ctx.access
    doc = document(ctx, library, engine, item)
    await access.library(library, True)
    async with access.db.transaction():
        await require_library_member(access.db, doc.tenant, library, access.user.tenant_membership_id, True, lock=True)
        change = await access.db.execute(
            """UPDATE knowledge_git_publication SET stopped_at=clock_timestamp(), stopped_by=%s
               WHERE tenant=%s AND library=%s AND engine=%s AND item=%s AND revision=%s AND stopped_at IS NULL""",
            (access.user.principal_id, *doc.key, revision),
        )
        if change.rowcount != 1:
            raise Conflict("publication is not current")
    return Response(status_code=204)


@api.post(
    source,
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="关联 PDF | Link a PDF",
    description="用当前用户读取一个已扫描的数据项。 | Index one scanned item as the current user.",
)
async def link(library: ID, engine: ID, item: ID, ctx: Current) -> Revision:
    return await build(ctx, document(ctx, library, engine, item))


@api.post(
    "/{library}/engines/{engine}/items/{item}/text-link",
    status_code=201,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="关联 TXT 或 Markdown | Link TXT or Markdown",
    description=(
        "关联已由 Meta 识别的 TXT 或 Markdown 数据项。 | "
        "Link a TXT or Markdown item already identified by Meta."
    ),
)
async def link_text(library: ID, engine: ID, item: ID, ctx: Current) -> Revision:
    doc = document(ctx, library, engine, item)
    async with MetaClient(ctx.access.settings.meta_url, user_token=ctx.access._token) as meta:
        metadata = await meta.get(f"/api/v1/meta/items/{item}")
    target = text_target(doc, metadata)
    return await build(ctx, doc, target["format"])


IfGitChanged = Annotated[bool, QueryParam(description=(
    "仅在 Git 原件变化或旧索引未绑定版本时刷新，未变化时返回原版本。 | "
    "Refresh only a changed or unbound Git source. Return the same generation if unchanged."
))]


@api.post(
    source + "/generations/{generation}/refresh",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="刷新指定版本 | Refresh a generation",
    description="使用当前来源替换指定生效版本。 | Replace the specified active version from the current source.",
)
async def refresh(
    library: ID, engine: ID, item: ID, generation: UUID, ctx: Current, if_git_changed: IfGitChanged = False
) -> Revision:
    doc = document(ctx, library, engine, item)
    return await build(ctx, doc, replacing=generation, if_git_changed=if_git_changed)


@api.post(
    "/{library}/engines/{engine}/items/{item}/text-generations/{generation}/refresh",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="刷新文本版本 | Refresh a text generation",
    description="使用当前 TXT 或 Markdown 来源替换指定版本。 | Replace a text generation from the current source.",
)
async def refresh_text(
    library: ID, engine: ID, item: ID, generation: UUID, ctx: Current, if_git_changed: IfGitChanged = False
) -> Revision:
    doc = document(ctx, library, engine, item)
    async with MetaClient(ctx.access.settings.meta_url, user_token=ctx.access._token) as meta:
        metadata = await meta.get(f"/api/v1/meta/items/{item}")
    target = text_target(doc, metadata)
    return await build(ctx, doc, target["format"], replacing=generation, if_git_changed=if_git_changed)


@api.post(
    source + "/search",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="检索文档 | Search a document",
    description="仅在当前可读版本内检索，返回最多五处引用。 | Search one readable version and return up to five passages.",
)
async def search(library: ID, engine: ID, item: ID, body: Query, ctx: Current) -> list[Passage]:
    hits = await ctx.service.search(ctx.access, document(ctx, library, engine, item), body.query)
    return [
        Passage(generation=h.citation.generation, part=h.citation.part, text=h.text, page=h.page, bbox=h.bbox)
        for h in hits
    ]


@api.post(
    "/{library}/engines/{engine}/items/{item}/text-search",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="检索 TXT 或 Markdown | Search TXT or Markdown",
    description="返回文本片段和行号定位。 | Return text passages with line locations.",
)
async def search_text(library: ID, engine: ID, item: ID, body: Query, ctx: Current) -> list[TextPassage]:
    hits = await ctx.service.search(
        ctx.access,
        document(ctx, library, engine, item),
        body.query,
        allowed_formats=("text", "markdown"),
    )
    return [
        TextPassage(
            generation=h.citation.generation,
            part=h.citation.part,
            text=h.text,
            line_start=h.location["line_start"],
            line_end=h.location["line_end"],
        )
        for h in hits
    ]


def _search_page_context(ctx: Session, *, scope: str, library: int | None, body: SearchPageQuery, revision: str) -> SearchCursorContext:
    user = ctx.access.user
    if user.principal_id <= 0 or user.tenant_id is None or user.tenant_membership_id is None:
        raise PermissionError("unavailable search scope")
    filters = {"format": body.format, "directory": body.directory, "status": body.status}
    return SearchCursorContext.from_query(
        principal=user.principal_id,
        tenant=user.tenant_id,
        membership=user.tenant_membership_id,
        scope=scope,
        library=library,
        limit=body.limit,
        query=body.query,
        filters=filters,
        search_revision=revision,
        sort="relevance,id",
        observation_tag=f"auth-{user.authorization_version}",
        model_revision=ctx.service.profile,
    )


def _library_passage(hit) -> LibraryPassage:
    return LibraryPassage(
        generation=hit.citation.generation,
        part=hit.citation.part,
        text=hit.text,
        page=hit.page,
        bbox=hit.bbox,
        engine_id=hit.citation.document.engine,
        item_id=hit.citation.document.item,
        format=hit.location.get("type", "pdf"),
        line_start=hit.location.get("line_start"),
        line_end=hit.location.get("line_end"),
    )


def _tenant_passage(hit) -> TenantPassage:
    return TenantPassage(
        generation=hit.citation.generation,
        part=hit.citation.part,
        text=hit.text,
        page=hit.page,
        bbox=hit.bbox,
        library_id=hit.citation.document.library,
        engine_id=hit.citation.document.engine,
        item_id=hit.citation.document.item,
        format=hit.location.get("type", "pdf"),
        line_start=hit.location.get("line_start"),
        line_end=hit.location.get("line_end"),
    )


async def _search_page_cursor(ctx: Session, body: SearchPageQuery, *, scope: str, library: int | None) -> tuple[SearchCursorContext, int]:
    revision = await ctx.service.search_revision(
        ctx.access.user.tenant_id,
        library,
        body.format,
        body.directory,
    )
    expected = _search_page_context(ctx, scope=scope, library=library, body=body, revision=revision)
    if body.cursor is None:
        return expected, 0
    cursor = await ctx.cursor.decode(body.cursor, expected=expected)
    return expected, cursor.position


@api.post(
    "/search/page",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    response_model=TenantSearchPage,
    summary="分页检索当前租户知识库 | Search tenant libraries with continuation",
    description=(
        "在当前租户可读知识库中分页检索。首次请求不传 cursor，后续请求只携带服务返回的不透明 cursor。"
        "游标绑定主体、知识库范围、查询、筛选、索引版本和授权观察版本，变化时必须重新检索。 | "
        "Search readable libraries in the current tenant with an opaque continuation cursor."
    ),
)
async def search_tenant_page(body: SearchPageQuery, ctx: Current) -> TenantSearchPage:
    await ctx.access.require_permission(KNOWLEDGE_LIBRARY_READ)
    if body.directory is not None:
        raise InvalidSearchFilter("directory filter requires a library scope")
    expected, offset = await _search_page_cursor(ctx, body, scope="tenant", library=None)
    result = await ctx.service.search_tenant_page(
        ctx.access,
        ctx.access.user.tenant_id,
        body.query,
        body.limit,
        offset,
        body.format,
        body.status,
    )
    next_cursor = None
    if not result.exhausted:
        next_cursor = await ctx.cursor.issue(expected, position=result.next_offset)
    return TenantSearchPage(
        data=[_tenant_passage(hit) for hit in result.hits],
        page=SearchPageInfo(has_more=next_cursor is not None, next_cursor=next_cursor, stale_index=result.stale_index),
    )


@api.post(
    "/{library}/search/page",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    response_model=LibrarySearchPage,
    summary="分页检索知识库 | Search a library with continuation",
    description=(
        "在当前知识库中分页检索所有已关联且当前可读文档。首次请求不传 cursor，后续请求只携带服务返回的不透明 cursor。"
        "游标绑定主体、知识库、查询、筛选、索引版本和授权观察版本。 | "
        "Search every linked and currently readable document in a library with an opaque continuation cursor."
    ),
)
async def search_library_page(library: ID, body: SearchPageQuery, ctx: Current) -> LibrarySearchPage:
    await ctx.access.library(library, False)
    expected, offset = await _search_page_cursor(ctx, body, scope="library", library=library)
    result = await ctx.service.search_library_page(
        ctx.access,
        ctx.access.user.tenant_id,
        library,
        body.query,
        body.limit,
        offset,
        body.format,
        body.directory,
        body.status,
    )
    next_cursor = None
    if not result.exhausted:
        next_cursor = await ctx.cursor.issue(expected, position=result.next_offset)
    return LibrarySearchPage(
        data=[_library_passage(hit) for hit in result.hits],
        page=SearchPageInfo(has_more=next_cursor is not None, next_cursor=next_cursor, stale_index=result.stale_index),
    )


@api.post(
    "/search",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="检索当前租户知识库 | Search tenant libraries",
    description=(
        "在当前租户中检索本人可读知识库的有效版本，并返回库身份和引用位置。"
        "每个候选仍会逐库复核成员关系、Meta 可见性、Security 投影和版本状态。 | "
        "Search active generations in all readable libraries of the current tenant. "
        "Every candidate is rechecked against library membership, Meta visibility, "
        "Security projection and generation state. Use limit (1-20), offset, format "
        "and status=active for paging and filtering. Directory filtering requires a library scope."
    ),
)
async def search_tenant(body: SearchQuery, ctx: Current) -> list[TenantPassage]:
    await ctx.access.require_permission(KNOWLEDGE_LIBRARY_READ)
    if body.directory is not None:
        raise InvalidSearchFilter("directory filter requires a library scope")
    hits = await ctx.service.search_tenant(
        ctx.access,
        ctx.access.user.tenant_id,
        body.query,
        body.limit,
        body.offset,
        body.format,
        None,
        body.status,
    )
    return [
        TenantPassage(
            generation=h.citation.generation,
            part=h.citation.part,
            text=h.text,
            page=h.page,
            bbox=h.bbox,
            library_id=h.citation.document.library,
            engine_id=h.citation.document.engine,
            item_id=h.citation.document.item,
            format=h.location.get("type", "pdf"),
            line_start=h.location.get("line_start"),
            line_end=h.location.get("line_end"),
        )
        for h in hits
    ]


@api.post(
    "/{library}/search",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="检索知识库 | Search a library",
    description=(
        "在当前知识库的有效版本中检索，并返回文档身份和引用位置。支持 limit（1-20）、offset、format、directory 和 status=active 筛选。 | "
        "Search active generations in a readable library and return document identities with citations. "
        "Use limit (1-20), offset, format, directory and status=active for paging and filtering."
    ),
)
async def search_library(library: ID, body: SearchQuery, ctx: Current) -> list[LibraryPassage]:
    await ctx.access.library(library, False)
    hits = await ctx.service.search_library(
        ctx.access,
        ctx.access.user.tenant_id,
        library,
        body.query,
        body.limit,
        body.offset,
        body.format,
        body.directory,
        body.status,
    )
    return [
        LibraryPassage(
            generation=h.citation.generation,
            part=h.citation.part,
            text=h.text,
            page=h.page,
            bbox=h.bbox,
            engine_id=h.citation.document.engine,
            item_id=h.citation.document.item,
            format=h.location.get("type", "pdf"),
            line_start=h.location.get("line_start"),
            line_end=h.location.get("line_end"),
        )
        for h in hits
    ]


@api.get(
    source + "/generations/{generation}/citations/{part}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    response_class=Response,
    responses={200: {"content": {"application/pdf": {}}, "description": "原文 | Original PDF"}},
    summary="回看引用 | Open a citation",
    description="复核原件读取权限及摘要，内容变化返回 409 source_version_changed。 | Recheck access and digest. Changed content returns 409 source_version_changed.",
)
async def open_citation(
    library: ID, engine: ID, item: ID, generation: UUID, part: Annotated[int, Field(ge=0)], ctx: Current
):
    citation = Citation(document(ctx, library, engine, item), generation, part)
    data, location = await ctx.service.open(ctx.access, citation)
    protected_text = location.get("type") == "protected-text"
    return Response(
        content=data,
        media_type="text/plain" if protected_text else "application/pdf",
        headers={"Content-Disposition": "inline", "X-Content-Type-Options": "nosniff"},
    )


@api.get(
    "/{library}/engines/{engine}/items/{item}/text-generations/{generation}/citations/{part}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    summary="回看文本引用 | Open a text citation",
    description="复核权限与摘要后返回受保护文本及行号，内容变化返回 409 source_version_changed。 | Recheck access and digest before returning text and lines. Changed content returns 409 source_version_changed.",
)
async def open_text_citation(
    library: ID, engine: ID, item: ID, generation: UUID, part: Annotated[int, Field(ge=0)], ctx: Current
) -> TextPassage:
    text, location = await ctx.service.open_text(
        ctx.access, Citation(document(ctx, library, engine, item), generation, part)
    )
    return TextPassage(
        generation=generation,
        part=part,
        text=text,
        line_start=location["line_start"],
        line_end=location["line_end"],
    )


@api.delete(
    source + "/generations/{generation}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="解除关联 | Unlink a document",
    description="撤出指定版本，保留业务原件。 | Withdraw this version and keep the Business object.",
)
async def unlink(library: ID, engine: ID, item: ID, generation: UUID, ctx: Current) -> Response:
    doc = document(ctx, library, engine, item)
    await ctx.service.unlink(ctx.access, doc, generation)
    await clear_directory_binding(ctx, doc)
    await cleanup(ctx, doc)
    return Response(status_code=204)


@api.delete(
    "/{library}/engines/{engine}/items/{item}/text-generations/{generation}",
    status_code=204,
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="解除文本关联 | Unlink a text generation",
    description="撤出 TXT 或 Markdown 版本并清理索引。 | Withdraw a TXT or Markdown generation and clear its index.",
)
async def unlink_text(library: ID, engine: ID, item: ID, generation: UUID, ctx: Current) -> Response:
    doc = document(ctx, library, engine, item)
    await ctx.service.unlink(ctx.access, doc, generation)
    await clear_directory_binding(ctx, doc)
    await cleanup(ctx, doc)
    return Response(status_code=204)


app.include_router(api)
