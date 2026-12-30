#!/usr/bin/env python3
"""Read-only local Infra backup and isolated restore drill."""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import os
import re
import secrets
import shutil
import shlex
import stat
import subprocess
import tarfile
import tempfile
import time
import urllib.parse
from datetime import datetime, timezone
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
BUCKET_RE = re.compile(r"[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]")
MYSQL_RUSTFS_FORMAT = "addp-infra-mysql-rustfs-backup/v2"
COUNTS = {
    "engines": "SELECT count(*) FROM system.engines",
    "meta_items": "SELECT count(*) FROM meta.meta_item",
    "principals": "SELECT count(*) FROM system.principals",
}


class BackupError(RuntimeError):
    pass


def run(args: list[str], *, env: dict[str, str] | None = None,
        stdin=None, stdout=None, input: bytes | None = None,
        timeout: int = 300) -> subprocess.CompletedProcess:
    result = subprocess.run(args, env=env, stdin=stdin, stdout=stdout,
                            input=input, capture_output=stdout is None, timeout=timeout, check=False)
    if result.returncode:
        detail = ""
        if args[:2] == ["docker", "exec"] and result.stderr:
            detail = ": " + result.stderr.decode(errors="replace").splitlines()[0][:240]
        raise BackupError(f"command failed ({result.returncode}): {args[0]} {args[1]}{detail}")
    return result


def inspect(name: str) -> dict:
    data = json.loads(run(["docker", "inspect", name]).stdout)
    if len(data) != 1:
        raise BackupError(f"container not found: {name}")
    return data[0]


def owned_source(name: str, service: str) -> dict:
    info = inspect(name)
    labels = info["Config"].get("Labels") or {}
    if (labels.get("com.docker.compose.project") != "addp-infra" or
            labels.get("com.docker.compose.service") != service or
            labels.get("com.docker.compose.project.working_dir") != str(ROOT) or
            not info["State"]["Running"]):
        raise BackupError(f"{name} is not the running Infra service of this workspace")
    return info


def private_directory(path: Path, *, create: bool) -> Path:
    if not path.is_absolute() or path.is_symlink():
        raise BackupError("backup path must be an absolute non-symlink path")
    destination = path.resolve(strict=False)
    if destination == ROOT or ROOT in destination.parents:
        raise BackupError("backup path must be outside the repository")
    if create:
        path.mkdir(mode=0o700, parents=True, exist_ok=True)
    real = path.resolve(strict=True)
    mode = real.stat().st_mode
    if not stat.S_ISDIR(mode) or mode & 0o077 or real.stat().st_uid != os.getuid():
        raise BackupError("backup directory must be owned by the current user and mode 0700")
    return real


def digest(path: Path) -> str:
    hash_value = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            hash_value.update(chunk)
    return hash_value.hexdigest()


def files_under(path: Path) -> dict[str, dict[str, str | int]]:
    result = {}
    for file in sorted(path.rglob("*")):
        if file.is_symlink():
            raise BackupError(f"symlinks are not allowed in backup: {file}")
        if file.is_file() and file != path / "manifest.json":
            result[file.relative_to(path).as_posix()] = {
                "sha256": digest(file), "size": file.stat().st_size,
            }
    return result


def image_id(info: dict) -> str:
    value = info["Image"]
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", value):
        raise BackupError("source image ID is invalid")
    return value


def mc_env(info: dict, alias: str, host: str) -> dict[str, str]:
    values = dict(item.split("=", 1) for item in info["Config"]["Env"] if "=" in item)
    username = values["MINIO_ROOT_USER"]
    password = values["MINIO_ROOT_PASSWORD"]
    address = (f"http://{urllib.parse.quote(username, safe='')}:"
               f"{urllib.parse.quote(password, safe='')}@{host}:9000")
    return {**os.environ, f"MC_HOST_{alias}": address}


def mc(args: list[str], *, env: dict[str, str], image: str, network: str,
       mounts: list[tuple[Path, str, bool]] | None = None, workdir: str | None = None,
       timeout: int = 300) -> subprocess.CompletedProcess:
    command = ["docker", "run", "--rm", "--network", network,
               "--user", f"{os.getuid()}:{os.getgid()}"]
    for key in env:
        if key.startswith("MC_HOST_"):
            command += ["-e", key]
    for source, target, readonly in mounts or []:
        command += ["--mount", f"type=bind,src={source},dst={target}"
                    + (",readonly" if readonly else "")]
    if workdir:
        command += ["-w", workdir]
    return run(command + ["--entrypoint", "mc", image, *args], env=env, timeout=timeout)


def pg_counts(container: str, database: str) -> dict[str, int]:
    counts = {}
    for name, query in COUNTS.items():
        result = run(["docker", "exec", container, "psql", "-U", "addp", "-d", database,
                      "-Atc", query])
        counts[name] = int(result.stdout.decode().strip())
    return counts


def bucket_names(output: bytes) -> list[str]:
    names = []
    for line in output.splitlines():
        item = json.loads(line)
        name = item.get("key", "").rstrip("/")
        if item.get("status") != "success" or not BUCKET_RE.fullmatch(name):
            raise BackupError("MinIO returned an invalid bucket listing")
        names.append(name)
    return sorted(names)


def json_value(data: bytes):
    def invalid_constant(_value):
        raise BackupError("non-finite JSON value in dump")

    def unique_pairs(pairs):
        result = {}
        for key, value in pairs:
            if key in result:
                raise BackupError("duplicate JSON key in dump")
            result[key] = value
        return result

    return json.loads(data, parse_constant=invalid_constant, object_pairs_hook=unique_pairs)


def document_hash(value: dict) -> str:
    if not isinstance(value, dict):
        raise BackupError("dump document must be an object")
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False,
                                     separators=(",", ":"), allow_nan=False).encode()).hexdigest()


def document_set_hash(hashes: list[str]) -> str:
    return hashlib.sha256("".join(sorted(hashes)).encode()).hexdigest()


TASK_KINDS = {
    "documentImport": "documentAdditionOrUpdate", "documentDeletion": "documentDeletion",
    "documentClear": "documentDeletion", "documentDeletionByFilter": "documentDeletion",
    "settings": "settingsUpdate", "indexDeletion": "indexDeletion",
    "indexCreation": "indexCreation", "indexUpdate": "indexUpdate", "indexSwap": "indexSwap",
    "taskCancelation": "taskCancelation", "tasksDeletion": "taskDeletion",
    "dumpCreation": "dumpCreation", "snapshotCreation": "snapshotCreation",
}


