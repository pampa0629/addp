"""AG-UI 对话接口与消息历史。"""

import asyncio
import copy
import json
import logging
import httpx
import anyio
import uuid
from datetime import datetime
from typing import Annotated, Any, Literal
from uuid import UUID

from ag_ui.core import (
    ActivitySnapshotEvent,
    Interrupt,
    RunAgentInput,
    RunErrorEvent,
    RunFinishedEvent,
    RunFinishedInterruptOutcome,
    RunFinishedSuccessOutcome,
    RunStartedEvent,
    StateSnapshotEvent,
    TextMessageContentEvent,
    TextMessageEndEvent,
    TextMessageStartEvent,
    ToolCallArgsEvent,
    ToolCallEndEvent,
    ToolCallResultEvent,
    ToolCallStartEvent,
)
from ag_ui.encoder import EventEncoder
from fastapi import APIRouter, Depends, HTTPException, Query, Request, status
from fastapi.responses import StreamingResponse
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import func, select
from sqlalchemy.ext.asyncio import AsyncSession

from addp_common.client import InferenceError
from agents.main_agent import stream_agent_response
from i18n import reply_preference_resume_error
from agents.context import HISTORY_MESSAGE_LIMIT, build_context_window
from agents.events import AgentEvent
from api.runs import ErrorResponse
from authorization_permissions_generated import (
    AGENT_RUN_CREATE,
    AGENT_RUN_EXECUTE,
    AGENT_SESSION_READ,
)
from database import AsyncSessionLocal, get_db
from middleware.auth import require_permissions
from i18n import clarification_text_error, run_error_message, workspace_message
from models.interaction import Interaction
from models.message import Message
from models.run import AgentRun
from models.session import Session
from protocol.a2ui import (
    approval_request_surface,
    clarification_surface,
    map_view_surface,
    resource_picker_surface,
    table_preview_surface,
    transfer_config_check_surface,
    transfer_draft_snapshot_surface,
    workflow_dag_surface,
)
from services.interactions import (
    _load_owner_approval,
    InteractionAnswerError,
    InteractionTextAnswerError,
    InteractionNotFoundError,
    InteractionOwnerStateError,
    InteractionOwnerUnavailableError,
    InteractionStateError,
    create_clarification,
    create_owner_approval,
    format_resume_display,
    format_resume_message,
    resolve_interaction,
)
from services.messages import append_text_delta, bounded_message_parts
from agents.answer_stream import coalesce_events
from services.run_events import append_run_event
from services.runs import (
    AgentRunNotFoundError,
    AgentRunStateError,
    attach_step_facts,
    complete_run_step,
    create_agent_run,
    create_run_step,
    resume_agent_run,
    retry_agent_run,
    refresh_run_metrics,
    set_run_context_metrics,
    set_run_skill,
    set_run_status,
    summarize_tool_result,
    update_run_checkpoint,
)
from services.runtime import run_cancellation_registry
from services.sessions import archived_response, get_owned_session as _get_owned_session
from services.plans import PLAN_ACTIVITY, PLAN_TOOL, plan_todos, read_run_plan
from services.drafts import DRAFT_INSPECT, list_session_drafts, read_session_draft, read_checked_draft_step, draft_presentation, read_parameter_source
from agents.platform_conditions import CHECK_TOOL
from utils.summary import maybe_update_summary
from services.history import message_entries, message_window, project_messages, workspace_context


