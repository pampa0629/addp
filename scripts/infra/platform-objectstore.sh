#!/usr/bin/env bash
# Resolve the platform S3 service for this installation after loading its environment.
addp_select_objectstore() {
  objectstore_service=${ADDP_INFRA_OBJECTSTORE_PROVIDER:-minio}
  case "$objectstore_service" in
    minio) objectstore_health_path=/minio/health/live; objectstore_client=mc ;;
    rustfs) objectstore_health_path=/health; objectstore_client=rc ;;
    *) echo "Unsupported platform object store provider: $objectstore_service" >&2; return 1 ;;
  esac
}

addp_infra_compose_files() {
  COMPOSE_FILES=(-f docker-compose.infra.yml)
  case "${ADDP_INFRA_CACHE_PROVIDER:-redis}" in
    redis) ;;
    valkey) COMPOSE_FILES+=(-f scripts/infra/valkey-platform.yml) ;;
    *) echo "Unsupported platform cache provider: $ADDP_INFRA_CACHE_PROVIDER" >&2; return 1 ;;
  esac
  case "${ADDP_INFRA_MESSAGE_PROVIDER:-redpanda}" in
    redpanda) ;;
    kafka) COMPOSE_FILES+=(-f scripts/infra/apache-kafka.yml) ;;
    *) echo "Unsupported platform message provider: $ADDP_INFRA_MESSAGE_PROVIDER" >&2; return 1 ;;
  esac
  case "${ADDP_INFRA_SEARCH_PROVIDER:-meilisearch}" in
    meilisearch) ;;
    elasticsearch) COMPOSE_FILES+=(-f scripts/infra/external-elasticsearch.yml) ;;
    *) echo "Unsupported platform search provider: $ADDP_INFRA_SEARCH_PROVIDER" >&2; return 1 ;;
  esac
  if [[ "$objectstore_service" == rustfs ]]; then
    COMPOSE_FILES+=(-f scripts/infra/rustfs-platform.yml)
  fi
}
