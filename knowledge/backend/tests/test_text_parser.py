import hashlib
import unittest

from document_model import DocumentVersion, ParsedPart
from text_parser import MAX_PART_CHARACTERS, parse_text


class TestDocumentModel(unittest.TestCase):
    def test_document_version_binds_source_identity(self):
        digest = "a" * 64
        value = DocumentVersion("doc-1", "attachment-1", 2, "markdown", "ready", digest)
        self.assertEqual(value.source_digest, digest)

        with self.assertRaises(ValueError):
            DocumentVersion("doc-1", "attachment-1", 0, "markdown", "ready", digest)
        with self.assertRaises(ValueError):
            DocumentVersion("doc-1", "attachment-1", 1, "html", "ready", digest)
        with self.assertRaises(ValueError):
            DocumentVersion("doc-1", "attachment-1", 1, "markdown", "ready", "A" * 64)

    def test_parsed_part_keeps_legacy_hash_and_new_digest(self):
        digest = "b" * 64
        part = ParsedPart("hello", "txt", digest, 3, 3).as_index_part()
        self.assertEqual(part["location"]["source_hash"], digest)
        self.assertEqual(part["location"]["source_digest"], digest)
        self.assertEqual(part["location"]["line_start"], 3)


class TestTextParser(unittest.TestCase):
    def parse(self, text, source_format="txt"):
        data = text.encode()
        return parse_text(data, hashlib.sha256(data).hexdigest(), source_format)

    def test_txt_preserves_nonempty_line_ranges(self):
        parts = self.parse("第一段\n第二行\n\n第三段\n")
        self.assertEqual([p["text"] for p in parts], ["第一段\n第二行", "第三段"])
        self.assertEqual(parts[0]["location"]["line_start"], 1)
        self.assertEqual(parts[0]["location"]["line_end"], 2)
        self.assertEqual(parts[1]["location"]["line_start"], 4)

    def test_utf8_bom_and_crlf_keep_source_line_ranges(self):
        data = "\ufeff第一行\r\n第二行\r\n\r\n第三段\r\n".encode()
        parts = parse_text(data, hashlib.sha256(data).hexdigest(), "txt")
        self.assertEqual([part["text"] for part in parts], ["第一行\n第二行", "第三段"])
        self.assertEqual((parts[0]["location"]["line_start"], parts[0]["location"]["line_end"]), (1, 2))
        self.assertEqual((parts[1]["location"]["line_start"], parts[1]["location"]["line_end"]), (4, 4))

    def test_markdown_removes_script_html_and_unsafe_links(self):
        parts = self.parse(
            "# 标题\n\n<script>alert(1)</script>正文 <b>内容</b>\n\n[危险](javascript:alert(1))\n",
            "markdown",
        )
        value = "\n".join(part["text"] for part in parts)
        self.assertNotIn("script", value.lower())
        self.assertNotIn("alert", value.lower())
        self.assertNotIn("<b>", value.lower())
        self.assertIn("正文 内容", value)
        self.assertIn("[危险]()", value)

    def test_markdown_cleaning_preserves_original_line_ranges(self):
        data = "# 标题\n\n<script>\nalert(1)\n</script>\n\n安全内容\n".encode()
        parts = parse_text(data, hashlib.sha256(data).hexdigest(), "markdown")
        self.assertEqual([part["text"] for part in parts], ["# 标题", "安全内容"])
        self.assertEqual(parts[1]["location"]["line_start"], 7)
        self.assertEqual(parts[1]["location"]["line_end"], 7)

    def test_markdown_cleaning_to_empty_is_rejected(self):
        data = b"<!-- removed -->\n<script>alert(1)</script>"
        with self.assertRaises(ValueError):
            parse_text(data, hashlib.sha256(data).hexdigest(), "markdown")

    def test_digest_mismatch_is_rejected_before_decode(self):
        with self.assertRaises(PermissionError):
            parse_text(b"valid", "0" * 64, "txt")

    def test_invalid_utf8_and_control_character_are_rejected(self):
        for data in (b"\xff", b"ok\x00bad"):
            with self.subTest(data=data), self.assertRaises(ValueError):
                parse_text(data, hashlib.sha256(data).hexdigest(), "txt")

    def test_empty_document_and_unsupported_format_are_rejected(self):
        for data in (b"", b" \n\t"):
            with self.subTest(data=data), self.assertRaises(ValueError):
                parse_text(data, hashlib.sha256(data).hexdigest(), "txt")
        data = b"text"
        with self.assertRaises(ValueError):
            parse_text(data, hashlib.sha256(data).hexdigest(), "html")

    def test_long_text_is_split_without_losing_line_ranges(self):
        text = ("x" * (MAX_PART_CHARACTERS - 10) + "\n" + "y" * 30)
        parts = self.parse(text)
        self.assertEqual(len(parts), 2)
        self.assertEqual(parts[0]["location"]["line_start"], 1)
        self.assertEqual(parts[0]["location"]["line_end"], 1)
        self.assertEqual(parts[1]["location"]["line_start"], 2)


if __name__ == "__main__":
    unittest.main()
