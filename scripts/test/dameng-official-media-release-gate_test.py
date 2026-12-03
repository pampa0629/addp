import hashlib
import os
import subprocess
import tempfile
import textwrap
import unittest
import zipfile
from pathlib import Path


HELPER = Path(__file__).parents[1] / "lib/dameng-official-media.sh"
GATE = Path(__file__).with_name("dameng-official-media-release-gate.sh")
CONTAINERFILE = Path(__file__).parents[2] / "business/dameng/Containerfile"


class DamengOfficialMediaReleaseGateTest(unittest.TestCase):
    def test_fixture_sql_uses_supplied_password_for_create_and_alter(self) -> None:
        script = CONTAINERFILE.with_name("render-init.sh")
        result = subprocess.run(["bash", str(script)], input="a'B\"Cd&$9\n",
                                capture_output=True, text=True, check=True)
        self.assertIn("""CREATE USER ADDP_BUSINESS IDENTIFIED BY "a''B""Cd&$9"';""", result.stdout)
        self.assertIn("""ALTER USER ADDP_BUSINESS IDENTIFIED BY "a'B""Cd&$9";""", result.stdout)
        self.assertIn("SET DEFINE OFF", result.stdout)
        self.assertIn("ADDP_RELATIONAL_SAMPLE", result.stdout)
        for value in ("", "first\nsecond", "first\rsecond"):
            invalid = subprocess.run(["bash", str(script)], input=value, capture_output=True, text=True)
            self.assertNotEqual(invalid.returncode, 0)
            self.assertEqual(invalid.stdout, "")

    def test_k3s_seed_preserves_existing_database_on_recreate(self) -> None:
        manifest = CONTAINERFILE.with_name("k3s-trial.yaml").read_text()
        seed = textwrap.dedent(manifest.split("            - |\n", 1)[1].split("          volumeMounts:", 1)[0])
        self.assertIn("mountPath: /opt/dmdata", manifest)
        self.assertIn("claimName: dameng-data", manifest)
        self.assertIn("/etc/addp-dameng/k3s-sql.sh, verify", manifest)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            image = root / "image" / "DAMENG"
            image.mkdir(parents=True)
            (image / "dm.ini").write_text("image")
            volume = root / "pvc"
            volume.mkdir()
            seed = seed.replace("/volume", str(volume)).replace("/opt/dmdata", str(image.parent))
            (volume / "DAMENG").mkdir()
            database = volume / "DAMENG" / "dm.ini"
            database.write_text("site")
            subprocess.run(["bash", "-ec", seed], check=True)
            self.assertEqual(database.read_text(), "site")
            database.unlink()
            self.assertNotEqual(subprocess.run(["bash", "-ec", seed]).returncode, 0)

    def test_provider_recovery_refuses_active_test_container_before_sql(self) -> None:
        with tempfile.TemporaryDirectory(prefix="addp-dameng-recovery-owner-") as temporary:
            root = Path(temporary)
            gate = root / "scripts/test/common-dameng-gate.sh"
            helper = root / "scripts/lib/dameng-official-media.sh"
            gate.parent.mkdir(parents=True)
            helper.parent.mkdir(parents=True)
            gate.write_text(GATE.with_name("common-dameng-gate.sh").read_text(encoding="utf-8"), encoding="utf-8")
            helper.write_text(
                'dameng_require_arm64_docker() { :; }\n'
                'dameng_validate_local_image() { :; }\n'
                'dameng_container_ready() { :; }\n'
                'dameng_business_disql() { echo SQL >> "$SQL_CALLS"; }\n', encoding="utf-8",
            )
            docker = root / "docker"
            docker.write_text(
                '#!/bin/bash\n'
                'case "$*" in *State.Running*) echo true;; *com.addp.business-fixture*) echo dameng;; esac\n'
                'exit 0\n', encoding="utf-8",
            )
            docker.chmod(0o700)
            calls = root / "sql-calls"
            result = subprocess.run(
                ["bash", str(gate), "--cleanup-owned-tables", "ADDP_FAIL_012345ABCDEF"],
                env={**os.environ, "PATH": str(root) + os.pathsep + os.environ["PATH"],
                     "TMPDIR": temporary, "SQL_CALLS": str(calls)},
                capture_output=True, text=True,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("refusing to overlap", result.stderr)
            self.assertFalse(calls.exists(), "active owner run reached cleanup SQL")

    def test_provider_recovery_rejects_non_owned_names_before_docker(self) -> None:
        for arguments in (
            ["--unknown"], ["--cleanup-owned-tables"],
            ["--cleanup-owned-tables", "OUTDOOR_PERSONS"],
            ["--cleanup-owned-tables", "ADDP_FAIL_012345abcdef"],
            ["--cleanup-owned-tables", "ADDP_FAIL_012345ABCDEF;DROP TABLE X"],
            ["--cleanup-owned-tables", "ADDP_FAIL_012345ABCDEF", "ADDP_FAIL_%"],
        ):
            with self.subTest(arguments=arguments), tempfile.TemporaryDirectory(prefix="addp-dameng-recovery-") as temporary:
                root = Path(temporary)
                calls = root / "docker-calls"
                docker = root / "docker"
                docker.write_text('#!/bin/bash\nprintf called >> "$DOCKER_CALLS"\nexit 1\n', encoding="utf-8")
                docker.chmod(0o700)
                result = subprocess.run(
                    ["bash", str(GATE.with_name("common-dameng-gate.sh")), *arguments],
                    env={**os.environ, "PATH": str(root) + os.pathsep + os.environ["PATH"],
                         "TMPDIR": temporary, "DOCKER_CALLS": str(calls)},
                    capture_output=True, text=True,
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(calls.exists(), "invalid scope reached Docker")
                self.assertEqual(list(root.glob("addp-common-dameng.*")), [], "argument rejection left a temporary directory")

    def test_provider_preflight_never_removes_unowned_container(self) -> None:
        with tempfile.TemporaryDirectory(prefix="addp-dameng-preflight-") as temporary:
            root = Path(temporary)
            docker = root / "docker"
            calls = root / "calls"
            docker.write_text(
                '#!/bin/bash\n'
                'printf "%s\\n" "$*" >> "$DOCKER_CALLS"\n'
                'if [ "$1" = version ]; then\n'
                '  case "$*" in *Server.Os*) echo linux;; *) echo arm64;; esac\n'
                '  exit 0\n'
                'fi\n'
                '# A stopped/missing database rejects the gate before it owns a test container.\n'
                'if [ "$1" = container ] && [ "$3" = business-dameng ]; then exit 1; fi\n'
                'exit 0\n', encoding="utf-8",
            )
            docker.chmod(0o700)
            command = ["bash", str(GATE.with_name("common-dameng-gate.sh"))]
            env = {**os.environ, "PATH": str(root) + os.pathsep + os.environ["PATH"],
                   "TMPDIR": temporary, "DOCKER_CALLS": str(calls)}
            result = subprocess.run(command, env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("start DM8", result.stderr)
            self.assertNotIn("rm --force", calls.read_text(encoding="utf-8"))

            calls.write_text("", encoding="utf-8")
            result = subprocess.run([*command, "--disposable"], env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("does not match the pinned official media", result.stderr)
            docker_calls = calls.read_text(encoding="utf-8")
            for action in ("network create", "run ", "rm --force"):
                self.assertNotIn(action, docker_calls)

    def test_pins_single_arm64_route_and_zero_residue(self) -> None:
        helper = HELPER.read_text(encoding="utf-8")
        gate = GATE.read_text(encoding="utf-8")
        containerfile = CONTAINERFILE.read_text(encoding="utf-8")

        for expected in (
            "dm8_20260708_HWarm920_kylin10_sp1_64.zip",
            "d6871147cd4a04e1595d9dedf9d05245c55b17bff2ae738dded37fe568df9824",
            "2a8a4844527e901718a88b4c747d7fd44460bcb2a862956bba98146760b8423e",
            "5cd15db0f0f19cf985565615114cf6242c0257b2df566e5b81eb9cb62832e921",
            "f80e1472517f148f4aa7f7c0e9feb22c939349d1c464079481e869700e77f873",
            "09e911c8cb5015f3c17cd1e834cdddc12b994c4bf417d77b87b7440e2296ff3b",
            "addp/dameng:dm8-20260708-arm64",
        ):
            self.assertIn(expected, helper)
        self.assertIn("ubuntu:22.04@sha256:829f6df", containerfile)
        self.assertIn("COPY --chown=dmdba:dinstall --from=dm-media", containerfile)
        self.assertIn("linux/arm64", gate)
        self.assertIn("libdodbc.so", gate)
        self.assertIn("CHARACTER_CODE=PG_UTF8", gate)
        self.assertIn("SELECT BUILD_VERSION FROM V\\$INSTANCE", gate)
        self.assertNotIn("BANNER, ID", gate)
        self.assertIn('= "$DAMENG_LIBDODBC_SHA256"', gate)
        self.assertIn("timeout 30", helper)
        self.assertIn('\\"$DAMENG_DATABASE_PASSWORD\\"', helper)
        self.assertIn("docker rm --force", gate)
        self.assertIn("docker network rm", gate)
        self.assertIn("docker image rm", gate)
        self.assertIn('"zero_residue": True', gate)
        self.assertNotIn("engine_type=dameng", gate)

    def test_verifies_both_zip_and_inner_iso_hashes(self) -> None:
        with tempfile.TemporaryDirectory(prefix="addp-dameng-media-") as temporary:
            media = Path(temporary) / "media.zip"
            iso = b"pinned-dm8-iso"
            with zipfile.ZipFile(media, "w") as archive:
                archive.writestr("dm8.iso", iso)
            media_sha256 = hashlib.sha256(media.read_bytes()).hexdigest()
            iso_sha256 = hashlib.sha256(iso).hexdigest()
            result = subprocess.run(
                [
                    "bash",
                    "-c",
                    'source "$1"; DAMENG_OFFICIAL_MEDIA_SHA256=$2; DAMENG_OFFICIAL_ISO_SHA256=$3; dameng_verify_official_media "$4"',
                    "_",
                    str(HELPER),
                    media_sha256,
                    iso_sha256,
                    str(media),
                ],
                capture_output=True,
                text=True,
            )
            self.assertEqual(result.returncode, 0, result.stderr)

            invalid = subprocess.run(
                [
                    "bash",
                    "-c",
                    'source "$1"; DAMENG_OFFICIAL_MEDIA_SHA256=$2; DAMENG_OFFICIAL_ISO_SHA256=$3; dameng_verify_official_media "$4"',
                    "_",
                    str(HELPER),
                    media_sha256,
                    "0" * 64,
                    str(media),
                ],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(invalid.returncode, 0)
            self.assertIn("ISO SHA-256 mismatch", invalid.stderr)


if __name__ == "__main__":
    unittest.main()
