from __future__ import annotations

import mimetypes
import os
import posixpath
import shutil
import tempfile
import uuid
from collections.abc import Mapping
from pathlib import Path
from typing import Any


SCHEMA_VERSION = "addp.workflow.access-plan/v1"
USER_WRITE_MODE_CREATE = "create"
USER_WRITE_MODE_OVERWRITE = "overwrite"


def workflow_subprocess_environment(environment: Mapping[str, str] | None = None) -> dict[str, str]:
    """Keep the Runtime's OAuth client credentials out of compute processes."""
    source = os.environ if environment is None else environment
    return {key: value for key, value in source.items()
            if not key.upper().endswith("_SERVICE_CLIENT_SECRET")}


class WorkflowAccessError(ValueError):
    pass


class WorkflowTargetExistsError(WorkflowAccessError):
    """A create publication was rejected because its target already exists."""


class WorkflowSourceChangedError(WorkflowAccessError):
    """A registered source component is no longer available."""


def require_access_plan(params: dict[str, Any]) -> dict[str, Any]:
    plan = params.get("access_plan")
    if not isinstance(plan, dict):
        raise WorkflowAccessError("access_plan is required")
    if plan.get("schema_version") != SCHEMA_VERSION:
        raise WorkflowAccessError(f"access_plan.schema_version must be {SCHEMA_VERSION}")
    source = _required_object(plan, "source")
    target = _required_object(plan, "target")
    _validate_resource(source, "source")
    _validate_resource(target, "target")
    if target.get("write_mode") not in {"create", "replace"}:
        raise WorkflowAccessError("access_plan.target.write_mode must be create or replace")
    _validate_requested_write_mode(target)
    if not _text(target.get("name")):
        raise WorkflowAccessError("access_plan.target.name is required")
    return plan


def require_source_plan(params: dict[str, Any]) -> dict[str, Any]:
    plan = params.get("access_plan")
    if not isinstance(plan, dict):
        raise WorkflowAccessError("access_plan is required")
    if plan.get("schema_version") != SCHEMA_VERSION:
        raise WorkflowAccessError(f"access_plan.schema_version must be {SCHEMA_VERSION}")
    source = _required_object(plan, "source")
    _validate_resource(source, "source")
    if "target" in plan:
        raise WorkflowAccessError("source-only access plan must not contain target")
    return plan


def require_target_plan(params: dict[str, Any]) -> dict[str, Any]:
    plan = params.get("access_plan")
    if not isinstance(plan, dict):
        raise WorkflowAccessError("access_plan is required")
    if plan.get("schema_version") != SCHEMA_VERSION:
        raise WorkflowAccessError(f"access_plan.schema_version must be {SCHEMA_VERSION}")
    target = _required_object(plan, "target")
    _validate_resource(target, "target")
    if target.get("write_mode") not in {"create", "replace"}:
        raise WorkflowAccessError("access_plan.target.write_mode must be create or replace")
    _validate_requested_write_mode(target)
    if not _text(target.get("name")):
        raise WorkflowAccessError("access_plan.target.name is required")
    if "source" in plan:
        raise WorkflowAccessError("target-only access plan must not contain source")
    return plan


def source_format(plan: dict[str, Any]) -> str:
    return _text(_required_object(plan, "source").get("format")).lower()


def target_name(plan: dict[str, Any]) -> str:
    return _text(_required_object(plan, "target").get("name"))


def requested_write_mode(plan: dict[str, Any]) -> str:
    """Return the frozen user intent, deriving it for legacy plans."""
    target = _required_object(plan, "target")
    requested = _text(target.get("requested_write_mode"))
    if requested:
        return requested
    return USER_WRITE_MODE_OVERWRITE if target.get("write_mode") == "replace" else USER_WRITE_MODE_CREATE


