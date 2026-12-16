"""Single Gunicorn worker owns the execution registry and GDAL initialization."""
import os
import threading

from gunicorn.app.base import BaseApplication


class RuntimeApplication(BaseApplication):
    def load_config(self):
        self.port = int(os.getenv("PORT", "8106"))
        host = os.getenv("WORKFLOW_BIND_HOST", "127.0.0.1")
        if not 1 <= self.port <= 65535 or host not in ("127.0.0.1", "0.0.0.0"):
            raise ValueError("listener must be reachable on IPv4 loopback with a fixed TCP port")
        for name, value in {
            "bind": f"{host}:{self.port}", "workers": 1, "threads": 4,
            "worker_class": "gthread", "timeout": 300, "preload_app": False,
            "post_worker_init": self.start_registration, "worker_exit": self.close_host,
        }.items():
            self.cfg.set(name, value)

    def load(self):
        from api_server import create_app
        from runtime_host import Host

        self.host = Host(self.port)
        return create_app(self.host.authorize, self.host.require_develop)

    def start_registration(self, worker):
        threading.Thread(target=self.host.register, daemon=True,
                         name="ai-workflow-registration").start()

    def close_host(self, server, worker):
        if hasattr(self, "host"):
            self.host.close()


if __name__ == "__main__":
    if len(os.getenv("AI_WORKFLOW_SERVICE_CLIENT_SECRET", "").strip()) < 32:
        raise SystemExit("AI Workflow is disabled: configure its service identity")
    RuntimeApplication().run()
