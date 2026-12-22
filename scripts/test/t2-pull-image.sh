# The owner supplies compose() with its own project and pinned Compose file.
# Retry only preparation. Never repeat up, provisioning, or a contract test.
t2_pull_image() {
    local service=$1 output status delay
    if output=$(compose pull --policy missing "$service" 2>&1); then
        printf '%s\n' "$output" >&2
        return 0
    else
        status=$?
    fi
    printf '%s\n' "$output" >&2
    local reason="$output"
    # A source switch requires the final error itself to be a registry limit.
    if [[ -n ${2:-} ]]; then reason=${output##*$'\n'}; fi
    if ! grep -Eq '(^|[[:space:]])toomanyrequests: (Rate exceeded|Data limit exceeded)[[:space:]]*$' <<< "$reason"; then
        return "$status"
    fi
    # Stagger concurrent runners sharing the public registry quota.
    delay=$((5 + RANDOM % 10))
    printf 'T2 %s pull rate limited (exit %d), retrying once in %ds\n' "$service" "$status" "$delay" >&2
    sleep "$delay"
    if [[ -n ${2:-} ]]; then
        "$2" || return $?
    fi
    compose pull --policy missing "$service"
}
