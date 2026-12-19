#!/usr/bin/env python3
"""Forward a loopback ADDP web port over independent OpenSSH connections.

Run in the foreground. See scripts/utils/README.md for launch and shutdown.
Only the local relay raises its own soft file limit. No remote configuration.
"""
import argparse
import asyncio
from contextlib import suppress
from pathlib import Path
import resource
import signal
import sys
import tempfile


# 64 browsers x 6 connections. A session with 256 descriptors needs room
# for SSH itself. Three transports also leave room for a rolling reconnect.
CHANNELS = 3
PER_CHANNEL = 192


def reserve_files():
    soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
    required = 2 * CHANNELS * PER_CHANNEL + 64
    if soft != resource.RLIM_INFINITY and soft < required:
        resource.setrlimit(resource.RLIMIT_NOFILE, (required, hard))


class Tunnel:
    def __init__(self, path):
        self.path = path
        self.active = 0
        self.process = None

    def available(self):
        return (self.process is not None and self.process.returncode is None
                and self.path.exists() and self.active < PER_CHANNEL)

    async def run(self, args):
        while True:
            self.path.unlink(missing_ok=True)
            self.process = await asyncio.create_subprocess_exec(
                # macOS OpenSSH otherwise emits a TCP_NODELAY warning per Unix socket.
                'ssh', '-q', '-NT', '-S', 'none', '-o', 'ControlMaster=no',
                '-o', 'ExitOnForwardFailure=yes', '-o', 'BatchMode=yes',
                '-o', 'IdentitiesOnly=yes', '-o', 'StrictHostKeyChecking=yes',
                '-o', 'UserKnownHostsFile=' + str(args.known_hosts),
                '-o', 'ConnectTimeout=8', '-o', 'ServerAliveInterval=20',
                '-o', 'ServerAliveCountMax=3', '-i', args.key,
                '-L', f'{self.path}:127.0.0.1:{args.remote_port}', args.target,
                stdin=asyncio.subprocess.DEVNULL)
            try:
                code = await self.process.wait()
                print(f'SSH transport {self.path.name} exited ({code})', file=sys.stderr)
            finally:
                if self.process.returncode is None:
                    with suppress(ProcessLookupError):
                        self.process.terminate()
                    await self.process.wait()
            await asyncio.sleep(3)


async def pump(reader, writer):
    while data := await reader.read(1024 * 1024):
        writer.write(data)
        await writer.drain()
    writer.write_eof()


async def forward(pool, reader, writer):
    # Reserve before the first await, including connections still opening.
    tunnel = min((t for t in pool if t.available()), key=lambda t: t.active, default=None)
    if tunnel is None:
        writer.close()
        return
    tunnel.active += 1
    upstream = None
    tasks = []
    try:
        peer, upstream = await asyncio.open_unix_connection(tunnel.path)
        tasks = [asyncio.create_task(pump(reader, upstream)),
                 asyncio.create_task(pump(peer, writer))]
        await asyncio.gather(*tasks)
    except OSError:
        # Never replay bytes on another connection, even for an early reset.
        pass
    finally:
        for task in tasks:
            task.cancel()
        if upstream:
            upstream.close()
        writer.close()
        tunnel.active -= 1
        await asyncio.gather(*tasks, return_exceptions=True)


async def serve(args):
    stop = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGINT, signal.SIGTERM):
        loop.add_signal_handler(sig, stop.set)
    with tempfile.TemporaryDirectory(prefix='addp-web-', dir='/tmp') as directory:
        pool = [Tunnel(Path(directory) / str(i)) for i in range(CHANNELS)]
        connections = set()

        def accept(reader, writer):
            task = asyncio.create_task(forward(pool, reader, writer))
            connections.add(task)
            task.add_done_callback(connections.discard)

        workers = [asyncio.create_task(t.run(args)) for t in pool]
        try:
            for _ in range(150):
                if stop.is_set():
                    return
                for worker in workers:
                    if worker.done():
                        worker.result()
                if all(t.available() for t in pool):
                    break
                await asyncio.sleep(.1)
            else:
                raise TimeoutError('SSH transports did not start')
            server = await asyncio.start_server(accept, '127.0.0.1', args.port, backlog=512)
            async with server:
                stopping = asyncio.create_task(stop.wait())
                done, _ = await asyncio.wait([stopping, *workers],
                                             return_when=asyncio.FIRST_COMPLETED)
                for task in done:
                    task.result()
        finally:
            pending = [*connections, *workers]
            for task in pending:
                task.cancel()
            await asyncio.gather(*pending, return_exceptions=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('target', help='SSH user@host')
    parser.add_argument('--port', required=True, type=int)
    parser.add_argument('--remote-port', required=True, type=int)
    parser.add_argument('--key', required=True, type=Path)
    parser.add_argument('--known-hosts', required=True, type=Path)
    args = parser.parse_args()
    if not 0 < args.port < 65536 or not 0 < args.remote_port < 65536:
        parser.error('ports must be in 1..65535')
    reserve_files()
    asyncio.run(serve(args))
