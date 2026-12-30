"""Offline, single-host ADDP Go deployment. Run from the unpacked directory."""
import argparse
import asyncio
import copy
from datetime import datetime, timezone
import fcntl
import gzip
import hashlib
import http.client
import importlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
from urllib.parse import unquote, urlsplit

INFRA = ("postgres", "redis", "minio", "meilisearch", "falkordb")
CORE = ("security-backend", "security-worker", "meta-worker", "quality-worker",
        "transfer-bounded-worker", "transfer-continuous-worker")
COMPONENTS = {
    "ai": ("inference-backend", "copilot-backend", "agent-backend"),
    "raster": ("raster-mosaic-runtime",),
    "cdc": ("redpanda", "redpanda-init", "kafka-connect"),
}
PRESETS = {"basic": (), "standard": ("ai", "raster")}
INDEPENDENT = (*CORE, *COMPONENTS["ai"], *COMPONENTS["raster"])
# These modules expose a frontend shell without a same-named backend. Their
# static images still belong in the nginx bundle and must not be treated as
# missing backend services.
FRONTEND_ONLY_MODULES = {"knowledge", "onemap"}
# Knowledge is not part of the current standalone frontend bundle. OneMap is
# intentionally included as a frontend-only application shell.
IGNORED_SITE_MODULES = {"knowledge"}
LABEL = "com.addp.monolith.site"
STATE = Path("state")
STACK = STATE / "stack.json"
COMPOSE = ["docker", "compose", "--env-file", "/dev/null", "-f", str(STACK.absolute())]
GIB = 2 ** 30
CAPACITY_RESERVE = 2 * GIB
INPUTS = (
    ".env.example", "docker-compose.infra.yml", "docker-compose.yml",
    "monolith/deployment.py", "scripts/utils/disposable-compose.py",
    "scripts/prod/setup-env.sh", "scripts/prod/publish-module-declarations.py",
    "scripts/prod/prepare-module-databases.sh", "scripts/infra/platform-database.sh",
    "scripts/infra/init-redpanda.sh", "scripts/infra/cdc-jolokia-access.xml",
    "scripts/infra/init-postgresql.sql", "scripts/infra/infra-postgresql.conf",
    "scripts/infra/postgres-entrypoint.sh",
    "scripts/infra/redis-authentication.sh", "scripts/infra/init-minio.sh",
    "scripts/infra/platform-objectstore.sh", "scripts/infra/falkordb.yml",
    "scripts/infra/meilisearch-owner-keys.py", "scripts/infra/metrics.yml",
    "scripts/infra/runtime-logs.yml", "scripts/infra/traces.yml",
    "docs/guide/addp IAM三员初始化操作指南.md",
)


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def select_components(profile, requested):
    if profile in PRESETS:
        require(requested is None, "--components requires --profile custom")
        return PRESETS[profile]
    require(profile == "custom" and requested, "Select at least one custom component")
    require(len(requested) == len(set(requested)), "Duplicate component")
    require(not set(requested).difference(COMPONENTS), "Unknown component")
    return tuple(name for name in COMPONENTS if name in requested)


def image_groups(images):
    optional = {service for names in COMPONENTS.values() for service in names}
    return {"core": sorted(set(images) - optional), **COMPONENTS}


def check_archive(path, arch):
    # Read only image configs from the docker save archive, without importing layers.
    configs = {}
    with tarfile.open(path) as archive:
        entries = json.load(archive.extractfile("manifest.json"))
        require(entries, f"空镜像归档 {path}")
        for entry in entries:
            config = json.load(archive.extractfile(entry["Config"]))
            require(config["os"] == "linux" and config["architecture"] == arch,
                    f"镜像架构不匹配，{path} 需要 linux/{arch}")
            config_digest = "sha256:" + hashlib.sha256(
                archive.extractfile(entry["Config"]).read()
            ).hexdigest()
            configs[config_digest] = config.get("config", {})
    return configs


def check_runtime_entrypoints(images, configs):
    """Reject backend images whose runtime-log identity was lost while packaging."""
    graph = images.get("graph-backend")
    if graph is None:
        return
    # ``docker image inspect`` exposes an image ID, while ``docker save`` stores
    # the content-addressed config object under a different digest.  The two
    # values are not interchangeable.  Prefer an exact key when available and
    # otherwise identify the Graph entry by its required runtime contract.
    config = configs.get(graph)
    if config is None:
        candidates = [item for item in configs.values()
                      if item.get("Entrypoint") == [
                          "/app/runtime-log", "launch", "--module", "graph", "--role", "backend", "--"
                      ] and item.get("Cmd") == ["./server"]]
        require(len(candidates) == 1, "Graph 镜像未包含在离线归档中")
        config = candidates[0]
    require(config.get("Entrypoint") == [
        "/app/runtime-log", "launch", "--module", "graph", "--role", "backend", "--"
    ] and config.get("Cmd") == ["./server"],
            "Graph 镜像入口缺少模块身份或服务命令，请从 graph/backend/Dockerfile.prebuilt 重建")


def check_backend_entrypoint(name, ref):
    if not (name.endswith("-backend") or name == "gateway"):
        return
    config = json.loads(output("docker", "image", "inspect", ref, "--format", "{{json .Config}}"))
    expected_module = name.removesuffix("-backend")
    role = "ingress" if name == "gateway" else "backend"
    entrypoint = config.get("Entrypoint")
    expected = ["/app/runtime-log", "launch", "--module", expected_module,
                "--role", role, "--"]
    # Develop keeps its existing setpriv hardening before the server command.
    # Preserve that contract while validating the module identity and command.
    develop_hardening = ["/usr/bin/setpriv", "--reuid=10001", "--regid=10001",
                         "--clear-groups", "--no-new-privs", "--"]
    require((entrypoint == expected or
             (name == "develop-backend" and entrypoint == expected + develop_hardening))
            and (config.get("Cmd") == ["./server"] or
                 name in {"copilot-backend", "agent-backend"}),
            f"后端镜像入口不完整 {name}")


def checksums(path):
    return {name: checksum for checksum, name in
            (line.split("  ", 1) for line in path.read_text().splitlines())}


def load_images(groups, *, check_only=False):
    files = {"images-" + group + ".tar" for group in groups}
    sums = checksums(Path("SHA256SUMS"))
    require(files.union({"images.json"}).issubset(sums), "Missing component checksums")
    for filename, checksum in sums.items():
        if not filename.endswith(".tar") or filename in files:
            require(Path(filename).is_file(), f"Missing site file: {filename}")
            require(digest(Path(filename)) == checksum, f"Checksum mismatch: {filename}")
    images = json.loads(Path("images.json").read_text())
    archives = image_groups(images)
    selected = {name: images[name] for group in groups for name in archives[group]}
    arch = output("docker", "version", "--format", "{{.Server.Arch}}")
    archive_configs = {}
    for filename in sorted(files):
        archive_configs.update(check_archive(filename, arch))
    check_runtime_entrypoints(selected, archive_configs)
    if check_only:
        return images
    for filename in sorted(files):
        run("docker", "image", "load", "-i", filename, stdout=subprocess.DEVNULL)
    run("docker", "image", "inspect", *sorted(set(selected.values())), stdout=subprocess.DEVNULL)
    return images


def run(*args, **options):
    subprocess.run(args, check=True, **options)


def output(*args, **options):
    return subprocess.check_output(args, text=True, **options).strip()


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def bytes_in(paths):
    return sum(path.stat().st_size for path in paths if path.is_file())


def require_capacity(path, required, label):
    free = shutil.disk_usage(path).free
    require(free >= required,
            f"{label}可用空间不足，需要至少 {required / GIB:.1f} GiB，当前 {free / GIB:.1f} GiB")
    return free


def templates(envfile, env, paths=("docker-compose.infra.yml", "docker-compose.yml", "compose.json")):
    merged = {}
    for path in paths:
        doc = output("docker", "compose", "--env-file", envfile, "-f", path, "config", "--format", "json", env=env)
        merged.update(json.loads(doc)["services"])
    # Manager owns this runtime. It already has a release image but no platform
    # Compose service. The installer pins its image ID like every other service.
    merged["raster-mosaic-runtime"] = {
        "image": f"{env.get('REGISTRY', 'localhost:5001')}/addp-raster-mosaic-runtime:{env.get('IMAGE_TAG', 'latest')}",
        "environment": {"SYSTEM_URL": merged["manager-backend"]["environment"]["SYSTEM_URL"]},
        "healthcheck": {
            "test": ["CMD", "python", "-c",
                     "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8291/health', timeout=3)"],
            "interval": "10s", "timeout": "5s", "retries": 6,
        },
    }
    return merged


def members(service):
    names = service["networks"]["site"]["aliases"]
    require("system-backend" in names and "gateway" in names and len(names) == len(set(names))
            and not set(names).intersection((*INDEPENDENT, *COMPONENTS["cdc"])), "Invalid monolith module list")
    return names


def site_members(services):
    selected = (*INFRA, *INDEPENDENT, *COMPONENTS["cdc"], *members(services["monolith"]), "monolith")
    required = {
        name.removesuffix("-frontend") + "-backend"
        for name in services
        if name.endswith("-frontend")
        and name.removesuffix("-frontend") not in FRONTEND_ONLY_MODULES
    }
    required.update(name for name in services if name.endswith("-backend"))
    missing = required.difference(selected)
    require(not missing, f"Unpackaged site backends: {sorted(missing)}")
    return selected


def web_image(services, root, arch):
    # Copy only the published static output. Never start a source frontend or
    # include its build context, dev configuration or node_modules.
    web = root / "web"
    web.mkdir()
    shutil.copyfile("monolith/site.conf", web / "default.conf")
    for name in [
        "console",
        *sorted(
            k for k in services
            if k.endswith("-frontend") and k.removesuffix("-frontend") not in IGNORED_SITE_MODULES
        ),
    ]:
        module = name.removesuffix("-frontend")
        dest = web / "ui"
        if module == "portal":
            dest /= "portal"
        elif name != "console":
            dest /= "module-ui/" + module
        dest.mkdir(parents=True)
        ref = services[name]["image"]
        container = output("docker", "create", "--pull=never", "--network", "none",
                           "--platform", "linux/" + arch, ref)
        try:
            run("docker", "cp", container + ":/usr/share/nginx/html/.", dest)
        finally:
            run("docker", "rm", container, stdout=subprocess.DEVNULL)
        require((dest / "index.html").is_file() and (dest / "assets").is_dir(), f"Missing frontend: {name}")
    (web / "Dockerfile").write_text("""FROM localhost:5001/nginx:alpine
COPY default.conf /etc/nginx/conf.d/default.conf
COPY ui/ /srv/ui/
RUN chmod -R a+rX /srv/ui && nginx -t
""")
    run("docker", "build", "--network", "none", "--platform", "linux/" + arch,
        "--iidfile", root / "web.id", web)
    image = (root / "web.id").read_text().strip()
    entries = ["/srv/" + str(p.relative_to(web)) for p in (web / "ui").rglob("index.html")]
    run("docker", "run", "--rm", "--network", "none", "--user", "nginx", "--entrypoint", "sh",
        image, "-ec", 'for page do test -r "$page"; done', "_", *entries)
    return image


def build_settings(arch, *, business=False):
    require(arch in ("amd64", "arm64"), f"不支持的 Linux 架构 {arch}")
    registry = os.getenv("REGISTRY") or "localhost:5001"
    version = os.getenv("IMAGE_TAG") or output("git", "rev-parse", "--short", "HEAD")
    require(re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}", version), "Invalid IMAGE_TAG")
    if business:
        postgres = os.getenv("BUSINESS_POSTGRES_IMAGE") or (
            "postgis/postgis:15-3.4" if arch == "amd64" else "imresamu/postgis-arm64:15-3.4")
    else:
        postgres = os.getenv("POSTGRES_IMAGE") or (
            f"{registry}/addp-infra-postgres:{version}" if arch == "amd64" else "pampa0629/addp-postgres:15-arm64")
    return {"REGISTRY": registry, "IMAGE_TAG": version, "POSTGRES_IMAGE": postgres}


def check_postgres_capabilities(ref, arch, capabilities):
    """Fail closed before exporting a PostgreSQL image without its contract."""
    if not capabilities:
        return
    platform = "linux/" + arch
    checks = " && ".join(
        f"test -r /usr/share/postgresql/15/extension/{name}.control"
        for name in capabilities
    )
    try:
        run("docker", "run", "--rm", "--network", "none", "--platform", platform,
            "--entrypoint", "sh", ref, "-ec", checks)
    except subprocess.CalledProcessError:
        require(False, f"PostgreSQL 镜像缺少 {','.join(capabilities)} 扩展: {ref}")


def save_images(path, refs, arch, postgres_capabilities=()):
    # Export by immutable parent ID. A platform-filtered save of an OCI index
    # imports its child manifest, so the installed stack must pin that child ID.
    platform = "linux/" + arch
    parents = {}
    images = {}
    for name, ref in refs.items():
        if name == "postgres":
            check_postgres_capabilities(ref, arch, postgres_capabilities)
        check_backend_entrypoint(name, ref.split("@")[-1])
        try:
            parent = output("docker", "image", "inspect", "--format", "{{.Id}}", ref)
        except subprocess.CalledProcessError:
            # docker image load keeps the tag but drops registry manifest
            # digests. Resolve the loaded tag while retaining the source ref.
            require("@" in ref, f"镜像不存在: {ref}")
            parent = output("docker", "image", "inspect", "--format", "{{.Id}}", ref.split("@", 1)[0])
        if parent not in parents:
            image, actual = output("docker", "image", "inspect", "--platform", platform, "--format",
                                   "{{.Id}} {{.Os}}/{{.Architecture}}", parent).split()
            require(actual == platform, f"Unexpected platform for {name}: {actual}")
            parents[parent] = image
        images[name] = parents[parent]
    run("docker", "image", "save", "--platform", platform, "-o", path, *sorted(parents))
    check_archive(path, arch)
    return images


def package(env):
    arch = output("docker", "version", "--format", "{{.Server.Arch}}")
    build = build_settings(arch)
    dist = Path("dist")
    archive = dist / f"addp-monolith-site-linux-{arch}.tar"
    with tempfile.TemporaryDirectory(dir=dist) as tmp:
        root = Path(tmp)
        require(not (root / STATE).exists(), "发行包暂存目录不得包含 state")
        for item in INPUTS:
            (root / item).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(item, root / item)
            (root / item).chmod(0o644)
        shutil.copyfile(dist / f"release-linux-{arch}/addp-iam-bootstrap", root / "addp-iam-bootstrap")
        (root / "addp-iam-bootstrap").chmod(0o755)
        with tarfile.open(dist / f"addp-monolith-linux-{arch}.tgz") as bundle:
            (root / "compose.json").write_bytes(bundle.extractfile("compose.json").read())
        services = templates(".env.example", {**env, **build}, ("docker-compose.infra.yml", "docker-compose.yml"))
        services.update(json.loads((root / "compose.json").read_text())["services"])
        refs = {name: services[name]["image"] for name in site_members(services)}
        with tempfile.TemporaryDirectory(dir=dist) as staging:
            refs["nginx"] = web_image(services, Path(staging), arch)
        images = {}
        for group, names in image_groups(refs).items():
            images.update(save_images(root / f"images-{group}.tar", {key: refs[key] for key in names}, arch,
                                      ("postgis", "vector") if group == "core" else ()))
        (root / "images.json").write_text(json.dumps(images, indent=2))
        (root / "site-version.json").write_text(json.dumps({
            "version": build["IMAGE_TAG"], "platform": "linux/" + arch,
            "source_commit": output("git", "rev-parse", "HEAD"),
        }, indent=2))
        paths = sorted(p for p in root.rglob("*") if p.is_file())
        sums = root / "SHA256SUMS"
        sums.write_text("".join(f"{digest(p)}  {p.relative_to(root)}\n" for p in paths))
        # The site archive is a fresh installation input. Fail closed if a
        # runtime state directory or an incomplete checksum list ever enters
        # the staging tree.
        require(not (root / STATE).exists(), "禁止把 state 打入离线站点包")
        for line in sums.read_text().splitlines():
            checksum, relative = line.split("  ", 1)
            path = root / relative
            require(path.is_file() and digest(path) == checksum,
                    f"站点校验清单不完整或摘要不匹配: {relative}")
        with tarfile.open(root / "site.tar", "w") as tar:
            for path in [*paths, sums]:
                tar.add(path, arcname=str(path.relative_to(root)))
        (root / "site.tar").replace(archive)
    print(archive)


