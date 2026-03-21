#!/usr/bin/env bash
set -euo pipefail

INSTALL_DIR="${INSTALL_DIR:-/opt/social-auto-poster}"
SYSTEMD_DIR="/etc/systemd/system"
RELEASE_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

require_root() {
  if [[ "${EUID}" -ne 0 ]]; then
    echo "Please run as root."
    exit 1
  fi
}

install_packages() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  apt-get install -y \
    ca-certificates \
    curl \
    bash \
    coreutils \
    rsync \
    sed \
    tar \
    python3 \
    python3-venv \
    python3-pip \
    nodejs \
    npm
}

prepare_dirs() {
  mkdir -p "${INSTALL_DIR}/bin"
  mkdir -p "${INSTALL_DIR}/current"
  mkdir -p "${INSTALL_DIR}/secrets"
  mkdir -p "${INSTALL_DIR}/user_skills"
}

sync_release() {
  rsync -a --delete \
    --exclude '.env' \
    --exclude '.git' \
    --exclude '.runtime' \
    --exclude '.dist' \
    --exclude 'node_modules' \
    "${RELEASE_ROOT}/" "${INSTALL_DIR}/current/"

  install -m 755 "${INSTALL_DIR}/current/bin/autocontentd" "${INSTALL_DIR}/bin/autocontentd"
  install -m 755 "${INSTALL_DIR}/current/bin/weboperator" "${INSTALL_DIR}/bin/weboperator"
}

install_python_deps() {
  python3 -m venv "${INSTALL_DIR}/venv"
  "${INSTALL_DIR}/venv/bin/pip" install --upgrade pip
  "${INSTALL_DIR}/venv/bin/pip" install -r "${INSTALL_DIR}/current/workers/telegram_operator/requirements.txt"
  "${INSTALL_DIR}/venv/bin/pip" install -r "${INSTALL_DIR}/current/workers/telegram_source_collector/requirements.txt"
}

install_node_deps() {
  cd "${INSTALL_DIR}/current/workers/notebooklm_operator"
  npm install --omit=dev
}

install_env_template() {
  if [[ ! -f "${INSTALL_DIR}/app.env" ]]; then
    cp "${INSTALL_DIR}/current/.env.example" "${INSTALL_DIR}/app.env"
  fi
}

install_systemd_units() {
  for unit in \
    social-auto-poster.service \
    social-auto-poster-web.service \
    social-auto-poster-telegram-operator.service \
    social-auto-poster-telegram-source.service \
    social-auto-poster-notebooklm.service
  do
    sed "s#__INSTALL_DIR__#${INSTALL_DIR//\#/\\#}#g" \
      "${INSTALL_DIR}/current/deploy/systemd/${unit}" \
      > "${SYSTEMD_DIR}/${unit}"
  done

  systemctl daemon-reload
}

print_next_steps() {
  cat <<EOF

Install complete.

Next steps:
1. Edit ${INSTALL_DIR}/app.env
2. Apply database schema:
   psql "\$DATABASE_URL" -f ${INSTALL_DIR}/current/db/schema.sql
3. If you use Telethon, copy your session file into:
   ${INSTALL_DIR}/secrets/
4. Start services as needed:
   systemctl enable --now social-auto-poster.service
   systemctl enable --now social-auto-poster-web.service
   systemctl enable --now social-auto-poster-telegram-operator.service
   systemctl enable --now social-auto-poster-telegram-source.service
   systemctl enable --now social-auto-poster-notebooklm.service

EOF
}

require_root
install_packages
prepare_dirs
sync_release
install_python_deps
install_node_deps
install_env_template
install_systemd_units
print_next_steps
