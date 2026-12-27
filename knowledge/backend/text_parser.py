"""Safe, dependency-free TXT and Markdown parser for the first multi-format step.

The parser only prepares text for indexing.  It never renders HTML, follows
links, reads files, or changes source authorization.  A later preview endpoint
must apply its own HTML sanitizer and current source permission check.
"""

from hashlib import sha256
import re
from typing import Literal

from document_model import ParsedPart


MAX_SOURCE_BYTES = 8 * 1024 * 1024
MAX_PART_CHARACTERS = 4000
TextFormat = Literal["txt", "markdown"]

_CONTROL_CHARACTERS = re.compile(r"[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]")
_HTML_COMMENT = re.compile(r"<!--.*?-->", re.DOTALL)
_UNSAFE_HTML = re.compile(r"<(?:script|style)\b[^>]*>.*?</(?:script|style)\s*>", re.IGNORECASE | re.DOTALL)
_HTML_TAG = re.compile(r"</?[A-Za-z][^>\n]*>")
_UNSAFE_LINK = re.compile(
    r"(\]\(\s*)(?:"
    r"j\s*a\s*v\s*a\s*s\s*c\s*r\s*i\s*p\s*t"
    r"|v\s*b\s*s\s*c\s*r\s*i\s*p\s*t"
    r"|d\s*a\s*t\s*a"
    r")\s*:[^)]*(\))",
    re.IGNORECASE | re.DOTALL,
)


def _decode(data: bytes) -> str:
    if not isinstance(data, bytes):
        raise TypeError("source must be bytes")
    if not data:
        raise ValueError("empty document")
    if len(data) > MAX_SOURCE_BYTES:
        raise ValueError("document exceeds maximum size")
    try:
        # UTF-8 BOM is a transport marker, not document content.
        text = data.decode("utf-8-sig")
    except UnicodeDecodeError as exc:
        raise ValueError("document must be valid UTF-8") from exc
    if not text.strip():
        raise ValueError("empty document")
    if _CONTROL_CHARACTERS.search(text):
        raise ValueError("document contains unsupported control characters")
    return text.replace("\r\n", "\n").replace("\r", "\n")


def _safe_markdown(text: str) -> str:
    """Remove executable/raw HTML and neutralize dangerous Markdown links.

    The result remains Markdown-like source for indexing and line references.
    It is intentionally not an HTML rendering result.  The eventual preview
    path must use a dedicated sanitizer with an allow-list.
    """

    # Keep every source newline while removing unsafe content.  ParsedPart
    # line ranges refer to the original UTF-8 source, so dropping a multiline
    # script/style block must not move later citations to an earlier line.
    def preserve_lines(match):
        return "\n" * match.group(0).count("\n")

    text = _HTML_COMMENT.sub(preserve_lines, text)
    text = _UNSAFE_HTML.sub(preserve_lines, text)

    def neutralize_link(match):
        return match.group(1) + ("\n" * match.group(0).count("\n")) + match.group(2)

    text = _UNSAFE_LINK.sub(neutralize_link, text)
    return _HTML_TAG.sub("", text)


def parse_text(data: bytes, expected_digest: str, source_format: TextFormat) -> list[dict]:
    """Parse UTF-8 TXT or Markdown into existing index parts.

    Every part carries the SHA-256 digest and an inclusive source line range.
    Parts are split at blank lines or the character limit, retaining enough
    location data for future text citations without inventing PDF coordinates.
    """

    if source_format not in ("txt", "markdown"):
        raise ValueError("text parser only supports txt and markdown")
    digest = sha256(data).hexdigest()
    if digest != expected_digest:
        raise PermissionError("source changed")
    text = _decode(data)
    if source_format == "markdown":
        text = _safe_markdown(text)
    lines = text.split("\n")
    parts: list[dict] = []
    pending: list[str] = []
    start = 0

    def flush(end: int) -> None:
        nonlocal pending, start
        if not pending:
            return
        value = "\n".join(pending).strip()
        if value:
            parts.append(
                ParsedPart(
                    value,
                    source_format,
                    digest,
                    start,
                    end,
                ).as_index_part()
            )
        pending = []
        start = 0

    for number, line in enumerate(lines, 1):
        if not line.strip():
            flush(number - 1)
            continue
        if not pending:
            start = number
        candidate = "\n".join((*pending, line))
        if pending and len(candidate) > MAX_PART_CHARACTERS:
            flush(number - 1)
            start = number
            candidate = line
        pending.append(line)
    flush(len(lines))
    if not parts:
        raise ValueError("empty document")
    return parts
