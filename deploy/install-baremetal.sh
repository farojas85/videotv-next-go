#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

WITH_JELLYFIN=false
SKIP_DB=false
START_AFTER=false

usage() {
    cat <<'EOF'
Usage: ./deploy/install-baremetal.sh [OPTIONS]

Install and build VideoTV (Go API + Next.js web) for bare-metal Linux without Docker.

Options:
  --with-jellyfin   Install native Jellyfin on Ubuntu/Debian via official repo script
                    and enable the systemd service.
  --skip-db         Skip PostgreSQL database creation and deploy/init.sql initialization.
  --start           Start services with ./deploy/run-baremetal.sh start after installation.
  -h, --help        Show this help message and exit.

Examples:
  ./deploy/install-baremetal.sh
  ./deploy/install-baremetal.sh --skip-db
  ./deploy/install-baremetal.sh --with-jellyfin --start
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

parse_args() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --with-jellyfin)
                WITH_JELLYFIN=true
                shift
                ;;
            --skip-db)
                SKIP_DB=true
                shift
                ;;
            --start)
                START_AFTER=true
                shift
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
}

check_prerequisites() {
    log_info "Checking prerequisites..."

    local missing_required=()
    for cmd in go node npm; do
        if ! command -v "${cmd}" >/dev/null 2>&1; then
            missing_required+=("${cmd}")
        fi
    done

    if [[ ${#missing_required[@]} -gt 0 ]]; then
        log_err "Missing required tool(s): ${missing_required[*]}"
        log_err "Install Go 1.27+ and Node.js 20+ (with npm), then re-run this script."
        exit 1
    fi

    if [[ "${SKIP_DB}" == "false" ]] && ! command -v psql >/dev/null 2>&1; then
        log_err "Missing required tool: psql (PostgreSQL client)."
        log_err "Install PostgreSQL 16+ or re-run with --skip-db to manage the database manually."
        exit 1
    fi

    if ! command -v ffmpeg >/dev/null 2>&1 || ! command -v ffprobe >/dev/null 2>&1; then
        log_warn "ffmpeg and/or ffprobe not found in PATH."
        if command -v apt-get >/dev/null 2>&1 && command -v sudo >/dev/null 2>&1; then
            log_info "Installing ffmpeg via apt-get..."
            sudo apt-get update && sudo apt-get install -y ffmpeg
        else
            log_warn "Automatic ffmpeg installation is unavailable (apt-get/sudo not found)."
            log_warn "Install ffmpeg manually (e.g. 'sudo apt-get update && sudo apt-get install -y ffmpeg') for media probing and thumbnails."
        fi
    fi

    log_info "Detected: $(go version) | node $(node -v) | npm $(npm -v)"
}

ensure_env_file() {
    local env_file="${SCRIPT_DIR}/.env"
    local env_example="${SCRIPT_DIR}/.env.example"

    if [[ -f "${env_file}" ]]; then
        log_info "Keeping existing ${env_file} (will not overwrite)."
        return
    fi

    if [[ ! -f "${env_example}" ]]; then
        log_err "Missing template file: ${env_example}"
        exit 1
    fi

    cp "${env_example}" "${env_file}"
    log_info "Created ${env_file} from ${env_example}. Update secrets and R2 credentials before production use."
}

init_database() {
    if [[ "${SKIP_DB}" == "true" ]]; then
        log_info "Skipping PostgreSQL initialization (--skip-db)."
        return
    fi

    if ! command -v sudo >/dev/null 2>&1; then
        log_err "sudo is required to initialize PostgreSQL as the postgres user. Run with --skip-db if managing PostgreSQL manually."
        exit 1
    fi

    local init_sql="${SCRIPT_DIR}/init.sql"
    if [[ ! -f "${init_sql}" ]]; then
        log_err "Missing database schema file: ${init_sql}"
        exit 1
    fi

    log_info "Checking PostgreSQL database 'videotv'..."
    local db_exists
    db_exists="$(sudo -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='videotv'")"
    if [[ "${db_exists}" != "1" ]]; then
        log_info "Creating PostgreSQL database 'videotv'..."
        sudo -u postgres createdb videotv
    else
        log_info "Database 'videotv' already exists."
    fi

    local table_exists
    table_exists="$(sudo -u postgres psql -d videotv -tAc "SELECT to_regclass('public.media_catalog')")"
    if [[ -z "${table_exists}" ]]; then
        log_info "Applying ${init_sql} to database 'videotv'..."
        sudo -u postgres psql -v ON_ERROR_STOP=1 -d videotv -f "${init_sql}"
    else
        log_info "Table 'media_catalog' already exists; skipping ${init_sql} (idempotent)."
    fi
}

install_jellyfin() {
    if [[ "${WITH_JELLYFIN}" != "true" ]]; then
        return
    fi

    if ! command -v curl >/dev/null 2>&1 || ! command -v sudo >/dev/null 2>&1; then
        log_err "Both curl and sudo are required for --with-jellyfin."
        exit 1
    fi

    log_info "Installing native Jellyfin via official Ubuntu/Debian script..."
    curl -s https://repo.jellyfin.org/install-debuntu.sh | sudo bash
    sudo systemctl enable --now jellyfin
    log_info "Jellyfin installed and enabled on http://127.0.0.1:8096"
}

build_backend() {
    log_info "Building Go backend..."
    mkdir -p "${REPO_ROOT}/backend-go/bin"
    (
        cd "${REPO_ROOT}/backend-go"
        go build -ldflags="-s -w" -o bin/videotv-api ./cmd/api
    )
    log_info "Built ${REPO_ROOT}/backend-go/bin/videotv-api"
}

build_frontend() {
    log_info "Building Next.js frontend..."
    (
        cd "${REPO_ROOT}/frontend-next"
        npm ci
        npm run build

        # Next.js standalone output requires static assets alongside server.js.
        if [[ -d ".next/standalone" ]]; then
            mkdir -p .next/standalone/.next
            cp -R .next/static .next/standalone/.next/static
            if [[ -d "public" ]]; then
                cp -R public .next/standalone/public
            fi
        fi
    )
    log_info "Built Next.js frontend in ${REPO_ROOT}/frontend-next/.next"
}

print_next_steps() {
    cat <<'EOF'

Installation complete. Next steps:
  1. Review deploy/.env and set your DB_PASSWORD, JWT_SECRET, and Cloudflare R2 credentials.
  2. Manage bare-metal services:
       ./deploy/run-baremetal.sh start
       ./deploy/run-baremetal.sh status
       ./deploy/run-baremetal.sh logs
       ./deploy/run-baremetal.sh stop
EOF
}

main() {
    parse_args "$@"
    check_prerequisites
    ensure_env_file
    init_database
    install_jellyfin
    build_backend
    build_frontend

    if [[ "${START_AFTER}" == "true" ]]; then
        log_info "Starting VideoTV services..."
        "${SCRIPT_DIR}/run-baremetal.sh" start
    fi

    print_next_steps
}

main "$@"
