import argparse
import copy
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import os
import subprocess
import sys
import time
import tarfile
import tempfile
import unittest


SPEC = importlib.util.spec_from_file_location(
    "k3s_release", Path(__file__).resolve().parents[1] / "prod" / "k3s-release.py"
)
RELEASE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(RELEASE)
METRICS_SPEC = importlib.util.spec_from_file_location(
    "k3s_worker_metrics", Path(RELEASE.__file__).with_name("k3s-worker-metrics.py")
)
METRICS = importlib.util.module_from_spec(METRICS_SPEC)
METRICS_SPEC.loader.exec_module(METRICS)


def frozen(arch):
    projects = {
        "infra": {"postgres": f"registry.local/postgres-{arch}@sha256:" + "a" * 64},
        "platform": {"gateway": "registry.local/gateway@sha256:" + "b" * 64},
        "runtimes": {"python-workflow": "registry.local/python@sha256:" + "c" * 64},
    }
    if arch == "arm64":
        projects["runtimes"]["supermap-workflow-engine"] = "registry.local/supermap@sha256:" + "d" * 64
    metrics = "registry.local/redis-metrics@sha256:" + "e" * 64
    config = "1" if arch == "arm64" else "2"
    return {
        "schema": "addp.compose-release/v1", "source_commit": "3" * 40,
        "version": "example", "platform": f"linux/{arch}", "inputs": {"compose": "4" * 64},
        "selection": {RELEASE.SUPERMAP_OPTION: "true" if arch == "arm64" else "false",
                      "ADDP_REDIS_METRICS_ENABLED": "true"},
        "projects": projects, "sources": {"addp-redis-metrics:" + "5" * 64: metrics},
        "image_ids": {reference: "sha256:" + config * 64
                      for reference in [metrics, *(ref for p in projects.values() for ref in p.values())]},
    }


def deployment(*images):
    containers = [{"name": f"container-{index}", "image": RELEASE.PLACEHOLDER + image}
                  for index, image in enumerate(images)]
    return {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "test"},
            "spec": {"template": {"spec": {"containers": containers[:1], "initContainers": containers[1:]}}}}


