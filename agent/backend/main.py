import asyncio
import logging
import uvicorn
from fastapi import Depends, FastAPI, Request
from fastapi.exceptions import RequestValidationError
from i18n import workspace_message
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from fastapi.security import HTTPBearer
from starlette.exceptions import HTTPException
from starlette.middleware.base import BaseHTTPMiddleware
from utils.logging_setup import setup_logging
from config import settings
from database import AsyncSessionLocal, close_db, init_db
from middleware.auth import auth_middleware
from api.sessions import router as sessions_router
from api.chat import router as chat_router
from api.runs import router as runs_router
from api.runs import ErrorResponse
from api.inference_scenario_bindings import router as inference_scenario_bindings_router
from services.runs import reconcile_orphaned_agent_runs
from services.runtime import current_runtime_instance_id
from utils.llm import AgentInferenceService
from addp_common.client import (
    ModuleRegistration,
    ModuleRegistryClient,
)
from addp_common.httptrace import runtime as trace_runtime
from addp_common.httpmetrics import start_optional as start_http_metrics
from addp_common.httpmetrics.server import HTTPObservationMiddleware
from addp_common import (
    ModuleReadyMiddleware,
    live_response,
    register_after_listener,
    ready_response,
    terminate_process_on_registration_failure,
)

# 最先初始化日志（在其他模块 import 之前）
setup_logging()
logger = logging.getLogger(__name__)

_API_PREFIX = "/api/v1/agent"
_bearer_auth = HTTPBearer(
    auto_error=False,
    scheme_name="BearerAuth",
    description="ADDP 用户访问令牌：Authorization: Bearer <token> | ADDP User Access Token",
)

app = FastAPI(
    title="ADDP Agent Service",
    description="ADDP 平台智能体服务 | ADDP Platform Agent Service",
    version="1.0.0",
    responses={422: {"model": ErrorResponse, "description": "请求参数不合法 | Invalid request parameters"}},
)


@app.exception_handler(RequestValidationError)
async def invalid_request_response(request: Request, _error: RequestValidationError):
    return JSONResponse(status_code=422, content={
        "error": workspace_message(request.headers.get('accept-language'), 'invalid_request'),
        "error_code": "invalid_request",
    })


@app.exception_handler(HTTPException)
async def http_error_response(_request: Request, error: HTTPException):
    return JSONResponse(
        status_code=error.status_code,
        content={"error": error.detail},
        headers=error.headers,
    )


_auth_error_responses = {
    401: {"model": ErrorResponse, "description": "认证失效 | Authentication required"},
    403: {"model": ErrorResponse, "description": "权限不足 | Permission denied"},
}

# CORS 配置
app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)

# 认证中间件
app.add_middleware(BaseHTTPMiddleware, dispatch=auth_middleware)

# 注册路由
app.include_router(
    sessions_router,
    prefix=_API_PREFIX,
    dependencies=[Depends(_bearer_auth)],
    responses=_auth_error_responses,
)
app.include_router(
    chat_router,
    prefix=_API_PREFIX,
    dependencies=[Depends(_bearer_auth)],
    responses=_auth_error_responses,
)
app.include_router(
    runs_router,
    prefix=_API_PREFIX,
    dependencies=[Depends(_bearer_auth)],
    responses=_auth_error_responses,
)
app.include_router(
    inference_scenario_bindings_router,
    prefix=_API_PREFIX,
    dependencies=[Depends(_bearer_auth)],
    responses=_auth_error_responses,
)


@app.get(
    "/health/live",
    summary="存活检查 | Liveness Check",
    openapi_extra={"x-addp-auth-mode": "public"},
)
async def health_live():
    return live_response("agent")


_registry_client: ModuleRegistryClient | None = None
_registry_task: asyncio.Task | None = None
_registry_monitor_task: asyncio.Task | None = None
_trace_close = None


def _module_registration() -> ModuleRegistration:
    service_url = f"http://{settings.SERVICE_HOST}:{settings.AGENT_BACKEND_PORT}"
    return ModuleRegistration(
        module_name="agent",
        module_url=service_url,

        health_check_url=f"{service_url}/health/ready",
        metadata={"module": "agent", "language": "python"},

    )


_registration = _module_registration()


def _readiness():
    return ready_response("agent", _registration, _registry_client)


app.add_middleware(ModuleReadyMiddleware, readiness=_readiness)
# Last installed user middleware runs outside readiness and authentication.
app.add_middleware(HTTPObservationMiddleware, module="agent")


@app.get(
    "/health/ready",
    summary="就绪检查 | Readiness Check",
    openapi_extra={"x-addp-auth-mode": "public"},
)
async def health_ready():
    from fastapi.responses import JSONResponse
    payload, ready = _readiness()
    return JSONResponse(payload, status_code=200 if ready else 503)


_http_metrics_source = None


@app.on_event("startup")
async def startup():
    global _registry_client, _registry_task, _registry_monitor_task, _trace_close
    _trace_close = trace_runtime.start_optional(_registration)
    global _http_metrics_source
    _registration.process_metrics = None
    _http_metrics_source = start_http_metrics(_registration)
    if _http_metrics_source is not None:
        _registration.process_metrics = _http_metrics_source.declaration
    try:
        await init_db()
        async with AsyncSessionLocal() as reconciliation_db:
            async with reconciliation_db.begin():
                reconciled = await reconcile_orphaned_agent_runs(
                    reconciliation_db,
                    runtime_instance_id=current_runtime_instance_id(),
                )
        if reconciled:
            logger.warning("已收敛 %d 个异常退出的 AgentRun", reconciled)
        AgentInferenceService.initialize()
        _registry_client = ModuleRegistryClient(settings.get_system_url(), AgentInferenceService.token_source())
        _registry_task = asyncio.create_task(
            register_after_listener(_registry_client, _registration, settings.AGENT_BACKEND_PORT)
        )
        _registry_monitor_task = asyncio.create_task(terminate_process_on_registration_failure(_registry_task))
    except BaseException:
        try:
            await close_db()
            await asyncio.to_thread(_trace_close)
        finally:
            _trace_close = None
            if _http_metrics_source is not None:
                await asyncio.to_thread(_http_metrics_source.close)
        raise


@app.on_event("shutdown")
async def shutdown():
    global _registry_client, _registry_task, _registry_monitor_task, _trace_close
    try:
        if _registry_monitor_task is not None:
            _registry_monitor_task.cancel()
            try:
                await _registry_monitor_task
            except asyncio.CancelledError:
                pass
        if _registry_task is not None:
            _registry_task.cancel()
            try:
                await _registry_task
            except asyncio.CancelledError:
                pass
        if _registry_client is not None:
            await _registry_client.close()
        _registry_task = None
        _registry_monitor_task = None
        _registry_client = None
        await AgentInferenceService.close()
    finally:
        try:
            await close_db()
            if _trace_close is not None:
                await asyncio.to_thread(_trace_close)
                _trace_close = None
        finally:
            if _http_metrics_source is not None:
                await asyncio.to_thread(_http_metrics_source.close)


if __name__ == "__main__":
    # 禁用 reload 避免进程匹配问题及性能开销
    uvicorn.run(
        "main:app",
        host="0.0.0.0",
        port=settings.AGENT_BACKEND_PORT,
        reload=False,
        log_config=None,
        log_level="info",
    )
