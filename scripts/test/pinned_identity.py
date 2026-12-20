"""Historical System identity fixtures used by deterministic Online checks."""

import os
import subprocess


OBJECT_IAM = "a5a2c7d90ba1813f5f7b707dfcc69870796c0b93"
OBJECT_PROVIDERS = "5db515160aa9e027fc187eaac43465677f70366f"


def checkout(root, destination, revision):
    subprocess.run(["git", "clone", "--shared", "--no-checkout", str(root), str(destination)],
                   check=True, capture_output=True)
    git = ["git"]
    # System builds against Common. Keep all owners for authorization discovery.
    subprocess.run(["git", "sparse-checkout", "set", "--no-cone", "/system/backend/",
                    "/common/", "/*/authorization/"], cwd=destination, check=True, capture_output=True)
    if os.environ.get("GIT_ALTERNATE_OBJECT_DIRECTORIES"):
        # Missing files outside the sparse set are expected. Missing inputs must fail.
        git.extend(["-c", "remote.origin.promisor=true"])
    subprocess.run([*git, "checkout", "--detach", revision], cwd=destination,
                   env=dict(os.environ, GIT_NO_LAZY_FETCH="1"), check=True, capture_output=True)