def _validate_requested_write_mode(target: dict[str, Any]) -> None:
    requested = _text(target.get("requested_write_mode"))
    if not requested:
        return
    physical = target.get("write_mode")
    if requested == USER_WRITE_MODE_CREATE and physical != "create":
        raise WorkflowAccessError("requested_write_mode create requires write_mode create")
    if requested == USER_WRITE_MODE_OVERWRITE and physical != "replace":
        raise WorkflowAccessError("requested_write_mode overwrite requires write_mode replace")
    if requested not in {USER_WRITE_MODE_CREATE, USER_WRITE_MODE_OVERWRITE}:
        raise WorkflowAccessError("requested_write_mode must be create or overwrite")


def stage_source_file(plan: dict[str, Any], work_dir: Path, *, max_bytes: int | None = None) -> Path:
    if max_bytes is not None and (isinstance(max_bytes, bool) or not isinstance(max_bytes, int) or max_bytes <= 0):
        raise WorkflowAccessError("max_bytes must be a positive integer")
    source = _required_object(plan, "source")
    _validate_resource(source, "source")
    if source.get("format") == "envi":
        return _stage_related_source(plan, work_dir, max_bytes=max_bytes)
    if source.get("format") == "tiff":
        return _stage_tiff_source(source, work_dir, max_bytes=max_bytes)
    return _stage_single_source_file(plan, work_dir, max_bytes=max_bytes)


def _stage_tiff_source(source: dict[str, Any], work_dir: Path, *, max_bytes: int | None) -> Path:
    # GDAL may probe siblings. Only registered files enter this owned directory.
    destination = work_dir / "source"
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    primary = None
    try:
        for item in [source["access"], *(member["access"] for member in source.get("related_files", []))]:
            single = {"source": {"kind": "file", "format": "tiff", "access": item}}
            key = "path" if item["method"] == "mounted_path" else "object"
            target = destination / Path(item[key]).name
            if item["method"] == "mounted_path" and not Path(item[key]).is_file():
                raise WorkflowSourceChangedError("source composition changed: registered TIFF component missing; refresh metadata")
            try:
                staged = _stage_single_source_file(single, work_dir, max_bytes=max_bytes)
                if staged != target:
                    shutil.copyfile(staged, target)
            except (WorkflowAccessError, FileNotFoundError) as exc:
                if isinstance(exc, FileNotFoundError) or getattr(exc.__context__, "code", None) == "NoSuchKey":
                    raise WorkflowSourceChangedError("source composition changed: registered TIFF component missing; refresh metadata") from exc
                raise
            if primary is None:
                primary = target
        return primary
    except BaseException:
        shutil.rmtree(destination)
        raise


def _stage_single_source_file(plan: dict[str, Any], work_dir: Path, *, max_bytes: int | None) -> Path:
    source = _required_object(plan, "source")
    if source.get("kind") != "file":
        raise WorkflowAccessError("access_plan.source.kind must be file")
    access = _required_object(source, "access")
    if access.get("method") == "mounted_path":
        path = Path(_source_storage_name(access, "path"))
        if not path.is_file():
            raise WorkflowAccessError(f"source file not found: {path}")
        if max_bytes is None:
            return path
        destination = work_dir / "source" / path.name
        destination.parent.mkdir(parents=True, exist_ok=True)
        if path.stat().st_size > max_bytes:
            raise WorkflowAccessError("source file exceeds byte budget")
        with path.open("rb") as stream:
            _copy_source_with_budget(stream, destination, max_bytes)
        return destination
    client = _object_store_client(access)
    bucket = _required_text(access, "bucket")
    object_name = _source_storage_name(access, "object")
    entrypoint = source.get("entrypoint")
    if entrypoint is None or entrypoint == "":
        entrypoint = Path(object_name).name
    elif not isinstance(entrypoint, str):
        raise WorkflowAccessError("source.entrypoint must be a string")
    path = work_dir / "source" / Path(entrypoint).name
    path.parent.mkdir(parents=True, exist_ok=True)
    try:
        if max_bytes is None:
            client.fget_object(bucket, object_name, str(path))
        else:
            if client.stat_object(bucket, object_name).size > max_bytes:
                raise WorkflowAccessError("source object exceeds byte budget")
            response = client.get_object(bucket, object_name)
            try:
                _copy_source_with_budget(response, path, max_bytes)
            finally:
                response.close()
                response.release_conn()
    except Exception as exc:
        raise WorkflowAccessError(f"download source object failed: {bucket}/{object_name}: {exc}") from exc
    return path


