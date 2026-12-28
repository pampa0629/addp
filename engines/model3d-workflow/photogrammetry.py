"""Local-coordinate aerial photogrammetry pipeline for the Model3D runtime.

The first supported slice intentionally ends at a cleaned GLB with vertex colors.
It does not claim surveyed georeferencing or final texture baking.
"""
from __future__ import annotations

import json
import os
import shutil
import struct
import subprocess
import tempfile
import time
from pathlib import Path
from typing import Any, Callable

import numpy as np
from PIL import Image
from scipy.spatial import cKDTree


IMAGE_EXTENSIONS = {".jpg", ".jpeg", ".png"}
MAX_IMAGES = 500
MAX_SOURCE_BYTES = 8 * 1024 * 1024 * 1024
DEFAULT_IMAGE_DIMENSION = 1600


class PhotogrammetryError(Exception):
    def __init__(self, code: str, message: str, details: str | None = None) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.details = details


CommandRunner = Callable[[list[str], int | None], Any]


def available(values: dict[str, str] | None = None) -> bool:
    """Return whether the optional local photogrammetry toolchain is configured."""
    values = values or os.environ
    colmap = values.get("MODEL3D_COLMAP_BIN") or shutil.which("colmap")
    openmvs = Path(values.get("MODEL3D_OPENMVS_BIN_DIR") or "")
    return bool(colmap and Path(colmap).is_file() and os.access(colmap, os.X_OK)
                and all((openmvs / name).is_file() for name in ("InterfaceCOLMAP", "DensifyPointCloud", "ReconstructMesh")))


