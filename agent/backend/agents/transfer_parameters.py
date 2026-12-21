"""Exact Transfer parameter provenance, independent of model prose and approvals."""
import copy
import json
import re

from jsonschema import Draft202012Validator
from addp_common.tools import get_tool
from agents.platform_conditions import CREATE_TOOL, config_arguments_digest

BUILD_TOOL = "transfer.task.draft.build"
MAX_PARAMETER_BYTES = 128 * 1024


def _unique_object(pairs):
    value = {}
    for key, item in pairs:
        if key in value:
            raise ValueError("duplicate_json_key")
        value[key] = item
    return value


def explicit_user_arguments(text: str) -> dict | None:
    """Accept exactly one complete JSON request supplied by the user.

    Decode complete objects in order, never pull a nested config out of another
    object or infer missing properties. Markdown and a short prose prefix work.
    """
    if not isinstance(text, str) or len(text.encode()) > MAX_PARAMETER_BYTES:
        return None
    decoder = json.JSONDecoder(object_pairs_hook=_unique_object)
    validator = Draft202012Validator(get_tool(CREATE_TOOL).input_schema)
    arguments, cursor = None, 0
    while match := re.search(r"[\[\{]", text[cursor:]):
        start = cursor + match.start()
        try:
            value, end = decoder.raw_decode(text, start)
        except ValueError:
            # A broken outer object must never expose a valid inner object.
            return None
        if arguments is not None or list(validator.iter_errors(value)):
            return None
        arguments, cursor = value, end
    return arguments


def validate_parameter_reference(reference):
    if reference is None:
        return
    if (not isinstance(reference, dict) or set(reference) != {"kind", "id", "digest"}
            or reference["kind"] not in {"build", "user"}
            or not isinstance(reference["id"], str) or not re.fullmatch(r"[^\x00-\x1f]{1,140}", reference["id"])
            or not isinstance(reference["digest"], str) or not re.fullmatch(r"[0-9a-f]{64}", reference["digest"])):
        raise ValueError("transfer_parameter_source_invalid")


def parameter_reference(kind: str, identity: str, arguments: dict) -> dict:
    reference = {"kind": kind, "id": identity, "digest": config_arguments_digest(arguments)}
    validate_parameter_reference(reference)
    return reference


def validate_parameter_arguments(reference: dict, arguments: dict) -> None:
    validate_parameter_reference(reference)
    if (not isinstance(arguments, dict)
            or list(Draft202012Validator(get_tool(CREATE_TOOL).input_schema).iter_errors(arguments))
            or reference is None or reference["digest"] != config_arguments_digest(arguments)
            or len(json.dumps(arguments, ensure_ascii=False).encode()) > MAX_PARAMETER_BYTES):
        raise ValueError("transfer_parameter_source_invalid")


def build_parameter_evidence(arguments: dict, call_id: str) -> tuple[dict, dict]:
    reference = parameter_reference("build", call_id, arguments)
    validate_parameter_arguments(reference, arguments)
    return reference, {"reference": reference, "arguments": copy.deepcopy(arguments)}


def canonicalize_build_field_paths(arguments: dict, source_fact: dict | None) -> dict:
    """Resolve only unambiguous single-name paths from this source's formal facts."""
    if not isinstance(source_fact, dict) or source_fact.get("fact_tool") != "resource.facts.get":
        return arguments
    fields = source_fact.get("fields")
    if not isinstance(fields, list) or not isinstance(arguments.get("fields"), list):
        return arguments
    observed = {}
    for field in fields:
        name = field.get("name") if isinstance(field, dict) else None
        if not isinstance(name, str) or "." not in name:
            continue
        path = field.get("path")
        if (name in observed or not isinstance(path, list) or len(path) < 2
                or not all(isinstance(part, str) and part and "." not in part for part in path)
                or ".".join(path) != name):
            observed[name] = None
        else:
            observed[name] = path
    if not observed:
        return arguments

    normalized = copy.deepcopy(arguments)
    choices = list(normalized["fields"])
    grain = normalized.get("row_grain")
    if isinstance(grain, dict) and grain.get("mode") == "array_element":
        choices.append(grain)
    for choice in choices:
        path = choice.get("path") if isinstance(choice, dict) else None
        if isinstance(path, list) and len(path) == 1 and isinstance(path[0], str):
            canonical = observed.get(path[0])
            if canonical:
                choice["path"] = list(canonical)
    return normalized
