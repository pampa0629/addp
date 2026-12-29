import hashlib
import unittest

from document_ingest import ParsedDocument, parse_document_text, parse_document_version
from document_model import ParsedPart
from format_facts import FormatFacts


def facts(format_name="text", data_type="document", layout="single"):
    return FormatFacts(format_name, data_type, layout)


class TestDocumentIngest(unittest.TestCase):
    def test_meta_text_facts_produce_canonical_line_locations(self):
        data = "第一行\n\n第二段\n".encode()
        parts = parse_document_text(data, hashlib.sha256(data).hexdigest(), facts())

        self.assertEqual([part["text"] for part in parts], ["第一行", "第二段"])
        self.assertEqual(parts[0]["location"]["type"], "text")
        self.assertEqual(parts[1]["location"]["line_start"], 3)
        self.assertEqual(parts[1]["location"]["line_end"], 3)

    def test_markdown_facts_preserve_safe_parser_output(self):
        data = "# 标题\n\n[危险](javascript:alert(1))\n".encode()
        parts = parse_document_text(data, hashlib.sha256(data).hexdigest(), facts("markdown"))

        self.assertEqual(parts[0]["location"]["type"], "markdown")
        self.assertIn("[危险]()", parts[1]["text"])

    def test_digest_is_checked_before_a_part_can_be_indexed(self):
        data = b"content"
        with self.assertRaises(PermissionError):
            parse_document_text(data, "0" * 64, facts())

    def test_non_document_and_unready_formats_fail_closed(self):
        data = b"content"
        digest = hashlib.sha256(data).hexdigest()
        for value in (facts(data_type="table"), facts(layout="multi"), facts("pdf"), facts("docx")):
            with self.subTest(value=value), self.assertRaises(PermissionError):
                parse_document_text(data, digest, value)

    def test_document_version_reuses_canonical_parts_and_binds_digest(self):
        data = "第一段\n\n第二段\n".encode()
        digest = hashlib.sha256(data).hexdigest()

        parsed = parse_document_version(
            data,
            digest,
            facts(),
            document_id="doc-1",
            attachment_id="item-7",
            version=2,
        )

        self.assertEqual(parsed.version.source_format, "txt")
        self.assertEqual(parsed.version.parser_status, "ready")
        self.assertEqual(parsed.version.version, 2)
        self.assertEqual(parsed.canonical_format, "text")
        self.assertEqual([part.text for part in parsed.parts], ["第一段", "第二段"])
        self.assertEqual(
            parsed.as_index_parts(),
            tuple(parse_document_text(data, digest, facts())),
        )

    def test_markdown_document_version_keeps_canonical_location_type(self):
        data = b"# title\n\ncontent\n"
        digest = hashlib.sha256(data).hexdigest()

        parsed = parse_document_version(
            data,
            digest,
            facts("markdown"),
            document_id="doc-2",
            attachment_id="item-8",
        )

        self.assertEqual(parsed.version.source_format, "markdown")
        self.assertEqual(
            [part["location"]["type"] for part in parsed.as_index_parts()],
            ["markdown", "markdown"],
        )

    def test_document_version_rejects_source_digest_before_building_result(self):
        with self.assertRaises(PermissionError):
            parse_document_version(
                b"content",
                "0" * 64,
                facts(),
                document_id="doc-3",
                attachment_id="item-9",
            )

    def test_parsed_document_rejects_a_part_with_a_different_source_digest(self):
        data = b"first line\n"
        digest = hashlib.sha256(data).hexdigest()
        parsed = parse_document_version(
            data,
            digest,
            facts(),
            document_id="doc-4",
            attachment_id="item-10",
        )

        with self.assertRaises(ValueError):
            ParsedDocument(
                parsed.version,
                (ParsedPart("different", "txt", "0" * 64, 1, 1),),
                "text",
            )

    def test_parsed_document_rejects_a_canonical_format_mismatch(self):
        data = b"# title\n"
        digest = hashlib.sha256(data).hexdigest()
        parsed = parse_document_version(
            data,
            digest,
            facts("markdown"),
            document_id="doc-5",
            attachment_id="item-11",
        )

        with self.assertRaises(ValueError):
            ParsedDocument(parsed.version, parsed.parts, "text")


if __name__ == "__main__":
    unittest.main()