def reconstruct(
    image_root: Path,
    output: Path,
    options: dict[str, Any] | None = None,
    *,
    runner: CommandRunner | None = None,
    timeout_seconds: int | None = None,
    env: dict[str, str] | None = None,
) -> dict[str, Any]:
    options = options or {}
    _validate_options(options)
    started = time.monotonic()
    images = _collect_images(image_root)
    if not images:
        raise PhotogrammetryError("INVALID_PARAMS", "photogrammetry source directory contains no supported images")
    if len(images) > MAX_IMAGES:
        raise PhotogrammetryError("INVALID_PARAMS", f"photogrammetry supports at most {MAX_IMAGES} images")
    total_bytes = sum(path.stat().st_size for path in images)
    if total_bytes > MAX_SOURCE_BYTES:
        raise PhotogrammetryError("INVALID_PARAMS", "photogrammetry source exceeds the 8 GiB input budget")

    values = env if env is not None else os.environ
    colmap = _configured_executable(values.get("MODEL3D_COLMAP_BIN"), "colmap")
    openmvs_dir = _configured_directory(values.get("MODEL3D_OPENMVS_BIN_DIR"))
    required_openmvs = ["InterfaceCOLMAP", "DensifyPointCloud", "ReconstructMesh"]
    missing = [name for name in required_openmvs if not (openmvs_dir / name).is_file()]
    if missing:
        raise PhotogrammetryError(
            "CONVERTER_UNAVAILABLE",
            "OpenMVS photogrammetry tools are unavailable",
            ", ".join(missing),
        )

    with tempfile.TemporaryDirectory(prefix="addp-photogrammetry-") as temp:
        work = Path(temp)
        image_dir = work / "images"
        image_dir.mkdir()
        _prepare_images(images, image_root, image_dir, int(options.get("max_image_dimension", DEFAULT_IMAGE_DIMENSION)))
        colmap_dir = work / "colmap"
        colmap_dir.mkdir()
        database = colmap_dir / "database.db"
        sparse = colmap_dir / "sparse"
        sparse.mkdir()
        dense = colmap_dir / "dense"
        dense.mkdir()

        _run([colmap, "feature_extractor", "--database_path", str(database), "--image_path", str(image_dir),
              "--ImageReader.single_camera", "1", "--ImageReader.camera_model", "SIMPLE_RADIAL",
              "--FeatureExtraction.use_gpu", "0", "--FeatureExtraction.max_image_size", str(options["max_image_dimension"])], runner, timeout_seconds)
        _run([colmap, "exhaustive_matcher", "--database_path", str(database), "--FeatureMatching.use_gpu", "0"], runner, timeout_seconds)
        _run([colmap, "mapper", "--database_path", str(database), "--image_path", str(image_dir),
              "--output_path", str(sparse), "--Mapper.ba_use_gpu", "0"], runner, timeout_seconds)
        model = sparse / "0"
        if not model.is_dir():
            raise PhotogrammetryError("EXECUTION_FAILED", "COLMAP did not produce a registered sparse model", str(sparse))
        _run([colmap, "image_undistorter", "--image_path", str(image_dir), "--input_path", str(model),
              "--output_path", str(dense), "--output_type", "COLMAP",
              "--max_image_size", str(options["max_image_dimension"])], runner, timeout_seconds)
        openmvs = work / "openmvs"
        openmvs.mkdir()
        interface = str(openmvs_dir / "InterfaceCOLMAP")
        _run([interface, "-w", str(openmvs), "-i", str(dense), "-o", "scene.mvs",
              "--image-folder", str(dense / "images"), "--max-threads", str(options["max_threads"])], runner, timeout_seconds)
        dense_ply = openmvs / "scene_dense.ply"
        _run([str(openmvs_dir / "DensifyPointCloud"), "-w", str(openmvs), "-i", "scene.mvs",
              "-o", dense_ply.name, "--max-threads", str(options["max_threads"]), "--gpu-device", "-1",
              "--resolution-level", str(options["resolution_level"]), "--max-resolution", str(options["max_resolution"]),
              "--min-resolution", "640", "--sub-resolution-levels", "1", "--number-views", str(options["number_views"]),
              "--number-views-fuse", str(options["number_views_fuse"]), "--iters", "2", "--geometric-iters", "1",
              "--tower-mode", "0", "--estimate-roi", "1.1", "--crop-to-roi", "1"], runner, timeout_seconds)
        mesh_ply = openmvs / "scene_mesh.ply"
        _run([str(openmvs_dir / "ReconstructMesh"), "-w", str(openmvs), "-i", "scene.mvs",
              "-p", dense_ply.name, "-o", mesh_ply.name, "--export-type", "ply",
              "--max-threads", str(options["max_threads"]), "--integrate-only-roi", "1",
              "--remove-spurious", str(options["remove_spurious"]), "--remove-spikes", "1",
              "--close-holes", "10", "--smooth", "1"], runner, timeout_seconds)
        if not mesh_ply.is_file() or not dense_ply.is_file():
            raise PhotogrammetryError("OUTPUT_NOT_FOUND", "OpenMVS did not produce dense point cloud and mesh")
        _write_vertex_color_glb(mesh_ply, dense_ply, output, int(options["vertex_color_neighbors"]))

        sparse_images = _count_registered_images(model)
        dense_points = _ply_element_count(dense_ply, "vertex")
        vertices = _ply_element_count(mesh_ply, "vertex")
        faces = _ply_element_count(mesh_ply, "face")
        return {
            "image_count": len(images),
            "registered_images": sparse_images,
            "dense_points": dense_points,
            "mesh_vertices": vertices,
            "mesh_faces": faces,
            "coordinate_mode": "local_unscaled",
            "coordinate_note": "输入照片未提供经核验的控制点，本结果使用局部坐标，不宣称测量级地理配准。",
            "color_mode": "vertex_color",
            "texture_baking": "not_attempted",
            "elapsed_seconds": round(time.monotonic() - started, 3),
            "pipeline": {"colmap": colmap, "openmvs": str(openmvs_dir)},
        }


def _validate_options(options: dict[str, Any]) -> None:
    allowed = {"max_image_dimension", "max_resolution", "resolution_level", "number_views", "number_views_fuse",
               "remove_spurious", "max_threads", "vertex_color_neighbors"}
    if set(options) - allowed:
        raise PhotogrammetryError("INVALID_PARAMS", "unsupported photogrammetry options")
    ranges = {
        "max_image_dimension": (640, 4056, DEFAULT_IMAGE_DIMENSION), "max_resolution": (640, 2400, 1600),
        "resolution_level": (0, 2, 1), "number_views": (3, 8, 5), "number_views_fuse": (1, 4, 2),
        "remove_spurious": (1, 100, 50), "max_threads": (1, 32, min(os.cpu_count() or 1, 18)),
        "vertex_color_neighbors": (1, 8, 4),
    }
    for name, (low, high, default) in ranges.items():
        value = options.get(name, default)
        if isinstance(value, bool) or not isinstance(value, int) or not low <= value <= high:
            raise PhotogrammetryError("INVALID_PARAMS", f"{name} must be an integer in [{low}, {high}]")
        options[name] = value


