"""Run inside the prepared source root with the locked DocReader dependencies."""

import os
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from pathlib import Path
from tempfile import TemporaryDirectory


def sample_pdf(message="Verify water levels every Friday before noon."):
    # A single text line with a known page number, no external fixture or font file.
    line = f"BT /F1 12 Tf 40 740 Td ({message}) Tj ET".encode("ascii")
    objects = [
        b"<</Type/Catalog/Pages 2 0 R>>",
        b"<</Type/Pages/Kids [3 0 R]/Count 1>>",
        (b"<</Type/Page/Parent 2 0 R/MediaBox [0 0 612 792]/Resources "
         b"<</Font <</F1 5 0 R>>>>/Contents 4 0 R>>"),
        b"<</Length %d>>\nstream\n" % len(line) + line + b"\nendstream",
        b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
    ]
    data = bytearray(b"%PDF-1.4\n")
    offsets = []
    for i, obj in enumerate(objects, 1):
        offsets.append(len(data))
        data += b"%d 0 obj\n" % i + obj + b"\nendobj\n"
    start = len(data)
    data += b"xref\n0 6\n0000000000 65535 f \n"
    for offset in offsets:
        data += b"%010d 00000 n \n" % offset
    data += b"trailer\n<</Size 6/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n" % start
    return data


@contextmanager
def reader():
    import grpc
    sys.path.insert(0, str(Path.cwd()))
    from docreader.main import DocReaderServicer, docreader_pb2_grpc

    with ThreadPoolExecutor(max_workers=2) as pool:
        service = DocReaderServicer()
        server = grpc.server(pool)
        docreader_pb2_grpc.add_DocReaderServicer_to_server(service, server)
        port = server.add_insecure_port("127.0.0.1:0")
        server.start()
        try:
            yield port
        finally:
            server.stop(0).wait()
            service.close()


def verify():
    from docx import Document

    with TemporaryDirectory() as samples, reader() as port:
        Path(samples, "sample.pdf").write_bytes(sample_pdf())
        document = Document()
        document.add_paragraph("水库防汛：每周核对水位。")
        document.save(Path(samples, "sample.docx"))
        env = dict(os.environ, GOWORK="off", ADDP_TEST_READER_PORT=str(port),
                   ADDP_TEST_SAMPLES=samples, GRPC_AUTH_TOKEN="", GRPC_TLS_ENABLED="false")
        subprocess.run(["go", "test", "-mod=readonly", "-count=1", "-v", "./internal/addpsource"],
                       env=env, check=True)


if __name__ == "__main__":
    if sys.argv[1:] == ["--pilot"]:
        with reader() as port:
            print(f"pilot-port={port}", flush=True)
            sys.stdin.readline()
    else:
        verify()