def _stage_related_source(plan: dict[str, Any], work_dir: Path, *, max_bytes: int | None) -> Path:
    source = plan["source"]
    destination = work_dir / "source"
    # Ownership is acquired atomically. Never reclaim an existing directory.
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    try:
        accesses = [source["related_files"][0]["access"], source["access"]]
        result = None
        for index, item in enumerate(accesses):
            if item["method"] == "mounted_path" and Path(item["path"]).is_symlink():
                raise WorkflowAccessError("ENVI source symbolic links are not supported")
            budget = (1 << 20) if index == 0 else min(max_bytes or (512 << 20), 512 << 20)
            single = {"source": {"kind": "file", "format": "envi", "access": item}}
            result = _stage_single_source_file(single, work_dir, max_bytes=budget)
        return result
    except BaseException:
        shutil.rmtree(destination)
        raise


def _copy_source_with_budget(stream, destination: Path, max_bytes: int) -> None:
    total = 0
    created = False
    try:
        with destination.open("xb") as output:
            created = True
            while True:
                chunk = stream.read(min(1024 * 1024, max_bytes - total + 1))
                if not chunk:
                    break
                total += len(chunk)
                if total > max_bytes:
                    raise WorkflowAccessError("source file exceeds byte budget")
                output.write(chunk)
    except Exception:
        if created:
            destination.unlink(missing_ok=True)
        raise


def stage_source_directory(plan: dict[str, Any], work_dir: Path) -> Path:
    source = _required_object(plan, "source")
    if source.get("kind") != "directory":
        raise WorkflowAccessError("access_plan.source.kind must be directory")
    access = _required_object(source, "access")
    if access.get("method") == "mounted_path":
        path = Path(_required_text(access, "path"))
        if not path.is_dir():
            raise WorkflowAccessError(f"source directory not found: {path}")
        return path

    client = _object_store_client(access)
    bucket = _required_text(access, "bucket")
    prefix = _source_storage_name(access, "prefix")
    root = work_dir / "source"
    root.mkdir(parents=True, exist_ok=True)
    objects = [item for item in client.list_objects(bucket, prefix=prefix + "/", recursive=True) if not getattr(item, "is_dir", False)]
    if not objects:
        raise WorkflowAccessError(f"source prefix is empty: {bucket}/{prefix}")
    prefix_with_slash = prefix + "/"
    members = []
    for item in objects:
        object_name = getattr(item, "object_name", None)
        if not isinstance(object_name, str) or not object_name.startswith(prefix_with_slash):
            raise WorkflowAccessError("source directory returned an object outside its prefix")
        relative = object_name[len(prefix_with_slash):]
        if Path(relative).drive or "\\" in relative or "\x00" in relative or any(part in {"", ".", ".."} for part in relative.split("/")):
            raise WorkflowAccessError("source directory returned an unsafe relative member")
        members.append((object_name, relative))
    for object_name, relative in members:
        target = root / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        client.fget_object(bucket, object_name, str(target))
    return root


def publish_target_file(path: Path, plan: dict[str, Any]) -> dict[str, Any]:
    if not path.is_file():
        raise WorkflowAccessError(f"output file not found: {path}")
    target = _required_object(plan, "target")
    if target.get("kind") != "file":
        raise WorkflowAccessError("access_plan.target.kind must be file")
    access = _required_object(target, "access")
    write_mode = _required_text(target, "write_mode")
    content_type = _text(target.get("content_type")) or _content_type(path.name)
    if access.get("method") == "mounted_path":
        destination = Path(_required_text(access, "path"))
        _publish_local_file(path, destination, write_mode)
        return {
            "method": "mounted_path",
            "path": str(destination),
            "locator": str(destination),
            "uploaded_files": 1,
            "uploaded_bytes": destination.stat().st_size,
            "content_type": content_type,
        }

    client = _object_store_client(access)
    bucket = _required_text(access, "bucket")
    object_name = _required_text(access, "object").strip("/")
    _ensure_bucket(client, bucket)
    if write_mode == "create" and _object_exists(client, bucket, object_name):
        raise WorkflowTargetExistsError(f"target object already exists: {bucket}/{object_name}")
    client.fput_object(bucket, object_name, str(path), content_type=content_type)
    return {
        "method": "object_store",
        "bucket": bucket,
        "object_name": object_name,
        "object_uri": f"s3://{bucket}/{object_name}",
        "uploaded_files": 1,
        "uploaded_bytes": path.stat().st_size,
        "content_type": content_type,
    }