def _collect_images(root: Path) -> list[Path]:
    return sorted(path for path in root.rglob("*") if path.is_file() and path.suffix.lower() in IMAGE_EXTENSIONS)


def _prepare_images(images: list[Path], root: Path, output: Path, max_dimension: int) -> None:
    for source in images:
        relative = source.relative_to(root)
        target = output / relative.with_suffix(".jpg")
        target.parent.mkdir(parents=True, exist_ok=True)
        with Image.open(source) as image:
            image = image.convert("RGB")
            image.thumbnail((max_dimension, max_dimension), Image.Resampling.LANCZOS)
            image.save(target, format="JPEG", quality=95, optimize=True)


def _configured_executable(value: str | None, fallback: str) -> str:
    candidate = value or shutil.which(fallback) or ""
    if not candidate or not Path(candidate).is_file() or not os.access(candidate, os.X_OK):
        raise PhotogrammetryError("CONVERTER_UNAVAILABLE", f"{fallback} executable was not found", candidate or fallback)
    return candidate


def _configured_directory(value: str | None) -> Path:
    directory = Path(value or "")
    if not directory.is_dir():
        raise PhotogrammetryError("CONVERTER_UNAVAILABLE", "MODEL3D_OPENMVS_BIN_DIR is not a directory", str(directory))
    return directory


def _run(command: list[str], runner: CommandRunner | None, timeout_seconds: int | None) -> None:
    if runner is None:
        result = subprocess.run(command, capture_output=True, text=True, check=False, timeout=timeout_seconds,
                                env={k: v for k, v in os.environ.items() if not k.upper().endswith("_SERVICE_CLIENT_SECRET")})
    else:
        result = runner(command, timeout_seconds)
    if getattr(result, "returncode", 1) != 0:
        details = (getattr(result, "stderr", "") or getattr(result, "stdout", "") or "").strip()
        raise PhotogrammetryError("EXECUTION_FAILED", "photogrammetry command failed", details or str(command))


def _read_header(stream) -> tuple[int, int, int]:
    data = b""
    while b"end_header" not in data:
        line = stream.readline()
        if not line:
            raise PhotogrammetryError("INVALID_OUTPUT", "invalid PLY header")
        data += line
    text = data.decode("ascii", errors="strict")
    vertex = next((int(line.split()[2]) for line in text.splitlines() if line.startswith("element vertex")), 0)
    face = next((int(line.split()[2]) for line in text.splitlines() if line.startswith("element face")), 0)
    if "format binary_little_endian 1.0" not in text or not vertex:
        raise PhotogrammetryError("INVALID_OUTPUT", "only binary little-endian PLY is supported")
    return len(data), vertex, face


def _ply_element_count(path: Path, element: str) -> int:
    with path.open("rb") as stream:
        data = b""
        while b"end_header" not in data:
            data += stream.readline()
    text = data.decode("ascii", errors="strict")
    return next((int(line.split()[2]) for line in text.splitlines() if line.startswith(f"element {element}")), 0)


def _read_mesh(path: Path) -> tuple[np.ndarray, np.ndarray]:
    with path.open("rb") as stream:
        header, vertices, faces = _read_header(stream)
        position = np.fromfile(stream, dtype="<f4", count=vertices * 3).reshape(vertices, 3).copy()
        indices = np.empty((faces, 3), dtype="<u4")
        for index in range(faces):
            count = struct.unpack("<B", stream.read(1))[0]
            if count != 3:
                raise PhotogrammetryError("INVALID_OUTPUT", "OpenMVS mesh contains a non-triangle face")
            indices[index] = struct.unpack("<III", stream.read(12))
    return position, indices


def _read_dense(path: Path) -> tuple[np.ndarray, np.ndarray]:
    with path.open("rb") as stream:
        _read_header(stream)
        count = _ply_element_count(path, "vertex")
        position = np.empty((count, 3), dtype=np.float32)
        colors = np.empty((count, 3), dtype=np.uint8)
        for index in range(count):
            raw = stream.read(27)
            if len(raw) != 27:
                raise PhotogrammetryError("INVALID_OUTPUT", "dense PLY ended before all vertices were read")
            position[index] = struct.unpack_from("<fff", raw, 0)
            colors[index] = list(raw[12:15])
            view_count = struct.unpack("<B", stream.read(1))[0]
            stream.seek(4 * view_count, 1)
            weight_count = struct.unpack("<B", stream.read(1))[0]
            stream.seek(4 * weight_count, 1)
    return position, colors


