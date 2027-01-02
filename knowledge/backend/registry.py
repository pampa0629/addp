"""ADDP runtime discovery. Deployment publishes the declaration separately."""

import asyncio
import os
from contextlib import AsyncExitStack, asynccontextmanager

import psycopg
from addp_common import ready_response, register_after_listener, terminate_process_on_registration_failure
from addp_common.client import ModuleRegistration, ModuleRegistryClient
from addp_common.httpmetrics import start_optional as start_metrics
from addp_common.httptrace import runtime as trace_runtime


def readiness(app):
    registration = getattr(app.state, "registration", None)
    if registration is None:
        return ready_response("knowledge", ModuleRegistration(module_name="knowledge", module_url=""),
                              None, local_ready=False)
    return ready_response("knowledge", registration, app.state.registry)


@asynccontextmanager
async def registered(app, config, tokens, port):
    host = os.getenv("SERVICE_HOST", "localhost").strip()
    if not host or not 1 <= port <= 65535:
        raise RuntimeError("invalid Knowledge service address")
    base = f"http://{host}:{port}"
    registration = ModuleRegistration(
        module_name="knowledge",
        module_url=base,
        health_check_url=base + "/health/ready",
        metadata={"module": "knowledge", "language": "python"},
    )
    # Check the private schema before advertising. Never create it or read business objects at startup.
    async with await psycopg.AsyncConnection.connect(config.dsn, connect_timeout=5) as db:
        await db.execute(
            "SELECT l.owner_membership,m.membership,m.role,g.generation,g.parts,g.source_format,g.git_blob,g.git_link,g.git_predecessor,p.revision,p.git_link,p.stopped_at,"
            "b.directory,d.name,c.handle,c.state,c.expires_at,i.operation,i.endpoint_hash,i.task_uid,i.enqueued_at "
            "FROM library l, library_member m, pdf_generation g, library_document_directory b, "
            "library_directory d, knowledge_search_cursor c, knowledge_index_delivery i, knowledge_git_publication p WHERE false"
        )
    async with AsyncExitStack() as stack:
        stack.push_async_callback(asyncio.to_thread, trace_runtime.start_optional(registration))
        metrics = start_metrics(registration)
        if metrics is not None:
            stack.push_async_callback(asyncio.to_thread, metrics.close)
            registration.process_metrics = metrics.declaration
        registry = ModuleRegistryClient(config.system_url, tokens)
        stack.push_async_callback(registry.close)
        app.state.registry = registry
        app.state.registration = registration
        loop = asyncio.create_task(register_after_listener(registry, registration, port))
        monitor = asyncio.create_task(terminate_process_on_registration_failure(loop))
        try:
            yield
        finally:
            app.state.registration = None
            monitor.cancel()
            loop.cancel()
            await asyncio.gather(monitor, loop, return_exceptions=True)
            app.state.registry = None
