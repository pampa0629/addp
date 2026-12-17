#!/usr/bin/env python3
"""Prepare only the historical Git objects consumed by the full platform gate."""

import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import tempfile


def sources(root):
    pairs = set()
    for path in (root / "ontology/backend/internal/platform").glob("*.review.json"):
        for source in json.loads(path.read_text(encoding="utf-8"))["sources"]:
            pairs.add((source["commit"], source["path"]))
    if not pairs:
        raise ValueError("missing platform review sources")
    topology = runpy.run_path(str(root / "scripts/test/vector-topology-capacity.py"))
    for version in ("LEGACY_COMMIT", "BATCHED_COMMIT"):
        pairs.add((topology[version], topology["GEOMETRY_MODULE"]))
    for commit, path in pairs:
        if (not re.fullmatch(r"[0-9a-f]{40}", commit) or not path
                or any(part in {"", ".", ".."} for part in path.split("/"))
                or any(char in path for char in "\x00\r\n\\")):
            raise ValueError("invalid platform source revision or path")
    return sorted(pairs)


def git(root, *args, lines=(), **env):
    return subprocess.run(
        ["git", *args], cwd=root, text=True, check=True, stdout=subprocess.PIPE,
        input="".join(line + "\n" for line in lines), timeout=45,
        env={**os.environ, "GIT_TERMINAL_PROMPT": "0", "GIT_NO_LAZY_FETCH": "1", **env},
    ).stdout.splitlines()


def prepare(root, store):
    pairs = sources(root)
    contract = root / "scripts/test/redis-core-http-contract.json"
    redis = json.loads(contract.read_text(encoding="utf-8"))["product_sha"]
    if not re.fullmatch(r"[0-9a-f]{40}", redis):
        raise ValueError("invalid Redis fixture revision")
    revisions = sorted({commit for commit, _ in pairs} | {redis})
    specs = [f"{commit}:{path}" for commit, path in pairs]
    # Keep partial-clone settings and shallow boundaries out of the PR checkout.
    remote, = git(root, "remote", "get-url", "origin")
    git(store, "init", "--bare", "-q")
    fetch = ("fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--stdin")
    git(store, *fetch, "--depth=1", "--filter=blob:none", remote, lines=revisions)
    blobs = git(store, "rev-parse", "--revs-only", *specs)
    if len(blobs) != len(specs) or not all(re.fullmatch(r"[0-9a-f]{40}", oid) for oid in blobs):
        raise ValueError("unresolved platform source revisions")

    # RedisPinnedFixtureTest checks out this sparse tree in a nested clone.
    # Enumerate owners at the pinned revision, including those removed since.
    directories = git(store, "ls-tree", "-rd", "--name-only", redis)
    owners = [path for path in directories if re.fullmatch(r"[^/]+/authorization", path)]
    if not owners or not {"common", "system/backend"}.issubset(directories):
        raise ValueError("incomplete Redis fixture tree")
    fixture = git(store, "ls-tree", "-r", "--format=%(objectname)", redis, "--",
                  "common", "system/backend", *owners)
    if not fixture:
        raise ValueError("empty Redis fixture tree")
    blobs.extend(fixture)

    # Only reuse content whose object ID is proven by the recorded tree.
    types = ("cat-file", "--batch-check=%(objecttype)")
    missing = sorted({oid for oid, kind in zip(blobs, git(root, *types, lines=blobs), strict=True)
                      if kind != "blob"})
    if missing:
        git(store, *fetch, remote, lines=missing)
    objects = store / "objects"
    resolved = git(root, *types, lines=specs + fixture, GIT_ALTERNATE_OBJECT_DIRECTORIES=str(objects))
    if resolved != ["blob"] * len(blobs):
        raise ValueError("incomplete historical platform sources")
    print(f"Platform sources: {len(revisions)} revisions, {len(specs)} paths, {len(fixture)} Redis files, {len(missing)} missing blobs")
    return objects


if __name__ == "__main__":
    directory = Path(tempfile.mkdtemp(prefix="platform-sources-", dir=os.environ["RUNNER_TEMP"]))
    try:
        objects = prepare(Path.cwd(), directory)
    except (subprocess.SubprocessError, ValueError, KeyError, TypeError, OSError) as exc:
        print(f"::warning::Platform source preparation failed ({type(exc).__name__}), restoring full history")
    else:
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print(f"objects={objects}", file=output)
