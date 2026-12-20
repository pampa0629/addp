"""Environment boundaries for Online package installation and browser tests."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading

# Paths, network and trust configuration for npm, Chromium and OS packages.
# Never copy the parent environment or put credential values in command arguments.
RUNTIME = {
    "PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL",
    "TZ", "CI", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "DISPLAY", "WAYLAND_DISPLAY",
    "PLAYWRIGHT_BROWSERS_PATH", "NODE_EXTRA_CA_CERTS",
    "SSL_CERT_FILE", "SSL_CERT_DIR", "NO_PROXY", "no_proxy",
}
INSTALL = RUNTIME | {
    "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy",
    "DEBIAN_FRONTEND", "PLAYWRIGHT_DOWNLOAD_HOST", "PLAYWRIGHT_CHROMIUM_DOWNLOAD_HOST",
    "PLAYWRIGHT_DOWNLOAD_CONNECTION_TIMEOUT", "PLAYWRIGHT_SKIP_BROWSER_GC",
    "NPM_CONFIG_REGISTRY", "npm_config_registry", "NPM_CONFIG_CACHE", "npm_config_cache",
    "NPM_CONFIG_CAFILE", "npm_config_cafile",
}


def select(environment, keys):
    return {key: environment[key] for key in keys if key in environment}


USER_LOGIN = ("ADDP_ONLINE_TEST_USER_USERNAME", "ADDP_ONLINE_TEST_USER_PASSWORD")
USER_API = (*USER_LOGIN, "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")


def browser_env(environment, *inputs):
    """Give the test process its scenario inputs, never the preparation environment."""
    return select(environment, RUNTIME | {
        "CONSOLE_URL", "GATEWAY_URL", "ADDP_ONLINE_ARTIFACT_DIR",
        "ADDP_ONLINE_TEST_RUN_ID", "ADDP_ONLINE_TEST_TENANT_ID", *inputs,
    })


ENGINE = "business/scripts/online-engine-fixture.sh"
TRANSFER = "business/scripts/online-transfer-insert-only-fixture.sh"
WORKBENCH = "business/scripts/online-workbench-mysql-fixture.sh"
ENGINE_KEYS = {"ADDP_ONLINE_TEST_ENGINE_" + suffix for suffix in ("IMAGE", "PORT", "USER", "PASSWORD", "DATABASE")}
MYSQL_KEYS = ("PORT", "DATABASE", "USER", "PASSWORD", "ROOT_PASSWORD")
FIXTURE_KEYS = {
    ENGINE: ENGINE_KEYS,
    TRANSFER: ENGINE_KEYS | {"ADDP_ONLINE_TRANSFER_MYSQL_" + key for key in MYSQL_KEYS},
    WORKBENCH: {"ADDP_ONLINE_WORKBENCH_MYSQL_" + key for key in MYSQL_KEYS},
}
ACTIONS = {ENGINE: {"stop", "start"}, TRANSFER: {"advance", "verify"}}


def fixture_env(environment, script):
    return select(environment, RUNTIME | {"ADDP_ONLINE_HOST", "DOCKER_HOST", "DOCKER_CONTEXT",
                                          "DOCKER_CONFIG", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH"} | FIXTURE_KEYS[script])


def fixture_result(args, environment, timeout, *, cwd=None):
    """Run a validated fixture action outside Playwright. Forward only its JSON receipt."""
    env = select(environment, RUNTIME | {
        "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH",
        "GITHUB_ACTIONS", "RUNNER_OS", "ONLINE_SUITE", "ADDP_ONLINE_SECRET_DIR", "ADDP_ONLINE_ARTIFACT_DIR",
        "ADDP_ONLINE_TEST_RUN_ID", "ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED", "ADDP_ONLINE_TEST",
        "ADDP_ONLINE_HOST", "POSTGRES_DB", "ADDP_ONLINE_HIGHGO_CASE", "ADDP_SQL_POOL_LOCAL_RUN_ID",
    })
    try:
        result = subprocess.run([sys.executable, *args], cwd=cwd, env=env, capture_output=True,
                                check=True, timeout=timeout)
        receipt = json.loads(result.stdout)
        return receipt if isinstance(receipt, dict) else False
    except (OSError, subprocess.SubprocessError, ValueError):
        return False


def fixture_control(repository, environment, script):
    """Playwright can only request this case's fixed actions."""
    allowed = ACTIONS[script]
    env = fixture_env(environment, script)

    def perform(action):
        if action not in allowed:
            return False
        result = subprocess.run(["bash", script, action], cwd=repository, env=env,
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        return result.returncode == 0

    return action_channel(perform)


@contextmanager
def action_channel(perform):
    """Serve a single suite in a private directory for the lifetime of its browser."""
    class Handler(socketserver.StreamRequestHandler):
        def handle(self):
            self.connection.settimeout(5)
            line = self.rfile.readline(64)
            result = line.endswith(b"\n") and line.isascii() and perform(line[:-1].decode("ascii"))
            if isinstance(result, dict):
                self.wfile.write(json.dumps(result).encode("utf-8"))
            else:
                self.wfile.write(b"ok" if result is True else b"failed")

    with tempfile.TemporaryDirectory(prefix="addp-pw-") as directory:
        address = str(Path(directory) / "control")
        with socketserver.UnixStreamServer(address, Handler) as server:
            thread = threading.Thread(target=server.serve_forever, args=(0.05,))
            thread.start()
            try:
                yield address
            finally:
                server.shutdown()
                thread.join()


def request_action(action):
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
        client.connect(os.environ["ADDP_ONLINE_FIXTURE_CONTROL"])
        client.sendall(action.encode("ascii") + b"\n")
        with client.makefile("rb") as response:
            data = response.read()
            if data.startswith(b"{"):
                sys.stdout.buffer.write(data)
            elif data != b"ok":
                sys.exit("Online fixture action failed")


if __name__ == "__main__":
    if sys.argv[1:2] == ["npm"]:
        os.execvpe("npm", sys.argv[1:], select(os.environ, INSTALL))
    elif sys.argv[1:2] == ["bash"] and len(sys.argv) == 4 and sys.argv[2] in FIXTURE_KEYS:
        os.execvpe("bash", sys.argv[1:], fixture_env(os.environ, sys.argv[2]))
    elif sys.argv[1:2] == ["request"] and len(sys.argv) == 3:
        request_action(sys.argv[2])
    else:
        sys.exit("unsupported Online browser operation")