def json_lines(stream):
    while line := stream.readline(16 * 1024**2 + 1):
        if len(line) > 16 * 1024**2:
            raise BackupError("oversized dump JSON record")
        yield json_value(line)


def dump_inventory(path: Path) -> dict:
    """Read V6 without extracting files or executing restored work."""
    metadata = None
    indexes: dict[str, dict] = {}
    receipts: dict[int, dict] = {}
    seen: set[str] = set()
    total_size = 0
    with tarfile.open(path, mode="r|gz") as archive:
        for member in archive:
            name = member.name.removeprefix("./")
            if member.isdir():
                name = name.rstrip("/")
            parts = name.split("/")
            if (name.startswith("/") or ".." in parts or "" in parts or
                    ("." in parts and not (name == "." and member.isdir())) or
                    not (member.isfile() or member.isdir()) or name in seen):
                raise BackupError("unsafe or duplicate dump archive entry")
            seen.add(name)
            if len(seen) > 100000:
                raise BackupError("dump archive exceeds validation budget")
            if member.isdir():
                continue
            total_size += member.size
            if total_size > 4 * 1024**3:
                raise BackupError("dump archive exceeds validation budget")
            stream = archive.extractfile(member)
            if stream is None:
                raise BackupError("unreadable dump archive entry")
            if name == "metadata.json":
                if member.size > 1024**2:
                    raise BackupError("oversized dump metadata")
                metadata = json_value(stream.read())
            elif name == "tasks/queue.jsonl":
                for task in json_lines(stream):
                    if not isinstance(task, dict):
                        raise BackupError("invalid dump task")
                    uid = task.get("uid")
                    if (type(uid) is not int or uid < 0 or uid in receipts or
                            task.get("status") not in {"succeeded", "failed", "canceled"}):
                        raise BackupError("dump has duplicate, invalid or unfinished task")
                    kind = task.get("type")
                    key = None
                    if isinstance(kind, str):
                        key = kind
                    elif isinstance(kind, dict) and len(kind) == 1:
                        key = next(iter(kind))
                    if key not in TASK_KINDS:
                        raise BackupError("unsupported dump task kind")
                    enqueued = task.get("enqueuedAt")
                    if not isinstance(enqueued, str) or datetime.fromisoformat(enqueued.replace("Z", "+00:00")).tzinfo is None:
                        raise BackupError("invalid dump task time")
                    receipts[uid] = {"uid": uid, "indexUid": task.get("indexUid"),
                                     "status": task["status"], "type": TASK_KINDS[key],
                                     "enqueuedAt": enqueued, "customMetadata": task.get("customMetadata")}
                    if len(receipts) > 100000:
                        raise BackupError("dump task history exceeds validation budget")
            elif len(parts) == 3 and parts[0] == "indexes":
                uid, filename = parts[1:]
                if not re.fullmatch(r"[a-zA-Z0-9_-]+", uid):
                    raise BackupError("invalid dump index identity")
                index = indexes.setdefault(uid, {})
                if filename in {"metadata.json", "settings.json"}:
                    if member.size > 16 * 1024**2:
                        raise BackupError("oversized dump index metadata")
                    index[filename] = json_value(stream.read())
                elif filename == "documents.jsonl":
                    hashes = []
                    for document in json_lines(stream):
                        if len(hashes) >= 1000000:
                            raise BackupError("dump documents exceed validation budget")
                        hashes.append(document_hash(document))
                    index[filename] = {"count": len(hashes), "sha256": document_set_hash(hashes)}
                else:
                    raise BackupError("unexpected dump index file")
            # Consume even auxiliary files, so gzip truncation cannot be hidden.
            while stream.read(1024 * 1024):
                pass
    # tar EOF alone does not prove a complete gzip stream/trailer.
    with gzip.open(path, "rb") as stream:
        size = 0
        while chunk := stream.read(1024 * 1024):
            size += len(chunk)
            if size > 4 * 1024**3:
                raise BackupError("dump archive exceeds validation budget")
    if (not isinstance(metadata, dict) or metadata.get("dumpVersion") != "V6" or
            not re.fullmatch(r"\d+\.\d+\.\d+", str(metadata.get("dbVersion", ""))) or
            "tasks/queue.jsonl" not in seen or "keys.jsonl" not in seen):
        raise BackupError("incomplete or unsupported Meilisearch dump")
    for uid, index in indexes.items():
        if (set(index) != {"metadata.json", "settings.json", "documents.jsonl"} or
                not isinstance(index["metadata.json"], dict) or
                index["metadata.json"].get("uid") != uid or
                not isinstance(index["settings.json"], dict)):
            raise BackupError("incomplete or conflicting dump index")
    return {"metadata": metadata, "indexes": indexes,
            "tasks": [receipts[uid] for uid in sorted(receipts)]}


def meili_get(container: str, route: str, key: str) -> dict:
    if not route.startswith("/") or any(ord(char) < 32 for char in route + key):
        raise BackupError("invalid Meilisearch read request")
    config = f"header = {json.dumps('Authorization: Bearer ' + key)}\n".encode()
    response = run(["docker", "exec", "-i", container, "curl", "--fail", "--silent",
                    "--show-error", "--max-time", "20", "--config", "-",
                    "http://127.0.0.1:7700" + route], input=config, timeout=30)
    value = json_value(response.stdout)
    if not isinstance(value, dict):
        raise BackupError("invalid Meilisearch read response")
    return value


