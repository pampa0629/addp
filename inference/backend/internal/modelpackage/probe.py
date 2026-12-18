"""Offline CPU probe. Input is an already digest-pinned package on stdin."""
import hashlib
import io
import json
import math
import stat
import struct
import sys
import zipfile

MIB = 1 << 20
FILES = {"model.onnx", "LICENSE.txt", "MODEL_CARD.md", "NOTICE.txt",
         "README.md", "smoke.rgb", "smoke.json"}
METADATA = {"manifest.json", "SHA256SUMS"}


def require(condition):
    if not condition:
        raise ValueError("invalid model package")


def unique(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result)
        result[key] = value
    return result


def sha(data):
    return hashlib.sha256(data).hexdigest()


def unpack(stream):
    with zipfile.ZipFile(stream) as archive:
        require(len(archive.filelist) == len(FILES | METADATA))
        require(set(archive.namelist()) == FILES | METADATA)
        for entry in archive.filelist:
            require(entry.orig_filename == entry.filename)
            require(stat.S_IFMT(entry.external_attr >> 16) in (0, stat.S_IFREG))
            require(entry.compress_type in (zipfile.ZIP_DEFLATED, zipfile.ZIP_STORED))
            limit = {"model.onnx": 128 * MIB, "smoke.rgb": 3 * MIB}.get(entry.filename, MIB)
            require(0 < entry.file_size <= limit)
        files = {name: archive.read(name) for name in archive.namelist()}
    manifest = json.loads(files["manifest.json"], object_pairs_hook=unique)
    listed = manifest["files"]
    require(len(listed) == len(FILES) and {item["file"] for item in listed} == FILES)
    checks = {name: sha(files[name]) for name in FILES | {"manifest.json"}}
    lines = files["SHA256SUMS"].decode("ascii").splitlines()
    require(sorted(lines) == sorted(f"{h}  {name}" for name, h in checks.items()))
    for item in listed:
        name = item["file"]
        require(item["bytes"] == len(files[name]) and item["sha256"] == checks[name])
    require(manifest["weights"] == next(item for item in listed if item["file"] == "model.onnx"))
    for field in ("license", "name", "revision", "source"):
        require(isinstance(manifest[field], str) and manifest[field].strip())
    require(manifest["device"] == "CPUExecutionProvider")
    return manifest, files


def check_graph(message, onnx):
    # Check tensors in nested graphs and attributes before passing bytes to ORT.
    if isinstance(message, onnx.TensorProto):
        require(not message.external_data and message.data_location == onnx.TensorProto.DEFAULT)
    if isinstance(message, onnx.NodeProto):
        require(not message.domain)
    for field, value in message.ListFields():
        if field.type == field.TYPE_MESSAGE:
            for child in (value if field.is_repeated else [value]):
                check_graph(child, onnx)


def integer(value, upper):
    return type(value) is int and 0 <= value < upper


def finite(value):
    return type(value) in (int, float) and math.isfinite(value)


def instance_spec(out, channels):
    if "instance" not in out:
        return None
    spec = out["instance"]
    require(isinstance(spec, dict) and set(spec) == {"channel", "marker", "threshold", "min_pixels"})
    require(integer(spec["channel"], channels) and spec["channel"] != out["used_channel"])
    require(spec["marker"] in ("center", "distance"))
    require(finite(spec["threshold"]) and 0 < spec["threshold"] < 1)
    require(integer(spec["min_pixels"], 1 << 31) and spec["min_pixels"] > 0)
    return spec


def detection_spec(out):
    """One box per column. Class scores are probabilities, without objectness."""
    require(set(out) == {"name", "shape", "decoder", "labels", "targets", "threshold"})
    require(out["decoder"] == "cxcywh_scores_radians")
    batch, channels, boxes = out["shape"]
    require(integer(batch, 2) and batch == 1 and integer(channels, 70) and channels >= 6)
    require(integer(boxes, 65537) and boxes > 0)
    labels = out["labels"]
    require(isinstance(labels, list) and len(labels) == channels - 5)
    require(all(isinstance(x, str) and x.strip() == x and 0 < len(x.encode()) <= 64 for x in labels))
    require(len(set(labels)) == len(labels))
    targets = out["targets"]
    require(isinstance(targets, list) and targets and all(t in labels for t in targets))
    require(len(set(targets)) == len(targets))
    return [labels.index(t) for t in targets]


def detection_bytes(result, indices, threshold):
    import numpy as np

    rows = result[0].T
    scores = rows[:, 4:-1]
    require(scores.min() >= 0 and scores.max() <= 1)
    # Pick the best class across the whole vocabulary *before* filtering.
    classes = scores.argmax(axis=1)
    confidence = scores.max(axis=1)
    selected = np.flatnonzero((confidence >= threshold) & np.isin(classes, indices))
    require(len(selected) <= 4096)
    data = bytearray(struct.pack("<I", len(selected)))
    for i in selected:
        x, y, w, h = rows[i, :4]
        require(w > 0 and h > 0)
        data.extend(struct.pack("<6fI", x, y, w, h, rows[i, -1], confidence[i], indices.index(classes[i])))
    return bytes(data)


