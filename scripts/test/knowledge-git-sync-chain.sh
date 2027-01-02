#!/usr/bin/env bash
# Explicit local acceptance. Never reuse configured databases, indexes or service ports.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd -P)
work=$(mktemp -d)
work=$(cd "$work" && pwd -P)
cleanup() {
  local rc=$? id
  for id in "$work"/{search,postgres}.cid; do
    if [[ -s $id ]]; then docker rm -fv "$(cat "$id")" >/dev/null || rc=1; fi
  done
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT
cd "$root"
[[ -x knowledge/backend/venv/bin/python ]] || { echo 'Install knowledge/backend/venv first' >&2; exit 1; }
go -C meta/backend test -tags git_scope_integration -c -o "$work/meta" ./internal/service
go -C system/backend test -tags git_scope_integration -c -o "$work/system" ./internal/api
go -C system/backend test -tags git_scope_integration -c -o "$work/chain" ./internal/engineaccess
export POSTGRES_DB=addp_test MEILI_NO_ANALYTICS=true
POSTGRES_PASSWORD=$(openssl rand -hex 24)
MEILI_MASTER_KEY=$(openssl rand -hex 24)
export POSTGRES_PASSWORD MEILI_MASTER_KEY
docker run -d --cidfile "$work/postgres.cid" -e POSTGRES_DB -e POSTGRES_PASSWORD -p 127.0.0.1::5432 \
  public.ecr.aws/docker/library/postgres:15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c >/dev/null
docker run -d --cidfile "$work/search.cid" -e MEILI_NO_ANALYTICS -e MEILI_MASTER_KEY -p 127.0.0.1::7700 \
  getmeili/meilisearch:v1.54.3@sha256:e68913ab7d6f5b159529e472cfd362ce3c741fafd3c127961b2142abbe41b3c9 >/dev/null
port() {
  local mapping
  mapping=$(docker port "$(cat "$work/$1.cid")" "$2/tcp")
  [[ $mapping =~ ^127\.0\.0\.1:([0-9]+)$ ]]
  echo "${BASH_REMATCH[1]}"
}
pg=$(port postgres 5432)
search=$(port search 7700)
for ((i=0;i<60;i++)); do
  if docker exec "$(cat "$work/postgres.cid")" pg_isready -h 127.0.0.1 -U postgres -d addp_test >/dev/null &&
    curl --noproxy '*' -fsS --max-time 2 "http://127.0.0.1:$search/health" >/dev/null 2>&1; then break; fi
  sleep 1
done
[[ $i -lt 60 ]]
cd system/backend/internal/engineaccess
env -i PATH="$PATH" HOME="$work" POSTGRES_PASSWORD="$POSTGRES_PASSWORD" MEILI_MASTER_KEY="$MEILI_MASTER_KEY" \
  ADDP_GIT_SCOPE_TEST_DIR="$work" CHAIN_PG_PORT="$pg" CHAIN_SEARCH_PORT="$search" \
  "$work/chain" -test.run '^TestKnowledgeGitChain$' -test.v -test.timeout=150s | tee "$work/result"
grep -q '^--- PASS: TestKnowledgeGitChain ' "$work/result"
