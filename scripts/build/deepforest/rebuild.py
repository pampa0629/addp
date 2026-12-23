"""Rebuild from pinned public inputs or a local source directory into a NEW directory.

Run via make rebuild-deepforest. Never approves, uploads or installs a model.
"""

import argparse
import hashlib
import json
import platform
import shutil
import subprocess
import sys
import tempfile
import zlib
from pathlib import Path

HERE = Path(__file__).resolve().parent
PROBE = HERE.parents[2] / "inference/backend/internal/modelpackage/probe.py"
SOURCE = "https://huggingface.co/weecology/deepforest-tree"
REVISION = "cc21436bc5d572dde8ff5f93c1e71a32f563cace"
LICENSE_REVISION = "5d4e72dc5214eb8d7a8eba9ff1385ee6a7e72b59"
LICENSE_BLOB = "84a231314c2072017fcf91f4bfe0c35d7b20a1b3"
INPUTS = {
    "model.safetensors": "d37a7af0b5ba2754282a80d41b4c7b66e8c7149234df5bf3f41bdaf57d329fc8",
    "README.md": "4b56889b14f19c883e938aa28dca0474afdf43c0219b7ea5582cadbe0c0ef801",
    "LICENSE": "5487293ab54d4861d41b5f51622b236f610def978abf6d88091f74559232ab14",
}
# Comparison baseline only. Never supply this constant as deployment approval.
CANDIDATE = "294b0734a1cbb712fec1d57cf7adc3fe0623894bb627251c0ac0e787a45ea08b"


def sha(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def prepare(work, source):
    for name, expected in INPUTS.items():
        path = work / name
        if source:
            shutil.copyfile(source / name, path)
        else:
            url = f"{SOURCE}/resolve/{REVISION}/{name}"
            if name == "LICENSE":
                url = f"https://raw.githubusercontent.com/weecology/DeepForest/{LICENSE_REVISION}/LICENSE"
            subprocess.run(
                [
                    "curl",
                    "-q",
                    "-fsSL",
                    "--proto",
                    "=https",
                    "--max-time",
                    "300",
                    "-o",
                    path,
                    url,
                ],
                check=True,
            )
        if sha(path) != expected:
            raise ValueError(f"source digest mismatch: {name}")


def convert(work):
    for step in ("sample.py", "export.py", "archive.py"):
        args = [sys.executable, "-I", HERE / step]
        if step == "archive.py":
            args.extend([SOURCE, REVISION, LICENSE_BLOB])
        subprocess.run(args, cwd=work, check=True)


def rebuild(output, source):
    output.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory(dir=output) as tmp:
        work = Path(tmp)
        prepare(work, source)
        convert(work)
        package = work / "deepforest-tree.zip"
        digest = sha(package)
        if digest != CANDIDATE:
            raise ValueError(f"candidate digest mismatch: {digest}")
        with package.open("rb") as stream:
            subprocess.run([sys.executable, "-I", PROBE], stdin=stream, check=True)
        report = {
            "status": "reproduced_pending_review",
            "package_sha256": digest,
            "bytes": package.stat().st_size,
            "source": SOURCE,
            "revision": REVISION,
            "license_blob": LICENSE_BLOB,
            "license_revision": LICENSE_REVISION,
            "source_sha256": INPUTS,
            "input_mode": "local" if source else "upstream",
            "python": platform.python_version(),
            "platform": platform.platform(),
            "zlib": zlib.ZLIB_RUNTIME_VERSION,
            "commit": subprocess.check_output(
                ["git", "rev-parse", "HEAD"], cwd=HERE, text=True
            ).strip(),
            "recipe_sha256": {
                p.name: sha(p)
                for p in [
                    Path(__file__),
                    HERE / "sample.py",
                    HERE / "export.py",
                    HERE / "archive.py",
                    HERE / "requirements-macos-arm64.txt",
                    PROBE,
                ]
            },
        }
        package.rename(output / package.name)
    (output / "report.json").write_text(
        json.dumps(report, indent=2, sort_keys=True) + "\n"
    )
    print("Reproduced, pending independent review:", digest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    inputs = parser.add_mutually_exclusive_group(required=True)
    inputs.add_argument("--source", type=Path)
    inputs.add_argument("--fetch", action="store_true")
    options = parser.parse_args()
    rebuild(options.output, options.source)