def target_child_file_plan(plan: dict[str, Any], name: str) -> dict[str, Any]:
    """Constrain a generated file to one direct child of an authorized target scope."""
    target = require_target_plan({'access_plan': plan})['target']
    if target['kind'] != 'directory':
        raise WorkflowAccessError('child files require a directory target')
    if not isinstance(name, str) or not name or name in {'.', '..'} or '/' in name or '\\' in name or '\x00' in name:
        raise WorkflowAccessError('child file name must be one path segment')
    access = dict(target['access'])
    if access['method'] == 'mounted_path':
        access['path'] = str(Path(access['path']) / name)
    else:
        access['object'] = access.pop('prefix').strip('/') + '/' + name
    return {'schema_version': plan['schema_version'], 'target': {
        **target, 'kind': 'file', 'name': name, 'access': access}}


def require_empty_target_directory(plan: dict[str, Any]) -> None:
    """Read-only preflight for a create batch; individual writes still enforce create."""
    target = require_target_plan({'access_plan': plan})['target']
    if target['kind'] != 'directory':
        raise WorkflowAccessError('batch files require a directory target')
    access = target['access']
    if access['method'] == 'mounted_path':
        root = Path(access['path'])
        if root.exists() and (not root.is_dir() or next(root.iterdir(), None) is not None):
            raise WorkflowAccessError('target batch directory is not empty')
    else:
        client = _object_store_client(access)
        prefix = access['prefix'].strip('/')
        if next(iter(client.list_objects(access['bucket'], prefix=prefix + '/', recursive=True)), None) is not None:
            raise WorkflowAccessError('target batch prefix is not empty')


def publish_target_directory(root: Path, plan: dict[str, Any], *, completion_marker: str) -> dict[str, Any]:
    if not root.is_dir():
        raise WorkflowAccessError(f"output directory not found: {root}")
    marker = root / completion_marker
    if not marker.is_file():
        raise WorkflowAccessError(f"output completion marker not found: {marker}")
    target = _required_object(plan, "target")
    if target.get("kind") != "directory":
        raise WorkflowAccessError("access_plan.target.kind must be directory")
    access = _required_object(target, "access")
    write_mode = _required_text(target, "write_mode")
    if access.get("method") == "mounted_path":
        destination = Path(_required_text(access, "path"))
        _publish_local_directory(root, destination, write_mode)
        return {
            "method": "mounted_path",
            "path": str(destination),
            "locator": str(destination),
            "uploaded_files": sum(1 for item in destination.rglob("*") if item.is_file()),
            "uploaded_bytes": sum(item.stat().st_size for item in destination.rglob("*") if item.is_file()),
            "completion_marker": completion_marker,
        }

    client = _object_store_client(access)
    bucket = _required_text(access, "bucket")
    prefix = _required_text(access, "prefix").strip("/")
    _ensure_bucket(client, bucket)
    existing = {
        _text(getattr(item, "object_name", ""))
        for item in client.list_objects(bucket, prefix=prefix + "/", recursive=True)
        if not getattr(item, "is_dir", False)
    }
    existing.discard("")
    if write_mode == "create" and existing:
        raise WorkflowTargetExistsError(f"target prefix already exists: {bucket}/{prefix}")
    marker_object = f"{prefix}/{completion_marker}"
    if write_mode == "replace" and marker_object in existing:
        client.remove_object(bucket, marker_object)

    files = sorted(item for item in root.rglob("*") if item.is_file())
    ordered = [item for item in files if item != marker] + [marker]
    written: set[str] = set()
    uploaded_bytes = 0
    for item in ordered:
        relative = item.relative_to(root).as_posix()
        object_name = f"{prefix}/{relative}"
        client.fput_object(bucket, object_name, str(item), content_type=_content_type(object_name))
        written.add(object_name)
        uploaded_bytes += item.stat().st_size
    if write_mode == "replace":
        for stale in sorted(existing - written - {marker_object}):
            client.remove_object(bucket, stale)
    return {
        "method": "object_store",
        "bucket": bucket,
        "prefix": prefix,
        "target_root_uri": f"s3://{bucket}/{prefix}",
        "uploaded_files": len(written),
        "uploaded_bytes": uploaded_bytes,
        "completion_marker": completion_marker,
    }


