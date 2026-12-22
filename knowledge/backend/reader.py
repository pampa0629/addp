"""One-shot local reader for the pinned WeKnora overlay. No persistent file exchange."""

import asyncio
import base64
import json
import tempfile
from pathlib import Path


async def read_pdf(command, directory, environment, check, read, digest):
    task = None

    async def exchange(rx, tx):
        try:
            tx.write(json.dumps(digest).encode() + b"\n")
            # EOF can be a deliberate rejection by Go (e.g. a digest mismatch).
            # In that case propagate the parser failure instead of decoding an empty line.
            while line := await rx.readline():
                request = json.loads(line)
                if request == "check":
                    await check()
                    result = True
                elif request == "read":
                    await check()
                    result = base64.b64encode(await read()).decode("ascii")
                elif request == "rejected":
                    raise RuntimeError("parser rejected document")
                elif isinstance(request, list):
                    return request
                else:
                    raise ValueError("unexpected parser message")
                tx.write(json.dumps(result).encode() + b"\n")
                await tx.drain()
        finally:
            tx.close()

    def accept(rx, tx):
        nonlocal task
        if task is not None:
            tx.close()
            return
        task = asyncio.create_task(exchange(rx, tx))

    with tempfile.TemporaryDirectory(dir="/tmp") as private_dir:
        path = str(Path(private_dir, "pdf.sock"))
        server = await asyncio.start_unix_server(accept, path, limit=16 * 2**20)
        async with server:
            process = await asyncio.create_subprocess_exec(
                *command,
                cwd=directory,
                env=dict(environment, ADDP_SOURCE_SOCKET=path),
                stdin=asyncio.subprocess.DEVNULL,
                stdout=asyncio.subprocess.DEVNULL,
                stderr=asyncio.subprocess.DEVNULL,
            )
            try:
                async with asyncio.timeout(90):
                    await process.wait()
                    response = await task if task else None
                    if process.returncode or not response:
                        raise RuntimeError("PDF parser failed")
            finally:
                if process.returncode is None:
                    process.kill()
                    await process.wait()
                if task is not None and not task.done():
                    task.cancel()
                    await asyncio.gather(task, return_exceptions=True)
            parts = []
            for part in response:
                if not part["SourceLocators"]:
                    raise ValueError("missing source location")
                parts.append({"text": part["Content"], "location": part["SourceLocators"][0]})
            return parts
