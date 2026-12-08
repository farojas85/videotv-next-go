#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

ENV_FILE="${SCRIPT_DIR}/.env"
PID_DIR="${SCRIPT_DIR}/.pids"
LOG_DIR="${SCRIPT_DIR}/logs"
API_PID_FILE="${PID_DIR}/api.pid"
WEB_PID_FILE="${PID_DIR}/web.pid"
API_LOG_FILE="${LOG_DIR}/api.log"
WEB_LOG_FILE="${LOG_DIR}/web.log"

usage() {
    cat <<'EOF'
Usage: ./deploy/run-baremetal.sh <command>

Manage bare-metal VideoTV services (Go API + Next.js web).

Commands:
  start      Start Go API and Next.js web in the background.
  stop       Gracefully stop running services and clean up PID files.
  restart    Stop and start services.
  status     Show status, PIDs, Jellyfin state (if active), and API health check.
  logs       Tail API and web logs in real time.
  -h, --help Show this help message and exit.
EOF
}

log_info() {
    printf '[INFO] %s\n' "$*"
}

log_warn() {
    printf '[WARN] %s\n' "$*" >&2
}

log_err() {
    printf '[ERROR] %s\n' "$*" >&2
}

load_env() {
    if [[ -f "${ENV_FILE}" ]]; then
        local line key val
        while IFS= read -r line || [[ -n "${line}" ]]; do
            # Strip trailing carriage return if present.
            line="${line%$'\r'}"
            # Skip blank lines and comments.
            if [[ -z "${line}" || "${line}" =~ ^[[:space:]]*# ]]; then
                continue
            fi
            if [[ "${line}" != *"="* ]]; then
                continue
            fi

            key="${line%%=*}"
            val="${line#*=}"

            # Trim surrounding whitespace on key.
            key="${key#"${key%%[![:space:]]*}"}"
            key="${key%"${key##*[![:space:]]}"}"

            # Strip optional matching single or double quotes around value.
            if [[ "${val}" =~ ^\"(.*)\"$ ]]; then
                val="${BASH_REMATCH[1]}"
            elif [[ "${val}" =~ ^\'(.*)\'$ ]]; then
                val="${BASH_REMATCH[1]}"
            fi

            if [[ "${key}" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
                export "${key}=${val}"
            fi
        done < "${ENV_FILE}"
    fi

    export PORT="${PORT:-8080}"
    export WEB_PORT="${WEB_PORT:-3000}"
    export JELLYFIN_ACTIVE="${JELLYFIN_ACTIVE:-false}"

    if [[ -z "${DATABASE_URL:-}" ]]; then
        export DATABASE_URL="postgres://postgres:${DB_PASSWORD:-password123%40P}@127.0.0.1:5432/videotv?sslmode=disable"
    fi
}

is_truthy() {
    local value="${1:-}"
    value="$(printf '%s' "${value}" | tr '[:upper:]' '[:lower:]')"
    [[ "${value}" == "true" || "${value}" == "1" || "${value}" == "yes" ]]
}

is_running() {
    local pid_file="$1"
    if [[ ! -f "${pid_file}" ]]; then
        return 1
    fi
    local pid
    pid="$(cat "${pid_file}" 2>/dev/null || true)"
    if [[ -z "${pid}" || ! "${pid}" =~ ^[0-9]+$ ]]; then
        return 1
    fi
    kill -0 "${pid}" 2>/dev/null
}

start_services() {
    local api_bin="${REPO_ROOT}/backend-go/bin/videotv-api"
    local web_build="${REPO_ROOT}/frontend-next/.next"

    if [[ ! -x "${api_bin}" ]]; then
        log_err "Backend binary not found: ${api_bin}"
        log_err "Run ./deploy/install-baremetal.sh first."
        exit 1
    fi

    if [[ ! -d "${web_build}" ]]; then
        log_err "Frontend build directory not found: ${web_build}"
        log_err "Run ./deploy/install-baremetal.sh first."
        exit 1
    fi

    mkdir -p "${PID_DIR}" "${LOG_DIR}"

    if is_running "${API_PID_FILE}"; then
        log_info "Go API is already running (PID $(cat "${API_PID_FILE}"))."
    else
        rm -f "${API_PID_FILE}"
        nohup "${api_bin}" >> "${API_LOG_FILE}" 2>&1 </dev/null &
        echo $! > "${API_PID_FILE}"
        log_info "Started Go API (PID $(cat "${API_PID_FILE}"))."
    fi

    if is_running "${WEB_PID_FILE}"; then
        log_info "Next.js web is already running (PID $(cat "${WEB_PID_FILE}"))."
    else
        rm -f "${WEB_PID_FILE}"
        if [[ -f "${REPO_ROOT}/frontend-next/.next/standalone/server.js" ]]; then
            (
                cd "${REPO_ROOT}/frontend-next"
                PORT="${WEB_PORT}" HOSTNAME="127.0.0.1" nohup node .next/standalone/server.js >> "${WEB_LOG_FILE}" 2>&1 </dev/null &
                echo $! > "${WEB_PID_FILE}"
            )
        else
            (
                cd "${REPO_ROOT}/frontend-next"
                PORT="${WEB_PORT}" nohup npm start >> "${WEB_LOG_FILE}" 2>&1 </dev/null &
                echo $! > "${WEB_PID_FILE}"
            )
        fi
        log_info "Started Next.js web (PID $(cat "${WEB_PID_FILE}"))."
    fi

    if is_truthy "${JELLYFIN_ACTIVE}"; then
        if command -v systemctl >/dev/null 2>&1; then
            if ! systemctl is-active --quiet jellyfin; then
                log_warn "JELLYFIN_ACTIVE=true, but systemd service 'jellyfin' is not running."
                log_warn "Start it with: sudo systemctl start jellyfin"
            fi
        else
            log_warn "JELLYFIN_ACTIVE=true, but systemctl is unavailable to verify jellyfin service status."
        fi
    fi

    printf '\nServices started:\n'
    printf '  API: http://127.0.0.1:%s\n' "${PORT}"
    printf '  Web: http://127.0.0.1:%s\n' "${WEB_PORT}"
}

stop_one() {
    local name="$1"
    local pid_file="$2"

    if [[ ! -f "${pid_file}" ]]; then
        log_info "${name} is not running (no PID file)."
        return
    fi

    local pid
    pid="$(cat "${pid_file}" 2>/dev/null || true)"
    if [[ -z "${pid}" || ! "${pid}" =~ ^[0-9]+$ ]] || ! kill -0 "${pid}" 2>/dev/null; then
        rm -f "${pid_file}"
        log_info "${name} is not running (removed stale PID file)."
        return
    fi

    log_info "Stopping ${name} (PID ${pid})..."
    kill -TERM "${pid}" 2>/dev/null || true

    local i
    for i in $(seq 1 25); do
        if ! kill -0 "${pid}" 2>/dev/null; then
            break
        fi
        sleep 0.2
    done

    if kill -0 "${pid}" 2>/dev/null; then
        log_warn "${name} (PID ${pid}) did not stop after SIGTERM; sending SIGKILL."
        kill -KILL "${pid}" 2>/dev/null || true
    fi

    rm -f "${pid_file}"
    log_info "Stopped ${name}."
}

stop_services() {
    stop_one "Go API" "${API_PID_FILE}"
    stop_one "Next.js web" "${WEB_PID_FILE}"
}

status_services() {
    if is_running "${API_PID_FILE}"; then
        printf 'api:      running (PID %s)\n' "$(cat "${API_PID_FILE}")"
    else
        printf 'api:      stopped\n'
    fi

    if is_running "${WEB_PID_FILE}"; then
        printf 'web:      running (PID %s)\n' "$(cat "${WEB_PID_FILE}")"
    else
        printf 'web:      stopped\n'
    fi

    if is_truthy "${JELLYFIN_ACTIVE}"; then
        if command -v systemctl >/dev/null 2>&1; then
            if systemctl is-active --quiet jellyfin; then
                printf 'jellyfin: running (systemd active)\n'
            else
                printf 'jellyfin: stopped (systemd inactive)\n'
            fi
        else
            printf 'jellyfin: unknown (systemctl unavailable)\n'
        fi
    fi

    if command -v curl >/dev/null 2>&1; then
        local health_url="http://127.0.0.1:${PORT}/up"
        if curl -fsS --max-time 2 "${health_url}" >/dev/null 2>&1; then
            printf 'health:   ok (%s)\n' "${health_url}"
        else
            printf 'health:   unreachable (%s)\n' "${health_url}"
        fi
    fi
}

tail_logs() {
    mkdir -p "${LOG_DIR}"
    touch "${API_LOG_FILE}" "${WEB_LOG_FILE}"
    exec tail -f "${API_LOG_FILE}" "${WEB_LOG_FILE}"
}

main() {
    if [[ $# -lt 1 ]]; then
        usage >&2
        exit 1
    fi

    local cmd="$1"
    case "${cmd}" in
        -h|--help)
            usage
            exit 0
            ;;
        start)
            load_env
            start_services
            ;;
        stop)
            load_env
            stop_services
            ;;
        restart)
            load_env
            stop_services
            start_services
            ;;
        status)
            load_env
            status_services
            ;;
        logs)
            load_env
            tail_logs
            ;;
        *)
            log_err "Unknown command: ${cmd}"
            usage >&2
            exit 1
            ;;
    esac
}

main "$@"