def load_model(manifest, files):
    import numpy as np
    import onnx
    import onnxruntime as ort

    inp, out = manifest["input"], manifest["output"]
    require(inp["layout"] == "NCHW" and inp["channels"] == "RGB" and inp["dtype"] == "float32")
    require(inp["shape"][:2] == [1, 3] and len(inp["shape"]) == 4 and all(type(x) is int for x in inp["shape"]))
    height, width = inp["shape"][2:]
    require(all(integer(d, 1025) and d > 0 for d in (height, width)))
    require(finite(inp["divisor"]) and inp["divisor"] > 0)
    for key in ("mean", "std"):
        require(len(inp[key]) == 3 and all(finite(v) for v in inp[key]))
    require(min(inp["std"]) > 0)
    channels = out["shape"][1]
    require(finite(out["threshold"]) and 0 < out["threshold"] < 1)
    operation = manifest.get("operation", "semantic_segment")
    require(operation in ("semantic_segment", "oriented_detection"))
    detection = operation == "oriented_detection"
    if detection:
        indices = detection_spec(out)
    else:
        require("decoder" not in out and "targets" not in out)
        require(integer(channels, 65) and channels > 0 and out["shape"] == [1, channels, height, width])
        require(integer(out["used_channel"], channels) and out["activation"] == "sigmoid")
        require(set(out["labels"]) == {"0", "1"} and out["labels"]["0"] == "background")
        require(isinstance(out["labels"]["1"], str) and out["labels"]["1"].strip() not in ("", "background"))
        instance = instance_spec(out, channels)
    tiling = manifest["tiling"]
    step, border = tiling["step"], tiling["border"]
    require(integer(step, width + 1) and step > 0 and integer(border, width))
    require(width == height == step + 2 * border)
    require(tiling["padding"] == "reflect" and tiling["resampling"] == "average")
    if detection:
        require(set(tiling) == {"step", "border", "padding", "resampling"})
    else:
        require(tiling["probability_resampling"] == "bilinear")
    sample = json.loads(files["smoke.json"], object_pairs_hook=unique)
    require(sample["generated_input"] == "smoke.rgb" and sample["layout"] == "HWC")
    require(sample["dtype"] == "uint8" and sample["shape"] == [height, width, 3])
    require(sample["output"] == out["name"])
    weights = files.pop("model.onnx")
    graph = onnx.load_model_from_string(weights)
    require(not graph.functions and not graph.training_info)
    require(graph.ir_version == manifest["ir_version"])
    require([(x.domain, x.version) for x in graph.opset_import] == [("", manifest["opset"])])
    check_graph(graph, onnx)
    onnx.checker.check_model(graph)
    del graph
    options = ort.SessionOptions()
    options.intra_op_num_threads = 1
    options.inter_op_num_threads = 1
    session = ort.InferenceSession(weights, sess_options=options, providers=["CPUExecutionProvider"])
    require(session.get_providers() == ["CPUExecutionProvider"])
    for ports, spec in ((session.get_inputs(), inp), (session.get_outputs(), out)):
        require(len(ports) == 1 and ports[0].name == spec["name"] and ports[0].type == "tensor(float)")
        shape = ports[0].shape
        require(len(shape) == len(spec["shape"]) and (shape[0] == 1 or isinstance(shape[0], str)))
        require(shape[1:] == spec["shape"][1:])
    def predict(rgb):
        pixels = np.frombuffer(rgb, np.uint8).reshape(sample["shape"])
        x = ((pixels.astype(np.float32) / inp["divisor"] - mean) / std)
        require(np.isfinite(x).all())
        result, = session.run([out["name"]], {inp["name"]: np.ascontiguousarray(x.transpose(2, 0, 1)[None])})
        require(list(result.shape) == out["shape"] and np.isfinite(result).all())
        return result

    mean, std = (np.asarray(inp[k], np.float32) for k in ("mean", "std"))
    smoke = files["smoke.rgb"]

    def check_sample():
        result = predict(smoke)
        tested = set()
        for index, expected in sample["indices_and_values"]:
            require(len(index) == result.ndim and all(integer(i, n) for i, n in zip(index, result.shape)))
            require(finite(expected) and math.isclose(float(result[tuple(index)]), expected, rel_tol=1e-4, abs_tol=1e-4))
            tested.add(index[1])
        require(tested == set(range(channels)))

        if detection:
            detection_bytes(result, indices, out["threshold"])

    check_sample()
    meta = dict(width=width, height=height, threshold=out["threshold"], step=step, revision=manifest["revision"])
    if detection:
        meta["targets"] = out["targets"]
        return meta, check_sample, lambda rgb: detection_bytes(predict(rgb), indices, out["threshold"])

    meta["label"] = out["labels"]["1"]
    planes = [out["used_channel"]]
    if instance:
        planes.append(instance["channel"])

    def segment(rgb):
        logits = predict(rgb)[0, planes]
        return (1 / (1 + np.exp(-np.clip(logits, -50, 50)))).astype("<f4").tobytes()

    if instance:
        meta["instance"] = {k: v for k, v in instance.items() if k != "channel"}
    return meta, check_sample, segment


def reply(data):
    sys.stdout.buffer.write(struct.pack(">I", len(data)))
    sys.stdout.buffer.write(data)
    sys.stdout.buffer.flush()


def serve():
    stream = sys.stdin.buffer
    size, = struct.unpack(">I", stream.read(4))
    require(0 < size <= 128 * MIB)
    meta, check_sample, infer = load_model(*unpack(io.BytesIO(stream.read(size))))
    reply(json.dumps(meta, ensure_ascii=False).encode())
    while header := stream.read(4):
        length, = struct.unpack(">I", header)
        if length == 0:
            check_sample()
            reply(b"ok")
        else:
            require(length == 3 * meta["width"] * meta["height"])
            reply(infer(stream.read(length)))


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["serve"]:
            serve()
        else:
            load_model(*unpack(io.BytesIO(sys.stdin.buffer.read())))
            print("verified")
    except ImportError:
        sys.exit(2)
    except Exception:
        sys.exit(1)
