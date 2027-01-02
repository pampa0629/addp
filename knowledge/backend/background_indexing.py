"""Private deployment and one-shot dispatch for an explicitly confirmed submission."""

import asyncio
from dataclasses import dataclass, field
import os
from pathlib import Path
from uuid import UUID


@dataclass(frozen=True)
class BatchExecutor:
    directory: Path
    environment: dict[str, str] = field(repr=False)
    pdf: bool

    @property
    def admission(self):
        return self.directory / "knowledge-admit"

    async def dispatch(self, tenant: int, execution: UUID):
        # Start before acknowledging submission. The process owns the lease
        # independently of the HTTP request. asyncio reaps the child on exit.
        return await _spawn(self.directory, self.environment, str(tenant), str(execution))


async def _spawn(directory, environment, *arguments, output=asyncio.subprocess.DEVNULL):
    return await asyncio.create_subprocess_exec(
        str(directory / "knowledge-run-once"), *arguments,
        cwd=Path(__file__).resolve().parent, env=environment,
        stdin=asyncio.subprocess.DEVNULL, stdout=output, stderr=asyncio.subprocess.DEVNULL,
    )


async def available_executor(settings) -> BatchExecutor | None:
    """Never advertise work when the scoped login or the required tools are missing."""
    directory = Path(os.getenv("KNOWLEDGE_BATCH_EXECUTOR_DIR", ""))
    if not directory.is_absolute() or not (settings.source_url or settings.manager_url):
        return None
    for name in ("knowledge-admit", "knowledge-run-once"):
        path = directory / name
        if not path.is_file() or not os.access(path, os.X_OK):
            return None

    # Freeze the API's service endpoints and protection setting. Never copy
    # request headers, platform credentials or the parent's entire environment.
    env = {
        "SYSTEM_URL": settings.system_url, "META_URL": settings.meta_url,
        "MEILISEARCH_URL": settings.search_url, "KNOWLEDGE_SEARCH_KEY": settings.search_key,
        "KNOWLEDGE_DSN": settings.dsn, "KNOWLEDGE_SERVICE_CLIENT_SECRET": settings.secret,
        "KNOWLEDGE_SECURITY_ENABLED": os.getenv("KNOWLEDGE_SECURITY_ENABLED", ""),
        "KNOWLEDGE_SECURITY_URL": settings.security_url,
    }
    if settings.security_enabled != (env["KNOWLEDGE_SECURITY_ENABLED"].strip().lower() in {"1", "yes", "true"}):
        return None
    if settings.reader or settings.port:
        env.update(KNOWLEDGE_READER=settings.reader, KNOWLEDGE_DOCREADER_PORT=str(settings.port),
                   GRPC_AUTH_TOKEN=os.getenv("GRPC_AUTH_TOKEN", ""))
    try:
        process = await _spawn(directory, env, "--check", output=asyncio.subprocess.PIPE)
        try:
            async with asyncio.timeout(10):
                reply, _ = await process.communicate()
        finally:
            if process.returncode is None:
                try:
                    process.kill()
                except ProcessLookupError:
                    pass
                await process.wait()
    except OSError:
        return None
    expected = b"ready-pdf\n" if settings.reader else b"ready-text\n"
    if process.returncode or reply != expected:
        return None
    return BatchExecutor(directory, env, bool(settings.reader))
