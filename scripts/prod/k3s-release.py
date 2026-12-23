#!/usr/bin/env python3
"""Deliver a frozen ADDP release to a mixed-architecture offline K3s cluster."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import ssl
import subprocess
import tarfile
import tempfile


ARCHITECTURES = ("arm64", "amd64")
PROJECTS = ("infra", "platform", "runtimes")
SUPERMAP = "runtimes/supermap-workflow-engine"
SUPERMAP_OPTION = "ADDP_SUPERMAP_WORKFLOW_ENABLED"
PLACEHOLDER = "addp-release.invalid/"
IMAGE_HOST = "addp-k3s.local"
SCHEMA = "addp.k3s-release/v1"
IMAGE_ARCHIVE = "images.tar.gz"
DIGEST = re.compile(r"sha256:[0-9a-f]{64}")
SERVICE = re.compile(r"[a-z0-9][a-z0-9_-]*")
POD_SPEC_PATH = {
    "Pod": ("spec",),
    "Deployment": ("spec", "template", "spec"),
    "StatefulSet": ("spec", "template", "spec"),
    "DaemonSet": ("spec", "template", "spec"),
    "Job": ("spec", "template", "spec"),
    "CronJob": ("spec", "jobTemplate", "spec", "template", "spec"),
}


def json_text(value):
    return json.dumps(value, indent=2, sort_keys=True) + "\n"


def read_json(path):
    return json.loads(path.read_text())


def sha256_file(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def read_frozen(path, arch):
    release = read_json(path)
    if (release["schema"] != "addp.compose-release/v1"
            or release["platform"] != f"linux/{arch}"
            or not re.fullmatch(r"[0-9a-f]{40}", release["source_commit"])
            or set(release["projects"]) != set(PROJECTS)):
        raise ValueError(f"Expected a frozen Compose release for linux/{arch}")
    return release


def frozen_images(release):
    entries = {project: release["projects"][project] for project in PROJECTS}
    entries["sources"] = {}
    for original, reference in release["sources"].items():
        name, _, _ = original.partition(":")
        if name in entries["sources"]:
            raise ValueError(f"Duplicate metrics source name: {name}")
        entries["sources"][name] = reference

    images = {}
    for project, services in entries.items():
        if project in PROJECTS and not services:
            raise ValueError(f"Frozen project has no images: {project}")
        for service, reference in services.items():
            repository, marker, digest = reference.rpartition("@")
            docker_id = release["image_ids"][reference]
            if not SERVICE.fullmatch(service) or not repository or not marker or not DIGEST.fullmatch(digest):
                raise ValueError(f"Invalid frozen image reference for {project}/{service}")
            if not DIGEST.fullmatch(docker_id):
                raise ValueError(f"Invalid Docker image identity for {project}/{service}")
            images[f"{project}/{service}"] = {"source": reference, "docker_id": docker_id}
    return images


def release_id(release):
    identity = {key: value for key, value in release.items() if key != "id"}
    return hashlib.sha256(json_text(identity).encode()).hexdigest()


def pair(arm_path, amd_path):
    arm = read_frozen(arm_path, "arm64")
    amd = read_frozen(amd_path, "amd64")
    for field in ("source_commit", "version", "inputs"):
        if arm[field] != amd[field]:
            raise ValueError(f"Native releases disagree on {field}")
    arm_selection = dict(arm["selection"])
    amd_selection = dict(amd["selection"])
    arm_supermap = arm_selection.pop(SUPERMAP_OPTION)
    amd_supermap = amd_selection.pop(SUPERMAP_OPTION)
    if arm_selection != amd_selection or arm_supermap not in ("true", "false") or amd_supermap != "false":
        raise ValueError("Native releases must have the same options, with SuperMap allowed on ARM64 only")

    arm_images = frozen_images(arm)
    amd_images = frozen_images(amd)
    if ((SUPERMAP in arm_images) != (arm_supermap == "true")
            or SUPERMAP in amd_images or arm_images.keys() - {SUPERMAP} != amd_images.keys()):
        raise ValueError("Native releases differ in selected services or metrics sources")

    images = {}
    for name, image in arm_images.items():
        images[name] = {"arm64": image}
        if name in amd_images:
            images[name]["amd64"] = amd_images[name]
    release = {"schema": SCHEMA, "commit": arm["source_commit"], "version": arm["version"],
               "selection": arm["selection"], "images": images}
    release["id"] = release_id(release)
    return release


def read_release(path):
    release = read_json(path)
    if release["schema"] != SCHEMA or release["id"] != release_id(release):
        raise ValueError("K3s release identity does not match the manifest")
    return release


def image_ref(release, name):
    return f"{IMAGE_HOST}/{name}:{release['id']}"


def release_label(release):
    return "addp.io/release-" + release["id"][:48]


def native_arch():
    arch = {"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64"}.get(os.uname().machine)
    if os.uname().sysname != "Linux" or arch not in ARCHITECTURES:
        raise ValueError("Run on a native ARM64 or AMD64 Linux host")
    return arch


def images_for_arch(release, arch):
    return {image_ref(release, name): builds[arch]["docker_id"]
            for name, builds in release["images"].items() if arch in builds}


def inspect_docker_images(identities, arch):
    for reference, expected in identities.items():
        response = subprocess.check_output(["docker", "image", "inspect", reference])
        image, = json.loads(response)
        if image["Id"] != expected or image["Os"] != "linux" or image["Architecture"] != arch:
            raise ValueError(f"Docker image identity or architecture differs: {reference}")


def archive_config_digests(path, arch, expected_images):
    identities = {}
    with tarfile.open(path, "r:") as archive:
        manifest = json.load(archive.extractfile("manifest.json"))
        for entry in manifest:
            config = archive.extractfile(entry["Config"]).read()
            platform = json.loads(config)
            if platform["os"] != "linux" or platform["architecture"] != arch:
                raise ValueError(f"Docker archive contains a non-native image: {entry['RepoTags']}")
            digest = "sha256:" + hashlib.sha256(config).hexdigest()
            for image in entry["RepoTags"]:
                if image in identities:
                    raise ValueError(f"Docker archive contains a duplicate image reference: {image}")
                identities[image] = digest
    if identities.keys() != expected_images.keys():
        raise ValueError("Docker archive does not contain exactly the release image references")
    return identities


def disruption_budget(name):
    return {"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": {"name": name},
            "spec": {"minAvailable": 1, "selector": {"matchLabels": {"app.kubernetes.io/name": name}}}}


def write_backend_profiles(release, directory):
    """Opt-in only. Keep site-specific images, placement and HTTP probe endpoints."""
    for name in ("quality-backend", "security-backend", "model-backend", "standard-backend", "graph-backend"):
        if "platform/" + name not in release["images"]:
            continue
        patch = {"spec": {
            "replicas": 2, "minReadySeconds": 15,
            "strategy": {"type": "RollingUpdate", "rollingUpdate": {"maxUnavailable": 0, "maxSurge": 1}},
            "template": {"spec": {"containers": [{
                "name": name, "readinessProbe": {"timeoutSeconds": 3},
                "lifecycle": {"preStop": {"sleep": {"seconds": 10}}},
            }]}},
        }}
        (directory / f"k3s-{name}-deployment-patch.json").write_text(json_text(patch))
        (directory / f"k3s-{name}-pdb.json").write_text(json_text(disruption_budget(name)))


def write_worker_profiles(release, directory, preferred_node=None):
    """Ship opt-in HPA, PDB and rollout settings only for delivered bounded Workers."""
    for worker in ("meta-worker", "transfer-bounded-worker", "quality-worker", "security-worker"):
        if "platform/" + worker not in release["images"]:
            continue
        labels = {"app.kubernetes.io/name": worker}
        container = {"name": worker, "resources": {"requests": {"cpu": "250m", "memory": "256Mi"}}}
        # The worker renews this container-local file only after an eligible poll.
        # A stalled reporter or a backwards clock change must fail closed.
        container["env"] = [{"name": "ADDP_WORKER_READINESS", "value": "1"}]
        container["readinessProbe"] = {
            "exec": {"command": ["sh", "-ec",
                'f=/tmp/addp-worker-claim-ready; test -f "$f" && test ! -L "$f" || exit 1; '
                'stamp=$(stat -c %Y "$f"); age=$(( $(date +%s) - stamp )); '
                'test "$age" -ge 0 && test "$age" -lt 15']},
            "periodSeconds": 3, "timeoutSeconds": 2, "failureThreshold": 1,
        }
        pod = {"containers": [container]}
        hostname = "kubernetes.io/hostname"
        if preferred_node is not None:
            # Remove only our hostname spread rule on upgrade. A soft spread can
            # otherwise outweigh the database-local node, even at weight 100.
            pod["topologySpreadConstraints"] = [{"topologyKey": hostname, "$patch": "delete"}]
            pod["affinity"] = {"nodeAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": [{
                "weight": 100, "preference": {"matchExpressions": [
                    {"key": hostname, "operator": "In", "values": [preferred_node]}]},
            }]}}
        else:
            # Clear an earlier hard spread's minDomains when applying the strategic patch.
            pod["topologySpreadConstraints"] = [{
                "topologyKey": hostname, "maxSkew": 1, "minDomains": None,
                "whenUnsatisfiable": "ScheduleAnyway", "matchLabelKeys": ["pod-template-hash"],
                "labelSelector": {"matchLabels": labels},
            }]
        patch = {"spec": {
            # Allow registration and heartbeats to overlap the old process before handoff.
            "minReadySeconds": 50,
            "strategy": {"type": "RollingUpdate", "rollingUpdate": {"maxUnavailable": 0, "maxSurge": 1}},
            "template": {"spec": pod},
        }}
        metrics = [{"type": "ContainerResource", "containerResource": {
            "name": resource, "container": worker,
            "target": {"type": "Utilization", "averageUtilization": utilization},
        }} for resource, utilization in (("cpu", 70), ("memory", 80))]
        hpa = {"apiVersion": "autoscaling/v2", "kind": "HorizontalPodAutoscaler",
               "metadata": {"name": worker}, "spec": {
                   "scaleTargetRef": {"apiVersion": "apps/v1", "kind": "Deployment", "name": worker},
                   "minReplicas": 1, "maxReplicas": 6, "metrics": metrics,
                   "behavior": {"scaleDown": {"stabilizationWindowSeconds": 300}},
               }}
        pdb = disruption_budget(worker)
        (directory / f"k3s-{worker}-deployment-patch.json").write_text(json_text(patch))
        (directory / f"k3s-{worker}-autoscaling.json").write_text(
            json_text({"apiVersion": "v1", "kind": "List", "items": [hpa, pdb]}))


def worker_hostname(value):
    if not re.fullmatch(r"[a-zA-Z0-9](?:[a-zA-Z0-9._-]{0,61}[a-zA-Z0-9])?", value):
        raise argparse.ArgumentTypeError("Expected a single kubernetes.io/hostname label value")
    return value


def export_bundle(release, output, preferred_node=None):
    arch = native_arch()
    identities = images_for_arch(release, arch)
    inspect_docker_images({config: config for config in identities.values()}, arch)
    if output.exists():
        raise ValueError(f"Bundle destination already exists: {output}")
    with tempfile.TemporaryDirectory(dir=output.parent, prefix=".k3s-release-") as staging:
        bundle = Path(staging) / arch
        bundle.mkdir(mode=0o700)
        for image, config in identities.items():
            subprocess.run(["docker", "tag", config, image], check=True)
        tar_path = bundle / "images.tar"
        subprocess.run(["docker", "save", "--platform", f"linux/{arch}",
                        "-o", str(tar_path), *sorted(identities)], check=True)
        config_digests = archive_config_digests(tar_path, arch, identities)
        (bundle / "config-digests.json").write_text(json_text(config_digests))
        subprocess.run(["gzip", "-1", str(tar_path)], check=True)
        (bundle / "release.json").write_text(json_text(release))
        (bundle / "architecture").write_text(arch + "\n")
        script = Path(__file__).resolve()
        shutil.copy2(script.with_name("k3s-worker-metrics.py"), bundle)
        shutil.copy2(script, bundle / script.name)
        shutil.copy2(script.with_suffix(".md"), bundle / "README.md")
        write_worker_profiles(release, bundle, preferred_node)
        write_backend_profiles(release, bundle)
        with (bundle / "SHA256SUMS").open("x") as sums:
            for path in sorted(p for p in bundle.iterdir() if p.name != "SHA256SUMS"):
                sums.write(f"{sha256_file(path)}  {path.name}\n")
        bundle.rename(output)
    print(f"Exported {len(identities)} image references for linux/{arch}: {output}")


def load_node(bundle):
    arch = native_arch()
    if os.geteuid() != 0 or (bundle / "architecture").read_text().strip() != arch:
        raise ValueError("Run load-node as root on the K3s Linux node matching the bundle")
    subprocess.run(["sha256sum", "--check", "--strict", "--quiet", "SHA256SUMS"], cwd=bundle, check=True)
    release = read_release(bundle / "release.json")
    identities = read_json(bundle / "config-digests.json")
    if (identities.keys() != images_for_arch(release, arch).keys()
            or any(not DIGEST.fullmatch(digest) for digest in identities.values())):
        raise ValueError("Image configuration digests do not cover the native release images")
    subprocess.run(["k3s", "ctr", "-n", "k8s.io", "images", "import",
                    "--platform", f"linux/{arch}", str((bundle / IMAGE_ARCHIVE).resolve())],
                   stdout=subprocess.DEVNULL, check=True)
    for reference, config in identities.items():
        result = json.loads(subprocess.check_output(["k3s", "crictl", "inspecti", reference]))
        if result["status"]["id"] != config:
            raise ValueError(f"Imported image configuration digest differs: {reference}")
    print(f"Verified {len(identities)} image references for linux/{arch}")
    print(f"{release_label(release)}=ready")


def render(release, workloads):
    if workloads["kind"] != "List" or workloads["apiVersion"] != "v1":
        raise ValueError("Expected a v1 Kubernetes JSON List")
    for workload in workloads["items"]:
        kind = workload["kind"]
        if kind not in POD_SPEC_PATH:
            continue
        pod = workload
        for field in POD_SPEC_PATH[kind]:
            pod = pod[field]
        if "nodeName" in pod:
            raise ValueError("Use scheduling constraints rather than assigning nodeName")
        arches = set(ARCHITECTURES)
        for container in [*pod["containers"], *pod.get("initContainers", [])]:
            reference = container["image"]
            name = reference.removeprefix(PLACEHOLDER)
            if name == reference or name not in release["images"]:
                raise ValueError(f"Container image is not in this ADDP release: {reference}")
            arches.intersection_update(release["images"][name])
            container.update(image=image_ref(release, name), imagePullPolicy="Never")
        selector = pod.setdefault("nodeSelector", {})
        desired_arch = selector.get("kubernetes.io/arch")
        if desired_arch:
            arches.intersection_update((desired_arch,))
        if not arches:
            raise ValueError(f"No compatible architecture for {workload['metadata']['name']}")
        if len(arches) == 1:
            selector["kubernetes.io/arch"], = arches
        selector[release_label(release)] = "ready"
    return workloads


def check_business_volume(storage, namespace, name, path, node):
    claim = storage["PersistentVolumeClaim", namespace, name]
    volume = storage["PersistentVolume", "", claim["spec"]["volumeName"]]
    spec = volume["spec"]
    ref = spec["claimRef"]
    affinity = {"required": {"nodeSelectorTerms": [{"matchExpressions": [
        {"key": "kubernetes.io/hostname", "operator": "In", "values": [node]}
    ]}]}}
    if (any(obj["status"]["phase"] != "Bound" or obj["metadata"].get("deletionTimestamp")
            for obj in (claim, volume))
            or (ref["namespace"], ref["name"], ref["uid"]) != (namespace, name, claim["metadata"]["uid"])
            or spec["storageClassName"] != "local-path" or not path or spec["local"]["path"] != path
            or spec["nodeAffinity"] != affinity):
        raise ValueError(f"Unexpected business volume binding: {name}")


def falkor_reader(pod, container):
    # The ACL itself stays in the existing site Secret, never in the release.
    option = '--requirepass "$REDISCLI_AUTH"'
    acl = "--aclfile /addp-native-acl/users.acl"
    command, = container["args"]
    if (command.count(option) + command.count(acl) != 1
            or command.count("--aclfile") != command.count(acl)
            or command.count("--requirepass") != command.count(option)):
        raise ValueError("Unexpected FalkorDB authentication arguments")
    container["args"] = [command.replace(option, acl)]
    for entries, expected in (
        (pod["volumes"], {"name": "reader-acl", "secret": {"secretName": "falkordb-native-acl", "defaultMode": 292}}),
        (container["volumeMounts"], {"name": "reader-acl", "mountPath": "/addp-native-acl", "readOnly": True}),
    ):
        matches = [v for v in entries if v["name"] == "reader-acl" or v.get("mountPath") == "/addp-native-acl"]
        if not matches:
            entries.append(expected)
        elif matches != [expected]:
            raise ValueError("Conflicting FalkorDB reader ACL")


def render_business(workloads, directory, bindings, namespace):
    """Replay the site's verified move without creating storage or changing live objects."""
    state = read_json(directory / "business-state.json")
    storage = {}
    for item in bindings["items"]:
        meta = item["metadata"]
        key = item["kind"], meta.get("namespace", ""), meta["name"]
        if key in storage:
            raise ValueError("Duplicate storage identity")
        storage[key] = item
    seen = set()
    if workloads["kind"] != "List" or workloads["apiVersion"] != "v1" or not workloads["items"]:
        raise ValueError("Expected a nonempty v1 List of business Deployments")
    for obj in workloads["items"]:
        meta = obj["metadata"]
        name = meta["name"]
        if (obj["kind"] != "Deployment" or obj["apiVersion"] != "apps/v1" or not namespace
                or meta["namespace"] != namespace or not SERVICE.fullmatch(name) or name in seen):
            raise ValueError("Unexpected or duplicate business Deployment")
        seen.add(name)
        spec = obj["spec"]
        pod = spec["template"]["spec"]
        container, = pod["containers"]
        if (spec.get("replicas", 1) != 1 or spec["strategy"]["type"] != "Recreate"
                or "nodeName" in pod or container["name"] != name):
            raise ValueError(f"Unexpected business template: {name}")
        saved = state[name]
        node = saved["node"]
        selector = pod.get("nodeSelector", {})
        if not node or selector.get("kubernetes.io/hostname", node) != node:
            raise ValueError(f"Conflicting business placement: {name}")
        stateless = name in {"spark-master", "spark-worker-1", "spark-worker-2", "tidb"}
        record = read_json(directory / (name + ("-placement.json" if stateless else ".json")))
        original = record["image"]
        image = saved["image"]
        digest = original.split("@sha256:")[-1] if "@sha256:" in original else original.rsplit(":", 1)[-1]
        if (not DIGEST.fullmatch("sha256:" + digest)
                or image != (original if stateless else record["newimage"])
                or (not stateless and not (image.startswith(IMAGE_HOST + "/site/") and image.endswith(":" + digest)))
                or container["image"] not in (original, image)):
            raise ValueError(f"Unverified business image: {name}")
        container["image"] = image
        volumes = {i: v["persistentVolumeClaim"] for i, v in enumerate(pod.get("volumes", []))
                   if "persistentVolumeClaim" in v}
        if stateless:
            if volumes or saved["claims"]:
                raise ValueError(f"Unexpected stateful mount: {name}")
            pod.setdefault("nodeSelector", {})["kubernetes.io/hostname"] = node
            if name == "tidb" and pod.get("affinity"):
                if pod["affinity"] != record["affinity"]:
                    raise ValueError("Unexpected TiDB affinity")
                del pod["affinity"]
            if name == "spark-master":
                if pod.get("hostname") != name:
                    raise ValueError("Spark master hostname must resolve locally")
                env = container.setdefault("env", [])
                if any(v.get("value") not in ("0.0.0.0", name) for v in env if v["name"] == "SPARK_MASTER_HOST"):
                    raise ValueError("Unexpected Spark master advertisement")
                env[:] = [v for v in env if v["name"] != "SPARK_MASTER_HOST"]
                env.append({"name": "SPARK_MASTER_HOST", "value": name})
            continue
        moves = record["volumes"]
        if (not moves or len(set(saved["claims"])) != len(moves)
                or sorted(volumes) != sorted(m["i"] for m in moves)
                or [m["new"] for m in moves] != saved["claims"]):
            raise ValueError(f"Business volume set changed: {name}")
        for move in moves:
            claim = volumes[move["i"]]
            new = move["new"]
            if move["orig"] == new or claim["claimName"] not in (move["orig"], new):
                raise ValueError(f"Unexpected source claim: {name}")
            check_business_volume(storage, namespace, new, move["dest"], node)
            claim["claimName"] = new
        if name == "falkordb":
            falkor_reader(pod, container)
    return workloads


