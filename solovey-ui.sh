#!/usr/bin/env bash

set -Eeuo pipefail

APP_NAME="solovey-ui"
SERVICE_NAME="solovey-ui"
INSTALL_DIR="${SOLOVEY_UI_INSTALL_DIR:-/usr/local/${APP_NAME}}"
CURRENT_RELEASE_DIR="${INSTALL_DIR}/releases/current"
BIN_PATH="${CURRENT_RELEASE_DIR}/${APP_NAME}"
[[ -x "${BIN_PATH}" ]] || BIN_PATH="${INSTALL_DIR}/${APP_NAME}"
CLI_PATH="${SOLOVEY_UI_CLI_PATH:-/usr/bin/${APP_NAME}}"
SERVICE_FILE="${SOLOVEY_UI_SYSTEMD_SERVICE:-/etc/systemd/system/${SERVICE_NAME}.service}"
SYSTEMD_UNIT_ROOT="${SOLOVEY_UI_SYSTEMD_UNIT_ROOT:-${SERVICE_FILE%/*}}"
SYSTEMD_PROFILE_ROOT="${SOLOVEY_UI_SYSTEMD_PROFILE_ROOT:-/usr/local/lib/${APP_NAME}/systemd}"
SYSTEMD_TMPFILES_CONFIG="${SOLOVEY_UI_SYSTEMD_TMPFILES_CONFIG:-/etc/tmpfiles.d/${APP_NAME}.conf}"
ENV_DIR="${SOLOVEY_UI_ENV_DIR:-/etc/${APP_NAME}}"
DEPLOYMENT_MARKER="${SOLOVEY_UI_DEPLOYMENT_MARKER:-${ENV_DIR}/deployment-profile}"
HARDENED_DATA_ROOT="${SOLOVEY_UI_HARDENED_DATA_ROOT:-/var/lib/${APP_NAME}}"
BROKER_STATE_ROOT="${SOLOVEY_UI_BROKER_STATE_ROOT:-/var/lib/${APP_NAME}-broker}"
BACKUP_ROOT="${SOLOVEY_UI_BACKUP_ROOT:-/var/backups/${APP_NAME}}"
INSTALL_URL="${SOLOVEY_UI_INSTALL_URL:-https://raw.githubusercontent.com/MalenkiySolovey/solovey-ui/main/install.sh}" # solovey:source-default

usage() {
    cat <<EOF
Solovey UI management script

Usage:
  solovey-ui <command> [args]

Service commands:
  start                Start ${SERVICE_NAME}
  stop                 Stop ${SERVICE_NAME}
  restart              Restart ${SERVICE_NAME}
  status               Show service status
  enable               Enable autostart
  disable              Disable autostart
  log                  Follow service logs

Panel commands:
  uri                  Show panel URI
  admin [args]         Run admin CLI command
  setting [args]       Run setting CLI command
  migrate [args]       Run database migrations
  <component command>  Run an installed component CLI command
  decrypt-backup [args] Run backup decrypt command
  ip-cert [args]       Run IP certificate CLI command
  version, -v          Show binary version
  build-info           Show release build metadata

Maintenance:
  install [args]       Download and run the installer
  update [args]        Download and run the installer
  rotate-cookie-key    Rotate SUI_COOKIE_KEY and invalidate browser sessions
  migrate-from-sui [args] Download installer and migrate /usr/local/s-ui
  doctor [--full]      Run post-install/update smoke checks
  diagnose, report     Run extended diagnostic report
  backup               Create a local backup
  rollback [backup]    Restore a backup directory (default: latest)
  bbr-enable           Enable TCP BBR on the host
  bbr-disable          Disable Solovey UI BBR override
  uninstall [--purge]  Remove service and command; --purge also removes data
  help                 Show this help
EOF
}

log() {
    printf '[%s] %s\n' "${APP_NAME}" "$*"
}

fail() {
    printf '[%s] ERROR: %s\n' "${APP_NAME}" "$*" >&2
    exit 1
}

need_root() {
    if [[ "${SOLOVEY_UI_ALLOW_NON_ROOT:-0}" == "1" ]]; then
        return 0
    fi
    [[ "${EUID}" -eq 0 ]] || fail "run as root, for example: sudo ${APP_NAME} $*"
}

need_binary() {
    [[ -x "${BIN_PATH}" ]] || fail "binary not found or not executable: ${BIN_PATH}"
}

systemctl_cmd() {
    need_root "$1"
    systemctl "$1" "${SERVICE_NAME}"
}

show_status() {
    systemctl status "${SERVICE_NAME}" -l --no-pager
}

show_log() {
    journalctl -u "${SERVICE_NAME}" -e --no-pager -f
}

