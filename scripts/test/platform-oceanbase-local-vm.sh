#!/usr/bin/env bash
# Run the OceanBase three-node gate inside an isolated local Lima VM.
set -euo pipefail
umask 077

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
name=${ADDP_OCEANBASE_VM_NAME:-addp-oceanbase-ob}
evidence=${ADDP_OCEANBASE_VM_EVIDENCE:-"${TMPDIR:-/tmp}/addp-oceanbase-local-vm-evidence.$RANDOM"}
package=${ADDP_OCEANBASE_VM_PACKAGE:-}
image_tar=${ADDP_OCEANBASE_VM_IMAGE_TAR:-}
binaries_tar=${ADDP_OCEANBASE_VM_BINARIES_TAR:-}
model3d_image_tar=${ADDP_OCEANBASE_VM_MODEL3D_IMAGE_TAR:-}
image_ref=${ADDP_OCEANBASE_VM_IMAGE_REF:-oceanbase/oceanbase-ce:4.4.2-lts}
image_digest=${ADDP_OCEANBASE_VM_IMAGE_DIGEST:-sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54}
keep_vm=${ADDP_OCEANBASE_VM_KEEP:-0}

fail() { printf 'platform-oceanbase-local-vm: %s\n' "$*" >&2; exit 2; }
command -v limactl >/dev/null || fail 'limactl is required'
[[ "$(uname -s)" == Darwin ]] || fail 'this fallback entry requires macOS with Lima'
[[ "$(uname -m)" == arm64 ]] || fail 'this fallback entry requires an ARM64 host'
[[ -n "$package" && -d "$package" ]] || fail 'ADDP_OCEANBASE_VM_PACKAGE must point to an unpacked package'
[[ -n "$image_tar" && -f "$image_tar" ]] || fail 'ADDP_OCEANBASE_VM_IMAGE_TAR must point to an image archive'
[[ -n "$binaries_tar" && -f "$binaries_tar" ]] || fail 'ADDP_OCEANBASE_VM_BINARIES_TAR must point to a binary archive'
[[ -n "$model3d_image_tar" && -f "$model3d_image_tar" ]] || fail 'ADDP_OCEANBASE_VM_MODEL3D_IMAGE_TAR must point to a Model3D image archive'
[[ -f "$package/SHA256SUMS" ]] || fail 'offline package is missing SHA256SUMS'
( cd "$package" && shasum -a 256 -c SHA256SUMS >/dev/null ) || fail 'offline package checksum verification failed'
mkdir -m 700 -p "$evidence"

vm_started=0
cleanup() {
  local result=$? cleanup_status=passed
  trap - EXIT
  if limactl list --format '{{.Name}}\t{{.Status}}' 2>/dev/null | grep -q "^${name}\tRunning$"; then
    limactl shell "$name" sudo docker ps -aq --filter 'label=org.addp.oceanbase-platform' >"$evidence/vm-containers.txt" 2>&1 || cleanup_status=failed
    limactl shell "$name" sudo docker network ls -q --filter 'label=org.addp.oceanbase-platform' >"$evidence/vm-networks.txt" 2>&1 || cleanup_status=failed
    limactl shell "$name" sudo docker volume ls -q --filter 'label=org.addp.oceanbase-platform' >"$evidence/vm-volumes.txt" 2>&1 || cleanup_status=failed
  fi
  if (( vm_started )) && [[ "$keep_vm" != 1 ]]; then
    limactl stop "$name" >/dev/null 2>&1 || cleanup_status=failed
  fi
  printf 'vm=%s\nimage=%s@%s\nexit=%s\ncleanup=%s\n' "$name" "$image_ref" "$image_digest" "$result" "$cleanup_status" >"$evidence/summary.txt"
  [[ "$cleanup_status" == passed ]] || result=1
  exit "$result"
}
trap cleanup EXIT

if ! limactl list --format '{{.Name}}' | grep -qx "$name"; then
  limactl create --name="$name" --cpus=8 --memory=48 --disk=80 --mount-none template:docker-rootful >/dev/null
