import unittest

from format_facts import FormatFacts


class TestFormatFacts(unittest.TestCase):
    def item(self, **facts):
        return {"attributes": {"item": facts}}

    def test_consumes_meta_projected_facts_without_extension_detection(self):
        facts = FormatFacts.from_meta_item(
            self.item(format="docx", data_type="document", layout="single")
        )
        self.assertEqual((facts.format, facts.data_type, facts.layout), ("docx", "document", "single"))
        facts.require_single_document()

    def test_normalizes_only_projected_values(self):
        facts = FormatFacts.from_meta_item(
            self.item(format=" Markdown ", data_type=" DOCUMENT ", layout=" SINGLE ")
        )
        self.assertEqual(facts.format, "markdown")
        self.assertEqual(facts.data_type, "document")
        self.assertEqual(facts.layout, "single")

    def test_direct_construction_rejects_noncanonical_values(self):
        for values in (("", "document", "single"), (" markdown", "document", "single"), ("Markdown", "document", "single"), ("markdown", "Document", "single")):
            with self.subTest(values=values), self.assertRaises(ValueError):
                FormatFacts(*values)

    def test_rejects_missing_or_non_document_facts(self):
        with self.assertRaises(PermissionError):
            FormatFacts.from_meta_item({"attributes": {"item": {"format": "pdf"}}})
        for facts in (
            {"format": "csv", "data_type": "table", "layout": "single"},
            {"format": "pdf", "data_type": "document", "layout": "multi"},
        ):
            with self.subTest(facts=facts), self.assertRaises(PermissionError):
                FormatFacts.from_meta_item(self.item(**facts)).require_single_document()
