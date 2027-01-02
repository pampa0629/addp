"""Exercise deployment checks and the actual subprocess boundary without any user credentials."""

import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch
from uuid import uuid4

from background_indexing import available_executor
from main import Settings


class TestBackgroundIndexing(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.directory = Path(directory.name)
        self.command = self.directory / "knowledge-run-once"
        self.helper = self.directory / "knowledge-admit"
        self.helper.touch(mode=0o700)
        self.enterContext(patch.dict(os.environ, {
            "KNOWLEDGE_BATCH_EXECUTOR_DIR": str(self.directory),
            "SYSTEM_URL": "https://system.invalid", "META_URL": "https://meta.invalid",
            "KNOWLEDGE_SOURCE_URL": "https://system.invalid",
            "KNOWLEDGE_DSN": "test-only", "KNOWLEDGE_SERVICE_CLIENT_SECRET": "service-only",
            "MEILISEARCH_URL": "https://search.invalid", "KNOWLEDGE_SEARCH_KEY": "index-only",
            "USER_TOKEN": "must-not-forward", "PYTHONPATH": "must-not-forward",
        }, clear=True))

    def install(self, code):
        self.command.write_text(f"#!{sys.executable}\n" + code)
        self.command.chmod(0o700)

    async def test_unavailable_until_matching_preflight_and_both_executables(self):
        self.assertIsNone(await available_executor(Settings.load()))
        for code in ("print('ready-pdf')", "print('ready-text'); exit(1)", "print('ready-text extra')"):
            self.install(code)
            self.assertIsNone(await available_executor(Settings.load()))
        self.install("print('ready-text')")
        self.assertFalse((await available_executor(Settings.load())).pdf)
        self.helper.chmod(0o600)
        self.assertIsNone(await available_executor(Settings.load()))

    async def test_dispatch_targets_only_bound_execution_and_uses_checked_environment(self):
        os.environ.update(KNOWLEDGE_READER="/private/reader", KNOWLEDGE_DOCREADER_PORT="50051",
                          KNOWLEDGE_SECURITY_ENABLED="true", KNOWLEDGE_SECURITY_URL="https://security.invalid")
        self.install("""
import json, os, sys
from pathlib import Path
assert not {'USER_TOKEN', 'PYTHONPATH'} & os.environ.keys()
assert os.environ['KNOWLEDGE_SECURITY_ENABLED'] == 'true'
assert os.environ['KNOWLEDGE_SERVICE_CLIENT_SECRET'] == 'service-only'
if sys.argv[1:] == ['--check']:
    print('ready-pdf')
else:
    assert not sys.stdin.read()
    Path(__file__).with_name('received').write_text(json.dumps(sys.argv[1:]))
""")
        executor = await available_executor(Settings.load())
        self.assertTrue(executor.pdf)
        self.assertEqual(executor.admission, self.helper)
        self.assertNotIn("service-only", repr(executor))
        os.environ["KNOWLEDGE_SECURITY_ENABLED"] = "false"
        execution = uuid4()
        process = await executor.dispatch(3, execution)
        self.assertEqual(await process.wait(), 0)
        self.assertEqual(json.loads((self.directory / "received").read_text()), ["3", str(execution)])
