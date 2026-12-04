#!/usr/bin/env bash
# Real continuous execution events on a disposable Hosted deployment.
# ADDP_ONLINE_SUITES=transfer-continuous-events
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=transfer-continuous-events
HOSTED_FIXTURE_CONTAINERS=(addp-continuous-pg-online-disposable addp-continuous-kafka-online-disposable)
continuous_case=${ADDP_ONLINE_CONTINUOUS_CASE:-full}
if [[ "$continuous_case" == mysql-target ]]; then
  export ADDP_ONLINE_TEST_RUN_ID="cdc-mysql-${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}"
  HOSTED_FIXTURE_CONTAINERS+=(addp-continuous-mysql-online-disposable addp-cdc-image-registry)
  HOSTED_FIXTURE_COMPOSE_PROJECTS=(addp-platform)
fi
compose_mysql_cdc() {
  docker compose -f "$ROOT_DIR/docker-compose.yml" -f "$SCRIPT_DIR/docker-compose.continuous-mysql-t4.yml" "$@"
}
stop_online_fixture() {
  local status=0
  if [[ "$continuous_case" == mysql-target ]]; then
    run_logged bash business/scripts/online-continuous-fixture.sh stop-mysql || status=1
    if docker container inspect addp-cdc-image-registry >/dev/null 2>&1; then
      [[ $(docker inspect -f '{{ index .Config.Labels "com.addp.online-run" }}' addp-cdc-image-registry) == "$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT" ]] || return 1
      run_logged docker rm -fv addp-cdc-image-registry || status=1
    fi
  fi
  run_logged bash business/scripts/online-continuous-fixture.sh stop || status=1
  return "$status"
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
case "$continuous_case" in
  full) ;;
  mysql-target|infra-broker-providers|infra-broker-graceful-stop|infra-broker-dlq)
    case "${ADDP_ONLINE_SELECTED_MESSAGE_PROVIDER:?}" in
      redpanda|kafka) export ADDP_INFRA_MESSAGE_PROVIDER="$ADDP_ONLINE_SELECTED_MESSAGE_PROVIDER" ;;
      *) fail 'unknown Infra broker selection' ;;
    esac
    export INFRA_KAFKA_ADMIN_PASSWORD="$(openssl rand -hex 24)"
    export INFRA_KAFKA_CONNECT_PASSWORD="$(openssl rand -hex 24)"
    export INFRA_KAFKA_TRANSFER_PASSWORD="$(openssl rand -hex 24)"
    for key in INFRA_KAFKA_ADMIN_PASSWORD INFRA_KAFKA_CONNECT_PASSWORD INFRA_KAFKA_TRANSFER_PASSWORD; do
      printf '::add-mask::%s\n' "${!key}"
    done
    ;;
  *) fail 'unknown continuous acceptance case' ;;
esac
# Real windows may reset after missed samples; include evaluator reconstruction and the full CDC closure.
export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=1700
export MONITOR_URL=http://127.0.0.1:8100
export CONSOLE_URL=http://127.0.0.1:5170
export SECURITY_URL=http://127.0.0.1:8194
# Only this disposable deployment delivers signed alerts to its loopback receiver.
export MONITOR_WEBHOOK_ALLOW_PRIVATE_NETWORKS=true
export TRANSFER_CONTINUOUS_LEASE_DURATION=8s TRANSFER_CONTINUOUS_HEARTBEAT_INTERVAL=2s
export TRANSFER_CONTINUOUS_CLAIM_INTERVAL=500ms
infra_owned=1
hosted_start_platform_infra
ADDP_ONLINE_SCAN_POSTGRES_ID=$(docker inspect --format '{{.Id}}' addp-postgres)
[[ "$ADDP_ONLINE_SCAN_POSTGRES_ID" =~ ^[0-9a-f]{64}$ ]] || fail 'Hosted scan requires the exact Infra PostgreSQL container ID'
export ADDP_ONLINE_SCAN_POSTGRES_ID
if [[ "$continuous_case" != full ]]; then
  selected=$ADDP_INFRA_MESSAGE_PROVIDER
  other=redpanda
  if [[ "$selected" == redpanda ]]; then other=kafka; fi
  for service in "$other" "$other-init"; do
    ! docker container inspect "addp-$service" >/dev/null 2>&1 || fail 'unselected Infra broker service exists'
  done
  ADDP_ONLINE_SELECTED_BROKER_ID=$(docker inspect --format '{{.Id}}' "addp-$selected")
  [[ "$ADDP_ONLINE_SELECTED_BROKER_ID" =~ ^[0-9a-f]{64}$ ]] || fail 'Hosted requires the exact selected broker'
  [[ $(docker inspect --format '{{.State.ExitCode}}/{{.State.Status}}' "addp-$selected-init") == 0/exited ]] ||
    fail 'selected broker initializer did not succeed'
  export ADDP_ONLINE_SELECTED_BROKER_ID
