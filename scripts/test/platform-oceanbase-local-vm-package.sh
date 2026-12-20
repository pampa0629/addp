#!/usr/bin/env bash
# Build the offline inputs consumed by platform-oceanbase-local-vm.sh.
set -euo pipefail
umask 077
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
package=${1:?package directory}
product_source=${ADDP_OCEANBASE_VM_PRODUCT_DIR:-}
model3d_image_ref=addp/model3d-workflow:linux-arm64-zlib-20261219
model3d_image_digest=sha256:0f37d1a4a53b8ebb7d7b2e8749fbf73c1ed0f2ab65c331c01304993dae0fc9f8
converter_ref=addp/model3d-converter:linux-arm64-zlib-20261219
converter_id=sha256:0bd637514da1d8589fe8b7880c18531a9f06645a95bd641a57e08c39871b9806
redis_image=${ADDP_OCEANBASE_VM_REDIS_IMAGE:-redis@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe}
meili_image=${ADDP_OCEANBASE_VM_MEILI_IMAGE:-getmeili/meilisearch:v1.54.3@sha256:e68913ab7d6f5b159529e472cfd362ce3c741fafd3c127961b2142abbe41b3c9}
rustfs_image=${ADDP_OCEANBASE_VM_RUSTFS_IMAGE:-rustfs/rustfs:1.0.5@sha256:b81d16a90ee25bd9511280127ca1471788c6e874cf0f0da759645f46b2dc1d74}
source_postgres_image=${ADDP_OCEANBASE_VM_SOURCE_POSTGRES_IMAGE:-public.ecr.aws/docker/library/postgres:15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c}
odp_image=${ADDP_OCEANBASE_VM_ODP_IMAGE:-ghcr.io/oceanbase/obproxy-ce:4.4.1.0-1@sha256:e54b71bebc837fcda3f3d15cfb601e72d906a344cbb75d9af59ae77d1a51ed3c}
image_ref=${ADDP_OCEANBASE_VM_IMAGE_REF:-oceanbase/oceanbase-ce:4.4.2-lts}
image_digest=${ADDP_OCEANBASE_VM_IMAGE_DIGEST:-sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54}
builder=${ADDP_OCEANBASE_VM_GO_IMAGE:-golang:1.24.2-bookworm@sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71}
source_commit=$(git -C "$root" rev-parse HEAD)
[[ -d "$product_source" ]] || { echo 'ADDP_OCEANBASE_VM_PRODUCT_DIR is required' >&2; exit 2; }
products=(system gateway manager meta meta-worker security)
for binary in "${products[@]}"; do
  input="$product_source/$binary"
  [[ -f "$input" && -x "$input" ]] || { echo "missing executable: $binary" >&2; exit 2; }
  metadata=$(go version -m "$input")
  if ! grep -q 'build[[:space:]]GOOS=linux$' <<<"$metadata" ||
     ! grep -q 'build[[:space:]]GOARCH=arm64$' <<<"$metadata"; then
    echo "$binary: expected linux/arm64" >&2
    exit 2
  fi
  commit=$(sed -n 's|.*github.com/addp/common/buildinfo.GitCommit=\([0-9a-f]*\).*|\1|p' <<<"$metadata")
  [[ "$commit" == "$source_commit" ]] || { echo "$binary: expected $source_commit, found ${commit:-unknown}" >&2; exit 2; }
done
[[ -z "$(git -C "$root" status --porcelain)" ]] || { echo 'package requires a clean checkout' >&2; exit 2; }
mkdir -m 700 -p "$package"
package=$(cd "$package" && pwd)
mkdir -m 700 "$package/binaries" "$package/product"
for binary in "${products[@]}"; do install -m 0700 "$product_source/$binary" "$package/product/$binary"; done
command -v docker >/dev/null || { echo 'docker is required' >&2; exit 2; }
docker image inspect "$image_ref" >/dev/null || { echo "image is not loaded: $image_ref" >&2; exit 2; }
docker image inspect "$builder" >/dev/null || { echo "builder is not loaded: $builder" >&2; exit 2; }
docker image inspect "$model3d_image_ref" >/dev/null || { echo "Model3D image is not loaded: $model3d_image_ref" >&2; exit 2; }
for dependency in "$redis_image" "$meili_image" "$rustfs_image" "$source_postgres_image" "$odp_image"; do
  docker image inspect "$dependency" >/dev/null || { echo "dependency image is not loaded: $dependency" >&2; exit 2; }