run_binary() {
    need_binary
    local profile db_folder env_file key value
    profile="$(deployment_profile)"
    db_folder="$(database_dir "${profile}")"
    env_file="${ENV_DIR}/secretbox.env"

    if [[ -f "${env_file}" ]]; then
        while IFS='=' read -r key value || [[ -n "${key}" ]]; do
            case "${key}" in
                SUI_SECRETBOX_KEY|SUI_COOKIE_KEY)
                    export "${key}=${value}"
                    ;;
            esac
        done < "${env_file}"
    fi

    if [[ "${profile}" != "native-legacy-root" && "${EUID}" -eq 0 && "${SOLOVEY_UI_ALLOW_NON_ROOT:-0}" != "1" ]]; then
        command -v runuser >/dev/null 2>&1 || fail "runuser is required for ${profile} CLI commands"
        id -u solovey-ui >/dev/null 2>&1 || fail "service user solovey-ui is unavailable"
        export SUI_DB_FOLDER="${db_folder}"
        runuser -u solovey-ui -- "${BIN_PATH}" "$@"
        return
    fi

    SUI_DB_FOLDER="${db_folder}" "${BIN_PATH}" "$@"
}

deployment_profile() {
    local installed=""
    if [[ -f "${DEPLOYMENT_MARKER}" ]]; then
        installed="$(tr -d '\r\n' < "${DEPLOYMENT_MARKER}")"
        case "${installed}" in
            native-hardened|native-network-advanced|native-legacy-root)
                printf '%s\n' "${installed}"
                return
                ;;
            *)
                fail "invalid deployment profile marker: ${DEPLOYMENT_MARKER}"
                ;;
        esac
    fi

    if [[ -f "${INSTALL_DIR}/db/${APP_NAME}.db" ]]; then
        printf '%s\n' native-legacy-root
    else
        printf '%s\n' native-hardened
    fi
}

database_dir() {
    local profile="${1:-$(deployment_profile)}"
    if [[ "${profile}" == "native-legacy-root" ]]; then
        printf '%s\n' "${INSTALL_DIR}/db"
    else
        printf '%s\n' "${HARDENED_DATA_ROOT}/db"
    fi
}

database_path() {
    printf '%s/%s.db\n' "$(database_dir)" "${APP_NAME}"
}

menu_header() {
    local active="unknown" enabled="unknown"
    if command -v systemctl >/dev/null 2>&1; then
        active="$(systemctl is-active "${SERVICE_NAME}" 2>/dev/null || true)"
        enabled="$(systemctl is-enabled "${SERVICE_NAME}" 2>/dev/null || true)"
    fi
    printf '\nSolovey UI — service: %s, autostart: %s\n' "${active:-unknown}" "${enabled:-unknown}"
    if [[ ! -x "${BIN_PATH}" ]]; then
        printf 'Binary is not executable: %s\nUse rollback or custom version install from this menu.\n' "${BIN_PATH}"
    fi
}

custom_version_menu() {
    printf 'Release tag/version to install: '
    read -r version
    [[ -n "${version}" ]] || fail "version is required"
    run_installer --version "${version}"
}

admin_set_menu() {
    local username password
    printf 'New admin username: '
    read -r username
    [[ -n "${username}" ]] || fail "username is required"
    printf 'New admin password: '
    read -rs password
    printf '\n'
    [[ -n "${password}" ]] || fail "password is required"
    run_binary admin -username "${username}" -password "${password}"
}

setting_set_menu() {
    local panel_port panel_path sub_port sub_path
    local args=()

    printf 'Panel port (empty = keep current): '
    read -r panel_port
    printf 'Panel path (empty = keep current): '
    read -r panel_path
    printf 'Subscription port (empty = keep current): '
    read -r sub_port
    printf 'Subscription path (empty = keep current): '
    read -r sub_path

    [[ -z "${panel_port}" ]] || args+=("-port" "${panel_port}")
    [[ -z "${panel_path}" ]] || args+=("-path" "${panel_path}")
    [[ -z "${sub_port}" ]] || args+=("-subPort" "${sub_port}")
    [[ -z "${sub_path}" ]] || args+=("-subPath" "${sub_path}")
    [[ "${#args[@]}" -gt 0 ]] || fail "no setting changes were entered"
    run_binary setting "${args[@]}"
}

bbr_enable() {
    need_root "bbr-enable"
    modprobe tcp_bbr >/dev/null 2>&1 || true
    if ! sysctl net.ipv4.tcp_available_congestion_control 2>/dev/null | grep -qw bbr; then
        fail "kernel does not report BBR support"
    fi
    cat > /etc/sysctl.d/99-solovey-ui-bbr.conf <<'EOF'
net.core.default_qdisc=fq
net.ipv4.tcp_congestion_control=bbr
EOF
    sysctl --system >/dev/null
    log "BBR enabled"
}

bbr_disable() {
    need_root "bbr-disable"
    rm -f /etc/sysctl.d/99-solovey-ui-bbr.conf
    sysctl -w net.ipv4.tcp_congestion_control=cubic >/dev/null 2>&1 || true
    sysctl -w net.core.default_qdisc=fq_codel >/dev/null 2>&1 || true
    log "Solovey UI BBR override disabled"
}

ssl_certificate_menu() {
    local choice ip email port renew_arg
    cat <<EOF
1) ip-cert status
2) issue IP certificate
3) renew IP certificate
4) disable managed IP certificate
0) back
EOF
    printf '> '
    read -r choice
    case "${choice}" in
        1) run_binary ip-cert status ;;
        2)
            printf 'Public IP: '
            read -r ip
            printf 'ACME email: '
            read -r email
            printf 'HTTP challenge port (empty = 80): '
            read -r port
            printf 'Disable auto-renew? [y/N]: '
            read -r renew_arg
            local args=("ip-cert" "issue" "-ip" "${ip}" "-email" "${email}")
            [[ -z "${port}" ]] || args+=("-port" "${port}")
            case "${renew_arg}" in
                y|Y|yes|YES) args+=("-no-renew") ;;
            esac
            run_binary "${args[@]}"
            ;;
        3) run_binary ip-cert renew ;;
        4) run_binary ip-cert disable ;;
        0) return 0 ;;
        *) usage ;;
    esac
}

