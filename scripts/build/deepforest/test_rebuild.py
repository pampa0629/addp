"""No network, model runtime, or real storage needed for platform preflight."""

import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import rebuild


class RebuildTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.source = Path(tmp.name)
        self.out = self.source / "out"
        digests = {}
        for name in rebuild.INPUTS:
            path = self.source / name
            path.write_bytes(name.encode())
            digests[name] = rebuild.sha(path)
        self.enterContext(patch.object(rebuild, "INPUTS", digests))
        self.enterContext(
            patch.object(rebuild, "CANDIDATE", hashlib.sha256(b"zip").hexdigest())
        )
        self.convert = self.enterContext(
            patch.object(rebuild, "convert", side_effect=self.fake_build)
        )

    @staticmethod
    def fake_build(work):
        (work / "deepforest-tree.zip").write_bytes(b"zip")

    def test_each_input_is_checked_before_conversion(self):
        for name in rebuild.INPUTS:
            with self.subTest(name=name):
                (self.source / name).write_bytes(b"changed")
                with self.assertRaisesRegex(ValueError, "source digest mismatch"):
                    rebuild.rebuild(self.out, self.source)
                self.convert.assert_not_called()
                self.out.rmdir()
                (self.source / name).write_bytes(name.encode())

    def test_mismatch_or_probe_failure_never_emits_report_or_package(self):
        with patch.object(rebuild, "CANDIDATE", "0" * 64), patch.object(
            subprocess, "run"
        ) as run:
            with self.assertRaisesRegex(ValueError, "candidate digest mismatch"):
                rebuild.rebuild(self.out, self.source)
            run.assert_not_called()
        self.out.rmdir()
        with patch.object(
            subprocess, "run", side_effect=subprocess.CalledProcessError(1, "probe")
        ):
            with self.assertRaises(subprocess.CalledProcessError):
                rebuild.rebuild(self.out, self.source)
        self.out.rmdir()

    def test_only_pending_evidence_and_package_survive(self):
        def probe(cmd, *, stdin, check):
            self.assertEqual(cmd[-1], rebuild.PROBE)
            self.assertEqual(stdin.read(), b"zip")
            self.assertTrue(check)

        with patch.object(rebuild, "subprocess") as commands:
            commands.run.side_effect = probe
            commands.check_output.return_value = "a" * 40
            rebuild.rebuild(self.out, self.source)
        self.assertEqual(
            sorted(p.name for p in self.out.iterdir()),
            ["deepforest-tree.zip", "report.json"],
        )
        report = json.loads((self.out / "report.json").read_text())
        self.assertEqual(report["status"], "reproduced_pending_review")
        self.assertEqual(report["package_sha256"], rebuild.CANDIDATE)
        self.assertEqual(report["input_mode"], "local")
        with self.assertRaises(FileExistsError):
            rebuild.rebuild(self.out, self.source)


if __name__ == "__main__":
    unittest.main()
