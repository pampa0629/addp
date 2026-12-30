#!/bin/sh
# Redis native ACL bootstrap; observation records live only in the Redis volume.
set -eu
scope=${1:?Explicit Redis scope required}
shift
case "$scope" in infra|business) ;; *) echo 'Redis authentication scope rejected' >&2; exit 1 ;; esac
server_user=redis
run_uid=$(id -u)
run_gid=$(id -g)
if [ "$scope" = infra ]; then
  case "${ADDP_INFRA_CACHE_PROVIDER:-redis}" in
    redis) ;;
    valkey) server_user=valkey ;;
    *) echo 'Unsupported Infra cache provider' >&2; exit 1 ;;
  esac
fi
umask 077
directory=/data/.addp-redis-observation
mkdir -p /run/addp-redis
acl=/run/addp-redis/users.acl
hash() { printf %s "$1" | sha256sum | cut -d ' ' -f 1; }
if [ "$scope" = infra ]; then
  : "${REDIS_PASSWORD:?Redis deployment password required}"
  printf 'user default on #%s ~addp:* ~system:* ~ratelimit:* ~meta:* ~manager:tenant_* ~manager:cache:* &* +@all\n' "$(hash "$REDIS_PASSWORD")" > "$acl"
  if [ -n "${MANAGER_SEARCH_REDIS_PASSWORD:-}" ]; then
    [ "$MANAGER_SEARCH_REDIS_PASSWORD" != "$REDIS_PASSWORD" ] || { echo 'Manager search requires an independent credential' >&2; exit 1; }
    printf 'user manager_search reset on #%s ~manager:search:* +hello +ping +select +info|server +client|setname +client|setinfo +get +set +del +pexpireat +hget +hset +hdel +hmget +hgetall +zadd +zrem +zrangebyscore +time +eval +evalsha +script|load\n' \
      "$(hash "$MANAGER_SEARCH_REDIS_PASSWORD")" >> "$acl"
    unset MANAGER_SEARCH_REDIS_PASSWORD
  fi
  if [ -n "${DEVELOP_ADMISSION_REDIS_PASSWORD:-}" ]; then
    [ "$DEVELOP_ADMISSION_REDIS_PASSWORD" != "$REDIS_PASSWORD" ] || { echo 'Develop admission requires an independent credential' >&2; exit 1; }
    printf 'user addp_develop_admission reset resetchannels on #%s &develop:file:admission +subscribe +ping\n' \
      "$(hash "$DEVELOP_ADMISSION_REDIS_PASSWORD")" >> "$acl"
    unset DEVELOP_ADMISSION_REDIS_PASSWORD
  fi
  if [ -n "${ADDP_INFRA_REDIS_CONFIG_PASSWORD:-}" ]; then
    printf 'user addp_infra_config reset on #%s +hello +ping +info +config|get +config|set +config|rewrite\n' \
      "$(hash "$ADDP_INFRA_REDIS_CONFIG_PASSWORD")" >> "$acl"
  fi
  config_file=/data/infra-redis.conf
  if [ ! -e "$config_file" ]; then
    (set -C; : > "$config_file")
  fi
  [ ! -L "$config_file" ] && [ -f "$config_file" ]
  if [ "$run_uid" = 0 ]; then
    chown "$server_user:$server_user" "$config_file"
  else
    [ "$run_uid" = "$(id -u "$server_user")" ] && [ "$run_gid" = "$(id -g "$server_user")" ]
  fi
  chmod 600 "$config_file"
else
  : "${BUSINESS_REDIS_ADMIN_PASSWORD:?Business Redis admin password required}"
  : "${BUSINESS_REDIS_READER_PASSWORD:?Business Redis reader password required}"
  printf 'user default off\nuser addp_business_admin on #%s ~* &* +@all\n' "$(hash "$BUSINESS_REDIS_ADMIN_PASSWORD")" > "$acl"
  printf 'user addp_business_reader on #%s ~* -@all +hello +ping +select +client|setname +client|setinfo +dbsize +type +pttl +ttl +exists +scan +get +strlen +getrange +hget +hmget +hgetall +hlen +hscan +lrange +llen +smembers +scard +sscan +zrange +zcard +zscore +zscan +xrange +xlen\n' "$(hash "$BUSINESS_REDIS_READER_PASSWORD")" >> "$acl"
fi
append_observer() {
  if [ -e "$directory" ] || [ -L "$directory" ]; then
    [ ! -L "$directory" ] && [ -d "$directory" ] &&
      [ "$run_uid" = 0 ] || [ "$(stat -c %u "$directory")" = "$run_uid" ] && [ "$(stat -c %a "$directory")" = 700 ] || return 1
  else
    mkdir "$directory" && {
      if [ "$run_uid" = 0 ]; then chown "$server_user:$server_user" "$directory"; fi
    } && chmod 700 "$directory" || return 1
  fi
  record="$directory/account.record"
  if [ -e "$record" ] || [ -L "$record" ]; then
  [ ! -L "$record" ] && [ -f "$record" ] &&
    [ "$(stat -c %u "$record")" = "$(id -u "$server_user")" ] &&
    [ "$(stat -c %a "$record")" = 600 ] && [ "$(stat -c %h "$record")" = 1 ] &&
    [ "$(stat -c %s "$record")" -le 1024 ] && [ "$(wc -l < "$record" | tr -d ' ')" = 2 ] &&
    head -n 1 "$record" | grep -Eq "^addp[.]redis-observation/v1:$scope:[0-9a-f]{64}$" || return 1
  rule=$(tail -n 1 "$record")
  printf '%s\n' "$rule" | grep -Eq "^user addp_${scope}_observer reset (off|on #[0-9a-f]{64} \+hello \+ping \+info)$" || return 1
  printf '%s\n' "$rule" >> "$acl"
  fi
}
append_observer || echo 'Redis observation record rejected; optional observer disabled, core authentication preserved' >&2
if [ "$run_uid" = 0 ]; then
  chown -R "$server_user:$server_user" /run/addp-redis
fi
set -- --bind 0.0.0.0 --protected-mode yes --aclfile "$acl" "$@"
if [ "$scope" = infra ]; then
  set -- "$config_file" "$@"
fi
exec "${server_user}-server" "$@"
