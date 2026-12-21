"""Exercise the macOS recovery policy without launching or stopping a VM."""
import importlib.util
import json
import subprocess
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import patch

script = Path(__file__).resolve().parents[1] / "prod/k3s-lima-watch.py"
spec = importlib.util.spec_from_file_location("watch", script)
w = importlib.util.module_from_spec(spec)
spec.loader.exec_module(w)


class WatchTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        w.INSTANCE = w.OPS = Path(tmp.name)
        (w.INSTANCE / "ha.pid").write_text("100")
        self.now = 1760000000
        self.actions = []
        self.status = "Running"
        self.stop_ok = True
        self.response = None
        for mock in (patch.object(w, "lima", self.fake), patch.object(w.subprocess, "run"),
                     patch.object(w.time, "time", lambda: self.now)):
            mock.start()
            self.addCleanup(mock.stop)

    def fake(self, cmd, *args, **kw):
        if cmd == "list":
            if "PortForwards" in args[1]:
                return json.dumps(self.rules)
            return f"{self.status} vz {w.INSTANCE}"
        if cmd == "shell":
            if "wg show" in args[-1]:
                return self.wg
            if "restart" in args:
                self.actions.append((cmd, *args))
                return ""
            return self.response
        self.actions.append((cmd, *args))
        if cmd == "stop":
            if not self.stop_ok:
                return None
            self.status = "Stopped"
        elif cmd == "start":
            self.status = "Running"
        else:
            self.fail(cmd)
        return ""

    def tick(self, delay=60, age=1, mode="error"):
        self.now += delay
        stamp = datetime.fromtimestamp(self.now - age, timezone.utc).isoformat()
        entry = {"time": stamp, "error": 'VZErrorDomain Code=3 Invalid virtual machine state. '
                 f'The virtual machine must be “running” to connect to a port, it is currently “{mode}”.'}
        (w.INSTANCE / "ha.stderr.log").write_text("broken\n" + json.dumps(entry))
        return w.check()["phase"]

    def test_only_current_instance_and_budget(self):
        self.assertEqual([self.tick() for _ in range(3)], ["vz-error", "vz-error", "started"])
        self.assertEqual(self.tick(), "cooldown")
        self.assertEqual(self.actions, [("stop", "addp-k3s"), ("start", "--tty=false", "addp-k3s")])
        self.response = "guest-up\nok"
        self.assertEqual(self.tick(), "healthy")

    def test_healthy_or_control_plane_alone(self):
        for self.response in ("guest-up\nok", "guest-up", ""):
            for _ in range(3):
                self.tick()
        self.assertFalse(self.actions)

    def test_maintenance_or_manually_stopped(self):
        self.tick()
        self.tick()
        (w.OPS / "maintenance").touch()
        self.assertEqual(self.tick(), "maintenance")
        (w.OPS / "maintenance").unlink()
        self.status = "Stopped"
        self.assertEqual(self.tick(), "stopped")
        self.assertFalse(self.actions)

    def test_no_stale_evidence(self):
        for _ in range(3):
            self.tick(age=60)
            self.tick(mode="stopped")
        self.tick()
        self.tick()
        self.tick(delay=300)
        self.tick()
        (w.INSTANCE / "ha.pid").write_text("101")
        self.tick()
        self.tick()
        self.assertFalse(self.actions)

    def test_recheck_before_stop(self):
        self.tick()
        self.tick()
        with patch.object(w, "sample", side_effect=[("vz-error", "100"), ("healthy", "100")]):
            self.assertEqual(self.tick(), "cancelled")
        self.assertFalse(self.actions)

    def test_guest_verification_is_read_only_even_on_failure(self):
        good = "12\nyes\nactive\nactive\ncap_chown cap_setuid"
        self.response = good
        w.verify_guest(12)
        for reply in (None, good.replace("12", "8"), good.replace("yes", "no"),
                      good.replace("active", "inactive"), good + " cap_sys_time", "12\nyes"):
            with self.subTest(reply=reply), self.assertRaises(SystemExit):
                self.response = reply
                w.verify_guest(12)
        self.assertEqual(self.actions, [])

    def test_uncertain_stop(self):
        self.stop_ok = False
        self.tick()
        self.tick()
        self.assertEqual(self.tick(), "stop-unconfirmed")
        self.assertEqual(self.tick(), "cooldown")
        self.assertEqual(self.actions, [("stop", "addp-k3s")])

    def enable_forward(self):
        (w.OPS / "watch-wireguard").touch()
        self.response = "guest-up\nok"
        self.rules = [dict(proto="udp", guestPort=51871, hostPort=51871, hostIP="192.0.2.2")]
        self.wg = "51871\n0\n1760000000"
        self.lookup = subprocess.CompletedProcess([], 1, "", "")
        w.subprocess.run.return_value = self.lookup
        mock = patch.object(w.socket, "socket")
        self.bind = mock.start().return_value.__enter__.return_value.bind
        self.addCleanup(mock.stop)

    def test_forward_recovery_has_separate_budget(self):
        self.enable_forward()
        self.assertEqual(self.tick(), "forward-missing")
        self.assertEqual(self.tick(), "agent-restarted")
        self.bind.assert_called_with(("192.0.2.2", 51871))
        self.assertEqual(self.tick(), "network-cooldown")
        self.assertEqual(self.actions, [("shell", w.VM, "--", "sudo", "-n", "systemctl",
                                        "restart", "lima-guestagent.service")])
        self.lookup.returncode, self.lookup.stdout = 0, "p100\nf36\nn192.0.2.2:51871\n"
        self.assertEqual(self.tick(), "peer-stale")
        self.wg = "51871\n1759999980\n1760000000"
        self.assertEqual(self.tick(), "healthy")
        self.assertNotIn("attempt", json.loads((w.OPS / "status.json").read_text()))

    def test_no_reconnect_on_peer_outage_or_ambiguous_forward(self):
        self.enable_forward()
        self.lookup.returncode, self.lookup.stdout = 0, "p100\nf36\nn192.0.2.2:51871\n"
        self.assertEqual([self.tick(), self.tick()], ["peer-stale"] * 2)
        self.lookup.returncode, self.lookup.stdout = 1, ""
        self.wg = "51871\n1759999980\n1760000000"
        self.assertEqual(self.tick(), "network-unknown")
        self.wg = "51871\n0\n0\n1760000000"
        self.assertEqual(self.tick(), "network-unknown")
        self.wg = "51871\n0\n1760000000"
        self.lookup.stderr = "permission denied"
        self.assertEqual(self.tick(), "network-unknown")
        self.lookup.stderr = ""
        self.rules *= 2
        self.assertEqual(self.tick(), "network-unknown")
        self.bind.assert_not_called()
        self.assertFalse(self.actions)

    def test_busy_port_missing_address_and_final_recheck(self):
        self.enable_forward()
        self.bind.side_effect = [OSError("busy"), OSError("no address"), None, None, OSError("busy")]
        self.assertEqual([self.tick(), self.tick()], ["forward-unavailable"] * 2)
        self.assertEqual([self.tick(), self.tick()], ["forward-missing", "network-cancelled"])
        self.bind.side_effect = None
        self.assertEqual(self.tick(), "forward-missing")
        (w.INSTANCE / "ha.pid").write_text("101")
        self.assertEqual(self.tick(), "forward-missing")
        (w.OPS / "maintenance").touch()
        self.assertEqual(self.tick(), "maintenance")
        self.assertFalse(self.actions)


if __name__ == "__main__":
    unittest.main()
