#!/usr/bin/env bash
# Real continuous execution events on a disposable Hosted deployment.
# ADDP_ONLINE_SUITES=transfer-continuous-events
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=transfer-continuous-events
HOSTED_FIXTURE_CONTAINERS=(addp-continuous-pg-online-disposable addp-continuous-kafka-online-disposable)
stop_online_fixture() {
  run_logged bash business/scripts/online-continuous-fixture.sh stop
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
continuous_case=${ADDP_ONLINE_CONTINUOUS_CASE:-full}
case "$continuous_case" in
  full) ;;
  infra-broker-providers|infra-broker-graceful-stop|infra-broker-dlq)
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
if [[ "$continuous_case" == full || "$continuous_case" == infra-broker-dlq ]]; then engines+=(kafka); fi
run_logged python3 -c 'import importlib,sys; from pathlib import Path; module=importlib.import_module("scripts.test.online-engine-registration"); [module.load_descriptor(Path(sys.argv[1])/f"continuous-{kind}.json") for kind in sys.argv[2:]]' "$ADDP_ONLINE_SECRET_DIR" "${engines[@]}"
application_owned=1
hosted_start_native_modules -security -transfer -monitor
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
