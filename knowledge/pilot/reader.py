"""Test adapter for the pinned WeKnora overlay. No persistent file exchange."""

import asyncio
import base64
import json
import os
import tempfile
from pathlib import Path


async def read_pdf(source, port, check, read, digest):
    task = None

    async def exchange(rx, tx):
        try:
            tx.write(json.dumps(digest).encode() + b"\n")
            # EOF can be a deliberate rejection by Go (e.g. a digest mismatch).
            # In that case propagate the parser failure instead of decoding an empty line.
            while line := await rx.readline():
                request = json.loads(line)
                if request == "check":
                    check()
                    result = True
                elif request == "read":
                    check()
                    result = base64.b64encode(read()).decode("ascii")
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

    with tempfile.TemporaryDirectory(dir="/tmp") as directory:
        path = str(Path(directory, "pdf.sock"))
        server = await asyncio.start_unix_server(accept, path, limit=2**20)
        async with server:
            env = dict(os.environ, ADDP_PILOT_SOCKET=path, ADDP_TEST_READER_PORT=str(port),
                       GOWORK="off", GRPC_AUTH_TOKEN="", GRPC_TLS_ENABLED="false")
            process = await asyncio.create_subprocess_exec(
                "go", "test", "-mod=readonly", "-count=1", "-run", "^TestPilotPDF$", "./internal/addpsource",
                cwd=source, env=env, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.STDOUT)
            output, _ = await process.communicate()
            response = await task if task else None
            if process.returncode or response is None:
                raise RuntimeError("PDF integration test failed: " + output.decode(errors="replace")[-600:])
            parts = []
            for part in response:
                if not part["SourceLocators"]:
                    raise ValueError("missing source location")
                parts.append({"text": part["Content"], "location": part["SourceLocators"][0]})
            return parts