WORKER_QUEUES = {
    "meta-worker": ("meta", "scan", """NOT EXISTS (
       SELECT 1 FROM common.task_executions basic
       WHERE basic.execution_id = (q.execution_config->>'production_basic_execution_id')
         AND basic.tenant_id = q.tenant_id AND basic.module = 'meta'
         AND basic.task_type = 'scan' AND basic.status IN ('pending', 'running'))"""),
    "quality-worker": ("quality", "quality_plan", """(
       (q.source = 'quality' AND q.execution_authorization_id IS NOT NULL)
       OR q.source = 'orchestrator')"""),
    "security-worker": ("security", "sensitive_data_discovery", "q.source = 'security'"),
    "transfer-bounded-worker": ("transfer", "sync", """(
       ((q.execution_config->'object_source') IS NULL AND
        (q.source <> 'manager' OR q.source_task_id IS NOT NULL OR (q.execution_config->'filegdb_source') IS NULL))
       OR (q.execution_authorization_id IS NOT NULL AND q.authorization_expires_at IS NOT NULL))"""),
}


def backlog_query(worker):
    # Count candidates only. Locks, final admission and leases remain with the owner.
    module, task_type, eligible = WORKER_QUEUES[worker]
    view = worker.removesuffix("-worker").replace("-", "_") + "_pending"
    return f"""CREATE VIEW worker_metrics.{view} AS
SELECT count(*) AS addp_worker_pending
FROM common.task_executions q
WHERE q.execution_boundary = 'bounded' AND q.status = 'pending'
  AND q.module = '{module}' AND q.task_type = '{task_type}'
  AND {eligible};
"""


