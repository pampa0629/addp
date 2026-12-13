"""Offline, single-host ADDP Go deployment. Run from the unpacked directory."""
import argparse
import fcntl
import hashlib
import importlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import tempfile

INFRA = ("postgres", "redis", "manager-search-redis", "minio", "meilisearch", "falkordb")
CORE = ("security-backend", "security-worker", "meta-worker", "quality-worker",
        "transfer-bounded-worker", "transfer-continuous-worker")
COMPONENTS = {
    "ai": ("inference-backend", "copilot-backend", "agent-backend"),
    "raster": ("raster-mosaic-runtime",),
    "cdc": ("redpanda", "redpanda-init", "kafka-connect"),
}
PRESETS = {"basic": (), "standard": ("ai", "raster")}
INDEPENDENT = (*CORE, *COMPONENTS["ai"], *COMPONENTS["raster"])
LABEL = "com.addp.monolith.site"
STATE = Path("state")
STACK = STATE / "stack.json"
COMPOSE = ["docker", "compose", "--env-file", "/dev/null", "-f", str(STACK.absolute())]
INPUTS = (
    ".env.example", "docker-compose.infra.yml", "docker-compose.yml",
    "monolith/deployment.py", "scripts/utils/disposable-compose.py",
    "scripts/prod/setup-env.sh", "scripts/prod/publish-module-declarations.py",
    "scripts/prod/prepare-module-databases.sh", "scripts/infra/platform-database.sh",
    "scripts/infra/init-redpanda.sh", "scripts/infra/cdc-jolokia-access.xml",
    "scripts/infra/init-postgresql.sql", "scripts/infra/infra-postgresql.conf",
    "scripts/infra/manager-search-redis.yml", "scripts/infra/manager-search-redis.sh",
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


def load_images(groups):
    files = {"images-" + group + ".tar" for group in groups}
    checksums = {path: checksum for checksum, path in
                 (line.split("  ", 1) for line in Path("SHA256SUMS").read_text().splitlines())}
    require(files.union({"images.json"}).issubset(checksums), "Missing component checksums")
    for filename, checksum in checksums.items():
        if not filename.endswith(".tar") or filename in files:
            require(Path(filename).is_file(), f"Missing site file: {filename}")
            require(digest(Path(filename)) == checksum, f"Checksum mismatch: {filename}")
    images = json.loads(Path("images.json").read_text())
    archives = image_groups(images)
    selected = {name: images[name] for group in groups for name in archives[group]}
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
    required = {name.removesuffix("-frontend") + "-backend" for name in services if name.endswith("-frontend")}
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
    for name in ["console", *sorted(k for k in services if k.endswith("-frontend"))]:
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


def package(env):
    arch = output("docker", "version", "--format", "{{.Server.Arch}}")
    dist = Path("dist")
    archive = dist / f"addp-monolith-site-linux-{arch}.tar"
    with tempfile.TemporaryDirectory(dir=dist) as tmp:
        root = Path(tmp)
        for item in INPUTS:
            (root / item).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(item, root / item)
            (root / item).chmod(0o644)
        shutil.copyfile(dist / f"release-linux-{arch}/addp-iam-bootstrap", root / "addp-iam-bootstrap")
        (root / "addp-iam-bootstrap").chmod(0o755)
        with tarfile.open(dist / f"addp-monolith-linux-{arch}.tgz") as bundle:
            (root / "compose.json").write_bytes(bundle.extractfile("compose.json").read())
        build = {key: os.environ[key] for key in ("REGISTRY", "IMAGE_TAG", "POSTGRES_IMAGE") if key in os.environ}
        services = templates(".env.example", {**env, **build}, ("docker-compose.infra.yml", "docker-compose.yml"))
        services.update(json.loads((root / "compose.json").read_text())["services"])
        images = {}
        for name in site_members(services):
            ref = services[name]["image"]
            image, platform = output("docker", "image", "inspect", "--format",
                                     "{{.Id}} {{.Os}}/{{.Architecture}}", ref.split("@")[-1]).split()
            require(platform == "linux/" + arch, f"Unexpected platform for {name}")
            images[name] = image
        with tempfile.TemporaryDirectory(dir=dist) as staging:
            images["nginx"] = web_image(services, Path(staging), arch)
        (root / "images.json").write_text(json.dumps(images, indent=2))
        paths = sorted(p for p in root.rglob("*") if p.is_file())
        for group, names in image_groups(images).items():
            path = root / f"images-{group}.tar"
            run("docker", "image", "save", "-o", path, *sorted({images[name] for name in names}))
            paths.append(path)
        sums = root / "SHA256SUMS"
        sums.write_text("".join(f"{digest(p)}  {p.relative_to(root)}\n" for p in paths))
        with tarfile.open(root / "site.tar", "w") as tar:
            for path in [*paths, sums]:
                tar.add(path, arcname=str(path.relative_to(root)))
        (root / "site.tar").replace(archive)
    print(archive)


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
        app["kafka-connect"].pop("extra_hosts", None)
    for name in ("postgres", "redis", "manager-search-redis", "redpanda-init", "kafka-connect"):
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
    credentials = dict(line.split("=", 1) for line in deploy.read_text().splitlines())
    phases = ("system", "selected") if initial else ("selected",)
    for phase in phases:
        run("bash", "scripts/prod/prepare-module-databases.sh", phase, *compose[2:], env={**env, **credentials})


def up(*services):
    # The web container may need to drop its AI masks after a stopped-site addition.
    flags = [] if "nginx" in services else ["--no-recreate"]
    run(*COMPOSE, "up", "-d", *flags, "--wait", "--wait-timeout", "120", *services)


def install(args, env, daemon):
    components = select_components(args.profile, args.components)
    require(re.fullmatch("[a-z][a-z0-9-]{1,62}", args.project) and 1024 <= args.port <= 65535, "Invalid project or port")
    require(not STATE.exists(), "Existing site state. Use monolith or microservices to start it.")
    require(not output("docker", "ps", "-aq") and not output("docker", "volume", "ls", "-q"),
            "Installation requires a dedicated empty Docker engine")
    images = load_images(("core", *components))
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
    prepare_database(env, stack["services"], COMPOSE, initial=True)
    publish_modules(env, COMPOSE)
    (STATE / "engine").write_text(daemon)


def publish_modules(env, compose):
    try:
        run(sys.executable, "scripts/prod/publish-module-declarations.py", "--bootstrap-compose",
            "--credential-dir", STATE / "publishers", "--compose-file", compose[-1], env=env)
    finally:
        run(*compose, "stop", "-t", "45", "system-backend")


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


def switch(stack, mode):
    services = stack["services"]
    aliases = services["monolith"]["networks"]["isolated"]["aliases"]
    independent = [name for name in INDEPENDENT if name in services]
    infra = [*INFRA]
    if "redpanda" in services:
        infra.extend(("redpanda", "kafka-connect"))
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
            run(*COMPOSE, "stop", "-t", "45", *infra)
            return
        up(*infra)
        up("monolith")
    up(*independent)
    up("nginx")
    print(mode, services["monolith"]["environment"]["PUBLIC_API_URL"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    setup = commands.add_parser("install")
    setup.add_argument("--profile", choices=(*PRESETS, "custom"), default="standard")
    setup.add_argument("--components", choices=tuple(COMPONENTS), nargs="+")
    setup.add_argument("--project", default="addp-mono-" + secrets.token_hex(8))
    setup.add_argument("--port", type=int, required=True)
    setup.add_argument("--platform-admin-mode", choices=("standard", "simple"), default="standard")
    setup.add_argument("--database", choices=("addp", "addp_test"), default="addp")
    add = commands.add_parser("add", help="Add components to a stopped site")
    add.add_argument("components", choices=tuple(COMPONENTS), nargs="+")
    commands.add_parser("iam-prepare")
    apply = commands.add_parser("iam-apply")
    apply.add_argument("--manifest", required=True, type=Path)
    for name in ("package", "monolith", "microservices", "stop", "status"):
        commands.add_parser(name)
    args = parser.parse_args()
    os.umask(0o077)
    require(os.environ.get("DOCKER_HOST", "").startswith("unix://") and not os.getenv("DOCKER_CONTEXT"),
            "Set DOCKER_HOST to the dedicated local Unix socket and unset DOCKER_CONTEXT")
    env = {key: os.environ[key] for key in ("PATH", "HOME", "TMPDIR", "DOCKER_HOST", "DOCKER_CONFIG") if key in os.environ}
    env["COMPOSE_DISABLE_ENV_FILE"] = "1"
    if args.command == "package":
        package(env)
        return
    os.environ.clear()
    os.environ.update(env)
    sys.path.insert(0, str(Path.cwd()))
    with Path("images.json").open() as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        daemon = output("docker", "info", "--format", "{{.ID}}")
        if args.command == "install":
            install(args, env, daemon)
        require((STATE / "engine").is_file() and (STATE / "engine").read_text() == daemon, "Wrong or uninitialized engine")
        stack = json.loads(STACK.read_text())
        owner = output("docker", "network", "inspect", stack["name"] + "-site",
                       "--format", '{{index .Labels "' + LABEL + '"}}')
        require(owner == stack["name"], "Wrong site network")
        if args.command == "add":
            add_components(stack, args.components, env)
        elif args.command in ("iam-prepare", "iam-apply"):
            require(sys.stdin.isatty() and sys.stdout.isatty(), "IAM bootstrap requires an interactive terminal")
            system = stack["services"]["system-backend"]
            settings = system["environment"]
            command = ["docker", "run", "--pull=never", "--rm", "-it", "--log-driver", "none",
                       "--network", stack["name"] + "-site", "--entrypoint", "/bootstrap",
                       "-v", f"{Path('addp-iam-bootstrap').absolute()}:/bootstrap:ro"]
            for key in settings:
                command.extend(["-e", key])
            if args.command == "iam-apply":
                command.extend(["-v", f"{args.manifest.resolve(strict=True)}:/admin.json:ro",
                                system["image"], "apply", "--manifest", "/admin.json"])
            else:
                command.extend([system["image"], "prepare"])
            run(*command, env={**env, **settings})
        elif args.command == "status":
            print("Components:", "core", *stack["x-addp-components"], flush=True)
            run(*COMPOSE, "ps", "-a")
        else:
            switch(stack, args.command)


if __name__ == "__main__":
    main()