class AgentForwardedProps(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reply_detail: Literal["standard", "concise", "detailed"] = Field(
        default="standard", alias="replyDetail", description="新运行的回复表达偏好，不影响正式报告或业务权限 | Reply expression preference for a new run only",
    )


class AgentRunInput(RunAgentInput):
    forwarded_props: AgentForwardedProps = Field(default_factory=AgentForwardedProps, alias="forwardedProps")

router = APIRouter(prefix="", tags=["对话 | Chat"])
logger = logging.getLogger(__name__)

_A2UI_ACTIVITY_TYPE = "a2ui-surface"


class RetryAgentRunInput(BaseModel):
    model_config = ConfigDict(populate_by_name=True)

    run_id: str = Field(alias="runId", min_length=1, max_length=100)


class SessionMessageResponse(BaseModel):
    id: int
    protocol_message_id: str | None
    is_complete: bool = Field(description="是否已完整结束；未完成正文仅供回看，不进入后续上下文或摘要 | Complete output; partial text is display-only and excluded from later context and summaries")
    role: str
    content: str
    parts: list[dict[str, Any]]
    created_at: datetime


class HistoryPage(BaseModel):
    limit: int
    older_cursor: str | None
    newer_cursor: str | None


class SessionMessagePage(BaseModel):
    data: list[SessionMessageResponse]
    page: HistoryPage


class WorkspaceContext(BaseModel):
    goal: str
    pending_clarifications: int
    pending_approvals: int
    clarification_id: str | None


class MessageIndexEntry(BaseModel):
    key: str
    kind: str
    label: str | None = None
    locator: str | None = None
    interaction_id: str | None = None


class MessageIndexRow(BaseModel):
    message_id: int
    protocol_message_id: str | None
    created_at: datetime
    entries: list[MessageIndexEntry]


class MessageIndexPage(BaseModel):
    data: list[MessageIndexRow]
    page: HistoryPage


def _plain_text(content: Any) -> str:
    if isinstance(content, str):
        return content.strip()
    if isinstance(content, list):
        values = [part.get("text", "") for part in content if isinstance(part, dict) and part.get("type") == "text"]
        return "\n".join(value for value in values if value).strip()
    return ""


def _tool_input_projection(tool_name: str, arguments: Any) -> dict[str, Any]:
    if not isinstance(arguments, dict):
        return {}
    if tool_name != "workflow.run":
        return arguments
    if arguments.get("approval_id"):
        return {
            "approval_id": arguments.get("approval_id"),
            "request_fingerprint": arguments.get("request_fingerprint"),
        }
    workflow = arguments.get("workflow_definition")
    tasks = workflow.get("tasks") if isinstance(workflow, dict) else None
    return {
        "workflow_engine_id": arguments.get("workflow_engine_id"),
        "task_count": len(tasks) if isinstance(tasks, list) else None,
        "has_engine_specific": isinstance(arguments.get("engine_specific"), dict),
    }


def _parse_optional_datetime(value: Any) -> datetime | None:
    if not isinstance(value, str) or not value.strip():
        return None
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


async def _prefetch_owner_approvals(db, body, session_id, user_id, tenant_id, source_token, accept_language="zh-cn"):
    """Read owner status before session admission locks; never approve or write."""
    owner_ids = set()
    for entry in body.resume or []:
        if entry.status != 'resolved' or entry.payload != {'action': 'check'}:
            continue
        try:
            identity = UUID(entry.interrupt_id)
        except ValueError:
            continue  # The existing Interaction validation returns its precise error.
        interaction = (await db.execute(select(Interaction).where(
            Interaction.id == identity, Interaction.session_id == session_id, Interaction.user_id == user_id,
            Interaction.tenant_id == tenant_id, Interaction.kind == 'owner_approval', Interaction.status == 'pending',
        ))).scalar_one_or_none()
        if interaction:
            owner_ids.add((interaction.owner, interaction.owner_interaction_id))
    approvals = {}
    for owner, owner_id in sorted(owner_ids):
        try:
            approvals[(owner, owner_id)] = await _load_owner_approval(owner, owner_id, source_token)
        except httpx.HTTPStatusError as exc:
            if exc.response.status_code in {401, 403}:
                raise HTTPException(403, workspace_message(accept_language, 'owner_approval_forbidden')) from exc
            raise HTTPException(503, workspace_message(accept_language, 'owner_approval_unavailable')) from exc
        except httpx.HTTPError as exc:
            raise HTTPException(503, workspace_message(accept_language, 'owner_approval_unavailable')) from exc

    async def loader(owner, owner_id, token):
        if token != source_token or (owner, owner_id) not in approvals:
            raise InteractionOwnerUnavailableError
        return approvals[(owner, owner_id)]
    return loader


async def _save_user_input(
    db: AsyncSession,
    *,
    body: RunAgentInput,
    session: Session,
    user_id: int,
    tenant_id: int,
    source_token: str,
    accept_language: str = "zh-cn",
    owner_approval_loader=None,
) -> list[Interaction]:
    if body.resume:
        resolved_interactions: list[Interaction] = []
        for entry in body.resume:
            if entry.status != "resolved":
                raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="澄清已取消")
            try:
                interaction = await resolve_interaction(
                    db,
                    interaction_id=entry.interrupt_id,
                    session_id=session.id,
                    user_id=user_id,
                    tenant_id=tenant_id,
                    payload=entry.payload,
                    source_token=source_token,
                    owner_approval_loader=owner_approval_loader,
                )
            except InteractionNotFoundError as exc:
                raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="交互请求不存在") from exc
            except InteractionStateError as exc:
                raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="交互请求已处理") from exc
            except InteractionTextAnswerError as exc:
                raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST,
                                    detail=clarification_text_error(str(exc), accept_language)) from exc
            except InteractionAnswerError as exc:
                raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail=str(exc)) from exc
            except InteractionOwnerStateError as exc:
                labels = {
                    "pending": "审批尚未批准",
                    "rejected": "审批已拒绝",
                    "expired": "审批已过期",
                }
                raise HTTPException(
                    status_code=status.HTTP_409_CONFLICT,
                    detail=labels.get(str(exc), f"审批状态不可恢复: {exc}"),
                ) from exc
            except InteractionOwnerUnavailableError as exc:
                raise HTTPException(
                    status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                    detail=workspace_message(accept_language, "owner_approval_unavailable"),
                ) from exc

            resume_text = format_resume_message(interaction)
            db.add(
                Message(
                    session_id=session.id,
                    role="user",
                    content=resume_text,
                    protocol_message_id=f"resume:{interaction.id}",
                    parts=bounded_message_parts([{"type": "text", "text": format_resume_display(interaction)}]),
                )
            )
            resolved_interactions.append(interaction)
        session.updated_at = func.now()
        return resolved_interactions

    user_messages = [message for message in body.messages if message.role == "user"]
    if not user_messages:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="缺少用户消息")
    latest = user_messages[-1]
    content = _plain_text(latest.content)
    if not content:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="用户消息不能为空")

    existing = await db.execute(
        select(Message.id).where(
            Message.session_id == session.id,
            Message.protocol_message_id == latest.id,
        )
    )
    if existing.scalar_one_or_none() is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="消息已经处理")

    db.add(
        Message(
            session_id=session.id,
            role="user",
            content=content,
            protocol_message_id=latest.id,
            parts=bounded_message_parts([{"type": "text", "text": content}]),
        )
    )
    if not session.title:
        session.title = content[:30]
    session.updated_at = func.now()
    return []