else
  ADDP_ONLINE_DLQ_REDPANDA_ID=$(docker inspect --format '{{.Id}}' addp-redpanda)
  [[ "$ADDP_ONLINE_DLQ_REDPANDA_ID" =~ ^[0-9a-f]{64}$ ]] || fail 'Hosted DLQ requires the exact Infra Kafka container ID'
  export ADDP_ONLINE_DLQ_REDPANDA_ID
fi
ADDP_ONLINE_CDC_CONNECT_ID=$(docker inspect --format '{{.Id}}' addp-kafka-connect)
[[ "$ADDP_ONLINE_CDC_CONNECT_ID" =~ ^[0-9a-f]{64}$ ]] || fail 'CDC metrics require the exact Hosted Connect container ID'
export ADDP_ONLINE_CDC_CONNECT_ID
if [[ "$continuous_case" != full ]]; then
  [[ $(git rev-parse HEAD) == "${GITHUB_SHA:?}" ]] || fail 'CDC provider source identity mismatch'
  [[ $(docker inspect --format '{{.State.Health.Status}}' "$ADDP_ONLINE_SELECTED_BROKER_ID") == healthy ]] ||
    fail 'selected broker is unhealthy'
  docker run --rm --network addp-network --entrypoint /usr/bin/rpk "$REDPANDA_IMAGE"     topic describe "$KAFKA_CONNECT_CONFIG_TOPIC" --print-partitions --format json     -X brokers=platform-broker:29092 -X "user=$INFRA_KAFKA_ADMIN_USERNAME"     -X "pass=$INFRA_KAFKA_ADMIN_PASSWORD" -X sasl.mechanism=SCRAM-SHA-256 |
    jq -e 'length == 1 and .[0].partitions[0].high_watermark >= 0' >/dev/null
  docker exec "$ADDP_ONLINE_CDC_CONNECT_ID" curl -fsS --max-time 10 http://127.0.0.1:8083/ |
    jq -e '.version | type == "string"' >/dev/null
  printf 'provider=%s\nfixed_source=%s\ninitializer=passed\nscram_broker_metadata=passed\nconnect_http=passed\n'     "$selected" "$GITHUB_SHA" | tee "$ADDP_ONLINE_ARTIFACT_DIR/infra-broker-ready.txt"
fi
fixture_owned=1
run_logged bash business/scripts/online-continuous-fixture.sh start
# Reject invalid private descriptors before spending time on application builds.
engines=(pg)
if [[ "$continuous_case" == mysql-target ]]; then
  run_logged bash business/scripts/online-continuous-fixture.sh start-mysql
  engines+=(mysql)
