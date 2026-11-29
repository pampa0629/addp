#!/usr/bin/env bash
# Managed single-node KRaft deployment. Connect and Transfer speak the Kafka protocol.
set -euo pipefail
umask 077
export PATH="/opt/kafka/bin:$PATH"
admin=${INFRA_KAFKA_ADMIN_USERNAME:?}
password=${INFRA_KAFKA_ADMIN_PASSWORD:?}
broker=platform-broker:29092

if [[ ${INFRA_KAFKA_SECURITY_PROTOCOL,,} != sasl_plaintext || ${INFRA_KAFKA_SASL_MECHANISM,,} != scram-sha-256 ]]; then
  echo "The single-node Kafka profile uses SASL_PLAINTEXT and SCRAM-SHA-256." >&2
  exit 1
fi
# The bootstrap principal is used in JAAS option names and kafka-storage's
# comma-separated SCRAM format. setup-env generates bootstrap-safe secrets.
if [[ ! $admin =~ ^[a-zA-Z0-9_-]+$ || $admin == transfer || $admin == connect || ! $password =~ ^[a-zA-Z0-9_./+=:@%-]+$ ]]; then
  echo "Invalid Kafka bootstrap principal or secret for the single-node profile; use setup-env.sh." >&2
  exit 1
fi

if [[ $1 == health ]]; then
  exec kafka-topics.sh --bootstrap-server "$broker" --command-config /tmp/addp-kafka-admin.properties --list >/dev/null
fi
config=/tmp/addp-kafka-admin.properties
cat >"$config" <<CONFIG
security.protocol=SASL_PLAINTEXT
sasl.mechanism=SCRAM-SHA-256
sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username="$admin" password="$password";
request.timeout.ms=5000
default.api.timeout.ms=10000
CONFIG
case "$1" in
start)
  data=/var/lib/kafka/data
  properties=/tmp/addp-kafka-server.properties
  cat >"$properties" <<CONFIG
process.roles=broker,controller
node.id=1
controller.listener.names=CONTROLLER
controller.quorum.bootstrap.servers=127.0.0.1:9093
listeners=INTERNAL://:29092,EXTERNAL://:9092,CONTROLLER://127.0.0.1:9093
advertised.listeners=INTERNAL://platform-broker:29092,EXTERNAL://localhost:${INFRA_KAFKA_PORT:?}
listener.security.protocol.map=INTERNAL:SASL_PLAINTEXT,EXTERNAL:SASL_PLAINTEXT,CONTROLLER:SASL_PLAINTEXT
inter.broker.listener.name=INTERNAL
sasl.enabled.mechanisms=SCRAM-SHA-256
sasl.mechanism.inter.broker.protocol=SCRAM-SHA-256
sasl.mechanism.controller.protocol=PLAIN
listener.name.controller.sasl.enabled.mechanisms=PLAIN
listener.name.controller.plain.sasl.jaas.config=org.apache.kafka.common.security.plain.PlainLoginModule required username="$admin" password="$password" user_$admin="$password";
listener.name.internal.scram-sha-256.sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username="$admin" password="$password";
listener.name.external.scram-sha-256.sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required;
authorizer.class.name=org.apache.kafka.metadata.authorizer.StandardAuthorizer
super.users=User:$admin
allow.everyone.if.no.acl.found=false
auto.create.topics.enable=false
log.dirs=$data
offsets.topic.replication.factor=1
transaction.state.log.replication.factor=1
transaction.state.log.min.isr=1
CONFIG
  if [[ ! -f "$data/meta.properties" ]]; then
    [[ -z $(ls -A "$data") ]] || { echo 'Kafka data directory is nonempty and lacks meta.properties.' >&2; exit 1; }
    kafka-storage.sh format --standalone -t "$(kafka-storage.sh random-uuid)" -c "$properties" \
      --add-scram "SCRAM-SHA-256=[name=$admin,password=$password]" >/dev/null
  fi
  exec kafka-server-start.sh "$properties"
  ;;
init)
  trap 'rm -f "$config" /tmp/addp-kafka-user.properties' EXIT
  args=(--bootstrap-server "$broker" --command-config "$config")
  users=$(kafka-configs.sh "${args[@]}" --describe --entity-type users)
  for principal in connect transfer; do
    if grep -Fq "SCRAM credential configs for user-principal '$principal' are " <<<"$users"; then continue; fi
    key=INFRA_KAFKA_${principal^^}_PASSWORD
    secret=${!key:?}
    # kafka-configs reads Java properties, for which backslashes are escapes.
    [[ "$secret" != *$'\n'* && "$secret" != *$'\r'* ]] || { echo "Invalid multiline broker password" >&2; exit 1; }
    printf 'SCRAM-SHA-256=password=%s\n' "${secret//\\/\\\\}" >/tmp/addp-kafka-user.properties
    kafka-configs.sh "${args[@]}" --alter --entity-type users --entity-name "$principal" --add-config-file /tmp/addp-kafka-user.properties >/dev/null
  done
  topic() {
    kafka-topics.sh "${args[@]}" --create --if-not-exists --topic "$1" --partitions "$2" \
      --replication-factor "${INFRA_KAFKA_INTERNAL_REPLICATION_FACTOR:?}" --config cleanup.policy=compact --config min.cleanable.dirty.ratio=0.1 >/dev/null
  }
  topic "$KAFKA_CONNECT_CONFIG_TOPIC" 1
  topic "$KAFKA_CONNECT_OFFSET_TOPIC" 25
  topic "$KAFKA_CONNECT_STATUS_TOPIC" 5
  acl() { kafka-acls.sh "${args[@]}" --add "$@" >/dev/null; }
  for t in "$KAFKA_CONNECT_CONFIG_TOPIC" "$KAFKA_CONNECT_OFFSET_TOPIC" "$KAFKA_CONNECT_STATUS_TOPIC"; do
    acl --allow-principal User:connect --topic "$t" --operation Read --operation Write --operation Describe
  done
  acl --allow-principal User:connect --group "$KAFKA_CONNECT_GROUP_ID" --operation Read --operation Describe
  acl --allow-principal User:connect --cluster --operation Describe
  acl --allow-principal User:connect --resource-pattern-type prefixed --topic "$INFRA_KAFKA_CDC_TOPIC_PREFIX" --operation Write --operation Describe
  acl --allow-principal User:transfer --resource-pattern-type prefixed --topic "$INFRA_KAFKA_CDC_TOPIC_PREFIX" --operation Read --operation Describe
  acl --allow-principal User:transfer --resource-pattern-type prefixed --group "$INFRA_KAFKA_CDC_CONSUMER_GROUP_PREFIX" --operation Read --operation Describe
  acl --allow-principal User:transfer --resource-pattern-type prefixed --topic __addp_dlq. --operation Create --operation Write --operation Read --operation Describe --operation DescribeConfigs
  echo "Apache Kafka internal topics and scoped principals are ready."
  ;;
*) echo 'Expected start, health or init.' >&2; exit 2 ;;
esac