async def _load_agent_history(
    db: AsyncSession,
    session_id: int,
    *,
    max_message_id: int | None = None,
) -> tuple[list[dict[str, Any]], int]:
    conditions = [Message.session_id == session_id, Message.is_complete.is_(True)]
    if max_message_id is not None:
        conditions.append(Message.id <= max_message_id)
    total_result = await db.execute(
        select(func.count(Message.id)).where(*conditions)
    )
    result = await db.execute(
        select(Message)
        .where(*conditions)
        .order_by(Message.created_at.desc(), Message.id.desc())
        .limit(HISTORY_MESSAGE_LIMIT)
    )
    rows = list(reversed(result.scalars().all()))
    messages = [
        {"role": row.role, "content": row.content}
        for row in rows
        if row.role in {"user", "assistant"} and row.content
    ]
    return messages, int(total_result.scalar_one())


async def _load_retry_boundary_message(
    db: AsyncSession,
    *,
    agent_run: AgentRun,
    session_id: int,
) -> Message:
    submitted_message_id = (agent_run.checkpoint or {}).get("submitted_message_id")
    if not isinstance(submitted_message_id, str) or not submitted_message_id:
        raise AgentRunStateError("历史 AgentRun 缺少原始用户消息，无法自动重试，请重新发起请求")
    result = await db.execute(
        select(Message)
        .where(
            Message.session_id == session_id,
            Message.role == "user",
            Message.protocol_message_id == submitted_message_id,
            Message.is_complete.is_(True),
        )
        .limit(2)
    )
    matches = result.scalars().all()
    if len(matches) != 1:
        raise AgentRunStateError("无法唯一确定原始用户消息，无法重试，请重新发起请求")
    return matches[0]


async def _persist_checkpoint_event(
    event: AgentEvent, agent_run_id: UUID, tool_steps: dict,
    *, request: Request, cancellation_signal: asyncio.Event,
) -> None:
    """Acknowledge only after commit; the Harness waits before an owner write."""
    committed = event.checkpoint_committed
    try:
        tool_call_id = str(event.payload.get("tool_call_id") or "")
        async with AsyncSessionLocal() as run_db:
            async with run_db.begin():
                await update_run_checkpoint(
                    run_db, agent_run_id=agent_run_id, checkpoint=event.payload["checkpoint"],
                )
                if tool_call_id in tool_steps:
                    await attach_step_facts(
                        run_db, step_id=tool_steps[tool_call_id], facts=event.payload.get("facts") or {},
                    )
        if committed is not None:
            disconnected = await request.is_disconnected()
            if cancellation_signal.is_set():
                raise asyncio.CancelledError
            if disconnected:
                raise ConnectionAbortedError("client_disconnected")
    except BaseException:
        if committed is not None and not committed.done():
            committed.cancel()
        raise
    if committed is not None and not committed.done():
        committed.set_result(None)


async def _project_assistant_message(db, *, session_id, message_id, content, parts, complete):
    if not content and not parts:
        return
    result = await db.execute(select(Message).where(
        Message.session_id == session_id, Message.protocol_message_id == message_id,
    ))
    message = result.scalar_one_or_none()
    if message is None:
        message = Message(session_id=session_id, role="assistant", protocol_message_id=message_id)
        db.add(message)
    message.content = content
    message.parts = bounded_message_parts(parts)
    message.is_complete = complete


async def _save_assistant_message(*, session_id, message_id, content, parts, agent_run_id, complete=True, final_status=None, failure=None):
    async with AsyncSessionLocal() as db:
        async with db.begin():
            run = (await db.execute(select(AgentRun).where(AgentRun.id == agent_run_id).with_for_update())).scalar_one()
            if run.status not in {'running', 'waiting'}:
                raise asyncio.CancelledError
            await _project_assistant_message(db, session_id=session_id, message_id=message_id,
                content=content, parts=parts, complete=complete)
            if final_status is not None:
                await set_run_status(db, agent_run_id=agent_run_id, status=final_status, **(failure or {}))
    asyncio.create_task(maybe_update_summary(session_id))


