import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
LOCK_SCRIPT = ROOT / "scripts/dev/lifecycle-lock.sh"


class PythonDependencySyncTest(unittest.TestCase):
    def setUp(self):
        self.temporary = Path(tempfile.mkdtemp(prefix="addp-python-dependency-sync-"))
        (self.temporary / "scripts/dev").mkdir(parents=True)
        shutil.copy2(LOCK_SCRIPT, self.temporary / "scripts/dev/lifecycle-lock.sh")
        common = self.temporary / "common-python"
        (common / "addp_common").mkdir(parents=True)
        (common / "addp_common/__init__.py").write_text('__version__ = "1.0.0"\n')
        (common / "pyproject.toml").write_text(
            '[build-system]\nrequires = ["setuptools>=61.0"]\n'
            'build-backend = "setuptools.build_meta"\n'
        )
        runtime = self.temporary / "engines/ai-workflow"
        (runtime / "venv/bin").mkdir(parents=True)
        (runtime / "requirements.txt").write_text("flask==3.0.0\n")
        self.fake_site = self.temporary / "fake-site"
        self.fake_site.mkdir()
        self.fake_python = self.temporary / "fake-python"
        self.fake_python.write_text(
            "#!/usr/bin/env python3\n"
            "import json, os, sys\n"
            "from pathlib import Path\n"
            "root = Path(os.environ['FIXTURE_ROOT'])\n"
            "with (root / 'calls.jsonl').open('a') as stream:\n"
            "    stream.write(json.dumps(sys.argv[1:]) + '\\n')\n"
            "args = sys.argv[1:]\n"
            "if args[:1] == ['-']:\n"
            "    env = dict(os.environ)\n"
            "    env['PYTHONPATH'] = str(root / 'fake-site')\n"
            "    os.execve(sys.executable, [sys.executable] + args, env)\n"
            "elif args[:3] in (['-m', 'pip', 'install'], ['-m', 'pip', 'check']):\n"
            "    raise SystemExit(0)\n"
            "else:\n"
            "    raise SystemExit('unexpected invocation: ' + repr(args))\n"
        )
        self.fake_python.chmod(0o755)
        shutil.copy2(self.fake_python, runtime / "venv/bin/python")
        self.environment = dict(
            os.environ,
            ROOT_DIR=str(self.temporary),
            FIXTURE_ROOT=str(self.temporary),
        )

    def tearDown(self):
        shutil.rmtree(self.temporary, ignore_errors=True)

    def run_sync(self):
        command = (
            'source "$ROOT_DIR/scripts/dev/lifecycle-lock.sh"; '
            'addp_install_python_dependencies "$ROOT_DIR" '
            '"$ROOT_DIR/engines/ai-workflow" "AI Workflow" '
            '"$ROOT_DIR/common-python"'
        )
        result = subprocess.run(
            ["bash", "-c", command],
            env=self.environment,
            capture_output=True,
            text=True,
        )
        calls = [
            json.loads(line)
            for line in (self.temporary / "calls.jsonl").read_text().splitlines()
        ]
        installs = [call for call in calls if call[:3] == ["-m", "pip", "install"]]
        return result, installs

    def test_reuses_compliant_setuptools_without_build_isolation(self):
        metadata = self.fake_site / "setuptools-84.2.1.dist-info"
        metadata.mkdir()
        (metadata / "METADATA").write_text("Name: setuptools\nVersion: 84.2.1\n")

        result, installs = self.run_sync()

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(installs), 1)
        self.assertIn("--no-build-isolation", installs[0])
        self.assertIn("已验证的 setuptools 构建后端", result.stdout)

    def test_preserves_isolation_when_setuptools_is_unavailable(self):
        result, installs = self.run_sync()

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(installs), 1)
        self.assertNotIn("--no-build-isolation", installs[0])
        self.assertIn("保留 pip 构建隔离", result.stderr)

    def test_preserves_isolation_for_external_source_packages(self):
        metadata = self.fake_site / "setuptools-84.2.1.dist-info"
        metadata.mkdir()
        (metadata / "METADATA").write_text("Name: setuptools\nVersion: 84.2.1\n")
        (self.temporary / "engines/ai-workflow/requirements.txt").write_text(
            "deerflow-extension-api @ https://github.com/bytedance/deer-flow/archive/fixed.tar.gz#subdirectory=backend/packages/extension-api\n"
        )

        result, installs = self.run_sync()

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(installs), 1)
        self.assertNotIn("--no-build-isolation", installs[0])
        self.assertIn("requirements 含外部源码包", result.stderr)


if __name__ == "__main__":
    unittest.main()