def collect_meili_dump(path: Path, task_uid: int, destination: Path) -> dict:
    private_directory(path.parent, create=False)
    if (not path.is_absolute() or path.is_symlink() or not path.is_file() or
            path.stat().st_uid != os.getuid() or stat.S_IMODE(path.stat().st_mode) != 0o600 or
            type(task_uid) is not int or task_uid < 0):
        raise BackupError("dump must be an absolute owner-only regular file with a valid task UID")
    source = owned_source("addp-meilisearch", "meilisearch")
    values = dict(item.split("=", 1) for item in source["Config"]["Env"] if "=" in item)
    key = values.get("MEILI_MASTER_KEY", "")
    if len(key) < 16:
        raise BackupError("owned Meilisearch source has no valid master key")
    task = meili_get("addp-meilisearch", f"/tasks/{task_uid}", key)
    details = task.get("details")
    dump_uid = details.get("dumpUid") if isinstance(details, dict) else None
    if (type(task.get("uid")) is not int or task.get("uid") != task_uid or task.get("type") != "dumpCreation" or
            task.get("status") != "succeeded" or not isinstance(dump_uid, str) or
            not re.fullmatch(r"[a-zA-Z0-9_-]+", dump_uid)):
        raise BackupError("source dump task is not a proven successful export")
    # Standard Infra dump directory only; never guess another path or invoke export.
    source_path = f"/meili_data/dumps/{dump_uid}.dump"
    source_hash_parts = run(["docker", "exec", "addp-meilisearch", "sha256sum", source_path]).stdout.decode().split()
    source_hash = source_hash_parts[0] if source_hash_parts else ""
    if not re.fullmatch(r"[0-9a-f]{64}", source_hash) or digest(path) != source_hash:
        raise BackupError("dump does not match the owned source export")
    inventory = dump_inventory(path)
    receipt = next((item for item in inventory["tasks"] if item["uid"] == task_uid), None)
    if (receipt is None or receipt["type"] != "dumpCreation" or receipt["status"] != "succeeded" or
            receipt["enqueuedAt"] != task.get("enqueuedAt")):
        raise BackupError("dump does not preserve the successful source export receipt")
    version = meili_get("addp-meilisearch", "/version", key).get("pkgVersion")
    if inventory["metadata"]["dbVersion"] != version:
        raise BackupError("dump version differs from the owned source")
    shutil.copyfile(path, destination)
    os.chmod(destination, 0o600)
    if digest(destination) != source_hash:
        raise BackupError("dump changed while being collected")
    return {"file": "meilisearch.dump", "sha256": source_hash, "source_image": image_id(source),
            "source_version": version, "dump_uid": dump_uid, "dump_task_uid": task_uid,
            "dump_task_enqueued_at": task.get("enqueuedAt"),
            "indexes": len(inventory["indexes"]), "tasks": len(inventory["tasks"])}


