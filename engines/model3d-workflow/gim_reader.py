"""Bounded GIMPKGT line inspection. Archive parsing runs only in the child."""
import base64
import json
from pathlib import Path
import re
import struct
import subprocess
import sys
import tempfile
import threading
import unicodedata
import zlib

MAX_SOURCE = 8 << 20
MAX_REQUEST = 4 * ((MAX_SOURCE + 2) // 3) + 4096
MAX_EXPANDED = 32 << 20
MAX_FILES = 4096
MAGIC = bytes.fromhex("377abcaf271c")
OPERATORS = ("gim_probe", "gim_inspect")
_SLOTS = threading.BoundedSemaphore(2)
_CHILD = re.compile(r"SUBSYSTEM\d*|SUBDEVICE\d+|SUBLOGICALMODEL\d+|SECTION\d+|STRAINSECTION\d+|"
                    r"GROUP\d+|BASE\d+(?:\.BASE)?|TOWER\d*|STRING\d+\.STRING")


class InvalidPackage(Exception):
    pass


class Unsupported(Exception):
    pass


class Limit(Exception):
    pass


def available():
    try:
        from libarchive.read import new_archive_read
        with new_archive_read(format_name="7zip", filter_name="none"):
            pass
    except Exception:
        return False
    return True


def _require(condition):
    if not condition:
        raise InvalidPackage


def _budget(condition):
    if not condition:
        raise Limit


def _archive(data):
    _budget(len(data) <= MAX_SOURCE)
    _require(data.startswith(b"GIMPKGT"))
    offset = data.find(MAGIC, 7, 8192)
    _require(offset >= 7 and data.find(MAGIC, offset + 1, 8192) == -1)
    header = data[offset:offset + 32]
    _require(len(header) == 32)
    major, minor, checksum, pos, size, digest = struct.unpack("<BBIQQI", header[6:])
    if major != 0 or minor > 4:
        raise Unsupported
    _require(zlib.crc32(header[12:]) == checksum)
    _budget(size <= 1 << 20)
    _require(size > 0 and offset + 32 + pos + size == len(data))
    _require(zlib.crc32(data[-size:]) == digest)
    return data[offset:]


def _key(path):
    _require(isinstance(path, str) and 0 < len(path) <= 512 and not re.search(r"[\\:\x00-\x1f]", path))
    parts = path.split("/")
    _require(len(parts) <= 12 and all(p not in ("", ".", "..") for p in parts))
    return unicodedata.normalize("NFC", path).casefold()


def _node(content):
    entity = None
    children = {}
    for line in content.decode("utf-8-sig").splitlines():
        field, _, value = line.partition("=")
        field, value = field.strip().upper(), value.strip()
        if field == "ENTITYNAME":
            _require(entity is None and 0 < len(value) <= 64)
            entity = value.upper()
        elif _CHILD.fullmatch(field):
            _require(field not in children and "/" not in value and value.lower().endswith(".cbm"))
            children[field] = _key("cbm/" + value)
    return entity, children


def _summary(nodes):
    root = "cbm/project.cbm"
    _require(root in nodes)
    entity, refs = nodes[root]
    _require(not entity and len(refs) == 1)
    field, first = next(iter(refs.items()))
    _require(field.startswith("SUBSYSTEM") and first in nodes)
    if nodes[first][0] != "F1SYSTEM":
        raise Unsupported
    seen, towers, pending = set(), set(), [root]
    wires = missing = edges = 0
    while pending:
        name = pending.pop()
        if name in seen:
            continue
        seen.add(name)
        entity, refs = nodes[name]
        wires += entity == "WIRE"
        for tag, child in refs.items():
            if child not in nodes:
                missing += 1
                continue
            edges += 1
            pending.append(child)
            # TOWER_DEVICE also describes accessories. Only explicit tower slots count.
            if entity == "F4SYSTEM" and tag.startswith("TOWER") and nodes[child][0] == "TOWER_DEVICE":
                towers.add(child)
    return dict(node_count=len(seen), edge_count=edges, missing_child_count=missing,
                tower_count=len(towers), wire_count=wires)


def inspect(data):
    import libarchive
    payload = _archive(data)
    paths, nodes = set(), {}
    expanded = files = references = 0
    with libarchive.memory_reader(payload, format_name="7zip", filter_name="none") as archive:
        for entry in archive:
            _budget(len(paths) < MAX_FILES)
            _require(not entry.issym and not entry.islnk and (entry.isdir or entry.isreg))
            name = entry.pathname
            _require(isinstance(name, str))
            key = _key(name.removesuffix("/") if entry.isdir else name)
            _require(key not in paths)
            paths.add(key)
            if entry.isdir:
                continue
            files += 1
            _budget(0 <= entry.size <= 4 << 20)
            _budget(expanded + entry.size <= min(MAX_EXPANDED, len(payload) * 100))
            cbm = key.startswith("cbm/") and key.endswith(".cbm")
            if cbm:
                _budget(entry.size <= 65536)
            actual = 0
            content = bytearray()
            for chunk in entry.get_blocks():
                actual += len(chunk)
                _require(actual <= entry.size)
                content.extend(chunk if cbm else chunk[:max(0, 7 - len(content))])
            _require(actual == entry.size)
            if content.startswith((MAGIC, b"GIMPKGT", b"PK\x03\x04")):
                raise Unsupported
            expanded += actual
            if cbm:
                nodes[key] = _node(content)
                references += len(nodes[key][1])
                _budget(references <= 65536)
    return dict(envelope="GIMPKGT", project_kind="line", file_count=files,
                expanded_bytes=expanded, cbm_count=len(nodes), **_summary(nodes))


def _worker():
    import resource
    resource.setrlimit(resource.RLIMIT_CPU, (5, 6))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    if sys.platform.startswith("linux"):
        resource.setrlimit(resource.RLIMIT_AS, (512 << 20, 512 << 20))
    from libarchive.exception import ArchiveError
    try:
        summary = inspect(sys.stdin.buffer.read(MAX_SOURCE + 1))
        return {"outcome": "matched", "summary": summary}
    except (InvalidPackage, UnicodeError, ArchiveError):
        return {"outcome": "not_matched"}
    except Unsupported:
        return {"outcome": "unsupported"}
    except (Limit, MemoryError):
        return {"outcome": "limit_exceeded"}


def invoke(name, payload, timeout):
    if (not isinstance(payload, dict) or set(payload) != {"content_type", "encoding", "data"}
            or payload["content_type"] != "application/octet-stream" or payload["encoding"] != "base64"
            or not isinstance(payload["data"], str) or not payload["data"]):
        raise ValueError("invalid binary payload")
    if not _SLOTS.acquire(blocking=False):
        raise BlockingIOError
    try:
        data = base64.b64decode(payload["data"], validate=True)
        if len(data) > MAX_SOURCE:
            return {"outcome": "limit_exceeded"}
        with tempfile.TemporaryDirectory() as work:
            result = subprocess.run(
                [sys.executable, "-I", "-B", str(Path(__file__).resolve())], input=data,
                cwd=work, env={"LC_ALL": "C.UTF-8"}, timeout=min(timeout or 10, 10),
                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True)
        response = json.loads(result.stdout)
        if name == "gim_probe":
            response.pop("summary", None)
        return response
    finally:
        _SLOTS.release()


if __name__ == "__main__":
    print(json.dumps(_worker()))