def with_backlog(profile, worker, target):
    """Add a namespaced external metric to the shipped HPA without replacing resource metrics."""
    if worker not in WORKER_QUEUES or type(target) is not int or not 1 <= target <= 2147483647:
        raise ValueError("Expected a bounded worker and a positive per-replica integer target")
    hpa, pdb = profile["items"]
    spec = hpa["spec"]
    if (profile.get("kind") != "List" or hpa.get("apiVersion") != "autoscaling/v2"
            or hpa.get("kind") != "HorizontalPodAutoscaler" or pdb.get("kind") != "PodDisruptionBudget"
            or hpa["metadata"]["name"] != worker or pdb["metadata"]["name"] != worker
            or spec["scaleTargetRef"] != {"apiVersion": "apps/v1", "kind": "Deployment", "name": worker}):
        raise ValueError("Mismatched worker autoscaling profile")
    metrics = spec["metrics"]
    if (len(metrics) != 2 or any(m["type"] != "ContainerResource"
            or m["containerResource"]["container"] != worker for m in metrics)
            or {m["containerResource"]["name"] for m in metrics} != {"cpu", "memory"}):
        raise ValueError("Expected original worker CPU and memory metrics")
    metrics.append({"type": "External", "external": {
        "metric": {"name": "addp_worker_pending", "selector": {"matchLabels": {"worker": worker}}},
        "target": {"type": "AverageValue", "averageValue": str(target)},
    }})
    return profile