cloudflare_ssl_notice() {
    cat <<EOF
Cloudflare SSL automation is not supported by the Solovey UI manager script.
Use a reverse proxy/Cloudflare origin certificate workflow outside this script,
or use "SSL Certificate Management" for the built-in bare-IP ACME flow.
EOF
}

print_build_info() {
    local info_file="${INSTALL_DIR}/BUILD_INFO.txt"
    [[ -f "${info_file}" ]] || fail "build metadata not found: ${info_file}"

    while IFS= read -r line || [[ -n "${line}" ]]; do
        printf '%s\n' "${line}"
    done < "${info_file}"
}

show_version() {
    run_binary -v
    if [[ -f "${INSTALL_DIR}/BUILD_INFO.txt" ]]; then
        printf '\nBuild metadata:\n'
        print_build_info
    fi
}

doctor_ok() {
    printf '[OK] %s\n' "$*"
}

doctor_fail() {
    printf '[FAIL] %s\n' "$*" >&2
    doctor_failures=$((${doctor_failures:-0} + 1))
}

doctor_warn() {
    printf '[WARN] %s\n' "$*" >&2
}

doctor_info() {
    printf '[INFO] %s\n' "$*"
}

doctor_section() {
    printf '\n== %s ==\n' "$*"
}

doctor_require_file() {
    local label="$1"
    local path="$2"

    if [[ -f "${path}" ]]; then
        doctor_ok "${label}: ${path}"
    else
        doctor_fail "${label} missing: ${path}"
    fi
}

doctor_require_executable() {
    local label="$1"
    local path="$2"

    if [[ -x "${path}" ]]; then
        doctor_ok "${label}: ${path}"
    else
        doctor_fail "${label} missing or not executable: ${path}"
    fi
}

doctor_build_value() {
    local key="$1"
    local file="$2"

    sed -nE "s/^${key}=(.*)$/\1/p" "${file}" 2>/dev/null | head -n 1
}

doctor_indent() {
    while IFS= read -r line || [[ -n "${line}" ]]; do
        printf '  %s\n' "${line}"
    done
}

doctor_run_command() {
    local label="$1"
    shift

    doctor_section "${label}"
    local output
    if output="$("$@" 2>&1)"; then
        if [[ -n "${output}" ]]; then
            printf '%s\n' "${output}" | doctor_indent
        else
            doctor_info "${label}: no output"
        fi
    else
        doctor_warn "${label} failed: ${output}"
    fi
}

doctor_run_command_if_available() {
    local executable="$1"
    local label="$2"
    shift 2

    if command -v "${executable}" >/dev/null 2>&1; then
        doctor_run_command "${label}" "$@"
    else
        doctor_warn "${label} skipped: ${executable} not found"
    fi
}

doctor_sqlite_scalar() {
    local db="$1"
    local sql="$2"

    sqlite3 "${db}" "${sql}" 2>/dev/null | head -n 1
}

doctor_database_report() {
    local db
    db="$(database_path)"
    doctor_section "database"

    if [[ ! -f "${db}" ]]; then
        doctor_fail "database missing: ${db}"
        return
    fi

    doctor_info "path=${db}"
    if command -v stat >/dev/null 2>&1; then
        stat -c '  size=%s bytes permissions=%a owner=%U:%G' "${db}" 2>/dev/null || true
    fi

    if ! command -v sqlite3 >/dev/null 2>&1; then
        doctor_warn "sqlite3 not found; DB quick_check and counters skipped"
        return
    fi

    local quick
    if quick="$(sqlite3 "${db}" 'PRAGMA quick_check;' 2>&1)" && [[ "${quick}" == "ok" ]]; then
        doctor_ok "sqlite quick_check=ok"
    else
        doctor_fail "sqlite quick_check failed: ${quick}"
    fi

    local table count
    for table in settings clients inbounds outbounds services endpoints users tokens audit_events; do
        count="$(doctor_sqlite_scalar "${db}" "SELECT COUNT(*) FROM ${table};" || true)"
        if [[ -n "${count}" ]]; then
            doctor_info "${table}=${count}"
        fi
    done
}

doctor_settings_report() {
    local db
    db="$(database_path)"
    doctor_section "panel settings"

    if ! command -v sqlite3 >/dev/null 2>&1 || [[ ! -f "${db}" ]]; then
        doctor_warn "settings report skipped: sqlite3/database unavailable"
        return
    fi

    local settings
    settings="$(sqlite3 "${db}" "SELECT key || '=' || value FROM settings WHERE key IN ('webListen','webPort','webPath','webDomain','webURI','subListen','subPort','subPath','subDomain','subURI','subLinkEnable','subJsonEnable','subClashEnable') ORDER BY key;" 2>/dev/null || true)"
    if [[ -n "${settings}" ]]; then
        printf '%s\n' "${settings}" | doctor_indent
    else
        doctor_warn "no panel/subscription settings found"
    fi
}

