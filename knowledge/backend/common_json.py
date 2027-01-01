"""Match Go encoding/json for Knowledge's string/integer/boolean digest inputs."""

from hashlib import sha256
import json


def common_json_digest(payload: dict, *, sort_keys: bool) -> str:
    # Common encodes struct fields in declaration order, map keys in sorted order.
    canonical = json.dumps(payload, sort_keys=sort_keys, ensure_ascii=False, separators=(",", ":"))
    for char in "<>&\u2028\u2029":
        canonical = canonical.replace(char, f"\\u{ord(char):04x}")
    return sha256(canonical.encode()).hexdigest()