def create(root: Path, *, meilisearch_dump: Path | None = None,
           meilisearch_dump_task: int | None = None) -> Path:
    if (meilisearch_dump is None) != (meilisearch_dump_task is None):
        raise BackupError("Meilisearch dump path and task UID must be provided together")
    root = private_directory(root, create=True)
    pg = owned_source("addp-postgres", "postgres")
    minio = owned_source("addp-minio", "minio")
    env_file = ROOT / ".env"
    if not env_file.is_file() or env_file.is_symlink():
        raise BackupError("root .env is unavailable")
    mc_image = image_id(minio)
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    target = root / f"addp-infra-{stamp}-{secrets.token_hex(3)}.incomplete"
    target.mkdir(mode=0o700)
    try:
        meili = (collect_meili_dump(meilisearch_dump, meilisearch_dump_task, target / "meilisearch.dump")
                 if meilisearch_dump is not None else None)
        with (target / "postgres.dump").open("wb") as stream:
            run(["docker", "exec", "addp-postgres", "pg_dump", "-U", "addp", "-d", "addp",
                 "-Fc", "--no-owner"], stdout=stream, timeout=600)
        os.chmod(target / "postgres.dump", 0o600)
        run(["pg_restore", "--file=/dev/null", str(target / "postgres.dump")], timeout=600)
        shutil.copyfile(env_file, target / "source.env")
        os.chmod(target / "source.env", 0o600)

        minio_dir = target / "minio"
        minio_dir.mkdir(mode=0o700)
        source_env = mc_env(minio, "src", "minio")
        mounts = [(minio_dir, "/backup", False)]
        for kind in ("bucket", "iam"):
            mc(["admin", "cluster", kind, "export", "src"], env=source_env,
               image=mc_image, network="addp-network", mounts=mounts, workdir="/backup")
        buckets = bucket_names(mc(["--json", "ls", "src"], env=source_env,
                                  image=mc_image, network="addp-network").stdout)
        objects = minio_dir / "objects"
        objects.mkdir(mode=0o700)
        for bucket in buckets:
            (objects / bucket).mkdir(mode=0o700)
            mc(["mirror", "--summary", f"src/{bucket}", f"/backup/objects/{bucket}"],
               env=source_env, image=mc_image, network="addp-network", mounts=mounts,
               timeout=3600)
        (minio_dir / "buckets.json").write_text(json.dumps(buckets, indent=2) + "\n")
        if not (minio_dir / "src-bucket-metadata.zip").is_file() or not (minio_dir / "src-iam-info.zip").is_file():
            raise BackupError("MinIO metadata export is incomplete")
        manifest = {
            "format": "addp-infra-local-backup/v1", "created_at": stamp,
            "source": {"postgres_image": image_id(pg), "minio_image": image_id(minio),
                       "mc_image": mc_image},
            "postgres_counts": pg_counts("addp-postgres", "addp"),
            "buckets": buckets, "files": files_under(target),
        }
        if meili is not None:
            manifest["meilisearch"] = meili
        (target / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
        os.chmod(target / "manifest.json", 0o600)
        final = target.with_name(target.name.removesuffix(".incomplete"))
        target.rename(final)
        return final
    except Exception:
        print(f"Incomplete backup retained for inspection: {target}")
        raise


def validate(path: Path) -> dict:
    path = private_directory(path, create=False)
    if path.name.endswith(".incomplete"):
        raise BackupError("incomplete backups cannot be restored")
    manifest = json.loads((path / "manifest.json").read_text())
    if manifest.get("format") not in {"addp-infra-local-backup/v1", MYSQL_RUSTFS_FORMAT}:
        raise BackupError("unsupported backup format")
    if manifest.get("files") != files_under(path):
        raise BackupError("backup contents or SHA-256 checksums differ from manifest")
    if manifest.get("format") == MYSQL_RUSTFS_FORMAT:
        validate_mysql_rustfs(manifest)
        return manifest
    meili = manifest.get("meilisearch")
    if (meili is None) != (not (path / "meilisearch.dump").exists()):
        raise BackupError("Meilisearch backup scope differs from manifest")
    if meili is not None:
        if (not isinstance(meili, dict) or meili.get("file") != "meilisearch.dump" or
                type(meili.get("dump_task_uid")) is not int or meili["dump_task_uid"] < 0 or
                not re.fullmatch(r"[a-zA-Z0-9_-]+", str(meili.get("dump_uid", ""))) or
                not re.fullmatch(r"sha256:[0-9a-f]{64}", str(meili.get("source_image", ""))) or
                digest(path / "meilisearch.dump") != meili.get("sha256")):
            raise BackupError("invalid Meilisearch backup evidence")
        inventory = dump_inventory(path / "meilisearch.dump")
        if (inventory["metadata"]["dbVersion"] != meili.get("source_version") or
                len(inventory["indexes"]) != meili.get("indexes") or
                len(inventory["tasks"]) != meili.get("tasks")):
            raise BackupError("Meilisearch dump inventory differs from manifest")
        receipt = next((item for item in inventory["tasks"]
                        if item["uid"] == meili.get("dump_task_uid")), None)
        if (receipt is None or receipt["type"] != "dumpCreation" or
                receipt["status"] != "succeeded" or
                receipt["enqueuedAt"] != meili.get("dump_task_enqueued_at")):
            raise BackupError("Meilisearch export receipt differs from manifest")
    return manifest


def wait_postgres_initialized(name: str, timeout: int = 90) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        logs = subprocess.run(["docker", "logs", name], capture_output=True)
        if (logs.returncode == 0 and
                b"PostgreSQL init process complete" in logs.stdout + logs.stderr):
            ready = subprocess.run(["docker", "exec", name, "pg_isready", "-U", "addp",
                                    "-d", "postgres"], capture_output=True)
            if ready.returncode == 0:
                return
        time.sleep(1)
    raise BackupError(f"isolated PostgreSQL initialization did not finish: {name}")


def cleanup_owned(name: str, token: str, *, remove_volumes: bool = False) -> None:
    result = subprocess.run(["docker", "inspect", name], capture_output=True)
    if result.returncode:
        if run(["docker", "ps", "-aq", "--filter", f"name=^/{name}$"]).stdout.strip():
            raise BackupError(f"could not verify restore container ownership: {name}")
        return
    inspected = json_value(result.stdout)
    if (not isinstance(inspected, list) or len(inspected) != 1 or
            not isinstance(inspected[0], dict) or not isinstance(inspected[0].get("Config"), dict)):
        raise BackupError(f"invalid restore container ownership response: {name}")
    info = inspected[0]
    labels = info["Config"].get("Labels") or {}
    if labels.get("addp.restore-drill") != token:
        raise BackupError(f"refusing to remove an unowned container: {name}")
    volumes = {mount["Name"] for mount in info.get("Mounts", []) if mount["Type"] == "volume"} if remove_volumes else set()
    run(["docker", "rm", "-fv" if remove_volumes else "-f", name])
    if run(["docker", "ps", "-aq", "--filter", f"name=^/{name}$"]).stdout.strip():
        raise BackupError(f"restore container remains after cleanup: {name}")
    if volumes and volumes.intersection(run(["docker", "volume", "ls", "-q"]).stdout.decode().splitlines()):
        raise BackupError(f"restore volumes remain after cleanup: {name}")


def settings_preserved(expected, actual) -> bool:
    if isinstance(expected, dict):
        return isinstance(actual, dict) and all(
            value is None or (key in actual and settings_preserved(value, actual[key]))
            for key, value in expected.items()
        )
    return expected == actual


def verify_meili_restore(name: str, key: str, inventory: dict, *,
                         accept_content_drift: bool = False) -> list[str]:
    def get(route):
        return meili_get(name, route, key)

    indexes = {}
    offset = 0
    while True:
        page = get(f"/indexes?limit=1000&offset={offset}")
        rows = page.get("results")
        if not isinstance(rows, list) or page.get("total") != len(inventory["indexes"]):
            raise BackupError("restored Meilisearch index count differs")
        for row in rows:
            if not isinstance(row, dict) or not isinstance(row.get("uid"), str):
                raise BackupError("invalid restored Meilisearch index identity")
            uid = row.get("uid")
            if uid in indexes or uid not in inventory["indexes"]:
                raise BackupError("restored Meilisearch index identity differs")
            indexes[uid] = row
        offset += len(rows)
        if offset == page["total"]:
            break
        if not rows or offset > page["total"]:
            raise BackupError("incomplete Meilisearch index pagination")
    content_drift = []
    for uid, expected in inventory["indexes"].items():
        if indexes[uid].get("primaryKey") != expected["metadata.json"].get("primaryKey"):
            raise BackupError("restored Meilisearch primary key differs")
        if not settings_preserved(expected["settings.json"], get(f"/indexes/{uid}/settings")):
            raise BackupError("restored Meilisearch explicit settings differ")
        count = expected["documents.jsonl"]["count"]
        hashes = []
        while True:
            page = get(f"/indexes/{uid}/documents?limit=100&offset={len(hashes)}")
            rows = page.get("results")
            if not isinstance(rows, list) or page.get("total") != count:
                raise BackupError("restored Meilisearch document count differs")
            hashes.extend(document_hash(row) for row in rows)
            if len(hashes) == count:
                break
            if not rows or len(hashes) > count:
                raise BackupError("incomplete Meilisearch document pagination")
        actual_hash = document_set_hash(hashes)
        expected_hash = expected["documents.jsonl"]["sha256"]
        if actual_hash != expected_hash:
            detail = (
                f"restored Meilisearch document contents differ: index={uid}, count={count}, "
                f"expected_sha256={expected_hash}, actual_sha256={actual_hash}")
            if not accept_content_drift:
                raise BackupError(detail)
            content_drift.append(uid)
            print(f"WARN: accepted Meilisearch content drift; {detail}")
    expected_tasks = {item["uid"]: item for item in inventory["tasks"]}
    seen_tasks = set()
    cursor = None
    while True:
        route = "/tasks?limit=1000" + (f"&from={cursor}" if cursor is not None else "")
        page = get(route)
        rows = page.get("results")
        if (type(page.get("total")) is not int or page["total"] != len(expected_tasks) or
                not isinstance(rows, list) or len(rows) > 1000):
            raise BackupError("restored Meilisearch task history count differs")
        for actual in rows:
            uid = actual.get("uid") if isinstance(actual, dict) else None
            if (type(uid) is not int or uid not in expected_tasks or uid in seen_tasks or
                    (cursor is not None and uid > cursor)):
                raise BackupError("restored Meilisearch task identity differs")
            if any(actual.get(field) != value for field, value in expected_tasks[uid].items()):
                raise BackupError("restored Meilisearch task identity or terminal evidence differs")
            seen_tasks.add(uid)
        next_cursor = page.get("next")
        if next_cursor is None:
            if seen_tasks != expected_tasks.keys():
                raise BackupError("incomplete Meilisearch task pagination")
            break
        if (not rows or len(seen_tasks) >= len(expected_tasks) or
                type(next_cursor) is not int or next_cursor < 0 or
                next_cursor >= min(item["uid"] for item in rows)):
            raise BackupError("invalid Meilisearch task pagination cursor")
        cursor = next_cursor
    return content_drift


def drill_meili(path: Path, evidence: dict, name: str, token: str,
                restore_image: str | None, *, accept_content_drift: bool = False) -> None:
    inventory = dump_inventory(path / "meilisearch.dump")
    image = restore_image or evidence["source_image"]
    key = secrets.token_urlsafe(32)
    env = {**os.environ, "MEILI_MASTER_KEY": key}
    run(["docker", "run", "--rm", "-d", "--name", name,
         "--label", f"addp.restore-drill={token}", "--network", "none",
         "--no-healthcheck", "-e", "MEILI_MASTER_KEY", "--workdir", "/restore",
         "--mount", f"type=bind,src={path / 'meilisearch.dump'},dst=/backup/meilisearch.dump,readonly",
         image, "/bin/meilisearch", "--db-path", "/restore/data.ms",
         "--import-dump", "/backup/meilisearch.dump", "--http-addr", "127.0.0.1:7700",
         "--env", "production", "--no-analytics"], env=env)
    deadline = time.monotonic() + 1200
    while True:
        if not inspect(name)["State"]["Running"]:
            raise BackupError("isolated Meilisearch import process stopped")
        try:
            if meili_get(name, "/health", key).get("status") == "available":
                break
        except BackupError:
            pass
        if time.monotonic() >= deadline:
            raise BackupError("isolated Meilisearch import timed out")
        time.sleep(1)
    expected_version = (restore_image.split(":v", 1)[1].split("@", 1)[0]
                        if restore_image else evidence["source_version"])
    if meili_get(name, "/version", key).get("pkgVersion") != expected_version:
        raise BackupError("isolated Meilisearch version differs from selected image")
    content_drift = verify_meili_restore(name, key, inventory, accept_content_drift=accept_content_drift)
    suffix = (f"; accepted content drift in {len(content_drift)} indexes, not lossless"
              if content_drift else "")
    print(f"PASS: isolated Meilisearch restore {evidence['indexes']} indexes, {evidence['tasks']} tasks{suffix}")


def drill(path: Path, *, meilisearch_restore_image: str | None = None,
          accept_meilisearch_content_drift: bool = False, mysql_target=None, rustfs_target=None) -> None:
    path = private_directory(path, create=False)
    manifest = validate(path)
    if manifest.get("format") == MYSQL_RUSTFS_FORMAT:
        if meilisearch_restore_image or accept_meilisearch_content_drift:
            raise BackupError("Meilisearch options require a PostgreSQL/MinIO backup")
        drill_mysql_rustfs(path, manifest, mysql_target, rustfs_target)
        return
    if mysql_target or rustfs_target:
        raise BackupError("explicit targets require a MySQL/RustFS backup")
    if meilisearch_restore_image is not None:
        if ("meilisearch" not in manifest or not re.fullmatch(
                r"getmeili/meilisearch:v\d+\.\d+\.\d+@sha256:[0-9a-f]{64}",
                meilisearch_restore_image)):
            raise BackupError("Meilisearch restore requires a collected dump and a fixed tag with digest")
    token = secrets.token_hex(8)
    pg_name = f"addp-restore-drill-pg-{token}"
    minio_name = f"addp-restore-drill-minio-{token}"
    meili_name = f"addp-restore-drill-meili-{token}"
    label = f"addp.restore-drill={token}"
    source = manifest["source"]
    password = secrets.token_urlsafe(24)
    try:
        env = {**os.environ, "POSTGRES_PASSWORD": password}
        run(["docker", "run", "--rm", "-d", "--name", pg_name, "--label", label,
             "--network", "none", "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_USER=addp",
             "-e", "POSTGRES_DB=postgres", source["postgres_image"]], env=env)
        wait_postgres_initialized(pg_name)
        # The ADDP image's default template includes PostGIS sample schemas.
        # A fresh template0 database lets pg_restore recreate exactly the dump.
        run(["docker", "exec", pg_name, "createdb", "-U", "addp", "-T", "template0",
             "addp_restore"])
        with (path / "postgres.dump").open("rb") as stream:
            run(["docker", "exec", "-i", pg_name, "pg_restore", "-U", "addp", "-d",
                 "addp_restore", "--no-owner", "--no-acl", "--exit-on-error"],
                stdin=stream, timeout=1200)
        if pg_counts(pg_name, "addp_restore") != manifest["postgres_counts"]:
            raise BackupError("restored PostgreSQL row counts differ from backup")

        env = {**os.environ, "MINIO_ROOT_USER": "drilladmin", "MINIO_ROOT_PASSWORD": password}
        run(["docker", "run", "--rm", "-d", "--name", minio_name, "--label", label,
             "--network", "none", "-e", "MINIO_ROOT_USER", "-e", "MINIO_ROOT_PASSWORD",
             source["minio_image"], "server", "/data", "--address", ":9000"], env=env)
        minio_info = inspect(minio_name)
        destination_env = mc_env(minio_info, "dst", "127.0.0.1")
        network = f"container:{minio_name}"
        deadline = time.monotonic() + 90
        while True:
            try:
                mc(["ls", "dst"], env=destination_env, image=source["mc_image"],
                   network=network, timeout=15)
                break
            except BackupError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(1)
        mount = [(path / "minio", "/backup", True)]
        mc(["admin", "cluster", "bucket", "import", "dst", "/backup/src-bucket-metadata.zip"],
           env=destination_env, image=source["mc_image"], network=network, mounts=mount)
        mc(["admin", "cluster", "iam", "import", "dst", "/backup/src-iam-info.zip"],
           env=destination_env, image=source["mc_image"], network=network, mounts=mount)
        restored = bucket_names(mc(["--json", "ls", "dst"], env=destination_env,
                                   image=source["mc_image"], network=network).stdout)
        if restored != manifest["buckets"]:
            raise BackupError("restored MinIO buckets differ from backup")
        with tempfile.TemporaryDirectory(prefix="addp-restore-verify-") as verify_name:
            verify = Path(verify_name)
            for bucket in restored:
                local = path / "minio" / "objects" / bucket
                mc(["mirror", "--summary", str(Path("/backup") / "objects" / bucket),
                    f"dst/{bucket}"], env=destination_env, image=source["mc_image"],
                   network=network, mounts=mount, timeout=3600)
                (verify / bucket).mkdir()
                mc(["mirror", "--summary", f"dst/{bucket}", f"/verify/{bucket}"],
                   env=destination_env, image=source["mc_image"], network=network,
                   mounts=[(verify, "/verify", False)], timeout=3600)
                if files_under(local) != files_under(verify / bucket):
                    raise BackupError(f"restored MinIO objects differ: {bucket}")
        print(f"PASS: isolated PostgreSQL restore {manifest['postgres_counts']}")
        print(f"PASS: isolated MinIO restore {len(restored)} buckets")
        if "meilisearch" in manifest:
            drill_meili(path, manifest["meilisearch"], meili_name, token, meilisearch_restore_image,
                        accept_content_drift=accept_meilisearch_content_drift)
        validate(path)
    finally:
        failures = []
        for name in (meili_name, minio_name, pg_name):
            try:
                cleanup_owned(name, token, remove_volumes=True)
            except (BackupError, OSError, ValueError, subprocess.TimeoutExpired) as error:
                failures.append(str(error))
        if failures:
            raise BackupError("restore drill cleanup not proven: " + "; ".join(failures))
    print("PASS: restore drill containers have zero remaining owned resources")


def selected_providers() -> tuple[str, str]:
    keys = {"ADDP_INFRA_DATABASE_PROVIDER": "postgres", "ADDP_INFRA_OBJECTSTORE_PROVIDER": "minio"}
    env_file = ROOT / ".env"
    if env_file.is_file():
        for line in env_file.read_text().splitlines():
            key, _, value = line.strip().removeprefix("export ").partition("=")
            if key in keys:
                parts = shlex.split(value, comments=True)
                keys[key] = parts[0] if len(parts) == 1 else ""
    return tuple(os.environ.get(key, value) for key, value in keys.items())


def backup_names(names, pattern, excluded=()):
    if (not isinstance(names, list) or not names or
            any(not isinstance(name, str) or not re.fullmatch(pattern, name) or name in excluded for name in names) or
            len(set(names)) != len(names)):
        raise BackupError("backup scope must contain distinct valid names")
    return names


def mysql_schemas(names):
    return backup_names(names, r"[a-z][a-z0-9_]{0,63}", {"mysql", "sys", "performance_schema", "information_schema"})


def fixed_container(reference):
    if not re.fullmatch(r"[a-f0-9]{64}", reference or ""):
        raise BackupError("provide a full local Docker container ID")
    info = inspect(reference)
    if info["Id"] != reference or not info["State"]["Running"]:
        raise BackupError("selected container is not running")
    return info


def mysql_command(container, tool="mysql", args=(), *, query=None, stdin=None, stdout=None):
    # Avoid printing SQL or a child exception containing credentials on a failing import.
    result = subprocess.run(["docker", "exec", "-i", container["Id"], "sh", "-ec",
                             'export MYSQL_PWD="${MYSQL_ROOT_PASSWORD:?}"; exec "$@"',
                             "backup", tool, "--protocol=tcp", "-h127.0.0.1", "-uroot", *args],
                            input=query.encode() if query is not None else None, stdin=stdin,
                            stdout=stdout if stdout is not None else subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=3600, check=False)
    if result.returncode:
        raise BackupError(f"{tool} failed in selected MySQL container (exit {result.returncode})")
    return result.stdout.decode() if stdout is None else None


def mysql_inventory(container, schemas):
    scope = ",".join(f"'{name}'" for name in schemas)
    queries = {
        "tables": f"SELECT JSON_ARRAY(TABLE_SCHEMA,TABLE_NAME) FROM information_schema.tables WHERE TABLE_SCHEMA IN ({scope}) ORDER BY 1;",
        "routines": f"SELECT JSON_ARRAY(ROUTINE_SCHEMA,ROUTINE_NAME) FROM information_schema.routines WHERE ROUTINE_SCHEMA IN ({scope}) ORDER BY 1;",
        "events": f"SELECT JSON_ARRAY(EVENT_SCHEMA,EVENT_NAME) FROM information_schema.events WHERE EVENT_SCHEMA IN ({scope}) ORDER BY 1;",
        "triggers": f"SELECT JSON_ARRAY(TRIGGER_SCHEMA,TRIGGER_NAME) FROM information_schema.triggers WHERE TRIGGER_SCHEMA IN ({scope}) ORDER BY 1;",
    }
    return {name: [json.loads(row) for row in mysql_command(container, args=("-NBr",), query=query).splitlines()]
            for name, query in queries.items()}


def mysql_row_counts(container, inventory):
    def quoted(name):
        return "`" + name.replace("`", "``") + "`"

    statements = "\n".join(f"SELECT COUNT(*) FROM {quoted(schema)}.{quoted(table)};"
                           for schema, table in inventory["tables"])
    return [int(line) for line in mysql_command(container, args=("-NBr",), query=statements).splitlines()] if statements else []


def rustfs_client(container):
    try:
        from minio import Minio
        from minio.error import MinioException
        from urllib3.exceptions import HTTPError
        from urllib3 import PoolManager, Timeout
    except ImportError:
        raise BackupError("install common-python[infra-minio] in the backup Python environment") from None
    addresses = {item["HostPort"] for item in container["NetworkSettings"]["Ports"].get("9000/tcp") or []
                 if item["HostIp"] in {"127.0.0.1", "0.0.0.0"}}
    if len(addresses) != 1:
        raise BackupError("RustFS needs a unique locally reachable published S3 port")
    env = dict(line.split("=", 1) for line in container["Config"]["Env"] if "=" in line)
    class BackupClient(Minio):
        def _execute(self, *args, **kwargs):
            try:
                return super()._execute(*args, **kwargs)
            except (MinioException, HTTPError) as error:
                raise BackupError(f"RustFS S3 operation failed ({type(error).__name__})") from None

    return BackupClient(f"127.0.0.1:{addresses.pop()}", access_key=env["RUSTFS_ACCESS_KEY"],
                 secret_key=env["RUSTFS_SECRET_KEY"], secure=False, region="us-east-1",
                 http_client=PoolManager(timeout=Timeout(connect=5, read=60), retries=False))


def object_stream(client, bucket, key, destination=None):
    response = client.get_object(bucket, key)
    content_hash = hashlib.sha256()
    count = 0
    try:
        for chunk in response.stream(1024 * 1024):
            content_hash.update(chunk)
            count += len(chunk)
            if destination is not None:
                destination.write(chunk)
        return {"size": count, "sha256": content_hash.hexdigest(),
                "content_type": response.headers.get("Content-Type") or "application/octet-stream"}
    finally:
        response.close()
        response.release_conn()


def local_image_manifests(image):
    endpoint = os.environ.get("DOCKER_HOST") if not os.environ.get("DOCKER_CONTEXT") else None
    if not endpoint:
        endpoint = json.loads(run(["docker", "context", "inspect"]).stdout)[0]["Endpoints"]["docker"]["Host"]
    if not endpoint.startswith("unix:///"):
        raise BackupError("backup and restore require a local Docker socket")
    return json.loads(run(["curl", "--disable", "--fail", "--silent", "--show-error", "--noproxy", "*",
                           "--unix-socket", endpoint.removeprefix("unix://"),
                           f"http://localhost/v1.49/images/{image}/json?manifests=1"]).stdout)


def release_identity(container, source=None):
    image = image_id(container)
    metadata = local_image_manifests(image)
    index = metadata.get("Descriptor", {})
    digest_re = r"sha256:[0-9a-f]{64}"
    if (metadata["Id"] != image or index.get("mediaType") not in {
            "application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json"}
            or not re.fullmatch(digest_re, index.get("digest", ""))):
        raise BackupError("container image has no verifiable release index")

    native = run(["docker", "version", "--format", "{{.Server.Os}}/{{.Server.Arch}}"]).stdout.decode().strip()
    member = (container.get("ImageManifestDescriptor") or {}).get("digest", "")
    members = {}
    for item in metadata.get("Manifests") or []:
        if item.get("Kind") == "image":
            descriptor = item["Descriptor"]
            platform = descriptor["platform"]
            members[descriptor["digest"]] = (platform["os"] + "/" + platform["architecture"], item["Available"])
    if not re.fullmatch(digest_re, member) or members.get(member) != (native, True):
        raise BackupError("running container is not a native member of its release index")
    if source and (source["index"] != index["digest"] or
                   members.get(source["member"], (None, False))[0] != source["platform"]):
        raise BackupError("source and target must be verified members of the same release index")
    return {"container": container["Id"], "image": image, "index": index["digest"], "member": member,
            "platform": native}


def create_mysql_rustfs(root, reference, schemas, buckets):
    schemas = mysql_schemas(schemas)
    buckets = backup_names(buckets, BUCKET_RE)
    mysql = fixed_container(reference)
    rustfs = owned_source("addp-rustfs", "rustfs")
    releases = {name: release_identity(item) for name, item in (("mysql", mysql), ("rustfs", rustfs))}
    client = rustfs_client(rustfs)
    root = private_directory(root, create=True)
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    target = root / f"addp-infra-{stamp}-{secrets.token_hex(3)}.incomplete"
    target.mkdir(mode=0o700)
    try:
        inventory = mysql_inventory(mysql, schemas)
        if {schema for schema, _ in inventory["tables"]} != set(schemas):
            raise BackupError("every selected source database must have installed tables")
        with (target / "mysql.sql").open("xb") as stream:
            mysql_command(mysql, "mysqldump", ("--single-transaction", "--routines", "--triggers", "--events",
                          "--hex-blob", "--no-tablespaces", "--set-gtid-purged=OFF", "--skip-add-drop-table",
                          "--databases", *schemas), stdout=stream)
        env_file = ROOT / ".env"
        if env_file.is_symlink() or not env_file.is_file():
            raise BackupError("root .env is unavailable")
        shutil.copyfile(env_file, target / "source.env")
        (target / "source.env").chmod(0o600)
        (target / "mysql.sql").chmod(0o600)
        (target / "objects").mkdir(mode=0o700)
        objects = []
        for bucket in buckets:
            for item in client.list_objects(bucket, recursive=True):
                file = f"objects/{len(objects)}"
                with (target / file).open("xb") as stream:
                    facts = object_stream(client, bucket, item.object_name, stream)
                if facts["size"] != item.size:
                    raise BackupError("source object size changed during backup")
                objects.append({"bucket": bucket, "key": item.object_name, "file": file, **facts})
        manifest = {
            "format": MYSQL_RUSTFS_FORMAT, "created_at": stamp,
            "source": releases,
            "schemas": schemas, "inventory": inventory, "row_counts": mysql_row_counts(mysql, inventory),
            "buckets": buckets, "objects": objects, "files": files_under(target),
        }
        validate_mysql_rustfs(manifest)
        (target / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
        (target / "manifest.json").chmod(0o600)
        final = target.with_name(target.name.removesuffix(".incomplete"))
        target.rename(final)
        return final
    except Exception:
        print(f"Incomplete backup retained for inspection: {target}")
        raise


def validate_mysql_rustfs(manifest):
    mysql_schemas(manifest["schemas"])
    buckets = backup_names(manifest["buckets"], BUCKET_RE)
    for name in ("mysql", "rustfs"):
        identity = manifest["source"][name]
        if not (re.fullmatch(r"[a-f0-9]{64}", identity["container"]) and
                all(re.fullmatch(r"sha256:[a-f0-9]{64}", identity.get(k, "")) for k in ("image", "index", "member")) and
                re.fullmatch(r"linux/[a-z0-9_]+", identity.get("platform", ""))):
            raise BackupError("invalid source container or image in backup")
    files = {"mysql.sql", "source.env"}
    keys = set()
    for index, item in enumerate(manifest["objects"]):
        file = f"objects/{index}"
        key = (item["bucket"], item["key"])
        if (key in keys or key[0] not in buckets or not isinstance(key[1], str) or not key[1] or
                item["file"] != file or not isinstance(item["content_type"], str) or
                manifest["files"].get(file) != {"size": item["size"], "sha256": item["sha256"]}):
            raise BackupError("object inventory differs from backup files")
        files.add(file)
        keys.add(key)
    if files != set(manifest["files"]) or not manifest["files"]["mysql.sql"]["size"]:
        raise BackupError("unexpected or empty MySQL/RustFS backup files")


def populate_mysql_rustfs(path, manifest, mysql, rustfs, *, explicit):
    for name, target in (("mysql", mysql), ("rustfs", rustfs)):
        source = manifest["source"][name]
        if (target["Id"] == source["container"] or
                (explicit and (target["Config"].get("Labels") or {}).get("addp.restore-target") != "true")):
            raise BackupError(f"{name} must be a dedicated restore target")
        release_identity(target, source)
    client = rustfs_client(rustfs)
    if any(mysql_inventory(mysql, manifest["schemas"]).values()):
        raise BackupError("target MySQL schemas must be empty")
    existing = {bucket.name for bucket in client.list_buckets()}
    for bucket in set(manifest["buckets"]) & existing:
        if any(client.list_objects(bucket, recursive=True)):
            raise BackupError(f"target bucket must be empty: {bucket}")
    print("PASS: target MySQL schemas and RustFS buckets are empty", flush=True)
    if manifest["inventory"]["events"] and mysql_command(mysql, args=("-NBr",), query="SELECT @@event_scheduler;").strip() not in {"OFF", "DISABLED"}:
        raise BackupError("disable the target MySQL event scheduler before importing scheduled events")
    with (path / "mysql.sql").open("rb") as stream:
        mysql_command(mysql, stdin=stream)
    inventory = mysql_inventory(mysql, manifest["schemas"])
    if inventory != manifest["inventory"] or mysql_row_counts(mysql, inventory) != manifest["row_counts"]:
        raise BackupError("restored MySQL inventory or row counts differ from backup")
    for bucket in manifest["buckets"]:
        if bucket not in existing:
            client.make_bucket(bucket)
    for obj in manifest["objects"]:
        client.fput_object(obj["bucket"], obj["key"], str(path / obj["file"]), content_type=obj["content_type"])
        if object_stream(client, obj["bucket"], obj["key"]) != {key: obj[key] for key in ("size", "sha256", "content_type")}:
            raise BackupError("restored RustFS content differs from backup")
    validate(path)
    print(f"PASS: restored MySQL schemas {', '.join(manifest['schemas'])} and {len(manifest['objects'])} RustFS objects")


def wait_restore_target(probe):
    deadline = time.monotonic() + 90
    while True:
        try:
            return probe()
        except (BackupError, OSError):
            if time.monotonic() >= deadline:
                raise BackupError("isolated restore target did not become ready") from None
            time.sleep(1)


def drill_mysql_rustfs(path, manifest, mysql_ref, rustfs_ref):
    if mysql_ref or rustfs_ref:
        populate_mysql_rustfs(path, manifest, fixed_container(mysql_ref), fixed_container(rustfs_ref), explicit=True)
        return
    token = secrets.token_hex(8)
    mysql = f"addp-restore-drill-mysql-{token}"
    rustfs = f"addp-restore-drill-rustfs-{token}"
    label = f"addp.restore-drill={token}"
    source = manifest["source"]
    password = secrets.token_urlsafe(24)
    try:
        run(["docker", "run", "--rm", "-d", "--name", mysql, "--label", label, "--network", "none",
             "-e", "MYSQL_ROOT_PASSWORD", source["mysql"]["index"], "--log-bin-trust-function-creators=ON", "--event-scheduler=OFF"],
            env={**os.environ, "MYSQL_ROOT_PASSWORD": password})
        run(["docker", "run", "--rm", "-d", "--name", rustfs, "--label", label,
             "-p", "127.0.0.1::9000", "-e", "RUSTFS_ACCESS_KEY=drilladmin", "-e", "RUSTFS_SECRET_KEY",
             "-e", "RUSTFS_VOLUMES=/data", source["rustfs"]["index"]],
            env={**os.environ, "RUSTFS_SECRET_KEY": password})
        mysql_target, rustfs_target = inspect(mysql), inspect(rustfs)
        wait_restore_target(lambda: mysql_command(mysql_target, query="SELECT 1;"))
        wait_restore_target(lambda: rustfs_client(rustfs_target).list_buckets())
        populate_mysql_rustfs(path, manifest, mysql_target, rustfs_target, explicit=False)
    finally:
        failures = []
        for name in (rustfs, mysql):
            try:
                cleanup_owned(name, token, remove_volumes=True)
            except (BackupError, OSError, ValueError, subprocess.TimeoutExpired) as error:
                failures.append(str(error))
        if failures:
            raise BackupError("restore drill cleanup not proven: " + "; ".join(failures))
    print("PASS: restore drill containers have zero remaining owned resources")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    action = parser.add_subparsers(dest="action", required=True)
    create_parser = action.add_parser("create")
    create_parser.add_argument("--output-root", required=True, type=Path)
    create_parser.add_argument("--meilisearch-dump", type=Path)
    create_parser.add_argument("--meilisearch-dump-task", type=int)
    create_parser.add_argument("--mysql-container")
    create_parser.add_argument("--mysql-schemas")
    create_parser.add_argument("--rustfs-buckets")
    drill_parser = action.add_parser("drill")
    drill_parser.add_argument("--backup-dir", required=True, type=Path)
    drill_parser.add_argument("--meilisearch-restore-image")
    drill_parser.add_argument("--accept-meilisearch-content-drift", action="store_true")
    drill_parser.add_argument("--mysql-target")
    drill_parser.add_argument("--rustfs-target")
    args = parser.parse_args()
    os.umask(0o077)
    try:
        if args.action == "create":
            providers = selected_providers()
            if providers == ("mysql", "rustfs"):
                if not all((args.mysql_container, args.mysql_schemas, args.rustfs_buckets)) or args.meilisearch_dump is not None or args.meilisearch_dump_task is not None:
                    raise BackupError("MySQL and RustFS backup requires explicit source and scope")
                result = create_mysql_rustfs(args.output_root, args.mysql_container,
                                             args.mysql_schemas.split(","), args.rustfs_buckets.split(","))
            elif providers == ("postgres", "minio"):
                if args.mysql_container or args.mysql_schemas or args.rustfs_buckets:
                    raise BackupError("MySQL/RustFS options require that deployment selection")
                result = create(args.output_root, meilisearch_dump=args.meilisearch_dump,
                                meilisearch_dump_task=args.meilisearch_dump_task)
            else:
                raise BackupError("supported backup pairs are PostgreSQL/MinIO and MySQL/RustFS")
            print(f"Backup created: {result}")
        else:
            drill(args.backup_dir, meilisearch_restore_image=args.meilisearch_restore_image,
                  accept_meilisearch_content_drift=args.accept_meilisearch_content_drift,
                  mysql_target=args.mysql_target, rustfs_target=args.rustfs_target)
    except (BackupError, OSError, KeyError, ValueError, tarfile.TarError, EOFError,
            subprocess.TimeoutExpired) as error:
        raise SystemExit(f"Backup operation failed: {error}") from None


if __name__ == "__main__":
    main()
