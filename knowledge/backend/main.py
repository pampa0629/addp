"""Knowledge API. All source operations are synchronous with the originating request."""

import os
from contextlib import AsyncExitStack, asynccontextmanager
from dataclasses import dataclass, field
from functools import partial
from pathlib import Path
from typing import Annotated
from uuid import UUID

import httpx
import psycopg
from access import RequestAccess, authenticate
from addp_common import live_response
from addp_common.client.inference import InferenceClient, InferenceError
from addp_common.client.service_token import OAuthServiceTokenSource, ServiceTokenError
from addp_common.httpmetrics.server import HTTPObservationMiddleware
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
from flow import Citation, Document, Knowledge
from pydantic import BaseModel, ConfigDict, Field, StringConstraints
from reader import read_pdf
from registry import readiness, registered
from search import SearchIndex


@dataclass(frozen=True)
class Settings:
    system_url: str
    meta_url: str
    manager_url: str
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
            env["KNOWLEDGE_DSN"],
            env.get("KNOWLEDGE_MODEL_PROFILE", "").strip(),
            int(env.get("KNOWLEDGE_DIMENSIONS", "0")),
            env["MEILISEARCH_URL"],
            env["KNOWLEDGE_SEARCH_KEY"],
            env.get("KNOWLEDGE_SERVICE_CLIENT_SECRET", ""),
            env.get("KNOWLEDGE_READER", ""),
            int(env.get("KNOWLEDGE_DOCREADER_PORT", "0")),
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
    if config.manager_url:
        binary = Path(config.reader)
        if (
            not binary.is_absolute()
            or not binary.is_file()
            or not os.access(binary, os.X_OK)
            or not 1 <= config.port <= 65535
        ):
            raise RuntimeError("missing PDF reader")
        app.state.parser = partial(
            read_pdf,
            [str(binary)],
            str(binary.parent),
            {
                "ADDP_DOCREADER_ADDRESS": f"127.0.0.1:{config.port}",
                "GRPC_TLS_ENABLED": "false",
                "GRPC_AUTH_TOKEN": os.getenv("GRPC_AUTH_TOKEN", ""),
            },
        )
    async with AsyncExitStack() as stack:
        app.state.index = SearchIndex(config.search_url, config.search_key, config.dimensions)
        await stack.enter_async_context(app.state.index.client)
        app.state.inference = None
        if config.profile or backend_port is not None:
            tokens = await stack.enter_async_context(
                OAuthServiceTokenSource(config.system_url, "addp-knowledge", config.secret)
            )
        if config.profile:
            app.state.inference = await stack.enter_async_context(InferenceClient(config.system_url, tokens))
        if backend_port is not None:
            await stack.enter_async_context(registered(app, config, tokens, int(backend_port)))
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


class Failure(BaseModel):
    error: str
    error_code: str


ERRORS = {
    400: ("invalid_request", "请求参数无效", "Invalid request"),
    401: ("unauthorized", "请重新登录", "Sign in again"),
    403: ("forbidden", "无权使用该资源", "Access denied"),
    409: ("conflict", "版本冲突，请刷新后重试", "Version conflict. Refresh and retry"),
    503: ("unavailable", "知识服务暂不可用", "Knowledge service unavailable"),
}


async def failure(request: Request, exc):
    status = 503
    if isinstance(exc, Unauthorized):
        status = 401
    elif isinstance(exc, PermissionError):
        status = 403
    elif isinstance(exc, RequestValidationError):
        status = 400
    elif isinstance(exc, psycopg.errors.UniqueViolation):
        status = 409
    elif isinstance(exc, httpx.HTTPStatusError) and exc.response.status_code in (401, 403, 404):
        status = 403
    code, zh, en = ERRORS[status]
    message = en if request.headers.get("accept-language", "").lower().startswith("en") else zh
    return JSONResponse({"error": message, "error_code": code}, status_code=status)


for error in (
    Unauthorized,
    PermissionError,
    RequestValidationError,
    httpx.HTTPError,
    psycopg.Error,
    InferenceError,
    ServiceTokenError,
    ValueError,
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


class LibraryPage(BaseModel):
    data: list[Library]
    total: int
    page: int
    page_size: int
    total_pages: int


class Query(Body):
    query: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=1024)]


class Revision(BaseModel):
    generation: UUID


class Passage(Revision):
    part: int
    text: str
    page: int
    bbox: tuple[float, float, float, float]


@dataclass
class Session:
    access: RequestAccess
    service: Knowledge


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
            RequestAccess(db, config, auth.credentials, user),
            Knowledge(db, state.parser, state.inference, config.profile, state.index),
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
    await access.library(library, True)
    await access.db.execute(
        "INSERT INTO library_member(tenant,library,membership) VALUES (%s,%s,%s) ON CONFLICT DO NOTHING",
        (access.user.tenant_id, library, membership),
    )
    return Response(status_code=204)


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
    await access.db.execute(
        "DELETE FROM library_member WHERE tenant=%s AND library=%s AND membership=%s",
        (access.user.tenant_id, library, membership),
    )
    return Response(status_code=204)


def document(ctx, library, engine, item):
    return Document(ctx.access.user.tenant_id, library, engine, item)


async def build(ctx, doc, replacing=None):
    await ctx.access.require_library(doc, "index")
    try:
        return Revision(generation=await ctx.service.link(ctx.access, doc, replacing=replacing))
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
    source + "/generations/{generation}/refresh",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_UPDATE),
    summary="刷新指定版本 | Refresh a generation",
    description="使用当前来源替换指定生效版本。 | Replace the specified active version from the current source.",
)
async def refresh(library: ID, engine: ID, item: ID, generation: UUID, ctx: Current) -> Revision:
    return await build(ctx, document(ctx, library, engine, item), replacing=generation)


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


@api.get(
    source + "/generations/{generation}/citations/{part}",
    openapi_extra=policy(KNOWLEDGE_LIBRARY_READ),
    response_class=Response,
    responses={200: {"content": {"application/pdf": {}}, "description": "原文 | Original PDF"}},
    summary="回看引用 | Open a citation",
    description="按使用者当前权限回看匹配引用的原件。 | Reauthorize before returning the matching source.",
)
async def open_citation(
    library: ID, engine: ID, item: ID, generation: UUID, part: Annotated[int, Field(ge=0)], ctx: Current
):
    citation = Citation(document(ctx, library, engine, item), generation, part)
    data, _ = await ctx.service.open(ctx.access, citation)
    return Response(
        content=data,
        media_type="application/pdf",
        headers={"Content-Disposition": "inline", "X-Content-Type-Options": "nosniff"},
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
    await cleanup(ctx, doc)
    return Response(status_code=204)


app.include_router(api)