def _validate_resource(resource: dict[str, Any], label: str) -> None:
    _validate_single_resource(resource, label)
    if label == "source":
        _validate_related_source(resource)
    elif "related_files" in resource:
        raise WorkflowAccessError("related files are not supported for a target")


def _validate_single_resource(resource: dict[str, Any], label: str) -> None:
    if resource.get("kind") not in {"file", "directory"}:
        raise WorkflowAccessError(f"access_plan.{label}.kind must be file or directory")
    if not _text(resource.get("format")):
        raise WorkflowAccessError(f"access_plan.{label}.format is required")
    access = _required_object(resource, "access")
    method = access.get("method")
    if method == "mounted_path":
        _required_text(access, "path")
        return
    if method != "object_store":
        raise WorkflowAccessError(f"access_plan.{label}.access.method must be mounted_path or object_store")
    for key in ("endpoint", "access_key", "secret_key", "bucket"):
        _required_text(access, key)
    _required_text(access, "object" if resource.get("kind") == "file" else "prefix")


def _validate_related_source(source: dict[str, Any]) -> None:
    if source.get("format") == "tiff":
        files = source.get("related_files", [])
        if source.get("kind") != "file" or source.get("entrypoint", "") != "" or not isinstance(files, list):
            raise WorkflowAccessError("TIFF requires a file source without an entrypoint override")
        key = "path" if source["access"]["method"] == "mounted_path" else "object"
        seen = {source["access"][key]}
        for member in files:
            if (not isinstance(member, dict) or set(member) != {"role", "access"}
                    or member.get("role") not in {"world_file", "crs", "header", "auxiliary_metadata", "overview", "mask"}):
                raise WorkflowAccessError("unsupported TIFF component role")
            related = _required_object(member, "access")
            _validate_sibling_access(source["access"], related)
            name = related[key]
            if name in seen:
                raise WorkflowAccessError("TIFF components must have distinct exact paths")
            seen.add(name)
        return
    if source.get("format") != "envi":
        if "related_files" in source:
            raise WorkflowAccessError("related files are not admitted for this source format")
        return
    files = source.get("related_files")
    if source.get("kind") != "file" or source.get("entrypoint", "") != "" or not isinstance(files, list) or len(files) != 1:
        raise WorkflowAccessError("ENVI requires a file source and one exact header")
    member = files[0]
    if not isinstance(member, dict) or set(member) != {"role", "access"} or member.get("role") != "header":
        raise WorkflowAccessError("ENVI requires one exact header")
    header = _required_object(member, "access")
    names = _validate_sibling_access(source["access"], header)
    if posixpath.splitext(names[0])[1].casefold() == ".hdr" or posixpath.splitext(names[1])[1].casefold() != ".hdr":
        raise WorkflowAccessError("ENVI companion must be an exact header beside the primary on the same connection")


def _validate_sibling_access(main: dict[str, Any], related: dict[str, Any]) -> list[str]:
    _validate_single_resource({"kind": "file", "format": "tiff", "access": related}, "related file")
    method = main.get("method")
    key = "path" if method == "mounted_path" else "object"
    names = [_source_storage_name(item, key) for item in (main, related)]
    for name in names:
        if (len(name) > 4096 or "\\" in name or ":" in name or any(ord(c) < 32 or 127 <= ord(c) <= 159 for c in name)
                or name == ".." or name.startswith("../") or posixpath.normpath(name) != name
                or (method == "mounted_path") != posixpath.isabs(name)):
            raise WorkflowAccessError("related paths must be exact storage names")
        try:
            name.encode("utf-8", errors="strict")
        except UnicodeError as exc:
            raise WorkflowAccessError("related paths must be valid UTF-8") from exc
    main_connection = {k: v for k, v in main.items() if k != key}
    related_connection = {k: v for k, v in related.items() if k != key}
    if (main_connection != related_connection or main.get("prefix") or posixpath.dirname(names[0]) != posixpath.dirname(names[1])
            or posixpath.basename(names[0]).casefold() == posixpath.basename(names[1]).casefold()):
        raise WorkflowAccessError("related file must be beside its primary on the same connection")
    return names