doctor_port_report() {
    local db
    db="$(database_path)"
    doctor_section "listening ports"

    if ! command -v ss >/dev/null 2>&1; then
        doctor_warn "ss not found; listening port checks skipped"
        return
    fi

    local sockets
    sockets="$(ss -ltnp 2>/dev/null || ss -ltn 2>/dev/null || true)"
    if [[ -z "${sockets}" ]]; then
        doctor_warn "ss returned no listening TCP sockets"
        return
    fi

    local ports=""
    if command -v sqlite3 >/dev/null 2>&1 && [[ -f "${db}" ]]; then
        ports="$(sqlite3 "${db}" "SELECT value FROM settings WHERE key IN ('webPort','subPort') AND value <> '';" 2>/dev/null || true)"
    fi

    if [[ -z "${ports}" ]]; then
        doctor_warn "no web/sub ports found in settings; printing listening sockets for ${APP_NAME}"
        printf '%s\n' "${sockets}" | grep -F "${APP_NAME}" | doctor_indent || true
        return
    fi

    local port
    while IFS= read -r port || [[ -n "${port}" ]]; do
        [[ -n "${port}" ]] || continue
        if printf '%s\n' "${sockets}" | grep -Eq "[:.]${port}[[:space:]]"; then
            doctor_ok "port ${port} is listening"
            printf '%s\n' "${sockets}" | grep -E "[:.]${port}[[:space:]]" | doctor_indent
        else
            doctor_warn "port ${port} from settings is not visible in ss output"
        fi
    done <<< "${ports}"
}

doctor_service_report() {
    doctor_section "systemd service"

    if ! command -v systemctl >/dev/null 2>&1; then
        doctor_warn "systemctl not found"
        return
    fi

    doctor_run_command "systemctl show ${SERVICE_NAME}" systemctl show "${SERVICE_NAME}" \
        -p Id -p LoadState -p ActiveState -p SubState -p UnitFileState -p ExecMainStatus \
        -p NRestarts -p RestartUSec -p FragmentPath --no-pager
}

doctor_logs_report() {
    if ! command -v journalctl >/dev/null 2>&1; then
        doctor_warn "journalctl not found; log report skipped"
        return
    fi

    doctor_run_command "recent warnings/errors" journalctl -u "${SERVICE_NAME}" -n 80 -p warning..alert --no-pager
    doctor_run_command "recent service log tail" journalctl -u "${SERVICE_NAME}" -n 40 --no-pager
}

doctor_system_report() {
    doctor_section "system"
    doctor_info "date=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    doctor_info "install_dir=${INSTALL_DIR}"
    doctor_info "env_dir=${ENV_DIR}"
    doctor_info "backup_root=${BACKUP_ROOT}"

    doctor_run_command_if_available uname "kernel" uname -a
    doctor_run_command_if_available uptime "uptime" uptime
    doctor_run_command_if_available df "disk usage" df -h "${INSTALL_DIR}"
    doctor_run_command_if_available free "memory" free -h
}

doctor_network_report() {
    doctor_section "network basics"
    doctor_run_command_if_available ip "addresses" ip -brief address
    doctor_run_command_if_available getent "DNS lookup: github.com" getent hosts github.com
    if command -v curl >/dev/null 2>&1; then
        doctor_run_command "HTTPS reachability: github.com" curl -fsSIL --max-time 8 https://github.com
    else
        doctor_warn "curl not found; HTTPS reachability skipped"
    fi
}

run_full_doctor_report() {
    doctor_system_report

    if [[ -x "${BIN_PATH}" ]]; then
        doctor_run_command "binary version" run_binary -v
    else
        doctor_warn "binary version skipped: ${BIN_PATH} is not executable"
    fi

    doctor_database_report
    doctor_settings_report
    doctor_service_report
    doctor_port_report
    doctor_network_report
    doctor_logs_report
}

run_doctor() {
    local full=0
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --full|-f)
                full=1
                ;;
            *)
                fail "unknown doctor option: $1"
                ;;
        esac
        shift
    done

    local doctor_failures=0
    local build_info="${INSTALL_DIR}/BUILD_INFO.txt"
    local version=""
    local sing_box=""

    doctor_require_executable "binary" "${BIN_PATH}"
    doctor_require_executable "manager script" "${INSTALL_DIR}/${APP_NAME}.sh"
    doctor_require_executable "CLI command" "${CLI_PATH}"
    doctor_require_file "systemd service file" "${SERVICE_FILE}"
    doctor_require_file "database" "$(database_path)"
    doctor_require_file "secret env" "${ENV_DIR}/secretbox.env"

    if [[ -f "${ENV_DIR}/secretbox.env" ]] && grep -Eq '^SUI_SECRETBOX_KEY=' "${ENV_DIR}/secretbox.env" 2>/dev/null; then
        doctor_ok "secret env contains SUI_SECRETBOX_KEY"
    else
        doctor_fail "secret env missing SUI_SECRETBOX_KEY: ${ENV_DIR}/secretbox.env"
    fi

    doctor_require_file "build metadata" "${build_info}"
    if [[ -f "${build_info}" ]]; then
        version="$(doctor_build_value version "${build_info}")"
        sing_box="$(doctor_build_value sing_box "${build_info}")"

        if [[ -n "${version}" ]]; then
            doctor_ok "build version=${version}"
        else
            doctor_fail "build metadata missing version: ${build_info}"
        fi

        if [[ -n "${sing_box}" ]]; then
            doctor_ok "embedded sing-box=${sing_box}"
        else
            doctor_fail "build metadata missing sing_box: ${build_info}"
        fi
    fi

    if command -v systemctl >/dev/null 2>&1; then
        if systemctl is-active --quiet "${SERVICE_NAME}"; then
            doctor_ok "service active: ${SERVICE_NAME}"
        else
            doctor_fail "service is not active: ${SERVICE_NAME}"
        fi
    else
        doctor_fail "systemctl not found"
    fi

    if [[ "${full}" == "1" ]]; then
        run_full_doctor_report
    fi

    if [[ "${doctor_failures}" -gt 0 ]]; then
        fail "doctor found ${doctor_failures} failure(s)"
    fi

    log "doctor checks passed"
}

