"""Synthetic regression cases. No server, real data, parser or network required."""

from dataclasses import replace
import unittest

from reader import Instance, LocalPoint, Node, Part, Property, Reader, Relation, Scope


SCOPE = Scope("tenant", "viewer", "source", "v1", "preview-1")
NODES = (Node("a", "A"), Node("b", "B"), Node("shared", "shared", ("a", "b")))
OBJECTS = (
    Instance(
        "a",
        "same",
        "support",
        ("shared",),
        (
            Property("instance", "block-1", "H", "", "m"),
            Property("instance", "block-2", "H", "0", "m"),
            Property("template", "type-1", "H", "12", "m"),
        ),
        (Part("mesh", 0),),
        LocalPoint("local", 0, 1),
    ),
    Instance("b", "same", "support", ("shared",), parts=(Part("mesh", 0),)),
    Instance("c", "wire", "wire"),
)
EDGES = (Relation("c", "start", "a", "endpoint"), Relation("c", "end", "a", "endpoint"))


def example(scope=SCOPE, allow=lambda s: True, nodes=NODES, objects=OBJECTS, edges=EDGES):
    return Reader(scope, allow, nodes, objects, edges, {"mesh": 1})


class Reading(unittest.TestCase):
    def test_shared_node_is_not_an_object_key(self):
        r = example()
        children = [r.children(n["ref"]).rows[0]["ref"] for n in r.children().rows]
        self.assertEqual(children[0], children[1])
        refs = [o["ref"] for o in r.objects(children[0]).rows]
        self.assertEqual(len(set(refs)), 2)
        self.assertEqual(len(r.objects().rows), 3)
        self.assertRaises(KeyError, r.detail, children[0])
        self.assertEqual(r.objects().rows, example(objects=OBJECTS[::-1]).objects().rows)

    def test_property_provenance_and_zero(self):
        r = example()
        ref = r.objects().rows[0]["ref"]
        page = r.properties(ref, limit=2)
        self.assertEqual([p.value for p in page.rows], ["", "0"])
        self.assertEqual(r.properties(ref, cursor=page.next_cursor).rows[0].origin, "template")
        self.assertEqual(r.detail(ref)["local_point"].east_m, 0)

    def test_parallel_roles_and_missing_geometry(self):
        r = example()
        ref = r.objects(kind="wire").rows[0]["ref"]
        self.assertEqual([e.kind for e in r.relations(ref).rows], ["start", "end"])
        self.assertEqual(r.detail(ref)["parts"], ())
        self.assertIsNone(r.detail(ref)["local_point"])
        self.assertEqual(r.detail(ref)["nodes"], ())

    def test_group_pick(self):
        r = example()
        part = r.detail(r.objects().rows[0]["ref"])["parts"][0]
        self.assertEqual(r.pick(part).rows, r.objects(kind="support").rows)
        self.assertRaises(KeyError, r.pick, Part("mesh", 0))
        self.assertRaises(KeyError, r.pick, Part(part.artifact, False))

    def test_stale_and_foreign_refs(self):
        r = example()
        page = r.objects(limit=1)
        ref = page.rows[0]["ref"]
        part = r.detail(ref)["parts"][0]
        for field in vars(SCOPE):
            other = example(scope=replace(SCOPE, **{field: "different"}))
            self.assertRaises(KeyError, other.detail, ref)
            self.assertRaises(KeyError, other.pick, part)
            self.assertRaises(ValueError, other.objects, cursor=page.next_cursor)

    def test_pagination(self):
        r = example()
        a = r.objects(limit=1)
        b = r.objects(cursor=a.next_cursor)
        self.assertIsNone(b.next_cursor)
        self.assertEqual(a.rows + b.rows, r.objects().rows)
        self.assertRaises(ValueError, r.objects, kind="wire", cursor=a.next_cursor)
        self.assertRaises(ValueError, r.children, cursor=a.next_cursor)
        for size in [0, 101, -1, True, 1.5]:
            self.assertRaises(ValueError, r.objects, limit=size)
        for _ in range(128):
            r.objects(limit=1)
        self.assertRaises(ValueError, r.objects, cursor=a.next_cursor)

    def test_revocation(self):
        allowed = True
        r = example(allow=lambda s: allowed and s == SCOPE)
        page = r.objects(limit=1)
        ref = page.rows[0]["ref"]
        part = r.detail(ref)["parts"][0]
        allowed = False
        for method in [r.detail, r.properties, r.relations]:
            self.assertRaises(PermissionError, method, ref)
        self.assertRaises(PermissionError, r.objects, cursor=page.next_cursor)
        self.assertRaises(PermissionError, r.children)
        self.assertRaises(PermissionError, r.pick, part)
        allowed = True
        self.assertRaises(ValueError, r.objects, cursor=page.next_cursor)

    def test_revoked_before_delivery(self):
        decisions = iter((True, True, True, False))
        r = example(allow=lambda s: next(decisions))
        self.assertRaises(PermissionError, r.objects)

    def test_unavailable_is_not_empty(self):
        r = example(edges=None)
        ref = r.objects().rows[0]["ref"]
        self.assertRaises(NotImplementedError, r.relations, ref)
        self.assertEqual(example(edges=()).relations(ref).rows, ())

    def test_invalid_graph(self):
        self.assertRaises(ValueError, example, nodes=(Node("x", "X", ("x",)),))
        self.assertRaises(ValueError, example, nodes=NODES[:2])
        self.assertRaises(ValueError, example, objects=OBJECTS + OBJECTS)
        self.assertRaises(ValueError, example, edges=(Relation("a", "r", "missing", ""),))
        self.assertRaises(ValueError, example, nodes=(Node("x", "X", ("missing",)),))
        self.assertRaises(
            ValueError,
            example,
            objects=(replace(OBJECTS[0], point=LocalPoint("local", float("nan"), 0)), *OBJECTS[1:]),
        )
        self.assertRaises(
            ValueError,
            example,
            objects=(replace(OBJECTS[0], parts=(Part("mesh", 1),)), *OBJECTS[1:]),
        )


if __name__ == "__main__":
    unittest.main(verbosity=2)
