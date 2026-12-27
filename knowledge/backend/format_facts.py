"""Canonical format facts projected by Meta.

Knowledge does not identify files by suffix or maintain its own format registry.
Meta/Common owns format identity, data type and layout.  This module only
validates and carries the already-projected facts at the Knowledge boundary so
future parsers can consume the same object without reimplementing detection.
"""

from dataclasses import dataclass
from typing import Any


@dataclass(frozen=True)
class FormatFacts:
    """The format facts that a Meta item is allowed to expose to Knowledge."""

    format: str
    data_type: str
    layout: str

    def __post_init__(self) -> None:
        # Keep direct internal construction as strict as the Meta boundary.
        # ``from_meta_item`` already normalizes values, while this guard prevents
        # a caller from bypassing the canonical lowercase, non-empty contract.
        for field_name in ("format", "data_type", "layout"):
            value = getattr(self, field_name)
            if not isinstance(value, str) or not value or value != value.strip() or value != value.lower():
                raise ValueError(f"{field_name} must be a canonical non-empty string")

    @classmethod
    def from_meta_item(cls, item: dict[str, Any]) -> "FormatFacts":
        attributes = item.get("attributes") if isinstance(item, dict) else None
        facts = attributes.get("item") if isinstance(attributes, dict) else None
        if not isinstance(facts, dict):
            raise PermissionError("missing Meta format facts")
        values = {name: facts.get(name) for name in ("format", "data_type", "layout")}
        if any(not isinstance(value, str) or not value.strip() for value in values.values()):
            raise PermissionError("incomplete Meta format facts")
        return cls(*(values[name].strip().lower() for name in ("format", "data_type", "layout")))

    def require_single_document(self) -> None:
        """Require facts suitable for a single document source operation.

        The actual format name remains open.  Whether a format can be decoded is
        decided by Common's registered descriptor and DocumentTextReader, not by
        a Knowledge-side extension list.
        """

        if self.data_type != "document" or self.layout != "single":
            raise PermissionError("source is not a single document")