class K3sReleaseTest(unittest.TestCase):
    def setUp(self):
        self.arm = frozen("arm64")
        self.amd = frozen("amd64")

    def pair(self):
        with tempfile.TemporaryDirectory() as temp:
            arm, amd = Path(temp) / "arm64.json", Path(temp) / "amd64.json"
            arm.write_text(json.dumps(self.arm))
            amd.write_text(json.dumps(self.amd))
            return RELEASE.pair(arm, amd)

    def test_both_native_archives_bind_same_release_reference(self):
        release = self.pair()
        arm = RELEASE.images_for_arch(release, "arm64")
        amd = RELEASE.images_for_arch(release, "amd64")
        gateway = RELEASE.image_ref(release, "platform/gateway")
        self.assertEqual(arm[gateway], "sha256:" + "1" * 64)
        self.assertEqual(amd[gateway], "sha256:" + "2" * 64)
        self.assertEqual(arm.keys() - amd.keys(), {RELEASE.image_ref(release, RELEASE.SUPERMAP)})
        self.assertEqual(arm.keys() & amd.keys(), {
            RELEASE.image_ref(release, item) for item in
            ("infra/postgres", "platform/gateway", "runtimes/python-workflow", "sources/addp-redis-metrics")
        })
        self.assertNotEqual(release["images"]["infra/postgres"]["arm64"]["source"],
                            release["images"]["infra/postgres"]["amd64"]["source"])

    def test_ref_is_bound_to_both_architectures_immutable_image_ids(self):
        first = self.pair()
        gateway = self.amd["projects"]["platform"]["gateway"]
        self.amd["image_ids"][gateway] = "sha256:" + "3" * 64
        second = self.pair()
        self.assertNotEqual(first["id"], second["id"])
        self.assertNotEqual(RELEASE.image_ref(first, "platform/gateway"),
                            RELEASE.image_ref(second, "platform/gateway"))
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "release.json"
            second["id"] = first["id"]
            path.write_text(json.dumps(second))
            with self.assertRaisesRegex(ValueError, "identity"):
                RELEASE.read_release(path)

    def test_runtime_config_is_derived_from_archive_not_docker_index_id(self):
        release = self.pair()
        reference = RELEASE.image_ref(release, "platform/gateway")
        expected = {reference: release["images"]["platform/gateway"]["arm64"]["docker_id"]}
        config = b'{"architecture":"arm64","os":"linux"}'
        digest = "sha256:" + hashlib.sha256(config).hexdigest()
        self.assertNotEqual(expected[reference], digest)
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "images.tar"
            manifest = [{"Config": "blobs/sha256/" + digest[7:], "RepoTags": [reference]}]
            with tarfile.open(path, "w") as archive:
                for name, content in ((manifest[0]["Config"], config),
                                      ("manifest.json", json.dumps(manifest).encode())):
                    entry = tarfile.TarInfo(name)
                    entry.size = len(content)
                    archive.addfile(entry, io.BytesIO(content))
            self.assertEqual(RELEASE.archive_config_digests(path, "arm64", expected), {reference: digest})
            with self.assertRaisesRegex(ValueError, "non-native"):
                RELEASE.archive_config_digests(path, "amd64", expected)
            with self.assertRaisesRegex(ValueError, "exactly"):
                RELEASE.archive_config_digests(path, "arm64", {"unexpected": digest})

    def test_pair_rejects_source_option_and_inventory_mismatch(self):
        amd = copy.deepcopy(self.amd)
        self.amd["source_commit"] = "6" * 40
        with self.assertRaisesRegex(ValueError, "source_commit"):
            self.pair()
        self.amd = copy.deepcopy(amd)
        self.amd["selection"]["ADDP_REDIS_METRICS_ENABLED"] = "false"
        with self.assertRaisesRegex(ValueError, "same options"):
            self.pair()
        self.amd = copy.deepcopy(amd)
        self.amd["sources"].clear()
        with self.assertRaisesRegex(ValueError, "metrics sources"):
            self.pair()

    def test_supermap_omission_on_both_architectures_is_explicit(self):
        del self.arm["projects"]["runtimes"]["supermap-workflow-engine"]
        with self.assertRaisesRegex(ValueError, "selected services"):
            self.pair()
        self.arm["selection"][RELEASE.SUPERMAP_OPTION] = "false"
        self.assertNotIn(RELEASE.SUPERMAP, self.pair()["images"])

    def test_render_uses_release_label_without_arch_or_node_for_shared_service(self):
        release = self.pair()
        template = deployment("platform/gateway")
        data = {"apiVersion": "v1", "kind": "List", "items": [template]}
        RELEASE.render(release, data)
        pod = template["spec"]["template"]["spec"]
        self.assertEqual(pod["nodeSelector"], {RELEASE.release_label(release): "ready"})
        self.assertEqual(pod["containers"][0]["image"], RELEASE.image_ref(release, "platform/gateway"))
        self.assertEqual(pod["containers"][0]["imagePullPolicy"], "Never")

    def test_render_checks_init_container_architecture_and_wrong_node_constraint(self):
        release = self.pair()
        template = deployment("platform/gateway", RELEASE.SUPERMAP)
        data = {"apiVersion": "v1", "kind": "List", "items": [template]}
        RELEASE.render(release, data)
        self.assertEqual(template["spec"]["template"]["spec"]["nodeSelector"]["kubernetes.io/arch"], "arm64")
        incompatible = deployment(RELEASE.SUPERMAP)
        pod = incompatible["spec"]["template"]["spec"]
        pod["nodeSelector"] = {"kubernetes.io/arch": "amd64"}
        data["items"] = [incompatible]
        with self.assertRaisesRegex(ValueError, "No compatible architecture"):
            RELEASE.render(release, data)

    def test_opt_in_backend_rollout_only_for_shipped_reviewed_services(self):
        for name in ("quality-backend", "security-backend", "model-backend", "standard-backend", "graph-backend"):
            with self.subTest(name=name), tempfile.TemporaryDirectory() as temp:
                directory = Path(temp)
                release = self.pair()
                for key in ("platform/" + name, "platform/manager-backend", "infra/quality-backend"):
                    release["images"][key] = release["images"]["platform/gateway"]
                RELEASE.write_backend_profiles(release, directory)
                rollout = directory / f"k3s-{name}-deployment-patch.json"
                budget = directory / f"k3s-{name}-pdb.json"
                self.assertEqual(set(directory.iterdir()), {rollout, budget})
                spec = json.loads(rollout.read_text())["spec"]
                self.assertEqual((spec["replicas"], spec["minReadySeconds"]), (2, 15))
                self.assertEqual(spec["strategy"], {"type": "RollingUpdate",
                                                   "rollingUpdate": {"maxUnavailable": 0, "maxSurge": 1}})
                pod = spec["template"]["spec"]
                self.assertEqual(set(pod), {"containers"})
                container, = pod["containers"]
                self.assertEqual(container["name"], name)
                self.assertNotIn("image", container)
                self.assertEqual(container["readinessProbe"], {"timeoutSeconds": 3})
                self.assertEqual(container["lifecycle"]["preStop"], {"sleep": {"seconds": 10}})
                pdb = json.loads(budget.read_text())
                self.assertEqual(pdb["metadata"]["name"], name)
                self.assertEqual(pdb["spec"], {"minAvailable": 1,
                                               "selector": {"matchLabels": {"app.kubernetes.io/name": name}}})

    def test_backlog_profile_preserves_resources_and_uses_per_worker_average(self):
        for worker in RELEASE.WORKER_QUEUES:
            with self.subTest(worker=worker), tempfile.TemporaryDirectory() as temp:
                directory = Path(temp)
                release = self.pair()
                release["images"]["platform/" + worker] = release["images"]["platform/gateway"]
                release["id"] = RELEASE.release_id(release)
                (directory / "release.json").write_text(json.dumps(release))
                RELEASE.write_worker_profiles(release, directory)
                path = directory / f"k3s-{worker}-autoscaling.json"
                original = json.loads(path.read_text())
                output = directory / "result"
                command = [sys.executable, RELEASE.__file__, "worker-backlog", "--bundle", temp,
                           "--worker", worker, "--pending-per-replica", "13", "--output", str(output)]
                subprocess.run(command, check=True)
                result = json.loads((output / "autoscaling.json").read_text())
                metric = result["items"][0]["spec"]["metrics"].pop()
                self.assertEqual(result, original)
                self.assertEqual(metric, {"type": "External", "external": {
                    "metric": {"name": METRICS.METRIC, "selector": {"matchLabels": {"worker": worker}}},
                    "target": {"type": "AverageValue", "averageValue": "13"}}})
                self.assertTrue((output / "pending.sql").read_text().startswith(
                    f"CREATE VIEW worker_metrics.{METRICS.VIEWS[worker]} AS\n"))
                self.assertEqual(json.loads(path.read_text()), original)
                for target in (0, -1, True, 2**31):
                    with self.assertRaises(ValueError):
                        RELEASE.with_backlog(original, worker, target)
                original["items"][0]["spec"]["metrics"].pop()
                with self.assertRaises(ValueError):
                    RELEASE.with_backlog(original, worker, 1)

    def test_worker_metrics_reuses_frozen_image_and_separates_cluster_registration(self):
        import base64
        import ssl

        from unittest.mock import patch

        release = self.pair()
        ca = "site-test-ca"
        with patch.object(ssl, "create_default_context") as trust:
            objects, registration = RELEASE.worker_metrics(release, "queue-observer", ca)
            trust.assert_called_once_with(ssl.Purpose.SERVER_AUTH, cadata=ca)
        config, deployment, service = objects["items"]
        self.assertEqual(config["data"]["adapter.py"], Path(METRICS.__file__).read_text())
        self.assertEqual(registration["spec"]["service"], {**service["metadata"], "port": 443})
        self.assertEqual(base64.b64decode(registration["spec"]["caBundle"]).decode(), ca)
        self.assertNotIn("insecureSkipTLSVerify", registration["spec"])
        pod = deployment["spec"]["template"]["spec"]
        self.assertFalse(pod["automountServiceAccountToken"])
        container, = pod["containers"]
        self.assertEqual(container["image"], RELEASE.image_ref(release, "infra/postgres"))
        self.assertEqual(container["imagePullPolicy"], "Never")
        self.assertEqual(pod["nodeSelector"][RELEASE.release_label(release)], "ready")
        with self.assertRaises(ssl.SSLError):
            RELEASE.worker_metrics(release, "queue-observer", "invalid")
        del release["images"]["infra/postgres"]
        with patch.object(ssl, "create_default_context"), self.assertRaisesRegex(ValueError, "not in this ADDP release"):
            RELEASE.worker_metrics(release, "queue-observer", ca)

    def test_pending_queries_filter_candidates(self):
        import sqlite3
        from contextlib import closing

        with closing(sqlite3.connect(":memory:")) as db:
            db.execute("ATTACH ':memory:' AS common")
            db.execute("""CREATE TABLE common.task_executions(
                module, task_type, source, status, execution_boundary, tenant_id, execution_id,
                execution_config, execution_authorization_id, authorization_expires_at, source_task_id)""")

            def add(module, kind, source=None, status="pending", boundary="bounded", tenant=1,
                    execution_id="x", config=None, grant=None, expiry=None, task=None):
                db.execute("INSERT INTO common.task_executions VALUES (?,?,?,?,?,?,?,?,?,?,?)",
                           (module, kind, source or module, status, boundary, tenant, execution_id,
                            json.dumps(config or {}), grant, expiry, task))

            def count(worker):
                select = RELEASE.backlog_query(worker).split(" AS\n", 1)[1]
                return db.execute(select).fetchone()[0]

            add("meta", "scan", execution_id="base", status="running")
            for tenant in (1, 2):
                add("meta", "scan", tenant=tenant, config={"production_basic_execution_id": "base"})
            self.assertEqual(count("meta-worker"), 1)
            db.execute("UPDATE common.task_executions SET status='success' WHERE execution_id='base'")
            self.assertEqual(count("meta-worker"), 2)
            add("transfer", "sync", boundary="continuous")
            add("transfer", "sync", config={"object_source": {}})
            add("transfer", "sync", config={"object_source": {}}, grant=1)
            add("transfer", "sync", config={"object_source": {}}, grant=1, expiry=1)
            add("transfer", "sync", source="manager", config={"filegdb_source": {}})
            add("transfer", "sync", source="manager", config={"filegdb_source": {}}, task=1)
            add("transfer", "sync")
            self.assertEqual(count("transfer-bounded-worker"), 3)
            add("quality", "quality_plan")
            add("quality", "quality_plan", grant=1)
            add("quality", "quality_plan", source="orchestrator")
            self.assertEqual(count("quality-worker"), 2)
            add("security", "sensitive_data_discovery")
            add("security", "sensitive_data_discovery", source="other")
            add("security", "sensitive_data_discovery", status="success")
            self.assertEqual(count("security-worker"), 1)

    def test_external_gauge_denies_cross_queue_and_never_invents_zero(self):
        from unittest.mock import patch

        routes = METRICS.validated_routes({"one": {"meta-worker": "meta-db"}})
        url = METRICS.BASE + "/namespaces/one/" + METRICS.METRIC
        users = [METRICS.CONTROLLER]
        match = url + "?labelSelector=worker%3Dmeta-worker"
        with patch.object(METRICS.subprocess, "check_output") as query:
            for path, identities in [(match, None), (match, ["ordinary"]), (match, users * 2),
                                     (match.replace("/one/", "/two/"), users), (url, users),
                                     (match.replace("meta-worker", "security-worker"), users),
                                     (match + "&labelSelector=worker%3Dmeta-worker", users)]:
                self.assertIn(METRICS.response(path, identities, routes)[0], (403, 404))
            query.assert_not_called()
            query.return_value = "0\n"
            code, data = METRICS.response(match, users, routes)
            self.assertEqual(code, 200)
            item, = data["items"]
            self.assertEqual(item["value"], "0")
            self.assertEqual(item["metricLabels"], {"worker": "meta-worker"})
            self.assertEqual(query.call_args.kwargs["env"]["PGSERVICE"], "meta-db")
            for result in ("", "-1", "0\n1"):
                query.return_value = result
                self.assertEqual(METRICS.response(match, users, routes)[0], 503)
            query.side_effect = subprocess.TimeoutExpired("psql", 4)
            self.assertEqual(METRICS.response(match, users, routes)[0], 503)
        with self.assertRaises(ValueError):
            METRICS.validated_routes({"one": {"meta-worker": "db"}, "two": {"meta-worker": "db"}})

    @unittest.skipUnless(sys.platform.startswith("linux"), "probe uses Linux container tools")
    def test_worker_probe_checks_container_local_marker_age(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            release = self.pair()
            release["images"]["platform/quality-worker"] = release["images"]["platform/gateway"]
            RELEASE.write_worker_profiles(release, directory)
            spec = json.loads((directory / "k3s-quality-worker-deployment-patch.json").read_text())["spec"]
            container, = spec["template"]["spec"]["containers"]
            command = container["readinessProbe"]["exec"]["command"]
            command[-1] = command[-1].replace("/tmp/addp-worker-claim-ready", "./ready")
            marker = directory / "ready"

            def ready():
                return subprocess.run(command, cwd=directory, check=False).returncode == 0

            self.assertFalse(ready())
            marker.touch()
            self.assertTrue(ready())
            for age in (15, -60):
                stamp = int(time.time()) - age
                os.utime(marker, (stamp, stamp))
                self.assertFalse(ready())
            marker.unlink()
            (directory / "other").touch()
            marker.symlink_to("other")
            self.assertFalse(ready())

    def test_worker_profiles_match_only_shipped_bounded_deployments(self):
        workers = ("meta-worker", "quality-worker", "security-worker", "transfer-bounded-worker")
        for worker in workers:
            with self.subTest(worker=worker), tempfile.TemporaryDirectory() as temp:
                directory = Path(temp)
                release = self.pair()
                for name in (worker, "transfer-continuous-worker"):
                    release["images"]["platform/" + name] = release["images"]["platform/gateway"]
                RELEASE.write_worker_profiles(release, directory)
                scaling = directory / f"k3s-{worker}-autoscaling.json"
                rollout = directory / f"k3s-{worker}-deployment-patch.json"
                self.assertEqual(set(directory.iterdir()), {scaling, rollout})
                hpa, budget = json.loads(scaling.read_text())["items"]
                spec = json.loads(rollout.read_text())["spec"]
                self.assertEqual(spec["minReadySeconds"], 50)
                self.assertNotIn("replicas", spec)
                self.assertEqual(spec["strategy"]["rollingUpdate"], {"maxUnavailable": 0, "maxSurge": 1})
                pod = spec["template"]["spec"]
                container, = pod["containers"]
                spread, = pod["topologySpreadConstraints"]
                self.assertEqual(hpa["spec"]["scaleTargetRef"]["name"], worker)
                self.assertEqual(container["name"], worker)
                self.assertIn({"name": "ADDP_WORKER_READINESS", "value": "1"}, container["env"])
                probe = container["readinessProbe"]
                self.assertEqual(probe["failureThreshold"], 1)
                self.assertNotIn("livenessProbe", container)
                self.assertIn("/tmp/addp-worker-claim-ready", probe["exec"]["command"][-1])
                self.assertEqual(hpa["metadata"]["name"], budget["metadata"]["name"])
                self.assertEqual(budget["metadata"]["name"], worker)
                self.assertEqual((hpa["spec"]["minReplicas"], hpa["spec"]["maxReplicas"]), (1, 6))
                self.assertEqual(hpa["spec"]["behavior"]["scaleDown"]["stabilizationWindowSeconds"], 300)
                metrics = [metric["containerResource"] for metric in hpa["spec"]["metrics"]]
                self.assertEqual({m["name"]: m["target"]["averageUtilization"] for m in metrics},
                                 {"cpu": 70, "memory": 80})
                for metric in metrics:
                    self.assertEqual(metric["container"], worker)
                    self.assertIn(metric["name"], container["resources"]["requests"])
                self.assertEqual(spread["topologyKey"], "kubernetes.io/hostname")
                self.assertEqual(spread["maxSkew"], 1)
                self.assertIsNone(spread["minDomains"])
                self.assertEqual(spread["matchLabelKeys"], ["pod-template-hash"])
                self.assertEqual(spread["whenUnsatisfiable"], "ScheduleAnyway")
                self.assertEqual(spread["labelSelector"], {"matchLabels": {"app.kubernetes.io/name": worker}})
                self.assertEqual(spread["labelSelector"], budget["spec"]["selector"])
                self.assertEqual(budget["spec"]["minAvailable"], 1)

    def test_site_worker_locality_keeps_replica_ownership_and_eligibility(self):
        release = self.pair()
        workers = ("meta-worker", "quality-worker", "security-worker", "transfer-bounded-worker")
        for name in (*workers, "transfer-continuous-worker", "quality-backend"):
            release["images"]["platform/" + name] = release["images"]["platform/gateway"]
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            preferred = RELEASE.worker_hostname("db-local-02")
            RELEASE.write_worker_profiles(release, directory, preferred)
            self.assertEqual(len(list(directory.iterdir())), 2 * len(workers))
            for worker in workers:
                spec = json.loads((directory / f"k3s-{worker}-deployment-patch.json").read_text())["spec"]
                self.assertNotIn("replicas", spec)
                pod = spec["template"]["spec"]
                self.assertNotIn("nodeSelector", pod)
                self.assertNotIn("nodeName", pod)
                self.assertEqual(pod["topologySpreadConstraints"], [
                    {"topologyKey": "kubernetes.io/hostname", "$patch": "delete"}])
                affinity = pod["affinity"]["nodeAffinity"]
                self.assertNotIn("requiredDuringSchedulingIgnoredDuringExecution", affinity)
                term, = affinity["preferredDuringSchedulingIgnoredDuringExecution"]
                self.assertEqual(term["weight"], 100)
                self.assertEqual(term["preference"]["matchExpressions"], [
                    {"key": "kubernetes.io/hostname", "operator": "In", "values": [preferred]}])
                hpa, pdb = json.loads((directory / f"k3s-{worker}-autoscaling.json").read_text())["items"]
                self.assertEqual(hpa["spec"]["minReplicas"], 1)
                self.assertEqual(pdb["spec"]["minAvailable"], 1)
        for invalid in ("", "node1,node2", "a/b", "node-", "x" * 64):
            with self.assertRaises(argparse.ArgumentTypeError):
                RELEASE.worker_hostname(invalid)

    def test_render_rejects_unfrozen_image_and_scheduler_bypass(self):
        release = self.pair()
        data = {"apiVersion": "v1", "kind": "List", "items": [deployment("platform/missing")]}
        with self.assertRaisesRegex(ValueError, "not in this ADDP release"):
            RELEASE.render(release, data)
        data["items"] = [deployment("platform/gateway")]
        data["items"][0]["spec"]["template"]["spec"]["nodeName"] = "machine-a"
        with self.assertRaisesRegex(ValueError, "nodeName"):
            RELEASE.render(release, data)


class BusinessReplayTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name)
        self.state = {}
        self.workloads = {"apiVersion": "v1", "kind": "List", "items": []}
        self.storage = {"items": []}

    def add(self, name, *claims):
        original = "vendor/" + name + "@sha256:" + "a" * 64
        image = "addp-k3s.local/site/" + name + ":" + "a" * 64 if claims else original
        self.state[name] = dict(image=image, claims=[c + "-new" for c in claims], node="target")
        container = dict(name=name, image=original, volumeMounts=[])
        pod = dict(containers=[container], volumes=[], hostname=name)
        self.workloads["items"].append(dict(apiVersion="apps/v1", kind="Deployment",
            metadata=dict(name=name, namespace="business"),
            spec=dict(strategy=dict(type="Recreate"), template=dict(spec=pod))))
        moves = []
        for i, old in enumerate(claims):
            new = old + "-new"
            pod["volumes"].append(dict(name=old, persistentVolumeClaim=dict(claimName=old)))
            moves.append(dict(orig=old, new=new, i=i, dest="/" + new))
            ref = dict(namespace="business", name=new, uid="uid-" + old)
            match = dict(key="kubernetes.io/hostname", operator="In", values=["target"])
            affinity = dict(required=dict(nodeSelectorTerms=[dict(matchExpressions=[match])]))
            self.storage["items"].extend([
                dict(kind="PersistentVolumeClaim", metadata=ref.copy(), status=dict(phase="Bound"),
                     spec=dict(volumeName=old)),
                dict(kind="PersistentVolume", metadata=dict(name=old), status=dict(phase="Bound"),
                     spec=dict(claimRef=ref, local=dict(path="/" + new), storageClassName="local-path",
                               nodeAffinity=affinity))])
        filename = name + (".json" if claims else "-placement.json")
        (self.directory / filename).write_text(json.dumps(dict(image=original, newimage=image, volumes=moves)))
        return pod

    def render(self):
        (self.directory / "business-state.json").write_text(json.dumps(self.state))
        return RELEASE.render_business(self.workloads, self.directory, self.storage, "business")

    def test_replays_migrated_pair_and_service_advertisement_twice(self):
        mongo = self.add("mongodb", "data", "config")
        spark = self.add("spark-master")
        spark["containers"][0]["env"] = [dict(name="SPARK_MASTER_HOST", value="0.0.0.0")]
        worker = self.add("spark-worker-1")
        falkor = self.add("falkordb", "graph")
        falkor["containers"][0]["args"] = ['exec redis-server --requirepass "$REDISCLI_AUTH" --dir /data']
        before = json.dumps(self.render())
        self.assertEqual(json.dumps(self.render()), before)
        self.assertEqual([v["persistentVolumeClaim"]["claimName"] for v in mongo["volumes"]],
                         ["data-new", "config-new"])
        self.assertEqual(mongo["containers"][0]["image"], self.state["mongodb"]["image"])
        self.assertNotIn("nodeSelector", mongo)
        for pod in (spark, worker):
            self.assertEqual(pod["nodeSelector"]["kubernetes.io/hostname"], "target")
        self.assertEqual(spark["containers"][0]["env"], [dict(name="SPARK_MASTER_HOST", value="spark-master")])
        self.assertIn("--aclfile /addp-native-acl/users.acl", falkor["containers"][0]["args"][0])
        self.assertTrue(falkor["containers"][0]["volumeMounts"][0]["readOnly"])
        self.assertEqual(falkor["volumes"][1]["secret"]["secretName"], "falkordb-native-acl")
        falkor["volumes"][1]["secret"]["secretName"] = "foreign"
        with self.assertRaisesRegex(ValueError, "ACL"):
            self.render()

    def test_tidb_only_removes_the_recorded_affinity(self):
        pod = self.add("tidb")
        path = self.directory / "tidb-placement.json"
        record = json.loads(path.read_text())
        pod["affinity"] = record["affinity"] = {"nodeAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": []}}
        path.write_text(json.dumps(record))
        self.render()
        self.assertNotIn("affinity", pod)
        pod["affinity"] = {"podAntiAffinity": {"requiredDuringSchedulingIgnoredDuringExecution": []}}
        with self.assertRaisesRegex(ValueError, "affinity"):
            self.render()

    def test_rejects_recreated_claim_wrong_path_node_and_foreign_namespace(self):
        self.add("mysql", "db")
        pvc, pv = self.storage["items"]
        for obj, key, change in [
            (pvc["metadata"], "uid", "replacement"), (pv["status"], "phase", "Released"),
            (pv["spec"]["local"], "path", "/fresh"), (self.state["mysql"], "node", "other"),
            (self.workloads["items"][0]["metadata"], "namespace", "other"),
            (self.workloads["items"][0]["spec"]["template"]["spec"]["containers"][0], "image", "latest")
        ]:
            with self.subTest(key=key):
                previous, obj[key] = obj[key], change
                with self.assertRaises(ValueError):
                    self.render()
                obj[key] = previous


if __name__ == "__main__":
    unittest.main()
