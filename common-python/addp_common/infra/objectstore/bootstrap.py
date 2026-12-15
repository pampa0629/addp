"""Resolve deployment selection once; no owner authorization belongs here."""
import os
import re
from .area import BoundArea
from .ref import AREAS


def resolve_bucket(area, raw):
    if area not in AREAS:
        raise ValueError("unsupported platform object area")
    buckets = {name: name for name in AREAS}
    seen = set()
    for entry in raw.split(",") if raw else ():
        name, separator, target = entry.partition("=")
        if not separator or name not in AREAS or name == "manager" or name in seen:
            raise ValueError("invalid object store binding")
        if not re.fullmatch(r"[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]", target) or re.fullmatch(r"(?:[0-9]+\.){3}[0-9]+", target) or any(x in target for x in ("..", ".-", "-.")):
            raise ValueError("invalid object store bucket")
        seen.add(name)
        buckets[name] = target
    if buckets["inference"] in {
        buckets["standard"], buckets["develop"], "manager", "system", "meta",
        "transfer", "orchestrator", "service", "graph",
    }:
        raise ValueError("inference requires a separate private bucket")
    return buckets[area]


def open_object_area(area) -> BoundArea:
    if os.environ.get("ADDP_INFRA_OBJECTSTORE_PROVIDER", "minio") not in {"minio", "rustfs"}:
        raise ValueError("unsupported platform object provider")
    bucket = resolve_bucket(area, os.environ.get("ADDP_INFRA_OBJECTSTORE_BINDINGS", ""))
    from .minio import bind
    return bind(bucket)
