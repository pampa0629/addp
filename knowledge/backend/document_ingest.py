"""受 Meta canonical 事实约束的文本入库适配边界。

该模块只把 Common/Meta 已确认的单文档事实传给现有纯函数文本解析器。
它不按后缀、MIME 或内容签名识别格式，也不改变公开 PDF 关联接口。
``text`` 是 Common/Meta 的 canonical format 名称，现有内部解析器暂以
``txt`` 表示同一批文本来源。转换只发生在这个边界，输出定位统一回到
canonical format，便于后续 DocumentTextResult 或 Go reader 直接消费。
"""

from __future__ import annotations

from typing import Any

from format_facts import FormatFacts
from text_parser import parse_text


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
