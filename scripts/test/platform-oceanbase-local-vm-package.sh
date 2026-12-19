#!/usr/bin/env bash
# Build the offline inputs consumed by platform-oceanbase-local-vm.sh.
set -euo pipefail
umask 077
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
package=${1:?package directory}
product_source=${ADDP_OCEANBASE_VM_PRODUCT_DIR:-}
model3d_image_ref=${ADDP_OCEANBASE_VM_MODEL3D_IMAGE_REF:-addp/model3d-workflow:linux-arm64-zlib-20261219}
model3d_image_digest=${ADDP_OCEANBASE_VM_MODEL3D_IMAGE_DIGEST:-sha256:0f37d1a4a53b8ebb7d7b2e8749fbf73c1ed0f2ab65c331c01304993dae0fc9f8}
image_ref=${ADDP_OCEANBASE_VM_IMAGE_REF:-oceanbase/oceanbase-ce:4.4.2-lts}
image_digest=${ADDP_OCEANBASE_VM_IMAGE_DIGEST:-sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54}
builder=${ADDP_OCEANBASE_VM_GO_IMAGE:-golang:1.24.2-bookworm@sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71}
mkdir -m 700 -p "$package" "$package/binaries"
if [[ -n "$product_source" ]]; then
  [[ -d "$product_source" ]] || { echo "product directory does not exist: $product_source" >&2; exit 2; }
  mkdir -m 700 -p "$package/product"
  cp -a "$product_source"/. "$package/product/"
  for binary in system gateway manager meta meta-worker security monitor runtime-log addp-iam-bootstrap; do
    [[ -x "$package/product/$binary" ]] || { echo "product binary is missing: $binary" >&2; exit 2; }
  done
else
  echo 'ADDP_OCEANBASE_VM_PRODUCT_DIR is required for the HTTP/Model3D scenario' >&2
  exit 2
fi
command -v docker >/dev/null || { echo 'docker is required' >&2; exit 2; }
docker image inspect "$image_ref" >/dev/null || { echo "image is not loaded: $image_ref" >&2; exit 2; }
docker image inspect "$builder" >/dev/null || { echo "builder is not loaded: $builder" >&2; exit 2; }
docker image inspect "$model3d_image_ref" >/dev/null || { echo "Model3D image is not loaded: $model3d_image_ref" >&2; exit 2; }
actual=$(docker image inspect "$image_ref" --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
[[ "$actual" == *"$image_digest"* && "$actual" == *'arm64 linux'* ]] || { echo 'OceanBase image identity mismatch' >&2; exit 2; }
model3d_actual=$(docker image inspect "$model3d_image_ref" --format '{{.Id}} {{.Architecture}} {{.Os}} {{.RepoDigests}}')
[[ "$model3d_actual" == *"$model3d_image_digest"* && "$model3d_actual" == *'arm64 linux'* ]] || { echo 'Model3D image identity mismatch' >&2; exit 2; }
git -C "$root" archive --format=tar --prefix=addp/ HEAD >"$package/harness.tar"
docker save "$image_ref" -o "$package/oceanbase-image.tar"
docker save "$model3d_image_ref" -o "$package/model3d-workflow-image.tar"
work=$(mktemp -d "${TMPDIR:-/tmp}/addp-oceanbase-local-vm-package.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
docker run --rm --pull never --platform linux/arm64 \
  -v "$root:/workspace:ro" -v "$work:/acceptance" \
  -v "${ADDP_BUILD_GOMODCACHE:-$(go env GOMODCACHE)}:/go/pkg/mod" \
  -v "${ADDP_BUILD_GOCACHE:-$(go env GOCACHE)}:/root/.cache/go-build" \
  -e CGO_ENABLED=1 -e GOWORK=off -e GOTOOLCHAIN=local -w /workspace/system/backend "$builder" \
  bash -ec 'set -euo pipefail
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/iam.test ./internal/iam
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/migration.test ./internal/migration
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/server.test ./cmd/server
    go test -mod=readonly -c -tags netgo,osusergo -ldflags "-linkmode external -extldflags -static" -o /acceptance/engineaccess.test ./internal/engineaccess'
cd "$root/common"
GOWORK=off GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o "$work/oceanbase-common.test" ./schema
GOWORK=off GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o "$work/oceanbase-claim.test" ./execution
cp "$work"/*.test "$package/binaries/"
tar -czf "$package/binaries.tar.gz" -C "$package/binaries" .
for binary in "$package"/binaries/*.test; do file "$binary" | grep -F 'ARM aarch64' >/dev/null || { echo "wrong binary: $binary" >&2; exit 2; }; done
( cd "$package" && find harness.tar oceanbase-image.tar model3d-workflow-image.tar binaries.tar.gz binaries product -type f -print0 | sort -z | xargs -0 shasum -a 256 > SHA256SUMS && shasum -a 256 -c SHA256SUMS >/dev/null )
printf 'source_commit=%s\nimage=%s\nimage_digest=%s\narchitecture=linux/arm64\nbinaries=%s\n' \
  "$(git -C "$root" rev-parse HEAD)" "$image_ref" "$image_digest" \
  "$(find "$package/binaries" -maxdepth 1 -type f -name '*.test' | wc -l | tr -d ' ')" >"$package/manifest.txt"
printf 'offline package ready: %s\n' "$package"
