"""Process owners used only by the isolated two-user PDF test."""

import os
import secrets
import socket
import subprocess
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path

import psycopg
from minio import Minio
from search import SearchIndex


@contextmanager
def database(pg_bin):
    with tempfile.TemporaryDirectory(dir="/tmp") as folder:
        data = Path(folder, "data")
        subprocess.run(
            [pg_bin / "initdb", "-D", data, "-A", "trust", "-E", "UTF8", "--locale=C", "--no-sync"],
            check=True,
            stdout=subprocess.DEVNULL,
        )
        ctl = [pg_bin / "pg_ctl", "-D", data, "-w"]
        subprocess.run(
            [
                *ctl,
                "-l",
                Path(folder, "pg.log"),
                "-o",
                f"-c listen_addresses='' -c unix_socket_directories={folder} -p 35973",
                "start",
            ],
            check=True,
        )
        try:
            with psycopg.connect(host=folder, port=35973, dbname="postgres", autocommit=True) as db:
                db.execute((Path(__file__).resolve().parents[1] / "backend/schema.sql").read_text())
                db.execute(
                    "INSERT INTO library(tenant,id,name,owner_membership) OVERRIDING SYSTEM VALUE VALUES (1,7,'A',101),(1,8,'B',101)"
                )
                yield db
        finally:
            subprocess.run([*ctl, "-m", "fast", "stop"], check=True)


@contextmanager
def local_server(binary, args, **settings):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        address = f"127.0.0.1:{sock.getsockname()[1]}"
    with tempfile.TemporaryDirectory() as folder:
        env = dict(settings, PATH=os.environ["PATH"], HOME=folder)
        data = Path(folder, "data")
        data.mkdir()
        command = [binary, *(arg.format(address=address, data=data) for arg in args)]
        with subprocess.Popen(
            command, cwd=folder, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
        ) as process:
            try:
                for _ in range(300):
                    if process.poll() is not None:
                        raise RuntimeError(f"{binary.name} stopped during startup")
                    try:
                        with socket.create_connection(("127.0.0.1", int(address.split(":")[1])), timeout=1):
                            break
                    except OSError:
                        time.sleep(0.1)
                else:
                    raise TimeoutError(binary.name)
                yield address
            finally:
                process.terminate()
                try:
                    process.wait(15)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()


@contextmanager
def storage(binary):
    key, secret = secrets.token_hex(8), secrets.token_hex(18)
    with local_server(
        binary,
        ["server", "--address", "{address}", "{data}"],
        RUSTFS_ACCESS_KEY=key,
        RUSTFS_SECRET_KEY=secret,
        RUSTFS_CONSOLE_ENABLE="false",
    ) as address:
        s3 = Minio(address, access_key=key, secret_key=secret, secure=False, region="us-east-1")
        s3.make_bucket("business")
        yield s3


@contextmanager
def docreader(source):
    script = Path(__file__).resolve().parents[1] / "weknora" / "verify_reader.py"
    with (
        tempfile.TemporaryDirectory() as folder,
        open(Path(folder, "docreader.log"), "w") as log,
        subprocess.Popen(
            [source / "docreader/.venv/bin/python", "-u", script, "--pilot"],
            cwd=source,
            stdin=subprocess.PIPE,
            stdout=log,
            stderr=subprocess.STDOUT,
        ) as server,
    ):
        try:
            for _ in range(1800):
                for line in Path(log.name).read_text().splitlines():
                    if line.startswith("pilot-port="):
                        yield int(line.split("=")[1])
                        return
                if server.poll() is not None:
                    raise RuntimeError("DocReader stopped during startup")
                time.sleep(0.1)
            raise TimeoutError("DocReader")
        finally:
            server.stdin.close()
            try:
                server.wait(timeout=15)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait()


async def setup_search(address, master, dimension):
    endpoint = "http://" + address
    admin = SearchIndex(endpoint, master, dimension)
    try:
        await admin.submit(
            "PATCH",
            "/settings",
            {
                "filterableAttributes": ["tenant", "library", "engine", "item", "generation"],
                "searchableAttributes": ["text"],
                "embedders": {"pdf": {"source": "userProvided", "dimensions": dimension}},
            },
        )
        key = (
            (
                await admin.client.post(
                    "/keys",
                    json={
                        "actions": ["search", "documents.add", "documents.delete", "tasks.get"],
                        "indexes": ["knowledge_pdf"],
                        "expiresAt": None,
                    },
                )
            )
            .raise_for_status()
            .json()["key"]
        )
        return SearchIndex(endpoint, key, dimension)
    finally:
        await admin.client.aclose()