def _publish_local_file(source: Path, destination: Path, write_mode: str) -> None:
    if write_mode == "create" and destination.exists():
        raise WorkflowTargetExistsError(f"target file already exists: {destination}")
    destination.parent.mkdir(parents=True, exist_ok=True)
    temporary = destination.parent / f".{destination.name}.addp-{uuid.uuid4().hex}.tmp"
    try:
        shutil.copy2(source, temporary)
        if write_mode == "create":
            # The existence check above is only a fast path. A concurrent writer
            # may have committed while the staged file was being copied.
            try:
                os.link(temporary, destination)
            except FileExistsError:
                raise WorkflowTargetExistsError("target file already exists") from None
        else:
            os.replace(temporary, destination)
    finally:
        temporary.unlink(missing_ok=True)


def _publish_local_directory(source: Path, destination: Path, write_mode: str) -> None:
    if write_mode == "create" and destination.exists():
        raise WorkflowTargetExistsError(f"target directory already exists: {destination}")
    destination.parent.mkdir(parents=True, exist_ok=True)
    temporary = destination.parent / f".{destination.name}.addp-{uuid.uuid4().hex}.tmp"
    backup = destination.parent / f".{destination.name}.addp-{uuid.uuid4().hex}.bak"
    shutil.copytree(source, temporary)
    try:
        if destination.exists():
            os.replace(destination, backup)
        os.replace(temporary, destination)
        if backup.exists():
            shutil.rmtree(backup)
    except Exception:
        if backup.exists() and not destination.exists():
            os.replace(backup, destination)
        raise
    finally:
        shutil.rmtree(temporary, ignore_errors=True)


def _object_store_client(access: dict[str, Any]):
    from minio import Minio

    endpoint = _required_text(access, "endpoint")
    if endpoint.startswith("http://"):
        endpoint = endpoint[len("http://"):]
    elif endpoint.startswith("https://"):
        endpoint = endpoint[len("https://"):]
    return Minio(
        endpoint.strip("/"),
        access_key=_required_text(access, "access_key"),
        secret_key=_required_text(access, "secret_key"),
        secure=bool(access.get("use_ssl")),
    )


def _ensure_bucket(client, bucket: str) -> None:
    if not client.bucket_exists(bucket):
        client.make_bucket(bucket)


def _object_exists(client, bucket: str, object_name: str) -> bool:
    try:
        client.stat_object(bucket, object_name)
        return True
    except Exception as exc:
        code = _text(getattr(exc, "code", ""))
        if code in {"NoSuchKey", "NoSuchObject", "NoSuchBucket", "XMinioInvalidObjectName"}:
            return False
        status = getattr(exc, "status", None)
        if status == 404:
            return False
        raise


def _required_object(parent: dict[str, Any], key: str) -> dict[str, Any]:
    value = parent.get(key)
    if not isinstance(value, dict):
        raise WorkflowAccessError(f"{key} must be an object")
    return value


def _required_text(parent: dict[str, Any], key: str) -> str:
    value = _text(parent.get(key))
    if not value:
        raise WorkflowAccessError(f"{key} is required")
    return value


def _source_storage_name(parent: dict[str, Any], key: str) -> str:
    value = parent.get(key)
    if not isinstance(value, str) or not value:
        raise WorkflowAccessError(f"source {key} is required")
    return value


def _text(value: Any) -> str:
    return value.strip() if isinstance(value, str) else ""


def _content_type(name: str) -> str:
    return mimetypes.guess_type(name)[0] or "application/octet-stream"
