#!/usr/bin/env python3
"""Regression tests for the repository-owned PostgreSQL entrypoint."""

from __future__ import annotations

import os
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parent
ENTRYPOINT = ROOT / "postgres-entrypoint.sh"


class PostgresEntrypointTest(unittest.TestCase):
    def test_consumes_compose_command_token_before_exec(self) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            pgdata = root / "pgdata"
            pgdata.mkdir()
            (pgdata / "PG_VERSION").write_text("15\n", encoding="utf-8")
            fake_bin = root / "bin"
            fake_bin.mkdir()
            args_file = root / "postgres.args"
            postgres = fake_bin / "postgres"
            postgres.write_text(
                "#!/bin/sh\nprintf '%s\\n' \"$@\" >\"$POSTGRES_ARGS_FILE\"\n",
                encoding="utf-8",
            )
            postgres.chmod(0o755)

            environment = os.environ.copy()
            environment.update(
                {
                    "PATH": f"{fake_bin}:{environment['PATH']}",
                    "PGDATA": str(pgdata),
                    "POSTGRES_USER": "addp",
                    "POSTGRES_DB": "addp_online",
                    "POSTGRES_PASSWORD": "test-password",
                    "POSTGRES_ARGS_FILE": str(args_file),
                }
            )
            subprocess.run(
                ["sh", str(ENTRYPOINT), "postgres", "-c", "config_file=/addp/test.conf"],
                check=True,
                env=environment,
            )

            self.assertEqual(
                args_file.read_text(encoding="utf-8").splitlines(),
                ["-c", "config_file=/addp/test.conf"],
            )


if __name__ == "__main__":
    unittest.main()
