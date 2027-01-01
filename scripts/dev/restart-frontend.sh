# Sourced only by restart.sh after acquiring the workspace lifecycle lock.

# The PID file can point to a shell or npm. Signal only its unique Vite listener.
addp_frontend_listener_matches() {
  local name="$1" port="$2" directory="$3" listener="$4" owner
  [[ "$listener" =~ ^[1-9][0-9]+$ ]] || return 1
  owner=$(cat "$ROOT_DIR/.dev-pids/$name-frontend.pid" 2>/dev/null) || return 1
  [[ "$owner" =~ ^[1-9][0-9]+$ ]] || return 1
  addp_process_is_descendant_of "$listener" "$owner" || return 1
  addp_lifecycle_pid_is_owned "$listener" || return 1
  addp_vite_matches "$directory" "$port" "$listener"
}

addp_vite_matches() {
  local directory="$1" port="$2" listener="$3" cwd command
  cwd=$(lsof -nP -a -p "$listener" -d cwd -Fn | sed -n 's/^n//p') || return 1
  [ "$cwd" = "$(cd "$ROOT_DIR/$directory" && pwd -P)" ] || return 1
  command=$(addp_lifecycle_process_command "$listener") || return 1
  case "$command" in
    "node $cwd/node_modules/.bin/vite "*|*/"node $cwd/node_modules/.bin/vite "*) ;;
    *) return 1 ;;
  esac
  [[ " $command " == *" --port $port "* ]] || return 1
  [ "$(port_listeners "$port" | sort -u)" = "$listener" ]
}

addp_restart_frontend() {
  local name="$1" port_env="$2" directory="$3" route="$4"
  local port console_port listener token count path url tool owner
  for tool in npm lsof curl; do
    command -v "$tool" >/dev/null || { echo "缺少 $tool" >&2; return 1; }
  done
  if [ ! -f "$ROOT_DIR/.dev-state/ports.env" ]; then
    echo "$name: 缺少 .dev-state/ports.env，拒绝猜测端口" >&2
    return 1
  fi
  port=$(addp_dev_saved_port "$port_env")
  console_port=$(addp_dev_saved_port CONSOLE_FE_PORT)
  if ! [[ "$port" =~ ^[1-9][0-9]{0,4}$ && "$port" -le 65535 &&
          "$console_port" =~ ^[1-9][0-9]{0,4}$ && "$console_port" -le 65535 &&
          "$port" == "${!port_env:-}" && "$console_port" == "${CONSOLE_FE_PORT:-}" ]]; then
    echo "$name: 前端或 Console 端口记录无效" >&2
    return 1
  fi
  case "$name" in
    console) path=/ ;;
    portal) path=/portal/ ;;
    *) path="/module-ui/$route/" ;;
  esac
  listener=$(port_listeners "$port" | sort -u)
  if [ -n "$listener" ]; then
    if [ ! -x "$ROOT_DIR/$directory/node_modules/.bin/vite" ]; then
      echo "$name: 缺少 Vite，保留现有前端" >&2
      return 1
    fi
    if ! [[ "$listener" =~ ^[1-9][0-9]+$ ]]; then
      echo "$name: 端口 $port 存在多个监听进程，拒绝重载" >&2
      return 1
    fi
    owner=$(cat "$ROOT_DIR/.dev-pids/$name-frontend.pid" 2>/dev/null || true)
    addp_dev_check_vite_directory "$ROOT_DIR/$directory" "$listener" || return 1
    token=$(addp_lifecycle_process_start_token "$listener" || true)
    if [ -z "$token" ] || ! addp_frontend_listener_matches "$name" "$port" "$directory" "$listener" ||
       [ "$(addp_lifecycle_process_start_token "$listener")" != "$token" ]; then
      echo "$name: 无法确认端口 $port 的唯一 Vite 进程归属，拒绝重载" >&2
      return 1
    fi
    echo "$name: 仅停止端口 $port 的 Vite PID $listener"
    kill -TERM "$listener"
    count=0
    while kill -0 "$listener" 2>/dev/null || kill -0 "$owner" 2>/dev/null || addp_dev_port_busy "$port"; do
      if [ "$count" -ge 50 ]; then
        echo "$name: 等待原进程或端口释放超时，未强制停止" >&2
        return 1
      fi
      count=$((count + 1))
      sleep 0.2
    done
  fi

  start_one "$name" "$port" "$directory" "$route" --force
  listener=$(port_listeners "$port" | sort -u)
  if ! addp_frontend_listener_matches "$name" "$port" "$directory" "$listener"; then
    echo "$name: 新前端监听归属校验失败" >&2
    return 1
  fi
  url="http://$FRONTEND_HEALTH_HOST:$console_port$path"
  if ! curl -fsS --connect-timeout 2 --max-time 5 "$url" | grep -F "src=\"${path}@vite/client\"" >/dev/null; then
    echo "$name: Console 入口未返回目标 Vite 页面 $url" >&2
    return 1
  fi
  echo "$name: 前端重载就绪 PID ${listener}，端口 ${port}，入口 $url"
}

