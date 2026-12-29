#!/usr/bin/env python3

from __future__ import annotations

import ast
import re
import runpy
import shlex
import importlib.util
import json
import os
import select
import signal
import time
import shutil
import subprocess
import sys
import tarfile
import tempfile
import textwrap
import unittest
from pathlib import Path
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("check-build-registration.py")
SPEC = importlib.util.spec_from_file_location("build_registration", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class MonolithSiteTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        root = SCRIPT.parents[2]
        spec = importlib.util.spec_from_file_location("deployment", root / "monolith/deployment.py")
        cls.site = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.site)

    def test_offline_inputs_are_present_and_do_not_include_live_state(self):
        for name in self.site.INPUTS:
            self.assertTrue((SCRIPT.parents[2] / name).is_file(), name)
            self.assertFalse(set(Path(name).parts) & {".env", ".dev-state", "state"})

    def test_admin_kit_is_separate_and_rejects_drift_before_creating_venv(self):
        with tempfile.TemporaryDirectory() as tmp:
            wheels = Path(tmp) / "input"
            wheels.mkdir()
            kit = Path(tmp) / "offline admin"
            cli = wheels / "addp_common-1.2.3-py3-none-any.whl"
            cli.write_bytes(b"sample")
            dep = wheels / "dependency-1-py3-none-any.whl"
            dep.write_bytes(b"dependency")
            checksum = cli.with_suffix(".whl.sha256")
            checksum.write_text(f"{'0'*64}  {cli.name}\n")
            with self.assertRaisesRegex(SystemExit, "摘要"):
                self.site.prepare_admin(wheels, kit)
            self.assertFalse(kit.exists())
            checksum.write_text(f"{self.site.digest(cli)}  {cli.name}\n")
            (wheels / "state").write_text("not packaged")
            self.site.prepare_admin(wheels, kit)
            self.assertEqual({p.name for p in kit.iterdir()}, {"addp", "deployment.py", "wheels", "SHA256SUMS"})
            self.assertEqual({p.name for p in (kit / "wheels").iterdir()}, {cli.name, dep.name})
            with self.assertRaises(FileExistsError):
                self.site.prepare_admin(wheels, kit)

            def command(*args):
                return subprocess.run([kit / "addp", *args], text=True, capture_output=True, cwd=tmp)

            self.assertIn("install-admin", command("--help").stdout)
            for args in [("cli", "--version"), ("diagnose-cdc",), ("review-writes",), ("start",)]:
                self.assertEqual(command(*args).returncode, 2)
            with patch.object(self.site, "run", side_effect=subprocess.CalledProcessError(1, ["python"])) as run:
                with self.assertRaises(subprocess.CalledProcessError):
                    self.site.install_admin(kit)
                run.assert_called_once()
                self.assertFalse((kit / "venv").exists())
            with patch.object(self.site, "run") as run:
                self.site.install_admin(kit)
                install = run.call_args_list[1]
                self.assertIn("--no-index", install.args)
                self.assertIn("--no-deps", install.args)
                self.assertEqual(install.kwargs["env"]["PIP_CONFIG_FILE"], os.devnull)
                with self.assertRaises(FileExistsError):
                    self.site.install_admin(kit)
            (kit / "venv").rmdir()
            (kit / "wheels" / dep.name).write_bytes(b"changed")
            self.assertIn("校验失败", command("install-admin").stderr)
            (kit / "wheels" / dep.name).unlink()
            self.assertIn("清单不匹配", command("install-admin").stderr)
            self.assertFalse((kit / "venv").exists())

    def test_release_unpacked_commands_and_optional_extensions(self):
        from contextlib import chdir
        from unittest.mock import patch

        site = self.site
        root = SCRIPT.resolve().parents[2]

        def package_extension(name, env, target):
            target.mkdir(parents=True)
            (target / "images.tar").write_bytes(name.encode())
            (target / "SHA256SUMS").write_text("extension checksum")

        with tempfile.TemporaryDirectory() as directory, chdir(directory):
            Path("dist").mkdir()
            Path("monolith").mkdir()
            Path("docs/guide").mkdir(parents=True)
            for guide in ("addp部署和开发步骤.md", "addp IAM三员初始化操作指南.md"):
                shutil.copy(root / "docs/guide" / guide, "docs/guide")
            shutil.copy(root / "monolith/addp", "monolith/addp")
            shutil.copy(root / "monolith/deployment.py", "monolith/deployment.py")
            Path("images.json").write_text('{"monolith": "base-id"}')
            Path("images-core.tar").write_text("core")
            Path("site-version.json").write_text(json.dumps({
                "version": "v1.2.3", "platform": "linux/amd64", "source_commit": "test-commit"}))
            files = ["images.json", "images-core.tar", "monolith/deployment.py", "site-version.json"]
            files.append("docs/guide/addp IAM三员初始化操作指南.md")
            sums = "".join(f"{site.digest(Path(path))}  {path}\n" for path in files)
            Path("SHA256SUMS").write_text(sums)
            with tarfile.open("dist/addp-monolith-site-linux-amd64.tar", "w") as bundle:
                for path in [*files, "SHA256SUMS"]:
                    bundle.add(path)
            with patch.object(site, "INPUTS", ("monolith/deployment.py",)), \
                    patch.dict(os.environ, {"IMAGE_TAG": "v1.2.3", "UPGRADE_FROM": ""}), \
                    patch.object(site, "output", side_effect=["amd64", "", "test-commit"]), \
                    patch.object(site, "package_extension", package_extension):
                site.package_release({})

            for version, outputs, message in [
                ("latest", ["amd64"], "latest"),
                ("v1.2.4", ["amd64", " M monolith/addp"], "干净"),
                ("v1.2.4", ["amd64", "", "test-commit"], "发行版本不一致"),
                ("v1.2.3", ["amd64", "", "test-commit"], "already exists"),
            ]:
                with self.subTest(version=version, reason=message), patch.dict(os.environ, {"IMAGE_TAG": version, "UPGRADE_FROM": ""}), \
                        patch.object(site, "output", side_effect=outputs), self.assertRaisesRegex(SystemExit, message):
                    site.package_release({})

            archive = Path("dist/addp-standalone-v1.2.3-linux-amd64.tar.gz")
            self.assertEqual(Path(str(archive) + ".sha256").read_text(), f"{site.digest(archive)}  {archive.name}\n")
            with tarfile.open(archive) as bundle:
                bundle.extractall("unpacked site", filter="data")
            release = Path("unpacked site/addp-standalone-v1.2.3-linux-amd64")
            usage = subprocess.check_output([release / "addp"], text=True, stdin=subprocess.DEVNULL)
            self.assertIn("menu", usage)
            manual = (release / "README.md").read_text()
            for command in ("./addp wizard", "./addp iam-apply", "./addp diagnose --bundle",
                            "./addp microservices --check", "./addp review-writes", "./addp upgrade --site", "./addp restore --backup"):
                self.assertIn(command, manual)
            self.assertNotIn("常规微服务部署", manual)
            from urllib.parse import unquote
            links = re.findall(r"\]\(([^)]+)\)", manual)
            self.assertTrue(links)
            for link in links:
                target = (release / unquote(link)).resolve()
                self.assertTrue(target.is_relative_to(release.resolve()) and target.is_file(), link)
            conflict = subprocess.run([release / "addp", "diagnose", "--json", "--bundle"], capture_output=True)
            self.assertEqual(conflict.returncode, 2)
            non_tty = subprocess.run([release / "addp", "menu"], input="5\ny\n", capture_output=True, text=True)
            self.assertNotEqual(non_tty.returncode, 0)
            self.assertIn("交互式终端", non_tty.stderr)
            for action in ("menu", "version", "preflight", "review-writes", "upgrade", "restore", "wizard", "install", "add", "start", "microservices", "stop", "status",
                           "diagnose", "extension", "iam-prepare", "iam-apply"):
                with self.subTest(action=action):
                    result = subprocess.run([release / "addp", action, "--help"], capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn("monolith" if action == "start" else action, result.stdout)
            with chdir(release):
                manifest = json.loads(Path("RELEASE.json").read_text())
                self.assertEqual(manifest["schema"], "addp.monolith-release/v1")
                self.assertEqual(manifest["platform"], "linux/amd64")
                self.assertEqual(manifest["source_commit"], "test-commit")
                def version(*args):
                    return subprocess.check_output(["./addp", "version", *args],
                                                   env={"PATH": os.environ["PATH"]}, text=True)

                self.assertEqual(version().splitlines(), [
                    "ADDP v1.2.3 · linux/amd64 · uninstalled",
                    f"制包提交 test-commit · {manifest['built_at']}",
                ])
                structured = version("--json", "--verify")
                self.assertEqual(len(structured.splitlines()), 1)
                result = json.loads(structured)
                self.assertEqual(result["version"], "v1.2.3")
                self.assertEqual(result["mode"], "uninstalled")
                self.assertTrue(result["verified"])
                self.assertIn("built_at", result)
                self.assertEqual(set(manifest["extensions"]), set(site.EXTENSIONS))
                for name in site.EXTENSIONS:
                    self.assertTrue((Path("extensions") / name / "images.tar").is_file())
                checks = Path("RELEASE.SHA256SUMS")
                actual = {str(p): site.digest(p) for p in Path(".").rglob("*") if p.is_file() and p != checks}
                self.assertEqual({path: sha for sha, path in
                                  (line.split("  ", 1) for line in checks.read_text().splitlines())}, actual)
                self.assertEqual(Path("SHA256SUMS").read_text(), sums)
                shutil.rmtree("extensions")
                with self.assertRaisesRegex(SystemExit, "extensions/"):
                    site.release_info(verify=True, extensions=site.EXTENSIONS)
                self.assertEqual(site.release_info()["version"], "v1.2.3")
                Path("RELEASE.json").write_text("{}")
                with self.assertRaisesRegex(SystemExit, "RELEASE.json"):
                    site.release_info()
                with patch.object(site, "run") as run, patch.object(site, "output", return_value="amd64"), \
                        patch.object(site, "check_archive"):
                    site.load_images(("core",))
                    self.assertEqual(run.call_args_list[0].args[-1], "images-core.tar")

    def test_extension_inputs_and_projects_are_separate_from_core(self):
        site = self.site
        for name, names in site.EXTENSIONS.items():
            self.assertTrue(set(names).isdisjoint(site.INDEPENDENT))
            for item in site.extension_inputs(name):
                self.assertTrue((SCRIPT.parents[2] / item).is_file(), item)
                self.assertNotIn(item, site.INPUTS)
        services = {key: {"ports": [1], "build": {}, "healthcheck": {"interval": "10s"},
                          "volumes": [{"type": "volume", "source": key + "_data"}]}
                    for key in site.EXTENSIONS["business"]}
        images = {key: "id-" + key for key in services}
        result = site.extension_stack("business", "test-business", "test-site", services, images)
        self.assertEqual(result["networks"], {"site": {"external": True, "name": "test-site"}})
        self.assertEqual(set(result["services"]), {"business-postgres", "business-minio", "business-mysql"})
        self.assertEqual(set(result["volumes"]), {"postgres_data", "mysql_data", "minio_data"})
        for key in images:
            svc = result["services"]["business-" + key]
            self.assertNotIn("ports", svc)
            self.assertNotIn("build", svc)
            self.assertEqual(svc["networks"], {"site": {}})
            self.assertEqual(svc["image"], images[key])
            self.assertEqual(svc["pull_policy"], "never")
        self.assertEqual(result["services"]["business-mysql"]["healthcheck"]["start_period"], "3m0s")

    def test_extension_launcher_keeps_private_socket_and_no_network(self):
        site = self.site
        socket = {"type": "bind", "source": "/var/run/docker.sock", "target": "/var/run/docker.sock", "read_only": True}
        launcher = {"network_mode": "none", "volumes": [socket, {"type": "volume", "source": "control"}]}
        api = {"volumes": [{"type": "volume", "source": "control", "read_only": True}]}
        services = {"jupyter-engine": api, "jupyter-launcher": launcher}
        images = {name: "same-image" for name in services}
        cfg = site.extension_stack("jupyter", "test-jupyter", "test-site", services, images)
        self.assertNotIn("networks", launcher)
        self.assertEqual(launcher["network_mode"], "none")
        self.assertTrue(api["volumes"][0]["read_only"])
        self.assertEqual(cfg["volumes"], {"control": {}})
        api["volumes"].append(socket)
        with self.assertRaisesRegex(SystemExit, "Unexpected mount"):
            site.extension_stack("jupyter", "test-jupyter", "test-site", services, images)

    def test_extension_lifecycle_never_stops_the_platform_or_live_notebooks(self):
        from argparse import Namespace
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, patch.object(site, "STATE", Path(tmp)), \
                patch.object(site, "site_rows", return_value=[]), \
                patch.object(site, "output", return_value="job"), patch.object(site, "run") as run:
            for name in site.EXTENSIONS:
                path = Path(tmp, "extensions", name, "stack.json")
                path.parent.mkdir(parents=True)
                path.write_text(json.dumps({"services": {"business-mysql": {}}}))
                args = Namespace(name=name, action="stop")
                if name == "jupyter":
                    with self.assertRaisesRegex(SystemExit, "active Notebook"):
                        site.extension({"name": "test"}, args, {})
                    run.assert_not_called()
                else:
                    site.extension({"name": "test"}, args, {})
                    self.assertIn(str(path), run.call_args.args)
                    self.assertNotIn(site.COMPOSE[-1], run.call_args.args)
                    self.assertIn("stop", run.call_args.args)
                    run.reset_mock()
            path = Path(tmp, "extensions", "business", "stack.json")
            path.write_text(json.dumps({"services": {"business-minio": {}}}))
            site.extension({"name": "test"}, Namespace(name="business", action="start"), {})
            self.assertEqual(run.call_count, 1)
            run.reset_mock()
            path.write_text(json.dumps({"services": {"business-mysql": {}}}))
            site.extension({"name": "test"}, Namespace(name="business", action="start"), {})
            self.assertEqual(run.call_args_list[0].args[-1], "business-mysql")
            self.assertEqual(run.call_count, 2)

    def test_business_start_waits_for_system_and_only_selected_stores(self):
        from argparse import Namespace
        from contextlib import chdir
        site = self.site
        started = site.datetime.now(site.timezone.utc)
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch.object(site, "run") as run, \
                patch.object(site, "site_rows") as rows, patch.object(site, "output") as query, \
                patch.object(site.time, "sleep") as sleep:
            stack = {"name": "test"}
            services = {"business-postgres": {}, "business-minio": {}}
            config = site.STATE / "extensions/business/stack.json"
            config.parent.mkdir(parents=True)
            config.write_text(json.dumps({"services": services}))
            rows.return_value = [{"name": "monolith", "status": "running"}]
            query.side_effect = ["f", "t"]
            site.extension(stack, Namespace(name="business", action="start"), {})
            run.assert_called_once()
            self.assertEqual(query.call_count, 2)
            sleep.assert_called_once()
            self.assertIn("mysql=0", query.call_args.args)
            self.assertIn("postgres=1", query.call_args.args)
            self.assertIn("minio=1", query.call_args.args)
            self.assertTrue(any("default_transaction_read_only=on" in arg for arg in query.call_args.args))

            rows.return_value = [{"name": "system-backend", "status": "running"}]
            query.side_effect = ["f"]
            with patch.object(site.time, "monotonic", side_effect=[0, 80]), self.assertRaisesRegex(SystemExit, "未确认在线"):
                site.wait_business_ready(stack, services, started)
            query.side_effect = subprocess.TimeoutExpired("psql", 6)
            with self.assertRaisesRegex(SystemExit, "无法读取"):
                site.wait_business_ready(stack, services, started)
            rows.return_value = [{"name": "monolith", "status": "exited"}]
            query.reset_mock()
            site.wait_business_ready(stack, services, started)
            query.assert_not_called()

    def test_extension_install_checks_complete_bundle_before_loading(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch.object(site, "run") as run:
            root = Path("extensions/geopython")
            root.mkdir(parents=True)
            (root / "SHA256SUMS").write_text("")
            with self.assertRaisesRegex(SystemExit, "Invalid extension file"):
                site.check_extension("geopython", {})
            run.assert_not_called()
            self.assertFalse(Path("state").exists())

    def test_wizard_decline_and_invalid_selections_never_import(self):
        from unittest.mock import patch
        site = self.site
        for inputs in (["q"], ["2", "", "1", "18543", ""], ["3", "ai ai", "q"]):
            with patch("builtins.input", side_effect=inputs), patch("builtins.print"), \
                    patch.object(site, "output", return_value="4 8589934592"), \
                    patch.object(site, "load_images") as load, self.assertRaises(SystemExit) as error:
                site.install(self.wizard_args(), {}, "engine")
            self.assertEqual(error.exception.code, 0)
            load.assert_not_called()

    @staticmethod
    def wizard_args():
        import argparse
        return argparse.Namespace(command="wizard", project="test-site", database="addp_test")

    def test_wizard_plan_uses_existing_profiles_and_admin_modes(self):
        from unittest.mock import patch
        site = self.site
        for inputs, groups, mode in [(["1", "", "2", "18543"], (), "simple"),
                                     (["2", "", "1", "18543"], ("ai", "raster"), "standard"),
                                     (["3", "bad", "cdc raster", "", "2", "1", "18543"], ("raster", "cdc"), "simple")]:
            args = self.wizard_args()
            with patch("builtins.input", side_effect=inputs), patch("builtins.print"):
                self.assertEqual(site.wizard(args), groups)
            self.assertEqual((args.port, args.platform_admin_mode), (18543, mode))

            self.assertEqual(args.extensions, ())

    def test_wizard_selects_independent_projects_and_business_subset(self):
        from unittest.mock import patch
        for choice, expected in [("", ("postgres", "mysql", "minio")), ("minio postgres", ("postgres", "minio"))]:
            args = self.wizard_args()
            answers = ["1", "ai", "business business", "business jupyter geopython", "bad", choice, "2", ""]
            with patch("builtins.input", side_effect=answers), patch("builtins.print"):
                self.assertEqual(self.site.wizard(args), ())
            self.assertEqual(args.extensions, ("geopython", "jupyter", "business"))
            self.assertEqual(args.business, expected)

    def test_wizard_missing_last_extension_does_not_import_any_images(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch("builtins.print"), \
                patch("builtins.input", side_effect=["1", "jupyter business", "", "2", "", "y"]), \
                patch.object(site, "output", side_effect=["4 8589934592", "", ""]), \
                patch.object(site.socket, "socket"), patch.object(site, "run") as run, \
                patch.object(site, "check_extension", side_effect=[{}, SystemExit("Missing extension package")]), \
                patch.object(site, "load_images") as load:
            with self.assertRaisesRegex(SystemExit, "Missing extension package"):
                site.install(self.wizard_args(), {}, "engine")
            load.assert_not_called()
            run.assert_not_called()
            self.assertFalse(Path("state").exists())

    def test_packaging_selects_platform_and_business_databases_separately(self):
        from unittest.mock import patch
        settings = self.site.build_settings
        with patch.dict(os.environ, {"IMAGE_TAG": "v2", "REGISTRY": "registry.test"}, clear=True):
            self.assertEqual(settings("amd64")["POSTGRES_IMAGE"], "registry.test/addp-infra-postgres:v2")
            self.assertEqual(settings("amd64", business=True)["POSTGRES_IMAGE"], "postgis/postgis:15-3.4")
            self.assertEqual(settings("arm64")["POSTGRES_IMAGE"], "pampa0629/addp-postgres:15-arm64")
            os.environ["POSTGRES_IMAGE"] = "custom:platform"
            self.assertEqual(settings("arm64", business=True)["POSTGRES_IMAGE"], "imresamu/postgis-arm64:15-3.4")
            os.environ["BUSINESS_POSTGRES_IMAGE"] = "custom:business"
            self.assertEqual(settings("amd64", business=True)["POSTGRES_IMAGE"], "custom:business")
            self.assertEqual(settings("amd64")["POSTGRES_IMAGE"], "custom:platform")
            with self.assertRaises(SystemExit):
                settings("s390x")
            os.environ["IMAGE_TAG"] = "../bad"
            with self.assertRaisesRegex(SystemExit, "IMAGE_TAG"):
                settings("arm64")

    def test_save_pins_exported_child_manifest(self):
        from unittest.mock import patch
        site = self.site
        with patch.object(site, "output", side_effect=["parent", "child linux/amd64", "parent"]), \
                patch.object(site, "run") as run, patch.object(site, "check_archive") as check:
            refs = {"a": "repo@parent", "b": "repo:v2"}
            self.assertEqual(site.save_images("group.tar", refs, "amd64"), {"a": "child", "b": "child"})
            run.assert_called_once_with("docker", "image", "save", "--platform", "linux/amd64",
                                        "-o", "group.tar", "parent")
            check.assert_called_once_with("group.tar", "amd64")

    def test_postgres_capability_gate_is_explicit_and_architecture_bound(self):
        from unittest.mock import patch
        site = self.site
        with patch.object(site, "run") as run:
            site.check_postgres_capabilities("repo/postgres:arm64", "arm64", ("postgis", "vector"))
        command = run.call_args.args
        self.assertEqual(command[:7], ("docker", "run", "--rm", "--network", "none", "--platform", "linux/arm64"))
        self.assertEqual(command[7:10], ("--entrypoint", "sh", "repo/postgres:arm64"))
        self.assertIn("postgis.control", command[-1])
        self.assertIn("vector.control", command[-1])

    def test_postgres_capability_gate_rejects_failed_probe(self):
        from unittest.mock import patch
        site = self.site
        with patch.object(site, "run", side_effect=subprocess.CalledProcessError(1, ["docker"])), \
                self.assertRaisesRegex(SystemExit, "PostgreSQL 镜像缺少 postgis,vector 扩展"):
            site.check_postgres_capabilities("repo/postgres:arm64", "arm64", ("postgis", "vector"))

    def test_business_postgres_requires_only_postgis(self):
        from unittest.mock import patch
        site = self.site
        with patch.object(site, "run") as run:
            site.check_postgres_capabilities("repo/business-postgres:arm64", "arm64", ("postgis",))
        self.assertIn("postgis.control", run.call_args.args[-1])
        self.assertNotIn("vector.control", run.call_args.args[-1])

    def test_installed_version_detects_wrong_package_and_drift(self):
        from unittest.mock import patch
        site = self.site
        args = site.argparse.Namespace(verify=False, json=True)
        report = {"mode": "monolith", "components": ["core"],
                  "services": {"monolith": {"image_matches": False}}}
        with patch.object(site, "release_info", return_value={}), patch.object(site, "digest", return_value="a"), \
                patch.object(site, "site_report", return_value=report) as inspect, patch("builtins.print") as printed:
            with self.assertRaisesRegex(SystemExit, "不匹配"):
                site.show_version(args, {"x-addp-package": "b"})
            inspect.assert_not_called()
            with self.assertRaises(SystemExit) as error:
                site.show_version(args, {"x-addp-package": "a"})
            self.assertEqual(error.exception.code, 1)
            self.assertEqual(json.loads(printed.call_args.args[0])["mismatches"], ["monolith"])

    def test_preflight_uses_packaged_configuration_mounts(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch("builtins.print"), \
                patch.object(site.os, "uname", return_value=site.argparse.Namespace(sysname="Linux", machine="x86_64")), \
                patch.object(site.shutil, "which", return_value="tool"), patch.object(site, "output") as output:
            for item in site.INPUTS:
                path = Path(item)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture")
                path.chmod(0o644)
            tool = Path("addp-iam-bootstrap")
            tool.write_bytes(b"\x7fELF\x02\x01" + bytes(12) + b"\x3e\x00")
            tool.chmod(0o755)
            for name in ("core", "cdc"):
                Path(f"images-{name}.tar").touch()
            output.side_effect = ["linux/amd64", "2.36.0", "4 8589934592 ."]
            site.check_environment(("cdc",), ())
            for item in ("infra-postgresql.conf", "redis-authentication.sh", "init-redpanda.sh", "cdc-jolokia-access.xml"):
                path = Path("scripts/infra") / item
                path.chmod(0o600)
                output.side_effect = ["linux/amd64", "2.36.0"]
                with self.subTest(item=item), self.assertRaisesRegex(SystemExit, item):
                    site.check_environment(("cdc",), ())
                path.chmod(0o644)

    def test_preflight_requires_archive_and_reserved_capacity(self):
        from contextlib import chdir
        from types import SimpleNamespace
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch("builtins.print"), \
                patch.object(site.os, "uname", return_value=SimpleNamespace(sysname="Linux", machine="x86_64")), \
                patch.object(site.shutil, "which", return_value="tool"), \
                patch.object(site.shutil, "disk_usage", return_value=SimpleNamespace(free=site.CAPACITY_RESERVE)), \
                patch.object(site, "output") as output:
            for item in site.INPUTS:
                path = Path(item)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture")
                path.chmod(0o644)
            tool = Path("addp-iam-bootstrap")
            tool.write_bytes(b"\x7fELF\x02\x01" + bytes(12) + b"\x3e\x00")
            tool.chmod(0o755)
            Path("images-core.tar").write_bytes(b"archive")
            output.side_effect = ["linux/amd64", "2.36.0", "4 8589934592 ."]
            with self.assertRaisesRegex(SystemExit, "可用空间不足"):
                site.check_environment((), ())

    def test_upgrade_space_reports_separate_backup_and_import_peaks(self):
        from contextlib import chdir
        from types import SimpleNamespace
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch.object(site, "output", side_effect=['[]', tmp]), \
                patch.object(site.shutil, "disk_usage", return_value=SimpleNamespace(free=10 * site.GIB)), \
                patch("builtins.print") as printed:
            root = Path(tmp) / "release"
            (root / "state").mkdir(parents=True)
            (root / "state" / "small").write_bytes(b"state")
            Path("images-core.tar").write_bytes(b"image")
            site.check_upgrade_space(root, [], ("core",))
            message = printed.call_args.args[0]
            self.assertIn("冷备峰值", message)
            self.assertIn("导入峰值", message)

    def test_preflight_does_not_import_or_create_state(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        args = site.argparse.Namespace(command="preflight", profile="basic", components=None, port=18543,
                                      project="example", extensions=["business"])
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch("builtins.print"), \
                patch.object(site, "output", return_value=""), patch.object(site.socket, "socket"), \
                patch.object(site, "check_extension", return_value={}) as extension, \
                patch.object(site, "check_environment") as check, patch.object(site, "load_images") as load, \
                patch.object(site, "run") as run:
            site.install(args, {}, "engine")
            extension.assert_called_once_with("business", {})
            check.assert_called_once_with((), {"business": {}})
            load.assert_called_once_with(("core",), check_only=True)
            self.assertFalse(site.STATE.exists())
            run.assert_not_called()
            path = Path("infra-postgresql.conf")
            path.touch(mode=0o600)
            with self.assertRaisesRegex(SystemExit, "保留发行包权限"):
                site.check_mounts(Path("."), [path.name])

    def test_archive_architecture_checked_for_each_image(self):
        import io
        import tarfile
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "images.tar"
            with tarfile.open(path, "w") as archive:
                for key, data in {"manifest.json": [{"Config": "a"}, {"Config": "b"}],
                                  "a": {"os": "linux", "architecture": "arm64"},
                                  "b": {"os": "linux", "architecture": "amd64"}}.items():
                    info = tarfile.TarInfo(key)
                    raw = json.dumps(data).encode()
                    info.size = len(raw)
                    archive.addfile(info, io.BytesIO(raw))
            with self.assertRaisesRegex(SystemExit, "架构不匹配"):
                self.site.check_archive(path, "arm64")

    def test_graph_archive_requires_runtime_identity_and_server_command(self):
        good = {
            "Entrypoint": ["/app/runtime-log", "launch", "--module", "graph", "--role", "backend", "--"],
            "Cmd": ["./server"],
        }
        image = "sha256:" + "a" * 64
        self.site.check_runtime_entrypoints({"graph-backend": image}, {image: good})
        for config in (
            {"Entrypoint": ["/app/runtime-log", "launch"], "Cmd": None},
            {"Entrypoint": good["Entrypoint"], "Cmd": None},
            {"Entrypoint": [*good["Entrypoint"][:-2], "wrong", "--"], "Cmd": ["./server"]},
        ):
            with self.subTest(config=config), self.assertRaisesRegex(SystemExit, "Graph 镜像入口"):
                self.site.check_runtime_entrypoints({"graph-backend": image}, {image: config})

    def test_diagnosis_distinguishes_stopped_mixed_and_unhealthy(self):
        from unittest.mock import patch
        site = self.site
        aliases = ["gateway", "system-backend"]
        services = {k: {"image": k} for k in ("monolith", "nginx", "postgres", *aliases, "redpanda-init")}
        services["monolith"]["networks"] = {"isolated": {"aliases": aliases}}
        services["nginx"]["ports"] = [{"published": "18543"}]
        stack = {"name": "test", "services": services, "x-addp-components": []}
        def service(name):
            return {"name": name, "image": name, "status": "running", "health": "healthy", "restarts": 0,
                    "oom": False, "exit": 0, "ports": {"80/tcp": [{"HostIp": "127.0.0.1", "HostPort": "18543"}]}}
        with patch.object(site, "ready", return_value=True) as probe:
            for names, mode, ok in [((), "stopped", False), (("monolith",), "monolith", True),
                                    (aliases, "microservices", True), (("gateway",), "microservices", False),
                                    (("gateway", "monolith"), "mixed", False)]:
                rows = [service(k) for k in ["nginx", "postgres", *names]] if names else []
                report = site.diagnosis(stack, rows)
                self.assertEqual((report["mode"], report["ok"]), (mode, ok))
                self.assertNotIn("redpanda-init", report["services"])
            for change in ({"health": "unhealthy"}, {"status": "paused"}, {"image": "wrong"},
                           {"oom": True}, {"ports": {}}):
                rows = [service(k) for k in ("nginx", "postgres", "monolith")]
                rows[0].update(change)
                self.assertFalse(site.diagnosis(stack, rows)["ok"])
            probe.return_value = False
            self.assertFalse(site.diagnosis(stack, [service(k) for k in ("nginx", "postgres", "monolith")])["ok"])
            probe.return_value = True
            services.update({key: {"image": key} for key in ("redpanda", "kafka-connect")})
            stack["x-addp-components"] = ["cdc"]
            rows = [service(k) for k in ("nginx", "postgres", "monolith", "redpanda", "kafka-connect")]
            self.assertEqual(site.diagnosis(stack, rows)["component_ok"], {"core": True, "cdc": True})
            rows[-1]["health"] = "unhealthy"
            degraded = site.diagnosis(stack, rows)
            self.assertEqual(degraded["component_ok"], {"core": True, "cdc": False})
            self.assertFalse(degraded["ok"])
            rows[-1]["health"] = "healthy"
            probe.return_value = False
            self.assertEqual(site.diagnosis(stack, rows)["component_ok"], {"core": False, "cdc": True})

    def test_wizard_refuses_redirected_input_before_docker(self):
        import sys
        from unittest.mock import patch
        with patch.object(sys, "argv", ["deployment.py", "wizard"]), \
                patch.object(sys, "stdin") as stdin, patch.object(self.site, "output") as output:
            stdin.isatty.return_value = False
            with self.assertRaisesRegex(SystemExit, "交互式终端"):
                self.site.main()
            output.assert_not_called()

    def test_ready_uses_only_local_gateway_and_requires_ready_json(self):
        from unittest.mock import patch
        site = self.site
        for status, body, expected in [(200, b'{"status":"ready"}', True), (200, b'{"status":"starting"}', False),
                                       (200, b"not json", False), (302, b"", False), (503, b"", False)]:
            with patch.object(site.http.client, "HTTPConnection") as connection:
                client = connection.return_value
                response = client.getresponse.return_value
                response.status, response.read.return_value = status, body
                self.assertEqual(site.ready(18543), expected)
                connection.assert_called_once_with("127.0.0.1", 18543, timeout=5)
                client.request.assert_called_once_with("GET", "/health/ready")
                client.close.assert_called_once()
        with patch.object(site.http.client, "HTTPConnection") as connection:
            connection.return_value.request.side_effect = TimeoutError()
            self.assertFalse(site.ready(18543))

    def test_bundle_projects_only_owned_counters_and_probe_metadata(self):
        import gzip
        from contextlib import chdir

        site = self.site
        with tempfile.TemporaryDirectory() as directory, chdir(directory), patch("builtins.print"):
            services = {k: {"image": "private-image"} for k in (*site.INFRA, "monolith", "nginx", "gateway")}
            services["monolith"]["networks"] = {"isolated": {"aliases": ["gateway"]}}
            services["nginx"]["ports"] = [{"published": "18543"}]
            Path("images.json").write_text(json.dumps({k: v["image"] for k, v in services.items()}))
            Path("site-version.json").write_text(json.dumps({"version": "v1", "source_commit": "a" * 40,
                                                             "platform": "linux/arm64", "extra": "private"}))
            sums = Path("SHA256SUMS")
            sums.write_text("".join(f"{site.digest(Path(k))}  {k}\n" for k in ("images.json", "site-version.json")))
            stack = {"name": "private-site", "services": services, "x-addp-components": [],
                     "x-addp-package": site.digest(sums)}
            site.STATE.mkdir()
            (site.STATE / "upgrade-pending").write_text("private-backup")
            extension = site.STATE / "extensions/business"
            extension.mkdir(parents=True)
            (extension / "stack.json").write_text("private-extension")
            row = {"id": "private-id", "name": "monolith", "image": "private-image", "health": "unhealthy",
                   "status": "running", "restarts": 2, "exit": 137, "oom": True, "ports": {"private": []},
                   "probes": [{"end": "2026-12-17T00:00:00Z", "exit": 1, "Output": "private-probe"}]}
            info = "4 8192 ."
            with patch.object(site, "output", side_effect=["private-id", json.dumps(row), info,
                             "private-id 115.1% 3.2%\nforeign-id 10% 2%"]) as inspect, self.assertRaises(SystemExit) as err:
                site.diagnostic_bundle(stack)
            self.assertEqual(err.exception.code, 1)
            projection = inspect.call_args_list[1].args[-2]
            self.assertIn("{{json .ID}}", projection)
            self.assertNotIn("Output", projection)
            self.assertNotIn(".Config.Env", projection)
            self.assertEqual(inspect.call_args.args[-1], "private-id")
            [bundle] = Path(".").glob("addp-diagnose-*.json.gz")
            self.assertEqual(bundle.stat().st_mode & 0o777, 0o600)
            data = gzip.decompress(bundle.read_bytes())
            for forbidden in (b"private", b"foreign", b"18543", b"Output"):
                self.assertNotIn(forbidden, data)
            report = json.loads(data)
            self.assertTrue(report["upgrade_pending"])
            self.assertEqual(report["installed_extensions"], ["business"])
            self.assertFalse(report["site"]["ok"])
            self.assertEqual(report["site"]["component_ok"], {"core": False})
            self.assertEqual(report["site"]["services"]["monolith"]["probes"],
                             [{"end": "2026-12-17T00:00:00+00:00", "exit": 1}])
            self.assertEqual(report["resources"]["usage"], {"monolith": {"cpu_pct": 115.1, "memory_pct": 3.2}})
            with patch.object(site, "output", side_effect=["", info]) as calls, self.assertRaises(SystemExit):
                site.diagnostic_bundle(stack)
            self.assertEqual(calls.call_count, 2)
            self.assertEqual(len(list(Path(".").glob("addp-diagnose-*.json.gz"))), 2)
            Path("images.json").write_text("{}")
            with patch.object(site, "output") as calls, self.assertRaisesRegex(SystemExit, "清单校验失败"):
                site.diagnostic_bundle(stack)
            calls.assert_not_called()

    def test_bundle_unavailable_stats_do_not_imply_zero(self):
        for sample in (subprocess.TimeoutExpired("docker", 15), "id -- --", "id malformed"):
            with self.subTest(sample=sample), patch.object(self.site, "output", side_effect=["4 8192 .", sample]):
                result = self.site.resource_snapshot({"id": "postgres"})
                self.assertEqual(result["missing_usage"], ["postgres"])
                self.assertEqual(result["usage"], {})

    def test_diagnose_json_never_exports_container_or_site_secrets(self):
        import io
        from contextlib import redirect_stdout
        from unittest.mock import patch
        site = self.site
        services = {"monolith": {"image": "m", "networks": {"isolated": {"aliases": ["gateway"]}},
                                 "environment": {"PASSWORD": "sensitive"}},
                    "nginx": {"image": "n", "ports": [{"published": "18543"}]}}
        stack = {"name": "test", "services": services, "x-addp-components": []}
        row = {"name": "monolith", "image": "m", "status": "exited", "health": "none", "oom": True,
               "exit": 137, "restarts": 2, "log": "sensitive"}
        with patch.object(site, "output", side_effect=["abc", json.dumps(row)]) as inspect, \
                patch.object(site, "ready") as probe, patch.object(site, "run") as run, \
                redirect_stdout(io.StringIO()) as report, self.assertRaises(SystemExit) as error:
            site.diagnose(stack, True)
        self.assertEqual(error.exception.code, 1)
        self.assertIn(f"label={site.LABEL}=test", inspect.call_args_list[0].args)
        self.assertNotIn("sensitive", report.getvalue())
        self.assertTrue(json.loads(report.getvalue())["services"]["monolith"]["oom"])
        probe.assert_not_called()
        run.assert_not_called()

    def test_component_selection_is_explicit(self):
        site = self.site
        self.assertEqual(site.select_components("basic", None), ())
        self.assertEqual(site.select_components("standard", None), ("ai", "raster"))
        self.assertEqual(site.select_components("custom", ["cdc", "ai"]), ("ai", "cdc"))
        for profile, names in (("custom", None), ("custom", ["other"]), ("custom", ["ai", "ai"]),
                               ("basic", ["cdc"]), ("standard", ["raster"])):
            with self.subTest(profile=profile, names=names), self.assertRaises(SystemExit):
                site.select_components(profile, names)

    def test_optional_groups_have_isolated_mounts_and_no_unselected_services(self):
        import sys
        from unittest.mock import patch
        site = self.site
        aliases = ["gateway", "system-backend", "manager-backend"]
        services = {name: {"image": name, "volumes": [], "command": [],
                           "environment": {"POSTGRES_DB": "addp"}}
                    for name in (*site.INFRA, *site.INDEPENDENT, *aliases, "monolith", "nginx",
                                 *site.COMPONENTS["cdc"])}
        services["monolith"]["networks"] = {"site": {"aliases": aliases}}
        connect_env = services["kafka-connect"]["environment"]
        services["kafka-connect"]["extra_hosts"] = ["host.docker.internal:host-gateway"]
        for name, file in [("redpanda-init", "init-redpanda.sh"), ("kafka-connect", "cdc-jolokia-access.xml")]:
            services[name]["volumes"] = [{"type": "bind", "read_only": True,
                                         "source": str(Path("scripts/infra", file).resolve()), "target": "/config"}]
        with patch.object(sys, "path", [str(SCRIPT.parents[2]), *sys.path]):
            connect_env["HEAP_OPTS"] = "-Xms256m -Xmx1536m"
            custom = site.render(services, {}, "fresh", 28000, ("cdc",))
            self.assertEqual(custom["services"]["kafka-connect"]["environment"]["HEAP_OPTS"],
                             "-Xms256m -Xmx1536m")
            connect_env["HEAP_OPTS"] = "-Xms512m -Xmx512m"
            for groups in ((), ("ai",), ("raster",), ("cdc",), ("ai", "raster", "cdc")):
                stack = site.render(services, {}, "fresh", 28000, groups)
                app = stack["services"]
                for group, names in site.COMPONENTS.items():
                    for name in names:
                        self.assertEqual(name in app, group in groups, name)
                        if name in app:
                            self.assertNotIn("ports", app[name])
                            self.assertEqual(set(app[name]["networks"]), {"isolated"})
                self.assertEqual("tmpfs" in app["nginx"], "ai" not in groups)
                if "cdc" in groups:
                    self.assertEqual(connect_env["HEAP_OPTS"], "-Xms512m -Xmx512m")
                    self.assertIn("platform-broker", app["redpanda"]["networks"]["isolated"]["aliases"])
                    self.assertEqual(app["kafka-connect"]["environment"]["HEAP_OPTS"], "-Xms512m -Xmx1024m")
                    self.assertNotIn("extra_hosts", app["kafka-connect"])
                    self.assertEqual(app["redpanda-init"]["volumes"], services["redpanda-init"]["volumes"])
                    mounts = app["kafka-connect"]["volumes"]
                    self.assertEqual(mounts[:1], services["kafka-connect"]["volumes"])
                    self.assertEqual([m["target"] for m in mounts[1:]], ["/kafka/config", "/kafka/data", "/kafka/logs"])
                    for m in mounts[1:]:
                        self.assertEqual(m["type"], "volume")
                        self.assertEqual(stack["volumes"][m["source"]],
                                         {"name": "fresh-" + m["source"], "labels": {site.LABEL: "fresh"}})
        self.assertIn("extra_hosts", services["kafka-connect"])

    def test_site_publishes_one_browser_origin_and_keeps_both_backends_internal(self):
        import sys
        from unittest.mock import patch
        site = self.site
        aliases = ["gateway", "system-backend", "manager-backend"]
        names = (*site.INFRA, *site.INDEPENDENT, *aliases, "monolith", "nginx")
        services = {name: {"image": name, "volumes": [], "command": [],
                           "environment": {"POSTGRES_DB": "addp"}} for name in names}
        services["monolith"]["networks"] = {"site": {"aliases": aliases}}
        with patch.object(sys, "path", [str(SCRIPT.parents[2]), *sys.path]):
            app = site.render(services, {}, "fresh", 28000, site.PRESETS["standard"])["services"]
        self.assertEqual(app["nginx"]["ports"], [{"target": 80, "host_ip": "127.0.0.1", "published": "28000"}])
        for name in ("system-backend", "monolith", "gateway", "postgres"):
            self.assertNotIn("ports", app[name])
            self.assertNotIn("ingress", app[name]["networks"])
        self.assertIn("gateway", app["monolith"]["networks"]["isolated"]["aliases"])
        for name in ("inference-backend", "agent-backend", "copilot-backend", "raster-mosaic-runtime"):
            self.assertNotIn("ports", app[name])
            self.assertEqual(set(app[name]["networks"]), {"isolated"})
            self.assertEqual(app[name]["pull_policy"], "never")
        for name in ("monolith", "manager-backend"):
            self.assertEqual(app[name]["environment"]["RASTER_MOSAIC_RUNTIME_URL"],
                             "http://raster-mosaic-runtime:8291")
        self.assertNotIn("RASTER_MOSAIC_RUNTIME_URL", services["manager-backend"]["environment"])

    def test_site_uses_manager_system_address_and_selected_raster_image(self):
        from unittest.mock import patch
        site = self.site
        doc = {"services": {"manager-backend": {"environment": {"SYSTEM_URL": "http://site-system:8180"}}}}
        with patch.object(site, "output", return_value=json.dumps(doc)):
            services = site.templates(".env", {"REGISTRY": "local/test", "IMAGE_TAG": "arm64"}, ["compose"])
        runtime = services["raster-mosaic-runtime"]
        self.assertEqual(runtime["image"], "local/test/addp-raster-mosaic-runtime:arm64")
        self.assertEqual(runtime["environment"], {"SYSTEM_URL": "http://site-system:8180"})
        self.assertIn("http://127.0.0.1:8291/health", runtime["healthcheck"]["test"][-1])

    def test_site_rejects_orphaned_frontends_and_embedded_module_dependencies(self):
        site = self.site
        services = {"monolith": {"networks": {"site": {"aliases": ["gateway", "system-backend"]}}},
                    "system-frontend": {}, "agent-frontend": {}, "agent-backend": {}, "copilot-backend": {},
                    "onemap-frontend": {}}
        self.assertIn("agent-backend", site.site_members(services))
        self.assertNotIn("onemap-frontend", site.site_members(services))
        for missing in ("reports-frontend", "helper-backend"):
            with self.subTest(missing=missing), self.assertRaisesRegex(SystemExit, missing.split("-")[0]):
                site.site_members({**services, missing: {}})

    def test_offline_load_verifies_only_selected_archives_before_import(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
            images = {"monolith": "base-id", **{k: "cdc-id" for k in site.COMPONENTS["cdc"]}}
            Path("images.json").write_text(json.dumps(images))
            paths = [Path("images.json")]
            for group in ("core", *site.COMPONENTS):
                paths.append(Path(f"images-{group}.tar"))
                paths[-1].write_text(group)
            Path("SHA256SUMS").write_text("".join(f"{site.digest(p)}  {p}\n" for p in paths))
            Path("images-ai.tar").unlink()
            with patch.object(site, "run") as run, patch.object(site, "output", return_value="arm64"), \
                    patch.object(site, "check_archive"):
                site.load_images(("core", "cdc"), check_only=True)
                run.assert_not_called()
                site.load_images(("core", "cdc"))
                self.assertEqual([c.args[-1] for c in run.call_args_list[:-1]],
                                 ["images-cdc.tar", "images-core.tar"])
                self.assertEqual(run.call_args.args[-2:], ("base-id", "cdc-id"))
                run.reset_mock()
                with self.assertRaisesRegex(SystemExit, "Missing site file: images-ai.tar"):
                    site.load_images(("core", "ai"))
                run.assert_not_called()
                Path("images-core.tar").write_text("corrupt")
                with self.assertRaisesRegex(SystemExit, "Checksum mismatch"):
                    site.load_images(("core", "cdc"))
                run.assert_not_called()

    def test_review_existing_transfer_writes(self):
        import asyncio
        from unittest.mock import AsyncMock

        site = self.site
        client = AsyncMock()
        tenant = "42"
        principal = "77"

        def task(key, mode="append", ns="schema"):
            target = {"representation": "native", "data_type": "table",
                      "parent_locator": f"addp://engine/8/path/t%2Feam?type={ns}",
                      "name": "订单", "policy": {"apply_mode": mode}}
            load = ({"mode": "incremental", "change_detection": {"type": "watermark"}}
                    if mode == "upsert" else {"mode": "snapshot"})
            return {"id": key, "tenant_id": 42, "created_by": 99, "config": {
                "runtime": {"boundary": "bounded"}, "target": target, "load": load,
                "source": {"private": "never-print-this"}}}

        tasks = [task(1), task(2, "upsert", "database"), task(3, "replace"), task(4), task(5)]
        tasks[3]["config"]["target"]["override_policy"] = "existing_table_append"
        tasks[4]["config"]["target"]["parent_locator"] = "addp://engine/8/path/a/b?type=schema"
        observed = []

        async def get(url, params):
            if url == "/api/v1/transfer/task-definitions":
                self.assertEqual(params, {"page": 1, "page_size": 100, "runtime_boundary": "bounded"})
                return {"page": 1, "page_size": 100, "total": len(tasks), "items": tasks}
            self.assertEqual(url, "/api/v1/system/engines/8/access_grants")
            self.assertEqual(params["recipient_id"], principal)
            self.assertEqual(params["recipient_type"], "user")
            self.assertEqual(params["effective_write"], "true")
            target = json.loads(params["catalog_path"])
            self.assertEqual(target["engine_id"], 8)
            segments = target["segments"]
            self.assertEqual(segments[1]["name"], "t/eam")
            self.assertEqual(segments[1]["term"], "database" if len(observed) == 1 else "schema")
            observed.append(len(segments))
            if len(segments) == 3:
                self.assertEqual(segments[2], {"kind": "table", "term": "table", "name": "订单"})
            actions = [[], ["insert"], ["drop", "insert"], ["create"]][len(observed)-1]
            rows = [{"recipient_id": principal, "recipient_type": "user", "catalog_path": target,
                     "action": a, "inspection": {"account_id": principal, "catalog_path": target,
                     "reason": "grant", "rule_covered": True, "sources": [
                         {"action": a, "recipient_type": "department", "request_id": "sample"}]}}
                    for a in actions]
            return {"page": 1, "page_size": 100, "total": len(rows), "data": rows}

        client.get.side_effect = get
        report = asyncio.run(site.review_transfer_writes(client, tenant, principal))
        self.assertTrue(report["needs_review"])
        self.assertEqual(observed, [3, 3, 3, 2])
        rows = report["tasks"]
        self.assertEqual([r["missing"] for r in rows[:3]],
                         [{"table": ["insert"]}, {"table": ["update"]}, {"parent": ["insert"]}])
        self.assertEqual([r["status"] for r in rows[3:]], ["unknown", "unknown"])
        self.assertNotIn("never-print-this", json.dumps(report))
        self.assertFalse(client.post.called)

        tasks[:] = [task(1)]
        observed[:] = [3]
        tasks[0]["config"]["target"]["parent_locator"] = "addp://engine/8/path/t%2Feam?type=database"
        covered = asyncio.run(site.review_transfer_writes(client, tenant, principal))
        self.assertFalse(covered["needs_review"])
        self.assertEqual(covered["tasks"][0]["status"], "covered")

    def test_review_incomplete_or_mismatched_evidence(self):
        import asyncio
        from unittest.mock import AsyncMock

        site = self.site
        client = AsyncMock()
        task = {"id": 1, "tenant_id": 1, "config": {
            "runtime": {"boundary": "bounded"}, "load": {"mode": "snapshot"},
            "target": {"representation": "native", "data_type": "table", "name": "t",
                       "parent_locator": "addp://engine/1/path/public?type=schema",
                       "policy": {"apply_mode": "append"}}}}
        page = {"total": 1, "page": 1, "page_size": 100, "items": [task]}
        for observation in (RuntimeError(), {"total": 1, "page": 1, "page_size": 100, "data": []},
                            {"total": 1, "page": 1, "page_size": 100, "data": [
                                {"recipient_type": "user", "recipient_id": "999", "action": "insert", "inspection": {}}]}):
            client.get.side_effect = [page, observation]
            report = asyncio.run(site.review_transfer_writes(client, "1", "2"))
            self.assertTrue(report["needs_review"])
            self.assertEqual(report["tasks"][0]["status"], "unknown")
        for first in (dict(page, total=2), dict(page, items=[dict(task, tenant_id=2)]),
                      dict(page, total=2, items=[task, task])):
            client.get.side_effect = [first]
            with self.assertRaises(ValueError):
                asyncio.run(site.review_transfer_writes(client, "1", "2"))
        first = dict(page, total=101, items=[dict(task, id=i, config={}) for i in range(1, 101)])
        client.get.side_effect = [first, dict(page, page=2, total=101, items=[dict(task, id=101, config={})])]
        self.assertEqual(len(asyncio.run(site.review_transfer_writes(client, "1", "2"))["tasks"]), 101)

    def test_cdc_resume_checks_visible_engines_once_and_keeps_paused(self):
        import asyncio
        from datetime import datetime, timedelta, timezone
        from unittest.mock import AsyncMock
        now = datetime.now(timezone.utc)
        times = dict(sampled_at=(now-timedelta(seconds=2)).isoformat(),
                     expires_at=(now+timedelta(seconds=25)).isoformat())
        capture = dict(generation=1, status="running", connector_status="RUNNING", source_status="ONLINE",
                       health_observation=dict(times, state="healthy"),
                       buffer_observation=dict(times, status="available", recovery_state="available",
                                               earliest_offset="0", latest_offset="14", committed_offset="10", lag_offsets="4"))
        config = dict(source=dict(locator="addp://engine/2/path/db/orders?type=table&item_id=3"),
                      target=dict(parent_locator="addp://engine/3/path/public?type=schema&node_id=7"))
        task = dict(id=1, tenant_id=8, status="idle", desired_state="paused", config=config, capture=capture)
        source = dict(id=2, lifecycle_state="active", connection_status="online", name="sensitive")
        target = dict(source, id=3)
        def check(engines, *tasks):
            client = AsyncMock()
            client.get.side_effect = [dict(page=1, page_size=100, total=len(tasks), items=list(tasks)), engines]
            result = asyncio.run(self.site.diagnose_cdc(client, "8", 0, check_resume=True))
            self.assertNotIn("sensitive", json.dumps(result))
            self.assertNotIn("addp://", json.dumps(result))
            return result, client.get
        report, get = check([source, target], task, dict(task, id=2))
        self.assertEqual(report["paused_tasks"], 2)
        self.assertEqual(get.await_count, 2)
        get.assert_awaited_with("/api/v1/meta/engines", params={})
        self.assertFalse(report["needs_review"])
        for row in report["tasks"]:
            self.assertEqual((row["consumption"], row["committed_offset"], row["resume_check"]),
                             ("paused", "10", "passed"))
        for engines, field, state in (
                ([source, dict(target, connection_status="offline")], "target_engine", "offline"),
                ([dict(source, connection_status="checking"), target], "source_engine", "checking"),
                ([dict(source, lifecycle_state="deleting"), target], "source_engine", "unknown"),
                ([source], "target_engine", "unknown"), ([source, target, target], "target_engine", "unknown"),
                ([source, dict(target, id=True)], "target_engine", "unknown"),
                ({"data": [source, target]}, "target_engine", "unknown"),
                (RuntimeError("sensitive"), "target_engine", "unknown")):
            result, _ = check(engines, task)
            row = result["tasks"][0]
            self.assertTrue(result["needs_review"])
            self.assertEqual((row[field], row["capture"], row["resume_check"]), (state, "healthy", "blocked"))
        for change in (dict(status="blocked"), dict(status="running"), dict(config=None),
                       dict(config=dict(config, source={"locator": "addp://engine/2/path/bad?type=table"})),
                       dict(cdc_buffer_loss={"generation": 1}),
                       dict(capture=dict(capture, buffer_observation=None)),
                       dict(capture=dict(capture, buffer_observation=dict(capture["buffer_observation"],
                                                                         expires_at=now.isoformat()))),
                       dict(capture=dict(capture, buffer_observation=dict(capture["buffer_observation"],
                                                                         recovery_state="lost"))),
                       dict(capture=dict(capture, source_status="OFFLINE"))):
            result, _ = check([source, target], dict(task, **change))
            self.assertEqual(result["tasks"][0]["resume_check"], "blocked")
            self.assertTrue(result["needs_review"])
        for tasks in ([], [dict(task, desired_state="stopped", capture=None)]):
            report, get = check(None, *tasks)
            self.assertEqual(report["paused_tasks"], 0)
            self.assertTrue(report["needs_review"])
            self.assertEqual(get.await_count, 1)

    def test_cdc_diagnostic_distinguishes_capture_consumption_and_stale_samples(self):
        import asyncio
        from datetime import datetime, timedelta, timezone
        from unittest.mock import AsyncMock
        site = self.site
        now = datetime.now(timezone.utc)
        times = dict(sampled_at=(now - timedelta(seconds=2)).isoformat(),
                     expires_at=(now + timedelta(seconds=25)).isoformat())
        sample = dict(times, status="available", recovery_state="available", earliest_offset="1",
                      latest_offset="11", committed_offset="9", lag_offsets="2")
        health = dict(times, state="healthy")
        capture = dict(generation=1, status="running", connector_status="RUNNING", source_status="ONLINE",
                       health_observation=health, buffer_observation=sample)
        task = dict(id=7, tenant_id=2, desired_state="running", capture=capture, config="private")
        def snapshot(**changes):
            return site.cdc_task_health(dict(task, capture=dict(capture, **changes)), now)

        self.assertEqual(snapshot()["capture"], "healthy")
        self.assertEqual(snapshot(source_status="OFFLINE")["capture"], "source_offline")
        for reason in ("connector_not_running", "task_not_running", "source_disconnected", "private"):
            result = snapshot(health_observation=dict(times, state="failed", reason=reason))
            self.assertEqual(result["capture"], reason if reason != "private" else "failed")
            self.assertEqual(result["consumption"], "backlog")
        for change in (dict(lag_offsets="1"), dict(committed_offset="11.0"), dict(earliest_offset="10"),
                       dict(expires_at=now.isoformat()), dict(sampled_at="invalid"), dict(status="unavailable")):
            self.assertEqual(snapshot(buffer_observation=dict(sample, **change))["consumption"], "unknown")
        self.assertEqual(snapshot(buffer_observation=dict(sample, recovery_state="lost"))["consumption"], "position_lost")
        self.assertEqual(snapshot(health_observation=dict(health, expires_at=now.isoformat()))["capture"], "unknown")
        self.assertEqual(snapshot(buffer_observation=dict(sample, lag_offsets="0", latest_offset="9"))["consumption"], "caught_up")
        self.assertEqual(site.cdc_task_health(dict(task, status="blocked"), now)["consumption"], "blocked")
        self.assertEqual(site.cdc_task_health(dict(task, desired_state="stopped", capture=None), now)["capture"], "inactive")

        client = AsyncMock()
        def page(row):
            return dict(page=1, page_size=100, total=1, items=[row])

        for buffer, review in ((sample, False), (None, True)):
            client.get.return_value = page(dict(task, desired_state="paused", capture=dict(capture, buffer_observation=buffer)))
            report = asyncio.run(site.diagnose_cdc(client, "2", 20))
            self.assertEqual(report["needs_review"], review)
            self.assertEqual(report["tasks"][0]["consumption"], "paused")
            self.assertNotIn("private", json.dumps(report))
        self.assertEqual(client.get.await_count, 2)
        client.get.assert_awaited_with("/api/v1/transfer/task-definitions", params={
            "runtime_boundary": "continuous", "change_detection": "cdc", "page": 1, "page_size": 100})
        client.get.return_value = page(dict(task, tenant_id=3))
        with self.assertRaises(ValueError):
            asyncio.run(site.diagnose_cdc(client, "2", 0))

        client.get.reset_mock()
        client.get.return_value = page(dict(task, tenant_id=3, desired_state="paused"))
        with self.assertRaises(ValueError):
            asyncio.run(site.diagnose_cdc(client, "2", 0, check_resume=True))
        client.get.assert_awaited_once()

        newer = dict(sample, sampled_at=now.isoformat())
        for buf, generation, expected in ((sample, 1, "unknown"), (newer, 2, "unknown"), (newer, 1, "no_progress"),
                                          (dict(newer, committed_offset="8", lag_offsets="3"), 1, "unknown"),
                                          (dict(newer, committed_offset="10", lag_offsets="1"), 1, "progressing")):
            updated = dict(capture, generation=generation, buffer_observation=buf)
            client.get.side_effect = [page(task), page(dict(task, capture=updated))]
            with patch.object(site.asyncio, "sleep", new_callable=AsyncMock) as wait:
                report = asyncio.run(site.diagnose_cdc(client, "2", 20))
                wait.assert_awaited_once_with(20)
            self.assertEqual(report["tasks"][0]["consumption"], expected)
            self.assertEqual(report["needs_review"], expected != "progressing")

    def test_review_uses_current_cli_tenant_without_injecting_secrets(self):
        import asyncio
        import contextlib
        import io
        from types import SimpleNamespace
        from unittest.mock import AsyncMock, MagicMock

        args = SimpleNamespace(base_url="https://example.org/", tenant="2", principal="62")
        refresh = AsyncMock(return_value="private-access-material")
        resolve = AsyncMock(return_value=SimpleNamespace(
            context_type="tenant", principal_type="user", tenant_id=3))
        get = AsyncMock(return_value={"page": 1, "page_size": 100, "total": 0, "items": []})

        class Client:
            def __init__(self, *, base_url, user_token):
                if base_url != "https://example.org" or user_token != refresh.return_value:
                    raise ValueError

            async def __aenter__(self):
                return self

            async def __aexit__(self, *exc):
                pass

            async def get(self, *a, **kw):
                return await get(*a, **kw)

        modules = {"addp_common": MagicMock(), "addp_common.client": SimpleNamespace(BaseClient=Client),
                   "addp_common.oauth": SimpleNamespace(refresh_access_token=refresh),
                   "addp_common.auth": SimpleNamespace(resolve_authorization_context=resolve),
                   "httpx": SimpleNamespace(HTTPError=OSError)}
        out = io.StringIO()
        with patch.dict(sys.modules, modules), contextlib.redirect_stdout(out):
            for url in ("http://example.org", "https://user@example.org", "https://example.org/?secret=1"):
                with self.assertRaises(SystemExit):
                    asyncio.run(self.site.review_writes(SimpleNamespace(base_url=url, tenant="2", principal="62")))
            refresh.assert_not_called()
            with self.assertRaisesRegex(SystemExit, "指定租户"):
                asyncio.run(self.site.review_writes(args))
            with self.assertRaisesRegex(SystemExit, "指定租户"):
                asyncio.run(self.site.tenant_diagnostic(args, self.site.diagnose_cdc, 0))
            get.assert_not_called()
            resolve.return_value.tenant_id = 2
            asyncio.run(self.site.review_writes(args))
            refresh.assert_awaited_with("https://example.org")
            resolve.assert_awaited_with("https://example.org", refresh.return_value)
            self.assertEqual(json.loads(out.getvalue())["tasks"], [])
            out.seek(0)
            out.truncate()
            asyncio.run(self.site.tenant_diagnostic(args, self.site.diagnose_cdc, 0))
            self.assertEqual(json.loads(out.getvalue()), {"tasks": [], "tenant_id": "2", "needs_review": False})
            get.side_effect = OSError("private-access-material")
            with self.assertRaisesRegex(SystemExit, "核对未完成"):
                asyncio.run(self.site.tenant_diagnostic(args, self.site.diagnose_cdc, 0))
            with self.assertRaisesRegex(SystemExit, "核对未完成") as err:
                asyncio.run(self.site.review_writes(args))
            self.assertNotIn(refresh.return_value, str(err.exception) + out.getvalue())

    def test_upgrade_requires_explicit_ancestor_and_matching_architecture(self):
        from unittest.mock import patch
        site = self.site
        with patch.dict(os.environ, {"UPGRADE_FROM": "v1"}), patch.object(site, "output", return_value="old"), \
                patch.object(site, "run") as run:
            self.assertEqual(site.upgrade_sources("new"), ["old"])
            run.assert_called_once_with("git", "merge-base", "--is-ancestor", "old", "new")
            with self.assertRaises(SystemExit):
                site.upgrade_sources("old")
        source = dict(schema="addp.monolith-release/v1", source_commit="old", platform="linux/arm64")
        target = dict(source, source_commit="new", version="v2", upgrade_from=["old"])
        site.check_upgrade_identity(source, target)
        for bad in (dict(source, platform="linux/amd64"), dict(source, source_commit="other"),
                    dict(source, version="v2"), target):
            with self.assertRaises(SystemExit):
                site.check_upgrade_identity(bad, target)

    def test_upgrade_requires_installed_components_and_original_publishers(self):
        site = self.site
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            publishers = root / "state/publishers"
            publishers.mkdir(parents=True)
            images = dict.fromkeys([*site.INFRA, "system-backend", "gateway", *site.COMPONENTS["ai"]])
            for name in ("system", "gateway", "inference", "copilot"):
                (publishers / name).write_text("original")
            with self.assertRaisesRegex(SystemExit, "组件清单"):
                site.check_upgrade_services(root, images, images, ("core",))
            with self.assertRaisesRegex(SystemExit, "发布凭据 agent-backend"):
                site.check_upgrade_services(root, images, images, ("core", "ai"))
            (publishers / "agent").write_text("original")
            site.check_upgrade_services(root, images, images, ("core", "ai"))

    def test_upgrade_only_retires_ephemeral_search_and_keeps_distinct_credentials(self):
        from copy import deepcopy
        site = self.site
        root = Path("/site")
        search = {site.SEARCH_SECRET: "search", site.SEARCH_ENDPOINT[0]: site.SEARCH_CACHE,
                  site.SEARCH_ENDPOINT[1]: "6379", "REDIS_HOST": "redis", "REDIS_PORT": "6379"}
        services = {
            site.SEARCH_CACHE: {"image": "cache", "command": ["sh", "/addp/manager-search-redis.sh"],
                "tmpfs": ["/data"], "environment": {site.SEARCH_SECRET: "search"},
                "volumes": [{"type": "bind", "read_only": True,
                             "source": str(root / "scripts/infra/manager-search-redis.sh")}]},
            "redis": {"environment": {"REDIS_PASSWORD": "platform", "DEVELOP_ADMISSION_REDIS_PASSWORD": "develop"},
                "command": ["sh", "/addp/redis-authentication.sh", "infra"],
                "volumes": [{"type": "volume", "source": "original", "target": "/data"},
                            {"type": "bind", "read_only": True, "source": str(root / site.REDIS_AUTH),
                             "target": "/addp/redis-authentication.sh"}]},
            "monolith": {"environment": dict(search)}, "manager-backend": {"environment": dict(search)},
            "transfer-bounded-worker": {"environment": {"REDIS_HOST": "redis", "POSTGRES_DB": "keep"}},
            "meta-backend": {"environment": {"REDIS_HOST": "redis"}},
        }
        previous = {site.SEARCH_CACHE: "cache"}
        for scenario in ("persistent", "shared", "mismatch", "other_endpoint", "missing_volume"):
            candidate = deepcopy(services)
            if scenario == "persistent":
                candidate[site.SEARCH_CACHE]["volumes"].append({"type": "volume"})
            elif scenario == "shared":
                candidate["redis"]["environment"]["REDIS_PASSWORD"] = "search"
            elif scenario == "mismatch":
                candidate["monolith"]["environment"][site.SEARCH_SECRET] = "other"
            elif scenario == "other_endpoint":
                candidate["manager-backend"]["environment"]["REDIS_HOST"] = "other"
            else:
                candidate["redis"]["volumes"].pop(0)
            with self.subTest(scenario=scenario), self.assertRaises(SystemExit):
                site.merge_search_cache(root, candidate, previous)
            self.assertIn(site.SEARCH_CACHE, candidate)
        changed = site.merge_search_cache(root, services, previous)
        self.assertEqual(changed, {"redis", "monolith", "manager-backend", "transfer-bounded-worker"})
        self.assertNotIn(site.SEARCH_CACHE, services)
        self.assertEqual(services["redis"]["volumes"][0]["source"], "original")
        self.assertEqual(services["redis"]["environment"], {"REDIS_PASSWORD": "platform",
            "DEVELOP_ADMISSION_REDIS_PASSWORD": "develop", site.SEARCH_SECRET: "search"})
        for name in ("monolith", "manager-backend"):
            self.assertEqual(services[name]["environment"], {site.SEARCH_SECRET: "search",
                "REDIS_HOST": "redis", "REDIS_PORT": "6379"})
        self.assertEqual(services["meta-backend"]["environment"]["REDIS_HOST"], "redis")
        self.assertEqual(services["transfer-bounded-worker"]["environment"], {"POSTGRES_DB": "keep"})

    def test_retire_checks_real_mounts_and_removes_only_owned_container_and_endpoint(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        container = {"name": "/example-manager-search-redis", "running": False, "tmpfs": {"/data": ""},
                     "mounts": [{"Type": "bind", "Destination": "/addp/manager-search-redis.sh", "RW": False}]}
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch.object(site, "run") as run, \
                patch.object(site, "output") as output:
            site.STATE.mkdir()
            keep = b"MANAGER_SEARCH_REDIS_PASSWORD=original\nREDIS_HOST=localhost\n"
            for item in (".env", ".env.example"):
                (site.STATE / item).write_bytes(keep + b"MANAGER_SEARCH_REDIS_HOST=x\nMANAGER_SEARCH_REDIS_PORT=1\n")
            for update in ({"running": True}, {"name": "/foreign"}, {"tmpfs": {}}, {"mounts": []}):
                output.side_effect = ["owned", json.dumps({**container, **update})]
                with self.assertRaises(SystemExit):
                    site.retire_search_cache("example")
                run.assert_not_called()
            output.side_effect = ["owned", json.dumps(container)]
            site.retire_search_cache("example")
            self.assertIn("label=com.docker.compose.project=example", output.call_args_list[-2].args)
            run.assert_called_once_with("docker", "rm", "owned", stdout=subprocess.DEVNULL)
            for item in (".env", ".env.example"):
                self.assertEqual((site.STATE / item).read_bytes(), keep)

    def test_upgrade_optional_defaults_do_not_provision_inference(self):
        site = self.site
        previous = "5a03d775df3d389d6cc5f442d93b25206c543d9d709413f9b0ed071836a4cef4"
        current = "0213b5fb7ef6e5916435193b88e91c85a647701cfd0c68c2872e5305bec5f504"
        inference = "b6241dcf5615d8472bf9a203f6685d4e2972f15054abc9337d390ce11bc37370"
        clarified = "c41d7afc6cff78190e4258bef2dd77cc6719ca8dd2f7efb77451ada8783317ac"
        workers = "f3b6a93335ed982a8f8cae02e13595b08610e978fc5f334f92371057c5d3664c"
        for pair, expected in [((previous, current), "optional_defaults"), ((inference, previous), "inference"),
                               ((previous, clarified), "optional_defaults"), ((current, clarified), "optional_defaults"),
                               ((previous, workers), "optional_defaults"), ((current, workers), "optional_defaults"),
                               ((clarified, workers), "optional_defaults"), ((workers, workers), None)]:
            with self.subTest(pair=pair), patch.object(site, "template_fingerprint", side_effect=pair):
                self.assertEqual(site.runtime_transition(Path("old"), {}), expected)
        for pair in [(current, previous), (inference, current), (previous, "unknown"), (clarified, previous),
                     (clarified, current), (inference, clarified), ("unknown", clarified), (current, "unknown"),
                     (inference, workers), ("unknown", workers), (workers, "unknown"),
                     (workers, previous), (workers, current), (workers, clarified)]:
            with patch.object(site, "template_fingerprint", side_effect=pair), self.assertRaisesRegex(SystemExit, "未核准"):
                site.runtime_transition(Path("old"), {})

    def test_upgrade_rejects_unaudited_runtime_templates(self):
        from contextlib import chdir
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
            old = Path("old")
            old.mkdir()
            for name in site.RUNTIME_TEMPLATES:
                Path(name).write_text("unchanged")
                (old / name).write_text("unchanged")
            sums = {k: site.digest(old / k) for k in site.RUNTIME_TEMPLATES}
            self.assertFalse(site.runtime_transition(old, sums))
            Path(".env.example").write_text("unchanged\n# unexpected comment\n")
            with self.assertRaisesRegex(SystemExit, "未核准"):
                site.runtime_transition(old, sums)
            Path(".env.example").write_text("unchanged")
            Path("docker-compose.yml").write_text("unexpected")
            with self.assertRaisesRegex(SystemExit, "未核准"):
                site.runtime_transition(old, sums)
            (old / "docker-compose.yml").write_text("unexpected")
            with self.assertRaisesRegex(SystemExit, "原站点文件变化"):
                site.runtime_transition(old, sums)

    def test_upgrade_inference_preserves_site_settings_and_optional_services(self):
        site = self.site
        def fixtures():
            template = {site.OBSERVER_KEY: "${LOG_OBSERVER_SERVICE_CLIENT_SECRET}"}
            contract = {"services": {"monolith": {"environment": template}}}
            services = {k: {"environment": {site.OBSERVER_KEY: "", "ADDP_INFRA_OBJECTSTORE_PROVIDER": "minio",
                                             "ADDP_PLATFORM_ADMIN_MODE": "simple"}}
                        for k in ("monolith", "system-backend")}
            return services, contract
        for ai in (False, True):
            services, contract = fixtures()
            if ai:
                services["inference-backend"] = {"environment": {}}
            self.assertEqual(site.adapt_inference(services, contract), set(services))
            self.assertEqual(contract["services"]["monolith"]["environment"],
                             {site.WORKFLOW_KEY: "${AI_WORKFLOW_SERVICE_CLIENT_SECRET:-}"})
            for name in ("monolith", "system-backend"):
                self.assertEqual(services[name]["environment"], {
                    site.WORKFLOW_KEY: "", "ADDP_INFRA_OBJECTSTORE_PROVIDER": "minio",
                    "ADDP_PLATFORM_ADMIN_MODE": "simple"})
            if ai:
                self.assertEqual(services["inference-backend"]["environment"],
                                 {"DEVELOP_URL": "http://develop-backend:8185"})
            else:
                self.assertNotIn("inference-backend", services)
        for key, value in (("ADDP_INFRA_OBJECTSTORE_BINDINGS", "standard=inference"),
                           ("ADDP_INFRA_OBJECTSTORE_PROVIDER", "rustfs"), (site.WORKFLOW_KEY, "custom")):
            services, contract = fixtures()
            services["monolith"]["environment"][key] = value
            with self.assertRaises(SystemExit):
                site.adapt_inference(services, contract)
        services, contract = fixtures()
        services["inference-backend"] = {"environment": {"DEVELOP_URL": "custom"}}
        with self.assertRaisesRegex(SystemExit, "已自定义"):
            site.adapt_inference(services, contract)

    def test_connect_backup_requires_stopped_exclusive_container_and_exact_mounts(self):
        import copy
        site = self.site
        paths = ["/kafka/config", "/kafka/data", "/kafka/logs"]
        names = [char * 64 for char in "abc"]
        service = {"container_name": "test-kafka-connect", "image": "pinned", "volumes": []}
        stack = {"name": "test", "x-addp-components": ["cdc"], "services": {"kafka-connect": service}}
        info = {"id": "original", "name": "/test-kafka-connect", "status": "exited", "image": "pinned",
                "labels": {site.LABEL: "test", "com.docker.compose.project": "test",
                           "com.docker.compose.service": "kafka-connect"},
                "mounts": [{"Name": n, "Destination": p, "RW": True, "Type": "volume", "Driver": "local"}
                           for n, p in zip(names, paths)]}
        volumes = [{"Name": n, "Labels": {"com.docker.volume.anonymous": ""}, "Options": None,
                    "Driver": "local"} for n in names]

        def inspect(*args):
            if args[1] == "inspect":
                return json.dumps(info)
            if args[1] == "volume":
                return json.dumps(volumes)
            if args[1] == "ps" and args[-1].startswith("volume="):
                return "original"
            return ""

        with patch.object(site, "output", side_effect=inspect), patch.object(site, "check_volumes",
                return_value=["test-redpanda"]):
            self.assertEqual(site.stopped_volumes(stack), ["test-redpanda", *names])
            for update in ({"status": "running"}, {"image": "other"}, {"labels": {}},
                           {"mounts": info["mounts"][:-1]}, {"mounts": info["mounts"] * 2}):
                with patch.dict(info, update), self.assertRaises(SystemExit):
                    site.stopped_volumes(stack)
            for update in ({"Driver": "nfs"}, {"Labels": {}}, {"Options": {"device": "/tmp"}}):
                with patch.dict(volumes[0], update), self.assertRaises(SystemExit):
                    site.stopped_volumes(stack)
            with patch.object(site, "output", side_effect=[json.dumps(info), json.dumps(volumes), "original\nother"]), \
                    self.assertRaisesRegex(SystemExit, "独占"):
                site.connect_mounts(stack)
            with tempfile.TemporaryDirectory() as tmp:
                backup = Path(tmp)
                record = backup / "connect.json"
                record.write_text(json.dumps(site.connect_mounts(stack)))
                (backup / "SHA256SUMS").write_text(f"{site.digest(record)}  connect.json\n")
                self.assertEqual(site.check_connect_backup(backup, stack), "original")
                swapped = copy.deepcopy(info["mounts"])
                swapped[0]["Name"], swapped[1]["Name"] = swapped[1]["Name"], swapped[0]["Name"]
                with patch.dict(info, mounts=swapped), self.assertRaisesRegex(SystemExit, "挂载"):
                    site.check_connect_backup(backup, stack)
                record.write_text("{}")
                with self.assertRaisesRegex(SystemExit, "校验"):
                    site.check_connect_backup(backup, stack)

            stack["volumes"] = {}
            for path, mount in zip(paths, info["mounts"]):
                key = "kafka-connect-" + path.split("/")[-1]
                mount["Name"] = "test-" + key
                stack["volumes"][key] = {"name": mount["Name"]}
                service["volumes"].append({"type": "volume", "source": key, "target": path})
            self.assertFalse(site.connect_mounts(stack)["anonymous"])
            with patch.dict(info["mounts"][0], Name="other"), self.assertRaisesRegex(SystemExit, "具名卷"):
                site.connect_mounts(stack)

    def test_connect_heap_transition_pins_volumes_and_records_only_its_replacement(self):
        from contextlib import chdir
        site = self.site
        old, new = "-Xms512m -Xmx512m", "-Xms512m -Xmx1024m"
        custom = {"HEAP_OPTS": "-Xms128m -Xmx2g"}
        self.assertFalse(site.adapt_connect_heap(custom))
        self.assertEqual(custom["HEAP_OPTS"], "-Xms128m -Xmx2g")
        self.assertFalse(site.adapt_connect_heap({}))
        for anonymous in (True, False):
            with self.subTest(anonymous=anonymous), tempfile.TemporaryDirectory() as tmp, chdir(tmp):
                site.STATE.mkdir()
                marker = site.STATE / "upgrade-pending"
                marker.write_text('{"backup":"keep"}')
                env = {"HEAP_OPTS": old}
                stack = {"services": {"kafka-connect": {"environment": env, "volumes": []}}, "volumes": {}}
                mounts = dict(zip(site.CONNECT_PATHS, [c * 64 for c in "abc"]))
                actual = {"container": "before", "mounts": mounts, "anonymous": anonymous}
                record = Path("connect.json")
                record.write_text(json.dumps(actual))
                Path("SHA256SUMS").write_text(f"{site.digest(record)}  connect.json\n")
                self.assertTrue(site.adapt_connect_heap(env))
                self.assertEqual(env["HEAP_OPTS"], new)
                self.assertFalse(site.adapt_connect_heap(env))

                def create(*args):
                    self.assertEqual(args[-5:], ("up", "--no-start", "--no-deps", "--force-recreate", "kafka-connect"))
                    model = json.loads(Path(args[args.index("-f") + 1]).read_text())
                    service = model["services"]["kafka-connect"]
                    self.assertEqual(service["environment"], env)
                    if anonymous:
                        self.assertEqual({m["target"]: model["volumes"][m["source"]]["name"]
                                          for m in service["volumes"]}, mounts)
                        self.assertTrue(all(v["external"] for v in model["volumes"].values()))
                    else:
                        self.assertEqual(model, stack)
                    actual["container"] = "after" if env["HEAP_OPTS"] == new else "restored"

                with patch.object(site, "output", side_effect=lambda *args: "HEAP_OPTS=" + (new if args[-1] == "after" else old)), \
                        patch.object(site, "connect_mounts", side_effect=lambda _: dict(actual)), \
                        patch.object(site, "run", side_effect=create):
                    with patch.object(site, "output", return_value="HEAP_OPTS=-Xmx2g"), self.assertRaisesRegex(SystemExit, "堆参数"):
                        site.replace_connect(Path("."), stack)
                    self.assertEqual(actual["container"], "before")
                    site.replace_connect(Path("."), stack)
                    self.assertEqual(stack["volumes"], {})
                    self.assertEqual(site.check_connect_backup(Path("."), stack), "after")
                    for change in ({"container": "foreign"}, {"mounts": {}}, {"anonymous": not anonymous}):
                        with patch.dict(actual, change), self.assertRaisesRegex(SystemExit, "挂载"):
                            site.check_connect_backup(Path("."), stack)
                    env["HEAP_OPTS"] = old
                    site.replace_connect(Path("."), stack)
                    self.assertEqual(site.check_connect_backup(Path("."), stack), "restored")
                    self.assertEqual(json.loads(marker.read_text())["backup"], "keep")

    def test_restore_keeps_only_pinned_connect_and_verifies_all_volume_roots(self):
        site = self.site
        stack = {"name": "test", "x-addp-components": ["cdc"], "services": {"postgres": {"image": "pg"}}}
        names = ["test-redpanda", *[c * 64 for c in "abc"]]
        with tempfile.TemporaryDirectory() as tmp, patch.object(site, "stopped_volumes", return_value=names), \
                patch.object(site, "check_connect_backup", return_value="keep"), \
                patch.object(site, "output", return_value="old keep changed"), patch.object(site, "run") as run:
            (Path(tmp) / "volumes.tar").touch()
            site.restore_volumes(Path(tmp), stack, names)
            self.assertEqual(run.call_args_list[0].args, ("docker", "rm", "old", "changed"))
            self.assertEqual(len(run.call_args_list), 3)
            for call in run.call_args_list[1:]:
                for name in names:
                    self.assertIn("./" + name, call.args)
                    self.assertIn(f"type=volume,src={name},dst=/snapshot/{name},volume-nocopy", call.args)

    def test_upgrade_rejects_running_engine_and_foreign_volumes(self):
        from unittest.mock import patch
        site = self.site
        stack = {"name": "test", "volumes": {"data": {"name": "test-data"}}}
        with patch.object(site, "output", return_value="running"), self.assertRaisesRegex(SystemExit, "先停止"):
            site.stopped_volumes(stack)
        volume = {"Driver": "local", "Options": None, "Labels": {
            site.LABEL: "test", "com.docker.compose.project": "test"}}
        with patch.object(site, "output", side_effect=["", json.dumps([volume])]):
            self.assertEqual(site.stopped_volumes(stack), ["test-data"])
        for update in ({"Driver": "nfs"}, {"Labels": {}}, {"Options": {"device": "/tmp"}}):
            with patch.object(site, "output", side_effect=["", json.dumps([{**volume, **update}])]), \
                    self.assertRaisesRegex(SystemExit, "归属"):
                site.stopped_volumes(stack)

    def test_upgrade_check_and_failed_backup_leave_original_site_untouched(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
            root = Path("old").resolve()
            (root / "state").mkdir(parents=True)
            (root / "images.json").touch()
            (root / "state/engine").write_text("original")
            (root / "state/stack.json").write_text('{"name":"example"}')
            new = Path("new")
            new.mkdir()
            with chdir(new), patch.object(site, "check_owner"), patch.object(site, "upgrade_plan",
                    return_value=(("core",), ["example-data"], ["monolith"], False)), \
                    patch.object(site, "stopped_volumes", return_value=["example-data"]), \
                    patch.object(site, "load_images") as load, patch.object(site, "migrate") as migrate, \
                    patch.object(site, "backup_site", side_effect=OSError("disk full")) as backup:
                with self.assertRaisesRegex(SystemExit, "引擎"):
                    site.upgrade_site(root, "other", {}, False)
                site.upgrade_site(root, "original", {}, True)
                load.assert_not_called()
                backup.assert_not_called()
                with self.assertRaisesRegex(OSError, "disk full"):
                    site.upgrade_site(root, "original", {}, False)
                migrate.assert_not_called()
                self.assertFalse(site.STATE.exists())
                self.assertEqual((root / site.STACK).read_text(), '{"name":"example"}')

    def test_upgrade_migration_failure_blocks_start_and_preserves_backup(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
            root = Path("original").resolve()
            (root / site.STATE).mkdir(parents=True)
            (root / "images.json").write_text("original")
            (root / "RELEASE.SHA256SUMS").write_text("original checksum")
            (root / site.STATE / "engine").write_text("engine")
            (root / site.STACK).write_text('{"name":"example"}')
            Path("new").mkdir()
            Path("new/images.json").write_text("new")
            with chdir("new"), patch.object(site, "check_owner"), patch.object(site, "upgrade_plan",
                    return_value=(("core",), ["example-data"], ["monolith"], False)), \
                    patch.object(site, "stopped_volumes", return_value=["example-data"]), \
                    patch.object(site, "load_images"), patch.object(site, "backup_site",
                        side_effect=lambda *a: (a[-1] / "SHA256SUMS").write_text("backup checksum")), \
                    patch.object(site, "COMPOSE", list(site.COMPOSE)), patch.object(site, "run") as run, \
                    patch.object(site, "migrate", side_effect=RuntimeError("migration failed")), \
                    patch.object(site, "publish_modules") as publish, patch.object(site, "switch") as switch:
                with self.assertRaisesRegex(RuntimeError, "migration failed"):
                    site.upgrade_site(root, "engine", {}, False)
                publish.assert_not_called()
                run.assert_called_with(*site.COMPOSE, "stop", "-t", "45")
                pending = json.loads((site.STATE / "upgrade-pending").read_text())
                backup = Path(pending["backup"])
                self.assertEqual(pending["checksum"], site.digest(backup / "SHA256SUMS"))
                self.assertEqual(pending["release"], site.digest(backup / "release/RELEASE.SHA256SUMS"))
                self.assertEqual((backup / "release/images.json").read_text(), "original")
                self.assertEqual((root / "images.json").read_text(), "new")
                with patch.object(site.sys, "argv", ["addp", "monolith"]), patch.object(site, "output",
                        return_value="engine"), patch.dict(os.environ, {"DOCKER_HOST": "unix:///test",
                        "DOCKER_CONTEXT": ""}), patch.object(site.sys, "path", list(site.sys.path)), \
                        self.assertRaisesRegex(SystemExit, "上次升级未完成"):
                    site.main()
                switch.assert_not_called()

    def test_restore_rejects_missing_foreign_and_changed_backups_before_mutation(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp), patch.object(site, "restore_volumes") as restore:
            backup = Path("old.backup-example").resolve()
            backup.mkdir()
            Path("old/state").mkdir(parents=True)
            with chdir("old"):
                with self.assertRaisesRegex(SystemExit, "未完成"):
                    site.restore_site(backup, "engine", False)
                marker = site.STATE / "upgrade-pending"
                marker.write_text(json.dumps({"backup": str(backup), "checksum": "other"}))
                (backup / "SHA256SUMS").write_text("different")
                with self.assertRaisesRegex(SystemExit, "不属于"):
                    site.restore_site(Path(tmp), "engine", False)
                with self.assertRaisesRegex(SystemExit, "清单"):
                    site.restore_site(backup, "engine", False)
                (backup / "SHA256SUMS").write_text("invalid  state.tar\n")
                (backup / "state.tar").write_bytes(b"broken")
                marker.write_text(json.dumps({"backup": str(backup), "checksum": site.digest(backup / "SHA256SUMS")}))
                with self.assertRaisesRegex(SystemExit, "校验失败"):
                    site.restore_site(backup, "engine", False)
                restore.assert_not_called()

    def test_restore_checks_volume_boundaries_and_state_has_no_links(self):
        site = self.site
        root = tarfile.TarInfo("./data")
        root.type = tarfile.DIRTYPE
        link = tarfile.TarInfo("./data/data")
        link.type = tarfile.SYMTYPE
        link.linkname = "/var/lib/falkordb/data"
        site.check_snapshot([root, link], {"data"})
        for extra in ("./data/data/file", "./data/../other", "/data/file", "./foreign/file", "./data"):
            with self.subTest(extra=extra), self.assertRaises(SystemExit):
                site.check_snapshot([root, link, tarfile.TarInfo(extra)], {"data"})
        with self.assertRaises(SystemExit):
            site.check_snapshot([root, link], {"data"}, state=True)
        with self.assertRaises(SystemExit):
            site.check_snapshot([root], {"data", "missing"})

    def test_upgrade_port_ignores_closed_connections_but_rejects_live_listener(self):
        import socket
        with socket.socket() as server:
            server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            server.bind(("127.0.0.1", 0))
            port = server.getsockname()[1]
            server.listen(1)
            with self.assertRaisesRegex(SystemExit, "端口"):
                self.site.check_port(port)
            with socket.create_connection(("127.0.0.1", port), timeout=5) as client:
                connection, _ = server.accept()
                connection.close()
                self.assertEqual(client.recv(1), b"")
        self.site.check_port(port)

    def test_restore_state_keeps_business_bind_mount_traversable_and_parent_private(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            auth = root / "state/extensions/business/postgres-auth"
            runtime = auth / "runtime"
            runtime.mkdir(parents=True)
            auth.chmod(0o700)
            runtime.chmod(0o755)
            (runtime / "pg_hba.conf").write_text("fixture")
            (runtime / "pg_hba.conf").chmod(0o644)
            (auth / "owner.json").write_text("{}")
            (auth / "owner.json").chmod(0o600)
            with tarfile.open(root / "state.tar", "w") as archive:
                archive.add(root / "state", arcname="state")
            self.site.restore_state(root, root / "copy")
            for path in (auth, runtime, runtime / "pg_hba.conf", auth / "owner.json"):
                restored = root / "copy" / path.relative_to(root)
                self.assertEqual(restored.stat().st_mode, path.stat().st_mode)

    def test_restore_check_and_interrupted_volume_write_keep_failure_guard(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
            backup = Path("old.backup-example").resolve()
            (backup / "release").mkdir(parents=True)
            (backup / "release/addp").write_text("original")
            Path("old/state").mkdir(parents=True)
            with chdir("old"), patch.object(site, "restore_plan", return_value=({}, ["data"])), \
                    patch.object(site, "restore_volumes", side_effect=OSError("write failed")) as restore:
                (site.STATE / "engine").write_text("engine")
                with tarfile.open(backup / "state.tar", "w") as archive:
                    archive.add(site.STATE)
                marker = site.STATE / "upgrade-pending"
                marker.touch()
                site.restore_site(backup, "engine", True)
                restore.assert_not_called()
                with self.assertRaisesRegex(OSError, "write failed"):
                    site.restore_site(backup, "engine", False)
                self.assertTrue(marker.is_file())
                self.assertEqual((backup / "release/addp").read_text(), "original")

    def test_add_requires_same_package_stopped_site_and_new_selection(self):
        from unittest.mock import patch
        site = self.site
        stack = {"x-addp-components": ["ai"], "x-addp-package": "original"}
        with patch.object(site, "load_images") as load, patch.object(site, "digest") as checksum, \
                patch.object(site, "output", return_value="running-container"):
            with self.assertRaisesRegex(SystemExit, "already installed"):
                site.add_components(stack, ["ai", "raster"], {})
            with self.assertRaisesRegex(SystemExit, "original site package"):
                site.add_components(stack, ["cdc"], {})
            checksum.return_value = "original"
            with self.assertRaisesRegex(SystemExit, "Stop the site"):
                site.add_components(stack, ["raster"], {})
            load.assert_not_called()

    def test_failed_add_stops_subset_and_preserves_original_stack(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
            site.STATE.mkdir()
            services = {name: {} for name in site.INFRA}
            services["minio"] = {"environment": {"MINIO_ROOT_USER": "local"}}
            services["system-backend"] = {"environment": {"POSTGRES_DB": "addp_test",
                                          "ADDP_DATABASE_RUNTIME_USER": "runtime",
                                          "ADDP_DATABASE_RUNTIME_PASSWORD": "test-only"}}
            services["monolith"] = {"environment": {"PUBLIC_API_URL": "http://localhost:18543"}}
            services["nginx"] = {"ports": [{"published": "18543"}], "tmpfs": ["mask"]}
            stack = {"name": "test", "x-addp-components": [], "x-addp-package": "original", "services": services}
            site.STACK.write_text(json.dumps(stack))
            optional = {name: {"volumes": []} for name in site.COMPONENTS["ai"]}
            with patch.object(site, "digest", return_value="original"), patch.object(site, "output", return_value=""), \
                    patch.object(site, "load_images"), patch.object(site, "templates"), \
                    patch.object(site, "render", return_value={"services": optional}), patch.object(site, "run") as run, \
                    patch.object(site, "prepare_database") as prepare, \
                    patch.object(site, "publish_modules", side_effect=subprocess.CalledProcessError(1, "publish")):
                with self.assertRaises(subprocess.CalledProcessError):
                    site.add_components(json.loads(site.STACK.read_text()), ["ai"], {})
                self.assertFalse(prepare.call_args.kwargs["initial"])
                self.assertEqual(set(prepare.call_args.args[1]), {*site.INFRA, "system-backend", *optional})
                self.assertEqual(run.call_args.args[-3:], ("stop", "-t", "45"))
                self.assertEqual(json.loads(site.STACK.read_text()), stack)
                self.assertEqual(list(site.STATE.iterdir()), [site.STACK])

    def test_cdc_init_is_one_shot_and_failure_stops_connect(self):
        from unittest.mock import patch
        site = self.site
        with patch.object(site, "run", side_effect=[None, subprocess.CalledProcessError(1, "init")]) as run:
            with self.assertRaises(subprocess.CalledProcessError):
                site.initialize_cdc(["compose"])
            self.assertEqual([call.args[-1] for call in run.call_args_list], ["redpanda", "redpanda-init"])
        with patch.object(site, "run") as run:
            site.initialize_cdc(["compose"])
            self.assertIn("--rm", run.call_args_list[1].args)
            self.assertEqual(run.call_args.args[-1], "kafka-connect")

    def test_iam_uses_installed_mode_and_never_runs_without_a_terminal(self):
        import sys
        from unittest.mock import patch
        site = self.site
        import contextlib
        with tempfile.TemporaryDirectory() as tmp, contextlib.chdir(tmp):
            root = Path.cwd()
            (root / "images.json").touch()
            (root / "engine").write_text("local-engine")
            manifest = root / "admin.json"
            manifest.write_text("{}")
            for mode, command in [("standard", "iam-prepare"), ("simple", "iam-apply")]:
                system = {"image": "system-id", "environment": {
                    "ADDP_PLATFORM_ADMIN_MODE": mode, "ADDP_DATABASE_RUNTIME_PASSWORD": "test-only"}}
                stack = root / "stack.json"
                stack.write_text(json.dumps({"name": "sample", "services": {"system-backend": system}}))
                args = ["deployment.py", command]
                if command == "iam-apply":
                    args.extend(["--manifest", str(manifest)])
                with patch.dict(os.environ, {"DOCKER_HOST": "unix:///test", "ADDP_PLATFORM_ADMIN_MODE": "external"}, clear=True), \
                        patch.object(site, "STATE", root), patch.object(site, "STACK", stack), \
                        patch.object(sys, "argv", args), patch.object(sys, "path", list(sys.path)), \
                        patch.object(sys, "stdin") as stdin, patch.object(sys, "stdout") as stdout, \
                        patch.object(site, "output", side_effect=["local-engine", "sample"] * 2), \
                        patch.object(site, "run") as run:
                    stdin.isatty.return_value = True
                    stdout.isatty.return_value = False
                    with self.assertRaisesRegex(SystemExit, "interactive terminal"):
                        site.main()
                    run.assert_not_called()
                    stdout.isatty.return_value = True
                    site.main()
                    run.assert_called_once()
                    argv = run.call_args.args
                    self.assertIn(command.removeprefix("iam-"), argv)
                    self.assertEqual(argv[argv.index("--log-driver") + 1], "none")
                    self.assertEqual(run.call_args.kwargs["env"]["ADDP_PLATFORM_ADMIN_MODE"], mode)
                    self.assertNotIn("test-only", " ".join(argv))

    def test_menu_routes_by_site_state_and_defaults_to_no_changes(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site

        def choose(*answers):
            with patch("builtins.input", side_effect=answers):
                return site.menu()

        with tempfile.TemporaryDirectory() as directory, chdir(directory), patch("builtins.print"), \
                patch.object(site.sys.stdin, "isatty", return_value=True), \
                patch.object(site.sys.stdout, "isatty", return_value=True):
            self.assertEqual(choose("2"), ["wizard"])
            self.assertEqual(choose("8", "../Old Site", ""), ["upgrade", "--site", "../Old Site", "--check"])
            site.STATE.mkdir()
            self.assertEqual(choose("10"), ["diagnose", "--bundle"])
            self.assertEqual(choose("6", ""), ["microservices", "--check"])
            self.assertEqual(choose("5", "y"), ["monolith"])
            self.assertEqual(choose("7", "business", "status"), ["extension", "business", "status"])
            for answers in [("q",), ("4", ""), ("7", "jupyter", "install", "n"), (EOFError(),)]:
                with self.assertRaises(SystemExit) as error:
                    choose(*answers)
                self.assertEqual(error.exception.code, 0)
            (site.STATE / "upgrade-pending").touch()
            self.assertEqual(choose("10"), ["diagnose", "--bundle"])
            self.assertEqual(choose("5", "6", "9", "../Cold Backup", ""),
                             ["restore", "--backup", "../Cold Backup", "--check"])
            self.assertEqual(choose("7", "jupyter", "y"), ["extension", "jupyter", "stop"])

    def test_mode_preflight_checks_offline_inputs_before_any_stop(self):
        from contextlib import chdir
        from unittest.mock import patch
        site = self.site
        with tempfile.TemporaryDirectory() as directory, chdir(directory), patch.object(site, "check_volumes"), \
                patch.object(site, "run") as run, patch.object(site, "site_rows", return_value=[]) as rows, \
                patch.object(site, "check_port") as port, patch.object(site, "switch") as switch:
            aliases = ["system-backend", "gateway"]
            images = {k: "image-" + k for k in (*site.INFRA, *aliases, "monolith", "nginx")}
            services = {k: {"image": image} for k, image in images.items()}
            services["monolith"]["networks"] = {"isolated": {"aliases": aliases}}
            services["nginx"]["ports"] = [{"published": "18543", "target": 80, "host_ip": "127.0.0.1"}]
            manifest = Path("images.json")
            manifest.write_text(json.dumps(images))
            sums = Path("SHA256SUMS")
            sums.write_text(f"{site.digest(manifest)}  images.json\n")
            stack = {"name": "test", "services": services, "x-addp-components": [], "x-addp-package": site.digest(sums)}
            def preflight():
                site.change_mode(stack, "microservices", True, False)
            preflight()
            port.assert_called_once_with(18543)
            self.assertIn("image-gateway", run.call_args.args)
            self.assertNotIn("image-monolith", run.call_args.args)
            self.assertTrue(all("stop" not in c.args and "up" not in c.args for c in run.call_args_list))
            rows.return_value = [{"name": "gateway", "image": "old", "status": "exited"}]
            with self.assertRaisesRegex(SystemExit, "已有容器镜像"):
                preflight()
            rows.return_value = [{"name": "monolith", "image": "image-monolith", "status": "running",
                                  "health": "healthy", "restarts": 0, "exit": 0, "oom": False}]
            with self.assertRaisesRegex(SystemExit, "未完全就绪"):
                preflight()
            run.side_effect = [None, subprocess.CalledProcessError(1, "docker")]
            with self.assertRaisesRegex(SystemExit, "目标镜像"):
                preflight()
            services["postgres"]["volumes"] = [{"type": "bind", "source": "/missing"}]
            with self.assertRaisesRegex(SystemExit, "挂载文件"):
                preflight()
            manifest.write_text("{}")
            with self.assertRaisesRegex(SystemExit, "镜像清单"):
                preflight()
            switch.assert_not_called()

    def test_mode_change_confirms_rechecks_and_reports_only_verified_success(self):
        from contextlib import redirect_stderr
        from unittest.mock import patch
        import io
        site = self.site
        with patch.object(site, "check_mode", return_value="monolith") as check, \
                patch.object(site, "check_owner"), patch.object(site, "switch") as switch, \
                patch.object(site, "site_report") as report, patch("builtins.input", return_value="") as answer:
            site.change_mode({}, "monolith", False, False)
            with self.assertRaises(SystemExit) as cancelled:
                site.change_mode({}, "microservices", False, True)
            self.assertEqual(cancelled.exception.code, 0)
            answer.return_value = "y"
            check.side_effect = ["monolith", "stopped"]
            with self.assertRaisesRegex(SystemExit, "确认期间"):
                site.change_mode({}, "microservices", False, True)
            switch.assert_not_called()
            check.side_effect = None
            for mode, ok in (("mixed", False), ("monolith", True), ("microservices", False)):
                report.return_value = {"mode": mode, "ok": ok}
                with redirect_stderr(io.StringIO()) as err, self.assertRaisesRegex(SystemExit, "检查失败"):
                    site.change_mode({}, "microservices", False, False)
                self.assertIn("./addp monolith", err.getvalue())
                switch.assert_called_once_with({}, "microservices")
                switch.reset_mock()
            report.return_value = {"mode": "microservices", "ok": True, "port": "18543"}
            site.change_mode({}, "microservices", False, True)
            switch.assert_called_once_with({}, "microservices")
            switch.reset_mock()
            switch.side_effect = subprocess.CalledProcessError(1, "docker")
            with redirect_stderr(io.StringIO()) as err, self.assertRaises(subprocess.CalledProcessError):
                site.change_mode({}, "microservices", False, False)
            self.assertIn("./addp diagnose", err.getvalue())
            switch.assert_called_once()

    def test_switch_excludes_independent_services_and_stops_system_last(self):
        from unittest.mock import patch
        site = self.site
        names = ["gateway", "system-backend", "manager-backend"]
        stack = {"services": {"monolith": {"networks": {"isolated": {"aliases": names}},
                                             "environment": {"PUBLIC_API_URL": "http://localhost"}}}}
        stack["services"].update({name: {} for name in site.INDEPENDENT})
        for mode, expected in [
            ("monolith", [("stop", "gateway", "manager-backend"), ("stop", "system-backend"),
                          ("up", *site.INFRA), ("up", "monolith"), ("up", *site.INDEPENDENT), ("up", "nginx")]),
            ("microservices", [("stop", "monolith"), ("up", *site.INFRA), ("up", "system-backend"),
                               ("up", "gateway", "manager-backend"), ("up", *site.INDEPENDENT), ("up", "nginx")]),
        ]:
            calls = []
            with patch.object(site, "run", lambda *args: calls.append(("stop", *args[len(site.COMPOSE)+3:]))), \
                    patch.object(site, "up", lambda *args: calls.append(("up", *args))):
                site.switch(stack, mode)
            self.assertEqual(calls, expected)

    def test_cdc_restart_does_not_repeat_init_or_enable_other_groups(self):
        from unittest.mock import patch
        site = self.site
        stack = {"services": {"monolith": {"networks": {"isolated": {"aliases": ["gateway", "system-backend"]}},
                                            "environment": {"PUBLIC_API_URL": "http://localhost"}}}}
        stack["services"].update({name: {} for name in (*site.CORE, *site.COMPONENTS["cdc"])})
        with patch.object(site, "run") as run:
            site.switch(stack, "monolith")
            starts = [c.args for c in run.call_args_list if "up" in c.args]
            self.assertEqual(starts[0][-2:], ("redpanda", "kafka-connect"))
            self.assertIn("--no-recreate", starts[-2])
            self.assertEqual(starts[-1][-1], "nginx")
            self.assertNotIn("--no-recreate", starts[-1])
            site.switch(stack, "stop")
            self.assertEqual(run.call_args_list[-2].args, (*site.COMPOSE, "stop", "-t", "45", "kafka-connect"))
            self.assertEqual(run.call_args.args, (*site.COMPOSE, "stop", "-t", "45", *site.INFRA, "redpanda"))
            for call in run.call_args_list:
                for name in ("redpanda-init", *site.COMPONENTS["ai"], *site.COMPONENTS["raster"]):
                    self.assertNotIn(name, call.args)

    def test_refuse_worker_alias_and_partial_stop(self):
        from unittest.mock import patch
        site = self.site
        names = ["gateway", "system-backend", "meta-worker"]
        with self.assertRaises(SystemExit):
            site.members({"networks": {"site": {"aliases": names}}})
        stack = {"services": {"monolith": {"networks": {"isolated": {"aliases": names[:2]}}}}}
        with patch.object(site, "run", side_effect=subprocess.CalledProcessError(1, "stop")), \
                patch.object(site, "up") as start, self.assertRaises(subprocess.CalledProcessError):
            site.switch(stack, "microservices")
        start.assert_not_called()


class GateSummaryTest(unittest.TestCase):
    def test_log_keeps_job_status_and_gate_outcome_distinct(self):
        action = SCRIPT.parents[2] / ".github/actions/ci-gate-summary/action.yml"
        command = textwrap.dedent(action.read_text().split("      run: |\n", 1)[1])
        gate = 'Example "gate" \\ check'
        sha = "a" * 40
        with tempfile.TemporaryDirectory() as directory:
            summary = Path(directory) / "summary.md"
            details = Path(directory) / "details.md"
            details.write_text("Owned diagnostic\n")
            for selected, status, outcome, phase in (
                (True, "success", "success", None),
                (False, "success", "skipped", None),
                (None, "failure", "skipped", "preflight"),
                (True, "failure", "skipped", "preparation"),
                (True, "failure", "failure", "gate"),
                (None, "failure", "skipped", "selection"),
                (True, "cancelled", "cancelled", None),
                (True, "success", None, None),
            ):
                with self.subTest(selected=selected, status=status, outcome=outcome, phase=phase):
                    fields = {
                        "WORKFLOW": "Platform CI", "WORKFLOW_SHA": sha, "EVENT": "push",
                        "RUN_ID": "12345678901", "RUN_ATTEMPT": "2", "JOB": "platform-consistency",
                        "GATE": gate, "STATUS": status, "GATE_OUTCOME": outcome, "FAILURE_STAGE": phase,
                    }
                    env = dict(os.environ, GITHUB_STEP_SUMMARY=str(summary), ADDP_CI_DETAILS_FILE=str(details))
                    env.update({f"ADDP_CI_{name}_JSON": json.dumps(value) for name, value in fields.items()})
                    env.update(ADDP_CI_GATE=gate, ADDP_CI_STATUS=status, ADDP_CI_GATE_OUTCOME=outcome or "",
                               ADDP_CI_FAILURE_STAGE=phase or "",
                               ADDP_CI_SELECTED="" if selected is None else json.dumps(selected))
                    summary.write_text("")
                    result = subprocess.run(["bash", "-e", "-o", "pipefail", "-c", command],
                                            env=env, capture_output=True, text=True, check=True)
                    line, = result.stdout.splitlines()
                    self.assertTrue(line.startswith("ADDP_CI_GATE_RESULT "))
                    self.assertEqual(json.loads(line.partition(" ")[2]), {
                        "schema_version": 1, "workflow": "Platform CI", "workflow_sha": sha,
                        "event": "push", "run_id": "12345678901", "run_attempt": "2",
                        "job": "platform-consistency", "gate": gate, "selected": selected,
                        "job_status": status, "gate_outcome": outcome, "failure_stage": phase,
                    })
                    markdown = summary.read_text()
                    self.assertIn("Owned diagnostic", markdown)
                    self.assertEqual("Gate step outcome:" in markdown, outcome is not None)
                    self.assertEqual("Failure stage:" in markdown, phase is not None)


class PlatformSourceTest(unittest.TestCase):
    def test_shallow_gate_reads_exact_sources_or_requests_full_checkout(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp).resolve()
            origin = directory / "origin"
            checkout = directory / "shallow"

            def git(*args, repo=origin, **env):
                return subprocess.check_output(
                    ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
                    cwd=repo, text=True, env={**os.environ, **env},
                ).strip()

            origin.mkdir()
            git("init", "-q")
            git("config", "uploadpack.allowFilter", "true")
            git("config", "uploadpack.allowAnySHA1InWant", "true")
            fixture = ("common/lib.go", "system/backend/main.go", "former/authorization/policy.json")
            for name in (*fixture, "unrelated"):
                path = origin / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(name)
            git("add", ".")
            git("commit", "-qm", "pinned Redis product")
            pinned = git("rev-parse", "HEAD")
            for version in ("iam", "providers"):
                (origin / "system/backend/main.go").write_text(version)
                git("commit", "-qam", version)
            iam, providers = git("rev-parse", "HEAD~1", "HEAD").splitlines()
            for name in (*fixture, "unrelated"):
                (origin / name).unlink()
            (origin / "source").write_text("reviewed")
            for value in ("legacy", "batched", "current", "head"):
                (origin / "operator").write_text(value)
                git("add", ".")
                git("commit", "-qm", value)
            legacy, batched = git("rev-parse", "HEAD~3", "HEAD~2").splitlines()
            git("clone", "-q", "--depth=2", origin.as_uri(), str(checkout))
            head = git("rev-parse", "HEAD", repo=checkout)
            review = checkout / "ontology/backend/internal/platform/sample.review.json"
            review.parent.mkdir(parents=True)
            topology = checkout / "scripts/test/vector-topology-capacity.py"
            topology.parent.mkdir(parents=True)
            contract = topology.with_name("redis-core-http-contract.json")
            contract.write_text(json.dumps({"product_sha": pinned}))
            topology.write_text(f"LEGACY_COMMIT={legacy!r}\nBATCHED_COMMIT={batched!r}\nGEOMETRY_MODULE='operator'\n")
            output = directory / "output"

            pins = topology.with_name("pinned_identity.py")
            pins.write_text(f"OBJECT_IAM={iam!r}\nOBJECT_PROVIDERS={providers!r}\n")
            (checkout / "Makefile").write_text("test-execution-online-ci-runner: test-infra-object-online-runner\n")
            identity_checkout = runpy.run_path(str(SCRIPT.resolve().parents[1] / "test/pinned_identity.py"))["checkout"]

            def prepare(commit, path, targets="test-redis-core-online-runner"):
                review.write_text(json.dumps({"sources": [{"commit": commit, "path": path}] * 2}))
                output.write_text("")
                return subprocess.run(
                    [sys.executable, str(SCRIPT.resolve().parents[1] / "test/prepare-platform-sources.py")],
                    cwd=checkout, text=True, capture_output=True, check=True,
                    env={**os.environ, "GITHUB_OUTPUT": str(output), "RUNNER_TEMP": temp,
                         "PLATFORM_ONLINE_TARGETS": targets},
                ).stdout

            self.assertIn("3 revisions, 3 paths, 3 identity files, 5 missing blobs", prepare(legacy, "source"))
            key, objects = output.read_text().strip().split("=", 1)
            self.assertEqual(key, "objects")
            for commit, path, value in ((legacy, "source", "reviewed"), (legacy, "operator", "legacy"),
                                        (batched, "operator", "batched")):
                self.assertEqual(value, git("show", f"{commit}:{path}", repo=checkout,
                                            GIT_ALTERNATE_OBJECT_DIRECTORIES=objects))

            def check_identity(objects, revision, expected):
                with tempfile.TemporaryDirectory(dir=directory) as nested:
                    with patch.dict(os.environ, GIT_ALTERNATE_OBJECT_DIRECTORIES=objects):
                        identity_checkout(checkout, nested, revision)
                    for name in fixture:
                        value = expected if name == "system/backend/main.go" else name
                        self.assertEqual((Path(nested) / name).read_text(), value)
                    self.assertFalse((Path(nested) / "unrelated").exists())

            check_identity(objects, pinned, "system/backend/main.go")
            for targets in ("", "test-redis-core-online-runner test-infra-object-online-runner",
                            "test-redis-core-online-runner test-execution-online-ci-runner"):
                with self.subTest(targets=targets):
                    self.assertIn("5 revisions, 3 paths, 9 identity files, 7 missing blobs",
                                  prepare(legacy, "source", targets))
                    objects = output.read_text().strip().split("=", 1)[1]
                    check_identity(objects, iam, "iam")
                    check_identity(objects, providers, "providers")
            pins.write_text(f"OBJECT_IAM={iam!r}\nOBJECT_PROVIDERS='invalid'\n")
            self.assertIn("restoring full history", prepare(legacy, "source", ""))
            self.assertEqual(output.read_text(), "")
            self.assertEqual(head, git("rev-parse", "HEAD", repo=checkout))
            self.assertEqual("true", git("rev-parse", "--is-shallow-repository", repo=checkout))
            for commit, path in ((legacy, "missing"), ("--bad", "source"), (legacy, "../outside"),
                                 ("a" * 40, "source")):
                with self.subTest(commit=commit, path=path):
                    self.assertIn("restoring full history", prepare(commit, path))
                    self.assertEqual(output.read_text(), "")
            contract.write_text(json.dumps({"product_sha": legacy}))
            self.assertIn("restoring full history", prepare(legacy, "source"))
            self.assertEqual(output.read_text(), "")


class BuildRegistrationTest(unittest.TestCase):
    HISTORY = (
        "      - name: Fetch historical sources for platform checks\n"
        "        id: platform-sources\n"
        "        if: github.event_name == 'pull_request' && steps.changed-whitespace.outputs.platform_checks == 'full' && steps.image_control.outputs.only != 'true'\n"
        "        env:\n"
        "          PLATFORM_ONLINE_TARGETS: ${{ steps.changed-whitespace.outputs.online_targets }}\n"
        "        run: python3 scripts/test/prepare-platform-sources.py\n"
        "      - name: Restore full PR history when source objects are unavailable\n"
        "        if: steps.platform-sources.outcome == 'success' && steps.platform-sources.outputs.objects == ''\n"
        "        uses: actions/checkout@sha\n"
        "        with:\n          fetch-depth: 0\n          persist-credentials: false\n"
    )
    # Reuse the real shell block in the isolated workflow. Mutations below
    # must still be rejected by the independent build registration check.
    PREFLIGHT = "        env:\n" + (
        (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        .split("        id: platform-preflight\n", 1)[1].split("        env:\n", 1)[1]
        .split("\n      - ", 1)[0].rstrip() + "\n"
    )

    def test_redis_observer_image_has_an_owned_auxiliary_classification(self):
        path = "scripts/infra/Dockerfile.redis-metrics"
        self.assertIn(path, MODULE.AUXILIARY_DOCKERFILES)
        (self.repository / path).unlink()
        self.assertTrue(any(path + ": auxiliary Dockerfile is missing" in error
                            for error in MODULE.validate_registration(self.repository)))

    def test_cdc_observer_image_has_an_owned_auxiliary_classification(self):
        path = "scripts/infra/Dockerfile.cdc-metrics"
        self.assertIn(path, MODULE.AUXILIARY_DOCKERFILES)
        (self.repository / path).unlink()
        self.assertTrue(any(path + ": auxiliary Dockerfile is missing" in error
                            for error in MODULE.validate_registration(self.repository)))

    def test_business_images_have_owned_auxiliary_classifications(self):
        for engine in ("gaussdb", "trino"):
            with self.subTest(engine=engine):
                path = f"business/{engine}/Dockerfile"
                self.assertIn(path, MODULE.AUXILIARY_DOCKERFILES)
                (self.repository / path).unlink()
                self.assertTrue(any(path + ": auxiliary Dockerfile is missing" in error
                                    for error in MODULE.validate_registration(self.repository)))

    def test_agent_image_cache_observes_declaration_and_skill_changes(self):
        script = (SCRIPT.parents[2] / "scripts/build/build-images.sh").read_text(encoding="utf-8")
        function = "check_service_changed() {" + script.split("check_service_changed() {", 1)[1].split("\n}\n", 1)[0] + "\n}\n"
        self._write("agent/backend/main.py", "# fixture\n")
        self._write("agent/module-declaration.json", '{"module_name":"agent","route_prefix":"/agent"}\n')
        self._write("dist/release-linux-arm64/runtime-log", "fixture\n")
        self._write("skills/fixture/SKILL.md", "fixture\n")
        self._write(".build-cache/agent-backend-latest.timestamp", "200\n")
        self._write("fake-bin/stat", "#!/usr/bin/env python3\nimport os, sys\nfor path in sys.argv[3:]:\n print(int(os.stat(path).st_mtime))\n")
        (self.repository / "fake-bin/stat").chmod(0o755)
        for path in [self.repository / "skills", *list((self.repository / "skills").rglob("*")), self.repository / "agent/backend/main.py", self.repository / "dist/release-linux-arm64/runtime-log"]:
            os.utime(path, (100, 100))
        command = (
            'REGISTRY=fixture; IMAGE_TAG=latest; BUILD_PLATFORMS=linux/arm64; '
            'curl() { echo \'{"tags":["latest"]}\'; }; '
            'common_python_latest_time() { echo 100; }; '
            + function + '\ncheck_service_changed agent-backend agent/backend'
        )
        environment = dict(os.environ, PATH=f"{self.repository / 'fake-bin'}:{os.environ['PATH']}")

        def check():
            return subprocess.run(["bash", "-c", command], cwd=self.repository, env=environment, capture_output=True).returncode

        declaration = self.repository / "agent/module-declaration.json"
        stamp = self.repository / ".build-cache/agent-backend-latest.timestamp"
        os.utime(stamp, (200, 200))
        os.utime(declaration, (100, 100))
        self.assertEqual(check(), 0)
        os.utime(declaration, (300, 300))
        self.assertEqual(check(), 1)
        os.utime(declaration, (100, 100))
        skill = self.repository / "skills/fixture/SKILL.md"
        os.utime(skill, (300, 300))
        self.assertEqual(check(), 1)
        skill.unlink()
        os.utime(skill.parent, (300, 300))
        self.assertEqual(check(), 1)

    def setUp(self) -> None:
        self.temporary_directory = tempfile.TemporaryDirectory()
        self.repository = Path(self.temporary_directory.name)
        subprocess.run(["git", "init", "-q"], cwd=self.repository, check=True)
        self._write("sample/backend/cmd/server/main.go", "package main\n")
        self._write(
            "sample/backend/Dockerfile.prebuilt",
            "FROM scratch\n"
            "ARG BUILD_TYPE=release\nARG GOOS=linux\nARG BUILD_ARCH=amd64\n"
            "COPY dist/${BUILD_TYPE}-${GOOS}-${BUILD_ARCH}/sample ./server\n",
        )
        self._write(".node-version", "24\n")
        self._write("sample/frontend/package.json", "{}\n")
        self._write("sample/frontend/package-lock.json", json.dumps({"packages": {
            "node_modules/@rollup/rollup-linux-arm64-musl": {},
            "node_modules/@rollup/rollup-linux-x64-musl": {},
        }}))
        self._write("sample/frontend/Dockerfile", self.frontend_definition())
        for dockerfile in MODULE.AUXILIARY_DOCKERFILES:
            self._write(dockerfile, "FROM scratch\n")
        self._write(
            "scripts/build/compile.sh",
            'SERVICES=(\n    "sample-backend:sample/backend"\n)\n',
        )
        self._write(
            "scripts/build/build-images.sh",
            'ADDP_CI_SUMMARY_FILE="${ADDP_CI_SUMMARY_FILE:-}"\n'
            'seed_base_images() {\n    local base_images=(\n'
            '        "python:3.12-slim"\n'
            '        "node:${NODE_VERSION}-alpine"\n'
            "    )\n}\n\n"
            'main() {\n    local services=(\n'
            '        "sample-backend:sample/backend"\n'
            '        "sample-frontend:sample/frontend"\n'
            "    )\n}\n",
        )
        self._write("scripts/ci/select-image-services.py", "print('sample-backend')\n")
        self._write("scripts/ci/check-release-eligibility.py", "print('eligible')\n")
        self._write("scripts/ci/update-cli-version.py", "print('updated')\n")
        self._write("scripts/ci/update-cli-version_test.py", "print('tested')\n")
        self._write(
            "common/format/builtin/documentation_test.go",
            "package builtin\nfunc TestFormatDocumentation(t *testing.T) {}\n",
        )
        self._write("scripts/test/dev-lifecycle-and-build.sh", "#!/bin/bash\n")
        self._write("scripts/test/schema-ownership-gates_test.py", "# ownership regression fixture\n")
        self._write("scripts/test/check-execution-test-fixtures.sh", "#!/bin/bash\n")
        self._write("scripts/test/check-protection-projection-store-ownership.sh", "#!/bin/bash\n")
        self._write(
            "docker-compose.yml",
            "services:\n  sample:\n"
            "    image: ${REGISTRY:-localhost:5001}/addp-sample-backend:${IMAGE_TAG:-latest}\n",
        )
        self._write("docker-compose.runtimes.yml", "services: {}\n")
        self._write("scripts/ci/select-module-gate_test.py", "# fixture\n")
        self._write("scripts/test/changed-gate_test.py", "# fixture\n")
        self._write(
            "Makefile",
            "build:\n\t@bash scripts/build/compile.sh $(BUILD_ARGS)\n\n"
            "build-images:\n\t@bash scripts/build/build-images.sh $(IMAGE_BUILD_ARGS)\n\n"
            "select-image-services:\n\t@python3 scripts/ci/select-image-services.py\n\n"
            "prepare-cli-release:\n\t@python3 scripts/ci/update-cli-version.py\n\n"
            "check-cli-release:\n\t@python3 scripts/ci/check-release-eligibility.py --pre-tag\n\n"
            "test-platform: check-node-runtime\n\t@$(MAKE) test-platform-preflight\n\t@$(MAKE) test-platform-checks\n\n"
            "test-platform-preflight:\n\t@$(MAKE) test-python-ci-registration\n\t@$(MAKE) test-main-publication\n\t@$(MAKE) test-build-registration\n"
            "\t@python3 scripts/ci/select-module-gate_test.py\n\t@python3 scripts/test/changed-gate_test.py\n\n"
            "test-platform-checks:\n\t@python3 scripts/ci/update-cli-version_test.py\n"
            '\t@[ "$${PLATFORM_FORMAT_DOCS:-}" = unaffected ] || $(MAKE) test-format-documentation\n'
            "\t@$(MAKE) test-vector-topology-capacity-runner test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner} -j1 $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)\n"
            "\t@$(MAKE) test-execution-fixtures\n\t@$(MAKE) test-projection-store-ownership\n\n"
            "test-online-runner: test-online-core-runner test-raster-online-runner\n"
            "test-online-core-runner: test-redis-core-online-runner test-notebook-storage-online-runner test-online-registration-unit\n\n"
            "test-execution-fixtures:\n"
            "\t@python3 scripts/test/schema-ownership-gates_test.py ExecutionFixtureGateTest\n"
            "\t@bash scripts/test/check-execution-test-fixtures.sh\n\n"
            "test-projection-store-ownership:\n"
            "\t@python3 scripts/test/schema-ownership-gates_test.py ProjectionStoreGateTest\n"
            "\t@bash scripts/test/check-protection-projection-store-ownership.sh\n\n"
            "test-dev-lifecycle:\n\t@bash scripts/test/dev-lifecycle-and-build.sh\n\n"
            "test-format-documentation:\n\t@cd common && GOWORK=off go test ./format/builtin -run '^TestFormatDocumentation$$' -count=1\n\n"
            "test-go:\n\t@echo $${ADDP_CI_SUMMARY_FILE:-}; GOWORK=off go mod tidy -diff\n",
        )
        self._write(
            ".github/workflows/platform-ci.yml",
            "jobs:\n  platform-consistency:\n    needs: platform-build-scope\n    if: always() && !cancelled() && (needs.platform-build-scope.result != 'success' || (needs.platform-build-scope.outputs.documentation_checked != 'true' && (github.event_name != 'push' || github.ref != 'refs/heads/main' || needs.platform-build-scope.outputs.platform_covered != 'true')))\n    steps:\n"
            "      - uses: actions/checkout@sha\n"
            "        with:\n          fetch-depth: ${{ github.event_name == 'pull_request' && startsWith(github.ref, 'refs/pull/') && endsWith(github.ref, '/merge') && 2 || 0 }}\n          persist-credentials: false\n"
            "      - id: changed-whitespace\n        run: python3 scripts/test/changed-gate.py --platform-ci\n"
            "      - id: documentation-gate\n        if: steps.changed-whitespace.outputs.scope == 'documentation'\n"
            "        env:\n          BASE_REF: ${{ steps.changed-whitespace.outputs.base }}\n        run: make test-changed\n"
            "      - name: Select image-only CI scope\n        id: image_control\n"
            "        run: python3 scripts/ci/select-image-services.py --image-control-scope\n"
            "      - id: platform-preflight\n        if: steps.changed-whitespace.outputs.scope == 'full' && steps.changed-whitespace.outputs.platform_checks != 'build-registration'\n"
            + self.PREFLIGHT + self.HISTORY +
            "      - uses: actions/setup-go@sha\n        if: steps.changed-whitespace.outputs.platform_checks == 'full'\n"
            "      - run: |\n          sudo apt-get install -y --no-install-recommends ripgrep\n"
            "        if: steps.changed-whitespace.outputs.platform_checks == 'full'\n"
            "      - run: make test-platform-checks\n        env:\n          PLATFORM_ONLINE_TARGETS: ${{ steps.changed-whitespace.outputs.online_targets }}\n"
            "          PLATFORM_PREFLIGHT: ${{ steps.platform-preflight.outcome }}\n"
            "          PLATFORM_FORMAT_DOCS: ${{ steps.changed-whitespace.outputs.format_docs }}\n"
            "          GIT_ALTERNATE_OBJECT_DIRECTORIES: ${{ steps.platform-sources.outputs.objects }}\n"
            "        if: steps.changed-whitespace.outputs.platform_checks == 'full'\n"
            "      - uses: actions/setup-go@sha\n        if: steps.changed-whitespace.outputs.platform_checks == 'external-format'\n"
            "      - name: Run external format documentation checks\n        id: external-format-gate\n        if: steps.changed-whitespace.outputs.platform_checks == 'external-format'\n"
            "        run: make test-format-documentation\n"
            "  platform-build-scope:\n"
            "    outputs:\n"
            "      documentation_checked: ${{ steps.scope.outcome == 'success' && steps.scope.outputs.scope == 'documentation' && steps.scope.outputs.platform_checks == 'documentation' && steps.scope.outputs.base != '' && steps.scope.outputs.documentation_checked == 'true' }}\n"
            "      platform_covered: ${{ steps.scope.outputs.platform_checks == 'full' && steps.images.outputs.platform_plan == format('online:{0}', steps.scope.outputs.online_targets) && steps.scope.outputs.format_docs == '' && steps.image_control.outputs.only == 'false' && steps.images.outputs.platform_covered == 'true' }}\n"
            "      scope: ${{ steps.scope.outputs.scope }}\n"
            "      images: ${{ steps.images.outputs.services }}\n"
            "      go_workspace: ${{ steps.go_workspace.outputs.go }}\n"
            "      cdc_jvm: ${{ steps.go_workspace.outputs.cdc }}\n"
            "    steps:\n"
            "      - uses: actions/checkout@sha\n"
            "        with:\n          fetch-depth: ${{ github.event_name == 'pull_request' && startsWith(github.ref, 'refs/pull/') && endsWith(github.ref, '/merge') && 2 || 0 }}\n"
            "      - name: Select platform scope\n"
            "        id: scope\n"
            "        env:\n"
            "          ADDP_CI_BEFORE: ${{ github.event.before }}\n"
            "          ADDP_CI_EVENT: ${{ github.event_name }}\n"
            "          ADDP_CI_HEAD: ${{ github.sha }}\n"
            "          ADDP_CI_PR_BASE: ${{ github.event.pull_request.base.sha }}\n"
            "        run: python3 scripts/test/changed-gate.py --platform-ci\n"
            "      - name: Require a valid platform scope\n"
            "        env:\n          ADDP_CI_SCOPE: ${{ steps.scope.outputs.scope }}\n"
            "        run: |\n"
            '          case "$ADDP_CI_SCOPE" in\n'
            "            full|documentation) ;;\n"
            '            *) echo "::error::Platform scope selection did not return full or documentation."; exit 1 ;;\n'
            "          esac\n"
            "      - name: Select affected product images\n"
            "        id: images\n"
            "        run: |\n"
            "          services=$(make --no-print-directory select-image-services)\n"
            '          echo "services=$services" >> "$GITHUB_OUTPUT"\n'
            "      - name: Select Go workspace and CDC JVM verification\n"
            "        id: go_workspace\n"
            "        run: python3 scripts/test/changed-gate.py --go-workspace\n"
            "      - name: Require complete test selections\n"
            "        run: |\n"
            "          outputs = {\n"
            '              "go_workspace": ("go", "cdc"),\n'
            "          }\n"
            "  go-tests:\n"
            "    needs: platform-build-scope\n"
            "    if: needs.platform-build-scope.outputs.go_workspace == 'true' || needs.platform-build-scope.outputs.cdc_jvm == 'true'\n"
            "    steps:\n"
            "      - name: Run all tracked Go module tests\n"
            "        if: needs.platform-build-scope.outputs.go_workspace == 'true'\n"
            "        run: make test-go\n        env:\n          ADDP_CI_SUMMARY_FILE: go.md\n"
            "      - name: Verify the CDC source lease with the JVM receiver\n"
            "        if: needs.platform-build-scope.outputs.cdc_jvm == 'true'\n"
            "        run: make test-transfer-cdc-source-guard\n"
            "      - uses: ./.github/actions/ci-gate-summary\n        with:\n          details-file: go.md\n"
            "  product-build:\n"
            "    needs: platform-build-scope\n"
            "    if: needs.platform-build-scope.outputs.images != ''\n"
            "    steps:\n"
            "      - uses: actions/checkout@sha\n        with:\n          fetch-depth: 0\n"
            "      - run: make build BUILD_ARGS=--force\n"
            "      - run: make registry-start\n"
            "      - name: Verify selected product images\n"
            "        run: make build-images IMAGE_BUILD_ARGS=\"--verify --services $IMAGE_SERVICES\"\n"
            "        env:\n          IMAGE_SERVICES: ${{ needs.platform-build-scope.outputs.images }}\n          ADDP_CI_SUMMARY_FILE: images.md\n"
            "      - uses: ./.github/actions/ci-gate-summary\n        with:\n          details-file: images.md\n",
        )
        self._write(
            ".github/workflows/release-and-t2-gates.yml",
            "jobs:\n"
            "  selection:\n    steps:\n"
            "      - uses: actions/checkout@sha\n        with:\n          fetch-depth: ${{ github.event_name == 'pull_request' && startsWith(github.ref, 'refs/pull/') && endsWith(github.ref, '/merge') && 2 || 0 }}\n"
            "  cli-release-eligibility:\n"
            "    permissions:\n      actions: read\n"
            "    steps:\n"
            "      - uses: actions/checkout@sha\n        with:\n          fetch-depth: 0\n"
            "      - run: python3 scripts/ci/check-release-eligibility.py\n"
            "  release-cli:\n"
            "    needs:\n      - cli-release-eligibility\n"
            "    steps:\n"
            "      - uses: actions/attest@sha\n"
            "      - run: gh release create v1 artifact\n",
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)

    @staticmethod
    def frontend_definition() -> str:
        return ("ARG NODE_VERSION\n"
                "FROM localhost:5001/node:${NODE_VERSION}-alpine AS builder\n"
                "COPY sample/frontend/package.json sample/frontend/package-lock.json ./\n"
                "RUN npm ci\n")

    def tearDown(self) -> None:
        self.temporary_directory.cleanup()

    def _write(self, relative_path: str, content: str) -> None:
        path = self.repository / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def test_monolith_requires_an_explicit_target_outside_product_release(self):
        self._write("monolith/go.mod", "module github.com/addp/monolith\n")
        self._write("monolith/cmd/server/main.go", "package main\n")
        self.assertIn("monolith: explicit compiler target is missing", MODULE.validate_registration(self.repository))
        script = self.repository / "scripts/build/compile.sh"
        script.write_text(script.read_text() + 'if [ "$SELECTED_SERVICES" = monolith ]; then\n    SERVICES=("monolith:monolith")\nfi\n')
        errors = MODULE.validate_registration(self.repository)
        self.assertIn("monolith: missing isolated offline packaging target", errors)
        self.assertIn("monolith: missing dedicated runtime image", errors)
        self.assertIn("monolith: missing explicit site installer package", errors)
        self.assertIn("monolith: missing formal standalone release package", errors)
        self._write("monolith/deployment.py", "")
        self._write("monolith/site.conf", "")
        self._write("monolith/addp", "#!/bin/sh\n")
        (self.repository / "monolith/addp").chmod(0o755)
        self._write("monolith/Dockerfile.prebuilt", 'ENTRYPOINT ["/app/monolith"]\n')
        with (self.repository / "Makefile").open("a") as makefile:
            makefile.write("\npackage-monolith-site: package-monolith\n\tpython3 monolith/deployment.py package\n"
                           "\npackage-monolith:\n\tdocker build -f monolith/Dockerfile.prebuilt .\n"
                           "\tdocker compose config --no-interpolate\n\tdocker image save image\n"
                           "\npackage-monolith-release: package-monolith-site\n"
                           "\tpython3 monolith/deployment.py release\n")
        self.assertEqual([], MODULE.validate_registration(self.repository))
        script.write_text(script.read_text().replace("SERVICES=(\n", 'SERVICES=(\n    "monolith:monolith"\n'))
        self.assertIn("monolith: prototype must stay out of the default release", MODULE.validate_registration(self.repository))

    def test_cmake_tests_require_root_and_ci_registration(self):
        self._write("engines/native/CMakeLists.txt", "project(native LANGUAGES CXX)\n")
        errors = MODULE.validate_registration(self.repository)
        self.assertIn("engines/native/CMakeLists.txt: Makefile target test-native is missing", errors)
        self.assertIn("engines/native/CMakeLists.txt: root test dependency test-native is missing", errors)
        self.assertIn("engines/native/CMakeLists.txt: Platform CI target test-native is missing", errors)
        makefile = self.repository / "Makefile"
        makefile.write_text(makefile.read_text() + "\ntest: test-native\ntest-native:\n\t@true\n")
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(workflow.read_text() + "  native-tests:\n    steps:\n      - name: Native unit tests\n        run: make test-native\n")
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_rejects_frontend_hardcoded_node_version(self):
        self._write("sample/frontend/Dockerfile", self.frontend_definition().replace("${NODE_VERSION}","18"))
        self.assertTrue(any("root NODE_VERSION" in error for error in MODULE.validate_registration(self.repository)))

    def test_rejects_frontend_unlocked_install_after_ci(self):
        self._write("sample/frontend/Dockerfile", self.frontend_definition()+"RUN npm install --no-save extra\n")
        self.assertIn("sample-frontend: frontend image must install exclusively through npm ci", MODULE.validate_registration(self.repository))

    def test_rejects_missing_lockfile_copy_before_install(self):
        self._write("sample/frontend/Dockerfile",self.frontend_definition().replace(" sample/frontend/package-lock.json", ""))
        self.assertIn("sample-frontend: frontend image must COPY package-lock.json before npm ci", MODULE.validate_registration(self.repository))

    def test_rejects_copying_host_frontend_dependencies(self):
        self._write("sample/frontend/Dockerfile",self.frontend_definition()+"COPY sample/frontend .\n")
        self.assertIn("sample-frontend: frontend image must COPY source inputs without host node_modules",MODULE.validate_registration(self.repository))

    def test_rejects_missing_locked_musl_platform_package(self):
        self._write("sample/frontend/package-lock.json",json.dumps({"packages": {}}))
        self.assertIn("sample-frontend: lockfile must include the Rollup linux-x64-musl package",MODULE.validate_registration(self.repository))

    def test_accepts_complete_registration(self) -> None:
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_rejects_missing_compile_and_image_registration(self) -> None:
        self._write("extra/backend/cmd/server/main.go", "package main\n")
        self._write("extra/frontend/package.json", "{}\n")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        errors = MODULE.validate_registration(self.repository)
        self.assertIn(
            "extra-backend: scripts/build/compile.sh registration is missing",
            errors,
        )
        self.assertIn(
            "extra/frontend/package.json: image registration extra-frontend is missing",
            errors,
        )

    def test_rejects_missing_product_build_ci_gate(self) -> None:
        self._write(".github/workflows/platform-ci.yml", "jobs: {}\n")
        self.assertIn(
            "Platform CI product-build job is missing",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_release_without_eligibility_gate(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        workflow.write_text(
            "jobs:\n  release-cli:\n    steps:\n"
            "      - uses: actions/attest@sha\n"
            "      - run: gh release create v1 artifact\n",
            encoding="utf-8",
        )
        errors = MODULE.validate_registration(self.repository)
        self.assertIn("CLI release eligibility job is missing", errors)
        self.assertIn("CLI GitHub Release must require release eligibility", errors)

    def test_rejects_missing_local_pre_tag_gate(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "check-cli-release:\n\t@python3 scripts/ci/check-release-eligibility.py --pre-tag\n\n",
                "",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile target check-cli-release is missing",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_version_prepare_gate(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "prepare-cli-release:\n\t@python3 scripts/ci/update-cli-version.py\n\n",
                "",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile target prepare-cli-release is missing",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_version_updater_test_registration(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "\t@python3 scripts/ci/update-cli-version_test.py\n",
                "",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile test-platform must run the CLI version updater tests",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_lifecycle_gate_registration(self) -> None:
        makefile = self.repository / "Makefile"
        original = makefile.read_text(encoding="utf-8")
        for removed, expected in (
            ("\t@$(MAKE) test-vector-topology-capacity-runner test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner} -j1 $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)\n",
             "Makefile test-platform must run dev lifecycle and Online checks together"),
            ("\t@bash scripts/test/dev-lifecycle-and-build.sh\n",
             "Makefile test-dev-lifecycle must run the dev lifecycle tests"),
            ('\t@[ "$${PLATFORM_FORMAT_DOCS:-}" = unaffected ] || $(MAKE) test-format-documentation\n',
             "Makefile test-platform must run test-format-documentation"),
            ("\t@cd common && GOWORK=off go test ./format/builtin -run '^TestFormatDocumentation$$' -count=1\n",
             "Makefile test-format-documentation must run the builtin registry/documentation contract"),
        ):
            with self.subTest(removed=removed):
                makefile.write_text(original.replace(removed, ""), encoding="utf-8")
                self.assertIn(expected, MODULE.validate_registration(self.repository))

    def test_format_documentation_gate_cannot_succeed_without_its_test(self) -> None:
        path = self.repository / "common/format/builtin/documentation_test.go"
        original = path.read_text()
        for replacement in (None, original.replace("TestFormatDocumentation", "TestRenamed")):
            with self.subTest(replacement=replacement):
                if replacement is None:
                    path.unlink()
                else:
                    path.write_text(replacement)
                self.assertIn(
                    "Common builtin must define TestFormatDocumentation for the T0 gate",
                    MODULE.validate_registration(self.repository),
                )

    def test_ownership_regressions_cannot_be_removed_from_standard_gates(self) -> None:
        makefile = self.repository / "Makefile"
        original = makefile.read_text()
        for target, test_class in (
            ("test-execution-fixtures", "ExecutionFixtureGateTest"),
            ("test-projection-store-ownership", "ProjectionStoreGateTest"),
        ):
            for removed, expected in (
                (f"\t@$(MAKE) {target}\n", f"Makefile test-platform must run {target}"),
                (f"\t@python3 scripts/test/schema-ownership-gates_test.py {test_class}\n",
                 f"Makefile {target} must run its regression tests and repository check"),
            ):
                with self.subTest(removed=removed):
                    makefile.write_text(original.replace(removed, ""))
                    self.assertIn(expected, MODULE.validate_registration(self.repository))
        makefile.write_text(original)
        (self.repository / "scripts/test/schema-ownership-gates_test.py").unlink()
        self.assertIn("scripts/test/schema-ownership-gates_test.py is missing", MODULE.validate_registration(self.repository))

    def test_platform_ripgrep_preparation_is_required_before_the_gate(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        install = "          sudo apt-get install -y --no-install-recommends ripgrep\n"
        for changed in (
            original.replace(install, ""),
            original.replace(install, "").replace("      - run: make test-platform-checks\n", "      - run: make test-platform-checks\n" + install),
        ):
            with self.subTest(workflow=changed):
                workflow.write_text(changed)
                self.assertIn("Platform CI must install ripgrep before make test-platform-checks", MODULE.validate_registration(self.repository))

    def test_platform_tools_use_only_ubuntu_when_missing(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        for step, tools, packages in (
            ("Install platform check dependencies", ("rg", "openssl"), ("ripgrep", "openssl")),
            ("Check backend source contracts", ("rg",), ("ripgrep",)),
        ):
            block = workflow.split(f"      - name: {step}\n", 1)[1].split("        run: |\n", 1)[1]
            script = textwrap.dedent(block.split("\n      - ", 1)[0]).split("\nmake ", 1)[0]
            for missing in (None, *tools):
                with self.subTest(step=step, missing=missing), tempfile.TemporaryDirectory() as directory:
                    root = Path(directory)
                    for tool in tools:
                        if tool != missing:
                            (root / tool).symlink_to("/usr/bin/true")
                    sudo = root / "sudo"
                    sudo.write_text("#!/bin/bash\necho \"$@\"\n"
                                    'if [[ $2 == install ]]; then /bin/ln -s /usr/bin/true "$MISSING"; fi\n')
                    sudo.chmod(0o755)
                    env = {"PATH": directory, "MISSING": str(missing or "")}
                    result = subprocess.run(["/bin/bash", "-ec", script], cwd=root, env=env,
                                            text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    calls = [line.split() for line in result.stdout.splitlines() if line.startswith("apt-get ")]
                    self.assertEqual([args[1] for args in calls], ["update", "install"] if missing else [])
                    for args in calls:
                        self.assertIn("Dir::Etc::sourcelist=/etc/apt/sources.list.d/ubuntu.sources", args)
                        self.assertIn("Dir::Etc::sourceparts=-", args)
                        self.assertNotIn("--allow-unauthenticated", args)
                    if missing:
                        self.assertEqual(calls[-1][-len(packages):], list(packages))
                        sudo.write_text("#!/bin/bash\nexit 100\n")
                        (root / missing).unlink()
                        failed = subprocess.run(["/bin/bash", "-ec", script], cwd=root, env=env, capture_output=True)
                        self.assertEqual(failed.returncode, 100)

    def test_native_prerequisites_use_ubuntu_and_propagate_apt_errors(self):
        for workflow, job, step, packages in (
            ("platform-ci", "ai-workflow-tests", "Install GDAL system libraries",
             ["-y", "gdal-bin", "libgdal-dev", "pkg-config"]),
            ("platform-ci", "raster-mosaic-runtime-tests", "Install GDAL system libraries",
             ["-y", "gdal-bin", "libgdal-dev", "pkg-config"]),
            ("platform-ci", "geopython-workflow-tests", "Install GDAL system libraries",
             ["-y", "gdal-bin", "libgdal-dev", "libhdf5-dev", "libnetcdf-dev", "libaec-dev",
              "build-essential", "pkg-config", "unixodbc", "odbc-mdbtools"]),
            ("platform-ci", "supermap-workflow-core-tests", "Prepare C++ protocol dependencies",
             ["-y", "cmake", "nlohmann-json3-dev"]),
            ("platform-ci", "document-workflow-tests", "Install Document native system libraries",
             ["-y", "--no-install-recommends", "libfontconfig1", "libcairo2", "libcups2t64",
              "libdbus-1-3", "libnspr4", "libnss3", "libsm6", "libx11-6", "libxext6",
              "libxinerama1", "libxrender1", "libxcb1", "libxslt1.1", "libgpgme11t64", "libgpgmepp6t64"]),
            ("release-and-t2-gates", "common-nfs-publication", "Install native NFS server",
             ["-y", "nfs-kernel-server", "nfs-common"]),
            ("release-and-t2-gates", "duckdb-postgres-scanner", "Install native build dependencies",
             ["-y", "--no-install-recommends", "cmake", "ninja-build", "bison", "flex", "patch", "libssl-dev"]),
            ("release-and-t2-gates", "common-postgres", "Prepare PostgreSQL snapshot client",
             ["-y", "--no-install-recommends", "postgresql-client"]),
        ):
            source = (SCRIPT.parents[2] / f".github/workflows/{workflow}.yml").read_text()
            job_body = re.split(r"(?m)^  [a-z0-9-]+:$", source.split(f"  {job}:\n", 1)[1], maxsplit=1)[0]
            target = job_body.split(f"      - name: {step}\n", 1)[1]
            script = textwrap.dedent(target.split("        run: |\n", 1)[1].split("\n      - ", 1)[0])
            with self.subTest(job=job), tempfile.TemporaryDirectory() as directory:
                sudo = Path(directory) / "sudo"
                sudo.write_text('#!/bin/bash\necho "$@"\nif [[ $2 == "$FAIL" ]]; then exit 100; fi\n')
                sudo.chmod(0o755)
                options = ["-o", "Dir::Etc::sourcelist=/etc/apt/sources.list.d/ubuntu.sources",
                           "-o", "Dir::Etc::sourceparts=-"]
                expected = [
                    ["apt-get", "update", *options, "--error-on=any", "-o", "APT::Get::List-Cleanup=false"],
                    ["apt-get", "install", *options, *packages],
                ]
                for fail in ("", "update", "install"):
                    result = subprocess.run(["/bin/bash", "-ec", script], cwd=directory,
                                            env={"PATH": directory, "FAIL": fail}, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 100 if fail else 0, result.stderr)
                    self.assertEqual([line.split() for line in result.stdout.splitlines()],
                                     expected[:1] if fail == "update" else expected)

    def test_platform_whitespace_step_runs_before_dependencies(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        step = "      - id: changed-whitespace\n        run: python3 scripts/test/changed-gate.py --platform-ci\n"
        for changed in (
            original.replace(step, "").replace("      - run: make test-platform-checks\n", step + "      - run: make test-platform-checks\n"),
            original.replace(step, step.replace("        run:", "        if: false\n        run:")),
        ):
            with self.subTest(workflow=changed):
                workflow.write_text(changed)
                self.assertIn("Platform CI must check whitespace immediately after checkout", MODULE.validate_registration(self.repository))

    def test_expensive_platform_jobs_use_a_successful_validated_scope(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        source_error = "Platform CI must run and validate the shared scope before build runners are allocated"
        for old, new, error in (
            ("      scope: ${{ steps.scope.outputs.scope }}", "      scope: full", source_error),
            ("            full|documentation) ;;", "            *) ;;", source_error),
            ("  platform-build-scope:\n", "  platform-build-scope:\n    continue-on-error: true\n", source_error),
            ("    if: needs.platform-build-scope.outputs.go_workspace == 'true' || needs.platform-build-scope.outputs.cdc_jvm == 'true'",
             "    if: needs.platform-build-scope.outputs.scope == 'full' && (needs.platform-build-scope.outputs.go_workspace == 'true' || needs.platform-build-scope.outputs.cdc_jvm == 'true')",
             "Platform CI Go workspace must depend on successful input selection before running"),
            ("  go-tests:\n    needs: platform-build-scope\n", "  go-tests:\n",
             "Platform CI Go workspace must depend on successful input selection before running"),
            ("  product-build:\n    needs: platform-build-scope\n    if: needs.platform-build-scope.outputs.images != ''",
             "  product-build:\n    needs: platform-build-scope\n    if: always()",
             "Platform CI product build must depend on successful input selection before running"),
        ):
            with self.subTest(old=old):
                self.assertIn(old, original)
                workflow.write_text(original.replace(old, new, 1))
                self.assertIn(error, MODULE.validate_registration(self.repository))

    def test_platform_admission_guard_preserves_shared_scope_contract(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        guarded = original.replace(
            "  platform-build-scope:\n",
            "  platform-build-scope:\n    if: github.event_name != 'pull_request' || github.event.label.name == 'ci-deep-ready'\n",
            1,
        )
        workflow.write_text(guarded)
        try:
            self.assertNotIn(
                "Platform CI must run and validate the shared scope before build runners are allocated",
                MODULE.validate_registration(self.repository),
            )
        finally:
            workflow.write_text(original)

    def test_platform_admission_guard_allows_schedule_step_condition(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        guarded = original.replace(
            "  platform-build-scope:\n",
            "  platform-build-scope:\n    if: github.event_name != 'pull_request' || github.event.label.name == 'ci-deep-ready'\n",
            1,
        )
        workflow.write_text(guarded)
        try:
            errors = MODULE.validate_registration(self.repository)
            self.assertNotIn(
                "Platform CI must run and validate the shared scope before build runners are allocated",
                errors,
            )
        finally:
            workflow.write_text(original)

    def test_selection_checkout_depth_is_limited_to_pr_merges(self):
        for filename, job in (("platform-ci", "platform-build-scope"), ("release-and-t2-gates", "selection")):
            workflow = self.repository / f".github/workflows/{filename}.yml"
            original = workflow.read_text()
            prefix, rest = original.split(f"  {job}:\n", 1)
            for depth in ("&& 1 || 0", "&& 2 || 2", "&& 0 || 0"):
                with self.subTest(job=job, depth=depth):
                    workflow.write_text(prefix + f"  {job}:\n" + rest.replace("&& 2 || 0", depth, 1))
                    self.assertTrue(any("selection must fetch both PR merge parents" in error
                                        for error in MODULE.validate_registration(self.repository)))
            workflow.write_text(original)

    def test_metadata_summary_step_does_not_change_scope_contract(self):
        scope = (
            "      - name: Write CI selection summary\n"
            "        if: always()\n"
            "        env:\n"
            "          ADDP_CI_META_ONLY: true\n"
            "        run: python3 scripts/ci/write-selection-summary.py\n"
        )
        self.assertEqual("", MODULE.without_metadata_steps(scope))

    def test_selector_jobs_allow_runner_startup_jitter(self):
        for filename, job in (("platform-ci", "platform-build-scope"), ("release-and-t2-gates", "selection")):
            workflow = (SCRIPT.parents[2] / f".github/workflows/{filename}.yml").read_text()
            match = re.search(
                rf"(?ms)^  {re.escape(job)}:\n.*?^    timeout-minutes: (\d+)\s*$",
                workflow,
            )
            self.assertIsNotNone(match, filename)
            self.assertGreaterEqual(int(match.group(1)), 10, filename)

    def test_platform_checkout_and_image_selection_precede_preflight(self):
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        for old, new, message in (
            ("&& 2 || 0", "&& 1 || 0", "fetch both PR merge parents"),
            ("&& 2 || 0", "&& 2 || 2", "fetch both PR merge parents"),
            ("id: image_control", "id: missing", "select image scope before preflight"),
            ("--image-control-scope", "--other", "select image scope before preflight"),
        ):
            with self.subTest(change=new):
                workflow.write_text(original.replace(old, new, 1))
                self.assertTrue(any(message in error for error in MODULE.validate_registration(self.repository)))

    def test_full_pr_checks_need_history_before_source_review(self):
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        without_history = original.replace(self.HISTORY, "")
        for changed in (
            without_history,
            original.replace("prepare-platform-sources.py", "missing.py"),
            original.replace("steps.changed-whitespace.outputs.online_targets", "other", 1),
            original.replace("steps.platform-sources.outputs.objects == ''", "false"),
            without_history.replace("  platform-build-scope:\n", self.HISTORY + "  platform-build-scope:\n"),
            original.replace(self.HISTORY, self.HISTORY.replace("fetch-depth: 0", "fetch-depth: 2")),
            original.replace(self.HISTORY, self.HISTORY.replace("persist-credentials: false", "persist-credentials: true")),
            original.replace(self.HISTORY, self.HISTORY.replace(" != 'true'", " == 'true'")),
            original.replace(self.HISTORY, self.HISTORY.replace("        with:", "        continue-on-error: true\n        with:")),
        ):
            with self.subTest(change=changed):
                workflow.write_text(changed)
                self.assertIn("Platform CI must prepare historical sources after preflight with full checkout fallback",
                              MODULE.validate_registration(self.repository))

    def test_platform_preflight_is_required_before_toolchain_preparation(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        scope = "        if: steps.changed-whitespace.outputs.scope == 'full' && steps.changed-whitespace.outputs.platform_checks != 'build-registration'\n"
        step = "      - id: platform-preflight\n" + scope + self.PREFLIGHT
        go_setup = "      - uses: actions/setup-go@sha\n        if: steps.changed-whitespace.outputs.platform_checks == 'full'\n"
        for changed in (
            original.replace(step, ""),
            original.replace(step + self.HISTORY + go_setup, go_setup + step + self.HISTORY),
            original.replace("preflight|selector)", "preflight)"),
            original.replace("test-files) python3 scripts/test/platform_test_scope.py", "test-files) true"),
            original.replace("BASE_REF: ${{ steps.changed-whitespace.outputs.base }}", "BASE_REF: HEAD"),
            original.replace("                    python3 scripts/ci/select-module-gate_test.py", "                    true"),
            original.replace("module-test) python3 scripts/ci/select-module-gate_test.py", "module-test) true"),
            original.replace("SELECTOR_SUITE: ${{ steps.changed-whitespace.outputs.selector_suite }}", "SELECTOR_SUITE: online"),
            original.replace("*) make test-platform-preflight", "*) true"),
            original.replace('&& "$IMAGE_ONLY" == true', ""),
            original.replace("python3 scripts/ci/select-image-services_test.py", "true", 1),
            original.replace("PLATFORM_CHECKS: ${{ steps.changed-whitespace.outputs.platform_checks }}", "PLATFORM_CHECKS: frontend"),
            original.replace("python3 scripts/ci/check-build-registration.py --repository .", "true"),
            original.replace(scope, scope.replace("build-registration", "frontend")),
            original.replace(step, step.replace("        run:", "        if: false\n        run:")),
            original.replace(step, step + "        continue-on-error: true\n"),
        ):
            with self.subTest(workflow=changed):
                workflow.write_text(changed)
                self.assertIn("Platform CI must run platform preflight once, immediately after whitespace checks",
                              MODULE.validate_registration(self.repository))

    def test_preflight_checks_actual_registration_and_preserves_full_fallback(self):
        command = textwrap.dedent(self.PREFLIGHT.split("        run: |\n", 1)[1])
        stub = """
python3() { echo "$1"; }
bash() { echo "$2"; }
make() { echo "$1"; }
"""
        image_env = dict(os.environ, PLATFORM_CHECKS="full", IMAGE_ONLY="true", SELECTOR_SUITE="image-evidence")
        for change in ({"IMAGE_ONLY": ""}, {"IMAGE_ONLY": "false"}, {"SELECTOR_SUITE": ""},
                       {"SELECTOR_SUITE": "unknown"}, {"PLATFORM_CHECKS": "unknown"}, {}):
            with self.subTest(change=change):
                result = subprocess.run(["bash", "-e", "-c", stub + command], env=image_env | change,
                                        check=True, text=True, capture_output=True)
                self.assertEqual(result.stdout.splitlines(), ["test-platform-preflight"] if change else [
                    "scripts/ci/check-python-ci-registration.py", "scripts/build/build-images.sh",
                    "scripts/ci/check-build-registration.py", "scripts/ci/select-image-services_test.py", "-m",
                ])
        files_env = image_env | {"PLATFORM_CHECKS": "test-files", "IMAGE_ONLY": "false"}
        scoped = subprocess.run(["bash", "-e", "-c", stub + command], env=files_env, check=True,
                                text=True, capture_output=True)
        self.assertEqual(scoped.stdout.splitlines(), ["scripts/test/platform_test_scope.py"])
        failed = subprocess.run(["bash", "-e", "-c", stub + "python3() { return 17; }\n" + command],
                                env=files_env, capture_output=True)
        self.assertEqual(failed.returncode, 17)
        reject = 'python3() { if [[ "$1" == scripts/ci/select-image-services_test.py ]]; then return 31; fi; }\n'
        failed = subprocess.run(["bash", "-e", "-c", stub + reject + command], env=image_env, capture_output=True)
        self.assertEqual(failed.returncode, 31)
        for scope in ("system", "transfer", "orchestrator", "gateway", "frontend", "raster-curvature", "raster-histogram",
                      "online-contracts", "external-format", "preflight", "selector", "full", "", "unknown"):
            with self.subTest(scope=scope):
                result = subprocess.run(["bash", "-e", "-c", stub + command], check=True,
                                        env={**os.environ, "PLATFORM_CHECKS": scope, "SELECTOR_SUITE": ""}, text=True, capture_output=True)
                expected = (["test-platform-preflight"] if scope in {"full", "", "unknown"} else [
                    "scripts/ci/check-python-ci-registration.py", "scripts/build/build-images.sh",
                    "scripts/ci/check-build-registration.py",
                ])
                if scope == "selector":
                    expected.extend(["scripts/ci/select-image-services_test.py", "scripts/ci/select-module-gate_test.py",
                                     "scripts/test/changed-gate_test.py"])
                self.assertEqual(result.stdout.splitlines(), expected)
        for suite, expected in (
            ("module-test", ["scripts/ci/select-module-gate_test.py"]),
            ("change-test", ["scripts/test/changed-gate_test.py"]),
            ("online", ["scripts/test/changed-gate_test.py"]),
            ("unknown", ["scripts/ci/select-image-services_test.py", "scripts/ci/select-module-gate_test.py",
                         "scripts/test/changed-gate_test.py"]),
        ):
            env = {**os.environ, "PLATFORM_CHECKS": "selector", "SELECTOR_SUITE": suite}
            result = subprocess.run(["bash", "-e", "-c", stub + command], check=True, env=env,
                                    text=True, capture_output=True)
            self.assertEqual(result.stdout.splitlines(), [
                "scripts/ci/check-python-ci-registration.py", "scripts/build/build-images.sh",
                "scripts/ci/check-build-registration.py", *expected,
            ])
        failed = subprocess.run(["bash", "-e", "-c", stub + """
python3() {
  echo "$1"
  if [[ "$1" == scripts/ci/select-module-gate_test.py ]]; then return 17; fi
}
""" + command], env={**os.environ, "PLATFORM_CHECKS": "selector", "SELECTOR_SUITE": "module-test"}, text=True, capture_output=True)
        self.assertEqual(failed.returncode, 17)
        self.assertEqual(failed.stdout.splitlines()[-1], "scripts/ci/select-module-gate_test.py")
        failed = subprocess.run(["bash", "-e", "-c", stub + "python3() { return 23; }\n" + command],
                                env={**os.environ, "PLATFORM_CHECKS": "system"}, text=True, capture_output=True)
        self.assertEqual((failed.returncode, failed.stdout), (23, ""))

    def test_platform_checks_require_successful_preflight_without_repeating_it(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        step = "      - run: make test-platform-checks\n"
        for replacement in ("", step + "        if: always()\n", step + "      - run: make test-platform\n",
                            step + "        continue-on-error: true\n"):
            with self.subTest(replacement=replacement):
                workflow.write_text(original.replace(step, replacement))
                self.assertIn("Platform CI must run the remaining checks once after a successful preflight",
                              MODULE.validate_registration(self.repository))

    def test_platform_checks_require_online_selection_from_scope_step(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        for field in ("steps.changed-whitespace.outputs.online_targets", "steps.changed-whitespace.outputs.format_docs",
                      "steps.platform-sources.outputs.objects"):
            workflow.write_text(original.replace(field, "other"))
            self.assertIn("Platform CI must run the remaining checks once after a successful preflight",
                          MODULE.validate_registration(self.repository))

    def test_platform_job_cannot_skip_or_mask_shared_online_checks(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        job = "  platform-consistency:\n"
        for control in ("if: false", "continue-on-error: true", "needs: execution-online-ci-runner"):
            with self.subTest(control=control):
                workflow.write_text(original.replace(job, job + f"    {control}\n"))
                self.assertIn("Platform consistency may only skip verified documentation or covered main pushes",
                              MODULE.validate_registration(self.repository))

        for guard in ("needs.platform-build-scope.outputs.documentation_checked != 'true' && ",
                      "steps.scope.outcome == 'success' && ", "steps.scope.outputs.base != '' && ",
                      "steps.scope.outputs.platform_checks == 'documentation' && ",
                      "steps.scope.outputs.documentation_checked == 'true'", "github.event_name != 'push' || ", "needs.platform-build-scope.result != 'success' || ",
                      "steps.images.outputs.platform_plan == format('online:{0}', steps.scope.outputs.online_targets) && ", "steps.scope.outputs.format_docs == '' && "):
            with self.subTest(guard=guard):
                self.assertIn(guard, original)
                workflow.write_text(original.replace(guard, ""))
                self.assertIn("Platform consistency may only skip verified documentation or covered main pushes",
                              MODULE.validate_registration(self.repository))

    def test_platform_cannot_keep_lifecycle_while_omitting_online_checks(self) -> None:
        makefile = self.repository / "Makefile"
        original = makefile.read_text()
        invocation = "$(MAKE) test-vector-topology-capacity-runner test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner} -j1 $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)"
        for replacement in ("$(MAKE) test-dev-lifecycle", invocation + " || true",
                            invocation.replace("$(PLATFORM_PREFLIGHT)", "success"),
                            invocation.replace("-o test-gate-selection-unit", "-o test-online-registration-unit")):
            with self.subTest(replacement=replacement):
                makefile.write_text(original.replace(invocation, replacement))
                self.assertIn("Makefile test-platform must run dev lifecycle and Online checks together",
                              MODULE.validate_registration(self.repository))

    def test_platform_requires_the_same_jobs_preflight_result(self):
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        for value in ("success", "${{ steps.platform-preflight.conclusion }}", ""):
            workflow.write_text(original.replace("${{ steps.platform-preflight.outcome }}", value))
            self.assertIn("Platform CI must run the remaining checks once after a successful preflight",
                          MODULE.validate_registration(self.repository))

    def test_platform_must_select_each_shared_online_owner(self) -> None:
        makefile = self.repository / "Makefile"
        original = makefile.read_text()
        for owner in ("test-online-core-runner", "test-raster-online-runner", "test-redis-core-online-runner", "test-notebook-storage-online-runner",
                      "test-online-registration-unit"):
            with self.subTest(owner=owner):
                makefile.write_text(original.replace(f" {owner}", ""))
                self.assertIn(f"Makefile test-online-runner must include {owner}",
                              MODULE.validate_registration(self.repository))

    def test_platform_requires_the_documentation_gate_and_scopes_toolchain_preparation(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        for source, replacement, message in (
            ("        run: make test-changed\n", "        run: 'true'\n",
             "Platform CI must run the shared documentation checks on the selected base"),
            ("          BASE_REF: ${{ steps.changed-whitespace.outputs.base }}\n", "",
             "Platform CI must run the shared documentation checks on the selected base"),
            ("      - uses: actions/setup-go@sha\n        if: steps.changed-whitespace.outputs.platform_checks == 'full'\n",
             "      - uses: actions/setup-go@sha\n", "Platform CI must restrict toolchain preparation to the full scope"),
        ):
            with self.subTest(source=source):
                workflow.write_text(original.replace(source, replacement))
                self.assertIn(message, MODULE.validate_registration(self.repository))

    def test_external_format_scope_requires_its_validation(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        original = workflow.read_text()
        validation = "        run: make test-format-documentation\n"
        workflow.write_text(original.replace(validation, "        run: true\n"))
        self.assertIn(
            "Platform CI must prepare Go and run the external format documentation check in its own scope",
            MODULE.validate_registration(self.repository),
        )

    def test_local_platform_gate_keeps_both_stages(self) -> None:
        makefile = self.repository / "Makefile"
        original = makefile.read_text()
        preflight = "\t@$(MAKE) test-platform-preflight\n"
        checks = "\t@$(MAKE) test-platform-checks\n"
        for changed in (original.replace(preflight, ""), original.replace(preflight + checks, checks + preflight)):
            with self.subTest(makefile=changed):
                makefile.write_text(changed)
                self.assertIn("Makefile test-platform must run both platform stages once in order",
                              MODULE.validate_registration(self.repository))
        makefile.write_text(original.replace("test-platform: check-node-runtime", "test-platform:"))
        self.assertIn("Makefile test-platform must validate the local Node runtime before both stages",
                      MODULE.validate_registration(self.repository))

    def test_rejects_shallow_product_checkout(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "          fetch-depth: 0\n", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Platform CI product build must check out full Git history",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_product_image_verification(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "        run: make build-images IMAGE_BUILD_ARGS=\"--verify --services $IMAGE_SERVICES\"\n",
                "",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Platform CI must verify selected images through make build-images",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_product_image_selection(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "          services=$(make --no-print-directory select-image-services)\n",
                "",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Platform CI must run and validate the shared scope before build runners are allocated",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_product_image_diagnostics(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8")
            .replace("          ADDP_CI_SUMMARY_FILE: images.md\n", "")
            .replace("          details-file: images.md\n", ""),
            encoding="utf-8",
        )
        self.assertIn(
            "Platform CI product build must publish image diagnostics",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_go_workspace_diagnostics(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8")
            .replace("          ADDP_CI_SUMMARY_FILE: go.md\n", "")
            .replace("          details-file: go.md\n", ""),
            encoding="utf-8",
        )
        self.assertIn(
            "Platform CI Go workspace gate must publish module diagnostics",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_standard_registry_start(self) -> None:
        workflow = self.repository / ".github/workflows/platform-ci.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "      - run: make registry-start\n", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Platform CI product build must start the standard local registry",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_go_test_without_module_tidy_gate(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "\ntest-go:\n\t@echo $${ADDP_CI_SUMMARY_FILE:-}; GOWORK=off go mod tidy -diff\n", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile target test-go must reject untidy Go module files",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_retired_make_target(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8")
            + "\nbuild-release:\n\t@echo old route\n",
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile retired target still exists: build-release",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_retired_lifecycle_target(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8")
            + "\nup-full:\n\t@docker compose up -d\n",
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile retired target still exists: up-full",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_makefile_script(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8")
            + "\nmissing-script:\n\t@bash scripts/missing.sh\n",
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile references missing script: scripts/missing.sh",
            MODULE.validate_registration(self.repository),
        )

    def test_makefile_script_references_ignore_nested_script_directories(self) -> None:
        references = MODULE.makefile_script_references(
            "\t@bash scripts/root.sh\n\t@bash -n business/scripts/start.sh\n"
        )

        self.assertEqual({"scripts/root.sh"}, references)

    def test_makefile_script_references_ignore_paths_inside_search_needles(self) -> None:
        references = MODULE.makefile_script_references(
            "\t@grep -Fq 'bash scripts/start.sh -kingbase' business/README.md\n"
            "\t@bash scripts/real.sh\n"
        )

        self.assertEqual({"scripts/real.sh"}, references)

    def test_rejects_module_makefile(self) -> None:
        self._write("sample/Makefile", "build:\n\t@echo duplicate\n")
        subprocess.run(
            ["git", "add", "sample/Makefile"], cwd=self.repository, check=True
        )
        self.assertIn(
            "sample/Makefile: module Makefile duplicates the root build entry point",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_image_build_definition(self) -> None:
        (self.repository / "sample/frontend/Dockerfile").unlink()
        self.assertIn(
            "sample-frontend: image build definition does not exist: "
            "sample/frontend/Dockerfile",
            MODULE.validate_registration(self.repository),
        )

    def test_accepts_untracked_image_build_definition_before_first_commit(self) -> None:
        subprocess.run(
            ["git", "rm", "--cached", "sample/frontend/Dockerfile"],
            cwd=self.repository,
            check=True,
            capture_output=True,
        )
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_rejects_mismatched_compiled_binary(self) -> None:
        self._write(
            "sample/backend/Dockerfile.prebuilt",
            "FROM scratch\n"
            "COPY dist/${BUILD_TYPE}-${GOOS}-${BUILD_ARCH}/wrong ./server\n",
        )
        self.assertIn(
            "sample-backend: sample/backend/Dockerfile.prebuilt does not COPY "
            "compiled binary sample from "
            "dist/${BUILD_TYPE}-${GOOS}-${BUILD_ARCH}",
            MODULE.validate_registration(self.repository),
        )

    def test_python_backends_use_source_dockerfile(self) -> None:
        self.assertEqual(
            ("agent/backend/Dockerfile", None, "."),
            MODULE.image_build_definition("agent-backend", "agent/backend"),
        )
        self.assertEqual(
            ("copilot/Dockerfile", None, "."),
            MODULE.image_build_definition("copilot-backend", "copilot"),
        )

    def test_spark_runtime_uses_shared_python_build_context(self) -> None:
        self.assertEqual(
            (
                "engines/spark-workflow/Dockerfile",
                None,
                ".",
            ),
            MODULE.image_build_definition(
                "spark-workflow-engine", "engines/spark-workflow"
            ),
        )

    def test_rejects_copy_source_missing_from_build_context(self) -> None:
        self._write(
            "sample/frontend/Dockerfile",
            "FROM scratch\nCOPY missing-package.json ./package.json\n",
        )
        self.assertIn(
            "sample-frontend: sample/frontend/Dockerfile:2 COPY source is "
            "missing from build context .: missing-package.json",
            MODULE.validate_registration(self.repository),
        )

    def test_accepts_untracked_copy_source_before_first_commit(self) -> None:
        self._write("sample/frontend/runtime-config.json", "{}\n")
        self._write(
            "sample/frontend/Dockerfile",
            self.frontend_definition() + "COPY sample/frontend/runtime-config.json ./runtime-config.json\n",
        )
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_shared_launch_utility_must_compile_and_ship_with_application(self):
        self._write("common/cmd/runtime-log/main.go", "package main\n")
        self.assertIn("runtime-log: scripts/build/compile.sh registration is missing", MODULE.validate_registration(self.repository))
        self._write("scripts/build/compile.sh", 'SERVICES=(\n    "sample-backend:sample/backend"\n    "runtime-log:common"\n)\n')
        error = "sample-backend: sample/backend/Dockerfile.prebuilt must COPY shared runtime-log utility with --chmod=0755"
        self.assertIn(error, MODULE.validate_registration(self.repository))
        path = self.repository / "sample/backend/Dockerfile.prebuilt"
        original = path.read_text()
        binary = "dist/${BUILD_TYPE}-${GOOS}-${BUILD_ARCH}/runtime-log ./runtime-log\n"
        path.write_text(original + "COPY " + binary)
        self.assertIn(error, MODULE.validate_registration(self.repository))
        path.write_text(original + "COPY --chmod=0755 " + binary)
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_accepts_untracked_auxiliary_dockerfile_before_first_commit(self) -> None:
        path = next(iter(MODULE.AUXILIARY_DOCKERFILES))
        subprocess.run(
            ["git", "rm", "--cached", path],
            cwd=self.repository,
            check=True,
            capture_output=True,
        )
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_rejects_copy_source_excluded_by_dockerignore(self) -> None:
        self._write(".dockerignore", "**/package.json\n")
        self._write(
            "sample/frontend/Dockerfile",
            "FROM scratch\nCOPY sample/frontend/package.json ./package.json\n",
        )
        self.assertIn(
            "sample-frontend: sample/frontend/Dockerfile:2 COPY source is "
            "excluded by ./.dockerignore: sample/frontend/package.json",
            MODULE.validate_registration(self.repository),
        )

    def test_dockerignore_negation_restores_copy_source(self) -> None:
        self._write(
            ".dockerignore",
            "**/package.json\n!sample/frontend/package.json\n",
        )
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_seeded_base_images_use_target_alias(self) -> None:
        self.assertEqual(
            {"node:20-alpine", "debian-slim:latest"},
            MODULE.seeded_base_images(
                'local base_images=(\n'
                '    "node:20-alpine"\n'
                '    "debian:bookworm-slim=debian-slim:latest"\n'
                ")\n"
            ),
        )

    def test_rejects_unseeded_local_registry_base_image(self) -> None:
        self._write(
            "sample/frontend/Dockerfile",
            "FROM localhost:5001/node:22-alpine\n",
        )
        self.assertIn(
            "sample-frontend: base image localhost:5001/node:22-alpine is not "
            "registered in seed_base_images",
            MODULE.validate_registration(self.repository),
        )

    def test_accepts_seeded_alias_from_build_argument(self) -> None:
        build_script = self.repository / "scripts/build/build-images.sh"
        build_script.write_text(
            build_script.read_text(encoding="utf-8").replace(
                '        "python:3.12-slim"',
                '        "python:3.12-slim"\n'
                '        "node:22-alpine=custom-node:22"',
            ),
            encoding="utf-8",
        )
        self._write(
            "sample/frontend/Dockerfile",
            self.frontend_definition() +
            "ARG BASE_IMAGE=localhost:5001/custom-node:22\n"
            "FROM ${BASE_IMAGE} AS alias\n"
            "FROM alias\n",
        )
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_rejects_latest_seed_source_and_target(self) -> None:
        build_script = self.repository / "scripts/build/build-images.sh"
        build_script.write_text(
            build_script.read_text(encoding="utf-8").replace(
                '        "python:3.12-slim"',
                '        "python:latest=python-runtime:latest"',
            ),
            encoding="utf-8",
        )
        errors = MODULE.validate_registration(self.repository)
        self.assertIn(
            "seed_base_images source uses floating latest tag: python:latest",
            errors,
        )
        self.assertIn(
            "seed_base_images target uses floating latest tag: python-runtime:latest",
            errors,
        )

    def test_rejects_latest_local_registry_base_image(self) -> None:
        self._write(
            "sample/frontend/Dockerfile",
            "FROM localhost:5001/python:latest\n",
        )
        self.assertIn(
            "sample-frontend: base image localhost:5001/python:latest uses "
            "floating latest tag",
            MODULE.validate_registration(self.repository),
        )

    def test_dockerfile_ignore_rules_are_not_image_build_entries(self) -> None:
        for path in ("sample/backend/Dockerfile.prebuilt.dockerignore", "sample/frontend/Dockerfile.dockerignore"):
            self._write(path, "# No excluded sources\n")
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_dockerfile_specific_ignore_takes_precedence(self) -> None:
        path = "sample/frontend/Dockerfile.dockerignore"
        self._write(".dockerignore", "**/package.json\n")
        self._write(path, "# The context's root ignore does not apply\n")
        self.assertEqual([], MODULE.validate_registration(self.repository))
        self._write(path, "**/package.json\n")
        self.assertTrue(any(f"excluded by {path}: sample/frontend/package.json" in error
                            for error in MODULE.validate_registration(self.repository)))

    def test_rejects_unclassified_dockerfile(self) -> None:
        self._write("legacy/Dockerfile", "FROM scratch\n")
        subprocess.run(
            ["git", "add", "legacy/Dockerfile"], cwd=self.repository, check=True
        )
        self.assertIn(
            "legacy/Dockerfile: Dockerfile is not registered or classified as auxiliary",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_hardcoded_rollup_architecture(self) -> None:
        self._write(
            "sample/frontend/Dockerfile",
            "FROM scratch\nRUN npm install @rollup/rollup-linux-arm64-musl\n",
        )
        self.assertIn(
            "sample/frontend/Dockerfile: Rollup native package architecture must be selected dynamically",
            MODULE.validate_registration(self.repository),
        )


class ImageBuildRuntimeTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='addp-image-builder-test-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.builder = self.root / 'scripts/build/build-images.sh'
        self.builder.parent.mkdir(parents=True)
        shutil.copyfile(SCRIPT.parents[1] / 'build/build-images.sh', self.builder)
        helper = self.root / 'scripts/utils/node-runtime.sh'
        helper.parent.mkdir(parents=True)
        shutil.copyfile(SCRIPT.parents[2] / 'scripts/utils/node-runtime.sh', helper)
        (self.root / '.node-version').write_text('24\n')
        self.services = ['console', 'system-frontend', 'manager-frontend', 'standard-frontend']
        for module in ('console', 'system', 'manager', 'standard'):
            directory = self.root / module / 'frontend'
            directory.mkdir(parents=True)
            (directory / 'Dockerfile').write_text('ARG NODE_VERSION\nFROM localhost:5001/node:${NODE_VERSION}-alpine\n')
        self.bin = self.root / 'fake-bin'
        self.bin.mkdir()
        executable = self.bin / 'docker'
        executable.write_text('''#!/usr/bin/env python3
import fcntl, json, os, signal, subprocess, sys, time
from pathlib import Path
root=Path(os.environ['FAKE_STATE'])
args=sys.argv[1:]
if Path(sys.argv[0]).name=='curl':
    print('{"tags": []}')
    sys.exit(0)
if args[:2]==['image','inspect']:
    if '--format' in args:
        print(os.environ['FAKE_ARCH'])
        sys.exit(0)
    sys.exit(1)
if not args or args[0]!='build':
    sys.exit(0)
name=args[args.index('--tag')+1].split('/addp-')[1].split(':')[0]
def event(kind):
    with (root/'lock').open('a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX)
        with (root/'events').open('a') as output:
            output.write(json.dumps({'kind':kind,'name':name,'pid':os.getpid(),'group':os.getpgrp(),'args':args,
                                     'spark_pip_index':os.environ.get('SPARK_PIP_INDEX_URL')})+'\\n')
def interrupted(signum,frame):
    raise SystemExit(128+signum)
signal.signal(signal.SIGTERM,interrupted)
signal.signal(signal.SIGINT,interrupted)
event('start')
child=None
try:
    print(name+' log start',flush=True)
    if os.environ.get('FAKE_BLOCK')=='1':
        child=subprocess.Popen([sys.executable,'-c','import time; time.sleep(60)'])
        event('child')
        time.sleep(60)
    else:
        time.sleep(0.2)
    print(name+' log end',flush=True)
finally:
    if child:
        child.wait(timeout=10)
    if os.environ.get('FAKE_SIGNAL_TAIL')=='1':
        print(name+' log cancelled tail',flush=True)
    event('end')
sys.exit(9 if name==os.environ.get('FAKE_FAILURE') else 0)
''')
        executable.chmod(0o755)
        shutil.copyfile(executable, self.bin / 'curl')
        (self.bin / 'curl').chmod(0o755)
        node = self.bin / 'node'
        node.write_text('#!/bin/bash\nprintf \"v%s.0.0\\n\" \"${FAKE_NODE_MAJOR:-24}\"\n')
        node.chmod(0o755)
        self.env = dict(os.environ, PATH=str(self.bin)+os.pathsep+os.environ['PATH'],
                        FAKE_STATE=str(self.root), FAKE_ARCH='arm64' if os.uname().machine in ('arm64','aarch64') else 'amd64',
                        TMPDIR=str(self.root), ADDP_CI_SUMMARY_FILE=str(self.root/'summary'))

    def run_builder(self, *args, **extra):
        return subprocess.run(['bash',str(self.builder),'--verify','--services',','.join(self.services),*args],
                              env=dict(self.env,**extra),text=True,capture_output=True,timeout=20)

    def test_spark_public_index_reaches_only_the_spark_build_argument(self):
        spark = self.root / "engines/spark-workflow"
        spark.mkdir(parents=True)
        (spark / "Dockerfile").write_text("FROM scratch\n")
        self.services = ["spark-workflow-engine", "console"]
        index = "https://pypi.org/simple"
        result = self.run_builder(SPARK_PIP_INDEX_URL=index)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        builds = {row["name"]: row for row in self.events() if row["kind"] == "start"}
        spark_build = builds["spark-workflow-engine"]
        self.assertEqual(spark_build["spark_pip_index"], index)
        position = spark_build["args"].index("SPARK_PIP_INDEX_URL")
        self.assertEqual(spark_build["args"][position - 1], "--build-arg")
        self.assertNotIn("SPARK_PIP_INDEX_URL", builds["console"]["args"])

    def events(self):
        path = self.root/'events'
        return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

    def peak(self):
        active = maximum = 0
        for event in self.events():
            if event['kind']=='start': active+=1
            elif event['kind']=='end': active-=1
            maximum=max(maximum,active)
        self.assertEqual(0,active)
        return maximum

    def test_default_two_workers_use_root_node_version_and_isolated_logs(self):
        (self.root/'.node-version').write_text('26\n')
        result=self.run_builder(FAKE_NODE_MAJOR='26')
        self.assertEqual(0,result.returncode,result.stdout+result.stderr)
        self.assertEqual(2,self.peak())
        starts=[event for event in self.events() if event['kind']=='start']
        self.assertEqual(set(self.services),{event['name'] for event in starts})
        for event in starts: self.assertIn('NODE_VERSION=26',event['args'])
        markers=[line for line in result.stdout.splitlines() if ' log ' in line]
        for index in range(0,len(markers),2):
            self.assertEqual(markers[index].replace('start','end'),markers[index+1])
        self.assertIn('duration=',(self.root/'summary').read_text())
        self.assertEqual([],list(self.root.glob('addp-image-build.*')))

    def test_single_worker_uses_same_scheduler(self):
        result=self.run_builder('--jobs','1')
        self.assertEqual(0,result.returncode,result.stdout+result.stderr)
        self.assertEqual(1,self.peak())

    def test_single_worker_outputs_partial_log_before_build_finishes(self):
        process=subprocess.Popen(
            ['bash',str(self.builder),'--verify','--jobs','1','--services','console'],
            env=dict(self.env,FAKE_BLOCK='1'),stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,bufsize=0)
        output=b''
        try:
            deadline=time.monotonic()+10
            while time.monotonic()<deadline and b'console log start' not in output:
                if select.select([process.stdout],[],[],0.1)[0]:
                    chunk=os.read(process.stdout.fileno(),65536)
                    if not chunk: break
                    output+=chunk
            self.assertIn(b'console log start',output)
            self.assertIsNone(process.poll(),output.decode(errors='replace'))
        finally:
            if process.poll() is None: process.send_signal(signal.SIGTERM)
            remaining,_=process.communicate(timeout=15)
            output+=remaining
            for event in self.events():
                if event['kind']=='start':
                    try: os.killpg(event['group'],signal.SIGKILL)
                    except ProcessLookupError: pass
        self.assertEqual(143,process.returncode,output.decode(errors='replace'))
        self.assertEqual(1,output.count(b'console log start'))
        self.assertEqual([],list(self.root.glob('addp-image-build.*')))

    def test_failure_is_reported_and_other_images_finish(self):
        result=self.run_builder(FAKE_FAILURE='manager-frontend')
        self.assertNotEqual(0,result.returncode)
        self.assertEqual(set(self.services),{event['name'] for event in self.events() if event['kind']=='end'})
        self.assertIn('- Failed: 1 service(s)\n  - manager-frontend',(self.root/'summary').read_text())
        self.assertEqual(2,self.peak())
        self.assertEqual([],list(self.root.glob('addp-image-build.*')))

    def test_rejects_more_than_two_workers_before_docker(self):
        result=self.run_builder('--jobs','3')
        self.assertNotEqual(0,result.returncode)
        self.assertEqual([],self.events())

    def test_interrupt_stops_worker_process_groups_and_cleans_logs(self):
        self.assert_interrupted_build(signal.SIGTERM)

    def test_sigint_stops_worker_process_groups_and_preserves_tail_logs(self):
        self.assert_interrupted_build(signal.SIGINT)

    def assert_interrupted_build(self, signum):
        process=subprocess.Popen(['bash',str(self.builder),'--verify','--services',','.join(self.services)],
                                 env=dict(self.env,FAKE_BLOCK='1',FAKE_SIGNAL_TAIL='1'),stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
        try:
            deadline=time.monotonic()+10
            while time.monotonic()<deadline:
                if sum(event['kind']=='child' for event in self.events())==2: break
                time.sleep(0.02)
            else: self.fail('Both workers did not reach the blocking build')
            process.send_signal(signum)
            output,_=process.communicate(timeout=15)
            self.assertEqual(128+signum,process.returncode,output)
            self.assertEqual(1,output.count('console log start'),output)
            self.assertEqual(1,output.count('system-frontend log start'),output)
            self.assertEqual(1,output.count('console log cancelled tail'),output)
            self.assertEqual(1,output.count('system-frontend log cancelled tail'),output)
            self.assertEqual(2,self.peak())
            for event in self.events():
                if event['kind']=='start':
                    with self.assertRaises(ProcessLookupError): os.killpg(event['group'],0)
            self.assertEqual([],list(self.root.glob('addp-image-build.*')))
        finally:
            if process.poll() is None:
                process.kill();process.communicate()
            for event in self.events():
                if event['kind']=='start':
                    try: os.killpg(event['group'],signal.SIGKILL)
                    except ProcessLookupError: pass



class GeoPythonPackagedRuntimeTest(unittest.TestCase):
    def test_image_copies_every_imported_local_module(self):
        root = SCRIPT.parents[2]
        engine = root / "engines/geopython-workflow"
        sources = []
        for line in (engine / "Dockerfile").read_text().splitlines():
            if line.startswith("COPY "):
                sources.extend(shlex.split(line)[1:-1])

        def copied(path):
            relative = path.relative_to(root).as_posix()
            return any(relative == source or (source.endswith("/") and relative.startswith(source)) for source in sources)

        api = engine / "api_server.py"
        self.assertTrue(copied(api))
        for path in engine.rglob("*.py"):
            if not copied(path):
                continue
            for node in ast.walk(ast.parse(path.read_text(), filename=str(path))):
                imports = []
                if isinstance(node, ast.Import):
                    imports = [alias.name for alias in node.names]
                elif isinstance(node, ast.ImportFrom) and node.level == 0 and node.module:
                    imports = [node.module]
                for name in imports:
                    module = engine.joinpath(*name.split("."))
                    local = module.with_suffix(".py")
                    if not local.is_file():
                        local = module / "__init__.py"
                    if local.is_file():
                        self.assertTrue(copied(local), f"{path.name} imports {name}, missing from the product image")

    def test_development_has_one_native_entry_and_no_image_builder(self):
        root = SCRIPT.parents[2]
        start = (root / 'scripts/dev/start.sh').read_text()
        self.assertIn('source "${SCRIPT_DIR}/geopython-workflow.sh"', start)
        restart = (root / 'scripts/dev/restart.sh').read_text()
        self.assertIn('exec env SKIP_MODTIDY=1 "${SCRIPT_DIR}/start.sh" "${START_ARGS[@]}"', restart)
        self.assertNotIn('addp_prepare_geopython_workflow', restart)
        for relative in ('scripts/dev/start.sh', 'scripts/dev/restart.sh'):
            source = (root / relative).read_text()
            self.assertNotIn('geopython_workflow_source_fingerprint', source)
            self.assertNotIn('ensure_geopython_workflow_image', source)
            self.assertNotIn('--name geopython-workflow-engine', source)
        entry = (root / 'engines/geopython-workflow/container_entrypoint.sh').read_text()
        self.assertIn('exec python api_server.py', entry)


if __name__ == "__main__":
    unittest.main()