@router.post(
    "/chat",
    summary="运行智能体 | Run Agent",
    description=(
        "接收本人会话的 AG-UI RunAgentInput，返回 AG-UI SSE。文字回答澄清使用 resume，"
        "显式携带 interruptId 与 payload={text:字符串}，上限 2000 字符，恢复同一 AgentRun。"
        "文字不批准创建或 owner 操作。 | Accept owned-session AG-UI input and return SSE. "
        "Answer a clarification via resume with its interruptId and payload={text:string}, "
        "at most 2000 characters, to resume the same AgentRun. Text does not approve writes. "
        "Transfer 审批检查收到正式 expired 后完成本次等待并返回未启动提示，不续期或启动。 | "
        "A formal expired Transfer approval ends the wait with a no-start result, without renewal or execution."
    ),
    dependencies=[Depends(require_permissions(AGENT_RUN_CREATE, AGENT_RUN_EXECUTE))],
    openapi_extra={
        "x-ai-hint": "threadId 指定已有会话；新目标使用 messages；当前澄清的选项或文字回答使用 resume，不创建新 Run。 | Use messages for a new goal and resume for the current clarification, without creating a new Run.",
        "x-addp-auth-mode": "permission",
        "x-addp-required-permissions": [AGENT_RUN_CREATE, AGENT_RUN_EXECUTE],
    },
    response_class=StreamingResponse,
    responses={
        200: {"content": {"text/event-stream": {}}},
        400: {"model": ErrorResponse, "description": "澄清回答或输入无效 | Invalid clarification answer or input"},
        404: {"model": ErrorResponse, "description": "会话或交互不存在 | Session or interaction not found"},
        409: {"model": ErrorResponse, "description": "交互或运行状态不可恢复 | Interaction or run cannot be resumed"},
        503: {"model": ErrorResponse, "description": "Owner 审批状态不可用 | Owner approval state unavailable"},
    },
)
async def chat(request: Request, body: AgentRunInput, db: AsyncSession = Depends(get_db)):
    preferences = AgentForwardedProps.model_validate(body.forwarded_props)
    if body.resume and "reply_detail" in preferences.model_fields_set:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST,
                            detail=reply_preference_resume_error(request.headers.get("accept-language", "zh-cn")))
    try:
        session_id = int(body.thread_id)
    except (TypeError, ValueError) as exc:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="threadId 必须是会话 ID") from exc

    user_id = int(request.state.principal_id)
    tenant_id = int(request.state.tenant_id)
    owner_approval_loader = None
    if body.resume:
        candidate_session = await _get_owned_session(db, session_id, user_id, tenant_id)
        if candidate_session.archived:
            return archived_response(request)
        owner_approval_loader = await _prefetch_owner_approvals(db, body, session_id, user_id, tenant_id, request.state.token, request.headers.get("accept-language", "zh-cn"))
    session = await _get_owned_session(db, session_id, user_id, tenant_id, lock=True)
    if session.archived:
        return archived_response(request)

    retry_run_id = getattr(request.state, "agent_run_retry_id", None)
    retry_boundary = None
    resumed_from_interaction = False
    try:
        if retry_run_id is not None:
            agent_run = await retry_agent_run(
                db,
                agent_run_id=UUID(str(retry_run_id)),
                session_id=session_id,
                user_id=user_id,
                tenant_id=tenant_id,
            )
            retry_boundary = await _load_retry_boundary_message(
                db, agent_run=agent_run, session_id=session_id,
            )
        else:
            resolved_interactions = await _save_user_input(
                db,
                body=body,
                session=session,
                user_id=user_id,
                tenant_id=tenant_id,
                source_token=request.state.token,
                accept_language=request.headers.get("accept-language", "zh-cn"),
                owner_approval_loader=owner_approval_loader,
            )
            if resolved_interactions:
                resumed_from_interaction = True
                agent_run = await resume_agent_run(
                    db,
                    interactions=resolved_interactions,
                    session_id=session_id,
                    user_id=user_id,
                    tenant_id=tenant_id,
                )
            else:
                agent_run = await create_agent_run(
                    db,
                    session_id=session_id,
                    user_id=user_id,
                    tenant_id=tenant_id,
                    protocol_run_id=body.run_id,
                    reply_detail=preferences.reply_detail,
                    submitted_message_id=next(message.id for message in reversed(body.messages) if message.role == "user"),
                    submitted_content=next(_plain_text(message.content) for message in reversed(body.messages) if message.role == "user"),
                )
        current_plan = await read_run_plan(db, agent_run.id, user_id, tenant_id) if (resumed_from_interaction or retry_run_id) else []
    except AgentRunNotFoundError as exc:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="AgentRun 不存在") from exc
    except (AgentRunStateError, ValueError) as exc:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail=str(exc)) from exc
    await db.commit()
    raw_history, total_message_count = await _load_agent_history(
        db,
        session_id,
        max_message_id=retry_boundary.id if retry_boundary is not None else None,
    )
    history, session_summary, context_metrics = build_context_window(
        raw_history,
        None if retry_boundary is not None else session.summary or None,
        input_message_count=total_message_count,
    )
    agent_run_id = agent_run.id
    run_checkpoint = copy.deepcopy(agent_run.checkpoint)
    draft_catalog = [] if resumed_from_interaction else await list_session_drafts(
        db, session_id=session_id, user_id=user_id, tenant_id=tenant_id,
    )

    async def draft_reader(reference):
        async with AsyncSessionLocal() as draft_db:
            return await read_session_draft(draft_db, reference, session_id=session_id, user_id=user_id, tenant_id=tenant_id)

    async def parameter_reader(reference):
        async with AsyncSessionLocal() as source_db:
            return await read_parameter_source(source_db, reference, agent_run_id=agent_run_id,
                session_id=session_id, user_id=user_id, tenant_id=tenant_id)

    encoder = EventEncoder(request.headers.get("accept"))
    async with AsyncSessionLocal() as metrics_db:
        async with metrics_db.begin():
            await set_run_context_metrics(
                metrics_db,
                agent_run_id=agent_run_id,
                context_metrics=context_metrics,
            )

    async def generate():
        assistant_message_id = str(uuid.uuid4())
        full_text = ""
        parts: list[dict[str, Any]] = []
        text_started = False
        tool_steps: dict[str, Any] = {}
        cancellation_signal = run_cancellation_registry.activate(agent_run_id)
        invocation_finished = False
        events = None

        def present(presentation):
            surface_id = f"surface:{uuid.uuid4()}"
            builder = {
                "workflow_dag": lambda: workflow_dag_surface(surface_id, presentation["workflow"]),
                "table_preview": lambda: table_preview_surface(surface_id, presentation),
                "map_view": lambda: map_view_surface(surface_id, presentation),
                "transfer_config_check": lambda: transfer_config_check_surface(surface_id, presentation),
                "transfer_draft_snapshot": lambda: transfer_draft_snapshot_surface(surface_id, presentation),
            }.get(presentation.get("kind"))
            if builder is None:
                return None
            content = {"operations": builder()}
            parts.append({"type": "presentation_ref", "protocol": "a2ui", "catalog_id": "addp.catalog/v1",
                          "surface_id": surface_id, "activity_type": _A2UI_ACTIVITY_TYPE, "content": content})
            return ActivitySnapshotEvent(message_id=f"activity:{uuid.uuid4()}", activity_type=_A2UI_ACTIVITY_TYPE, content=content)

        async def emit(protocol_event: Any) -> str:
            event_payload = protocol_event.model_dump(mode="json", by_alias=True, exclude_none=True)
            async with AsyncSessionLocal() as event_db:
                async with event_db.begin():
                    if event_payload.get("type") in {"TEXT_MESSAGE_CONTENT", "ACTIVITY_SNAPSHOT"}:
                        locked_run = (await event_db.execute(select(AgentRun).where(
                            AgentRun.id == agent_run_id).with_for_update())).scalar_one()
                        if locked_run.status not in {"running", "waiting"}:
                            raise asyncio.CancelledError
                        await _project_assistant_message(event_db, session_id=session_id,
                            message_id=assistant_message_id, content=full_text, parts=parts, complete=False)
                    persisted = await append_run_event(
                        event_db,
                        agent_run_id=agent_run_id,
                        protocol_invocation_id=body.run_id,
                        event_payload=event_payload,
                    )
            if event_payload.get("type") in {"RUN_FINISHED", "RUN_ERROR"}:
                async with AsyncSessionLocal() as metrics_db:
                    async with metrics_db.begin():
                        await refresh_run_metrics(metrics_db, agent_run_id=agent_run_id)
            encoded = encoder.encode(protocol_event)
            return f"id: {persisted.sequence}\n{encoded}" if persisted is not None else encoded

        def append_result_ref(result_ref: Any) -> None:
            if not isinstance(result_ref, dict):
                return
            if not all(isinstance(result_ref.get(key), str) and result_ref[key] for key in ("schema", "owner_module", "kind", "ref")):
                return
            part = {"type": "result_ref", **result_ref}
            if part not in parts:
                parts.append(part)

        try:
            yield await emit(
                RunStartedEvent(thread_id=body.thread_id, run_id=body.run_id, parent_run_id=body.parent_run_id)
            )
            yield await emit(
                StateSnapshotEvent(
                    snapshot={"sessionId": session_id, "agentRunId": str(agent_run_id), "status": "running"}
                )
            )

            events = coalesce_events(stream_agent_response(
                history,
                user_id,
                tenant_id,
                request.state.token,
                str(agent_run_id),
                session_summary=session_summary,
                checkpoint=run_checkpoint,
                forced_skill_name=(agent_run.skill_name if (resumed_from_interaction or retry_run_id) else None),
                accept_language=request.headers.get("accept-language", "zh-cn"),
                draft_catalog=draft_catalog, draft_reader=draft_reader, parameter_reader=parameter_reader, plan=current_plan,
            ), cancellation_signal)
            async for event in events:
                if await request.is_disconnected():
                    if event.checkpoint_committed is not None and not event.checkpoint_committed.done():
                        event.checkpoint_committed.cancel()
                    raise ConnectionAbortedError("client_disconnected")
                if cancellation_signal.is_set():
                    if event.checkpoint_committed is not None and not event.checkpoint_committed.done():
                        event.checkpoint_committed.cancel()
                    return

                if event.kind == "text":
                    delta = str(event.payload.get("delta") or "")
                    if not delta:
                        continue
                    if not text_started:
                        text_started = True
                        yield await emit(
                            TextMessageStartEvent(message_id=assistant_message_id, role="assistant")
                        )
                    full_text += delta
                    append_text_delta(parts, delta)
                    yield await emit(
                        TextMessageContentEvent(message_id=assistant_message_id, delta=delta)
                    )
                    continue

                if event.kind == "run_failed":
                    # 失败由 Runtime 边界确定，不再让模型决定是否换路或宣称成功。
                    error_code = str(event.payload["error_code"])
                    error_message = run_error_message(request.headers.get("accept-language", "zh-cn"), error_code)
                    if not text_started:
                        yield await emit(TextMessageStartEvent(message_id=assistant_message_id, role="assistant"))
                    delta = ("\n\n" if full_text else "") + error_message
                    full_text += delta
                    append_text_delta(parts, delta)
                    yield await emit(TextMessageContentEvent(message_id=assistant_message_id, delta=delta))
                    yield await emit(TextMessageEndEvent(message_id=assistant_message_id))
                    await _save_assistant_message(
                        agent_run_id=agent_run_id, complete=False, final_status="failed",
                        failure=dict(error_source=event.payload["error_source"], error_code=error_code, error_message=error_message),
                        session_id=session_id, message_id=assistant_message_id, content=full_text, parts=parts,
                    )
                    invocation_finished = True
                    yield await emit(StateSnapshotEvent(snapshot={
                        "sessionId": session_id, "agentRunId": str(agent_run_id), "status": "failed",
                    }))
                    yield await emit(RunErrorEvent(message=error_message, code=error_code))
                    return

                if event.kind == 'plan':
                    content = {'agent_run_id': str(agent_run_id), 'todos': plan_todos(event.payload['todos'])}
                    activity_id = f'plan:{assistant_message_id}'
                    plan_part = {'type': 'presentation_ref', 'protocol': 'ag-ui', 'activity_type': PLAN_ACTIVITY,
                                 'surface_id': activity_id, 'content': content}
                    for index, part in enumerate(parts):
                        if part.get('surface_id') == activity_id:
                            parts[index] = plan_part
                            break
                    else:
                        parts.append(plan_part)
                    yield await emit(ActivitySnapshotEvent(message_id=activity_id, activity_type=PLAN_ACTIVITY, content=content))
                    continue

                if event.kind == "run_state":
                    async with AsyncSessionLocal() as run_db:
                        async with run_db.begin():
                            await set_run_skill(
                                run_db,
                                agent_run_id=agent_run_id,
                                skill_name=event.payload.get("skill_name"),
                            )
                    continue

                if event.kind == "tool_start":
                    tool_call_id = str(event.payload["tool_call_id"])
                    async with AsyncSessionLocal() as run_db:
                        async with run_db.begin():
                            step = await create_run_step(
                                run_db,
                                agent_run_id=agent_run_id,
                                protocol_invocation_id=body.run_id,
                                step_type="runtime" if event.payload["tool_name"] in {DRAFT_INSPECT, PLAN_TOOL} else "tool_call",
                                tool_call_id=tool_call_id,
                                tool_name=str(event.payload["tool_name"]),
                                input_data=_tool_input_projection(
                                    str(event.payload["tool_name"]),
                                    event.payload.get("args") or {},
                                ),
                            )
                            tool_steps[tool_call_id] = step.id
                    yield await emit(
                        ToolCallStartEvent(
                            tool_call_id=tool_call_id,
                            tool_call_name=str(event.payload["tool_name"]),
                            parent_message_id=assistant_message_id,
                        )
                    )
                    yield encoder.encode(
                        ToolCallArgsEvent(
                            tool_call_id=tool_call_id,
                            delta=json.dumps(event.payload.get("args") or {}, ensure_ascii=False),
                        )
                    )
                    yield encoder.encode(ToolCallEndEvent(tool_call_id=tool_call_id))
                    continue

                if event.kind == "checkpoint":
                    await _persist_checkpoint_event(
                        event, agent_run_id, tool_steps,
                        request=request, cancellation_signal=cancellation_signal,
                    )
                    continue

                if event.kind == "result_ref":
                    append_result_ref(event.payload.get("result_ref"))
                    continue

                if event.kind == "tool_result":
                    tool_call_id = str(event.payload["tool_call_id"])
                    if tool_call_id in tool_steps:
                        async with AsyncSessionLocal() as run_db:
                            async with run_db.begin():
                                await complete_run_step(
                                    run_db,
                                    step_id=tool_steps[tool_call_id],
                                    status="failed" if event.payload.get("is_error") else "completed",
                                    output_summary=summarize_tool_result(
                                        str(event.payload.get("content") or "")
                                    ),
                                    error_source=event.payload.get("error_source"),
                                    error_code=event.payload.get("error_code"),
                                    error_message=(run_error_message(
                                        request.headers.get("accept-language", "zh-cn"),
                                        event.payload.get("error_code"),
                                    ) if event.payload.get("is_error") else None),
                                )
                    yield await emit(
                        ToolCallResultEvent(
                            message_id=str(uuid.uuid4()),
                            tool_call_id=tool_call_id,
                            content=str(event.payload.get("content") or ""),
                            role="tool",
                        )
                    )
                    if event.payload.get("tool_name") == CHECK_TOOL and not event.payload.get("is_error") and tool_call_id in tool_steps:
                        async with AsyncSessionLocal() as draft_db:
                            snapshot = await read_checked_draft_step(draft_db, tool_steps[tool_call_id],
                                session_id=session_id, user_id=user_id, tenant_id=tenant_id)
                        yield await emit(present(draft_presentation(snapshot)))
                    continue

                if event.kind == "presentation":
                    activity = present(event.payload)
                    if activity is not None:
                        yield await emit(activity)
                    continue

                if event.kind == "interaction_required":
                    interaction_kind = str(event.payload.get("interaction_kind") or "clarification")
                    async with AsyncSessionLocal() as interaction_db:
                        async with interaction_db.begin():
                            if interaction_kind == "owner_approval":
                                interaction = await create_owner_approval(
                                    interaction_db,
                                    session_id=session_id,
                                    user_id=user_id,
                                    tenant_id=tenant_id,
                                    agent_run_id=agent_run_id,
                                    tool_call_id=event.payload.get("tool_call_id"),
                                    owner=str(event.payload.get("owner") or "develop"),
                                    owner_interaction_id=str(event.payload["owner_interaction_id"]),
                                    open_url=str(event.payload.get("open_url") or ""),
                                    request_fingerprint=str(event.payload["request_fingerprint"]),
                                    request_summary=event.payload.get("request_summary") or {},
                                    expires_at=_parse_optional_datetime(event.payload.get("expires_at")),
                                )
                            else:
                                interaction = await create_clarification(
                                    interaction_db,
                                    session_id=session_id,
                                    user_id=user_id,
                                    tenant_id=tenant_id,
                                    agent_run_id=agent_run_id,
                                    tool_call_id=event.payload.get("tool_call_id"),
                                    prompt=str(event.payload.get("prompt") or "请选择数据源"),
                                    candidates=event.payload.get("candidates") or [],
                                )
                            await set_run_status(
                                interaction_db,
                                agent_run_id=agent_run_id,
                                status="waiting",
                            )
                            interaction_id = str(interaction.id)
                            interaction_options = list(interaction.options)
                            interaction_prompt = interaction.prompt

                    surface_id = f"surface:{uuid.uuid4()}"
                    if interaction_kind == "owner_approval":
                        operations = approval_request_surface(
                            surface_id,
                            interaction_id=interaction_id,
                            owner=interaction.owner,
                            owner_interaction_id=str(interaction.owner_interaction_id),
                            open_url=str(interaction.open_url),
                            request_fingerprint=str(interaction.owner_request_fingerprint),
                            request_summary=interaction.request_summary or {},
                            expires_at=(interaction.expires_at.isoformat() if interaction.expires_at else None),
                        )
                    else:
                        if (
                            event.payload.get("reason") == "data_source_ambiguous"
                            and interaction_options
                            and all(
                                isinstance(option.get("value"), str)
                                and option["value"].startswith("addp://")
                                and isinstance(option.get("candidate"), dict)
                                and option["candidate"].get("locator") == option["value"]
                                for option in interaction_options
                            )
                        ):
                            operations = resource_picker_surface(
                                surface_id,
                                interaction_id=interaction_id,
                                prompt=interaction_prompt,
                                options=interaction_options,
                            )
                        else:
                            operations = clarification_surface(
                                surface_id,
                                interaction_id=interaction_id,
                                prompt=interaction_prompt,
                                options=interaction_options,
                            )
                    content = {"operations": operations}
                    parts.extend(
                        [
                            {
                                "type": "interaction_ref",
                                "interaction_id": interaction_id,
                                "kind": interaction_kind,
                                "owner": interaction.owner,
                                "status": "pending",
                                **(
                                    {
                                        "owner_interaction_id": interaction.owner_interaction_id,
                                        "open_url": interaction.open_url,
                                    }
                                    if interaction_kind == "owner_approval"
                                    else {}
                                ),
                            },
                            {
                                "type": "presentation_ref",
                                "protocol": "a2ui",
                                "catalog_id": "addp.catalog/v1",
                                "surface_id": surface_id,
                                "interaction_id": interaction_id,
                                "activity_type": _A2UI_ACTIVITY_TYPE,
                                "content": content,
                            },
                        ]
                    )
                    yield await emit(
                        ActivitySnapshotEvent(
                            message_id=f"activity:{uuid.uuid4()}",
                            activity_type=_A2UI_ACTIVITY_TYPE,
                            content=content,
                        )
                    )
                    if text_started:
                        yield await emit(TextMessageEndEvent(message_id=assistant_message_id))
                    await _save_assistant_message(
                        agent_run_id=agent_run_id, final_status="waiting",
                        session_id=session_id,
                        message_id=assistant_message_id,
                        content=full_text or interaction_prompt,
                        parts=parts,
                    )
                    invocation_finished = True
                    interrupt = Interrupt(
                        id=interaction_id,
                        reason=(
                            "owner_approval_required"
                            if interaction_kind == "owner_approval"
                            else str(event.payload.get("reason") or "missing_input")
                        ),
                        message=interaction_prompt,
                        tool_call_id=event.payload.get("tool_call_id"),
                        response_schema=interaction.response_schema,
                    )
                    yield await emit(
                        StateSnapshotEvent(
                            snapshot={
                                "sessionId": session_id,
                                "agentRunId": str(agent_run_id),
                                "status": "waiting",
                            }
                        )
                    )
                    yield await emit(
                        RunFinishedEvent(
                            thread_id=body.thread_id,
                            run_id=body.run_id,
                            outcome=RunFinishedInterruptOutcome(interrupts=[interrupt]),
                        )
                    )
                    return

            if text_started:
                yield await emit(TextMessageEndEvent(message_id=assistant_message_id))
            await _save_assistant_message(
                agent_run_id=agent_run_id, final_status="completed",
                session_id=session_id,
                message_id=assistant_message_id,
                content=full_text,
                parts=parts,
            )
            invocation_finished = True
            yield await emit(
                StateSnapshotEvent(
                    snapshot={
                        "sessionId": session_id,
                        "agentRunId": str(agent_run_id),
                        "status": "completed",
                    }
                )
            )
            yield await emit(
                RunFinishedEvent(
                    thread_id=body.thread_id,
                    run_id=body.run_id,
                    outcome=RunFinishedSuccessOutcome(),
                )
            )
        except Exception as exc:
            client_disconnected = isinstance(exc, ConnectionAbortedError)
            logger.error(
                "智能体运行失败: session_id=%s run_id=%s error_type=%s",
                session_id,
                body.run_id,
                type(exc).__name__,
            )
            error_code = "client_disconnected" if client_disconnected else "runtime_exception"
            if isinstance(exc, InferenceError) and exc.error_code == "inference_upstream_unavailable":
                error_code = exc.error_code
            error_message = run_error_message(request.headers.get("accept-language", "zh-cn"), error_code)
            async with AsyncSessionLocal() as run_db:
                async with run_db.begin():
                    run = (await run_db.execute(select(AgentRun).where(
                        AgentRun.id == agent_run_id).with_for_update())).scalar_one()
                    if run.status not in {"running", "waiting"}:
                        return
                    await set_run_status(
                        run_db,
                        agent_run_id=agent_run_id,
                        status="failed",
                        error_source="client" if client_disconnected else "runtime",
                        error_code=error_code,
                        error_message=error_message,
                    )
            failed_state = await emit(StateSnapshotEvent(snapshot={
                "sessionId": session_id, "agentRunId": str(agent_run_id), "status": "failed",
            }))
            failed_event = await emit(RunErrorEvent(message=error_message, code=error_code))
            invocation_finished = True
            yield failed_state
            yield failed_event
        finally:
            try:
                with anyio.CancelScope(shield=True):
                    if events is not None:
                        await events.aclose()
                if not invocation_finished:
                    # Starlette cancels the streaming task on disconnect, including while the model is blocked.
                    # Shield only the bounded database cleanup; never detach model generation.
                    with anyio.CancelScope(shield=True):
                        async with AsyncSessionLocal() as run_db:
                            async with run_db.begin():
                                run = (await run_db.execute(select(AgentRun).where(
                                    AgentRun.id == agent_run_id).with_for_update())).scalar_one()
                                if run.status in {"running", "waiting"}:
                                    message = run_error_message(request.headers.get("accept-language", "zh-cn"), "client_disconnected")
                                    await set_run_status(run_db, agent_run_id=agent_run_id, status="failed",
                                        error_source="client", error_code="client_disconnected",
                                        error_message=message)
                                    await append_run_event(run_db, agent_run_id=agent_run_id,
                                        protocol_invocation_id=body.run_id,
                                        event_payload=RunErrorEvent(message=message,
                                            code="client_disconnected").model_dump(mode="json", by_alias=True, exclude_none=True))
            finally:
                run_cancellation_registry.release(agent_run_id, cancellation_signal)

    return StreamingResponse(
        generate(),
        media_type=encoder.get_content_type(),
        headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
    )