run_installer() {
    need_root "${1:-install}"
    command -v curl >/dev/null 2>&1 || fail "curl is required"

    local tmp
    tmp="$(mktemp)"
    trap 'rm -f "${tmp}"' RETURN

    curl --fail --location --silent --show-error \
        --proto '=https' --tlsv1.2 \
        --connect-timeout 20 --max-time 120 \
        --retry 3 --retry-delay 2 --retry-all-errors \
        -o "${tmp}" "${INSTALL_URL}"
    bash "${tmp}" "$@"
}

rotate_cookie_key() {
    need_root rotate-cookie-key
    command -v base64 >/dev/null 2>&1 || fail "base64 is required"
    command -v dd >/dev/null 2>&1 || fail "dd is required"

    local env_file="${ENV_DIR}/secretbox.env"
    local backup tmp key
    mkdir -p "${ENV_DIR}"
    touch "${env_file}"
    chmod 600 "${env_file}"
    backup="${env_file}.bak.$(date -u +%Y%m%dT%H%M%SZ)"
    cp -a "${env_file}" "${backup}"
    tmp="${env_file}.incoming.$$"
    key="$(dd if=/dev/urandom bs=32 count=1 2>/dev/null | base64 | tr -d '\n')"
    [[ -n "${key}" ]] || fail "failed to generate SUI_COOKIE_KEY"

    awk -v replacement="SUI_COOKIE_KEY=${key}" '
        BEGIN { replaced = 0 }
        /^SUI_COOKIE_KEY=/ { if (!replaced) print replacement; replaced = 1; next }
        { print }
        END { if (!replaced) print replacement }
    ' "${env_file}" > "${tmp}"
    chmod 600 "${tmp}"
    mv -f "${tmp}" "${env_file}"
    systemctl restart "${SERVICE_NAME}"
    log "SUI_COOKIE_KEY rotated; existing browser sessions are invalidated"
    log "previous environment backup: ${backup}"
}

backup_copy_or_fail() {
    local src="$1"
    local dest="$2"
    local target="$3"

    if ! cp -a "${src}" "${dest}"; then
        rm -rf "${target}"
        fail "backup failed while copying ${src}; removed incomplete backup ${target}"
    fi
}

backup_local() {
    need_root backup

    ensure_backup_space

    local stamp target counter
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    target="${BACKUP_ROOT}/${stamp}"
    counter=1
    while [[ -e "${target}" ]]; do
        target="${BACKUP_ROOT}/${stamp}-${counter}"
        counter=$((counter + 1))
    done

    mkdir -p "${target}"
    if [[ -d "${INSTALL_DIR}" ]]; then
        backup_copy_or_fail "${INSTALL_DIR}" "${target}/app" "${target}"
    fi
    if [[ -d "${ENV_DIR}" ]]; then
        backup_copy_or_fail "${ENV_DIR}" "${target}/etc" "${target}"
    fi
    if [[ -f "${SERVICE_FILE}" ]]; then
        backup_copy_or_fail "${SERVICE_FILE}" "${target}/${SERVICE_NAME}.service" "${target}"
    fi
	if [[ -d "${HARDENED_DATA_ROOT}" ]]; then
		backup_copy_or_fail "${HARDENED_DATA_ROOT}" "${target}/hardened-data" "${target}"
	fi
	backup_systemd_assets "${target}"

    if ! {
        printf 'app=%s\n' "${APP_NAME}"
        printf 'created_at=%s\n' "${stamp}"
        printf 'install_dir=%s\n' "${INSTALL_DIR}"
        printf 'env_dir=%s\n' "${ENV_DIR}"
        printf 'service=%s\n' "${SERVICE_FILE}"
		printf 'hardened_data_root=%s\n' "${HARDENED_DATA_ROOT}"
		printf 'systemd_profile_root=%s\n' "${SYSTEMD_PROFILE_ROOT}"
		printf 'systemd_unit_root=%s\n' "${SYSTEMD_UNIT_ROOT}"
        append_backup_build_info "${INSTALL_DIR}/BUILD_INFO.txt"
    } > "${target}/manifest.txt"; then
        rm -rf "${target}"
        fail "backup failed while writing manifest; removed incomplete backup ${target}"
    fi

    log "backup created at ${target}"
}