def worker_metrics(release, namespace, ca):
    """Prepare namespaced objects separately from the cluster-wide, create-only registration."""
    if not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", namespace):
        raise ValueError("Expected a namespace name")
    ssl.create_default_context(ssl.Purpose.SERVER_AUTH, cadata=ca)
    name = "addp-worker-metrics"
    meta = {"name": name, "namespace": namespace}
    labels = {"app.kubernetes.io/name": name}
    script = Path(__file__).with_name("k3s-worker-metrics.py").read_text()
    config = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta, "data": {"adapter.py": script}}
    container = {
        "name": name, "image": PLACEHOLDER + "infra/postgres", "command": ["python3", "-B", "/app/adapter.py"],
        "env": [{"name": "PGSERVICEFILE", "value": "/etc/backlog/pg_service.conf"}],
        "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                            "capabilities": {"drop": ["ALL"]}},
        "volumeMounts": [{"name": "app", "mountPath": "/app", "readOnly": True},
                         {"name": "config", "mountPath": "/etc/backlog", "readOnly": True}],
        "readinessProbe": {"tcpSocket": {"port": 8443}},
        "resources": {"requests": {"cpu": "25m", "memory": "32Mi"}, "limits": {"cpu": "250m", "memory": "180Mi"}},
    }
    pod = {
        "automountServiceAccountToken": False, "containers": [container],
        "securityContext": {"runAsNonRoot": True, "runAsUser": 65534, "fsGroup": 65534,
                            "seccompProfile": {"type": "RuntimeDefault"}},
        "volumes": [{"name": "app", "configMap": {"name": name}},
                    {"name": "config", "secret": {"secretName": name, "defaultMode": 0o440}}],
    }
    template = {"metadata": {"labels": labels, "annotations": {
        "addp.io/adapter-sha256": hashlib.sha256(script.encode()).hexdigest()}}, "spec": pod}
    deployment = {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta,
                  "spec": {"replicas": 1, "selector": {"matchLabels": labels}, "template": template}}
    service = {"apiVersion": "v1", "kind": "Service", "metadata": meta,
               "spec": {"selector": labels, "ports": [{"port": 443, "targetPort": 8443}]}}
    api = {
        "apiVersion": "apiregistration.k8s.io/v1", "kind": "APIService",
        "metadata": {"name": "v1beta1.external.metrics.k8s.io"},
        "spec": {"group": "external.metrics.k8s.io", "version": "v1beta1",
                 "groupPriorityMinimum": 100, "versionPriority": 100,
                 "caBundle": base64.b64encode(ca.encode()).decode(), "service": {**meta, "port": 443}},
    }
    return render(release, {"apiVersion": "v1", "kind": "List", "items": [config, deployment, service]}), api


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    pair_action = actions.add_parser("pair")
    for arch in ARCHITECTURES:
        pair_action.add_argument("--" + arch, required=True, type=Path)
    pack_action = actions.add_parser("export")
    pack_action.add_argument("--release", required=True, type=Path)
    pack_action.add_argument("--output", required=True, type=Path)
    pack_action.add_argument("--worker-preferred-node", type=worker_hostname,
                             help="Prefer this hostname for bounded Workers instead of spreading across hosts")
    load_action = actions.add_parser("load-node")
    load_action.add_argument("--bundle", required=True, type=Path)
    render_action = actions.add_parser("render")
    render_action.add_argument("--release", required=True, type=Path)
    render_action.add_argument("--workloads", required=True, type=Path)
    business = actions.add_parser("render-business", help="Replay verified business volume and node placement")
    business.add_argument("--workloads", required=True, type=Path)
    business.add_argument("--verified", required=True, type=Path)
    business.add_argument("--bindings", required=True, type=Path)
    business.add_argument("--namespace", required=True)
    provider = actions.add_parser("worker-metrics", help="Render a PostgreSQL queue adapter and API registration")
    provider.add_argument("--bundle", required=True, type=Path)
    provider.add_argument("--namespace", required=True)
    provider.add_argument("--ca", required=True, type=Path)
    provider.add_argument("--output", required=True, type=Path)
    backlog = actions.add_parser("worker-backlog", help="Prepare queue-aware HPA from a frozen worker profile")
    backlog.add_argument("--bundle", required=True, type=Path)
    backlog.add_argument("--worker", required=True, choices=WORKER_QUEUES)
    backlog.add_argument("--pending-per-replica", required=True, type=int)
    backlog.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    try:
        if args.action == "worker-metrics":
            release = read_release(args.bundle / "release.json")
            objects, api = worker_metrics(release, args.namespace, args.ca.read_text())
            args.output.mkdir(mode=0o700)
            (args.output / "adapter.json").write_text(json_text(objects))
            (args.output / "registration.json").write_text(json_text(api))
        elif args.action == "worker-backlog":
            worker = args.worker
            release = read_release(args.bundle / "release.json")
            if "platform/" + worker not in release["images"]:
                raise ValueError(f"Worker absent from release: {worker}")
            profile = read_json(args.bundle / f"k3s-{worker}-autoscaling.json")
            result = with_backlog(profile, worker, args.pending_per_replica)
            args.output.mkdir(mode=0o700)
            (args.output / "pending.sql").write_text(backlog_query(worker))
            (args.output / "autoscaling.json").write_text(json_text(result))
        elif args.action == "render-business":
            print(json_text(render_business(read_json(args.workloads), args.verified,
                                            read_json(args.bindings), args.namespace)), end="")
        elif args.action == "pair":
            print(json_text(pair(args.arm64, args.amd64)), end="")
        elif args.action == "export":
            export_bundle(read_release(args.release), args.output.resolve(), args.worker_preferred_node)
        elif args.action == "load-node":
            load_node(args.bundle)
        else:
            print(json_text(render(read_release(args.release), read_json(args.workloads))), end="")
    except (OSError, ValueError, KeyError, TypeError, tarfile.TarError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"K3s release {args.action} failed: {error}\n")


if __name__ == "__main__":
    main()