# Retire only a confirmed second listener. No process-group signal, PID rewrite,
# dependency installation, cache cleanup or fallback to a module restart.
addp_retire_frontend() {
  local name="$1" port_env="$2" directory="$3" route="$4" port="$5" pid="$6" group="$7"
  local active listener token owner sockets count=0 path console managed_group
  active=$(addp_dev_saved_port "$port_env")
  console=$(addp_dev_saved_port CONSOLE_FE_PORT)
  [[ "$active" =~ ^[1-9][0-9]{0,4}$ && "$active" != "$port" && "$active" == "${!port_env:-}" &&
     "$console" =~ ^[1-9][0-9]{0,4}$ && ( -n "$route" || "$name" == portal ) ]] || {
    echo "$name: 缺少独立的受管端口或模块路由" >&2; return 1
  }
  token=$(addp_lifecycle_process_start_token "$pid")
  listener=$(port_listeners "$active" | sort -u)
  owner=$(cat "$ROOT_DIR/.dev-pids/$name-frontend.pid") || return 1
  path="/module-ui/$route/"
  [ "$name" != portal ] || path=/portal/
  managed_group=$(ps -p "$listener" -o pgid= | tr -d ' ')
  if [[ -z "$token" || "$pid" == "$listener" ]] ||
     ! addp_frontend_listener_matches "$name" "$active" "$directory" "$listener" ||
     addp_process_is_descendant_of "$pid" "$owner" ||
     ! check_url "http://$FRONTEND_HEALTH_HOST:$active$path" ||
     ! curl -fsS --connect-timeout 2 --max-time 5 "http://$FRONTEND_HEALTH_HOST:$console$path" |
       grep -F "src=\"${path}@vite/client\"" >/dev/null; then
    echo "$name: 受管前端归属或入口未通过，保留旧进程" >&2
    return 1
  fi
  if [[ "$(ps -p "$pid" -o uid=,pgid= | awk '{print $1 ":" $2}')" != "$UID:$group" ||
        ! "$managed_group" =~ ^[1-9][0-9]*$ || "$managed_group" == "$group" ]] ||
     ! addp_vite_matches "$directory" "$port" "$pid"; then
    echo "$name: 旧 Vite 身份不符，保留 PID $pid" >&2
    return 1
  fi
  # Require positive evidence of a single idle loopback TCP socket.
  sockets=$(lsof -nP -a -p "$pid" -iTCP -FnT) || return 1
  if [[ "$(printf '%s\n' "$sockets" | grep '^n')" != "n127.0.0.1:$port" ||
        "$(printf '%s\n' "$sockets" | grep '^TST=')" != TST=LISTEN ||
        "$(addp_lifecycle_process_start_token "$pid")" != "$token" ]]; then
    echo "$name: 仍有连接或进程身份变化，保留 PID $pid" >&2
    return 1
  fi
  echo "$name: 仅退出空闲旧 Vite 端口 $port PID $pid PGID $group"
  kill -TERM "$pid" || return 1
  while kill -0 "$pid" 2>/dev/null || addp_dev_port_busy "$port"; do
    (( count < 50 )) || { echo "$name: 旧进程未退出，不强制停止" >&2; return 1; }
    count=$((count + 1))
    sleep 0.2
  done
  addp_frontend_listener_matches "$name" "$active" "$directory" "$listener" &&
    check_url "http://$FRONTEND_HEALTH_HOST:$active$path" &&
    curl -fsS --connect-timeout 2 --max-time 5 "http://$FRONTEND_HEALTH_HOST:$console$path" |
      grep -F "src=\"${path}@vite/client\"" >/dev/null
}