backup_systemd_assets() {
	local target="$1" unit state
	mkdir -p "${target}/systemd-assets/units"
	state=absent
	if [[ -e "${SYSTEMD_TMPFILES_CONFIG}" || -L "${SYSTEMD_TMPFILES_CONFIG}" ]]; then
		backup_copy_or_fail "${SYSTEMD_TMPFILES_CONFIG}" "${target}/systemd-assets/tmpfiles.conf" "${target}"
		state=present
	fi
	printf 'tmpfiles=%s\n' "${state}" >> "${target}/systemd-assets/inventory.txt"
	if [[ -d "${SYSTEMD_PROFILE_ROOT}" ]]; then
		backup_copy_or_fail "${SYSTEMD_PROFILE_ROOT}" "${target}/systemd-assets/profiles" "${target}"
		printf 'profiles=present\n' >> "${target}/systemd-assets/inventory.txt"
	else
		printf 'profiles=absent\n' >> "${target}/systemd-assets/inventory.txt"
	fi
	for unit in solovey-privileged-broker.service solovey-privileged-broker.socket solovey-privileged-proof.socket; do
		state=absent
		if [[ -f "${SYSTEMD_UNIT_ROOT}/${unit}" ]]; then
			backup_copy_or_fail "${SYSTEMD_UNIT_ROOT}/${unit}" "${target}/systemd-assets/units/${unit}" "${target}"
			state=present
		fi
		printf '%s=%s\n' "${unit}" "${state}" >> "${target}/systemd-assets/inventory.txt"
	done
}

backup_path_size_kb() {
    local path="$1"
    local size

    if [[ ! -e "${path}" ]]; then
        printf '0\n'
        return 0
    fi

    size="$(du -sk "${path}" 2>/dev/null | awk 'NR == 1 { print $1 }')"
    [[ -n "${size}" ]] || fail "cannot estimate backup size for ${path}"
    printf '%s\n' "${size}"
}

estimate_backup_size_kb() {
    local total=0
    local size

    size="$(backup_path_size_kb "${INSTALL_DIR}")"
    total=$((total + size))
    size="$(backup_path_size_kb "${ENV_DIR}")"
    total=$((total + size))
    size="$(backup_path_size_kb "${SERVICE_FILE}")"
    total=$((total + size))
	size="$(backup_path_size_kb "${HARDENED_DATA_ROOT}")"
	total=$((total + size))
	size="$(backup_path_size_kb "${SYSTEMD_PROFILE_ROOT}")"
	total=$((total + size))
	for unit in solovey-privileged-broker.service solovey-privileged-broker.socket solovey-privileged-proof.socket; do
		size="$(backup_path_size_kb "${SYSTEMD_UNIT_ROOT}/${unit}")"
		total=$((total + size))
	done

    printf '%s\n' "${total}"
}

ensure_backup_space() {
    local required_kb needed_kb available_kb

    mkdir -p "${BACKUP_ROOT}"
    required_kb="$(estimate_backup_size_kb)"
    if [[ "${required_kb}" -le 0 ]]; then
        return 0
    fi

    needed_kb=$(((required_kb * 12 + 9) / 10))
    available_kb="$(df -k "${BACKUP_ROOT}" 2>/dev/null | awk 'NR == 2 { print $4 }')"
    [[ -n "${available_kb}" ]] || fail "cannot determine free space for backup root: ${BACKUP_ROOT}"

    if [[ "${available_kb}" -lt "${needed_kb}" ]]; then
        fail "not enough disk space for backup: need about ${needed_kb} KiB, available ${available_kb} KiB at ${BACKUP_ROOT}"
    fi
}

append_backup_build_info() {
    local info_file="$1"
    local key value
    [[ -f "${info_file}" ]] || return 0

    while IFS='=' read -r key value || [[ -n "${key}" ]]; do
        case "${key}" in
            app|version|commit|platform|go|sing_box)
                printf 'build_%s=%s\n' "${key}" "${value}"
                ;;
        esac
    done < "${info_file}"
}

latest_backup() {
    [[ -d "${BACKUP_ROOT}" ]] || return 1
    find "${BACKUP_ROOT}" -mindepth 1 -maxdepth 1 -type d | sort | tail -n 1
}

resolve_backup() {
    local requested="${1:-latest}"
    local backup=""

    if [[ "${requested}" == "latest" ]]; then
        backup="$(latest_backup || true)"
    elif [[ -d "${requested}" ]]; then
        backup="${requested}"
    elif [[ -d "${BACKUP_ROOT}/${requested}" ]]; then
        backup="${BACKUP_ROOT}/${requested}"
    fi

    [[ -n "${backup}" && -d "${backup}" ]] || fail "backup not found: ${requested}"
    [[ -f "${backup}/manifest.txt" ]] || fail "backup manifest not found: ${backup}/manifest.txt"
    printf '%s\n' "${backup}"
}

