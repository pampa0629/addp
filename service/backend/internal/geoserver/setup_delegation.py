#!/usr/bin/env python3
"""Install scoped PostGIS read delegation and write a private System import file."""

import argparse
import json
import os
from pathlib import Path
import secrets
import subprocess


def positive_id(value):
    number = int(value)
    if number <= 0:
        raise argparse.ArgumentTypeError("expected a positive engine ID")
    return number


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--engine-id", type=positive_id, required=True)
    parser.add_argument("--source-engine-id", type=positive_id, required=True)
    parser.add_argument("--reader", required=True)
    parser.add_argument("--schema", required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()

    role = "addp_gs_delegate_" + secrets.token_hex(12)
    password = secrets.token_urlsafe(42)
    configuration = {
        "engine_id": args.engine_id,
        "source_engine_id": args.source_engine_id,
        "provision_user": role,
        "provision_password": password,
    }
    command = [
        "psql", "-X", "--quiet", "--single-transaction", "-v", "ON_ERROR_STOP=1",
        "-v", f"caller={role}", "-v", f"reader={args.reader}", "-v", f"source_schema={args.schema}",
        "-c", f"CREATE ROLE {role} LOGIN NOINHERIT",
        "-c", "SET password_encryption = 'scram-sha-256'",
        "-c", f"\\password {role}",
        "-f", str(Path(__file__).with_name("delegate.sql")),
    ]
    # Write before installation so a completed database transaction always
    # has an import file, even if the process is interrupted after COMMIT.
    with os.fdopen(os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as output:
        json.dump(configuration, output)
    try:
        subprocess.run(
            command, input=f"{password}\n{password}\n", text=True, start_new_session=True,
            stdout=subprocess.DEVNULL, check=True,
        )
    except (OSError, subprocess.CalledProcessError):
        args.output.unlink()
        raise SystemExit("PostgreSQL delegation installation failed")
    print("Import the private configuration from", args.output)


if __name__ == "__main__":
    main()
