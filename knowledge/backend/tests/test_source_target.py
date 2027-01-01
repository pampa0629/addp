import base64
import json
import unittest
from urllib.parse import parse_qs, urlsplit

from access import pdf_target, text_target
from flow import Document


PATH = "水利/库区 #1.pdf"


def item(format_name="pdf", full_name=PATH, item_type="object"):
    return {
        "id": 7,
        "tenant_id": 1,
        "engine_id": 4,
        "item_type": item_type,
        "full_name": full_name,
        "attributes": {
            "schema_version": 1,
            "item": {"format": format_name, "layout": "single", "data_type": "document"},
        },
    }


class TestSourceTarget(unittest.TestCase):
    def test_structured_file_keeps_ref_kind_and_single_escaped_ref_segment(self):
        doc = Document(1, 5, 4, 7)
        for kind, ref in (("branch", "release/v1"), ("tag", "release/v1"), ("commit", "a" * 40)):
            with self.subTest(kind=kind):
                encoded = ref.replace("/", "%2F")
                candidate = item("markdown", f"org/repo/{kind}:{encoded}/README.md", "file")
                candidate["name"] = "README.md"
                catalog = {"version": "catalog.path/v1", "engine_id": 4, "segments": [
                    {"term": "service", "kind": "service", "name": ""},
                    {"term": "namespace", "kind": "namespace", "name": "org"},
                    {"term": "repository", "kind": "repository", "name": "repo"},
                    {"term": "ref", "kind": kind, "name": ref},
                    {"term": "file", "kind": "file", "name": "README.md"},
                ]}
                candidate["attributes"]["storage"] = {"catalog_path": catalog, "physical_path": "private"}
                target = text_target(doc, candidate)
                self.assertEqual(target["storage_ref"], f"org/repo/{ref}/README.md")
                uri = urlsplit(target["locator"])
                self.assertEqual(uri.path, f"/4/path/org/repo/{encoded}/README.md")
                query = parse_qs(uri.query)
                self.assertEqual(query["item_id"], ["7"])
                self.assertEqual(json.loads(base64.urlsafe_b64decode(query["catalog_path"][0] + "===")), catalog)
                for invalid in (None, {}, catalog | {"engine_id": 5}, catalog | {"segments": catalog["segments"][:-1]}):
                    candidate["attributes"]["storage"]["catalog_path"] = invalid
                    with self.assertRaises(PermissionError):
                        text_target(doc, candidate)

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

    def test_file_target_keeps_meta_file_locator_for_nfs(self):
        target = pdf_target(Document(1, 5, 4, 7), item(full_name="docs/manual.pdf", item_type="file"))
        self.assertEqual(target["storage_ref"], "docs/manual.pdf")
        self.assertEqual(
            target["locator"],
            "addp://engine/4/path/docs/manual.pdf?type=file&item_id=7",
        )

    def test_file_target_accepts_a_relative_root_file(self):
        target = pdf_target(Document(1, 5, 4, 7), item(full_name="manual.pdf", item_type="file"))
        self.assertEqual(target["locator"], "addp://engine/4/path/manual.pdf?type=file&item_id=7")
        self.assertEqual(target["storage_ref"], "manual.pdf")

    def test_object_target_requires_bucket_and_object_segments(self):
        with self.assertRaises(PermissionError):
            pdf_target(Document(1, 5, 4, 7), item(full_name="manual.pdf", item_type="object"))

    def test_target_rejects_non_storage_item_types(self):
        doc = Document(1, 5, 4, 7)
        for item_type in ("table", "directory", "", None):
            with self.subTest(item_type=item_type), self.assertRaises(PermissionError):
                pdf_target(doc, item(item_type=item_type))


if __name__ == "__main__":
    unittest.main()