restore_backup_dir() {
    local src="$1"
    local dest="$2"

    [[ -d "${src}" ]] || return 0
    local parent base restoring previous
    parent="$(dirname "${dest}")"
    base="$(basename "${dest}")"
    restoring="${parent}/.${base}.restoring.$$"
    previous="${parent}/.${base}.previous.$$"

    mkdir -p "${parent}"
    rm -rf "${restoring}" "${previous}"

    if ! cp -a "${src}" "${restoring}"; then
        rm -rf "${restoring}"
        fail "rollback restore failed while copying ${src}; existing ${dest} was left unchanged"
    fi

    if [[ -e "${dest}" ]]; then
        if ! mv "${dest}" "${previous}"; then
            rm -rf "${restoring}"
            fail "rollback restore failed while preparing ${dest}; existing data was left unchanged"
        fi
    fi

    if ! mv "${restoring}" "${dest}"; then
        if [[ -e "${previous}" && ! -e "${dest}" ]]; then
            mv "${previous}" "${dest}" || true
        fi
        rm -rf "${restoring}"
        fail "rollback restore failed while replacing ${dest}; check the safety backup created before rollback"
    fi

    rm -rf "${previous}"
}

restore_systemd_assets() {
	local backup="$1" inventory="${backup}/systemd-assets/inventory.txt" unit state
	[[ -f "${inventory}" ]] || return 0
	state="$(sed -n 's/^tmpfiles=//p' "${inventory}")"
	case "${state}" in
		present)
			[[ -e "${backup}/systemd-assets/tmpfiles.conf" || -L "${backup}/systemd-assets/tmpfiles.conf" ]] || fail "rollback tmpfiles registration is missing"
			mkdir -p "${SYSTEMD_TMPFILES_CONFIG%/*}"
			rm -f "${SYSTEMD_TMPFILES_CONFIG}"
			cp -a "${backup}/systemd-assets/tmpfiles.conf" "${SYSTEMD_TMPFILES_CONFIG}" ;;
		absent) rm -f "${SYSTEMD_TMPFILES_CONFIG}" ;;
		"") ;; # Older backups did not own a boot registration.
		*) fail "rollback tmpfiles registration inventory is invalid" ;;
	esac
	state="$(sed -n 's/^profiles=//p' "${inventory}" | head -n 1)"
	if [[ "${state}" == present ]]; then
		restore_backup_dir "${backup}/systemd-assets/profiles" "${SYSTEMD_PROFILE_ROOT}"
	elif [[ "${state}" == absent ]]; then
		rm -rf "${SYSTEMD_PROFILE_ROOT}"
	else
		fail "rollback systemd profile inventory is invalid"
	fi
	for unit in solovey-privileged-broker.service solovey-privileged-broker.socket solovey-privileged-proof.socket; do
		state="$(sed -n "s/^${unit}=//p" "${inventory}" | head -n 1)"
		if [[ "${state}" == present && -f "${backup}/systemd-assets/units/${unit}" ]]; then
			mkdir -p "${SYSTEMD_UNIT_ROOT}"
			cp -a "${backup}/systemd-assets/units/${unit}" "${SYSTEMD_UNIT_ROOT}/${unit}"
		elif [[ "${state}" == absent ]]; then
			rm -f "${SYSTEMD_UNIT_ROOT}/${unit}"
		else
			fail "rollback systemd unit inventory is invalid: ${unit}"
		fi
	done
}

