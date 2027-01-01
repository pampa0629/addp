#!/usr/bin/env python3
"""Run the ADDP land-conversion review DAG from a manifest file."""
from __future__ import annotations
import argparse, json
from land_conversion import execute_manifest_file


def main():
    parser = argparse.ArgumentParser(description="Run ADDP land conversion review workflow")
    parser.add_argument("manifest")
    parser.add_argument("output")
    parser.add_argument("--workflow")
    parser.add_argument("--allowed-root")
    args = parser.parse_args()
    receipt = execute_manifest_file(args.manifest, args.output, workflow_path=args.workflow, allowed_root=args.allowed_root)
    print(json.dumps(receipt, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
