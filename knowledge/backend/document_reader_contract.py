"""受保护文档正文读取结果的内部契约。

Common/Meta 负责格式识别和 ``DocumentTextReader`` 的实际调用。Knowledge
只接收这个跨进程边界的结果，随后再执行自己的摘要、截断和引用定位校验。
本模块不维护格式注册表，也不按文件名或 MIME 推断格式。
"""

from __future__ import annotations

from dataclasses import dataclass
from hashlib import sha256
from typing import Any, Mapping

from format_facts import FormatFacts


def _require_digest(value: Any, field: str) -> str:
    if (
        not isinstance(value, str)
        or len(value) != 64
        or any(character not in "0123456789abcdef" for character in value)
    ):
        raise PermissionError(f"invalid {field}")
    return value


@dataclass(frozen=True)
class ReaderPart:
    """正文片段及其由 Common reader 提供的原生定位。"""

    text: str
    location: Mapping[str, Any]

    def __post_init__(self) -> None:
        if not isinstance(self.text, str) or not self.text.strip():
            raise ValueError("reader part text is required")
        if not isinstance(self.location, Mapping) or not self.location:
            raise ValueError("reader part location is required")
        if not isinstance(self.location.get("type"), str) or not self.location["type"].strip():
            raise ValueError("reader part location type is required")


@dataclass(frozen=True)
class DocumentTextResult:
    """Common/Meta 适配器向 Knowledge 返回的完整正文结果。

    ``truncated`` 为真时禁止进入索引和引用发布。定位字段保持格式原生，
    Knowledge 只要求其带有格式类型，不复制 page、line 或 Office 结构规则。
    """

    format: str
    source_digest: str
    truncated: bool
    parts: tuple[ReaderPart, ...]

    def __post_init__(self) -> None:
        if not isinstance(self.format, str) or not self.format.strip():
            raise ValueError("reader format is required")
        _require_digest(self.source_digest, "source digest")
        if type(self.truncated) is not bool:
            raise TypeError("reader truncated must be boolean")
        if not isinstance(self.parts, tuple) or not self.parts:
            raise ValueError("reader result must contain parts")
        for part in self.parts:
            if not isinstance(part, ReaderPart):
                raise TypeError("reader result parts must be ReaderPart values")
            if part.location["type"] != self.format:
                raise ValueError("reader location format mismatch")

    @classmethod
    def from_payload(cls, payload: Mapping[str, Any]) -> "DocumentTextResult":
        """Decode the JSON shape emitted by a future Go adapter.

        Unknown keys are ignored by design so the adapter can add format-native
        metadata without changing this boundary. Required fields remain strict.
        """

        if not isinstance(payload, Mapping):
            raise TypeError("reader payload must be an object")
        raw_parts = payload.get("parts")
        if not isinstance(raw_parts, list):
            raise ValueError("reader payload parts must be a list")
        parts: list[ReaderPart] = []
        for raw in raw_parts:
            if not isinstance(raw, Mapping):
                raise ValueError("reader payload part must be an object")
            parts.append(ReaderPart(raw.get("text"), raw.get("location")))
        return cls(
            format=payload.get("format"),
            source_digest=payload.get("source_digest"),
            truncated=payload.get("truncated"),
            parts=tuple(parts),
        )

    @classmethod
    def from_common_payload(cls, payload: Mapping[str, Any]) -> "DocumentTextResult":
        """Decode the plain-text result emitted by ``common/format``.

        Common deliberately returns the complete bounded text without making
        up format-specific locations.  The sentinel location lets the result
        travel through the same typed boundary, while ``validate_for_index``
        rejects it until an upper-layer adapter supplies stable native
        positions.  This keeps a missing locator fail-closed instead of
        silently publishing an unreferencable search result.
        """

        if not isinstance(payload, Mapping):
            raise TypeError("reader payload must be an object")
        text = payload.get("text")
        if not isinstance(text, str) or not text.strip():
            raise ValueError("reader payload text is required")
        format_name = payload.get("format")
        return cls(
            format=format_name,
            source_digest=payload.get("source_digest"),
            truncated=payload.get("truncated"),
            parts=(ReaderPart(text, {"type": format_name, "_unlocated": True}),),
        )

    def validate_for_index(self, facts: FormatFacts, expected_digest: str) -> None:
        """Validate Meta facts and the source digest before indexing.

        The caller must obtain ``expected_digest`` from the same protected source
        read that was authorized for this request. A digest match does not grant
        access by itself and this method never performs an authorization check.
        """

        facts.require_single_document()
        expected = _require_digest(expected_digest, "expected source digest")
        if self.format != facts.format:
            raise PermissionError("reader format differs from Meta facts")
        if self.source_digest != expected:
            raise PermissionError("reader source changed")
        if self.truncated:
            raise PermissionError("truncated reader result cannot be indexed")
        if any(
            not any(key not in {"type", "_unlocated"} for key in part.location)
            for part in self.parts
        ):
            raise PermissionError("reader locations are required before indexing")


def digest_bytes(data: bytes) -> str:
    """Return the source digest used by the reader boundary tests and callers."""

    if not isinstance(data, bytes):
        raise TypeError("source must be bytes")
    return sha256(data).hexdigest()
