"""合成验证 Meta 文档事实到文本解析边界的字节和定位契约。

这些测试只使用内存中的 UTF-8 内容。它们验证 Knowledge 复用现有解析器时
不会把 BOM、换行编码或 Markdown 清理后的行号变成第二套格式事实。
"""

import hashlib
import unittest

from document_ingest import parse_document_text
from format_facts import FormatFacts


class TestDocumentIngestBoundaries(unittest.TestCase):
    @staticmethod
    def facts(format_name="text"):
        return FormatFacts(format_name, "document", "single")

    def test_utf8_bom_and_crlf_are_normalized_without_changing_source_digest(self):
        data = "\ufeff第一行\r\n第二行\r\n\r\n第三段\r\n".encode()
        digest = hashlib.sha256(data).hexdigest()

        parts = parse_document_text(data, digest, self.facts())

        self.assertEqual([part["text"] for part in parts], ["第一行\n第二行", "第三段"])
        self.assertEqual(
            [(part["location"]["line_start"], part["location"]["line_end"]) for part in parts],
            [(1, 2), (4, 4)],
        )
        for part in parts:
            self.assertEqual(part["location"]["type"], "text")
            self.assertEqual(part["location"]["source_digest"], digest)
            self.assertEqual(part["location"]["source_hash"], digest)
        self.assertNotIn("\ufeff", "\n".join(part["text"] for part in parts))

    def test_markdown_sanitization_keeps_original_line_location(self):
        data = "# 标题\r\n\r\n<script>危险脚本</script>\r\n正文\r\n".encode()
        digest = hashlib.sha256(data).hexdigest()

        parts = parse_document_text(data, digest, self.facts("markdown"))

        self.assertEqual([part["text"] for part in parts], ["# 标题", "正文"])
        self.assertEqual(parts[1]["location"]["line_start"], 4)
        self.assertEqual(parts[1]["location"]["line_end"], 4)
        self.assertNotIn("危险脚本", "\n".join(part["text"] for part in parts))
        self.assertTrue(all(part["location"]["type"] == "markdown" for part in parts))

    def test_oversized_text_is_rejected_before_parts_are_created(self):
        data = b"x" * (8 * 1024 * 1024 + 1)
        with self.assertRaises(ValueError):
            parse_document_text(data, hashlib.sha256(data).hexdigest(), self.facts())


if __name__ == "__main__":
    unittest.main()
