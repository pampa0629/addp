"""Host independently deployed single-table readers on the GeoPython instance."""
import json
import os
from pathlib import Path
from urllib.parse import quote, urlsplit

from flask import Response, request
import httpx

from runtime_table_formats import MAX_INPUT_BYTES, SUPPORTED_RUNTIME_TABLE_FORMATS, handle as handle_runtime_table


class FormatPluginHost:
    def __init__(self, app):
        self.engine_id = None
        self.plugins = {}
        path = os.getenv("GEOPYTHON_FORMAT_PLUGINS_FILE")
        if path:
            for item in json.loads(Path(path).read_text(encoding="utf-8")):
                plugin = item["plugin_id"]
                runtime_table_format = item.get("runtime_table_format", "")
                endpoint = urlsplit(item.get("endpoint", ""))
                if runtime_table_format:
                    if (runtime_table_format not in SUPPORTED_RUNTIME_TABLE_FORMATS
                            or item.get("protocol") != "addp.format.table/v1"
                            or item.get("format", runtime_table_format) != runtime_table_format
                            or "endpoint" in item):
                        raise ValueError("invalid runtime table format deployment")
                elif (not item.get("endpoint") or endpoint.scheme not in {"http", "https"}
                      or not endpoint.hostname or endpoint.username or endpoint.password
                      or endpoint.query or endpoint.fragment):
                    raise ValueError("invalid format plugin deployment")
                if plugin in self.plugins:
                    raise ValueError("invalid format plugin deployment")
                deployment = dict(item)
                if runtime_table_format:
                    deployment["_runtime_table_format"] = runtime_table_format
                self.plugins[plugin] = deployment
        else:
            # The first-party LAS reader lives in this GeoPython process.  It
            # is opt-in because the manifest digest must match the approved
            # System release.  A deployment can still use the JSON file above
            # for independently hosted readers.
            digest = os.getenv("GEOPYTHON_WELL_LOG_LAS_MANIFEST_DIGEST", "").strip()
            if digest:
                port = os.getenv("PORT", "8099")
                default_endpoint = f"http://127.0.0.1:{port}/api/local-format-readers/well_log_las"
                endpoint = os.getenv("GEOPYTHON_WELL_LOG_LAS_ENDPOINT", "").strip() or default_endpoint
                parsed = urlsplit(endpoint)
                if (parsed.scheme not in {"http", "https"} or not parsed.hostname
                        or parsed.username or parsed.password or parsed.query or parsed.fragment):
                    raise ValueError("invalid well-log LAS reader endpoint")
                self.plugins["geology.well-log-las"] = {
                    "plugin_id": "geology.well-log-las",
                    "version": "1.0.0",
                    "manifest_digest": digest,
                    "protocol": "addp.format.table/v1",
                    "endpoint": endpoint,
                    "_in_process": endpoint == default_endpoint,
                }
        app.add_url_rule("/api/formats/<format_id>/<digest>/<operation>", "external_format",
                         self.dispatch, methods=["POST"])

    def declarations(self):
        keys = ("plugin_id", "version", "manifest_digest", "protocol")
        return [{key: plugin[key] for key in keys} for plugin in self.plugins.values()]

    def dispatch(self, format_id, digest, operation):
        if operation not in {"probe", "inspect", "read"} or not self.plugins or not self.engine_id:
            return Response(status=404)
        authorization = request.headers.get("Authorization", "")
        if not authorization.startswith("Bearer "):
            return Response(status=401)
        if request.mimetype != "application/octet-stream":
            return Response(status=415)
        system = os.getenv("SYSTEM_URL", "http://localhost:8180").rstrip("/")
        # System authenticates this tenant-scoped service credential and resolves
        # its current release. No source content has been consumed at this point.
        try:
            binding = httpx.get(f"{system}/api/v1/system/runtime/format-bindings/{quote(format_id, safe='')}",
                                headers={"Authorization": authorization}, timeout=10, trust_env=False)
            if binding.status_code != 200:
                status = binding.status_code
                return Response(status=status if status in {401, 403, 404} else 503)
            selected = binding.json()
            descriptor = selected["manifest"]["descriptor"]
            deployment = self.plugins.get(descriptor["id"])
            if (deployment is None or selected["engine_id"] != self.engine_id or descriptor["format"] != format_id
                    or digest != selected["manifest_digest"] or digest != deployment["manifest_digest"]
                    or descriptor["version"] != deployment["version"]
                    or selected["manifest"]["protocol"] != deployment["protocol"]):
                return Response(status=409)
        except (httpx.HTTPError, KeyError, TypeError, ValueError):
            return Response(status=503)

        if deployment.get("_in_process"):
            from well_log_las import handle
            return handle(operation)

        if runtime_table_format := deployment.get("_runtime_table_format"):
            if operation != "probe" and request.content_length is not None and request.content_length > MAX_INPUT_BYTES:
                return Response(status=400)
            body = request.stream.read(8193 if operation == "probe" else MAX_INPUT_BYTES + 1)
            if operation == "probe" and len(body) > 8192:
                return Response(status=400)
            return handle_runtime_table(runtime_table_format, operation, body,
                                        {key: value for key, value in request.args.items()})

        if operation == "probe":
            body = request.stream.read(8193)
            if len(body) > 8192:
                return Response(status=400)
        else:
            body = iter(lambda: request.stream.read(65536), b"")
        client = httpx.Client(timeout=120, trust_env=False, follow_redirects=False)
        try:
            headers = {"Content-Type": "application/octet-stream"}
            if request.content_length is not None:
                headers["Content-Length"] = str(request.content_length)
            # The reader receives bytes and window parameters only.
            upstream = client.send(client.build_request(
                "POST", deployment["endpoint"].rstrip("/") + "/" + operation,
                params=list(request.args.items(multi=True)), headers=headers, content=body), stream=True)
        except (httpx.HTTPError, OSError):
            client.close()
            return Response(status=502)
        if upstream.status_code != 200:
            status = 400 if upstream.status_code == 400 else 502
            upstream.close()
            client.close()
            return Response(status=status)
        result = Response(upstream.iter_bytes(), content_type=upstream.headers.get("Content-Type"))
        result.call_on_close(upstream.close)
        result.call_on_close(client.close)
        return result
