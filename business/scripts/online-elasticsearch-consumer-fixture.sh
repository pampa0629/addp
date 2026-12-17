#!/usr/bin/env bash
# Business owns the disposable physical Elasticsearch; System owns its Engine registration.
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
CONTAINER=addp-elasticsearch-online-disposable
CONTAINERS=($CONTAINER addp-elasticsearch-online-master addp-elasticsearch-online-worker)
LABEL=com.addp.online-fixture
SUITE=elasticsearch-consumer-flow
fail() { echo "Online Elasticsearch fixture failed: $*" >&2; exit 1; }
[ "${GITHUB_ACTIONS:-}" = true ] && [ "${RUNNER_OS:-}" = Linux ] &&
  [ "${ADDP_ONLINE_HOST:-}" = 1 ] && [ "${ADDP_ONLINE_HOSTED:-}" = 1 ] &&
  [ "${ADDP_ONLINE_OWNER_MANAGED:-0}" != 1 ] &&
  [ "$(uname -s)" = Linux ] && [ "$(uname -m)" = x86_64 ] || fail 'requires GitHub Hosted Linux x86_64'
[ "$#" -eq 1 ] || fail 'usage: start|seed-future|stop'
owned() {
  [ "$(docker container inspect --format "{{index .Config.Labels \"$LABEL\"}}" "$1")" = "$SUITE" ]
}
stop() {
  local container remaining status=0
  for container in "${CONTAINERS[@]}"; do
    if docker container inspect "$container" >/dev/null 2>&1; then
      if ! owned "$container"; then echo 'refusing to delete a foreign container' >&2; status=1; continue; fi
      docker rm -fv "$container" >/dev/null || status=1
    fi
  done
  remaining=$(docker ps -aq --filter "label=$LABEL=$SUITE") || status=1
  [ -z "$remaining" ] || status=1
  return "$status"
}
case "$1" in
  stop) stop; exit 0 ;;
  seed-future)
    owned "$CONTAINER" || fail 'refusing to seed a foreign container'
    # Only the disposable container has the bootstrap credential. Never pass it
    # to the application, the reader descriptor or a command-line argument.
    docker exec -i "$CONTAINER" bash -s <<'SEED'
set -euo pipefail
request() {
  curl -fsS --max-time 15 -K - -H 'Content-Type: application/json' "$@" \
    <<<"user = \"elastic:${ELASTIC_PASSWORD:?}\""
}
base=http://127.0.0.1:9200
request -X PUT "$base/addp_future.v1" -d '{"settings":{"number_of_replicas":0},"mappings":{"properties":{"marker":{"type":"keyword"}}}}' >/dev/null
request -X PUT "$base/addp_future.v1/_create/1?refresh=true" -d '{"marker":"after-root-grant"}' >/dev/null
request -X PUT "$base/addp_hidden.v1" -d '{"settings":{"index.hidden":true,"number_of_replicas":0}}' >/dev/null
request -X POST "$base/_aliases" -d '{"actions":[{"add":{"index":"addp_orders.v1","alias":"addp_alias.v1"}}]}' >/dev/null
request "$base/_resolve/index/*?expand_wildcards=all"
SEED
    exit 0 ;;
  start) ;;
  *) fail 'usage: start|seed-future|stop' ;;
esac
for container in "${CONTAINERS[@]}"; do
  if docker container inspect "$container" >/dev/null 2>&1; then fail 'refusing to reuse an existing container'; fi
done
# A descriptor contains the reader credential and must stay in the lifecycle's secret partition.
python3 - <<'PY'
import os, stat
from pathlib import Path
root = Path(os.environ['ADDP_ONLINE_SECRET_DIR']).resolve(strict=True)
output = Path(os.environ['ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE'])
if not output.is_absolute() or output.parent.resolve() != root or output.exists() or output.is_symlink():
    raise SystemExit('descriptor must be a new file directly inside the secret directory')
if stat.S_IMODE(root.stat().st_mode) != 0o700:
    raise SystemExit('secret directory must have mode 0700')
spark = root / 'spark-engine.json'
if spark.exists() or spark.is_symlink():
    raise SystemExit('Spark descriptor must be a new secret file')
import socket
for port in (7077, 10000, 18080, 18081):
    with socket.socket() as probe: probe.bind(('127.0.0.1', port))
PY
export ELASTICSEARCH_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
export ELASTICSEARCH_READER_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
export ELASTICSEARCH_READER_USER=addp_business_reader
IMAGE=$(docker compose --env-file "$ROOT_DIR/business/.env.example" -f "$ROOT_DIR/business/docker-compose.yml" config --format json |
  python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["elasticsearch"]["image"])')
