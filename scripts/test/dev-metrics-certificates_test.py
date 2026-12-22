import importlib
import plistlib
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch

certs = importlib.import_module("scripts.dev.metrics-certificates")


class MetricsCertificatesTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.authorities = self.root / "authorities"
        self.authorities.mkdir(mode=0o700)
        self.ca = self.authorities / "source.crt"
        self.ca_key = self.ca.with_suffix(".key")
        self.folder = self.root / "process-meta"
        self.folder.mkdir(mode=0o700)
        self.leaf = self.folder / "server.crt"
        self.key = self.leaf.with_suffix(".key")
        certs.openssl("req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
                      "-nodes", "-keyout", self.ca_key, "-out", self.ca, "-days", 15,
                      "-subj", "/CN=test-source", "-addext", "basicConstraints=critical,CA:TRUE",
                      "-addext", "keyUsage=critical,keyCertSign,cRLSign",
                      "-addext", "subjectKeyIdentifier=hash")
        (self.folder / "ca.crt").write_bytes(self.ca.read_bytes())
        self.issue()

    def issue(self, profile=certs.PROFILE, days=1):
        csr = certs.openssl("req", "-new", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
                            "-nodes", "-keyout", self.key, "-subj", "/CN=test-meta")
        ext = self.root / "profile"
        ext.write_text(profile)
        certs.openssl("x509", "-req", "-CA", self.ca, "-CAkey", self.ca_key, "-set_serial", 2,
                      "-days", days, "-extfile", ext, "-out", self.leaf, data=csr)

    def test_check_and_renew_preserve_identity_permissions_and_issuer_limit(self):
        self.leaf.chmod(0o600)
        old = self.leaf.read_bytes()
        key = self.key.read_bytes()
        warnings, updates = certs.inspect(self.root, False)
        self.assertTrue(any(w.startswith("expiring process-meta/server.crt ") for w in warnings))
        self.assertEqual(updates, [])
        self.assertEqual(old, self.leaf.read_bytes())
        warnings, updates = certs.inspect(self.root, True)
        self.assertEqual(updates, ["process-meta/server.crt"], warnings)
        self.assertNotEqual(old, self.leaf.read_bytes())
        self.assertEqual(key, self.key.read_bytes())
        self.assertEqual(self.leaf.stat().st_mode & 0o777, 0o600)
        end = certs.dates(self.leaf.read_text())[1]
        self.assertLessEqual(end, certs.dates(self.ca.read_text())[1])
        self.assertGreater(end, time.time() + certs.RENEW)
        certs.openssl("verify", "-CAfile", self.ca, "-purpose", "sslserver",
                      "-verify_hostname", "host.docker.internal", self.leaf)
        self.assertEqual(certs.inspect(self.root, True)[1], [])

    def test_wrong_profile_key_or_link_cannot_be_renewed(self):
        for bad in ("purpose", "name", "key", "symlink", "permissions"):
            with self.subTest(bad=bad):
                profile = certs.PROFILE
                if bad == "purpose":
                    profile = profile.replace("serverAuth", "clientAuth")
                if bad == "name":
                    profile = profile.replace("host.docker.internal", "other")
                self.issue(profile)
                if bad == "key":
                    self.key.write_bytes(self.ca_key.read_bytes())
                if bad == "symlink":
                    self.key.rename(self.root / "outside")
                    self.key.symlink_to(self.root / "outside")
                if bad == "permissions":
                    self.key.chmod(0o644)
                old = self.leaf.read_bytes()
                issues, updates = certs.inspect(self.root, True)
                self.assertIn("failed process-meta/server.crt", issues)
                self.assertFalse(updates)
                self.assertEqual(old, self.leaf.read_bytes())
                self.key.unlink()

    def test_unmanaged_source_warns_only_and_stale_certificate_is_renewed(self):
        after_expiry = certs.dates(self.leaf.read_text())[1] + 1
        other = self.root / "cdc-redpanda"
        other.mkdir(mode=0o700)
        unmanaged = other / "server.crt"
        old = self.leaf.read_bytes()
        unmanaged.write_bytes(old)
        with patch.object(certs.time, 'time', return_value=after_expiry):
            issues, updates = certs.inspect(self.root, True)
        self.assertEqual(updates, ["process-meta/server.crt"], issues)
        self.assertEqual(unmanaged.read_bytes(), old)
        self.assertTrue(any(w.startswith("expired cdc-redpanda/") for w in issues))

    def test_agent_is_daily_private_and_notifications_are_deduplicated(self):
        job = plistlib.loads(certs.launch_agent(self.root))
        self.assertEqual(job["StartInterval"], certs.DAY)
        self.assertEqual(job["ProgramArguments"][-4:], ["renew", "--root", str(self.root), "--notify"])
        self.assertNotIn("source.key", str(job))
        with patch.object(certs.sys, "platform", "darwin"), patch.object(certs.subprocess, "run") as notify:
            for _ in range(2):
                certs.report(self.root, ["expiring authorities/source.crt"], [])
            notify.assert_called_once()
            path = self.root / "metrics-certificates.status"
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            certs.report(self.root, [], [])
            self.assertEqual(path.read_text(), "ok\n")
            certs.report(self.root, [], [])
            self.assertEqual(notify.call_count, 2)
            self.assertIn("恢复正常", str(notify.call_args))

    def test_failed_notification_can_be_delivered_on_next_maintenance(self):
        status = self.root / 'metrics-certificates.status'
        with patch.object(certs.sys, 'platform', 'darwin'), patch.object(certs.subprocess, 'run') as notify:
            certs.report(self.root, [], [])
            notify.assert_not_called()
            issues = ['invalid-source process-meta/server.crt']
            notify.side_effect = OSError('unavailable')
            with self.assertRaises(OSError):
                certs.report(self.root, issues, [])
            self.assertEqual(status.read_text(), 'notification-failed\n' + issues[0] + '\n')
            self.assertEqual(status.stat().st_mode & 0o777, 0o600)
            notify.side_effect = None
            certs.report(self.root, issues, [])
            certs.report(self.root, issues, [])
            self.assertEqual(notify.call_count, 2)
            self.assertIn('维护失败', str(notify.call_args))
            self.assertNotIn('process-meta', str(notify.call_args))
            self.assertEqual(status.read_text(), issues[0] + '\n')

    def test_untrusted_ca_and_short_issuer_are_rejected(self):
        leaf = self.leaf.read_bytes()
        with patch.object(certs.time, "time", return_value=certs.dates(self.ca.read_text())[1] - 3600):
            self.assertIn("failed process-meta/server.crt", certs.inspect(self.root, True)[0])
        (self.folder / "ca.crt").write_bytes(leaf)
        self.assertIn("failed process-meta/server.crt", certs.inspect(self.root, True)[0])
        self.assertEqual(self.leaf.read_bytes(), leaf)

    def chain(self):
        for kind in ('center', 'control'):
            certs.openssl("req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
                          "-nodes", "-keyout", self.authorities / (kind + '.key'), "-out", self.authorities / (kind + '.crt'),
                          "-days", 15, "-subj", "/CN=test-" + kind, "-addext", "basicConstraints=critical,CA:TRUE",
                          "-addext", "keyUsage=critical,keyCertSign,cRLSign", "-addext", "subjectKeyIdentifier=hash")
        for name, (kind, profile) in certs.ROLES.items():
            path = self.root / name
            path.parent.mkdir(mode=0o700, exist_ok=True)
            csr = certs.openssl("req", "-new", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
                                "-nodes", "-keyout", path.with_suffix(".key"), "-subj", "/CN=" + path.stem)
            ext = self.root / "profile"
            ext.write_text(profile + certs.IDENTIFIERS)
            certs.openssl("x509", "-req", "-CA", self.authorities / (kind + ".crt"), "-CAkey", self.authorities / (kind + ".key"),
                          "-set_serial", 3, "-days", 10, "-extfile", ext, "-out", path, data=csr)
        for name, kind in [('center/ca', 'center'), ('query/ca', 'center'), ('deployment/control-ca', 'control'),
                          ('deployment/source-ca', 'source'), ('admission/ca', 'source')]:
            (self.root / (name + ".crt")).write_bytes((self.authorities / (kind + ".crt")).read_bytes())
        external = self.root / "active"
        external.mkdir(mode=0o700)
        for name in ('collector.crt', 'source-ca.crt'):
            (external / name).write_bytes((self.root / 'deployment' / name).read_bytes())
        (external / 'control-ca.crt').write_text('independent gateway trust')
        return external

    def test_chain_rollover_preserves_trust_and_updates_actual_collector(self):
        target = self.chain()
        old = self.ca.read_bytes()
        keys = {p: p.read_bytes() for p in self.root.rglob('*.key')}
        issues = []
        changes = certs.plan(self.root, target, ['process-meta'], time.time(), issues)
        self.assertEqual(issues, [])
        self.assertIn(self.leaf, changes)
        self.assertEqual(old, self.ca.read_bytes())
        certs.publish(changes)
        self.assertNotEqual(old, self.ca.read_bytes())
        self.assertEqual(keys, {p: p.read_bytes() for p in keys})
        for p in (self.ca, self.authorities / 'control.crt', self.authorities / 'center.crt'):
            self.assertGreater(certs.dates(p.read_text())[1], time.time() + 80 * certs.DAY)
        self.assertEqual(self.ca.read_bytes(), (target / 'source-ca.crt').read_bytes())
        self.assertEqual((target / 'collector.crt').read_bytes(), (self.root / 'deployment/collector.crt').read_bytes())
        self.assertEqual((target / 'control-ca.crt').read_text(), 'independent gateway trust')
        certs.verify_chain(changes[self.leaf][0], self.ca, 'sslserver')
        certs.verify_chain((target / 'collector.crt').read_text(), self.ca, 'sslclient')
        self.assertEqual({}, certs.plan(self.root, target, ['process-meta'], time.time(), []))

    def test_wrong_active_copy_aborts_and_concurrent_publication_rolls_back(self):
        target = self.chain()
        old = self.ca.read_text()
        (target / 'collector.crt').write_text('unexpected')
        with self.assertRaises(ValueError):
            certs.plan(self.root, target, ['process-meta'], time.time(), [])
        self.assertEqual(self.ca.read_text(), old)
        with self.assertRaises(ValueError):
            certs.publish({self.ca: (old, 'updated'), self.leaf: ('unexpected', 'new')})
        self.assertEqual(self.ca.read_text(), old)

    def test_invalid_optional_source_is_quarantined_without_skipping_valid_sources(self):
        target = self.chain()
        self.issue(certs.PROFILE.replace("serverAuth", "clientAuth"))
        issues = []
        changes = certs.plan(self.root, target, ['process-meta'], time.time(), issues)
        self.assertEqual(issues, ['invalid-source process-meta/server.crt'])
        self.assertNotIn(self.leaf, changes)
        self.assertNotIn(self.folder / 'ca.crt', changes)
        self.assertIn(self.ca, changes)
        self.assertIn(target / 'collector.crt', changes)
        certs.publish(changes)
        next_issues = []
        self.assertEqual({}, certs.plan(self.root, target, ['process-meta'], time.time(), next_issues))
        self.assertEqual(next_issues, issues)

    def test_activation_requires_positive_live_proof_across_daily_runs(self):
        old = self.leaf.read_text()
        target = {self.folder: ('127.0.0.1:12345', 'infra', 'meilisearch')}
        change = {self.leaf: (old, 'successor')}
        with patch.object(certs, 'activate', side_effect=ValueError), patch.object(certs, 'live_certificate') as live:
            issues = certs.apply_pending(self.root, None, target, {}, change)
            self.assertIn('activation-failed process-meta 127.0.0.1:12345', issues)
            live.assert_not_called()
        with patch.object(certs, 'activate') as activate, patch.object(certs, 'live_certificate', return_value=True) as live:
            self.assertEqual(certs.apply_pending(self.root, None, target, {}, {}), [])
            prior, new = activate.call_args.args[-1]
            self.assertEqual(prior['server.crt'], old.encode())
            self.assertEqual(new['server.crt'], b'successor')
            self.assertNotIn('server.key', new)
            live.assert_called_once_with(self.root, '127.0.0.1:12345', 'successor')
            self.assertEqual(certs.apply_pending(self.root, None, target, {}, {}), [])
            activate.assert_called_once()

    def test_shared_process_is_never_restarted_and_stale_endpoint_remains_visible(self):
        target = {self.folder: ('127.0.0.1:12345', None, None)}
        with patch.object(certs, 'activate') as activate, patch.object(certs, 'live_certificate', return_value=False):
            issues = certs.apply_pending(self.root, None, target, {}, {})
            self.assertIn('reload-required process-meta 127.0.0.1:12345', issues)
            activate.assert_not_called()

    def test_real_tls_endpoint_must_serve_the_exact_successor(self):
        import http.server
        import ssl
        import threading
        self.chain()
        def probe(successor):
            class Metrics(http.server.BaseHTTPRequestHandler):
                def handle(self):
                    try:
                        super().handle()
                    except ConnectionResetError:
                        # A wrong leaf is rejected before sending the HTTP request.
                        if successor == self.server.leaf:
                            raise
                def do_GET(self):
                    self.send_response_only(200 if self.path == '/metrics' else 404)
                    self.end_headers()
                def log_message(self, *args):
                    pass
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            context.load_cert_chain(self.leaf, self.key)
            context.load_verify_locations(cafile=str(self.ca))
            context.verify_mode = ssl.CERT_REQUIRED
            with http.server.HTTPServer(('127.0.0.1', 0), Metrics) as server:
                server.socket = context.wrap_socket(server.socket, server_side=True)
                server.leaf = self.leaf.read_text()
                server.timeout = 3
                worker = threading.Thread(target=server.handle_request, daemon=True)
                worker.start()
                try:
                    return certs.live_certificate(self.root, '127.0.0.1:' + str(server.server_port), successor)
                finally:
                    worker.join(4)
        old = self.leaf.read_text()
        new = certs.issue(self.leaf, old, self.ca, certs.PROFILE, 5)
        self.assertFalse(probe(new))
        self.leaf.write_text(new)
        self.assertTrue(probe(new))

    def test_owner_agent_activation_is_explicit_and_hosted_settings_fail_closed(self):
        with patch.object(certs.shutil, 'which', return_value='/usr/bin/test'):
            job = plistlib.loads(certs.launch_agent(self.root, activate=True))
        self.assertEqual(job['ProgramArguments'][-4:], ['maintain', '--root', str(self.root), '--notify'])
        from unittest.mock import Mock
        manager = Mock()
        for setting in ({'ENV': 'production'}, {'ADDP_ONLINE_HOST': '1'}, {'ADDP_ONLINE_HOSTED': '1'}):
            manager.environment.return_value = dict({'ENV': 'development', 'ADDP_METRICS_TLS_DIR': str(self.root / 'center')}, **setting)
            with self.assertRaises(ValueError):
                certs.local_targets(self.root, manager)
        manager.selection.assert_not_called()
