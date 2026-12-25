"""Internal document identity shared by parsers and future ingestion workers.

This module deliberately has no database or HTTP dependency.  The current public
Knowledge API still exposes PDF generations.  These value objects let new
format-specific parsers describe the same document/attachment/version lifecycle
without changing that API before the source and permission contracts are ready.
"""

from dataclasses import dataclass
from typing import Literal


SourceFormat = Literal["pdf", "txt", "markdown"]
ParserStatus = Literal["pending", "processing", "ready", "failed"]

_FORMATS = frozenset(("pdf", "txt", "markdown"))
_STATUSES = frozenset(("pending", "processing", "ready", "failed"))


@dataclass(frozen=True)
class DocumentVersion:
    """A parsed source version, independent of where its bytes are stored."""

    document_id: str
    attachment_id: str
    version: int
    source_format: SourceFormat
    parser_status: ParserStatus
    source_digest: str

    def __post_init__(self) -> None:
        if not self.document_id or not self.attachment_id:
            raise ValueError("document and attachment identifiers are required")
        if type(self.version) is not int or self.version < 1:
            raise ValueError("version must be a positive integer")
        if self.source_format not in _FORMATS:
            raise ValueError("unsupported source format")
        if self.parser_status not in _STATUSES:
            raise ValueError("unsupported parser status")
        if (
            len(self.source_digest) != 64
            or any(character not in "0123456789abcdef" for character in self.source_digest)
        ):
            raise ValueError("source digest must be a lowercase SHA-256 hex digest")


@dataclass(frozen=True)
class ParsedPart:
    """A parser result that can be converted to the existing index part shape."""

    text: str
    source_format: SourceFormat
    source_digest: str
    line_start: int
    line_end: int

    def __post_init__(self) -> None:
        if not self.text.strip():
            raise ValueError("parsed part cannot be empty")
        if self.source_format not in _FORMATS:
            raise ValueError("unsupported source format")
        if type(self.line_start) is not int or type(self.line_end) is not int:
            raise ValueError("line range must use integers")
        if self.line_start < 1 or self.line_end < self.line_start:
            raise ValueError("invalid line range")
        if (
            len(self.source_digest) != 64
            or any(character not in "0123456789abcdef" for character in self.source_digest)
        ):
            raise ValueError("source digest must be a lowercase SHA-256 hex digest")

    def as_index_part(self) -> dict:
        """Return the current Meilisearch/flow parts representation.

        ``source_hash`` remains for the existing PDF flow.  ``source_digest`` is
        included for new format consumers so the migration can happen at one
        boundary instead of making parsers know two different identities.
        """

        return {
            "text": self.text,
            "location": {
                "type": self.source_format,
                "source_hash": self.source_digest,
                "source_digest": self.source_digest,
                "line_start": self.line_start,
                "line_end": self.line_end,
            },
        }
