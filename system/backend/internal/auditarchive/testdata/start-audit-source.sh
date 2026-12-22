#!/usr/bin/env bash
# Called only by TestIndependentAuditReceiverAgainstPostgres after it owns the
# callback listener. The parent gate cleans up this source via its Docker cidfile.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${ADDP_AUDIT_ARCHIVE_INTEGRATION:-} == 1 ]] || exit 2
RECEIVER_ADDRESS=$1
[[ "$RECEIVER_ADDRESS" =~ ^127\.0\.0\.1:[0-9]+$ ]] || exit 2
WORK_DIR=${ADDP_AUDIT_TEST_DIR:?}
OWNER=${ADDP_AUDIT_TEST_OWNER:?}
IMAGE="addp-audit-archive-minio:$OWNER"
# A is a separate, owned source with the unmodified native disk webhook queue.
A_PORT=$(python3 - <<'PYPORT'
import socket
with socket.socket() as sock:
    sock.bind(('127.0.0.1', 0))
    print(sock.getsockname()[1])
PYPORT
)
A_ID=$(docker run -d --cidfile "$WORK_DIR/source.cid" --label "addp.test.audit-archive=$OWNER" --network host --tmpfs /data:rw --tmpfs /queue:rw --memory 512m \
    -v "$WORK_DIR/certs:/root/.minio/certs/CAs:ro" \
    -e MINIO_ROOT_USER=owned-source-root -e MINIO_ROOT_PASSWORD=owned-source-test-secret \
    -e MINIO_AUDIT_WEBHOOK_ENABLE=on -e "MINIO_AUDIT_WEBHOOK_ENDPOINT=https://$RECEIVER_ADDRESS/api/v1/internal/audit-receipts" \
    -e 'MINIO_AUDIT_WEBHOOK_AUTH_TOKEN=Bearer owned-fixture-receiver-token-32-characters' \
    -e MINIO_AUDIT_WEBHOOK_QUEUE_DIR=/queue -e MINIO_AUDIT_WEBHOOK_QUEUE_SIZE=10000 \
    -e MINIO_AUDIT_WEBHOOK_MAX_RETRY=0 -e MINIO_AUDIT_WEBHOOK_RETRY_INTERVAL=100ms \
    -e MINIO_AUDIT_WEBHOOK_HTTP_TIMEOUT=2s -e MINIO_AUDIT_WEBHOOK_BATCH_SIZE=1 \
    "$IMAGE" server --address "127.0.0.1:$A_PORT" --console-address 127.0.0.1:0 /data)
for iteration in $(seq 1 60); do
    if docker exec "$A_ID" curl -fsS "http://127.0.0.1:$A_PORT/minio/health/ready" >/dev/null 2>&1; then break; fi
    [ "$iteration" -lt 60 ] || { echo "Owned audit source not ready" >&2; exit 1; }
    sleep 1
done
docker exec "$A_ID" mc alias set owned-source "http://127.0.0.1:$A_PORT" owned-source-root owned-source-test-secret >/dev/null
A_DEPLOYMENT=$(docker exec "$A_ID" mc admin info --json owned-source | python3 -c 'import json,sys; p=json.load(sys.stdin); d=p["info"]["deploymentID"]; assert d; print(d)')
printf '127.0.0.1:%s %s\n' "$A_PORT" "$A_DEPLOYMENT"