fi
if ! limactl list --format '{{.Name}}\t{{.Status}}' | grep -q "^${name}\tRunning$"; then
  limactl start "$name" >/dev/null
  vm_started=1
fi
vm_docker() { limactl shell "$name" sudo docker "$@"; }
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
model3d_actual=$(vm_docker image inspect "${ADDP_OCEANBASE_VM_MODEL3D_IMAGE_REF:-addp/model3d-workflow:linux-arm64-zlib-20261219}" --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
[[ "$model3d_actual" == *'sha256:0f37d1a4a53b8ebb7d7b2e8749fbf73c1ed0f2ab65c331c01304993dae0fc9f8'* && "$model3d_actual" == *'arm64 linux'* ]] || fail 'loaded Model3D image digest does not match fixed image'

limactl shell "$name" sudo mkdir -m 700 -p /opt/addp-oceanbase-precompiled /opt/addp-oceanbase-harness
limactl shell "$name" sudo tar -xzf - -C /opt/addp-oceanbase-precompiled <"$binaries_tar"
limactl shell "$name" sudo tar -xf - -C /opt/addp-oceanbase-harness --strip-components=1 <"$package/harness.tar"
limactl shell "$name" sudo mkdir -m 700 -p /opt/addp-oceanbase-product
tar -cf - -C "$package/product" . | limactl shell "$name" sudo tar -xf - -C /opt/addp-oceanbase-product
limactl shell "$name" sudo env PRECOMPILED=/opt/addp-oceanbase-precompiled bash -s >"$evidence/gate.log" 2>&1 <<'VM_RUN'
set -euo pipefail
for binary in oceanbase-common.test oceanbase-claim.test iam.test migration.test server.test engineaccess.test; do
  test -x "/opt/addp-oceanbase-precompiled/$binary"
  file "/opt/addp-oceanbase-precompiled/$binary" | grep -F 'ARM aarch64' >/dev/null
 done
export ADDP_TEST_OCEANBASE_PRECOMPILED_DIR=/opt/addp-oceanbase-precompiled
export ADDP_TEST_OCEANBASE_HARNESS_ROOT=/opt/addp-oceanbase-harness
export ADDP_TEST_OCEANBASE_PRODUCT_DIR=/opt/addp-oceanbase-product
export ADDP_TEST_OCEANBASE_SYSTEM_HTTP=${ADDP_OCEANBASE_VM_HTTP_MODE:-manager-search}
export ADDP_TEST_OCEANBASE_MODEL3D_IMAGE=${ADDP_OCEANBASE_VM_MODEL3D_IMAGE_REF:-addp/model3d-workflow:linux-arm64-zlib-20261219}
export ADDP_TEST_OCEANBASE_BUILD_IMAGE=addp-oceanbase/build:fixed
export ADDP_TEST_OCEANBASE_REDIS_IMAGE=addp-oceanbase/redis:fixed
export ADDP_TEST_OCEANBASE_MEILI_IMAGE=addp-oceanbase/meilisearch:fixed
export ADDP_TEST_OCEANBASE_RUSTFS_IMAGE=addp-oceanbase/rustfs:fixed
export ADDP_TEST_OCEANBASE_SOURCE_POSTGRES_IMAGE=addp-oceanbase/postgres:fixed
export ADDP_TEST_OCEANBASE_ODP_IMAGE=addp-oceanbase/obproxy:fixed
bash /opt/addp-oceanbase-harness/scripts/test/platform-oceanbase-cluster.sh
VM_RUN
for remote_work in $(limactl shell "$name" sudo sh -c "printf '%s\n' /tmp/addp-oceanbase-platform.*"); do
  remote_base=${remote_work##*/}
  mkdir -m 700 -p "$evidence/$remote_base"
  limactl shell "$name" sudo tar -czf - -C "$remote_work" . | tar -xzf - -C "$evidence/$remote_base" 2>/dev/null || true
 done
