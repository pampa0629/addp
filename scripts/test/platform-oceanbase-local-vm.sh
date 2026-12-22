#!/usr/bin/env bash
# Run the OceanBase three-node gate inside an isolated local Lima VM.
set -euo pipefail
umask 077

name=${ADDP_OCEANBASE_VM_NAME:-addp-oceanbase-ob}
evidence=${ADDP_OCEANBASE_VM_EVIDENCE:-"${TMPDIR:-/tmp}/addp-oceanbase-local-vm-evidence.$RANDOM"}
package=${ADDP_OCEANBASE_VM_PACKAGE:-}
image_tar=$package/oceanbase-image.tar
binaries_tar=$package/binaries.tar.gz
model3d_image_tar=$package/model3d-workflow-image.tar
image_ref=${ADDP_OCEANBASE_VM_IMAGE_REF:-oceanbase/oceanbase-ce:4.4.2-lts}
image_digest=${ADDP_OCEANBASE_VM_IMAGE_DIGEST:-sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54}
keep_vm=${ADDP_OCEANBASE_VM_KEEP:-0}

fail() { printf 'platform-oceanbase-local-vm: %s\n' "$*" >&2; exit 2; }
mode=${ADDP_TEST_OCEANBASE_SYSTEM_HTTP:-manager-search}
layout=${ADDP_TEST_OCEANBASE_META_LAYOUT:-}
case "$layout:$mode" in
  :*|baseline:meta-scan|grouped:meta-scan) ;;
  *) fail 'Meta layout comparison requires meta-scan and baseline or grouped' ;;
esac
restore=${ADDP_TEST_OCEANBASE_RESTORE:-0}
case "$restore:$mode" in
  0:0|0:1|0:failover|0:odp-failover|0:meta-scan|0:meta-worker-failover|0:manager-search|1:1) ;;
  *) fail 'unsupported offline OceanBase scenario' ;;
esac
command -v limactl >/dev/null || fail 'limactl is required'
[[ "$(uname -s)" == Darwin ]] || fail 'this fallback entry requires macOS with Lima'
[[ "$(uname -m)" == arm64 ]] || fail 'this fallback entry requires an ARM64 host'
[[ -n "$package" && -d "$package" ]] || fail 'ADDP_OCEANBASE_VM_PACKAGE must point to an unpacked package'
[[ -f "$package/SHA256SUMS" ]] || fail 'offline package is missing SHA256SUMS'
( cd "$package" && shasum -a 256 -c SHA256SUMS >/dev/null ) || fail 'offline package checksum verification failed'
source_commit=$(sed -n 's/^source_commit=//p' "$package/manifest.txt")
[[ "$source_commit" =~ ^[0-9a-f]{40}$ ]] || fail 'invalid harness commit'
mkdir -m 700 "$evidence"
cp "$package/manifest.txt" "$evidence/"
printf 'mode=%s\nrestore=%s\n' "$mode" "$restore" >"$evidence/scenario.txt"

vm_root=
vm_available=0
vm_started=0
vm_docker() { limactl shell "$name" sudo docker "$@"; }
cleanup() {
  local result=$? cleanup_status=passed
  trap - EXIT
  if (( vm_available )); then
    if [[ "$vm_root" =~ ^/opt/addp-oceanbase-run[.][a-zA-Z0-9]{8}$ ]]; then
      limactl shell "$name" sudo rm -rf -- "$vm_root" || cleanup_status=failed
      limactl shell "$name" sudo test ! -e "$vm_root" || cleanup_status=failed
    fi
    vm_docker ps -aq --filter 'label=org.addp.oceanbase-platform' >"$evidence/vm-containers.txt" || cleanup_status=failed
    vm_docker network ls -q --filter 'label=org.addp.oceanbase-platform' >"$evidence/vm-networks.txt" || cleanup_status=failed
    vm_docker volume ls -q --filter 'label=org.addp.oceanbase-platform' >"$evidence/vm-volumes.txt" || cleanup_status=failed
    if [[ -s "$evidence/vm-containers.txt" || -s "$evidence/vm-networks.txt" || -s "$evidence/vm-volumes.txt" ]]; then
      cleanup_status=failed
    fi
  else
    cleanup_status=unverified
  fi
  if (( vm_started )) && [[ "$keep_vm" != 1 ]]; then
    limactl stop "$name" >/dev/null 2>&1 || cleanup_status=failed
  fi
  printf 'vm=%s\nimage=%s@%s\nexit=%s\ncleanup=%s\n' "$name" "$image_ref" "$image_digest" "$result" "$cleanup_status" >"$evidence/summary.txt"
  if [[ "$cleanup_status" != passed && "$result" == 0 ]]; then result=1; fi
  exit "$result"
}
trap cleanup EXIT