def _write_vertex_color_glb(mesh: Path, dense: Path, output: Path, neighbors: int) -> None:
    positions, faces = _read_mesh(mesh)
    dense_positions, dense_colors = _read_dense(dense)
    tree = cKDTree(dense_positions)
    colors = np.empty((len(positions), 3), dtype=np.uint8)
    for start in range(0, len(positions), 100_000):
        end = min(start + 100_000, len(positions))
        distances, indexes = tree.query(positions[start:end], k=neighbors, workers=-1)
        if neighbors == 1:
            colors[start:end] = dense_colors[indexes]
            continue
        weights = 1.0 / np.maximum(distances, 1e-5)
        weights /= weights.sum(axis=1, keepdims=True)
        colors[start:end] = np.clip((dense_colors[indexes] * weights[..., None]).sum(axis=1), 0, 255).astype(np.uint8)
    positions[:, 1] *= -1
    positions[:, 2] *= -1
    blob = bytearray()
    views = []
    def add(data: bytes, target: int) -> int:
        offset = (len(blob) + 3) & ~3
        blob.extend(b"\0" * (offset - len(blob)))
        blob.extend(data)
        views.append({"buffer": 0, "byteOffset": offset, "byteLength": len(data), "target": target})
        return len(views) - 1
    pv = add(positions.astype("<f4").tobytes(), 34962)
    cv = add(colors.tobytes(), 34962)
    iv = add(faces.astype("<u4").reshape(-1).tobytes(), 34963)
    accessors = [
        {"bufferView": pv, "componentType": 5126, "count": len(positions), "type": "VEC3",
         "min": positions.min(axis=0).tolist(), "max": positions.max(axis=0).tolist()},
        {"bufferView": cv, "componentType": 5121, "count": len(positions), "type": "VEC3", "normalized": True},
        {"bufferView": iv, "componentType": 5125, "count": faces.size, "type": "SCALAR"},
    ]
    document = {
        "asset": {"version": "2.0", "generator": "ADDP Model3D photogrammetry"},
        "extensionsUsed": ["KHR_materials_unlit"], "scene": 0, "scenes": [{"nodes": [0]}],
        "nodes": [{"mesh": 0, "name": "Photogrammetry local model"}],
        "meshes": [{"primitives": [{"attributes": {"POSITION": 0, "COLOR_0": 1}, "indices": 2, "material": 0}]}],
        "materials": [{"doubleSided": True, "pbrMetallicRoughness": {"baseColorFactor": [1, 1, 1, 1], "metallicFactor": 0, "roughnessFactor": 1},
                       "extensions": {"KHR_materials_unlit": {}}}],
        "buffers": [{"byteLength": len(blob)}], "bufferViews": views, "accessors": accessors,
    }
    json_bytes = json.dumps(document, separators=(",", ":")).encode("utf-8")
    json_bytes += b" " * ((4 - len(json_bytes) % 4) % 4)
    padded_blob = bytes(blob) + b"\0" * ((4 - len(blob) % 4) % 4)
    total = 12 + 8 + len(json_bytes) + 8 + len(padded_blob)
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(struct.pack("<4sII", b"glTF", 2, total) + struct.pack("<II", len(json_bytes), 0x4E4F534A) + json_bytes
                        + struct.pack("<II", len(padded_blob), 0x004E4942) + padded_blob)


def _count_registered_images(model: Path) -> int:
    """Count registered COLMAP images from either text or binary sparse output."""
    text_path = model / "images.txt"
    if text_path.is_file():
        return sum(
            1
            for line in text_path.read_text(encoding="utf-8", errors="ignore").splitlines()
            if line and not line.startswith("#") and len(line.split()) >= 10 and line.split()[0].isdigit()
        )
    binary_path = model / "images.bin"
    if not binary_path.is_file():
        return 0
    with binary_path.open("rb") as stream:
        raw = stream.read(8)
        if len(raw) != 8:
            return 0
        count = struct.unpack("<Q", raw)[0]
        for _ in range(count):
            if len(stream.read(4 + 8 * 7 + 4)) != 64:
                return 0
            while True:
                byte = stream.read(1)
                if not byte:
                    return 0
                if byte == b"\\0":
                    break
            points = stream.read(8)
            if len(points) != 8:
                return 0
            stream.seek(struct.unpack("<Q", points)[0] * 24, 1)
    return int(count)
