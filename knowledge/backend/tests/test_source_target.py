import unittest

from access import pdf_target, text_target
from flow import Document


PATH = "水利/库区 #1.pdf"


def item(format_name="pdf", full_name=PATH):
    return {
        "id": 7,
        "tenant_id": 1,
        "engine_id": 4,
        "item_type": "object",
        "full_name": full_name,
        "attributes": {
            "schema_version": 1,
            "item": {"format": format_name, "layout": "single", "data_type": "document"},
        },
    }


class TestSourceTarget(unittest.TestCase):
    def test_text_target_uses_meta_format_facts_not_file_suffix_or_mime(self):
        doc = Document(1, 5, 4, 7)
        target = text_target(doc, item("text", "docs/readme.bin"))
        self.assertEqual(target["format"], "text")
        self.assertEqual(target["storage_ref"], "docs/readme.bin")
        self.assertIn("docs/readme.bin", target["locator"])

        markdown = text_target(doc, item("markdown", "docs/README"))
        self.assertEqual(markdown["format"], "markdown")

        # A conflicting storage MIME is deliberately ignored. Meta's canonical
        # item fact remains the only format authority at this boundary.
        mime_conflict = item("text", "docs/readme.pdf")
        mime_conflict["attributes"]["storage"] = {"content_type": "application/pdf"}
        self.assertEqual(text_target(doc, mime_conflict)["format"], "text")

    def test_text_target_rejects_pdf_and_non_document_meta_facts(self):
        doc = Document(1, 5, 4, 7)
        candidates = (
            item("pdf"),
            item("text")
            | {"attributes": {"item": {"format": "text", "layout": "single", "data_type": "table"}}},
        )
        for candidate in candidates:
            with self.subTest(candidate=candidate), self.assertRaises(PermissionError):
                text_target(doc, candidate)

    def test_pdf_target_keeps_existing_shape(self):
        target = pdf_target(Document(1, 5, 4, 7), item())
        self.assertEqual(set(target), {"locator", "storage_ref"})


if __name__ == "__main__":
    unittest.main()