[[ "$IMAGE" =~ ^docker\.elastic\.co/elasticsearch/elasticsearch:[0-9.]+@sha256:[a-f0-9]{64}$ ]] || fail 'Elasticsearch image must be fixed to the official digest'
SPARK_IMAGE=$(docker compose --env-file "$ROOT_DIR/business/.env.example" -f "$ROOT_DIR/business/docker-compose.yml" config --format json |
  python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["spark-master"]["image"])')
[[ "$SPARK_IMAGE" =~ ^apache/spark:3\.5\.0-scala2\.12-java11-python3-ubuntu@sha256:[a-f0-9]{64}$ ]] || fail 'Spark image must be fixed to the official digest'
created=0
finish_start() {
  local status=$?
  trap - EXIT INT TERM
  if [ "$status" -ne 0 ] && [ "$created" -eq 1 ]; then stop || status=1; fi
  unset ELASTIC_PASSWORD ELASTICSEARCH_PASSWORD ELASTICSEARCH_READER_PASSWORD
  exit "$status"
}
trap finish_start EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
# Claim cleanup before run: Docker can create the container and then fail to start it.
created=1
export ELASTIC_PASSWORD="$ELASTICSEARCH_PASSWORD"
docker run -d --name "$CONTAINER" --label "$LABEL=$SUITE" \
  --publish '127.0.0.1::9200' --env ELASTIC_PASSWORD \
  --env discovery.type=single-node --env xpack.security.enabled=true \
  --env xpack.security.http.ssl.enabled=false --env 'ES_JAVA_OPTS=-Xms512m -Xmx512m' \
  --tmpfs /usr/share/elasticsearch/data:mode=1777 --memory 2g "$IMAGE" >/dev/null
export ELASTICSEARCH_FIXTURE_ENDPOINT=$(docker port "$CONTAINER" 9200/tcp)
python3 - <<'PYPORT'
import os, re
match = re.fullmatch(r'127\.0\.0\.1:([0-9]+)', os.environ['ELASTICSEARCH_FIXTURE_ENDPOINT'])
if not match or not 1024 <= int(match[1]) <= 65535:
    raise SystemExit('fixture must expose one random loopback port')
PYPORT
export ELASTICSEARCH_ENDPOINT="http://$ELASTICSEARCH_FIXTURE_ENDPOINT"
python3 "$ROOT_DIR/business/elasticsearch/init.py"
docker run -d --name addp-elasticsearch-online-master --label "$LABEL=$SUITE" --network host --user root --memory 2g \
  --entrypoint bash "$SPARK_IMAGE" -c '
    set -e
    /opt/spark/sbin/start-master.sh --host 127.0.0.1 --port 7077 --webui-port 18080
    exec tail -f /dev/null' >/dev/null
docker run -d --name addp-elasticsearch-online-worker --label "$LABEL=$SUITE" --network host --user root --memory 3g \
  --entrypoint /opt/spark/bin/spark-class "$SPARK_IMAGE" org.apache.spark.deploy.worker.Worker \
    --host 127.0.0.1 --cores 2 --memory 2g --webui-port 18081 spark://127.0.0.1:7077 >/dev/null
python3 - <<'PY'
import json, os, time, urllib.request
from pathlib import Path
deadline = time.monotonic() + 120
while time.monotonic() < deadline:
    try:
        with urllib.request.urlopen('http://127.0.0.1:18080/json/', timeout=5) as response: master = json.load(response)
        if master.get('status') == 'ALIVE' and master.get('aliveworkers') == 1: break
    except (OSError, ValueError): pass
    time.sleep(1)
else: raise SystemExit('Spark Standalone readiness timed out')
endpoint = os.environ['ELASTICSEARCH_FIXTURE_ENDPOINT']
value = {'name': 'Hosted Elasticsearch', 'engine_type': 'elasticsearch', 'engine_origin': 'general',
         'description': 'Disposable Business Elasticsearch document samples for Online acceptance',
         'connection_info': {'endpoint': 'http://' + endpoint, 'user': os.environ['ELASTICSEARCH_READER_USER'],
                             'password': os.environ['ELASTICSEARCH_READER_PASSWORD']}}
fd = os.open(os.environ['ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE'], os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, 'w') as stream:
    json.dump(value, stream)
value = {'name': 'Hosted Spark', 'engine_type': 'spark', 'engine_origin': 'general',
         'description': 'Disposable ES distributed Spark acceptance',
         'connection_info': {'host': '127.0.0.1', 'port': 7077, 'web_ui_url': 'http://127.0.0.1:18080'}}
fd = os.open(Path(os.environ['ADDP_ONLINE_SECRET_DIR']) / 'spark-engine.json', os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, 'w') as stream: json.dump(value, stream)
PY
echo 'Disposable Business Elasticsearch samples ready'
