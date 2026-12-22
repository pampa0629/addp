"""Offline replay and upgrade-conflict checks using miniature source archives."""

import hashlib
import json
from pathlib import Path
import tarfile
import tempfile
import unittest

from prepare import HERE, additions, prepare


class ReplayTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.archive = self.root / "fixture.tar.gz"
        self.destination = self.root / "out"
        self.lock = json.loads((HERE / "upstream.json").read_text())
        self.files = additions(self.lock, HERE / "overlay")

    def pack(self, conflict=False, commit=None):
        prefix = "WeKnora-" + self.lock["tag"].removeprefix("v")
        with tarfile.open(self.archive, "w:gz", pax_headers={"comment": commit or self.lock["commit"]}) as out:
            out.addfile(tarfile.TarInfo(prefix + "/LICENSE"))
            if conflict:
                out.addfile(tarfile.TarInfo(prefix + "/" + next(iter(self.files))))
        self.lock["archive_sha256"] = hashlib.sha256(self.archive.read_bytes()).hexdigest()
        (self.root / "upstream.json").write_text(json.dumps(self.lock))
        (self.root / "overlay").symlink_to(HERE / "overlay", target_is_directory=True)

    def test_replay_and_preserve_destination(self):
        self.pack()
        prepare(self.archive, self.destination, self.root)
        self.assertTrue((self.destination / "LICENSE").exists())
        for name, content in self.files.items():
            self.assertEqual((self.destination / name).read_bytes(), content)
        with self.assertRaises(FileExistsError):
            prepare(self.archive, self.destination, self.root)

    def test_refuse_upstream_collision(self):
        self.pack(conflict=True)
        with self.assertRaises(FileExistsError):
            prepare(self.archive, self.destination, self.root)
        self.assertFalse(self.destination.exists())

    def test_refuse_tag_move(self):
        self.pack(commit="0" * 40)
        with self.assertRaisesRegex(ValueError, "commit"):
            prepare(self.archive, self.destination, self.root)
        self.assertFalse(self.destination.exists())

    def test_refuse_modified_archive(self):
        self.pack()
        self.archive.write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "SHA-256"):
            prepare(self.archive, self.destination, self.root)
        self.assertFalse(self.destination.exists())

    def test_refuse_unrecorded_edit(self):
        self.lock["additions"].popitem()
        self.pack()
        with self.assertRaisesRegex(ValueError, "overlay"):
            prepare(self.archive, self.destination, self.root)
        self.assertFalse(self.destination.exists())


if __name__ == "__main__":
    unittest.main()