rollback_backup() {
    need_root rollback
    if [[ $# -gt 1 ]]; then
        fail "rollback accepts at most one backup path"
    fi

    local backup unit load
    backup="$(resolve_backup "${1:-latest}")"
    if [[ ! -d "${backup}/app" && ! -d "${backup}/etc" && ! -f "${backup}/${SERVICE_NAME}.service" ]]; then
        fail "backup has no restorable app/etc/service payload: ${backup}"
    fi

    log "rolling back from ${backup}"
    log "creating safety backup before rollback"
    backup_local

    # Stop socket activation and old writers before replacing executable objects.
    for unit in solovey-privileged-broker.socket solovey-privileged-proof.socket solovey-privileged-broker.service "${SERVICE_NAME}"; do
        load="$(systemctl show "${unit}" -p LoadState --value)" || fail "cannot inspect ${unit} before rollback"
        [[ "${load}" == not-found ]] || systemctl stop "${unit}" || fail "cannot stop ${unit} before rollback"
    done
    restore_backup_dir "${backup}/app" "${INSTALL_DIR}"
    restore_backup_dir "${backup}/etc" "${ENV_DIR}"
	restore_backup_dir "${backup}/hardened-data" "${HARDENED_DATA_ROOT}"
	restore_systemd_assets "${backup}"

    if [[ -f "${backup}/${SERVICE_NAME}.service" ]]; then
        mkdir -p "$(dirname "${SERVICE_FILE}")"
        cp -a "${backup}/${SERVICE_NAME}.service" "${SERVICE_FILE}"
    fi

    if [[ -f "${INSTALL_DIR}/${APP_NAME}.sh" ]]; then
        mkdir -p "$(dirname "${CLI_PATH}")"
        ln -sf "${INSTALL_DIR}/${APP_NAME}.sh" "${CLI_PATH}"
    fi

    # Copying the release changes executable inodes. Rebind using the restored
    # release's fixed writers before systemd can activate the broker again.
    refresh_rollback_authority solovey-broker-manifest broker-clients.json
    refresh_rollback_authority solovey-owner-manifest application-owner-contract.json
    systemctl daemon-reload
    systemctl restart "${SERVICE_NAME}"
    systemctl is-active --quiet "${SERVICE_NAME}" || fail "restored service did not become active"
    log "rollback complete"
}

refresh_rollback_authority() {
    local writer="${CURRENT_RELEASE_DIR}/$1" manifest="${ENV_DIR}/$2"
    if [[ ! -e "${writer}" && ! -L "${writer}" && ! -e "${manifest}" && ! -L "${manifest}" ]]; then
        return 0 # Historical installs without this authority had no writer.
    fi
    [[ -f "${writer}" && ! -L "${writer}" && -x "${writer}" ]] || fail "rollback requires the restored $1 writer; service remains stopped"
    "${writer}" || fail "rollback could not rebuild $2; service remains stopped"
}

uninstall() {
    need_root uninstall

    local purge=0
    if [[ "${1:-}" == "--purge" ]]; then
        purge=1
    elif [[ $# -gt 0 ]]; then
        fail "unknown uninstall option: $1"
    fi

    backup_local

    systemctl stop "${SERVICE_NAME}" >/dev/null 2>&1 || true
    systemctl disable "${SERVICE_NAME}" >/dev/null 2>&1 || true
	systemctl disable --now solovey-privileged-broker.socket solovey-privileged-proof.socket solovey-privileged-broker.service >/dev/null 2>&1 || true
    rm -f "${SERVICE_FILE}" "${CLI_PATH}" "${SYSTEMD_UNIT_ROOT}/solovey-privileged-broker.service" \
		"${SYSTEMD_UNIT_ROOT}/solovey-privileged-broker.socket" "${SYSTEMD_UNIT_ROOT}/solovey-privileged-proof.socket" "${SYSTEMD_TMPFILES_CONFIG}"
	rm -rf "${SYSTEMD_PROFILE_ROOT}"
    systemctl daemon-reload

    if [[ "${purge}" == "1" ]]; then
		rm -rf "${INSTALL_DIR}" "${ENV_DIR}" "${HARDENED_DATA_ROOT}" "${BROKER_STATE_ROOT}"
        log "service, command, application files and data removed"
    else
        log "service and command removed; data remains in ${INSTALL_DIR} and ${ENV_DIR}"
    fi
}

menu() {
    while true; do
        menu_header
        cat <<EOF
1) status
2) start
3) stop
4) restart
5) log
6) rollback latest backup
7) backup now
8) install/update latest
9) install custom version
10) uninstall
11) enable autostart
12) disable autostart
13) uri
14) admin -show
15) setting -show
16) admin reset
17) setting reset
18) doctor
19) full diagnostic report
20) components report
21) ip-cert status
22) rotate cookie key
23) admin set
24) setting set
25) BBR enable
26) BBR disable
27) SSL Certificate Management
28) Cloudflare SSL notice
0) exit
EOF
        printf '> '
        read -r choice
        case "${choice}" in
            1) show_status ;;
            2) systemctl_cmd start ;;
            3) systemctl_cmd stop ;;
            4) systemctl_cmd restart ;;
            5) show_log ;;
            6) rollback_backup ;;
            7) backup_local ;;
            8) run_installer ;;
            9) custom_version_menu ;;
            10) uninstall ;;
            11) systemctl_cmd enable ;;
            12) systemctl_cmd disable ;;
            13) run_binary uri ;;
            14) run_binary admin -show ;;
            15) run_binary setting -show ;;
            16) run_binary admin -reset ;;
            17) run_binary setting -reset ;;
            18) run_doctor ;;
            19) run_doctor --full ;;
            20) run_binary doctor --components ;;
            21) run_binary ip-cert status ;;
            22) rotate_cookie_key ;;
            23) admin_set_menu ;;
            24) setting_set_menu ;;
            25) bbr_enable ;;
            26) bbr_disable ;;
            27) ssl_certificate_menu ;;
            28) cloudflare_ssl_notice ;;
            0) exit 0 ;;
            *) usage ;;
        esac
    done
}

command="${1:-}"
if [[ $# -gt 0 ]]; then
    shift
fi

case "${command}" in
    "")
        menu
        ;;
    start|stop|restart|enable|disable)
        systemctl_cmd "${command}"
        ;;
    status)
        show_status
        ;;
    log)
        show_log
        ;;
    uri|admin|setting|migrate|decrypt-backup|ip-cert)
        run_binary "${command}" "$@"
        ;;
    build-info)
        print_build_info
        ;;
    version|-v|--version)
        show_version
        ;;
    install|update)
        run_installer "$@"
        ;;
    rotate-cookie-key)
        rotate_cookie_key
        ;;
    migrate-from-sui)
        run_installer --migrate-from-sui "$@"
        ;;
    doctor|check)
        run_doctor "$@"
        ;;
    diagnose|report)
        run_doctor --full "$@"
        ;;
    backup)
        backup_local
        ;;
    rollback)
        rollback_backup "$@"
        ;;
    bbr-enable)
        bbr_enable
        ;;
    bbr-disable)
        bbr_disable
        ;;
    uninstall)
        uninstall "$@"
        ;;
    help|-h|--help)
        usage
        ;;
    *)
        run_binary "${command}" "$@"
        ;;
esac
