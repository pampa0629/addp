"""Prepare the exact vcpkg fontconfig archive before the Linux Cargo build."""
import bz2
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile


# microsoft/vcpkg@84bab45d4, ports/fontconfig 2.17.1#1
ARCHIVE = "fontconfig-fontconfig-2.17.1.tar.gz"
MAX_BYTES = 1024 * 1024
URL = "https://gitlab.freedesktop.org/fontconfig/fontconfig/-/archive/2.17.1/fontconfig-2.17.1.tar.gz"
SHA512 = "8e05cad63cd0c5ca15d1359e19a605912198fcc0ec6ecc11d5a0ef596d72e795cd8128e4d350716e63cbc01612c3807b1455b8153901333790316170c9ef8e75"
# Derived from the original gzip archive after verifying the port's SHA-512.
TAR_SIZE = 3450880
TAR_SHA512 = "0c3d9a8d80e9b518025f19f32e8fd3869bfa9225291892516bfd3eb4d4c3c314337164a10dbad871ac02eac1ea14a40ed966cec9d25c519183b61aee49191177"


def read_archive(path):
    with path.open("rb") as stream:
        data = stream.read(MAX_BYTES + 1)
    if len(data) > MAX_BYTES:
        raise ValueError("oversized fontconfig archive")
    return data


def verify(data):
    if hashlib.sha512(data).hexdigest() != SHA512:
        raise ValueError("fontconfig archive does not match the vcpkg SHA-512")


def prepare(cache):
    archive = cache / ARCHIVE
    if archive.exists():
        verify(read_archive(archive))
        return
    with tempfile.TemporaryDirectory(dir=cache) as temp:
        source = Path(temp) / ARCHIVE
        subprocess.run(["curl", "-fsSL", "--proto", "=https", "--proto-redir", "=https",
                        "--max-time", "90", "--max-filesize", str(MAX_BYTES), "-o", str(source), URL], check=True)
        # GitLab can serve bzip2 even for the .tar.gz URL. Never extract files
        # or accept an alternate digest. Restore only the exact original tar.
        raw = read_archive(source)
        if raw.startswith(b"BZh"):
            decoder = bz2.BZ2Decompressor()
            tar = decoder.decompress(raw, max_length=TAR_SIZE + 1)
            if (not decoder.eof or decoder.unused_data or len(tar) != TAR_SIZE
                    or hashlib.sha512(tar).hexdigest() != TAR_SHA512):
                raise ValueError("fontconfig tar differs from the verified original")
            print("fontconfig: verified original tar, restoring gzip wrapper", flush=True)
            with source.open("wb") as output:
                subprocess.run(["gzip", "-n", "-6", "-c"], input=tar, stdout=output, check=True)
            raw = read_archive(source)
        verify(raw)
        source.replace(archive)


if __name__ == "__main__":
    prepare(Path(os.environ["VCPKG_ROOT"]) / "downloads")
    print(f"{ARCHIVE}: vcpkg SHA-512 OK")
