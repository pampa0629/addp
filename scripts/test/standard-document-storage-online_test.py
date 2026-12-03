"""Check that the observer rejects missing byte and tenant-isolation evidence."""
from contextlib import redirect_stdout
from datetime import datetime, timezone
from email.parser import BytesParser
from importlib import import_module
from io import BytesIO, StringIO
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

scenario = import_module("scripts.test.standard-document-storage-online")
mysql_platform = import_module("scripts.utils.hosted_mysql_platform")


class ObserverTest(unittest.TestCase):
    def exercise(self, *, corrupt=False, cross_status=404):
        class Client:
            def __init__(self, url, token, timeout):
                self.token = token
                self.version = 1

            def request(self, method, path, expected, body=None, **kwargs):
                payload, status = {}, next(iter(expected))
                if method == "POST" and path.endswith("/documents"):
                    payload = {"id": 11, "draft_revision": {"id": 12}, "version": 1}
                elif method == "POST":
                    mime = BytesParser().parsebytes(
                        f'Content-Type: {kwargs["content_type"]}\r\nMIME-Version: 1.0\r\n\r\n'.encode()
                        + kwargs["encoded_body"])
                    parts = mime.get_payload()
                    self.content = parts[1].get_payload(decode=True)
                    self.version += 1
                    payload = {"version": self.version}
                elif path.endswith("/file") and method == "GET":
                    if self.token == "foreign":
                        status = cross_status
                    else:
                        payload = self.content + (b"corruption" if corrupt else b"")
                elif "/revisions/" in path:
                    if self.token == "owner":
                        payload = {"file_key": f"key-{self.version}", "content_sha256": scenario.hashlib.sha256(self.content).hexdigest(),
                                   "file_size": len(self.content)}
                return scenario.api.Response(status, payload)

        instances = []
        def client(*args):
            result = Client(*args)
            instances.append(result)
            return result
        def physical(bucket, key):
            return instances[0].content
        env = {"ADDP_ONLINE_TEST_TENANT_ID": "2", "ADDP_ONLINE_STANDARD_FOREIGN_TENANT_ID": "3",
               "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN": "owner", "ADDP_ONLINE_STANDARD_FOREIGN_TOKEN": "foreign",
               "GATEWAY_URL": "http://localhost", "STANDARD_HTTP_SOURCE_COMMIT": "a"*40, "GITHUB_SHA": "b"*40,
               "ADDP_INFRA_OBJECTSTORE_PROVIDER": "rustfs"}
        with patch.dict(os.environ, env), patch.object(scenario.api, "GatewayClient", side_effect=client),              patch.object(scenario.api, "validate_user_identity", return_value={}) as identity,              patch.object(scenario, "object_bytes", side_effect=physical),              patch.object(scenario, "absent"), redirect_stdout(StringIO()) as output:
            scenario.main()
            self.assertEqual(identity.call_count, 2)
            return scenario.json.loads(output.getvalue())

    def test_downloads_are_checked_after_both_uploads(self):
        report = self.exercise()
        self.assertEqual(report["revision_id"], 12)
        self.assertEqual(len(report["observations"]), 2)
        self.assertEqual(report["cross_tenant_http_status"], 404)
        self.assertEqual(report["objectstore_provider"], "rustfs")

    def test_corrupt_download_fails(self):
        with self.assertRaises(scenario.api.SuiteError):
            self.exercise(corrupt=True)

    def test_mysql_snapshot_requires_the_exact_revision_and_physical_bytes(self):
        client = unittest.mock.Mock()
        content = b"restart\x00\xff"
        digest = scenario.hashlib.sha256(content).hexdigest()
        revision = {"id": 12, "document_id": 11, "revision_no": 1, "status": "draft",
                    "file_key": "tenant_2/documents/11/revisions/12/a-b.bin", "file_name": "document.bin",
                    "file_size": len(content), "content_sha256": digest}
        aggregate = {"code": "rustfs_restart_7", "version": 2}
        row = {key: value for key, value in revision.items() if key != "id"} | aggregate | {
            "tenant_id": 2, "revision_id": 12, "revision_count": 1}

        def snapshot(mysql_row, s3_bytes):
            client.request.side_effect = [scenario.api.Response(200, payload) for payload in (aggregate, revision, content)]
            with patch.object(scenario, "object_bytes", return_value=s3_bytes), patch.object(scenario, "absent"), \
                    patch.object(scenario, "object_store") as store:
                store.return_value.stat_object.return_value = SimpleNamespace(
                    size=len(content), etag="stable-etag", last_modified=datetime(2026, 11, 29, tzinfo=timezone.utc))
                return scenario.mysql_document_snapshot(client, lambda *_: scenario.json.dumps(mysql_row),
                                                        "mysql", 2, 11, 12, "mapped-bucket", content)

        report = snapshot(row, content)
        self.assertEqual(report["mysql_reference"]["logical_area"], "standard")
        self.assertEqual(report["s3_object"]["bucket"], "mapped-bucket")
        self.assertEqual(report["gateway_download"]["sha256"], digest)
        for wrong in (row | {"tenant_id": 3}, row | {"revision_id": 13}, row | {"revision_count": 2}):
            with self.subTest(wrong=wrong), self.assertRaises(scenario.api.SuiteError):
                snapshot(wrong, content)
        with self.assertRaisesRegex(scenario.api.SuiteError, "physical S3 bytes"):
            snapshot(row, content + b"bad")

    def test_restart_observer_uploads_once_and_cleans_only_after_matching_readback(self):
        original_client = mysql_platform.http.GatewayClient("http://localhost:18080", "ordinary-token", 20)
        responses = iter([(201, {"id": 11, "draft_revision": {"id": 12}, "version": 1}),
                          (200, {"version": 2}), (200, {}), (404, {}), (404, {})])
        requests = []

        def send(request, timeout):
            self.assertEqual(request.get_header("Authorization"), "Bearer ordinary-token")
            requests.append(request)
            status, payload = next(responses)
            response = BytesIO(scenario.json.dumps(payload).encode())
            response.status = status
            response.headers = {"Content-Type": "application/json"}
            return response

        snapshot = {"mysql_reference": {"version": 2}, "s3_object": {"key": "file.bin"}}
        env = {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted", "ADDP_STANDARD_RUN_ID": "7",
               "ADDP_MYSQL_ONLINE_SUITE": "standard-rustfs-restart", "ADDP_INFRA_DATABASE_PROVIDER": "mysql",
               "ADDP_INFRA_OBJECTSTORE_PROVIDER": "rustfs", "ADDP_INFRA_OBJECTSTORE_BINDINGS": "standard=mapped-bucket",
               "ADDP_PUBLIC_ORIGIN": "http://localhost:18080", "ADDP_TEST_MYSQL_STANDARD_PASSWORD": "fixture",
               "ADDP_MYSQL_PRODUCT_COMMIT": "a" * 40, "ADDP_STANDARD_HARNESS_SHA": "b" * 40}
        with tempfile.TemporaryDirectory() as work, patch.dict(os.environ, env), \
                patch.object(mysql_platform, "login", return_value=original_client), \
                patch.object(mysql_platform, "mysql_read", return_value="0"), \
                patch.object(scenario.api.urllib.request, "urlopen", side_effect=send), \
                patch.object(scenario.api, "validate_user_identity", return_value={}), patch.object(scenario, "absent"), \
                patch.object(scenario, "mysql_document_snapshot", return_value=snapshot) as observe:
            facts, report = (Path(work, name) for name in ("facts.json", "report.json"))
            facts.write_text('{"tenant_id": 2, "standard-restart-actor": 5}')
            args = (facts, "1" * 64, report)
            scenario.mysql_restart("seed", *args)
            with self.assertRaisesRegex(scenario.api.SuiteError, "one upload phase"):
                scenario.mysql_restart("seed", *args)
            original = report.read_text()
            observe.return_value = snapshot | {"s3_object": {"key": "different.bin"}}
            with self.assertRaisesRegex(scenario.api.SuiteError, "restart changed"):
                scenario.mysql_restart("verify", *args)
            self.assertEqual([request.get_method() for request in requests], ["POST", "POST"])
            self.assertTrue(requests[1].full_url.endswith("/documents/11/revisions/12/file"))
            mime = BytesParser().parsebytes(
                f'Content-Type: {requests[1].get_header("Content-type")}\r\nMIME-Version: 1.0\r\n\r\n'.encode()
                + requests[1].data)
            self.assertEqual(mime.get_payload()[1].get_payload(decode=True), b"MySQL RustFS Standard restart\x00\xff\n7")
            report.write_text(original)
            observe.return_value = snapshot
            scenario.mysql_restart("verify", *args)
            result = scenario.json.loads(report.read_text())
            self.assertEqual([request.get_method() for request in requests], ["POST", "POST", "DELETE", "GET", "GET"])
            self.assertEqual(result["successful_uploads"], 1)
            self.assertEqual(result["cleanup"], {"document_http": 404, "file_http": 404, "mysql_rows_remaining": 0,
                                                  "s3_object_absent": True})

    def test_only_s3_missing_codes_satisfy_physical_cleanup(self):
        class S3Error(Exception):
            def __init__(self, code):
                self.code = code

        with patch.dict("sys.modules", {"minio.error": SimpleNamespace(S3Error=S3Error)}), \
                patch.object(scenario, "object_store") as store:
            stat_object = store.return_value.stat_object
            for code in ("NoSuchKey", "NoSuchBucket"):
                stat_object.side_effect = S3Error(code)
                scenario.absent("bucket", "document")
            for code in ("AccessDenied", "InternalError"):
                stat_object.side_effect = S3Error(code)
                with self.assertRaises(scenario.api.SuiteError):
                    scenario.absent("bucket", "document")
            stat_object.side_effect = None
            with self.assertRaises(scenario.api.SuiteError):
                scenario.absent("bucket", "document")


if __name__ == "__main__":
    unittest.main()