done
actual=$(docker image inspect "$image_ref" --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
[[ "$actual" == *"$image_digest"* && "$actual" == *'arm64 linux'* ]] || { echo 'OceanBase image identity mismatch' >&2; exit 2; }
model3d_actual=$(docker image inspect "$model3d_image_ref" --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
[[ "$model3d_actual" == *"$model3d_image_digest"* && "$model3d_actual" == *'arm64 linux'* ]] || { echo 'Model3D image identity mismatch' >&2; exit 2; }
[[ $(docker image inspect "$converter_ref" --format '{{.Id}} {{.Architecture}} {{.Os}}') == "$converter_id arm64 linux" ]] || { echo 'converter image identity mismatch' >&2; exit 2; }
git -C "$root" archive --format=tar --prefix=addp/ "$source_commit" >"$package/harness.tar"
docker save "$image_ref" -o "$package/oceanbase-image.tar"
docker save "$model3d_image_ref" "$converter_ref" "$builder" "$redis_image" "$meili_image" "$rustfs_image" "$source_postgres_image" "$odp_image" -o "$package/model3d-workflow-image.tar"
work=$(mktemp -d "${TMPDIR:-/tmp}/addp-oceanbase-local-vm-package.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
# The standalone CLI has no service buildinfo. Build it from the same pinned tree.
git -C "$root" archive "$source_commit" -- Makefile common system/backend | tar -xf - -C "$work"
GOWORK=off make -C "$work" build-iam-bootstrap GOOS=linux GOARCH=arm64
install -m 0700 "$work/dist/release-linux-arm64/addp-iam-bootstrap" "$package/product/addp-iam-bootstrap"
docker run --rm --pull never --platform linux/arm64 \
  -v "$root:/workspace:ro" -v "$work:/acceptance" \
  -v "${ADDP_BUILD_GOMODCACHE:-$(go env GOMODCACHE)}:/go/pkg/mod" \
  -v "${ADDP_BUILD_GOCACHE:-$(go env GOCACHE)}:/root/.cache/go-build" \
  -e CGO_ENABLED=1 -e GOWORK=off -e GOTOOLCHAIN=local -w /workspace/system/backend "$builder" \
  bash -ec 'set -euo pipefail
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/iam.test ./internal/iam
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/migration.test ./internal/migration
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/server.test ./cmd/server'
cd "$root/common"
GOWORK=off GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o "$work/oceanbase-common.test" ./schema
GOWORK=off GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o "$work/oceanbase-claim.test" ./execution
cp "$work"/*.test "$package/binaries/"
COPYFILE_DISABLE=1 tar --no-xattrs -czf "$package/binaries.tar.gz" -C "$package/binaries" .
for binary in "$package"/binaries/*.test; do file "$binary" | grep -F 'ARM aarch64' >/dev/null || { echo "wrong binary: $binary" >&2; exit 2; }; done
printf 'source_commit=%s\nimage=%s\nimage_digest=%s\narchitecture=linux/arm64\nbinaries=%s\n' \
  "$source_commit" "$image_ref" "$image_digest" \
  "$(find "$package/binaries" -maxdepth 1 -type f -name '*.test' | wc -l | tr -d ' ')" >"$package/manifest.txt"
( cd "$package" && find manifest.txt harness.tar oceanbase-image.tar model3d-workflow-image.tar binaries.tar.gz binaries product -type f -print0 | sort -z | xargs -0 shasum -a 256 > SHA256SUMS && shasum -a 256 -c SHA256SUMS >/dev/null )
printf 'offline package ready: %s\n' "$package"
