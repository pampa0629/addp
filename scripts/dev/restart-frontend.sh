# Sourced only by restart.sh after acquiring the workspace lifecycle lock.

# The PID file can point to a shell or npm. Signal only its unique Vite listener.
addp_frontend_listener_matches() {
  local name="$1" port="$2" directory="$3" listener="$4" cwd command owner
  [[ "$listener" =~ ^[1-9][0-9]+$ ]] || return 1
  owner=$(cat "$ROOT_DIR/.dev-pids/$name-frontend.pid" 2>/dev/null) || return 1
  [[ "$owner" =~ ^[1-9][0-9]+$ ]] || return 1
  addp_process_is_descendant_of "$listener" "$owner" || return 1
  addp_lifecycle_pid_is_owned "$listener" || return 1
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
