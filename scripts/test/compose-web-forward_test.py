"""Exercise the web relay using loopback clients and private Unix sockets."""
import asyncio
import importlib.util
from functools import partial
from pathlib import Path
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest


path = Path(__file__).resolve().parents[1] / "utils/compose-web-forward.py"
spec = importlib.util.spec_from_file_location("web_forward", path)
relay = importlib.util.module_from_spec(spec)
spec.loader.exec_module(relay)


async def respond(tag, reader, writer):
    try:
        writer.write(tag)
        await writer.drain()
        # Wait for a half-close before sending the response.
        body = await reader.read()
        writer.write(body)
        await writer.drain()
    finally:
        writer.close()
        await writer.wait_closed()


class WebForwardTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        directory = TemporaryDirectory(dir="/tmp")
        self.addCleanup(directory.cleanup)
        self.pool = []
        for i in range(relay.CHANNELS):
            name = str(i)
            tunnel = relay.Tunnel(Path(directory.name) / name)
            tunnel.process = SimpleNamespace(returncode=None)
            self.pool.append(tunnel)
            server = await asyncio.start_unix_server(partial(respond, name.encode()), tunnel.path)
            self.addAsyncCleanup(self.shutdown, server)
        listener = await asyncio.start_server(partial(relay.forward, self.pool), "127.0.0.1", 0)
        self.addAsyncCleanup(self.shutdown, listener)
        self.endpoint = listener.sockets[0].getsockname()

    async def shutdown(self, server):
        server.close()
        await server.wait_closed()

    async def connect(self):
        reader, writer = await asyncio.open_connection(*self.endpoint)
        self.addCleanup(writer.close)
        tag = await asyncio.wait_for(reader.read(1), 3)
        return tag, reader, writer

    async def test_concurrent_reservations_and_half_close(self):
        clients = await asyncio.gather(*(self.connect() for _ in range(6)))
        self.assertCountEqual([tag for tag, _, _ in clients], [b"0", b"1", b"2"] * 2)
        self.assertEqual([t.active for t in self.pool], [2, 2, 2])
        for i, (_, reader, writer) in enumerate(clients):
            payload = bytes([i]) * (2 * 1024 * 1024 + 70000)
            writer.write(payload)
            writer.write_eof()
            self.assertEqual(await asyncio.wait_for(reader.read(), 3), payload)
            writer.close()
            await writer.wait_closed()
        self.assertEqual([t.active for t in self.pool], [0, 0, 0])

    async def test_unavailable_and_full_channels(self):
        dead, full, last = self.pool
        dead.process.returncode = 1
        full.active = relay.PER_CHANNEL
        last.active = relay.PER_CHANNEL - 1
        tag, reader, writer = await self.connect()
        self.assertEqual(tag, b"2")
        self.assertEqual(last.active, relay.PER_CHANNEL)
        rejected, _, other = await self.connect()
        self.assertEqual(rejected, b"")
        other.close()
        await other.wait_closed()
        writer.write(b"retained")
        writer.write_eof()
        self.assertEqual(await asyncio.wait_for(reader.read(), 3), b"retained")
        writer.close()
        await writer.wait_closed()
        self.assertEqual(last.active, relay.PER_CHANNEL - 1)


if __name__ == "__main__":
    unittest.main()