@router.post(
    "/runs/{agent_run_id}/retry",
    summary="重试智能体运行 | Retry agent run",
    description="仅重试失败的 AgentRun，并以新的协议调用 ID 返回 AG-UI SSE；不会创建第二个 AgentRun。",
    dependencies=[Depends(require_permissions(AGENT_RUN_EXECUTE))],
    response_class=StreamingResponse,
    responses={200: {"content": {"text/event-stream": {}}}},
    openapi_extra={
        "x-ai-hint": "runId 是本次重试的协议调用 ID；仅接受 failed AgentRun，取消态不允许重试。",
        "x-addp-auth-mode": "permission",
        "x-addp-required-permissions": [AGENT_RUN_EXECUTE],
    },
)
async def retry_chat(
    agent_run_id: UUID,
    request: Request,
    body: RetryAgentRunInput,
    db: AsyncSession = Depends(get_db),
):
    user_id = int(request.state.principal_id)
    tenant_id = int(request.state.tenant_id)
    result = await db.execute(
        select(AgentRun).where(
            AgentRun.id == agent_run_id,
            AgentRun.user_id == user_id,
            AgentRun.tenant_id == tenant_id,
        )
    )
    run = result.scalar_one_or_none()
    if run is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="AgentRun 不存在")

    request.state.agent_run_retry_id = str(agent_run_id)
    retry_body = RunAgentInput.model_validate(
        {
            "threadId": str(run.session_id),
            "runId": body.run_id,
            "state": {},
            "messages": [],
            "tools": [],
            "context": [],
            "forwardedProps": {},
        }
    )
    return await chat(request, retry_body, db)


