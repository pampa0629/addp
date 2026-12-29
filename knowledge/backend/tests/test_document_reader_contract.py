import unittest

from document_reader_contract import DocumentTextResult, ReaderPart, digest_bytes
from format_facts import FormatFacts


def facts(format_name="markdown", data_type="document", layout="single"):
    return FormatFacts(format_name, data_type, layout)


class TestDocumentReaderContract(unittest.TestCase):
    def result(self, *, format_name="markdown", digest=None, truncated=False):
        digest = digest or digest_bytes(b"# title\n")
        return DocumentTextResult(
            format_name,
            digest,
            truncated,
            (ReaderPart("# title", {"type": format_name, "line_start": 1, "line_end": 1}),),
        )

    def test_meta_facts_and_digest_are_required_before_indexing(self):
        result = self.result()
        result.validate_for_index(facts(), digest_bytes(b"# title\n"))

        with self.assertRaises(PermissionError):
            result.validate_for_index(facts("text"), digest_bytes(b"# title\n"))
        with self.assertRaises(PermissionError):
            result.validate_for_index(facts(), digest_bytes(b"changed"))

    def test_truncated_result_is_fail_closed(self):
        with self.assertRaises(PermissionError):
            self.result(truncated=True).validate_for_index(facts(), digest_bytes(b"# title\n"))

    def test_non_document_or_non_single_meta_item_is_rejected(self):
        result = self.result()
        with self.assertRaises(PermissionError):
            result.validate_for_index(facts(data_type="table"), result.source_digest)
        with self.assertRaises(PermissionError):
            result.validate_for_index(facts(layout="multi"), result.source_digest)

    def test_payload_decoding_keeps_format_native_location(self):
        result = DocumentTextResult.from_payload(
            {
                "format": "text",
                "source_digest": "a" * 64,
                "truncated": False,
                "parts": [
                    {
                        "text": "line",
                        "location": {"type": "text", "line_start": 4, "line_end": 4},
                        "native": {"paragraph": 2},
                    }
                ],
                "reader_version": "common-test",
            }
        )
        self.assertEqual(result.parts[0].location["line_start"], 4)
        self.assertNotIn("native", result.parts[0].location)

    def test_common_plain_text_payload_requires_an_upper_layer_location_adapter(self):
        result = DocumentTextResult.from_common_payload(
            {
                "format": "markdown",
                "source_digest": "a" * 64,
                "text": "# title",
                "truncated": False,
            }
        )
        with self.assertRaises(PermissionError):
            result.validate_for_index(facts(), "a" * 64)

    def test_common_plain_text_payload_still_checks_digest_and_truncation(self):
        result = DocumentTextResult.from_common_payload(
            {
                "format": "markdown",
                "source_digest": "a" * 64,
                "text": "# title",
                "truncated": True,
            }
        )
        with self.assertRaises(PermissionError):
            result.validate_for_index(facts(), "a" * 64)

    def test_mismatched_part_location_is_rejected(self):
        with self.assertRaises(ValueError):
            DocumentTextResult(
                "markdown",
                "a" * 64,
                False,
                (ReaderPart("line", {"type": "text", "line_start": 1, "line_end": 1}),),
            )


if __name__ == "__main__":
    unittest.main()
