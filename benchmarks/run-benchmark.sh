#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
BENCH_DIR="${REPO_ROOT}/benchmarks"
DEPLOY_DIR="${REPO_ROOT}/deploy"
ENV_FILE="${DEPLOY_DIR}/.env"

REQUESTS=2000
CONCURRENCY=50
INSTALL_TOOLS=false
RUN_SEED=false
AB_ONLY=false
K6_ONLY=false
NO_UP=false
CUSTOM_URL=""

log_info() {
    printf '[INFO] %s\n' "$*"
}

log_warn() {
    printf '[WARN] %s\n' "$*" >&2
}

log_err() {
    printf '[ERROR] %s\n' "$*" >&2
}

usage() {
    cat <<'EOF'
Usage: ./benchmarks/run-benchmark.sh <command> [options]

Install benchmark tools (ApacheBench & k6) and run load benchmarks against
VideoTV in Docker or Bare-Metal (local) deployments.

Commands:
  install-tools          Install ApacheBench (apache2-utils) and k6 (Grafana APT repo)
                         on Ubuntu/Debian, skipping tools already installed.
  docker [options]       Benchmark the 2-vCPU Docker Compose stack (http://127.0.0.1:8090).
  local [options]        Benchmark a local / bare-metal deployment (alias: baremetal).
  -h, --help             Show this help message and exit.

Shared Options:
  --install-tools        Install missing ab/k6 tools before running benchmarks.
  --seed                 Run backend-go/cmd/loadseed before benchmarking.
  --ab-only              Run only ApacheBench (ab) benchmarks.
  --k6-only              Run only k6 load test (benchmarks/k6-go.js).
  --no-up                (docker) Skip running `docker compose up -d --build`.
  --url <url>            (local) Custom base URL (default: http://127.0.0.1:${PORT:-8080}).
  -n, --requests <N>     Total requests for ApacheBench (default: 2000).
  -c, --concurrency <C>  Concurrency level for ApacheBench (default: 50).
  -h, --help             Show this help message and exit.

Examples:
  ./benchmarks/run-benchmark.sh install-tools
  ./benchmarks/run-benchmark.sh docker --seed
  ./benchmarks/run-benchmark.sh docker --no-up --ab-only -n 5000 -c 100
  ./benchmarks/run-benchmark.sh local --url http://127.0.0.1:8080 --seed
  ./benchmarks/run-benchmark.sh baremetal --k6-only
EOF
}

load_env() {
    if [[ -f "${ENV_FILE}" ]]; then
        local line key val
        while IFS= read -r line || [[ -n "${line}" ]]; do
            line="${line%$'\r'}"
            if [[ -z "${line}" || "${line}" =~ ^[[:space:]]*# ]]; then
                continue
            fi
            if [[ "${line}" != *"="* ]]; then
                continue
            fi

            key="${line%%=*}"
            val="${line#*=}"

            key="${key#"${key%%[![:space:]]*}"}"
            key="${key%"${key##*[![:space:]]}"}"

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
}

get_sudo() {
    if [[ "${EUID}" -eq 0 ]]; then
        printf ''
    elif command -v sudo >/dev/null 2>&1; then
        printf 'sudo'
    else
        printf ''
    fi
}

print_tool_versions() {
    if command -v ab >/dev/null 2>&1; then
        local ab_ver
        ab_ver="$(ab -V 2>&1 | head -n 1 || true)"
        log_info "ab: ${ab_ver}"
    fi
    if command -v k6 >/dev/null 2>&1; then
        local k6_ver
        k6_ver="$(k6 version 2>&1 | head -n 1 || true)"
        log_info "k6: ${k6_ver}"
    fi
}

install_tools() {
    local need_ab=false
    local need_k6=false

    if command -v ab >/dev/null 2>&1; then
        log_info "ApacheBench (ab) is already installed; skipping."
    else
        need_ab=true
    fi

    if command -v k6 >/dev/null 2>&1; then
        log_info "k6 is already installed; skipping."
    else
        need_k6=true
    fi

    if [[ "${need_ab}" == false && "${need_k6}" == false ]]; then
        print_tool_versions
        return 0
    fi

    if ! command -v apt-get >/dev/null 2>&1; then
        log_err "apt-get not found. Please install apache2-utils (ab) and k6 manually for your OS."
        exit 1
    fi

    local sudo_cmd
    sudo_cmd="$(get_sudo)"

    if [[ "${need_ab}" == true ]]; then
        log_info "Installing ApacheBench (apache2-utils)..."
        ${sudo_cmd} apt-get update -y
        ${sudo_cmd} apt-get install -y apache2-utils
    fi

    if [[ "${need_k6}" == true ]]; then
        log_info "Installing k6 from Grafana's official APT repository..."
        ${sudo_cmd} apt-get update -y
        ${sudo_cmd} apt-get install -y ca-certificates curl gnupg
        ${sudo_cmd} install -d -m 0755 /usr/share/keyrings
        curl -fsSL https://dl.k6.io/key.gpg | ${sudo_cmd} gpg --dearmor --yes -o /usr/share/keyrings/k6-archive-keyring.gpg
        printf 'deb [signed-by=/usr/share/keyrings/k6-archive-keyring.gpg] https://dl.k6.io/deb stable main\n' \
            | ${sudo_cmd} tee /etc/apt/sources.list.d/k6.list >/dev/null
        ${sudo_cmd} apt-get update -y
        ${sudo_cmd} apt-get install -y k6
    fi

    print_tool_versions
}

check_health() {
    local url="$1"
    local code
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 "${url}" 2>/dev/null || true)"
    [[ "${code}" == "200" ]]
}

wait_for_health() {
    local url="$1"
    local timeout="${2:-30}"
    local elapsed=0

    log_info "Waiting up to ${timeout}s for ${url} to return HTTP 200..."
    while (( elapsed < timeout )); do
        if check_health "${url}"; then
            log_info "Endpoint ${url} is ready (HTTP 200)."
            return 0
        fi
        sleep 1
        elapsed=$((elapsed + 1))
    done

    log_err "Timed out after ${timeout}s waiting for ${url} to return HTTP 200."
    return 1
}

run_seed() {
    local db_url="$1"

    if ! command -v go >/dev/null 2>&1; then
        log_err "Go toolchain not found in PATH; required for --seed (backend-go/cmd/loadseed)."
        exit 1
    fi

    log_info "Seeding benchmark data via backend-go/cmd/loadseed..."
    (
        cd "${REPO_ROOT}/backend-go"
        DATABASE_URL="${db_url}" go run ./cmd/loadseed
    )
}

extract_first_user() {
    local users_file="${BENCH_DIR}/loadtest_users.json"
    if [[ ! -s "${users_file}" ]]; then
        return 1
    fi

    if command -v jq >/dev/null 2>&1; then
        jq -r 'if type == "array" and length > 0 then [.[0].token // "", .[0].profile_id // ""] | @tsv else "" end' "${users_file}" 2>/dev/null
        return 0
    elif command -v node >/dev/null 2>&1; then
        node -e '
            const fs = require("fs");
            try {
                const data = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
                if (Array.isArray(data) && data.length > 0 && data[0].token && data[0].profile_id) {
                    process.stdout.write(`${data[0].token}\t${data[0].profile_id}\n`);
                }
            } catch (_) {}
        ' "${users_file}"
        return 0
    elif command -v python3 >/dev/null 2>&1; then
        python3 - "${users_file}" <<'PY'
import json, sys
try:
    with open(sys.argv[1], "r", encoding="utf-8") as f:
        data = json.load(f)
    if isinstance(data, list) and data and data[0].get("token") and data[0].get("profile_id"):
        print(f"{data[0]['token']}\t{data[0]['profile_id']}")
except Exception:
    pass
PY
        return 0
    fi

    return 1
}

run_ab() {
    local base_url="${1%/}"

    if ! command -v ab >/dev/null 2>&1; then
        log_err "ApacheBench (ab) is not installed. Run './benchmarks/run-benchmark.sh install-tools' or pass --install-tools."
        exit 1
    fi

    log_info "Running ApacheBench on ${base_url}/up (n=${REQUESTS}, c=${CONCURRENCY})..."
    ab -n "${REQUESTS}" -c "${CONCURRENCY}" -k "${base_url}/up"

    local creds="" token="" profile_id=""
    if creds="$(extract_first_user)"; then
        IFS=$'\t' read -r token profile_id <<< "${creds}"
    fi

    if [[ -n "${token}" && -n "${profile_id}" ]]; then
        log_info "Running ApacheBench on ${base_url}/api/home (authenticated, n=${REQUESTS}, c=${CONCURRENCY})..."
        ab -n "${REQUESTS}" -c "${CONCURRENCY}" -k \
            -H "Authorization: Bearer ${token}" \
            -H "X-Profile-Id: ${profile_id}" \
            "${base_url}/api/home"
    else
        log_warn "Skipping authenticated /api/home ApacheBench test: benchmarks/loadtest_users.json not found or unreadable."
        log_warn "Re-run with --seed to generate loadtest_users.json."
    fi
}

ensure_k6_fixtures() {
    if [[ ! -s "${BENCH_DIR}/loadtest_users.json" || ! -s "${BENCH_DIR}/loadtest_items.json" ]]; then
        log_err "k6 requires benchmarks/loadtest_users.json and benchmarks/loadtest_items.json."
        log_err "Run again with --seed to generate benchmark fixtures."
        exit 1
    fi
}

run_k6_docker() {
    ensure_k6_fixtures

    if command -v k6 >/dev/null 2>&1; then
        log_info "Running local k6 against http://127.0.0.1:8090..."
        BASE_URL="http://127.0.0.1:8090" k6 run "${BENCH_DIR}/k6-go.js"
    else
        log_info "Local k6 not found; falling back to Docker image grafana/k6 on network deploy_videotv-go-net..."
        docker run --rm \
            --network deploy_videotv-go-net \
            -v "${BENCH_DIR}:/scripts" \
            -w /scripts \
            -e BASE_URL=http://videotv-go-nginx \
            grafana/k6 run /scripts/k6-go.js
    fi
}

run_k6_local() {
    local base_url="${1%/}"
    ensure_k6_fixtures

    if ! command -v k6 >/dev/null 2>&1; then
        log_err "k6 is not installed. Run './benchmarks/run-benchmark.sh install-tools' or pass --install-tools."
        exit 1
    fi

    log_info "Running k6 against ${base_url}..."
    BASE_URL="${base_url}" k6 run "${BENCH_DIR}/k6-go.js"
}

parse_options() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --install-tools)
                INSTALL_TOOLS=true
                shift
                ;;
            --seed)
                RUN_SEED=true
                shift
                ;;
            --ab-only)
                AB_ONLY=true
                shift
                ;;
            --k6-only)
                K6_ONLY=true
                shift
                ;;
            --no-up)
                NO_UP=true
                shift
                ;;
            --url)
                if [[ $# -lt 2 ]]; then
                    log_err "Option --url requires a value."
                    exit 1
                fi
                CUSTOM_URL="$2"
                shift 2
                ;;
            -n|--requests)
                if [[ $# -lt 2 ]]; then
                    log_err "Option $1 requires a value."
                    exit 1
                fi
                REQUESTS="$2"
                shift 2
                ;;
            -c|--concurrency)
                if [[ $# -lt 2 ]]; then
                    log_err "Option $1 requires a value."
                    exit 1
                fi
                CONCURRENCY="$2"
                shift 2
                ;;
            -h|--help)
                usage
                exit 0
                ;;
            *)
                log_err "Unknown option: $1"
                usage >&2
                exit 1
                ;;
        esac
    done

    if [[ "${AB_ONLY}" == true && "${K6_ONLY}" == true ]]; then
        log_err "Cannot combine --ab-only and --k6-only."
        exit 1
    fi

    if [[ ! "${REQUESTS}" =~ ^[1-9][0-9]*$ ]]; then
        log_err "Invalid requests count: ${REQUESTS} (must be a positive integer)."
        exit 1
    fi

    if [[ ! "${CONCURRENCY}" =~ ^[1-9][0-9]*$ ]]; then
        log_err "Invalid concurrency value: ${CONCURRENCY} (must be a positive integer)."
        exit 1
    fi
}

cmd_docker() {
    parse_options "$@"
    load_env

    if [[ "${INSTALL_TOOLS}" == true ]]; then
        install_tools
    fi

    local base_url="http://127.0.0.1:8090"

    if [[ "${NO_UP}" == false ]]; then
        log_info "Starting 2-vCPU Docker benchmark stack..."
        docker compose \
            -f "${DEPLOY_DIR}/docker-compose.yml" \
            -f "${BENCH_DIR}/docker-compose.bench.yml" \
            up -d --build
    fi

    wait_for_health "${base_url}/up" 30

    if [[ "${RUN_SEED}" == true ]]; then
        local db_url="postgres://postgres:${DB_PASSWORD:-password123%40P}@127.0.0.1:5435/videotv?sslmode=disable"
        run_seed "${db_url}"
    fi

    if [[ "${K6_ONLY}" == false ]]; then
        run_ab "${base_url}"
    fi

    if [[ "${AB_ONLY}" == false ]]; then
        run_k6_docker
    fi
}

cmd_local() {
    parse_options "$@"
    load_env

    if [[ "${INSTALL_TOOLS}" == true ]]; then
        install_tools
    fi

    local base_url="${CUSTOM_URL:-http://127.0.0.1:${PORT:-8080}}"
    base_url="${base_url%/}"

    if ! check_health "${base_url}/up"; then
        log_err "Target ${base_url}/up is not reachable (expected HTTP 200)."
        log_err "Start the local bare-metal stack first with: ./deploy/run-baremetal.sh start"
        exit 1
    fi
    log_info "Target ${base_url}/up is reachable (HTTP 200)."

    if [[ "${RUN_SEED}" == true ]]; then
        local db_url="${DATABASE_URL:-postgres://postgres:${DB_PASSWORD:-password123%40P}@127.0.0.1:5432/videotv?sslmode=disable}"
        run_seed "${db_url}"
    fi

    if [[ "${K6_ONLY}" == false ]]; then
        run_ab "${base_url}"
    fi

    if [[ "${AB_ONLY}" == false ]]; then
        run_k6_local "${base_url}"
    fi
}

main() {
    if [[ $# -lt 1 ]]; then
        usage >&2
        exit 1
    fi

    local cmd="$1"
    shift

    case "${cmd}" in
        install-tools)
            if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
                usage
                exit 0
            fi
            install_tools
            ;;
        docker)
            cmd_docker "$@"
            ;;
        local|baremetal)
            cmd_local "$@"
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            log_err "Unknown command: ${cmd}"
            usage >&2
            exit 1
            ;;
    esac
}

main "$@"