@router.get(
    "/sessions/{session_id}/messages",
    response_model=SessionMessagePage,
    summary="续读会话消息 | Continue Session Messages",
    description="默认读取最新20条，最多100条；cursor沿稳定顺序续读，anchor_message_id定位附近正文且与cursor互斥。每次重验User/Tenant归属；澄清回复仅展示已确认名称。 | Latest 20 messages by default, at most 100. A signed cursor continues stable ordering; anchor_message_id loads a nearby window and excludes cursor. User/Tenant ownership is checked on every read; clarification replies display confirmed labels only.",
    dependencies=[Depends(require_permissions(AGENT_SESSION_READ))],
    openapi_extra={
        "x-addp-auth-mode": "permission",
        "x-addp-required-permissions": [AGENT_SESSION_READ],
    },
)
async def get_messages(
    session_id: int, request: Request, db: AsyncSession = Depends(get_db),
    limit: Annotated[int, Query(ge=1, le=100, description="窗口大小 | Window size")] = 20,
    cursor: Annotated[str | None, Query(max_length=1024, description="服务端续读游标 | Server-issued cursor")] = None,
    anchor_message_id: Annotated[int | None, Query(ge=1, description="目标消息身份 | Target message identity")] = None,
):
    await _get_owned_session(
        db,
        session_id,
        int(request.state.principal_id),
        int(request.state.tenant_id),
    )

    messages, page = await message_window(db, request, session_id, limit=limit, cursor=cursor, anchor=anchor_message_id)
    return {"data": await project_messages(db, request, messages), "page": page}