status=$(limactl list --format '{{.Name}} {{.Status}}' | awk -v name="$name" '$1==name { print $2 }')
if [[ -z "$status" ]]; then
  limactl create --name="$name" --cpus=8 --memory=48 --disk=80 --mount-none template:docker-rootful >/dev/null
  status=Stopped
fi
if [[ "$status" == Stopped ]]; then
  limactl start "$name" >/dev/null
  vm_started=1
elif [[ "$status" != Running ]]; then
  fail "unexpected VM state: $status"
fi
vm_available=1
# Check the guest directly. Host time and an NTP enabled flag cannot rule out
# competing clock corrections inside the VM. Cover one Lima sync interval.
limactl shell "$name" python3 - >"$evidence/clock.txt" <<'VM_CLOCK' || fail 'guest clock check failed, see clock.txt'
import time

deadline = time.monotonic() + 12
previous = time.time_ns()
while time.monotonic() < deadline:
    time.sleep(0.01)
    current = time.time_ns()
    if current < previous:
        print(f"guest realtime moved backwards by {previous - current} ns")
        raise SystemExit(1)
    previous = current
print("no guest clock regression observed in 12 seconds")
VM_CLOCK
vm_docker load <"$image_tar" >"$evidence/image-load.log"
vm_docker load <"$model3d_image_tar" >"$evidence/model3d-image-load.log"
vm_docker tag sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71 addp-oceanbase/build:fixed
vm_docker tag sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe addp-oceanbase/redis:fixed
vm_docker tag sha256:e68913ab7d6f5b159529e472cfd362ce3c741fafd3c127961b2142abbe41b3c9 addp-oceanbase/meilisearch:fixed
vm_docker tag sha256:b81d16a90ee25bd9511280127ca1471788c6e874cf0f0da759645f46b2dc1d74 addp-oceanbase/rustfs:fixed
vm_docker tag sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c addp-oceanbase/postgres:fixed
vm_docker tag sha256:e54b71bebc837fcda3f3d15cfb601e72d906a344cbb75d9af59ae77d1a51ed3c addp-oceanbase/obproxy:fixed
actual=$(vm_docker image inspect "$image_ref" --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
printf '%s\n' "$actual" >"$evidence/image-inspect.txt"
[[ "$actual" == *"sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54"* ]] || fail 'loaded image digest does not match fixed OceanBase digest'
[[ "$actual" == *'arm64 linux'* ]] || fail 'loaded image is not linux/arm64'
model3d_actual=$(vm_docker image inspect addp/model3d-workflow:linux-arm64-zlib-20261219 --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
[[ "$model3d_actual" == *'sha256:0f37d1a4a53b8ebb7d7b2e8749fbf73c1ed0f2ab65c331c01304993dae0fc9f8'* && "$model3d_actual" == *'arm64 linux'* ]] || fail 'loaded Model3D image digest does not match fixed image'

converter_actual=$(vm_docker image inspect addp/model3d-converter:linux-arm64-zlib-20261219 --format '{{.Id}} {{.Architecture}} {{.Os}}')
[[ "$converter_actual" == 'sha256:0bd637514da1d8589fe8b7880c18531a9f06645a95bd641a57e08c39871b9806 arm64 linux' ]] || fail 'loaded Model3D converter identity mismatch'
printf '%s\n' "$converter_actual" "$model3d_actual" >"$evidence/model3d-images.txt"

vm_root=$(limactl shell "$name" sudo mktemp -d /opt/addp-oceanbase-run.XXXXXXXX)
[[ "$vm_root" =~ ^/opt/addp-oceanbase-run[.][a-zA-Z0-9]{8}$ ]] || fail 'unexpected staging directory'
limactl shell "$name" sudo mkdir -m 700 "$vm_root/tests" "$vm_root/source" "$vm_root/product"
limactl shell "$name" sudo tar -xzf - -C "$vm_root/tests" <"$binaries_tar"
limactl shell "$name" sudo tar -xf - -C "$vm_root/source" --strip-components=1 <"$package/harness.tar"
COPYFILE_DISABLE=1 tar --no-xattrs -cf - -C "$package/product" . | limactl shell "$name" sudo tar -xf - -C "$vm_root/product"
gate_result=0
limactl shell "$name" sudo env ADDP_TEST_OCEANBASE_PRODUCT_SHA="$source_commit" ADDP_TEST_OCEANBASE_SYSTEM_HTTP="$mode" \
  ADDP_TEST_OCEANBASE_META_LAYOUT="$layout" ADDP_TEST_OCEANBASE_RESTORE="$restore" VM_ROOT="$vm_root" bash -s >"$evidence/gate.log" 2>&1 <<'VM_RUN' || gate_result=$?
set -euo pipefail
for binary in oceanbase-common.test oceanbase-claim.test iam.test migration.test server.test engineaccess.test repository.test service.test; do
  test -x "$VM_ROOT/tests/$binary"
  file "$VM_ROOT/tests/$binary" | grep -F 'ARM aarch64' >/dev/null
done
export ADDP_TEST_OCEANBASE_PRECOMPILED_DIR=$VM_ROOT/tests
export ADDP_TEST_OCEANBASE_HARNESS_ROOT=$VM_ROOT/source
export ADDP_TEST_OCEANBASE_PRODUCT_DIR=$VM_ROOT/product
export ADDP_TEST_OCEANBASE_MODEL3D_IMAGE=addp/model3d-workflow:linux-arm64-zlib-20261219
export ADDP_TEST_OCEANBASE_CONVERTER_IMAGE=addp/model3d-converter:linux-arm64-zlib-20261219
export ADDP_TEST_OCEANBASE_BUILD_IMAGE=addp-oceanbase/build:fixed
export ADDP_TEST_OCEANBASE_REDIS_IMAGE=addp-oceanbase/redis:fixed
export ADDP_TEST_OCEANBASE_MEILI_IMAGE=addp-oceanbase/meilisearch:fixed
export ADDP_TEST_OCEANBASE_RUSTFS_IMAGE=addp-oceanbase/rustfs:fixed
export ADDP_TEST_OCEANBASE_SOURCE_POSTGRES_IMAGE=addp-oceanbase/postgres:fixed
export ADDP_TEST_OCEANBASE_ODP_IMAGE=addp-oceanbase/obproxy:fixed
bash "$VM_ROOT/source/scripts/test/platform-oceanbase-cluster.sh"
VM_RUN
remote_work=$(sed -n 's|^OceanBase evidence: \(/tmp/addp-oceanbase-platform\.[a-zA-Z0-9]*\)$|\1|p' "$evidence/gate.log")
if [[ "$remote_work" =~ ^/tmp/addp-oceanbase-platform[.][a-zA-Z0-9]{8}$ ]]; then
  # Only this run, after the cluster EXIT trap. Never export credentials or executables.
  if ! limactl shell "$name" sudo tar -czf - -C "$remote_work" --exclude='http-private.*' --exclude='*.test' . \
      >"$evidence/cluster.tar.gz" || ! tar -tzf "$evidence/cluster.tar.gz" >/dev/null; then
    echo 'failed to collect cluster evidence' >&2
    if (( gate_result == 0 )); then gate_result=1; fi
  fi
elif (( gate_result == 0 )); then
  fail 'missing cluster evidence path'
fi
if (( gate_result == 0 )); then
  python3 - "$evidence/cluster.tar.gz" "$source_commit" "$mode" "$layout" <<'PY_VERIFY' || gate_result=1
import json, sys, tarfile
with tarfile.open(sys.argv[1]) as archive:
    summary = dict(line.split("=", 1) for line in archive.extractfile("./summary.txt").read().decode().splitlines())
    if any(summary.get(k) != v for k, v in dict(stage="complete", exit="0", cleanup="passed").items()):
        sys.exit("Incomplete cluster acceptance or cleanup")
    if sys.argv[4]:
        layout = json.load(archive.extractfile("./meta-layout.json"))
        if layout["layout"] != sys.argv[4] or layout["sha"] != sys.argv[2]:
            sys.exit("Meta comparison does not match the selected layout and product")
    if sys.argv[3] != "manager-search":
        sys.exit(0)
    report = json.load(archive.extractfile("./manager-model3d.json"))
    if (report["version"] != sys.argv[2] or report["result"] != "passed"
            or report["object_absent"] is not True or report["cleanup"]["residual_resources"] != 0
            or report["sha256"] != archive.extractfile("./converter.sha256").read().decode().split()[0]):
        sys.exit("Missing matching Model3D writeback and cleanup evidence")
PY_VERIFY
fi
exit "$gate_result"
