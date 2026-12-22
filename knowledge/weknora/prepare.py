"""Reconstruct the reviewed WeKnora source in a new, disposable directory."""

import argparse
import hashlib
import json
from pathlib import Path
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent


def additions(lock, overlay):
    files = {
        path.relative_to(overlay).as_posix(): path.read_bytes()
        for path in overlay.rglob("*") if path.is_file()
    }
    if not files or {k: hashlib.sha256(v).hexdigest() for k, v in files.items()} != lock["additions"]:
        raise ValueError("overlay differs from upstream.json")
    return files


def prepare(archive, destination, root=HERE):
    lock = json.loads((root / "upstream.json").read_text())
    files = additions(lock, root / "overlay")
    if destination.exists() or destination.is_symlink():
        raise FileExistsError(destination)
    with archive.open("rb") as stream:
        if hashlib.file_digest(stream, "sha256").hexdigest() != lock["archive_sha256"]:
            raise ValueError("unexpected WeKnora archive SHA-256")
        stream.seek(0)
        with tempfile.TemporaryDirectory(dir=destination.parent) as staging:
            with tarfile.open(fileobj=stream, mode="r:gz") as source:
                if source.pax_headers.get("comment") != lock["commit"]:
                    raise ValueError("archive commit differs from upstream.json")
                source.extractall(staging, filter="data")
            tree = Path(staging).resolve() / ("WeKnora-" + lock["tag"].removeprefix("v"))
            if not tree.is_dir() or tree.is_symlink():
                raise ValueError("unexpected archive root")
            for name, content in files.items():
                target = tree / name
                if target.resolve() != target:
                    raise ValueError(f"symlink in overlay destination: {name}")
                target.parent.mkdir(parents=True, exist_ok=True)
                with target.open("xb") as out:
                    out.write(content)
            tree.rename(destination)
    print(f'{lock["repository"]} {lock["tag"]} {lock["commit"]} addp.{lock["revision"]}')
    for name in sorted(files):
        print("+", name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    prepare(args.archive, args.destination)