EXTENSIONS = {
    "geopython": ("geopython-workflow-engine",),
    "jupyter": ("jupyter-launcher", "jupyter-engine"),
    "business": ("postgres", "mysql", "minio"),
}
AUTHENTICATION = "scripts/infra/postgres-observation/authentication.py"
BUSINESS_INPUTS = (
    "business/docker-compose.yml",
    "business/postgres/init.sh", "business/postgres/postgresql.conf", "business/postgres/pg_hba.conf",
    AUTHENTICATION, "scripts/infra/postgres-observation/source.py",
    "scripts/utils/private-state.py",
)


def extension_inputs(name):
    return BUSINESS_INPUTS if name == "business" else ("docker-compose.runtimes.yml",)


def extension_template(name, root, env):
    filename = extension_inputs(name)[0]
    config = output("docker", "compose", "--env-file", "/dev/null", "-f", root / filename,
                    "config", "--format", "json", env=env)
    services = json.loads(config)["services"]
    return {key: services[key] for key in EXTENSIONS[name]}


def package_extension(name, env, target=None):
    target = Path(target) if target is not None else Path("dist/extensions") / name
    require(not target.exists(), f"Output already exists: {target}")
    target.parent.mkdir(parents=True, exist_ok=True)
    arch = output("docker", "version", "--format", "{{.Server.Arch}}")
    with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
        root = Path(tmp)
        inputs = extension_inputs(name)
        for item in inputs:
            (root / item).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(item, root / item)
            (root / item).chmod(0o644)
        build = build_settings(arch, business=name == "business")
        services = extension_template(name, root, {**env, **build})
        images = save_images(root / "images.tar", {k: svc["image"] for k, svc in services.items()}, arch,
                             ("postgis",) if name == "business" else ())
        (root / "images.json").write_text(json.dumps(images, indent=2))
        (root / "SHA256SUMS").write_text("".join(
            f"{digest(root / item)}  {item}\n" for item in (*inputs, "images.json", "images.tar")))
        root.rename(target)
    print(target)


def upgrade_sources(commit):
    sources = []
    for ref in os.getenv("UPGRADE_FROM", "").split():
        source = output("git", "rev-parse", "--verify", "--end-of-options", ref + "^{commit}")
        require(source != commit, "升级来源不得等于制包提交")
        run("git", "merge-base", "--is-ancestor", source, commit)
        sources.append(source)
    return sources


