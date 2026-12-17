"""File admission and per-run cleanup for dedicated Online runners."""
import os
from pathlib import Path
import shutil
import stat
import sys


def require(valid, message):
    if not valid:
        raise SystemExit(message)


def check_file(repository, artifacts, filename):
    path = Path(filename)
    require(path.is_absolute() and not path.is_symlink(), "regular absolute credential file required")
    path = path.resolve(strict=True)
    require(not path.is_relative_to(repository) and not path.is_relative_to(artifacts),
            "credential file must be outside the repository and artifacts")
    info = path.stat()
    require(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and info.st_nlink == 1,
            "credential file must be a single regular file owned by the runner")
    require(stat.S_IMODE(info.st_mode) in (0o400, 0o600),
            "credential file must not be accessible by group or others (0400 or 0600)")


def directory_identity(path):
    info = path.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid()
            and stat.S_IMODE(info.st_mode) == 0o700, "invalid private directory ownership or permissions")
    return f"{info.st_dev}:{info.st_ino}"


def main(action, *args):
    if action == "file":
        repository, artifacts, filename = args
        check_file(Path(repository).resolve(), Path(artifacts).resolve(), filename)
        return
    path = Path(os.environ["ADDP_ONLINE_SECRET_DIR"])
    temp = Path(os.environ["RUNNER_TEMP"])
    artifacts = Path(os.environ["ADDP_ONLINE_ARTIFACT_DIR"]).resolve()
    require(temp.is_absolute() and path.parent == temp.resolve(strict=True)
            and path.name.startswith("addp-online-secret-") and path.name != "addp-online-secret-",
            "private directory must be a direct child of runner temp with the Online prefix")
    require(not path.is_relative_to(artifacts) and not artifacts.is_relative_to(path),
            "secret and artifact directories must be disjoint")
    if action in ("check", "create"):
        require(not os.path.lexists(path), "private directory must be new for this run")
        if action == "create":
            path.mkdir(mode=0o700)
            print(directory_identity(path))
    elif action == "cleanup":
        require(directory_identity(path) == args[0], "refusing to remove a different private directory")
        shutil.rmtree(path)
        require(not os.path.lexists(path), "private directory removal incomplete")
    else:
        raise SystemExit("unknown private file operation")


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except (OSError, KeyError, ValueError, RuntimeError):
        raise SystemExit("Online private file operation failed") from None
