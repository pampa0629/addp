"""Offline engineering-model read example. Only accepts trusted in-memory records."""

from collections import OrderedDict, defaultdict
from dataclasses import dataclass
from hashlib import sha256
import json
from math import isfinite
from secrets import token_urlsafe
from typing import Callable


@dataclass(frozen=True)
class Scope:
    tenant: str
    subject: str
    item: str
    source_version: str
    result_version: str


@dataclass(frozen=True)
class Node:
    key: str
    name: str
    parents: tuple[str, ...] = ()


@dataclass(frozen=True)
class Property:
    origin: str  # instance or template
    source: str
    name: str
    value: str
    unit: str = ""
    group: str = ""
    code: str = ""


@dataclass(frozen=True)
class Part:
    artifact: str  # logical identifier within the result, never a file path
    node: int


@dataclass(frozen=True)
class LocalPoint:
    frame: str
    east_m: float
    north_m: float


@dataclass(frozen=True)
class Instance:
    key: str
    name: str
    kind: str
    nodes: tuple[str, ...] = ()
    properties: tuple[Property, ...] = ()
    parts: tuple[Part, ...] = ()
    point: LocalPoint | None = None


@dataclass(frozen=True)
class Relation:
    source: str
    kind: str
    target: str
    evidence: str


@dataclass(frozen=True)
class Page:
    rows: tuple
    next_cursor: str | None


def unique(records):
    index = {}
    for row in records:
        if not row.key or row.key in index:
            raise ValueError("empty or duplicate key")
        index[row.key] = row
    return index


class Reader:
    """One result and one viewer per reader. Adapter keys stay internal."""

    def __init__(
        self,
        scope: Scope,
        can_read: Callable[[Scope], bool],
        nodes,
        instances,
        relations,
        part_counts,
    ):
        if not all(vars(scope).values()):
            raise ValueError("missing scope")
        self._scope = scope
        self._can_read = can_read
        self._cursors = OrderedDict()
        self._authorize()
        self._nodes = unique(nodes)
        self._objects = unique(instances)
        self._children = defaultdict(list)
        self._members = defaultdict(list)
        self._has_relations = relations is not None
        self._links = defaultdict(list)
        self._picks = defaultdict(list)
        self._parts = {}
        self._refs = {}
        self._keys = {}
        for category, records in (("node", self._nodes), ("object", self._objects)):
            for key in sorted(records):
                payload = json.dumps([vars(scope), category, key], sort_keys=True)
                ref = sha256(payload.encode()).hexdigest()
                self._refs[category, key] = ref
                self._keys[category, ref] = key
        for key, node in sorted(self._nodes.items()):
            for parent in dict.fromkeys(node.parents or (None,)):
                if parent is not None and parent not in self._nodes:
                    raise ValueError("unknown parent")
                self._children[parent].append(key)
        # Shared children are valid. Check cycles without recursive traversal.
        incoming = {k: len(set(n.parents)) for k, n in self._nodes.items()}
        queue = list(self._children[None])
        while queue:
            for child in self._children.get(queue.pop(), ()):
                incoming[child] -= 1
                if not incoming[child]:
                    queue.append(child)
        if any(incoming.values()):
            raise ValueError("cycle in hierarchy")
        for key, obj in sorted(self._objects.items()):
            for node in dict.fromkeys(obj.nodes):
                if node not in self._nodes:
                    raise ValueError("unknown membership")
                self._members[node].append(key)
            if any(p.origin not in ("instance", "template") for p in obj.properties):
                raise ValueError("unknown property origin")
            if obj.point and (
                not obj.point.frame
                or not isfinite(obj.point.east_m)
                or not isfinite(obj.point.north_m)
            ):
                raise ValueError("invalid local position")
            for part in dict.fromkeys(obj.parts):
                if (
                    not part.artifact
                    or type(part.node) is not int
                    or not 0 <= part.node < part_counts.get(part.artifact, 0)
                ):
                    raise ValueError("unknown part")
                if part not in self._parts:
                    payload = json.dumps([vars(scope), "part", part.artifact], sort_keys=True)
                    self._parts[part] = Part(sha256(payload.encode()).hexdigest(), part.node)
                self._picks[self._parts[part]].append(key)
        for link in relations or ():
            if link.source not in self._objects or link.target not in self._objects:
                raise ValueError("unknown relationship endpoint")
            for key in dict.fromkeys((link.source, link.target)):
                self._links[key].append(link)
        self._all = sorted(self._objects)
        self._authorize()

    def _authorize(self):
        if self._can_read(self._scope) is not True:
            self._cursors.clear()
            raise PermissionError("read denied or result no longer current")

    def _page(self, query, records, render, limit, cursor):
        if type(limit) is not int or not 1 <= limit <= 100:
            raise ValueError("invalid page size")
        start = 0
        if cursor is not None:
            entry = self._cursors.get(cursor)
            if not entry or entry[0] != query:
                raise ValueError("invalid cursor")
            start = entry[1]
        rows = tuple(render(x) for x in records[start : start + limit])
        self._authorize()
        token = None
        if start + len(rows) < len(records):
            token = token_urlsafe(24)
            self._cursors[token] = query, start + len(rows)
            if len(self._cursors) > 128:
                self._cursors.popitem(last=False)
        return Page(rows, token)

    def _node(self, key):
        return {"ref": self._refs["node", key], "name": self._nodes[key].name}

    def _object(self, key):
        obj = self._objects[key]
        return {"ref": self._refs["object", key], "name": obj.name, "kind": obj.kind}

    def children(self, parent=None, *, limit=50, cursor=None):
        self._authorize()
        key = None if parent is None else self._keys["node", parent]
        return self._page(
            ("children", parent), self._children.get(key, ()), self._node, limit, cursor
        )

    def objects(self, node=None, *, kind=None, limit=50, cursor=None):
        self._authorize()
        keys = self._all if node is None else self._members.get(self._keys["node", node], ())
        if kind is not None:
            keys = [k for k in keys if self._objects[k].kind == kind]
        return self._page(("objects", node, kind), keys, self._object, limit, cursor)

    def detail(self, ref):
        self._authorize()
        obj = self._objects[self._keys["object", ref]]
        result = dict(
            self._object(obj.key),
            nodes=tuple(self._node(k) for k in dict.fromkeys(obj.nodes)),
            parts=tuple(self._parts[p] for p in dict.fromkeys(obj.parts)),
            local_point=obj.point,
        )
        self._authorize()
        return result

    def properties(self, ref, *, limit=50, cursor=None):
        self._authorize()
        obj = self._objects[self._keys["object", ref]]
        return self._page(("properties", ref), obj.properties, lambda p: p, limit, cursor)

    def relations(self, ref, *, limit=50, cursor=None):
        self._authorize()
        key = self._keys["object", ref]
        if not self._has_relations:
            raise NotImplementedError("relation reading unavailable")
        links = self._links.get(key, ())

        def render(link):
            return Relation(
                self._refs["object", link.source],
                link.kind,
                self._refs["object", link.target],
                link.evidence,
            )

        return self._page(("relations", ref), links, render, limit, cursor)

    def pick(self, part, *, limit=50, cursor=None):
        self._authorize()
        if type(part.node) is not int or part not in self._picks:
            raise KeyError("unknown part")
        return self._page(("pick", part), self._picks[part], self._object, limit, cursor)