def package_release(env):
    """Assemble one self-contained standalone site release from prepared images."""
    arch = output("docker", "version", "--format", "{{.Server.Arch}}")
    site_archive = Path("dist") / f"addp-monolith-site-linux-{arch}.tar"
    require(site_archive.is_file(), "Run make package-monolith-site first")
    version = build_settings(arch)["IMAGE_TAG"]
    require(version.lower() != "latest", "正式发行包需要固定的 IMAGE_TAG，不能使用 latest")
    require(not output("git", "status", "--porcelain", "--untracked-files=normal"),
            "正式制包需要干净的工作树")
    identity = {"version": version, "platform": "linux/" + arch, "source_commit": output("git", "rev-parse", "HEAD")}
    sources = upgrade_sources(identity["source_commit"])
    name_base = f"addp-standalone-{version}-linux-{arch}"
    archive = Path("dist") / (name_base + ".tar.gz")
    sidecar = archive.with_name(archive.name + ".sha256")
    for path in (archive, sidecar):
        require(not path.exists(), f"Output already exists: {path}")
    with tempfile.TemporaryDirectory(dir="dist") as staging_name:
        staging = Path(staging_name) / name_base
        staging.mkdir()
        with tarfile.open(site_archive) as bundle:
            bundle.extractall(staging, filter="data")
        require(json.loads((staging / "site-version.json").read_text()) == identity,
                "站点与发行版本不一致，请重新执行 make package-monolith-site")
        for item in INPUTS:
            require((staging / item).is_file() and digest(staging / item) == digest(Path(item)),
                    f"Site input changed: {item}. Rebuild with make package-monolith-site")
        for name in EXTENSIONS:
            package_extension(name, env, staging / "extensions" / name)
        wrapper = staging / "addp"
        shutil.copyfile("monolith/addp", wrapper)
        wrapper.chmod(0o755)
        guide = Path("docs/guide/addp部署和开发步骤.md").read_text(encoding="utf-8")
        _, start, remainder = guide.partition("<!-- standalone-manual -->")
        manual, end, _ = remainder.partition("<!-- /standalone-manual -->")
        require(start and end and manual.strip(), "缺少单体安装运维手册")
        manual = manual.strip().replace("#### ", "## ").replace("](addp%20IAM", "](docs/guide/addp%20IAM")
        (staging / "README.md").write_text("# ADDP 单体离线发行包安装运维手册\n\n" + manual + "\n", encoding="utf-8")
        manifest = {
            "schema": "addp.monolith-release/v1",
            **identity,
            "upgrade_from": sources,
            "built_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
            "extensions": list(EXTENSIONS),
        }
        (staging / "RELEASE.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
        files = sorted(path for path in staging.rglob("*") if path.is_file())
        (staging / "RELEASE.SHA256SUMS").write_text("".join(
            f"{digest(path)}  {path.relative_to(staging)}\n" for path in files))
        temporary = staging.parent / archive.name
        with tarfile.open(temporary, "w:gz", compresslevel=1) as output_archive:
            output_archive.add(staging, arcname=staging.name)
        checksum = staging.parent / sidecar.name
        checksum.write_text(f"{digest(temporary)}  {archive.name}\n")
        temporary.replace(archive)
        checksum.replace(sidecar)
    print(archive)


def extension_stack(name, project, network, services, images):
    result = {"name": project, "networks": {"site": {"external": True, "name": network}},
              "volumes": {}, "services": {}}
    for key, svc in services.items():
        # Compose DNS names must never shadow platform postgres/minio.
        alias = "business-" + key if name == "business" else key
        svc.pop("build", None)
        svc.pop("ports", None)
        svc.update(image=images[key], container_name=project + "-" + key, restart="no", pull_policy="never")
        if name == "business" and key == "mysql":
            # The first initdb can outlast the source template's 30 s grace period.
            svc["healthcheck"]["start_period"] = "3m0s"
        if key == "jupyter-launcher":
            require(svc.get("network_mode") == "none", "Jupyter launcher requires network isolation")
        else:
            svc["networks"] = {"site": {}}
        for mount in svc.get("volumes", []):
            if key == "geopython-workflow-engine" and mount["target"] == "/app/logs":
                mount.clear()
                mount.update(type="volume", source="logs", target="/app/logs")
            if mount["type"] == "volume":
                result["volumes"][mount["source"]] = {}
            else:
                require(mount.get("read_only") and (key == "postgres" or (
                    key == "jupyter-launcher" and mount["source"] == mount["target"] == "/var/run/docker.sock")),
                    f"Unexpected mount in {key}")
        result["services"][alias] = svc
    return result


def check_extension(name, env):
    root = Path("extensions") / name
    require((root / "SHA256SUMS").is_file(), f"Missing extension package: {root}")
    sums = checksums(root / "SHA256SUMS")
    for item in (*extension_inputs(name), "images.json", "images.tar"):
        require((root / item).is_file() and digest(root / item) == sums.get(item),
                f"Invalid extension file: {item}")
    images = json.loads((root / "images.json").read_text())
    require(set(images) == set(EXTENSIONS[name]), "Wrong extension package")
    if name == "business":
        check_mounts(root / "business/postgres", ["init.sh", "postgresql.conf"])
    if name == "jupyter":
        require(env["DOCKER_HOST"] == "unix:///var/run/docker.sock" and
                int(output("docker", "version", "--format", "{{.Server.Version}}").split(".")[0]) >= 28,
                "Jupyter requires the dedicated local Docker Engine 28+ on /var/run/docker.sock")
    check_archive(root / "images.tar", output("docker", "version", "--format", "{{.Server.Arch}}"))
    return images


def install_extension(stack, name, path, env, images):
    root = Path("extensions") / name
    run("docker", "image", "load", "-i", root / "images.tar", stdout=subprocess.DEVNULL)
    run("docker", "image", "inspect", *sorted(set(images.values())), stdout=subprocess.DEVNULL)
    path.parent.mkdir(parents=True, exist_ok=True)
    if name == "business":
        credentials = path.parent / "credentials.env"
        if not credentials.exists():
            values = {"POSTGRES_USER": "business", "POSTGRES_DB": "business", "MYSQL_DATABASE": "business",
                      "MINIO_ROOT_USER": "business" + secrets.token_hex(8)}
            for key in ("POSTGRES_PASSWORD", "MYSQL_ROOT_PASSWORD", "MINIO_ROOT_PASSWORD"):
                values[key] = secrets.token_hex(32)
            credentials.write_text("".join(f"{k}={v}\n" for k, v in values.items()))
        env.update(line.split("=", 1) for line in credentials.read_text().splitlines())
        if "postgres" in images:
            env["ADDP_POSTGRES_AUTH_STATE_DIR"] = str((path.parent / "postgres-auth").absolute())
            env["ADDP_BUSINESS_POSTGRES_AUTH_DIR"] = output(
                sys.executable, root / AUTHENTICATION, "prepare-business", env=env)
    elif name == "geopython":
        key = "GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET"
        env[key] = stack["services"]["system-backend"]["environment"][key]
    else:
        # Notebook storage must resolve to the same logical area as Develop.
        develop = stack["services"]["develop-backend"]["environment"]
        for key in ("MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD", "ADDP_INFRA_OBJECTSTORE_PROVIDER",
                    "ADDP_INFRA_OBJECTSTORE_BINDINGS"):
            env[key] = develop[key]
    template = extension_template(name, root, env)
    services = {key: template[key] for key in images}
    config = extension_stack(name, stack["name"] + "-" + name, stack["name"] + "-site", services, images)
    path.write_text(json.dumps(config))


def wait_business_ready(stack, services, started):
    # An independently started Business does not require a running platform.
    if not any(row["name"] in ("monolith", "system-backend") and row["status"] == "running"
               for row in site_rows(stack)):
        print("Business 容器已启动，平台未运行，未核对引擎状态。")
        return
    # System checks active engines every 30 s. An online observation predating
    # the restart cannot establish that the current containers are reachable.
    flags = [f"{name}={int('business-' + name in services)}" for name in EXTENSIONS["business"]]
    command = [*COMPOSE, "exec", "-T", "postgres", "sh", "-ec",
               'export PGOPTIONS="-c default_transaction_read_only=on -c statement_timeout=3000"; '
               'exec psql -XAtq -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" '
               '-v "$1" -v "$2" -v "$3" -v "$4"', "_", *flags, "started=" + started.isoformat()]
    sql = """
-- System owns connection observations. Return only a readiness bit to the
-- offline site administrator, never tenant, engine or credential details.
SELECT NOT EXISTS (
    SELECT 1 FROM system.engines
     WHERE lifecycle_state = 'active'
       AND ((:'postgres'::boolean AND engine_type = 'postgresql'
             AND identity_key @> '{"host":"business-postgres","port":"5432"}')
         OR (:'mysql'::boolean AND engine_type = 'mysql'
             AND identity_key @> '{"host":"business-mysql","port":"3306"}')
         OR (:'minio'::boolean AND engine_type = 'minio'
             AND identity_key->>'endpoint' IN ('business-minio:9000', 'http://business-minio:9000')))
       AND (connection_status IS DISTINCT FROM 'online'
            OR last_check_at IS NULL OR last_check_at < :'started'::timestamptz)
);
"""
    deadline = time.monotonic() + 75
    print("正在等待 System 确认已启用的 Business 引擎在线…", flush=True)
    while True:
        try:
            ready = output(*command, input=sql, timeout=6, stderr=subprocess.DEVNULL)
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            raise SystemExit("Business 容器已启动，无法读取 System 引擎状态，请检查平台服务。") from None
        if ready == "t":
            return
        require(ready == "f", "无法确认 Business 引擎状态")
        require(time.monotonic() < deadline,
                "Business 容器已启动，仍有启用的引擎未确认在线，请在 System 检查连接。")
        time.sleep(2)


def extension(stack, args, env, images=None):
    name = args.name
    path = STATE / "extensions" / name / "stack.json"
    compose = [*COMPOSE[:-1], str(path.absolute())]
    if args.action == "install":
        require(not path.exists(), "Already installed. Use start.")
        if images is None:
            images = check_extension(name, env)
        install_extension(stack, name, path, env.copy(), images)
    require(path.is_file(), f"Not installed: {name}")
    if args.action == "stop":
        if name == "jupyter":
            require(not output("docker", "ps", "-q", "--filter", "label=addp.jupyter.launcher=" + stack["name"] + "-jupyter"),
                    "Close active Notebook sessions before stopping Jupyter")
        run(*compose, "stop", "-t", "45")
    elif args.action == "status":
        run(*compose, "ps", "-a")
    else:
        start = [*compose, "up", "-d", "--no-recreate", "--wait", "--wait-timeout", "240"]
        if name == "business":
            services = json.loads(path.read_text())["services"]
            started = datetime.now(timezone.utc)
            if "business-mysql" in services:
                # Do not run two database initializations concurrently on the site.
                run(*start, "business-mysql")
        run(*start)
        if name == "business":
            print("Business credentials:", path.parent / "credentials.env")
            wait_business_ready(stack, services, started)


DEFAULT_CONNECT_HEAP = "-Xms512m -Xmx512m"


def adapt_connect_heap(env):
    # Only the site default needs more room for Debezium plugin discovery.
    if env.get("HEAP_OPTS") != DEFAULT_CONNECT_HEAP:
        return False
    env["HEAP_OPTS"] = "-Xms512m -Xmx1024m"
    return True


def render(services, images, project, port, components):
    isolate = importlib.import_module("scripts.utils.disposable-compose").isolate_compose
    aliases = members(services["monolith"])
    extras = [name for group in components for name in COMPONENTS[group]]
    selected = [*INFRA, *CORE, *aliases, "monolith", "nginx", *extras]
    stack = isolate({"services": services}, selected, project, images, label=LABEL)
    stack["x-addp-components"] = list(components)
    stack["networks"]["isolated"]["name"] = project + "-site"
    app = stack["services"]
    app["postgres"]["command"] += ["-c", "cluster_name=" + project]
    if "ai" not in components:
        # Mask the two static entry points in the shared, immutable Web image.
        app["nginx"]["tmpfs"] = [f"/srv/ui/module-ui/{name}:ro" for name in ("agent", "inference")]
    if "cdc" in components:
        app["redpanda"]["networks"]["isolated"]["aliases"].append("platform-broker")
        connect = app["kafka-connect"]
        connect.pop("extra_hosts", None)
        adapt_connect_heap(connect["environment"])
    for name in ("postgres", "redis", "redpanda-init", "kafka-connect"):
        if name not in app:
            continue
        for index, mount in enumerate(services[name]["volumes"]):
            if mount["type"] != "bind":
                continue
            path = Path(mount["source"])
            require(mount["read_only"] and path.resolve().is_relative_to(Path("scripts/infra").resolve())
                    and path.is_file(), "Unexpected configuration mount")
            del stack["volumes"][app[name]["volumes"][index]["source"]]
            app[name]["volumes"][index] = mount
    if "cdc" in components:
        for path in CONNECT_PATHS:
            key = "kafka-connect-" + path.split("/")[-1]
            stack["volumes"][key] = {"name": project + "-" + key, "labels": {LABEL: project}}
            app["kafka-connect"]["volumes"].append({"type": "volume", "source": key, "target": path})
    app["monolith"]["networks"]["isolated"]["aliases"] = aliases
    for name in ("monolith", "manager-backend"):
        app[name]["environment"]["RASTER_MOSAIC_RUNTIME_URL"] = "http://raster-mosaic-runtime:8291"
    for name, target, published in (("nginx", 80, port), ("meilisearch", 7700, 0)):
        app[name]["networks"]["ingress"] = {}
        app[name]["ports"] = [{"target": target, "host_ip": "127.0.0.1", "published": str(published)}]
    for name in ("system-backend", "gateway"):
        app[name].pop("ports")
        app[name]["networks"].pop("ingress")
    if app["postgres"]["environment"]["POSTGRES_DB"] != "addp_test":
        app["postgres"].pop("ports")
        app["postgres"]["networks"].pop("ingress")
    for service in app.values():
        service["pull_policy"] = "never"
    return stack


def migrate(env, compose, phases):
    credentials = dict(line.split("=", 1) for line in (STATE / "deploy.env").read_text().splitlines())
    for phase in phases:
        run("bash", "scripts/prod/prepare-module-databases.sh", phase, *compose[2:], env={**env, **credentials})


def prepare_database(env, services, compose, *, initial):
    # Obtain the schema names from the same registry as the release installers.
    schemas = output("bash", "-ec", """
source scripts/infra/platform-database.sh
schema_name() { if [[ $1 == system ]]; then echo "$4"; else echo "$1"; fi; }
if [[ "$2" == initial ]]; then addp_prepare_module_database system schema_name; fi
addp_prepare_selected_databases schema_name "$1"
""", "_", "\n".join(services), "initial" if initial else "add").splitlines()
    deploy = STATE / "deploy.env"
    if initial:
        password = secrets.token_hex(32)
        deploy.write_text("ADDP_DATABASE_DEPLOY_USER=platform_deploy\nADDP_DATABASE_DEPLOY_PASSWORD=" + password + "\n")
        sql = Path("scripts/infra/init-postgresql.sql").read_text() + f"""
BEGIN;
CREATE ROLE platform_deploy LOGIN PASSWORD '{password}';
CREATE ROLE platform_runtime LOGIN PASSWORD '{env["ADDP_DATABASE_RUNTIME_PASSWORD"]}';
GRANT CREATE ON DATABASE :"db" TO platform_deploy;
"""
    else:
        sql = "BEGIN;\n"
    for name in schemas:
        require(re.fullmatch("[a-z]+", name), "Invalid module schema")
        sql += f"""
CREATE SCHEMA IF NOT EXISTS "{name}" AUTHORIZATION platform_deploy;
ALTER SCHEMA "{name}" OWNER TO platform_deploy;
GRANT USAGE ON SCHEMA "{name}" TO platform_runtime;
ALTER DEFAULT PRIVILEGES FOR ROLE platform_deploy IN SCHEMA "{name}"
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO platform_runtime;
ALTER DEFAULT PRIVILEGES FOR ROLE platform_deploy IN SCHEMA "{name}"
    GRANT USAGE, SELECT ON SEQUENCES TO platform_runtime;
"""
    run(*compose, "exec", "-T", "postgres", "sh", "-ec",
        'exec psql -Xq -v ON_ERROR_STOP=1 -v db="$POSTGRES_DB" -U "$POSTGRES_USER" -d "$POSTGRES_DB"',
        input=(sql + "COMMIT;\n").encode())
    migrate(env, compose, ("system", "selected") if initial else ("selected",))


def up(*services):
    # The web container may need to drop its AI masks after a stopped-site addition.
    flags = [] if "nginx" in services else ["--no-recreate"]
    run(*COMPOSE, "up", "-d", *flags, "--wait", "--wait-timeout", "120", *services)


def ask(prompt, *, keep_case=False):
    try:
        answer = input(prompt).strip()
        if not keep_case:
            answer = answer.lower()
    except (EOFError, KeyboardInterrupt):
        answer = "q"
    if answer == "q":
        print("已取消。")
        raise SystemExit(0)
    return answer


def choose_items(prompt, choices, default=()):
    while True:
        selected = ask(prompt).split()
        if not selected:
            return default
        if len(selected) == len(set(selected)) and set(selected).issubset(choices):
            return tuple(key for key in choices if key in selected)
        print("请输入列表中的名称，用空格分隔，不要重复。")


def wizard(args):
    print("ADDP 单体安装 · 输入 q 退出\n"
          "1 基础（核心平台和基础设施）\n2 标准（基础 + AI 和栅格）\n3 自定义（基础 + 自选组件）")
    while True:
        choice = ask("安装方式 [1/2/3]：")
        if choice in ("1", "2", "3"):
            break
        print("请选择 1、2 或 3。")
    args.profile = ("basic", "standard", "custom")[int(choice) - 1]
    args.components = None
    while True:
        if args.profile == "custom":
            args.components = ask("组件 ai（智能服务）、raster（栅格）、cdc（实时同步设施），用空格分隔：").split()
        try:
            groups = select_components(args.profile, args.components)
            break
        except SystemExit as error:
            print(f"请选择至少一个有效组件且不要重复。{error}")
    args.extensions = choose_items(
        "独立扩展 geopython（Python 工作流）、jupyter（Notebook）、business（业务环境），回车跳过：", EXTENSIONS)
    if "business" in args.extensions:
        args.business = choose_items("业务存储 postgres（PostGIS）、mysql、minio，回车全选：",
                                     EXTENSIONS["business"], EXTENSIONS["business"])
    while True:
        choice = ask("平台管理员 1 标准三员 / 2 简单单管理员 [1/2]：")
        if choice in ("1", "2"):
            args.platform_admin_mode = "standard" if choice == "1" else "simple"
            break
        print("请选择 1 或 2。")
    while True:
        port = ask("回环 HTTP 端口 [18543]：") or "18543"
        if re.fullmatch("[0-9]{1,5}", port) and 1024 <= int(port) <= 65535:
            args.port = int(port)
            return groups
        print("请输入 1024 到 65535 之间的端口。")


def confirm_install(args, components):
    cpus, memory = output("docker", "info", "--format", "{{.NCPU}} {{.MemTotal}}").split()
    files = " ".join(f"images-{name}.tar" for name in ("core", *components))
    for name in args.extensions:
        files += f" extensions/{name}/images.tar"
    print(f"\n站点 {args.project} · {args.profile} · 管理员 {args.platform_admin_mode}\n"
          f"入口 http://127.0.0.1:{args.port} · 数据库 {args.database}\n"
          f"Docker 可用资源 {cpus} 核 / {int(memory) / 2**30:.1f} GiB · 仅限独占空引擎\n"
          f"站点目录 {Path.cwd()} · 所在磁盘可用 {shutil.disk_usage('.').free / 2**30:.1f} GiB\n"
          f"所需镜像归档 {files}")
    if "business" in args.extensions:
        print("将启动的业务存储", *args.business)
    if ask("确认安装？[y/N] ") != "y":
        print("已取消安装。")
        raise SystemExit(0)


def release_info(*, verify=False, extensions=()):
    sums = checksums(Path("RELEASE.SHA256SUMS"))
    selected = {"RELEASE.json", "SHA256SUMS", "addp", "site-version.json"}
    selected.update(f"extensions/{name}/SHA256SUMS" for name in extensions)
    require(selected <= sums.keys(), "发行包校验清单不完整")
    for name in sorted(sums if verify else selected):
        path = Path(name)
        require(path.is_file() and digest(path) == sums[name], f"发行包文件缺失或校验失败 {name}")
    manifest = json.loads(Path("RELEASE.json").read_text())
    identity = json.loads(Path("site-version.json").read_text())
    require(manifest["schema"] == "addp.monolith-release/v1" and
            identity == {key: manifest[key] for key in ("version", "platform", "source_commit")},
            "站点与发行版本不一致")
    return {**identity, "built_at": manifest["built_at"]}


def show_version(args, stack=None):
    info = release_info(verify=args.verify, extensions=EXTENSIONS if args.verify else ())
    info.update(mode="uninstalled", verified=args.verify)
    if stack is not None:
        require(stack.get("x-addp-package") == digest(Path("SHA256SUMS")), "站点与当前发行包不匹配")
        report = site_report(stack)
        info.update(mode=report["mode"], components=report["components"],
                    mismatches=[k for k, v in report["services"].items() if v.get("image_matches") is False])
    if args.json:
        print(json.dumps(info, ensure_ascii=False))
    else:
        print(f"ADDP {info['version']} · {info['platform']} · {info['mode']}\n"
              f"制包提交 {info['source_commit']} · {info['built_at']}")
        if args.verify:
            print("整包文件校验通过")
        if info.get("mismatches"):
            print("镜像与站点清单不符", *info["mismatches"])
    if info.get("mismatches"):
        raise SystemExit(1)


def check_mounts(root, files):
    for name in files:
        path = root / name
        require(path.is_file() and path.stat().st_mode & 0o444 == 0o444,
                f"容器需要读取 {path}，请用 tar -xzpf 保留发行包权限")


def check_environment(components, extensions):
    for tool in ("bash", "openssl"):
        require(shutil.which(tool), f"请安装 {tool}")
    require(os.access(".", os.W_OK | os.X_OK), "站点目录不可写")
    host = os.uname()
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(host.machine)
    platform = output("docker", "version", "--format", "{{.Server.Os}}/{{.Server.Arch}}")
    require(host.sysname == "Linux" and arch and platform == "linux/" + arch,
            f"需要同架构 Linux 主机和 Docker，当前 {host.sysname}/{host.machine} 和 {platform}")
    if any(Path(path).exists() for path in ("addp", "RELEASE.json", "RELEASE.SHA256SUMS")):
        info = release_info(extensions=extensions)
        require(info["platform"] == platform, f"发行包需要 {info['platform']}，当前 {platform}")
    compose = output("docker", "compose", "version", "--short")
    require(int(compose.lstrip("v").split(".")[0]) >= 2, "需要 Compose v2 或更高版本")
    tool = Path("addp-iam-bootstrap")
    require(tool.is_file() and os.access(tool, os.X_OK), f"{tool} 缺失或不可执行")
    with tool.open("rb") as stream:
        header = stream.read(20)
    require(header[:6] == b"\x7fELF\x02\x01" and int.from_bytes(header[18:], "little") ==
            {"amd64": 62, "arm64": 183}[arch], f"{tool} 需要 {platform} 二进制")
    mounts = ["infra-postgresql.conf", "redis-authentication.sh"]
    if "cdc" in components:
        mounts.extend(["init-redpanda.sh", "cdc-jolokia-access.xml"])
    check_mounts(Path("scripts/infra"), mounts)
    files = [Path(f"images-{name}.tar") for name in ("core", *components)]
    files.extend(Path("extensions") / name / "images.tar" for name in extensions)
    size = bytes_in(files)
    cpus, memory, root = output("docker", "info", "--format", "{{.NCPU}} {{.MemTotal}} {{.DockerRootDir}}").split(maxsplit=2)
    site_free = shutil.disk_usage(".").free
    docker_free = shutil.disk_usage(root).free
    same_disk = Path(root).stat().st_dev == Path.cwd().stat().st_dev
    docker_required = size + CAPACITY_RESERVE
    site_required = CAPACITY_RESERVE
    total_required = docker_required + site_required if same_disk else None
    require(site_free > 0 and docker_free > 0, "站点或 Docker 数据盘无可用空间")
    print(f"{platform} · Compose {compose} · {cpus} 核 / {int(memory) / 2**30:.1f} GiB · "
          f"站点可用 {site_free / GIB:.1f} GiB · Docker 数据盘可用 {docker_free / GIB:.1f} GiB · "
          f"所选归档 {size / GIB:.1f} GiB · 峰值至少 {docker_required / GIB:.1f} GiB" +
          (f"（同盘合计至少 {total_required / GIB:.1f} GiB）" if total_required else ""))
    require_capacity(".", total_required if total_required is not None else site_required, "站点")
    require_capacity(root, total_required if total_required is not None else docker_required, "Docker 数据盘")


def check_port(port):
    with socket.socket() as probe:
        try:
            # A just-stopped site may have requests in TIME_WAIT. Match
            # Docker's listener without accepting an active port owner.
            probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            probe.bind(("127.0.0.1", port))
            probe.listen(1)
        except OSError as error:
            raise SystemExit(f"无法绑定回环端口 {port}，请检查端口占用。{error}") from None


def install(args, env, daemon):
    interactive = args.command == "wizard"
    components = wizard(args) if interactive else select_components(args.profile, args.components)
    if interactive:
        confirm_install(args, components)
    require(re.fullmatch("[a-z][a-z0-9-]{1,62}", args.project) and 1024 <= args.port <= 65535, "Invalid project or port")
    require(not STATE.exists(), "Existing site state. Use monolith or microservices to start it.")
    require(not output("docker", "ps", "-aq") and not output("docker", "volume", "ls", "-q"),
            "Installation requires a dedicated empty Docker engine")
    check_port(args.port)
    extensions = {}
    for name in getattr(args, "extensions", ()):
        images = check_extension(name, env)
        if interactive and name == "business":
            images = {key: images[key] for key in args.business}
        extensions[name] = images
    check_environment(components, extensions)
    dry = args.command == "preflight"
    images = load_images(("core", *components), check_only=dry)
    if dry:
        print(f"安装预检通过 · 127.0.0.1:{args.port} · core", *components, *extensions)
        return
    STATE.mkdir(mode=0o700)
    template = Path(".env.example").read_text()
    (STATE / ".env.example").write_text(template.replace(
        "ADDP_PLATFORM_ADMIN_MODE=standard", "ADDP_PLATFORM_ADMIN_MODE=" + args.platform_admin_mode))
    run("bash", Path("scripts/prod/setup-env.sh").absolute(), cwd=STATE, env=env)
    origin = f"http://127.0.0.1:{args.port}"
    env.update(POSTGRES_DB=args.database, ADDP_DATABASE_RUNTIME_USER="platform_runtime",
               ADDP_DATABASE_RUNTIME_PASSWORD=secrets.token_hex(32), MINIO_ROOT_USER="addp" + secrets.token_hex(8),
               ADDP_PUBLIC_ORIGIN=origin, ALLOWED_ORIGINS=origin, ADDP_MONOLITH_NETWORK=args.project + "-site",
               ADDP_OBSERVABILITY_LOGS_ENABLED="false", ADDP_OBSERVABILITY_METRICS_ENABLED="false")
    services = templates(STATE / ".env", env)
    stack = render(services, images, args.project, args.port, components)
    STACK.write_text(json.dumps(stack))
    if interactive:
        print("正在启动基础设施…", flush=True)
    up(*INFRA)
    run("bash", "scripts/infra/init-minio.sh", "--compose-file", STACK.absolute(),
        env={**env, **services["minio"]["environment"], "ADDP_INFRA_RESOLVED": "1"}, stdout=subprocess.DEVNULL)
    endpoint = output(*COMPOSE, "port", "meilisearch", "7700")
    require(endpoint.startswith("127.0.0.1:"), "Unexpected search endpoint")
    run(sys.executable, "scripts/infra/meilisearch-owner-keys.py", "--output", STATE / "search.env",
        env={**env, "MEILISEARCH_URL_LOCAL": "http://" + endpoint,
             "MEILISEARCH_MASTER_KEY": services["meilisearch"]["environment"]["MEILI_MASTER_KEY"]})
    for line in (STATE / "search.env").read_text().splitlines():
        key, value = line.removeprefix("export ").split("=", 1)
        env[key] = value
    stack = render(templates(STATE / ".env", env), images, args.project, args.port, components)
    stack["x-addp-package"] = digest(Path("SHA256SUMS"))
    STACK.write_text(json.dumps(stack))
    for name in ("system-backend", "monolith"):
        require(stack["services"][name]["environment"]["ADDP_PLATFORM_ADMIN_MODE"] == args.platform_admin_mode,
                f"Incorrect platform administrator mode for {name}")
    if "cdc" in components:
        initialize_cdc(COMPOSE)
    if interactive:
        print("正在准备数据库并发布模块声明…", flush=True)
    prepare_database(env, stack["services"], COMPOSE, initial=True)
    publish_modules(env, COMPOSE)
    (STATE / "engine").write_text(daemon)
    return extensions


def publish_modules(env, compose):
    try:
        run(sys.executable, "scripts/prod/publish-module-declarations.py", "--bootstrap-compose",
            "--credential-dir", STATE / "publishers", "--compose-file", compose[-1], env=env)
    finally:
        run(*compose, "stop", "-t", "45", "system-backend")


def check_owner(stack):
    owner = output("docker", "network", "inspect", stack["name"] + "-site",
                   "--format", '{{index .Labels "' + LABEL + '"}}')
    require(owner == stack["name"], "Wrong site network")


def check_upgrade_identity(source, target):
    require(source["schema"] == target["schema"] == "addp.monolith-release/v1"
            and source["platform"] == target["platform"], "发行包架构或格式不符")
    require(source["source_commit"] != target["source_commit"] and
            source["source_commit"] in target.get("upgrade_from", []), "目标发行包未声明支持该来源提交")
    require(source.get("version") != target["version"], "不能以相同版本号升级")


CONNECT_PATHS = ("/kafka/config", "/kafka/data", "/kafka/logs")


def connect_mounts(stack):
    """Resolve only the three image volumes of this site's stopped Connect."""
    project = stack["name"]
    service = stack.get("services", {}).get("kafka-connect")
    if "cdc" not in stack.get("x-addp-components", ()):
        require(service is None, "CDC 组件与服务不一致")
        return {}
    require(service and service["container_name"] == project + "-kafka-connect", "缺少本站 Kafka Connect")
    container = service["container_name"]
    info = json.loads(output("docker", "inspect", "--type", "container", "--format",
                             '{"id":{{json .Id}},"name":{{json .Name}},"status":{{json .State.Status}},'
                             '"labels":{{json .Config.Labels}},"image":{{json .Image}},'
                             '"mounts":{{json .Mounts}}}', container))
    labels = info["labels"]
    require(info["name"] == "/" + container and info["status"] in ("exited", "created")
            and info["image"] == service["image"] and labels.get(LABEL) == project
            and labels.get("com.docker.compose.project") == project
            and labels.get("com.docker.compose.service") == "kafka-connect", "Kafka Connect 容器归属或状态不符")
    mounts = [m for m in info["mounts"] if m["Type"] == "volume"]
    actual = {m["Destination"]: m["Name"] for m in mounts if m["RW"] and m["Driver"] == "local"}
    require(len(mounts) == len(CONNECT_PATHS) and set(actual) == set(CONNECT_PATHS)
            and len(set(actual.values())) == len(CONNECT_PATHS), "Kafka Connect 卷挂载不符")
    declared = [m for m in service["volumes"] if m["type"] == "volume"]
    if declared:
        expected = {path: "kafka-connect-" + path.split("/")[-1] for path in CONNECT_PATHS}
        require(len(declared) == len(expected) and {m["target"]: m["source"] for m in declared} == expected
                and all(stack["volumes"][key]["name"] == actual[path] for path, key in expected.items()),
                "Kafka Connect 具名卷不匹配")
    else:
        # Pre-existing installations have image-created anonymous volumes.
        require(all(re.fullmatch("[0-9a-f]{64}", name) for name in actual.values()), "Kafka Connect 匿名卷名称不符")
        volumes = json.loads(output("docker", "volume", "inspect", *actual.values()))
        require({v["Name"] for v in volumes} == set(actual.values()) and all(
            v["Driver"] == "local" and not v["Options"] and v["Labels"] == {"com.docker.volume.anonymous": ""}
            for v in volumes), "Kafka Connect 匿名卷归属不符")
    for name in actual.values():
        require(output("docker", "ps", "-aq", "--no-trunc", "--filter", "volume=" + name) == info["id"],
                "Kafka Connect 卷未由原容器独占")
    return {"container": info["id"], "mounts": actual, "anonymous": not declared}


def stopped_volumes(stack):
    # The installer already requires an exclusive local engine. Reject any
    # writer, including independent extensions and active Notebook sessions.
    require(not output("docker", "ps", "-q"), "请先停止站点、独立扩展和所有在途任务")
    names = check_volumes(stack)
    connect = connect_mounts(stack)
    if connect.get("anonymous"):
        names.extend(connect["mounts"][path] for path in CONNECT_PATHS)
    return names


def check_volumes(stack):
    names = sorted(v["name"] for v in stack["volumes"].values())
    project = stack["name"]
    require(names and names == sorted(project + "-" + k for k in stack["volumes"]), "站点卷名称异常")
    volumes = json.loads(output("docker", "volume", "inspect", *names))
    require(len(volumes) == len(names) and all(
        v["Driver"] == "local" and not v["Options"] and v["Labels"].get(LABEL) == project
        and v["Labels"].get("com.docker.compose.project") == project for v in volumes),
        "缺少本站独占的本地卷或卷归属不符")
    return names


def check_upgrade_space(root, names, groups):
    # Docker reports rounded decimal units. Include tar headers / block rounding.
    stats = json.loads(output("docker", "system", "df", "-v", "--format", "{{json .Volumes}}"))
    sizes = {v["Name"]: v["Size"] for v in stats}
    required = sum(p.stat().st_size for p in (root / STATE).rglob("*"))
    for name in names:
        match = re.fullmatch(r"([0-9.]+)([kMGTPE]?)B", sizes.get(name, ""))
        require(match, f"无法确定卷大小 {name}")
        required += int(float(match[1]) * 1000 ** " kMGTPE".index(match[2]))
    archive = bytes_in([Path(f"images-{key}.tar") for key in groups])
    data = Path(output("docker", "info", "--format", "{{.DockerRootDir}}"))
    backup = required + (len(names) + 1) * 10240
    shared = data.stat().st_dev == root.stat().st_dev
    import_required = archive + CAPACITY_RESERVE
    site_required = backup + (import_required if shared else 0)
    docker_required = import_required
    require_capacity(root, site_required, "升级所在磁盘")
    require_capacity(data, docker_required, "Docker 数据盘")
    print(f"平台卷 {len(names)} 个 · 冷备峰值 {backup / 2**20:.1f} MiB · "
          f"镜像归档 {archive / GIB:.1f} GiB · 导入峰值 {import_required / GIB:.1f} GiB · "
          f"同盘 {'是' if shared else '否'}")


def check_service_selection(services, images, groups):
    selected = {name for key, names in image_groups(images).items() if key in groups for name in names}
    require(selected == services.keys() and set(INFRA) <= selected, "基础设施或组件清单不一致")


def check_upgrade_services(root, services, images, groups):
    check_service_selection(services, images, groups)
    # The normal first-install publisher would generate missing credentials.
    # An upgrade must retain the existing identities instead.
    for name in services:
        if name == "gateway" or name.endswith("-backend"):
            secret = root / STATE / "publishers" / name.removesuffix("-backend")
            require(secret.is_file() and secret.stat().st_size > 0, f"缺少模块发布凭据 {name}")


# Only this audited transition is supported. The old service stores five-minute
# continuation state on tmpfs. Search history belongs to the Manager database.
SEARCH_CACHE = "manager-search-redis"
SEARCH_SECRET = "MANAGER_SEARCH_REDIS_PASSWORD"
SEARCH_ENDPOINT = ("MANAGER_SEARCH_REDIS_HOST", "MANAGER_SEARCH_REDIS_PORT")
REDIS_AUTH = "scripts/infra/redis-authentication.sh"
REDIS_TEMPLATES = (".env.example", "docker-compose.infra.yml", "docker-compose.yml", REDIS_AUTH)
OLD_REDIS_TEMPLATES = (*REDIS_TEMPLATES, "scripts/infra/manager-search-redis.sh",
                       "scripts/infra/manager-search-redis.yml")


def template_fingerprint(directory, inputs, expected=None):
    # SHA-256 of the ordered binary digests. Never accept an unverified source.
    result = hashlib.sha256()
    for item in inputs:
        checksum = digest(directory / item)
        if expected is not None:
            require(expected.get(item) == checksum, f"原站点文件变化 {item}")
        result.update(bytes.fromhex(checksum))
    return result.hexdigest()


def check_redis_transition(root, old):
    require(template_fingerprint(root, OLD_REDIS_TEMPLATES, old) ==
            "5e38ef737a5a1e691fb3d817c713aaf518b93d61f4df49e85712e373d8f9ea23" and
            template_fingerprint(Path("."), REDIS_TEMPLATES) ==
            "887c0b4508e6f416cc0ccc3c13a91a35667908ad4211cb1af145621fc806aac4",
            "未核准的 Redis 部署模板变化")


def merge_search_cache(root, services, previous):
    legacy = services[SEARCH_CACHE]
    mounts = legacy["volumes"]
    require(legacy["image"] == previous[SEARCH_CACHE] and legacy["command"] == ["sh", "/addp/manager-search-redis.sh"]
            and "/data" in legacy["tmpfs"] and len(mounts) == 1 and mounts[0]["type"] == "bind"
            and mounts[0]["source"] == str(root / "scripts/infra/manager-search-redis.sh")
            and mounts[0]["read_only"], "旧 Manager Redis 不是标准临时缓存")
    password = legacy["environment"].get(SEARCH_SECRET)
    redis = services["redis"]
    require(redis["command"] == ["sh", "/addp/redis-authentication.sh", "infra"]
            and any(m["type"] == "volume" and m["target"] == "/data" for m in redis["volumes"])
            and any(m["type"] == "bind" and m["source"] == str(root / REDIS_AUTH)
                    and m["target"] == "/addp/redis-authentication.sh" and m["read_only"] for m in redis["volumes"]),
            "平台 Redis 挂载不符")
    platform = redis["environment"]
    require(password and password != platform["REDIS_PASSWORD"] and SEARCH_SECRET not in platform,
            "Manager 搜索必须保留独立凭据")
    for name in ("monolith", "manager-backend"):
        env = services[name]["environment"]
        require(env.get(SEARCH_SECRET) == password and env.get("REDIS_HOST") == "redis"
                and env.get("REDIS_PORT") == "6379" and env.get(SEARCH_ENDPOINT[0]) == SEARCH_CACHE
                and env.get(SEARCH_ENDPOINT[1]) == "6379", f"Manager 搜索连接配置不符 {name}")
    del services[SEARCH_CACHE]
    platform[SEARCH_SECRET] = password
    changed = {"redis", "monolith", "manager-backend"}
    for name in ("monolith", "manager-backend"):
        for key in SEARCH_ENDPOINT:
            del services[name]["environment"][key]
    # These consumers no longer use the platform cache in the new template.
    for name in ("agent-backend", "asset-backend", "model-backend", "monitor-backend",
                 "orchestrator-backend", "portal-backend", "quality-backend", "service-backend",
                 "standard-backend", "transfer-backend", "transfer-bounded-worker", "transfer-continuous-worker"):
        if name in services:
            for key in ("REDIS_HOST", "REDIS_PORT", "REDIS_PASSWORD", "REDIS_DB"):
                services[name]["environment"].pop(key, None)
            changed.add(name)
    print("Manager 搜索切换至平台 Redis，保留独立账号和原平台卷，旧续查需重新搜索")
    return changed


def search_cache_container(project):
    # Do not use --remove-orphans or remove volumes. Only the stopped service
    # in this site's Compose project is obsolete.
    ids = output("docker", "ps", "-aq", "--no-trunc", "--filter", f"label={LABEL}={project}",
                 "--filter", "label=com.docker.compose.project=" + project,
                 "--filter", "label=com.docker.compose.service=" + SEARCH_CACHE).split()
    require(len(ids) == 1, "未找到本站唯一的旧 Manager Redis 容器")
    actual = json.loads(output("docker", "inspect", "--type", "container", "--format",
                               '{"name":{{json .Name}},"running":{{.State.Running}},'
                               '"tmpfs":{{json .HostConfig.Tmpfs}},"mounts":{{json .Mounts}}}', ids[0]))
    require(actual["name"] == f"/{project}-{SEARCH_CACHE}" and not actual["running"]
            and "/data" in (actual["tmpfs"] or {}) and len(actual["mounts"]) == 1
            and actual["mounts"][0]["Type"] == "bind" and not actual["mounts"][0]["RW"]
            and actual["mounts"][0]["Destination"] == "/addp/manager-search-redis.sh",
            "旧 Manager Redis 容器或实际挂载异常")
    return ids[0]


def retire_search_cache(project):
    run("docker", "rm", search_cache_container(project), stdout=subprocess.DEVNULL)
    obsolete = {key.encode() for key in SEARCH_ENDPOINT}
    for item in (".env", ".env.example"):
        path = STATE / item
        lines = path.read_bytes().splitlines(keepends=True)
        path.write_bytes(b"".join(line for line in lines if line.partition(b"=")[0] not in obsolete))


RUNTIME_TEMPLATES = (".env.example", "docker-compose.yml")
OBSERVER_KEY = "LOG_OBSERVER_SERVICE_CLIENT_SECRET"
WORKFLOW_KEY = "AI_WORKFLOW_SERVICE_CLIENT_SECRET"


def runtime_transition(root, old):
    before = template_fingerprint(root, RUNTIME_TEMPLATES, old)
    after = template_fingerprint(Path("."), RUNTIME_TEMPLATES)
    if before == after:
        return None
    # 487b686d9 -> 15f4d8e5d adds optional external DB and StarRocks probe
    # settings. 209b3091c4 only clarifies the StarRocks CA comment.
    base = "5a03d775df3d389d6cc5f442d93b25206c543d9d709413f9b0ed071836a4cef4"
    optional = "0213b5fb7ef6e5916435193b88e91c85a647701cfd0c68c2872e5305bec5f504"
    clarified = "c41d7afc6cff78190e4258bef2dd77cc6719ca8dd2f7efb77451ada8783317ac"
    # 28ea9985a4 and 6103eb4ff0 change new-site worker defaults.
    # Upgrade keeps the installed lease and stop windows in the existing stack.
    workers = "f3b6a93335ed982a8f8cae02e13595b08610e978fc5f334f92371057c5d3664c"
    if (before, after) in {(base, optional), (base, clarified), (optional, clarified),
                           (base, workers), (optional, workers), (clarified, workers)}:
        return "optional_defaults"
    # 76b9bc601 -> 487b686d9 requires a private inference bucket and
    # changes the System credentials. Do not chain this migration.
    require(before == "b6241dcf5615d8472bf9a203f6685d4e2972f15054abc9337d390ce11bc37370" and
            after == base, "未核准的运行环境模板变化")
    return "inference"


def adapt_inference(services, contract):
    template = contract["services"]["monolith"]["environment"]
    require(template.pop(OBSERVER_KEY, None) == "${LOG_OBSERVER_SERVICE_CLIENT_SECRET}"
            and WORKFLOW_KEY not in template, "原单体服务契约不一致")
    template[WORKFLOW_KEY] = "${AI_WORKFLOW_SERVICE_CLIENT_SECRET:-}"
    for name in ("monolith", "system-backend"):
        settings = services[name]["environment"]
        require(OBSERVER_KEY in settings and WORKFLOW_KEY not in settings,
                f"原服务环境不一致 {name}")
        del settings[OBSERVER_KEY]
        settings[WORKFLOW_KEY] = ""
    env = services["monolith"]["environment"]
    require(env.get("ADDP_INFRA_OBJECTSTORE_PROVIDER") == "minio" and
            not env.get("ADDP_INFRA_OBJECTSTORE_BINDINGS"), "仅支持默认 MinIO 存储绑定升级")
    changed = {"monolith", "system-backend"}
    if "inference-backend" in services:
        inference = services["inference-backend"]["environment"]
        require("DEVELOP_URL" not in inference, "原 Inference 地址已自定义")
        inference["DEVELOP_URL"] = "http://develop-backend:8185"
        changed.add("inference-backend")
    print("升级将创建独占私有桶 inference，已存在时中止。独立 AI Workflow 保持禁用")
    return changed


def create_inference_bucket():
    # Never claim or change an existing bucket. The platform volume is already
    # backed up. A collision must stop the upgrade before database migration.
    run(*COMPOSE, "exec", "-T", "minio", "sh", "-ec", """
        export MC_CONFIG_DIR=$(mktemp -d)
        trap 'rm -rf "$MC_CONFIG_DIR"' EXIT
        mc alias set local http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
        if mc stat local/inference >/dev/null 2>&1; then echo "inference 桶已存在，拒绝接管" >&2; exit 1; fi
        mc mb local/inference
        mc anonymous set private local/inference
    """)


def upgrade_plan(root, stack, env):
    original = checksums(root / "RELEASE.SHA256SUMS")
    for item in ("RELEASE.json", "SHA256SUMS"):
        require(digest(root / item) == original[item], f"原站点发行清单不符 {item}")
    source = json.loads((root / "RELEASE.json").read_text())
    target = json.loads(Path("RELEASE.json").read_text())
    check_upgrade_identity(source, target)
    require(stack["x-addp-package"] == digest(root / "SHA256SUMS"), "原站点与安装清单不匹配")
    require(not (root / STATE / "upgrade-pending").exists(), "原站点有未完成的升级")
    require(not any(p.is_symlink() for p in (root / STATE).rglob("*")), "站点状态目录不能含符号链接")
    for name in (".env", "search.env", "deploy.env"):
        path = root / STATE / name
        require(path.is_file() and path.stat().st_size > 0, f"缺少站点配置 {name}")
    extensions = sorted(p.name for p in (root / STATE / "extensions").glob("*"))
    require(set(extensions) <= EXTENSIONS.keys(), "存在未知独立扩展")
    components = stack["x-addp-components"]
    groups = ("core", *select_components("custom" if components else "basic", components or None))
    check_environment(components, extensions)
    names = stopped_volumes(stack)
    check_upgrade_space(root, names, groups)
    # This path deliberately preserves the installed runtime configuration.
    # Do not silently ignore changes to service topology or mount contracts.
    old = checksums(root / "SHA256SUMS")
    merging = SEARCH_CACHE in stack["services"]
    if merging:
        check_redis_transition(root, old)
        search_cache_container(stack["name"])
    transition = None if merging else runtime_transition(root, old)
    provision = transition == "inference"
    for item in ("images.json", "compose.json", ".env.example", *(p for p in INPUTS if p.endswith(".yml"))):
        require(digest(root / item) == old[item], f"原站点文件变化 {item}")
        if (item not in ("images.json", "compose.json") and not (merging and item in REDIS_TEMPLATES)
                and not (transition and item in RUNTIME_TEMPLATES)):
            require(old[item] == digest(Path(item)), f"部署模板变化，需单独适配 {item}")
    def contract(path):
        model = json.loads(path.read_text())
        model["services"]["monolith"].pop("image")
        return model
    prior_contract = contract(root / "compose.json")
    changed = adapt_inference(stack["services"], prior_contract) if provision else set()
    if merging:
        for key in SEARCH_ENDPOINT:
            prior_contract["services"]["monolith"]["environment"].pop(key)
    require(prior_contract == contract(Path("compose.json")), "单体服务契约不一致")
    for ext in extensions:
        check_extension(ext, env)
        config = json.loads((root / STATE / "extensions" / ext / "stack.json").read_text())
        require(config["name"] == stack["name"] + "-" + ext, f"扩展归属不符 {ext}")
        for item in extension_inputs(ext):
            path = Path("extensions") / ext / item
            require(digest(root / path) == digest(path), f"扩展配置发生变化 {path}")
    port = int(stack["services"]["nginx"]["ports"][0]["published"])
    check_port(port)
    images = load_images(groups, check_only=True)
    previous = json.loads((root / "images.json").read_text())
    services = stack["services"]
    fixed = set(INFRA + COMPONENTS["cdc"])
    if merging:
        changed = merge_search_cache(root, services, previous)
    check_upgrade_services(root, services, images, groups)
    for name, service in services.items():
        prior = previous[name]
        require(service["image"] == prior, f"原站点镜像配置发生变化 {name}")
        for mount in service.get("volumes", []):
            if mount["type"] == "bind":
                path = Path(mount["source"])
                require(path.is_relative_to(root / "scripts/infra") and
                        ((merging and name == "redis" and path == root / REDIS_AUTH) or
                         digest(path) == digest(path.relative_to(root))), f"挂载配置不一致 {name}")
        if prior == images[name]:
            continue
        require(name != "kafka-connect", "Kafka Connect 镜像变化，需单独适配数据卷")
        if name in fixed:
            # Older Docker exports pinned the parent OCI index instead of the
            # platform manifest. Permit a new ID only for identical content.
            child = output("docker", "image", "inspect", "--platform", target["platform"],
                           "--format", "{{.Id}}", prior)
            require(child == images[name], f"基础设施升级须单独处理 {name}")
        changed.add(name)
        service["image"] = images[name]
    if "cdc" in components and adapt_connect_heap(services["kafka-connect"]["environment"]):
        check_connect_heap(services["kafka-connect"]["container_name"], DEFAULT_CONNECT_HEAP)
        print("升级将重建 Kafka Connect，保留原卷，最大堆从 512 MiB 调至 1 GiB")
        changed.add("kafka-connect")
    stack["x-addp-package"] = digest(Path("SHA256SUMS"))
    print(f"{stack['name']} · {source.get('version', source['source_commit'][:12])} → {target['version']} · "
          f"{target['platform']} · 端口 {port} · 组件 {' '.join(groups)} · 独立扩展 {' '.join(extensions) or '无'}")
    return groups, names, sorted(changed), provision


def backup_site(root, stack, names, backup):
    # Only stopped platform volumes are mounted, read-only, into an offline
    # helper using the already installed PostgreSQL image and GNU tar.
    with tarfile.open(backup / "state.tar", "w") as archive:
        archive.add(root / STATE, arcname="state")
    cmd = ["docker", "run", "--pull=never", "--rm", "--network", "none", "--read-only",
           "--user", "0", "--entrypoint", "tar"]
    for name in names:
        cmd.extend(["--mount", f"type=volume,src={name},dst=/snapshot/{name},readonly,volume-nocopy"])
    image = stack["services"]["postgres"]["image"]
    with (backup / "volumes.tar").open("xb") as stream:
        run(*cmd, image, "--numeric-owner", "-cf", "-", "-C", "/snapshot", ".", stdout=stream)
    with tarfile.open(backup / "volumes.tar") as archive:
        check_snapshot(archive, set(names))
    files = ["state.tar", "volumes.tar"]
    connect = connect_mounts(stack)
    if connect:
        (backup / "connect.json").write_text(json.dumps(connect, sort_keys=True))
        files.append("connect.json")
    (backup / "SHA256SUMS").write_text("".join(
        f"{digest(backup / item)}  {item}\n" for item in files))


def check_snapshot(archive, roots, *, state=False):
    # The platform archive contains e.g. FalkorDB's data symlink. Never
    # follow a link during extraction or allow an entry below a link.
    seen = {}
    for member in archive:
        path = Path(member.name)
        if path == Path(".") and member.isdir():
            continue
        require(not path.is_absolute() and ".." not in path.parts and path.parts
                and path.parts[0] in roots and path not in seen
                and (member.isdir() or member.isfile() or (not state and member.issym())),
                f"备份条目不合法 {member.name}")
        seen[path] = member.isdir()
    require(all(seen.get(Path(root)) for root in roots), "备份根目录不完整")
    require(all(seen.get(path.parent) for path in seen if len(path.parts) > 1), "备份目录层级不合法")


def restore_plan(backup, daemon):
    root = Path.cwd()
    marker = STATE / "upgrade-pending"
    require(marker.is_file() and not marker.is_symlink(), "仅允许恢复未完成的升级")
    pending = json.loads(marker.read_text())
    require(not backup.is_symlink() and backup.resolve(strict=True) == Path(pending["backup"])
            and backup.resolve().parent == root.parent and backup.name.startswith(root.name + ".backup-"),
            "备份不属于本次升级")
    backup = backup.resolve()
    old = backup / "release"
    require(not old.is_symlink() and not (old / STATE).exists() and not (old / STATE).is_symlink(),
            "旧版目录异常")
    sums = backup / "SHA256SUMS"
    require(digest(sums) == pending["checksum"], "备份清单与升级记录不符")
    expected = checksums(sums)
    for name in ("state.tar", "volumes.tar"):
        path = backup / name
        require(not path.is_symlink() and digest(path) == expected[name], f"备份校验失败 {name}")
    with tarfile.open(backup / "state.tar") as archive:
        check_snapshot(archive, {"state"}, state=True)
        require(archive.extractfile("state/engine").read().decode() == daemon, "备份引擎不匹配")
        original = json.load(archive.extractfile("state/stack.json"))
    current = json.loads(STACK.read_text())
    expected_services = set(original["services"])
    if SEARCH_CACHE in expected_services and SEARCH_CACHE not in current["services"]:
        check_redis_transition(old, checksums(old / "SHA256SUMS"))
        expected_services.remove(SEARCH_CACHE)
    require(all(current[k] == original[k] for k in ("name", "volumes", "x-addp-components"))
            and current["services"].keys() == expected_services, "站点或组件不匹配")
    check_owner(original)
    names = stopped_volumes(original)
    if "cdc" in original["x-addp-components"]:
        check_connect_backup(backup, original)
    with tarfile.open(backup / "volumes.tar") as archive:
        check_snapshot(archive, set(names))
    require(digest(old / "RELEASE.SHA256SUMS") == pending["release"], "旧版发行清单不匹配")
    release = checksums(old / "RELEASE.SHA256SUMS")
    source = json.loads((old / "RELEASE.json").read_text())
    target = json.loads(Path("RELEASE.json").read_text())
    check_upgrade_identity(source, target)
    require(digest(old / "SHA256SUMS") == original["x-addp-package"], "旧版与备份站点不匹配")
    groups = ("core", *original["x-addp-components"])
    required = {"addp", "RELEASE.json", "SHA256SUMS", "images.json", "monolith/deployment.py"}
    required.update(f"images-{key}.tar" for key in groups)
    require(required <= release.keys(), "旧版发行清单不完整")
    for item, checksum in release.items():
        path = old / item
        require(not Path(item).is_absolute() and ".." not in Path(item).parts, "发行路径异常")
        if item.endswith(".tar") and item not in required and not path.exists():
            continue
        require(path.is_file() and not path.is_symlink() and digest(path) == checksum, f"旧版文件校验失败 {item}")
    require(os.access(old / "addp", os.X_OK), "旧版入口不可执行")
    images = json.loads((old / "images.json").read_text())
    services = original["services"]
    check_service_selection(services, images, groups)
    require(all(s["image"] == images[k] for k, s in services.items()), "旧版镜像清单不匹配")
    output("docker", "image", "inspect", "--format", "{{.Id}}", *sorted({s["image"] for s in services.values()}))
    needed = bytes_in(old.rglob("*"))
    state_size = (backup / "state.tar").stat().st_size
    volume_size = (backup / "volumes.tar").stat().st_size
    data = Path(output("docker", "info", "--format", "{{.DockerRootDir}}"))
    require_capacity(root.parent, needed + state_size + CAPACITY_RESERVE, "恢复所在磁盘")
    require_capacity(data, volume_size + CAPACITY_RESERVE, "恢复 Docker 数据盘")
    print(f"{original['name']} · {target['version']} → {source.get('version', source['source_commit'][:12])} · "
          f"恢复 {len(names)} 个平台卷 · 组件 {' '.join(groups)} · "
          f"恢复峰值 {volume_size / GIB:.1f} GiB · 独立扩展卷保持原状")
    return original, names


def check_connect_heap(container, heap):
    actual = output("docker", "inspect", "--type", "container", "--format",
                    '{{range .Config.Env}}{{if eq (index (split . "=") 0) "HEAP_OPTS"}}{{println .}}{{end}}{{end}}',
                    container)
    require(actual == "HEAP_OPTS=" + heap, "Kafka Connect 实际堆参数与站点配置不匹配")


def connect_record(backup):
    path = backup / "connect.json"
    require(path.is_file() and not path.is_symlink()
            and digest(path) == checksums(backup / "SHA256SUMS").get("connect.json"),
            "Kafka Connect 备份缺失或校验失败")
    return json.loads(path.read_text())


def check_connect_backup(backup, stack):
    expected = connect_record(backup)
    marker = STATE / "upgrade-pending"
    if marker.is_file():
        pending = json.loads(marker.read_text())
        if "connect_container" in pending:
            expected["container"] = pending["connect_container"]
    require(connect_mounts(stack) == expected, "Kafka Connect 备份与原容器挂载不匹配")
    return expected["container"]


def replace_connect(backup, stack):
    # Docker cannot change a container's environment in place. Pin legacy
    # image volumes by name for this one create, without changing site topology.
    marker = STATE / "upgrade-pending"
    pending = json.loads(marker.read_text())
    expected = connect_record(backup)
    previous = check_connect_backup(backup, stack)
    service_heap = stack["services"]["kafka-connect"]["environment"]["HEAP_OPTS"]
    if "connect_container" not in pending:
        check_connect_heap(previous, DEFAULT_CONNECT_HEAP)
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        model = copy.deepcopy(stack)
        if expected["anonymous"]:
            service = model["services"]["kafka-connect"]
            for path, name in expected["mounts"].items():
                key = "existing-connect-" + path.split("/")[-1]
                model["volumes"][key] = {"name": name, "external": True}
                service["volumes"].append({"type": "volume", "target": path, "source": key,
                                           "volume": {"nocopy": True}})
        config = Path(tmp, "stack.json").absolute()
        config.write_text(json.dumps(model))
        run(*COMPOSE[:-1], str(config), "up", "--no-start", "--no-deps", "--force-recreate", "kafka-connect")
        current = connect_mounts(stack)
        require(current["container"] != previous and current == {**expected, "container": current["container"]},
                "Kafka Connect 重建后挂载不匹配")
        pending["connect_container"] = current["container"]
        update = Path(tmp, "pending")
        update.write_text(json.dumps(pending))
        update.replace(marker)
        check_connect_heap(current["container"], service_heap)


def restore_volumes(backup, stack, names):
    require(stopped_volumes(stack) == names, "恢复前站点卷发生变化")
    # Keep the verified stopped Connect container attached throughout extraction.
    ids = output("docker", "ps", "-aq", "--no-trunc", "--filter", f"label={LABEL}={stack['name']}",
                 "--filter", "label=com.docker.compose.project=" + stack["name"]).split()
    if "cdc" in stack.get("x-addp-components", ()):
        connect_id = check_connect_backup(backup, stack)
        require(connect_id in ids, "Kafka Connect 不属于本站点")
        ids.remove(connect_id)
    if ids:
        run("docker", "rm", *ids, stdout=subprocess.DEVNULL)
    cmd = ["docker", "run", "--pull=never", "--rm", "-i", "--network", "none", "--read-only",
           "--user", "0", "--entrypoint", "sh"]
    for name in names:
        cmd.extend(["--mount", f"type=volume,src={name},dst=/snapshot/{name},volume-nocopy"])
    cmd.extend([stack["services"]["postgres"]["image"], "-ec"])
    paths = ["./" + name for name in names]
    # Only the explicit volume roots are writable. Avoid extracting the
    # archive's '.' metadata onto the helper's read-only filesystem.
    with (backup / "volumes.tar").open("rb") as stream:
        run(*cmd, 'cd /snapshot; for d do find "$d" -xdev -mindepth 1 -delete; done; '
            'exec tar --numeric-owner -xpf - -- "$@"', "_", *paths, stdin=stream)
        stream.seek(0)
        run(*cmd, 'cd /snapshot; exec tar --numeric-owner -df - -- "$@"', "_", *paths, stdin=stream)


def restore_state(backup, staged):
    # The data filter discards directory modes. Keep original traversal
    # permissions for bind mounts without granting access to private parents.
    def state_filter(member, destination):
        safe = tarfile.data_filter(member, destination)
        return safe.replace(mode=member.mode & 0o755)

    with tarfile.open(backup / "state.tar") as archive:
        check_snapshot(archive, {"state"}, state=True)
        archive.extractall(staged, filter=state_filter)


def restore_site(backup, daemon, check_only):
    root = Path.cwd()
    stack, names = restore_plan(backup, daemon)
    if check_only:
        print("恢复预检通过，未修改站点")
        return
    backup = backup.resolve()
    with tempfile.TemporaryDirectory(dir=root.parent, prefix=".restore-") as temp:
        staged = Path(temp) / "site"
        shutil.copytree(backup / "release", staged, symlinks=True)
        restore_state(backup, staged)
        if "cdc" in stack.get("x-addp-components", ()) and "connect_container" in json.loads(
                (STATE / "upgrade-pending").read_text()):
            replace_connect(backup, stack)
        restore_volumes(backup, stack, names)
        failed = Path(tempfile.mkdtemp(dir=root.parent, prefix=root.name + ".failed-")) / "release"
        root.rename(failed)
        try:
            staged.rename(root)
        except OSError:
            failed.rename(root)
            raise
    print("恢复完成，站点保持停止。请重新进入原站点目录执行 ./addp start 和 ./addp diagnose")
    print("失败版本保留在", failed)


def upgrade_site(site, daemon, env, check_only):
    root = site.resolve(strict=True)
    target = Path.cwd()
    require(root != target and root.parent == target.parent and not site.is_symlink()
            and not STATE.exists() and not STATE.is_symlink() and not (root / STATE).is_symlink()
            and os.access(root.parent, os.W_OK | os.X_OK), "请将新版解包到原站点同级的独立空目录")
    with (root / "images.json").open() as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        require((root / STATE / "engine").read_text() == daemon, "原站点 Docker 引擎不匹配")
        stack = json.loads((root / STACK).read_text())
        check_owner(stack)
        merging = SEARCH_CACHE in stack.get("services", {})
        groups, names, changed, provision = upgrade_plan(root, stack, env)
        if check_only:
            print("升级预检通过，未修改站点")
            return
        load_images(groups)
        require(stopped_volumes(stack) == names, "站点卷发生变化")
        backup = Path(tempfile.mkdtemp(dir=root.parent, prefix=root.name + ".backup-"))
        print("升级备份目录", backup, flush=True)
        backup_site(root, json.loads((root / STACK).read_text()), names, backup)
        require(stopped_volumes(stack) == names, "站点卷发生变化")
        # Preserve the absolute site path, including Business bind mounts.
        old = backup / "release"
        root.rename(old)
        try:
            target.rename(root)
        except OSError:
            old.rename(root)
            raise
        try:
            (old / STATE).rename(STATE)
        except OSError:
            root.rename(target)
            old.rename(root)
            raise
        marker = STATE / "upgrade-pending"
        marker.write_text(json.dumps({"backup": str(backup), "checksum": digest(backup / "SHA256SUMS"),
                                      "release": digest(old / "RELEASE.SHA256SUMS")}))
        COMPOSE[-1] = str(root / STACK)
        try:
            pending = STATE / "stack.next"
            pending.write_text(json.dumps(stack))
            pending.replace(STACK)
            if merging:
                retire_search_cache(stack["name"])
            if "kafka-connect" in changed:
                replace_connect(backup, stack)
                changed.remove("kafka-connect")
            if changed:
                run(*COMPOSE, "up", "--no-start", "--no-deps", "--force-recreate", *changed)
            up(*INFRA)
            if provision:
                create_inference_bucket()
            migrate(env, COMPOSE, ("system", "selected"))
            publish_modules(env, COMPOSE)
            switch(stack, "monolith")
            diagnose(stack, False)
        except BaseException:
            print(f"升级未完成，请保留现场和备份 {backup}，禁止直接启动旧程序", file=sys.stderr)
            if "kafka-connect" in stack.get("services", {}):
                run(*COMPOSE, "stop", "-t", "45", "kafka-connect")
            run(*COMPOSE, "stop", "-t", "45")
            raise
        marker.unlink()
        print("升级完成，继续使用原站点目录", root)


def add_components(stack, requested, env):
    added = select_components("custom", requested)
    installed = stack["x-addp-components"]
    require(not set(added).intersection(installed), "Component already installed")
    require(stack["x-addp-package"] == digest(Path("SHA256SUMS")), "Use the original site package")
    require(not output(*COMPOSE, "ps", "-q", "--status", "running"), "Stop the site before adding components")
    images = load_images(added)
    services = stack["services"]
    runtime = services["system-backend"]["environment"]
    env.update({key: runtime[key] for key in ("POSTGRES_DB", "ADDP_DATABASE_RUNTIME_USER",
                                              "ADDP_DATABASE_RUNTIME_PASSWORD")})
    origin = services["monolith"]["environment"]["PUBLIC_API_URL"]
    env.update(ADDP_PUBLIC_ORIGIN=origin, ALLOWED_ORIGINS=origin,
               MINIO_ROOT_USER=services["minio"]["environment"]["MINIO_ROOT_USER"],
               ADDP_MONOLITH_NETWORK=stack["name"] + "-site",
               ADDP_OBSERVABILITY_LOGS_ENABLED="false", ADDP_OBSERVABILITY_METRICS_ENABLED="false")
    port = services["nginx"]["ports"][0]["published"]
    expansion = render(templates(STATE / ".env", env), images, stack["name"], port, added)
    names = [name for group in added for name in COMPONENTS[group]]
    for name in names:
        service = expansion["services"][name]
        services[name] = service
        for mount in service["volumes"]:
            if mount["type"] == "volume":
                key = mount["source"]
                stack["volumes"][key] = expansion["volumes"][key]

    # Expose only the new modules to the existing schema and declaration installers.
    # Keep the installed stack untouched until initialization and shutdown succeed.
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        pending = Path(tmp, "stack.json").absolute()
        compose = [*COMPOSE[:-1], str(pending)]
        subset = {name: services[name] for name in [*INFRA, "system-backend", *names]}
        pending.write_text(json.dumps({**stack, "services": subset}))
        try:
            if "cdc" in added:
                initialize_cdc(compose)
            if "ai" in added:
                run(*compose, "up", "-d", "--no-recreate", "--wait", "--wait-timeout", "120", *INFRA)
                prepare_database(env, subset, compose, initial=False)
                publish_modules(env, compose)
                services["nginx"].pop("tmpfs")
        finally:
            run(*compose, "stop", "-t", "45")
        stack["x-addp-components"] = [key for key in COMPONENTS if key in installed or key in added]
        pending.write_text(json.dumps(stack))
        pending.replace(STACK)
    print("Installed:", *added, "Site remains stopped.")


def initialize_cdc(compose):
    run(*compose, "up", "-d", "--wait", "--wait-timeout", "180", "redpanda")
    run(*compose, "run", "--rm", "-T", "--no-deps", "redpanda-init")
    run(*compose, "up", "-d", "--wait", "--wait-timeout", "150", "kafka-connect")


def check_mode(stack, target):
    require(stack["x-addp-package"] == digest(Path("SHA256SUMS")), "请使用本站点的原始包")
    sums = checksums(Path("SHA256SUMS"))
    manifest = Path("images.json")
    require(digest(manifest) == sums["images.json"], "镜像清单校验失败")
    images = json.loads(manifest.read_text())
    services = stack["services"]
    check_service_selection(services, images, ("core", *stack["x-addp-components"]))
    aliases = services["monolith"]["networks"]["isolated"]["aliases"]
    expected = set(services) - {*INFRA, *INDEPENDENT, *COMPONENTS["cdc"], "nginx", "monolith"}
    require(set(aliases) == expected and len(aliases) == len(expected), "单体与微服务清单不一致")
    for name, service in services.items():
        require(service["image"] == images[name], f"站点镜像配置不符 {name}")
        for mount in service.get("volumes", []):
            if mount["type"] == "bind":
                path = Path(mount["source"])
                require(path.is_relative_to(Path.cwd() / "scripts/infra") and path.is_file() and
                        digest(path) == sums.get(str(path.relative_to(Path.cwd()))), f"挂载文件缺失或不符 {name}")
    port = services["nginx"]["ports"][0]
    require(port["host_ip"] == "127.0.0.1" and port["target"] == 80, "本站点只允许回环入口")
    check_volumes(stack)
    run(*COMPOSE, "config", "--quiet")
    selected = set(services) - {"redpanda-init"} - (set(aliases) if target == "monolith" else {"monolith"})
    try:
        run("docker", "image", "inspect", *sorted({images[name] for name in selected}), stdout=subprocess.DEVNULL)
    except subprocess.CalledProcessError:
        raise SystemExit("目标镜像检查失败，未切换。请核对 Docker 和原发行包所选镜像。") from None
    rows = site_rows(stack)
    require(len({row["name"] for row in rows}) == len(rows), "发现重复服务，请核查站点容器")
    for row in rows:
        if row["name"] in selected:
            require(row["image"] == images[row["name"]], f"已有容器镜像不匹配 {row['name']}")
    report = diagnosis(stack, rows)
    current = report["mode"]
    print(f"站点 {stack['name']} · {current} → {target} · 回环端口 {report['port']}", flush=True)
    if current == "stopped":
        check_port(int(report["port"]))
    else:
        require(report["ok"], "当前站点未完全就绪，已阻止切换。请用 ./addp diagnose 排查，"
                              "必要时停稳任务后执行 ./addp stop，再启动原模式。")
    return current


def change_mode(stack, target, check_only, interactive):
    current = check_mode(stack, target)
    if check_only:
        print("预检通过，未修改站点。切换前请暂停提交并结束在途任务，入口会短暂不可用。")
        return
    if current == target:
        print("已处于目标模式，服务和入口正常，无需切换。")
        return
    if interactive:
        confirm(f"启动 {target}" if current == "stopped" else
                f"切换到 {target}，入口会短暂不可用，请先暂停提交并结束在途任务")
        check_owner(stack)
        require(check_mode(stack, target) == current, "确认期间站点模式变化，请重新检查")
    if current != "stopped":
        print("正在切换，请保持任务暂停，入口会短暂不可用。", flush=True)
    try:
        switch(stack, target)
        report = site_report(stack)
        require(report["mode"] == target and report["ok"], "目标模式、服务健康或回环入口检查失败")
    except (subprocess.CalledProcessError, OSError, ValueError, KeyError, SystemExit, KeyboardInterrupt) as error:
        recovery = target if current == "stopped" else current
        print(f"未确认 {target} 就绪。请保持任务暂停，执行 ./addp diagnose 并保留日志。"
              f"排除故障并确认任务已结束后，必要时执行 ./addp stop，再执行 ./addp {recovery}。"
              "不要删除卷、重新安装或使用升级恢复命令。", file=sys.stderr)
        if isinstance(error, KeyboardInterrupt):
            raise SystemExit(130) from None
        raise
    print(f"{target} 已就绪，回环入口 http://127.0.0.1:{report['port']}。请复核业务后恢复提交。")


def switch(stack, mode):
    services = stack["services"]
    aliases = services["monolith"]["networks"]["isolated"]["aliases"]
    independent = [name for name in INDEPENDENT if name in services]
    infra = [*INFRA]
    if "redpanda" in services:
        infra.append("redpanda")
        if mode != "stop":
            infra.append("kafka-connect")
    # Never stop shared dependencies when changing the API processes.
    if mode == "stop":
        run(*COMPOSE, "stop", "-t", "45", "nginx", *independent)
    if mode == "microservices":
        run(*COMPOSE, "stop", "-t", "45", "monolith")
        up(*infra)
        up("system-backend")
        up(*[name for name in aliases if name != "system-backend"])
    else:
        run(*COMPOSE, "stop", "-t", "45", *[name for name in aliases if name != "system-backend"])
        run(*COMPOSE, "stop", "-t", "45", "system-backend")
        if mode == "stop":
            run(*COMPOSE, "stop", "-t", "45", "monolith")
            # Connect needs the broker to flush offsets and leave its group.
            if "kafka-connect" in services:
                run(*COMPOSE, "stop", "-t", "45", "kafka-connect")
            run(*COMPOSE, "stop", "-t", "45", *infra)
            return
        up(*infra)
        up("monolith")
    up(*independent)
    up("nginx")
    print(mode, services["monolith"]["environment"]["PUBLIC_API_URL"])


def ready(port):
    # Do not follow redirects, use a proxy, or print a response body.
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    try:
        connection.request("GET", "/health/ready")
        response = connection.getresponse()
        if response.status != 200:
            return False
        body = json.loads(response.read(65536))
        return isinstance(body, dict) and body.get("status") == "ready"
    except (OSError, http.client.HTTPException, ValueError):
        return False
    finally:
        connection.close()


def diagnosis(stack, rows):
    services = stack["services"]
    actual = {row["name"]: row for row in rows}
    aliases = set(services["monolith"]["networks"]["isolated"]["aliases"])
    active = {name for name, row in actual.items() if row["status"] in ("running", "paused", "restarting")}
    mono = "monolith" in active
    split = bool(aliases & active)
    if mono and split:
        mode = "mixed"
    elif mono or split:
        mode = "monolith" if mono else "microservices"
    else:
        mode = "partial" if active else "stopped"
    expected = set(services) - {"redpanda-init"}
    if not split:
        expected -= aliases
    if split and not mono:
        expected.remove("monolith")
    details = {}
    for name in sorted(expected):
        row = actual.get(name)
        if not row:
            details[name] = {"ok": False, "status": "missing"}
            continue
        matches = row["image"] == services[name]["image"]
        ok = row["status"] == "running" and row["health"] in ("healthy", "none") and matches and not row["oom"]
        details[name] = {key: row[key] for key in ("status", "health", "restarts", "oom", "exit")}
        details[name].update(ok=ok, image_matches=matches)
    port = services["nginx"]["ports"][0]["published"]
    bindings = (actual.get("nginx", {}).get("ports") or {}).get("80/tcp")
    bound = bindings == [{"HostIp": "127.0.0.1", "HostPort": port}]
    reachable = bound and details["nginx"]["ok"] and ready(int(port))
    entry_ok = mode in ("monolith", "microservices") and reachable
    groups = image_groups(details)
    component_ok = {
        group: all(details.get(name, {}).get("ok", False) for name in groups[group] if name != "redpanda-init")
        for group in ("core", *stack["x-addp-components"])
    }
    component_ok["core"] = entry_ok and component_ok["core"]
    ok = entry_ok and all(r["ok"] for r in details.values())
    return {"site": stack["name"], "mode": mode, "components": ["core", *stack["x-addp-components"]],
            "component_ok": component_ok, "port": port, "bound": bound, "ready": reachable, "services": details, "ok": ok}


def site_rows(stack, *, history=False):
    ids = output("docker", "ps", "-aq", "--no-trunc", "--filter", f"label={LABEL}={stack['name']}").split()
    # Only request operational fields. Neither configuration nor probe logs belong in a report.
    template = ('{"name":{{json (index .Config.Labels "com.docker.compose.service")}},'
                '"image":{{json .Image}},"status":{{json .State.Status}},'
                '"health":{{if .State.Health}}{{json .State.Health.Status}}{{else}}"none"{{end}},'
                '"restarts":{{.RestartCount}},"oom":{{.State.OOMKilled}},"exit":{{.State.ExitCode}},'
                '"ports":{{json .NetworkSettings.Ports}}}')
    if history:
        # Project only probe times and exit codes. Never ask Docker for Output.
        template = ('{"id":{{json .ID}},"probes":[{{if .State.Health}}'
                    '{{range $i,$v := .State.Health.Log}}{{if $i}},{{end}}'
                    '{"end":{{json $v.End}},"exit":{{json $v.ExitCode}}}{{end}}{{end}}],'
                    + template[1:])
    rows = output("docker", "inspect", "--type", "container", "--format", template, *ids) if ids else ""
    return [json.loads(line) for line in rows.splitlines()]


def site_report(stack):
    return diagnosis(stack, site_rows(stack))


def resource_snapshot(containers):
    cpus, memory, root = output("docker", "info", "--format",
                                "{{.NCPU}} {{.MemTotal}} {{.DockerRootDir}}").split(maxsplit=2)
    result = {"cpus": int(cpus), "memory_bytes": int(memory), "usage": {}, "missing_usage": [],
              "site_free_bytes": shutil.disk_usage(".").free, "docker_free_bytes": shutil.disk_usage(root).free}
    if not containers:  # docker stats without IDs would include unrelated containers.
        return result
    try:
        stats = output("docker", "stats", "--no-stream", "--no-trunc", "--format",
                       "{{.ID}} {{.CPUPerc}} {{.MemPerc}}", *containers, timeout=15, stderr=subprocess.DEVNULL)
        for line in stats.splitlines():
            fields = line.split()
            if len(fields) != 3 or fields[0] not in containers:
                continue
            identifier, cpu, mem = fields
            if all(re.fullmatch(r"[0-9]+(?:[.][0-9]+)?%", v) for v in (cpu, mem)):
                result["usage"][containers[identifier]] = {"cpu_pct": float(cpu[:-1]), "memory_pct": float(mem[:-1])}
    except subprocess.SubprocessError:
        pass  # Report unavailable samples below, never substitute zero.
    result["missing_usage"] = sorted(set(containers.values()) - result["usage"].keys())
    return result


def diagnostic_bundle(stack):
    # Use the installed package as the vocabulary, never free-form labels or site configuration.
    require(stack.get("x-addp-package") == digest(Path("SHA256SUMS")), "站点与诊断清单不匹配")
    sums = checksums(Path("SHA256SUMS"))
    for name in ("images.json", "site-version.json"):
        require(digest(Path(name)) == sums[name], "诊断清单校验失败")
    version = json.loads(Path("site-version.json").read_text())
    require(version["platform"] in ("linux/arm64", "linux/amd64") and
            re.fullmatch(r"[a-f0-9]{40}", version["source_commit"]) and
            re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}", version["version"]), "发行版本信息异常")
    components = stack["x-addp-components"]
    require(set(components) <= COMPONENTS.keys(), "未知站点组件")
    check_service_selection(stack["services"], json.loads(Path("images.json").read_text()), ("core", *components))
    rows = site_rows(stack, history=True)
    report = diagnosis(stack, rows)
    require(len({row["name"] for row in rows}) == len(rows), "发现重复服务，请核查站点容器")
    services = report["services"]
    containers = {}
    for row in rows:
        name = row["name"]
        if name not in services:
            continue
        item = services[name]
        require(item["status"] in ("created", "running", "paused", "restarting", "removing", "exited", "dead")
                and item["health"] in ("starting", "healthy", "unhealthy", "none")
                and type(item["oom"]) is bool and type(item["exit"]) is int and type(item["restarts"]) is int,
                "容器诊断字段异常")
        item["probes"] = [{"end": datetime.fromisoformat(probe["end"]).isoformat(), "exit": int(probe["exit"])}
                          for probe in row["probes"]]
        if item["status"] == "running":
            containers[row["id"]] = name
    snapshot = {
        "captured_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "release": {key: version[key] for key in ("platform", "source_commit", "version")},
        "site": {key: report[key] for key in ("mode", "ok", "components", "component_ok", "bound", "ready", "services")},
        "upgrade_pending": (STATE / "upgrade-pending").exists(),
        "installed_extensions": [name for name in EXTENSIONS if (STATE / "extensions" / name / "stack.json").is_file()],
        "resources": resource_snapshot(containers),
    }
    payload = gzip.compress(json.dumps(snapshot, ensure_ascii=False, indent=2).encode())
    stream = tempfile.NamedTemporaryFile(dir=".", prefix="addp-diagnose-", suffix=".json.gz", delete=False)
    path = Path(stream.name)
    try:
        with stream:
            stream.write(payload)
    except (OSError, KeyboardInterrupt):
        path.unlink()
        raise
    print(f"已生成 {path.name}，请先核对内容再按需提供。")
    if not report["ok"]:
        print("站点未就绪，请执行 ./addp diagnose 查看详情。", file=sys.stderr)
        raise SystemExit(1)


def diagnose(stack, as_json):
    report = site_report(stack)
    if as_json:
        print(json.dumps(report, ensure_ascii=False, indent=2))
    else:
        print(f"站点 {report['site']} · {report['mode']} · {' '.join(report['components'])}")
        print("组件检查 " + " · ".join(f"{name} {'正常' if ok else '异常'}" for name, ok in report["component_ok"].items()))
        if "cdc" in report["components"]:
            print("CDC 组件仅检查容器。恢复消费前请在管理终端执行 ./addp diagnose-cdc --check-resume --help 查看用法。")
        for name, item in report["services"].items():
            summary = item["status"]
            if "health" in item:
                summary += f" / {item['health']} · 重启 {item['restarts']} · 退出码 {item['exit']}"
                if item["oom"]:
                    summary += " · 内存不足退出"
                if not item["image_matches"]:
                    summary += " · 镜像不符"
            print(f"{'正常' if item['ok'] else '异常'}  {name:30} {summary}")
        print(f"回环端口 {report['port']} · {'绑定正确' if report['bound'] else '绑定异常'} · "
              f"Gateway {'已就绪' if report['ready'] else '未就绪'}")
        if report["mode"] == "stopped":
            print("站点已停止。需要启动时执行 python3 monolith/deployment.py monolith 或 microservices。")
        elif report["mode"] == "mixed":
            print("两种后端同时运行，请先核查站点切换状态。")
        elif not report["ok"]:
            print("请核对异常服务及其本地日志。不要重新安装或删除数据卷。")
    if not report["ok"]:
        raise SystemExit(1)


def bootstrap(stack, env, manifest=None):
    require(sys.stdin.isatty() and sys.stdout.isatty(), "IAM bootstrap requires an interactive terminal")
    system = stack["services"]["system-backend"]
    settings = system["environment"]
    command = ["docker", "run", "--pull=never", "--rm", "-it", "--log-driver", "none",
               "--network", stack["name"] + "-site", "--entrypoint", "/bootstrap",
               "-v", f"{Path('addp-iam-bootstrap').absolute()}:/bootstrap:ro"]
    for key in settings:
        command.extend(["-e", key])
    if manifest is not None:
        command.extend(["-v", f"{manifest.resolve(strict=True)}:/admin.json:ro",
                        system["image"], "apply", "--manifest", "/admin.json"])
    else:
        command.extend([system["image"], "prepare"])
    run(*command, env={**env, **settings})


def menu():
    require(sys.stdin.isatty() and sys.stdout.isatty(), "运维菜单需要交互式终端，脚本请指定子命令。")
    actions = {"1": ("版本信息", ["version"])}
    pending = (STATE / "upgrade-pending").exists()
    if STATE.exists():
        actions.update({
            "2": ("服务状态", ["status"]),
            "3": ("基础诊断", ["diagnose"]),
            "4": ("停止本站点（独立扩展保持原状）", ["stop"]),
        })
        if pending:
            print("上次升级未完成。请先停稳站点和扩展，核对本次备份。")
            actions["7"] = ("停止独立扩展", ["extension"])
            actions["9"] = ("恢复失败升级前的站点", ["restore", "--backup"])
        else:
            actions.update({
                "5": ("启动或切换到单体", ["monolith"]),
                "6": ("启动或切换到微服务", ["microservices"]),
                "7": ("管理独立扩展", ["extension"]),
            })
            print("升级请从新版解包目录进入菜单。")
        actions["10"] = ("导出脱敏诊断包", ["diagnose", "--bundle"])
    else:
        actions["2"] = ("安装向导", ["wizard"])
        actions["8"] = ("升级已停止的旧站点", ["upgrade", "--site"])
    print("ADDP 运维菜单 · 每次执行一项 · q 退出")
    for key, (label, _) in actions.items():
        print(key, label)
    while (choice := ask("选择操作：")) not in actions:
        print("请按菜单编号选择。")
    label, argv = actions[choice]
    command = argv[0]
    if command in ("upgrade", "restore"):
        prompt = "旧站点目录" if command == "upgrade" else "本次升级备份目录"
        path = ask(prompt + "：", keep_case=True)
        require(path, "目录不能为空")
        argv.append(path)
        if ask("先做只读预检。通过后是否进入执行确认？[y/N]：") != "y":
            argv.append("--check")
    elif command == "extension":
        name = ask("扩展（" + " / ".join(EXTENSIONS) + "）：")
        action = "stop" if pending else ask("操作（install / start / stop / status）：")
        require(name in EXTENSIONS and action in ("install", "start", "stop", "status"), "未知扩展或操作")
        argv.extend([name, action])
        if action != "status":
            confirm(f"{name} {action}")
    elif command in ("monolith", "microservices"):
        if ask("默认只预检。通过后是否进入执行确认？[y/N]：") != "y":
            argv.append("--check")
    elif command == "stop":
        confirm(label + "，请先结束在途任务")
    return argv


def confirm(message):
    if ask(message + "。确认执行？[y/N]：") != "y":
        print("已取消，未执行变更。")
        raise SystemExit(0)


def transfer_write_plan(config):
    """Project the saved bounded target. Never infer the caller or a missing table."""
    target, load = config["target"], config["load"]
    if (config["runtime"]["boundary"] != "bounded" or target["representation"] != "native"
            or target.get("data_type") != "table" or target.get("override_policy")):
        raise ValueError
    parent = target["parent_locator"]
    match = re.fullmatch(r"addp://engine/([1-9][0-9]*)/path/([^/?#]+)\?type=(schema|database)", parent)
    if not match or re.search(r"%(?![0-9a-fA-F]{2})", parent):
        raise ValueError
    engine, namespace, term = match.groups()
    namespace = unquote(namespace, errors="strict")
    name = target["name"]
    if not isinstance(name, str) or not name.strip() or not namespace.strip():
        raise ValueError
    path = {"version": "catalog.path/v1", "engine_id": int(engine), "segments": [
        {"term": "server", "kind": "server", "name": ""},
        {"term": term, "kind": "namespace", "name": namespace.strip()},
        {"term": "table", "kind": "table", "name": name.strip()},
    ]}
    mode = target["policy"]["apply_mode"]
    if load["mode"] == "snapshot" and load.get("change_detection") is None:
        if mode == "append":
            return path, {"table": ["insert"]}
        if mode == "replace":
            return path, {"table": ["drop"], "parent": ["create", "insert"]}
    if (mode == "upsert" and load["mode"] == "incremental"
            and load["change_detection"]["type"] == "watermark"):
        return path, {"table": ["insert", "update"]}
    raise ValueError


async def observed_writes(client, principal, path):
    # System resolves current group membership, scope, expiry and native identity.
    page = await client.get(f"/api/v1/system/engines/{path['engine_id']}/access_grants", params={
        "effective_write": "true", "recipient_type": "user", "recipient_id": principal,
        "catalog_path": json.dumps(path, separators=(",", ":"), ensure_ascii=False), "page": 1, "page_size": 100})
    rows = page["data"]
    if (not isinstance(rows, list) or page["page"] != 1 or page["page_size"] != 100
            or type(page["total"]) is not int or page["total"] != len(rows)):
        raise ValueError
    found = set()
    for row in rows:
        fact = row["inspection"]
        action = row["action"]
        if (row["recipient_type"] != "user" or row["recipient_id"] != principal or row["catalog_path"] != path
                or fact["account_id"] != principal or fact["catalog_path"] != path
                or fact["reason"] != "grant" or fact["rule_covered"] is not True
                or not isinstance(fact["sources"], list) or not fact["sources"]
                or not all(s["action"] == action and s["request_id"] for s in fact["sources"])):
            raise ValueError
        found.add(action)
    return found


async def transfer_tasks(client, tenant, filters):
    tasks = {}
    page, total = 1, None
    while True:
        data = await client.get("/api/v1/transfer/task-definitions", params={
            **filters, "page": page, "page_size": 100})
        if total is None:
            total = data["total"]
        items = data["items"]
        if (type(total) is not int or total < 0 or data["total"] != total or data["page"] != page
                or data["page_size"] != 100 or not isinstance(items, list) or len(items) != min(100, total-len(tasks))):
            raise ValueError
        for task in items:
            key = task["id"]
            if type(key) is not int or key <= 0 or key in tasks or str(task["tenant_id"]) != tenant:
                raise ValueError
            tasks[key] = task
        if len(tasks) == total:
            break
        page += 1
    return tasks


async def review_transfer_writes(client, tenant, principal):
    tasks = await transfer_tasks(client, tenant, {"runtime_boundary": "bounded"})
    results = []
    for key, task in tasks.items():
        config = task["config"]
        item = {"task_id": key, "status": "unknown"}
        results.append(item)
        try:
            path, required = transfer_write_plan(config)
        except (ValueError, TypeError, KeyError, AttributeError):
            item["reason"] = "unresolved_target_or_plan"
            continue
        item.update(target=path, required=required)
        missing = {}
        try:
            for scope, actions in required.items():
                target = path if scope == "table" else {**path, "segments": path["segments"][:-1]}
                found = await observed_writes(client, principal, target)
                absent = [a for a in actions if a not in found]
                if absent:
                    missing[scope] = absent
        except (ValueError, TypeError, KeyError, RuntimeError):
            item["reason"] = "write_observation_unavailable"
            continue
        item.update(status="missing" if missing else "covered", missing=missing)
    return {"tenant_id": tenant, "principal_id": principal, "scope": "bounded_existing_tables",
            "tasks": results, "needs_review": any(r["status"] != "covered" for r in results)}


def cdc_offsets(sample):
    keys = ("earliest_offset", "latest_offset", "committed_offset", "lag_offsets")
    values = [sample[key] for key in keys]
    if not all(isinstance(v, str) and re.fullmatch("0|[1-9][0-9]{0,18}", v) for v in values):
        raise ValueError
    start, end, pos, lag = map(int, values)
    if not start <= pos <= end < 2**63 or lag != end - pos:
        raise ValueError
    return pos, lag


def cdc_task_health(task, now):
    result = {"task_id": task["id"], "capture": "unknown", "consumption": "unknown"}
    capture = task.get("capture")
    desired = task.get("desired_state")
    if desired == "stopped" and (capture is None or isinstance(capture, dict) and capture.get("status") == "stopped"):
        return {**result, "capture": "inactive", "consumption": "stopped"}
    if desired == "paused":
        result["consumption"] = "paused"
    if task.get("status") == "blocked" or task.get("cdc_buffer_loss"):
        result["consumption"] = "blocked"
    if not isinstance(capture, dict) or type(capture.get("generation")) is not int or capture["generation"] <= 0:
        return result
    result["generation"] = capture["generation"]

    def fresh(value):
        return (isinstance(value, dict) and datetime.fromisoformat(value["sampled_at"]) <= now
                < datetime.fromisoformat(value["expires_at"]))

    try:
        health = capture.get("health_observation")
        if fresh(health):
            if health["state"] == "failed":
                reason = health.get("reason")
                result["capture"] = reason if reason in (
                    "connector_not_running", "task_not_running", "source_disconnected") else "failed"
            elif capture.get("source_status") == "OFFLINE":
                result["capture"] = "source_offline"
            elif (capture.get("status") == "running" and health["state"] == "healthy"
                  and capture.get("source_status") == "ONLINE" and capture.get("connector_status") == "RUNNING"):
                result["capture"] = "healthy"
        buffer = capture.get("buffer_observation")
        if not fresh(buffer) or buffer["status"] != "available":
            return result
        if buffer["recovery_state"] == "lost":
            result["consumption"] = "position_lost"
        elif buffer["recovery_state"] == "available":
            pos, lag = cdc_offsets(buffer)
            result.update(committed_offset=str(pos), lag_offsets=str(lag),
                          sampled_at=buffer["sampled_at"], expires_at=buffer["expires_at"])
            if desired == "running" and result["consumption"] != "blocked":
                result["consumption"] = "backlog" if lag else "caught_up"
    except (KeyError, TypeError, ValueError):
        pass  # Missing or malformed observations cannot establish health.
    return result


async def cdc_engine_states(client):
    """Read the tenant's visible Meta inventory once. Never expose its contents."""
    try:
        engines = await client.get("/api/v1/meta/engines", params={})
    except (RuntimeError, ValueError):
        return {}
    if not isinstance(engines, list):
        return {}
    states = {}
    for engine in engines:
        key = engine.get("id") if isinstance(engine, dict) else None
        if type(key) is not int or not 0 < key <= 0xFFFFFFFF:
            continue
        state = engine.get("connection_status")
        if (key in states or engine.get("lifecycle_state") != "active"
                or state not in ("online", "offline", "checking")):
            state = "unknown"
        states[key] = state
    return states


def cdc_resume_check(task, row, states):
    if task.get("desired_state") != "paused":
        row["resume_check"] = "not_applicable"
        return

    def lookup(side, field, pattern):
        try:
            locator = task["config"][side][field]
            match = re.fullmatch(r"addp://engine/([1-9][0-9]{0,9})/path/" + pattern, locator)
            if match and not re.search(r"%(?![0-9a-fA-F]{2})", locator):
                return states.get(int(match[1]), "unknown")
        except (KeyError, TypeError):
            pass
        return "unknown"

    row["source_engine"] = lookup("source", "locator", r"[^/?#]+/[^/?#]+\?type=table(?:&item_id=[1-9][0-9]*)?")
    row["target_engine"] = lookup("target", "parent_locator", r"[^/?#]+\?type=(?:schema|database)(?:&node_id=[1-9][0-9]*)?")
    ready = (task.get("status") == "idle" and row["capture"] == "healthy"
             and row["consumption"] == "paused" and "committed_offset" in row
             and row["source_engine"] == row["target_engine"] == "online")
    row["resume_check"] = "passed" if ready else "blocked"


async def diagnose_cdc(client, tenant, observe, *, check_resume=False):
    async def sample():
        tasks = await transfer_tasks(client, tenant, {"runtime_boundary": "continuous", "change_detection": "cdc"})
        states = {}
        if check_resume and any(task.get("desired_state") == "paused" for task in tasks.values()):
            states = await cdc_engine_states(client)
        now = datetime.now(timezone.utc)
        rows = {key: cdc_task_health(task, now) for key, task in tasks.items()}
        if check_resume:
            for key, task in tasks.items():
                cdc_resume_check(task, rows[key], states)
        return rows

    rows = await sample()
    if observe and any(row["consumption"] == "backlog" for row in rows.values()):
        await asyncio.sleep(observe)
        previous, rows = rows, await sample()
        for key, row in rows.items():
            prior = previous.get(key)
            if not prior or prior["consumption"] != "backlog" or row["consumption"] != "backlog":
                continue
            start = datetime.fromisoformat(prior["sampled_at"])
            end = datetime.fromisoformat(row["sampled_at"])
            if (prior["generation"] != row["generation"] or not start < end <= datetime.fromisoformat(prior["expires_at"])
                    or int(row["committed_offset"]) < int(prior["committed_offset"])):
                row["consumption"] = "unknown"
            elif row["committed_offset"] == prior["committed_offset"]:
                row["consumption"] = "no_progress"
            else:
                row["consumption"] = "progressing"
    report = {"tenant_id": tenant, "tasks": list(rows.values()), "needs_review": any(
        r["capture"] not in ("healthy", "inactive") or (r["consumption"] == "paused" and "committed_offset" not in r)
        or r["consumption"] not in (
            "paused", "stopped", "caught_up", "progressing") for r in rows.values())}
    if check_resume:
        checks = [r["resume_check"] for r in rows.values() if r["resume_check"] != "not_applicable"]
        report["paused_tasks"] = len(checks)
        report["needs_review"] = report["needs_review"] or not checks or "blocked" in checks
    return report


async def review_writes(args):
    require(re.fullmatch("[1-9][0-9]*", args.principal), "请指定正整数执行人 ID")
    return await tenant_diagnostic(args, review_transfer_writes, args.principal)


async def tenant_diagnostic(args, check, parameter, **options):
    addr = urlsplit(args.base_url)
    if (args.base_url.strip() != args.base_url or addr.scheme not in ("https", "http") or not addr.hostname or addr.path not in ("", "/")
            or addr.username is not None or addr.query or addr.fragment
            or addr.scheme == "http" and addr.hostname not in ("127.0.0.1", "localhost", "::1")
            or not re.fullmatch("[1-9][0-9]*", args.tenant)):
        raise SystemExit("请指定可信 HTTPS 或回环 HTTP 站点根地址、租户正整数 ID")
    try:
        from addp_common.auth import resolve_authorization_context
        from addp_common.client import BaseClient
        from addp_common.oauth import refresh_access_token
        import httpx
    except ImportError:
        raise SystemExit("请在已安装正式 addp-common 的管理终端执行此项核对") from None

    class Reader(BaseClient):
        async def get(self, path, params):
            try:
                return await super().get(path, params=params)
            except httpx.HTTPError:
                raise RuntimeError from None

    try:
        url = args.base_url.rstrip("/")
        token = await refresh_access_token(url)
        context = await resolve_authorization_context(url, token)
        require(context.context_type == "tenant" and context.principal_type == "user"
                and str(context.tenant_id) == args.tenant, "请先登录指定租户的用户会话")
        async with Reader(base_url=url, user_token=token) as client:
            report = await check(client, args.tenant, parameter, **options)
    except Exception:
        raise SystemExit("核对未完成，请检查 CLI 登录、任务读取权限、站点状态和分页结果") from None
    print(json.dumps(report, separators=(",", ":")))
    if report["needs_review"]:
        raise SystemExit(1)


def prepare_admin(wheel_dir, target):
    """Make a small management kit on a trusted, connected build host."""
    wheels = sorted(wheel_dir.glob("*.whl"))
    cli = [f for f in wheels if f.name.startswith("addp_common-")]
    require(len(cli) == 1 and re.fullmatch(r"addp_common-\d+\.\d+\.\d+-py3-none-any\.whl", cli[0].name),
            "需要单一正式 addp-common wheel")
    check = cli[0].with_suffix(".whl.sha256")
    require(checksums(check) == {cli[0].name: digest(cli[0])}, "正式 CLI 摘要不匹配")
    require(all(f.is_file() and not f.is_symlink() and re.fullmatch(r"[\w.+-]+\.whl", f.name, re.ASCII)
                for f in wheels), "wheel 目录中有无效文件")
    target.mkdir(mode=0o700)
    (target / "wheels").mkdir()
    for wheel in wheels:
        shutil.copyfile(wheel, target / "wheels" / wheel.name)
    shutil.copyfile(__file__, target / "deployment.py")
    shutil.copyfile(Path(__file__).with_name("addp"), target / "addp")
    (target / "addp").chmod(0o755)
    files = ["addp", "deployment.py", *("wheels/" + f.name for f in wheels)]
    (target / "SHA256SUMS").write_text("".join(f"{digest(target / f)}  {f}\n" for f in files))


def install_admin(root):
    """Install only wheels from a verified kit, without a package index or user pip config."""
    sums = checksums(root / "SHA256SUMS")
    wheels = sorted((root / "wheels").iterdir())
    filenames = {"addp", "deployment.py", *("wheels/" + f.name for f in wheels)}
    require(set(sums) == filenames and sum(f.name.startswith("addp_common-") for f in wheels) == 1,
            "管理包文件清单不匹配")
    require(all(f.suffix == ".whl" for f in wheels) and not (root / "wheels").is_symlink(),
            "离线依赖只允许 wheel")
    for name in sorted(filenames):
        f = root / name
        require(f.is_file() and not f.is_symlink() and digest(f) == sums[name], f"管理包文件校验失败 {name}")
    env = root / "venv"
    env.mkdir(mode=0o700)
    try:
        run(sys.executable, "-I", "-m", "venv", str(env))
        python = str(env / "bin/python")
        pip = [python, "-I", "-m", "pip", "--isolated", "--disable-pip-version-check"]
        clean = {"PATH": os.defpath, "PIP_CONFIG_FILE": os.devnull}
        run(*pip, "install", "--no-index", "--only-binary=:all:", "--no-cache-dir",
            "--no-deps", *map(str, wheels), env=clean)
        run(*pip, "check", env=clean)
        run(python, "-I", "-c", "from addp_common.auth import resolve_authorization_context; "
            "from addp_common.client import BaseClient; from addp_common.oauth import refresh_access_token")
        run(str(env / "bin/addp"), "--version")
    except BaseException:
        shutil.rmtree(env)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    admin = commands.add_parser("package-admin", help="从已验真的正式 CLI 和离线依赖生成独立管理包")
    admin.add_argument("--wheels", type=Path, required=True)
    admin.add_argument("--output", type=Path, required=True)
    commands.add_parser("install-admin", help="在独立管理包中离线安装 CLI")
    review = commands.add_parser("review-writes", help="停机前检查指定人员对 Transfer 已有关系表目标的写入授权")
    review.add_argument("--base-url", required=True, help="已登录 ADDP CLI 的可信站点根地址")
    review.add_argument("--tenant", required=True, help="当前租户 ID")
    review.add_argument("--principal", required=True, help="拟执行任务的用户 Principal ID")
    cdc = commands.add_parser("diagnose-cdc", help="按当前租户只读检查 CDC 捕获和消费进度")
    cdc.add_argument("--base-url", required=True, help="已登录 ADDP CLI 的可信站点根地址")
    cdc.add_argument("--tenant", required=True, help="当前租户 ID")
    mode = cdc.add_mutually_exclusive_group()
    mode.add_argument("--check-resume", action="store_true", help="只读核对暂停任务的捕获、位点及源和目标引擎状态，不恢复消费")
    mode.add_argument("--observe", type=int, default=0, help="有积压时再次采样前等待的秒数，默认只读一次")
    upgrade = commands.add_parser("upgrade", help="从新版目录升级已停止的站点")
    upgrade.add_argument("--site", type=Path, required=True, help="原站点目录，与新版位于同一父目录")
    upgrade.add_argument("--check", action="store_true", help="仅检查，不导入、备份或修改站点")
    restore = commands.add_parser("restore", help="恢复本次失败升级前的旧版及平台数据")
    restore.add_argument("--backup", type=Path, required=True, help="本次升级打印的私有备份目录")
    restore.add_argument("--check", action="store_true", help="仅核对备份与恢复条件")
    setup = commands.add_parser("install")
    preflight = commands.add_parser("preflight", help="只读检查首次安装条件和所选镜像")
    preflight.add_argument("--extensions", choices=tuple(EXTENSIONS), nargs="+", default=())
    version = commands.add_parser("version", help="查看发行包版本和已安装站点模式")
    version.add_argument("--json", action="store_true")
    version.add_argument("--verify", action="store_true", help="校验整包文件，包括所有可选归档")
    for command in (setup, preflight):
        command.add_argument("--profile", choices=(*PRESETS, "custom"), default="standard")
        command.add_argument("--components", choices=tuple(COMPONENTS), nargs="+")
        command.add_argument("--port", type=int, required=command is setup, default=18543)
    setup.add_argument("--platform-admin-mode", choices=("standard", "simple"), default="standard")
    guided = commands.add_parser("wizard", help="交互式安装单体站点")
    for command in (setup, guided, preflight):
        command.add_argument("--project", default="addp-mono-" + secrets.token_hex(8))
        command.add_argument("--database", choices=("addp", "addp_test"), default="addp")
    diag = commands.add_parser("diagnose", help="只读检查站点和回环入口")
    formats = diag.add_mutually_exclusive_group()
    formats.add_argument("--bundle", action="store_true", help="在站点目录导出脱敏诊断包，包含探针时间和退出码")
    formats.add_argument("--json", action="store_true", help="输出结构化诊断结果")
    add = commands.add_parser("add", help="Add components to a stopped site")
    add.add_argument("components", choices=tuple(COMPONENTS), nargs="+")
    commands.add_parser("iam-prepare")
    apply = commands.add_parser("iam-apply")
    apply.add_argument("--manifest", required=True, type=Path)
    pack = commands.add_parser("package")
    pack.add_argument("--extension", choices=tuple(EXTENSIONS))
    commands.add_parser("release", help="生成正式单体离线发行包")
    ext = commands.add_parser("extension", help="单独安装和管理计算运行时或 Business")
    ext.add_argument("name", choices=tuple(EXTENSIONS))
    ext.add_argument("action", choices=("install", "start", "stop", "status"))
    commands.add_parser("menu", help="交互式运维菜单")
    for name in ("stop", "status"):
        commands.add_parser(name)
    for name in ("monolith", "microservices"):
        commands.add_parser(name).add_argument("--check", action="store_true", help="只预检，不切换")
    args = parser.parse_args()
    interactive = args.command == "menu"
    if interactive:
        args = parser.parse_args(menu())
    if args.command == "wizard":
        require(sys.stdin.isatty() and sys.stdout.isatty(), "安装向导需要交互式终端，自动部署请使用 install。")
    require(sys.version_info >= (3, 11), "需要 Python 3.11 或更高版本")
    if args.command == "package-admin":
        return prepare_admin(args.wheels, args.output)
    if args.command == "install-admin":
        return install_admin(Path(__file__).resolve().parent)
    if args.command == "diagnose-cdc":
        require(0 <= args.observe <= 120, "观测间隔应在 0 到 120 秒之间")
        return asyncio.run(tenant_diagnostic(args, diagnose_cdc, args.observe, check_resume=args.check_resume))
    if args.command == "review-writes":
        return asyncio.run(review_writes(args))
    if args.command == "version" and not STATE.exists():
        show_version(args)
        return
    os.umask(0o077)
    require(os.environ.get("DOCKER_HOST", "").startswith("unix://") and not os.getenv("DOCKER_CONTEXT"),
            "Set DOCKER_HOST to the dedicated local Unix socket and unset DOCKER_CONTEXT")
    env = {key: os.environ[key] for key in ("PATH", "HOME", "TMPDIR", "DOCKER_HOST", "DOCKER_CONFIG") if key in os.environ}
    env["COMPOSE_DISABLE_ENV_FILE"] = "1"
    if args.command == "package":
        if args.extension:
            package_extension(args.extension, env)
        else:
            package(env)
        return
    if args.command == "release":
        package_release(env)
        return
    os.environ.clear()
    os.environ.update(env)
    sys.path.insert(0, str(Path.cwd()))
    require(Path("images.json").is_file(), "请从解包后的站点目录执行，缺少 images.json。")
    with Path("images.json").open() as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit("站点正在执行其他操作，请等待完成后再试。") from None
        daemon = output("docker", "info", "--format", "{{.ID}}")
        if args.command == "upgrade":
            if interactive and not args.check:
                upgrade_site(args.site, daemon, env, True)
                confirm(f"升级 {args.site}，将替换原站点并迁移数据库")
            return upgrade_site(args.site, daemon, env, args.check)
        if args.command == "restore":
            require(not STATE.is_symlink() and (STATE / "engine").read_text() == daemon, "站点引擎不匹配")
            if interactive and not args.check:
                restore_site(args.backup, daemon, True)
                confirm(f"从 {args.backup} 恢复，将覆盖本次升级的全部平台卷和状态")
            return restore_site(args.backup, daemon, args.check)
        if (STATE / "upgrade-pending").exists():
            require(args.command in ("stop", "status", "diagnose", "version") or
                    (args.command == "extension" and args.action in ("status", "stop")),
                    "上次升级未完成，禁止启动，请核对备份及迁移状态")
        if args.command == "preflight":
            return install(args, env, daemon)
        if args.command in ("install", "wizard"):
            extensions = install(args, env, daemon)
        require((STATE / "engine").is_file() and (STATE / "engine").read_text() == daemon, "Wrong or uninitialized engine")
        stack = json.loads(STACK.read_text())
        check_owner(stack)
        if args.command == "extension":
            extension(stack, args, env)
        elif args.command == "add":
            add_components(stack, args.components, env)
        elif args.command in ("iam-prepare", "iam-apply"):
            bootstrap(stack, env, getattr(args, "manifest", None))
        elif args.command == "version":
            show_version(args, stack)
        elif args.command == "diagnose":
            if args.bundle:
                return diagnostic_bundle(stack)
            diagnose(stack, args.json)
        elif args.command in ("monolith", "microservices"):
            change_mode(stack, args.command, args.check, interactive)
        elif args.command == "status":
            print("Components:", "core", *stack["x-addp-components"], flush=True)
            run(*COMPOSE, "ps", "-a")
        else:
            switch(stack, "monolith" if args.command in ("wizard", "install") else args.command)
            if args.command == "wizard":
                for name, images in extensions.items():
                    print(f"正在安装独立扩展 {name}…", flush=True)
                    extension(stack, argparse.Namespace(name=name, action="install"), env, images)
                diagnose(stack, False)
                print("站点已就绪。管理员清单格式见 docs/guide/addp IAM三员初始化操作指南.md。")
                path = input("管理员清单文件路径（回车稍后初始化）：").strip()
                if not path:
                    print("尚未初始化管理员。稍后执行 iam-prepare 和 iam-apply --manifest <清单路径>。")
                    return
                manifest = Path(path).expanduser()
                require(manifest.is_file(), "清单文件不存在。站点已安装，请使用 iam-prepare 和 iam-apply 初始化。")
                bootstrap(stack, env)
                bootstrap(stack, env, manifest)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        raise SystemExit(130) from None
    except (OSError, ValueError, tarfile.TarError, KeyError) as error:
        raise SystemExit(str(error)) from None
    except subprocess.CalledProcessError as error:
        raise SystemExit(f"{error.cmd[0]} 执行失败，退出码 {error.returncode}") from None
