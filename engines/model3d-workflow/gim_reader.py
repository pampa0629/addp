"""Bounded GIMPKGT line inspection. Archive parsing runs only in the child."""
import base64
import hashlib
import json
import math
from pathlib import Path
import re
import struct
import subprocess
import sys
import tempfile
import threading
import unicodedata
import zlib

MAX_SOURCE = 8 << 20
MAX_REQUEST = 4 * ((MAX_SOURCE + 2) // 3) + 4096
MAX_EXPANDED = 32 << 20
MAX_FILES = 4096
MAGIC = bytes.fromhex("377abcaf271c")
OPERATORS = ("gim_probe", "gim_inspect", "gim_inventory")
_SLOTS = threading.BoundedSemaphore(2)
_CHILD = re.compile(r"SUBSYSTEM\d*|SUBDEVICE\d+|SUBLOGICALMODEL\d+|SECTION\d+|STRAINSECTION\d+|"
                    r"GROUP\d+|BASE\d+(?:\.BASE)?|TOWER\d*|STRING\d+\.STRING")


class InvalidPackage(Exception):
    pass


class Unsupported(Exception):
    pass


class Limit(Exception):
    pass


def available():
    try:
        from libarchive.read import new_archive_read
        with new_archive_read(format_name="7zip", filter_name="none"):
            pass
    except Exception:
        return False
    return True


def _require(condition):
    if not condition:
        raise InvalidPackage


def _budget(condition):
    if not condition:
        raise Limit


def _archive(data):
    _budget(len(data) <= MAX_SOURCE)
    _require(data.startswith(b"GIMPKGT"))
    offset = data.find(MAGIC, 7, 8192)
    _require(offset >= 7 and data.find(MAGIC, offset + 1, 8192) == -1)
    header = data[offset:offset + 32]
    _require(len(header) == 32)
    major, minor, checksum, pos, size, digest = struct.unpack("<BBIQQI", header[6:])
    if major != 0 or minor > 4:
        raise Unsupported
    _require(zlib.crc32(header[12:]) == checksum)
    _budget(size <= 1 << 20)
    _require(size > 0 and offset + 32 + pos + size == len(data))
    _require(zlib.crc32(data[-size:]) == digest)
    return data[offset:]


def _key(path):
    _require(isinstance(path, str) and 0 < len(path) <= 512 and not re.search(r"[\\:\x00-\x1f]", path))
    parts = path.split("/")
    _require(len(parts) <= 12 and all(p not in ("", ".", "..") for p in parts))
    return unicodedata.normalize("NFC", path).casefold()


def _node(content):
    entity = family = None
    children = {}
    for line in content.decode("utf-8-sig").splitlines():
        field, _, value = line.partition("=")
        field, value = field.strip().upper(), value.strip()
        if field == "ENTITYNAME":
            _require(entity is None and 0 < len(value) <= 64)
            entity = value.upper()
        elif field == "BASEFAMILY" and value:
            _require(family is None and "/" not in value and value.lower().endswith(".fam"))
            family = _key("cbm/" + value)
        elif _CHILD.fullmatch(field):
            _require(field not in children and "/" not in value and value.lower().endswith(".cbm"))
            children[field] = _key("cbm/" + value)
    return entity, children, family


def _family(content):
    # The source uses both FIELD=value and FIELD=localized label=value.
    fields = {}
    for line in content.decode("utf-8-sig").splitlines():
        field, _, value = line.partition("=")
        field = field.strip().upper()
        if field in {"TOWERNUMBER", "NOMINALHEIGHT", "TOWERHEIGHT", "PHASE", "BUNDLENUMBER", "长度", "起始杆塔", "终止杆塔"}:
            value = value.rsplit("=", 1)[-1].strip()
            if field in fields or not re.fullmatch(r"[\w.+()-]{1,32}", value):
                fields[field] = ""
            else:
                fields[field] = value
    return fields


def _object_id(name):
    return hashlib.sha256(name.encode()).hexdigest()[:16]


def _fields(content):
    """Only fields used to verify links or select a local tower template."""
    result = {}
    for line in content.decode("utf-8-sig").splitlines():
        key, _, value = line.partition("=")
        key = key.strip().upper()
        if key in {"SPLIT", "KVALUE", "GROUPTYPE", "WIRETYPE", "ISJUMPER", "BLHA", "POINT0.BLHA", "POINT1.BLHA",
                   "FRONTSTRING", "BACKSTRING", "OBJECTMODELPOINTER", "TRANSFORMMATRIX",
                   "MODLEG", "DEVICETYPE", "SOLIDMODELS.NUM", "SOLIDMODEL0", "TRANSFORMMATRIX0"} or (
                re.fullmatch(r"STRING[0-9]+\.GPOINT|POINT[01]\.MATRIX[0-9]+", key)):
            value = value.strip()
            result[key] = value if key not in result and len(value) <= 512 else ""
    return result


def _reference(folder, value, suffix):
    if not value or "/" in value or not value.lower().endswith(suffix):
        return None
    try:
        return _key(folder + "/" + value)
    except InvalidPackage:
        return None


def _blha(value):
    if not value:
        return None
    try:
        p = tuple(map(float, value.split(",")))
    except ValueError:
        return None
    if len(p) == 4 and all(abs(x) <= cap for x, cap in zip(p, (90, 180, 20000, 360))):
        return p
    return None


def _line_paths(nodes, first):
    # Only follow the named hierarchy. Shared groups can have several parents.
    paths = {}
    count = 0
    for label, section in nodes[first][1].items():
        if not re.fullmatch(r"SECTION\d{1,5}", label) or section not in nodes or nodes[section][0] != "F2SYSTEM":
            continue
        for tag, strain in nodes[section][1].items():
            count += 1
            if count > 65536:
                return {}
            if not re.fullmatch(r"STRAINSECTION\d{1,5}", tag) or strain not in nodes or nodes[strain][0] != "F3SYSTEM":
                continue
            pair = (int(label[7:]), int(tag[13:]))
            for slot, group in nodes[strain][1].items():
                count += 1
                if count > 65536:
                    return {}
                if slot.startswith("GROUP"):
                    paths.setdefault(group, set()).add(pair)
    return paths


_UNIT = (1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1)


def _template(files, group, device):
    # Only the direct, identity-transform, equal-foot configuration is supported.
    if tuple(map(float, group.get("MODLEG", "").split(","))) != (0, 0, 0, 0):
        return None
    if tuple(map(float, device["TRANSFORMMATRIX"].split(","))) != _UNIT:
        return None
    target = _reference("dev", device["OBJECTMODELPOINTER"], ".dev")
    for directory, suffix in (("phm", ".phm"), ("mod", ".mod")):
        if len(files[target]) > 65536:
            return None
        obj = _fields(files[target])
        if directory == "phm" and obj.get("DEVICETYPE") != "TOWER":
            return None
        if obj["SOLIDMODELS.NUM"] != "1" or tuple(map(float, obj["TRANSFORMMATRIX0"].split(","))) != _UNIT:
            return None
        target = _reference(directory, obj["SOLIDMODEL0"], suffix)
    return target


def _tower_parts(raw, height):
    """Select the cumulative body, matching leg and zero-offset foot. Units are mm."""
    lines = raw.decode("utf-8-sig").splitlines()
    choices = [line.strip().lower().split(",") for line in lines if line.strip().upper().startswith("H,")]
    matches = [entry for entry in choices if len(entry) == 4 and float(entry[1]) == height]
    if len(matches) != 1:
        return None
    _, _, body, leg = matches[0]
    if not re.fullmatch(r"body[1-9]\d?", body) or not re.fullmatch(r"leg[1-9]\d?", leg):
        return None
    wanted = {"body" + str(i) for i in range(1, int(body[4:]) + 1)}
    selected = set()
    points, rods, links = {}, {}, []
    identifiers = set()
    section = parent = active = ""
    for line in lines:
        fields = line.strip().lower().split(",")
        kind = fields[0]
        if re.fullmatch(r"(?:body|leg|subleg)\d+", kind):
            section = kind
            if not kind.startswith("subleg"):
                parent = kind
            active = "body" if kind in wanted else "legs" if kind == leg else ""
        elif kind == "h" + section and section.startswith("subleg") and parent == leg:
            active = "feet" if len(fields) == 2 and float(fields[1]) == 0 else ""
        else:
            if kind == "p" and len(fields) == 5:
                if len(identifiers) >= 131072 or fields[1] in identifiers:
                    return None
                identifiers.add(fields[1])
                if not active:
                    continue
                xyz = tuple(round(float(v)) for v in fields[2:])
                if any(abs(v) > 500000 for v in xyz):
                    return None
                points[fields[1]] = (active, xyz)
            elif kind == "r":
                if len(links) >= 65536 or len(fields) < 3:
                    return None
                links.append((fields[1], fields[2]))
            continue
        if active:
            if section in selected:
                return None
            selected.add(section)
            rods.setdefault(active, [])
    # Some exporters append the entire R list after the last leg.
    for start, end in links:
        if start not in identifiers or end not in identifiers:
            return None
        if start in points and end in points:
            part, a = points[start]
            _, b = points[end]
            rods[part].extend((*a, *b))
    if not wanted.issubset(selected) or not all(rods.get(part) for part in ("body", "legs", "feet")):
        return None
    # H selects a leg. Its bottom can be above template zero. Align G points
    # and members to the same support plane as the instance matrices.
    z0 = min(rods["feet"][2::3])
    for data in rods.values():
        for i in range(2, len(data), 3):
            data[i] -= z0
            if abs(data[i]) > 500000:
                return None
    mounts = {}
    for line in lines:
        cols = line.strip().split(",")
        if len(cols) != 6 or cols[0].upper() != "G":
            continue
        tag = cols[2].strip()
        try:
            x, y, z = (round(float(v)) for v in cols[3:])
            pos = (x, y, z - z0)
        except (ValueError, OverflowError):
            pos = None
        mounts[tag] = pos if tag not in mounts and pos and max(map(abs, pos)) <= 500000 else None
    # Exact matches in this one template are evidence only, not remappings.
    colocated = {}
    for name, point in mounts.items():
        if point and re.fullmatch(r"[\w+()-]{1,32}", name):
            colocated.setdefault(point, []).append(name)
    return rods, mounts, colocated


def _pose(text):
    """Last row of a rigid instance matrix. Its translation is in metres."""
    try:
        m = tuple(map(float, text.split(",")))
    except ValueError:
        return None
    if (len(m) != 16 or not all(map(math.isfinite, m))
            or m[3::4] != (0, 0, 0, 1) or max(map(abs, m[12:15])) > 500):
        return None
    axes = [m[i:i + 3] for i in (0, 4, 8)]
    for i, a in enumerate(axes):
        if max(map(abs, a)) > 2:
            return None
        for j, b in enumerate(axes[:i + 1]):
            if abs(sum(x * y for x, y in zip(a, b)) - int(i == j)) > 1e-5:
                return None
    return [x for axis in axes for x in axis] + [x * 1000 for x in m[12:15]]


def _translation_mm(text):
    pose = _pose(text)
    return tuple(round(x) for x in pose[9:]) if pose else None


def _indexed_mesh(raw):
    """Only binary STL vertex data. Do not forward headers, attributes or normals."""
    if not raw or len(raw) < 84:
        return None
    count = struct.unpack_from("<I", raw, 80)[0]
    if not 0 < count <= 65536 or len(raw) != 84 + 50 * count:
        return None
    vertices, points, indices = {}, bytearray(), bytearray()
    for i in range(count):
        for offset in (12, 24, 36):
            xyz = struct.unpack_from("<3f", raw, 84 + i * 50 + offset)
            if xyz not in vertices:
                if len(vertices) >= 65536 or not all(abs(x) <= 100000 for x in xyz):
                    return None
                vertices[xyz] = len(vertices)
                points.extend(struct.pack("<3f", *xyz))
            indices.extend(struct.pack("<H", vertices[xyz]))
    if len(vertices) < 3:
        return None
    return {"xyz": base64.b64encode(points).decode("ascii"),
            "indices": base64.b64encode(indices).decode("ascii")}


def _solid_fields(raw):
    if not raw or len(raw) > 65536:
        return {}
    fields = {}
    for line in raw.decode("utf-8-sig").splitlines():
        key, _, value = line.partition("=")
        key = key.strip().upper()
        if key in {"DEVICETYPE", "SOLIDMODELS.NUM"} or re.fullmatch(r"(SOLIDMODEL|TRANSFORMMATRIX)[0-9]+", key):
            if key in fields or len(value) > 512:
                return {}
            fields[key] = value.strip()
    return fields


def _string_library(files, requests):
    """A fixed STRING -> device -> PHM -> STL chain, scoped to verified wire ends."""
    meshes, assemblies, cache = {}, {}, {}
    budget = 196608
    fields = {}

    def model(key):
        if key not in fields:
            fields[key] = _solid_fields(files.get(key))
        return fields[key]

    def build(key):
        nonlocal budget
        source = model(key)
        if source.get("DEVICETYPE") != "STRING":
            return None
        count = int(source["SOLIDMODELS.NUM"])
        if not 1 <= count <= 128 or len(source) != 2 + 2 * count:
            return None
        parts, triangles = [], 0
        for i in range(count):
            item = model(_reference("dev", source[f"SOLIDMODEL{i}"], ".dev"))
            if item.get("DEVICETYPE") not in {"INSULATOR", "FITTINGS"} or len(item) != 4:
                return None
            physical = model(_reference("phm", item["SOLIDMODEL0"], ".phm"))
            # Non-identity nested transforms require a separate profile.
            for node in (item, physical):
                if node.get("SOLIDMODELS.NUM") != "1" or tuple(map(float, node["TRANSFORMMATRIX0"].split(","))) != _UNIT:
                    return None
            if len(physical) != 3:
                return None
            name = _reference("mod", physical["SOLIDMODEL0"], ".stl")
            if not name or name not in files:
                return None
            mesh = _object_id(name)
            n = (len(files[name]) - 84) // 50
            triangles += n
            if triangles > 262144:
                return None
            if mesh not in cache:
                if len(cache) >= 128 or n > budget:
                    return None
                budget -= max(n, 0)
                cache[mesh] = _indexed_mesh(files[name])
            pose = _pose(source[f"TRANSFORMMATRIX{i}"])
            if not cache[mesh] or not pose:
                return None
            parts.append({"kind": item["DEVICETYPE"].lower(), "mesh": mesh, "pose": pose})
        return parts

    for key, instances in sorted(requests.items()):
        if len(assemblies) >= 32:
            break
        try:
            parts = build(key)
        except (KeyError, ValueError, OverflowError):
            continue
        if not parts:
            continue
        identifier = _object_id(key)
        assemblies[identifier] = parts
        for part in parts:
            meshes[part["mesh"]] = cache[part["mesh"]]
        for end, pose in instances:
            end["assembly"] = identifier
            end["basis"] = pose[:9]
    if assemblies:
        return {"meshes": meshes, "assemblies": assemblies}


def _attachments(wire, refs, slots, templates):
    # A missing lane must never shift the pairing of subsequent conductors.
    if wire.get("SPLIT") not in {"1", "2", "3", "4", "5", "6", "7", "8"}:
        return None
    count = int(wire["SPLIT"])
    if sum(".MATRIX" in key for key in wire) != 2 * count:
        return None
    result = []
    for i, ref in enumerate(refs):
        slot = slots.get(ref)
        if not slot:
            return None
        tower, label, anchor = slot
        tips = [_translation_mm(wire.get(f"POINT{i}.MATRIX{n}", "")) for n in range(count)]
        if None in tips or len(set(tips)) != count:
            return None
        end = {"name": label, "anchor_mm": anchor, "tips_mm": tips}
        if tower in templates:
            mounts, colocated = templates[tower]
            template = mounts.get(label)
            if template:
                end["template_mm"] = template
                names = colocated.get(anchor)
                if anchor != template and names and len(names) <= 8:
                    end["coincident"] = sorted(names)
        result.append(end)
    return result


def _local_offsets(points):
    """Local schematic only. Never export the origin, BLHA or a map CRS."""
    if len(points) < 2:
        return {}
    lat, lon, height, _ = points[min(points)]
    scale = math.pi * 6371000 / 180
    east = scale * math.cos(math.radians(lat))
    offsets = {}
    for key, (b, l, h, _) in points.items():
        dx = math.remainder(l - lon, 360) * east
        dy = (b - lat) * scale
        # Keep the tangent approximation local, including near the poles.
        if abs(math.remainder(l - lon, 360)) > 5 or max(abs(dx), abs(dy)) > 100000:
            return {}
        offsets[key] = (round(dx * 10), round(dy * 10), round((h - height) * 10))
    # Coincident positions cannot be picked independently at this precision.
    counts = {}
    for position in offsets.values():
        counts[position] = counts.get(position, 0) + 1
    return {key: value for key, value in offsets.items() if counts[value] == 1}


def _details(nodes, first, seen, families, files, towers, wires, requests):
    paths = _line_paths(nodes, first)
    parents = {}
    anchors, strings, string_counts, slots, instances = {}, {}, {}, {}, {}
    fields = {k: _fields(files[k]) for k in seen if nodes[k][0] == "F4SYSTEM" or k in towers or k in wires}
    for group in seen:
        if nodes[group][0] != "F4SYSTEM":
            continue
        children = nodes[group][1]
        devices = {child for tag, child in children.items() if tag.startswith("TOWER") and child in towers}
        for obj in devices | (set(children.values()) & wires):
            parents.setdefault(obj, set()).add(group)
        if fields[group].get("GROUPTYPE") == "TOWER":
            point = _blha(fields[group].get("BLHA"))
            if point:
                anchors.setdefault(point, set()).update(devices)
            string_counts[group] = 0
            for tag, child in children.items():
                if tag.endswith(".STRING") and child in seen:
                    string_counts[group] += 1
                    # A shared string or several candidate towers cannot prove an endpoint.
                    hits = strings.setdefault(child, set())
                    if len(hits) <= 1:
                        hits.update(devices if len(devices) == 1 else {None})

                    label = fields[group].get(tag.split(".")[0] + ".GPOINT", "")
                    if (child in slots or len(devices) != 1 or nodes[child][0] != "TOWER_DEVICE"
                            or not re.fullmatch(r"[\w+()-]{1,32}", label)):
                        slots[child] = None
                    else:
                        device = _fields(files[child])
                        pose = _pose(device.get("TRANSFORMMATRIX", ""))
                        target = _reference("dev", device.get("OBJECTMODELPOINTER"), ".dev")
                        if pose and target:
                            instances[child] = (target, pose)
                        anchor = tuple(round(x) for x in pose[9:]) if pose else None
                        slots[child] = (next(iter(devices)), label, anchor) if anchor else None

    details, cache, locations, templates = {}, {}, {}, {}
    remaining = 32768
    work = 32 << 20
    path_budget = 65536
    # Wire evidence is resolved only after all referenced tower templates.
    for obj in sorted(towers) + sorted(wires):
        groups = parents.get(obj, set())
        branches = set()
        for group in groups:
            positions = paths.get(group, ())
            path_budget -= len(positions)
            if path_budget < 0:
                branches.clear()
                break
            branches.update(positions)
        detail = {"paths": sorted(branches)}
        props = families.get(nodes[obj][2], {})
        if obj in wires:
            detail["declared"] = [props.get(key, "") for key in ("起始杆塔", "终止杆塔")]
        details[_object_id(obj)] = detail
        if len(groups) != 1:
            continue
        group = next(iter(groups))
        meta = fields[group]
        if obj in towers:
            if group not in string_counts:
                continue
            detail["strings"] = string_counts[group]
            point = _blha(meta.get("BLHA"))
            if point and anchors[point] == {obj}:
                locations[obj] = point
            try:
                name = _template(files, meta, fields[obj])
                height = float(props["NOMINALHEIGHT"]) * 1000
                if not name or not 0 < height <= 500000 or not remaining:
                    continue
                key = (name, height)
                if key not in cache:
                    if len(files[name]) > work:
                        continue
                    work -= len(files[name])
                    cache[key] = _tower_parts(files[name], height)
                if cache[key]:
                    parts, mounts, colocated = cache[key]
                    count = sum(len(p) for p in parts.values()) // 6
                    if count <= remaining:
                        detail["parts"] = parts
                        templates[obj] = mounts, colocated
                        remaining -= count
            except (KeyError, ValueError, OverflowError):
                # A missing or unsupported template never substitutes a different height.
                continue
        else:
            if meta.get("GROUPTYPE") != "WIRE":
                continue
            if meta.get("WIRETYPE") == "GROUNDWIRE":
                detail["type"] = "ground"
            elif meta.get("WIRETYPE") == "CONDUCTOR":
                detail["type"] = "jumper" if meta.get("ISJUMPER") == "1" else "conductor"
            coefficient = fields[obj].get("KVALUE", "")
            if re.fullmatch(r"[0-9]{1,6}(?:\.[0-9]{1,18})?", coefficient):
                detail["k_value"] = coefficient
            ends, refs = [], []
            for i, field in enumerate(("BACKSTRING", "FRONTSTRING")):
                point = _blha(fields[obj].get(f"POINT{i}.BLHA"))
                ref = _reference("cbm", meta.get(field), ".cbm")
                hits = anchors.get(point, set())
                if len(hits) != 1 or hits != strings.get(ref):
                    break
                ends.append(_object_id(next(iter(hits))))
                refs.append(ref)
            if len(ends) == 2:
                detail["ends"] = ends
                attachments = _attachments(fields[obj], refs, slots, templates)
                if attachments:
                    detail["attachments"] = attachments
                    for ref, end in zip(refs, attachments):
                        if ref in instances:
                            key, pose = instances[ref]
                            requests.setdefault(key, []).append((end, pose))
    offsets = _local_offsets(locations)
    if len(offsets) >= 2:
        for obj, offset in offsets.items():
            details[_object_id(obj)]["offset_dm"] = offset
            details[_object_id(obj)]["axis_mdeg"] = round(locations[obj][3] * 1000)
    return details

def _inventory(nodes, families, towers, wires):
    rows = []
    for kind, names, fields in (
        ("tower", towers, ("TOWERNUMBER", "NOMINALHEIGHT", "TOWERHEIGHT")),
        ("wire", wires, ("PHASE", "BUNDLENUMBER", "长度")),
    ):
        for name in sorted(names):
            props = families.get(nodes[name][2], {})
            rows.append({"kind": kind, "id": _object_id(name),
                         "values": [props.get(field, "") for field in fields]})
    return rows


def _summary(nodes, families, inventory, resources):
    root = "cbm/project.cbm"
    _require(root in nodes)
    entity, refs, _ = nodes[root]
    _require(not entity and len(refs) == 1)
    field, first = next(iter(refs.items()))
    _require(field.startswith("SUBSYSTEM") and first in nodes)
    if nodes[first][0] != "F1SYSTEM":
        raise Unsupported
    seen, towers, pending = set(), set(), [root]
    wires = set()
    missing = edges = 0
    while pending:
        name = pending.pop()
        if name in seen:
            continue
        seen.add(name)
        entity, refs, _ = nodes[name]
        if entity == "WIRE":
            wires.add(name)
        for tag, child in refs.items():
            if child not in nodes:
                missing += 1
                continue
            edges += 1
            pending.append(child)
            # TOWER_DEVICE also describes accessories. Only explicit tower slots count.
            if entity == "F4SYSTEM" and tag.startswith("TOWER") and nodes[child][0] == "TOWER_DEVICE":
                towers.add(child)
    if inventory:
        requests = {}
        result = {"inventory": _inventory(nodes, families, towers, wires),
                  "details": _details(nodes, first, seen, families, resources, towers, wires, requests)}
        library = _string_library(resources, requests)
        if library:
            result["gim_strings"] = library
        return result
    return dict(node_count=len(seen), edge_count=edges, missing_child_count=missing,
                tower_count=len(towers), wire_count=len(wires))


def inspect(data, inventory=False):
    import libarchive
    payload = _archive(data)
    paths, nodes, families, resources = set(), {}, {}, {}
    expanded = files = references = 0
    with libarchive.memory_reader(payload, format_name="7zip", filter_name="none") as archive:
        for entry in archive:
            _budget(len(paths) < MAX_FILES)
            _require(not entry.issym and not entry.islnk and (entry.isdir or entry.isreg))
            name = entry.pathname
            _require(isinstance(name, str))
            key = _key(name.removesuffix("/") if entry.isdir else name)
            _require(key not in paths)
            paths.add(key)
            if entry.isdir:
                continue
            files += 1
            _budget(0 <= entry.size <= 4 << 20)
            _budget(expanded + entry.size <= min(MAX_EXPANDED, len(payload) * 100))
            cbm = key.startswith("cbm/") and key.endswith(".cbm")
            family = inventory and key.startswith("cbm/") and key.endswith(".fam")
            resource = inventory and ((key.startswith("dev/") and key.endswith(".dev")) or
                                      (key.startswith("phm/") and key.endswith(".phm")) or
                                      (key.startswith("mod/") and key.endswith((".mod", ".stl"))))
            if cbm or family:
                _budget(entry.size <= 65536)
            actual = 0
            content = bytearray()
            for chunk in entry.get_blocks():
                actual += len(chunk)
                _require(actual <= entry.size)
                content.extend(chunk if cbm or family or resource else chunk[:max(0, 7 - len(content))])
            _require(actual == entry.size)
            if content.startswith((MAGIC, b"GIMPKGT", b"PK\x03\x04")):
                raise Unsupported
            expanded += actual
            if resource or (inventory and cbm):
                resources[key] = content
            if family:
                families[key] = _family(content)
            if cbm:
                nodes[key] = _node(content)
                references += len(nodes[key][1])
                _budget(references <= 65536)
    facts = _summary(nodes, families, inventory, resources)
    if inventory:
        return facts
    return dict(envelope="GIMPKGT", project_kind="line", file_count=files,
                expanded_bytes=expanded, cbm_count=len(nodes), **facts)


def _worker():
    import resource
    resource.setrlimit(resource.RLIMIT_CPU, (5, 6))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    if sys.platform.startswith("linux"):
        resource.setrlimit(resource.RLIMIT_AS, (512 << 20, 512 << 20))
    from libarchive.exception import ArchiveError
    try:
        inventory = sys.argv[1:] == ["gim_inventory"]
        summary = inspect(sys.stdin.buffer.read(MAX_SOURCE + 1), inventory)
        if inventory:
            return {"outcome": "matched", **summary}
        return {"outcome": "matched", "summary": summary}
    except (InvalidPackage, UnicodeError, ArchiveError):
        return {"outcome": "not_matched"}
    except Unsupported:
        return {"outcome": "unsupported"}
    except (Limit, MemoryError):
        return {"outcome": "limit_exceeded"}


def invoke(name, payload, timeout):
    if (not isinstance(payload, dict) or set(payload) != {"content_type", "encoding", "data"}
            or payload["content_type"] != "application/octet-stream" or payload["encoding"] != "base64"
            or not isinstance(payload["data"], str) or not payload["data"]):
        raise ValueError("invalid binary payload")
    if not _SLOTS.acquire(blocking=False):
        raise BlockingIOError
    try:
        data = base64.b64decode(payload["data"], validate=True)
        if len(data) > MAX_SOURCE:
            return {"outcome": "limit_exceeded"}
        with tempfile.TemporaryDirectory() as work:
            result = subprocess.run(
                [sys.executable, "-I", "-B", str(Path(__file__).resolve()), name], input=data,
                cwd=work, env={"LC_ALL": "C.UTF-8"}, timeout=min(timeout or 10, 10),
                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True)
        response = json.loads(result.stdout)
        if name == "gim_probe":
            response.pop("summary", None)
        return response
    finally:
        _SLOTS.release()


if __name__ == "__main__":
    print(json.dumps(_worker()))
