"""受 Meta canonical 事实约束的文本入库适配边界。

该模块只把 Common/Meta 已确认的单文档事实传给现有纯函数文本解析器。
它不按后缀、MIME 或内容签名识别格式，也不改变公开 PDF 关联接口。
``text`` 是 Common/Meta 的 canonical format 名称，现有内部解析器暂以
``txt`` 表示同一批文本来源。转换只发生在这个边界，输出定位统一回到
canonical format，便于后续 DocumentTextResult 或 Go reader 直接消费。
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any

from document_model import DocumentVersion, ParsedPart
from format_facts import FormatFacts
from text_parser import parse_text


@dataclass(frozen=True)
class ParsedDocument:
    """Typed internal result for a canonical text source.

    The public Knowledge API still exposes the PDF generation shape.  This
    value keeps the text parser, source digest and future document generation
    worker on one internal boundary without adding a route or schema.
    """

    version: DocumentVersion
    parts: tuple[ParsedPart, ...]
    canonical_format: str

    def __post_init__(self) -> None:
        if self.canonical_format not in ("text", "markdown"):
            raise ValueError("unsupported canonical text format")
        expected_format = "txt" if self.canonical_format == "text" else "markdown"
        if self.version.source_format != expected_format:
            raise ValueError("document version format does not match canonical format")
        if not self.parts:
            raise ValueError("parsed document must contain parts")
        if any(part.source_digest != self.version.source_digest for part in self.parts):
            raise ValueError("parsed part digest does not match document version")

    def as_index_parts(self) -> tuple[dict[str, Any], ...]:
        """Return the existing index shape with Meta's canonical location type."""
        index_parts = []
        for part in self.parts:
            index_part = part.as_index_part()
            index_parts.append(
                {
                    **index_part,
                    "location": {
                        **index_part["location"],
                        "type": self.canonical_format,
                    },
                }
            )
        return tuple(index_parts)


def parse_document_text(
    data: bytes,
    expected_digest: str,
    facts: FormatFacts,
) -> list[dict[str, Any]]:
    """Parse the first supported canonical text formats for an index boundary.

    ``facts`` must already come from Meta.  Authorization, source reads and
    protection checks remain the caller's responsibility.  PDF deliberately
    stays on the existing DocReader path, and other Common formats are rejected
    until their reader and citation contracts are ready.
    """

    if not isinstance(facts, FormatFacts):
        raise TypeError("Meta format facts are required")
    facts.require_single_document()
    if facts.format == "text":
        parser_format = "txt"
    elif facts.format == "markdown":
        parser_format = "markdown"
    else:
        raise PermissionError("document format has no text ingestion contract")

    parts = parse_text(data, expected_digest, parser_format)
    # The parser's internal ``txt`` spelling must not escape this boundary.
    # Keep all downstream locations aligned with Meta's canonical fact.
    return [
        {
            **part,
            "location": {**part["location"], "type": facts.format},
        }
        for part in parts
    ]


def parse_document_version(
    data: bytes,
    expected_digest: str,
    facts: FormatFacts,
    *,
    document_id: str,
    attachment_id: str,
    version: int = 1,
) -> ParsedDocument:
    """Build the internal document version and typed parts for text sources.

    Meta facts and the source digest are checked by ``parse_document_text``
    first.  The returned version is an in-memory value used by future
    generation workers.  It does not publish a generation or persist a second
    copy of the business source.
    """

    index_parts = parse_document_text(data, expected_digest, facts)
    source_format = "txt" if facts.format == "text" else "markdown"
    typed_parts = tuple(
        ParsedPart(
            part["text"],
            source_format,
            expected_digest,
            part["location"]["line_start"],
            part["location"]["line_end"],
        )
        for part in index_parts
    )
    return ParsedDocument(
        version=DocumentVersion(
            document_id,
            attachment_id,
            version,
            source_format,
            "ready",
            expected_digest,
        ),
        parts=typed_parts,
        canonical_format=facts.format,
    )