fi
if [[ "$continuous_case" == full || "$continuous_case" == infra-broker-dlq ]]; then engines+=(kafka); fi
run_logged python3 -c 'import importlib,sys; from pathlib import Path; module=importlib.import_module("scripts.test.online-engine-registration"); [module.load_descriptor(Path(sys.argv[1])/f"continuous-{kind}.json") for kind in sys.argv[2:]]' "$ADDP_ONLINE_SECRET_DIR" "${engines[@]}"
if [[ "$continuous_case" == mysql-target ]]; then
  mkdir -p "$ADDP_ONLINE_SECRET_DIR/cdc-signer" "$ADDP_ONLINE_SECRET_DIR/cdc-guard-classes"
  run_logged javac --release 17 -d "$ADDP_ONLINE_SECRET_DIR/cdc-guard-classes" transfer/connect/src/io/addp/cdc/*.java transfer/connect/test/SourceLeaseProbe.java
  (umask 077; openssl genpkey -algorithm ED25519 -out "$ADDP_ONLINE_SECRET_DIR/cdc-signer/key.pem")
  openssl pkey -in "$ADDP_ONLINE_SECRET_DIR/cdc-signer/key.pem" -pubout -out "$ADDP_ONLINE_SECRET_DIR/cdc-source-public.pem"
  export REGISTRY=localhost:5001 IMAGE_TAG=latest
  export GOWORK="$ADDP_ONLINE_SECRET_DIR/go.work" GOMODCACHE="$ROOT_DIR/.gomodcache"
  cp "$ROOT_DIR/go.work.sum" "${GOWORK}.sum"
  go_modules=()
  while IFS= read -r module; do go_modules+=("$ROOT_DIR/$(dirname "$module")"); done < <(git ls-files -- 'go.mod' '**/go.mod')
  run_logged go work init "${go_modules[@]}"
  run_logged docker run -d --name addp-cdc-image-registry --label "com.addp.online-run=$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT" -p 127.0.0.1:5001:5000 registry:2
  curl --fail --silent --show-error --retry 20 --retry-connrefused http://127.0.0.1:5001/v2/ >/dev/null
  services=(system-backend security-backend gateway meta-backend monitor-backend transfer-backend meta-worker transfer-continuous-worker)
  service_list=$(IFS=,; echo "${services[*]}")
  run_logged make build BUILD_ARGS="--arch amd64 --services $service_list"
  run_logged make build-images IMAGE_BUILD_ARGS="--verify --services $service_list --jobs 1"
  stop_online_application() {
    run_logged compose_mysql_cdc down --volumes --remove-orphans || return 1
    [[ -z $(docker ps -aq --filter label=com.docker.compose.project=addp-platform) ]]
  }
  application_owned=1
  run_logged hosted_prepare_compose_database compose_mysql_cdc "$service_list"
  unset hosted_deploy_password
  run_logged compose_mysql_cdc up -d --no-deps --wait system-backend
  declaration_modules=()
  for service in "${services[@]}"; do
    case "$service" in
      gateway|*-backend) declaration_modules+=("${service%-backend}") ;;
    esac
  done
  publisher=(python3 scripts/prod/publish-module-declarations.py --compose-file "$ROOT_DIR/docker-compose.yml"
             --compose-file "$SCRIPT_DIR/docker-compose.continuous-mysql-t4.yml")
  run_logged "${publisher[@]}" --provision "${declaration_modules[@]}"
  run_logged "${publisher[@]}" "${declaration_modules[@]}"
  for service in "${services[@]:1}"; do run_logged compose_mysql_cdc up -d --no-deps --wait "$service"; done
  for service in system-backend transfer-backend transfer-continuous-worker; do
    cid=$(compose_mysql_cdc ps -q "$service")
    [[ -n "$cid" ]] || fail "missing $service"
    # Check credential delivery inside the deployed processes without printing any values.
    case "$service" in
      system-backend) check='test -r /run/cdc-registrar/pending && test -r /run/cdc-signer/key.pem && test ! -e /run/cdc-approver' ;;
      transfer-backend) check='test -r /run/cdc-approver/pending && test ! -e /run/cdc-signer && test ! -e /run/cdc-registrar' ;;
      transfer-continuous-worker) check='test ! -e /run/cdc-approver && test ! -e /run/cdc-signer && test ! -e /run/cdc-registrar
        test -n "$INFRA_KAFKA_TRANSFER_PASSWORD"
        test -z "${INFRA_KAFKA_ADMIN_PASSWORD+x}${INFRA_KAFKA_CONNECT_PASSWORD+x}${KAFKA_CONNECT_PASSWORD+x}"' ;;
    esac
    run_logged docker exec "$cid" sh -ec "$check"
  done
else
  application_owned=1
  hosted_start_native_modules -security -transfer -monitor
fi
if [[ "$continuous_case" == full ]]; then
  run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
fi
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite transfer-continuous-events --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
: "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN:?independent preparing User required}"
[ "$ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN" != "$ADDP_ONLINE_TEST_USER_ACCESS_TOKEN" ] || fail 'preparing User must differ from the log consumer'
for kind in "${engines[@]}"; do
  result="$ADDP_ONLINE_SECRET_DIR/continuous-$kind.env"
  run_logged python3 scripts/test/online-engine-registration.py \
    --descriptor "$ADDP_ONLINE_SECRET_DIR/continuous-$kind.json" --output "$result"
  source "$result"
  kind_upper=$(printf '%s' "$kind" | tr '[:lower:]' '[:upper:]')
  printf -v "ADDP_ONLINE_CONTINUOUS_${kind_upper}_ENGINE_ID" '%s' "$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  export "ADDP_ONLINE_CONTINUOUS_${kind_upper}_ENGINE_ID"
done
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
if [[ "$continuous_case" != infra-broker-providers ]]; then
  run_logged bash business/scripts/online-continuous-fixture.sh verify-clean
else
  # The proven hard-exit case retains its capture until the owned deployment is destroyed.
  run_logged jq -e --arg provider "$selected" --arg source "$GITHUB_SHA" '
    .result == "passed" and .cleanup == "passed" and .uncertain_mutation == false and
    .infra_broker_cdc.provider == $provider and .infra_broker_cdc.source_commit == $source and
    .cdc_hard_exit.no_destructive_cleanup == true and .cdc_hard_exit.capture_retained == true and
    .cdc_hard_exit.source_slot_count == 1 and .cdc_hard_exit.source_publication_count == 1 and
    .expected_deployment_residuals == 1 and .residual_resources == 1 and
    .cleanup_tasks == [{kind: "cdc", result: "retained_for_deployment",
                       step: "deployment_destruction", task_id: .cdc_hard_exit.task_id}]
  ' "$ADDP_ONLINE_ARTIFACT_DIR/transfer-continuous-events.json"
fi
