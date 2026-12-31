import unittest

from search_revision import search_revision


class TestSearchRevision(unittest.TestCase):
    def test_revision_is_stable_for_row_order(self):
        rows = [
            ("b", "b" * 64, "markdown"),
            ("a", "a" * 64, "pdf"),
        ]
        self.assertEqual(search_revision(rows, sort="relevance,id"), search_revision(reversed(rows), sort="relevance,id"))

    def test_revision_changes_when_generation_facts_or_sort_changes(self):
        rows = [("a", "a" * 64, "pdf")]
        original = search_revision(rows, sort="relevance,id")
        self.assertNotEqual(original, search_revision([("b", "a" * 64, "pdf")], sort="relevance,id"))
        self.assertNotEqual(original, search_revision([("a", "b" * 64, "pdf")], sort="relevance,id"))
        self.assertNotEqual(original, search_revision(rows, sort="id"))

    def test_revision_rejects_untrusted_or_incomplete_facts(self):
        for rows in ([('a', 'short', 'pdf')], [('a', 'a' * 64, 'zip')], [('a', 'a' * 64)], [('a', 'a' * 64, 'pdf', 'extra')]):
            with self.subTest(rows=rows), self.assertRaises(ValueError):
                search_revision(rows, sort="relevance,id")
        with self.assertRaises(ValueError):
            search_revision([], sort="")
