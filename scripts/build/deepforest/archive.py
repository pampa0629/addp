"""Compare the CPU graph with PyTorch and encode the fixed Inference ZIP layout."""

from pathlib import Path
import hashlib
import json
import sys
import zipfile
import numpy as np
import onnxruntime as ort


def sha(data):
    return hashlib.sha256(data).hexdigest()


opts = ort.SessionOptions()
opts.intra_op_num_threads = 1
opts.inter_op_num_threads = 1
session = ort.InferenceSession(
    "model.onnx", sess_options=opts, providers=["CPUExecutionProvider"]
)
smoke = np.fromfile("smoke.rgb", "u1").reshape(224, 224, 3)
out = session.run(None, {"rgb": (smoke.transpose(2, 0, 1)[None].astype("f4") / 255)})[0]
np.testing.assert_allclose(
    out, np.load("reference.npy"), atol=1e-4, rtol=1e-4, equal_nan=False
)
if out[0, 4, 0] <= 0.4:
    raise ValueError("合成样本未检出目标")
del session
source, rev, license_blob = sys.argv[1:]


def enc(x):
    return json.dumps(x, sort_keys=True, indent=2).encode()


files = {
    "model.onnx": Path("model.onnx").read_bytes(),
    "smoke.rgb": smoke.tobytes(),
    "MODEL_CARD.md": Path("README.md").read_bytes(),
    "LICENSE.txt": Path("LICENSE").read_bytes(),
    "NOTICE.txt": f"DeepForest by weecology. Model card license MIT. {source}/tree/{rev}\nProject LICENSE https://github.com/weecology/DeepForest/blob/main/LICENSE (blob {license_blob})\nSource model.safetensors SHA256 {sha(Path('model.safetensors').read_bytes())}".encode(),
    "README.md": b"Offline evaluation. DeepForest Tree RetinaNet. Fixed 224x224 RGB. Image resizing and normalization in graph after division by 255. Threshold 0.25, NMS 0.12, up to 300 boxes per window. Horizontal boxes use zero radians. No height or tree species prediction.",
    "smoke.json": enc(
        dict(
            generated_input="smoke.rgb",
            layout="HWC",
            dtype="uint8",
            shape=list(smoke.shape),
            output="crowns",
            indices_and_values=[[[0, i, 0], float(out[0, i, 0])] for i in range(6)],
        )
    ),
}
items = [dict(file=n, bytes=len(v), sha256=sha(v)) for n, v in files.items()]
files["manifest.json"] = enc(
    dict(
        name="DeepForest Tree",
        license="MIT",
        source=source,
        revision=rev,
        device="CPUExecutionProvider",
        ir_version=8,
        opset=17,
        operation="oriented_detection",
        files=items,
        weights=items[0],
        input=dict(
            name="rgb",
            layout="NCHW",
            channels="RGB",
            dtype="float32",
            shape=[1, 3, 224, 224],
            divisor=255,
            mean=[0] * 3,
            std=[1] * 3,
        ),
        output=dict(
            name="crowns",
            shape=[1, 6, 300],
            decoder="cxcywh_scores_radians",
            labels=["tree"],
            targets=["tree"],
            threshold=0.25,
        ),
        tiling=dict(step=176, border=24, padding="reflect", resampling="average"),
    )
)
files["SHA256SUMS"] = "".join(f"{sha(v)}  {n}\n" for n, v in files.items()).encode()
with zipfile.ZipFile("deepforest-tree.zip", "w") as z:
    for n, v in files.items():
        z.writestr(
            zipfile.ZipInfo(n), v, compress_type=zipfile.ZIP_DEFLATED, compresslevel=2
        )
print(Path("deepforest-tree.zip").stat().st_size)