@router.get(
    "/sessions/{session_id}/workspace", response_model=WorkspaceContext,
    summary="读取会话目标和待答事实 | Read conversation goal and pending facts",
    description="从现有消息和Interaction投影首条用户请求、全会话待答数量及唯一澄清身份，不返回选项或批准载荷。 | Projects the first user request, all-session pending counts and sole clarification identity from existing messages and interactions, without options or approval payloads.",
    dependencies=[Depends(require_permissions(AGENT_SESSION_READ))],
    openapi_extra={"x-addp-auth-mode": "permission", "x-addp-required-permissions": [AGENT_SESSION_READ]},
)
async def get_workspace(session_id: int, request: Request, db: AsyncSession = Depends(get_db)):
    await _get_owned_session(db, session_id, int(request.state.principal_id), int(request.state.tenant_id))
    return await workspace_context(db, request, session_id)


@router.get(
    "/sessions/{session_id}/message-index", response_model=MessageIndexPage,
    summary="续读全会话轻量索引 | Continue conversation reference index",
    description="按来源消息稳定分页，投影成果、资源或当前待答的轻量引用；空条目页仍可续读。点击后读取目标附近正文。 | Paginates source messages in stable order and projects lightweight result, resource or pending references. Empty entry pages can still have a continuation cursor. Load the target message window on selection.",
    dependencies=[Depends(require_permissions(AGENT_SESSION_READ))],
    openapi_extra={"x-addp-auth-mode": "permission", "x-addp-required-permissions": [AGENT_SESSION_READ]},
)
async def get_message_index(
    session_id: int, request: Request, kind: Literal["results", "resources", "pending"],
    db: AsyncSession = Depends(get_db), limit: Annotated[int, Query(ge=1, le=100)] = 20,
    cursor: Annotated[str | None, Query(max_length=1024)] = None,
):
    await _get_owned_session(db, session_id, int(request.state.principal_id), int(request.state.tenant_id))
    rows, page = await message_window(db, request, session_id, limit=limit, cursor=cursor, kind="index:" + kind)
    projected = await project_messages(db, request, rows)
    return {"data": [dict(message_id=row["id"], protocol_message_id=row["protocol_message_id"], created_at=row["created_at"],
                          entries=message_entries(row, kind)) for row in reversed(projected)], "page": page}
