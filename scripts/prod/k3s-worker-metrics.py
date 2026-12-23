"""Read fixed PostgreSQL queue counters through Kubernetes' request-header proxy."""
import datetime
import http.server
import json
import os
import re
from pathlib import Path
import ssl
import subprocess
import urllib.parse

GROUP = "external.metrics.k8s.io/v1beta1"
METRIC = "addp_worker_pending"
BASE = "/apis/" + GROUP
CONTROLLER = "system:serviceaccount:kube-system:horizontal-pod-autoscaler"


VIEWS = {
    "meta-worker": "meta_pending",
    "quality-worker": "quality_pending",
    "security-worker": "security_pending",
    "transfer-bounded-worker": "transfer_bounded_pending",
}


def validated_routes(routes):
    # Only exact names from the mounted deployment map can select a libpq service.
    def valid(name):
        return isinstance(name, str) and re.fullmatch(r"[a-z0-9][a-z0-9-]{0,61}[a-z0-9]|[a-z0-9]", name)

    if not isinstance(routes, dict) or not routes:
        raise ValueError("Expected namespace routes")
    services = set()
    for namespace, workers in routes.items():
        if not valid(namespace) or not isinstance(workers, dict) or not workers:
            raise ValueError("Invalid namespace route")
        for worker, service in workers.items():
            if worker not in VIEWS or not valid(service) or service in services:
                raise ValueError("Expected one distinct database service per queue")
            services.add(service)
    return routes


def counter(worker, service):
    value = subprocess.check_output(
        ["psql", "-XAtw", "-v", "ON_ERROR_STOP=1", "-c",
         f"SELECT addp_worker_pending FROM worker_metrics.{VIEWS[worker]}"],
        env={**os.environ, "PGSERVICE": service, "PGCONNECT_TIMEOUT": "2",
             "PGOPTIONS": "-c default_transaction_read_only=on -c statement_timeout=1500"},
        text=True, timeout=4, stderr=subprocess.DEVNULL,
    ).strip()
    if not value.isascii() or not value.isdecimal():
        raise ValueError("Missing or invalid queue gauge")
    return value


def response(path, users, routes):
    resource, _, params = path.partition("?")
    if resource == BASE:
        return 200, {"apiVersion": "v1", "kind": "APIResourceList", "groupVersion": GROUP,
                     "resources": [{"name": METRIC, "singularName": "", "namespaced": True,
                                    "kind": "ExternalMetricValueList", "verbs": ["list"]}]}
    if users != [CONTROLLER]:
        return 403, {}
    query = urllib.parse.parse_qs(params, keep_blank_values=True)
    selector = query.get("labelSelector")
    for namespace, workers in routes.items():
        if resource != f"{BASE}/namespaces/{namespace}/{METRIC}":
            continue
        for worker, service in workers.items():
            if selector != ["worker=" + worker]:
                continue
            stamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
            try:
                value = counter(worker, service)
            except (OSError, ValueError, subprocess.SubprocessError):
                return 503, {}
            return 200, {"apiVersion": GROUP, "kind": "ExternalMetricValueList",
                         "items": [{"metricName": METRIC, "metricLabels": {"worker": worker},
                                    "timestamp": stamp, "value": value}]}
    return 404, {}


class Server(http.server.ThreadingHTTPServer):
    # Do the client certificate handshake off the accept loop.
    def get_request(self):
        sock, addr = super().get_request()
        sock.settimeout(5)
        return self.context.wrap_socket(sock, server_side=True, do_handshake_on_connect=False), addr


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        names = [v for group in self.connection.getpeercert()["subject"]
                 for k, v in group if k == "commonName"]
        if names != [self.server.proxy_name]:
            status, body = 403, {}
        else:
            status, body = response(self.path, self.headers.get_all("X-Remote-User"), self.server.routes)
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_request(self, code="-", size="-"):
        if code != 200:
            print("external metric request", code, flush=True)


if __name__ == "__main__":
    root = Path("/etc/backlog")
    context = ssl.create_default_context(ssl.Purpose.CLIENT_AUTH, cafile=str(root / "proxy-ca.crt"))
    context.load_cert_chain(root / "tls.crt", root / "tls.key")
    context.verify_mode = ssl.CERT_REQUIRED
    with Server(("", 8443), Handler) as server:
        server.routes = validated_routes(json.loads((root / "routes.json").read_text()))
        server.proxy_name = (root / "proxy-name").read_text().strip()
        if not server.proxy_name:
            raise ValueError("Expected the aggregation proxy certificate name")
        server.context = context
        server.serve_forever()
