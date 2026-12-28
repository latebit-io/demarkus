#!/usr/bin/env bash
set -euo pipefail

SRC="${1:-$(cd "$(dirname "$0")/.." && pwd)/install.sh}"
[ -f "$SRC" ] || { echo "not found: $SRC" >&2; exit 1; }
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
CALLS="$TMP/calls"
FAIL_AT=""

record() {
  echo "$*" >> "$CALLS"
  [ "$*" != "$FAIL_AT" ] || exit 1
}
fail() { echo "FAIL: $*" >&2; exit 1; }
run() {
  : > "$CALLS"
  set +e
  (set -e; "$@")
  STATUS=$?
  set -e
}

for fn in log_info log_warn log_error log_step detect_platform check_install_permissions \
  create_system_user setup_config_dir setup_content_dir setup_udp_buffers fix_cert_permissions; do
  eval "$fn() { :; }"
done
read_existing_config() { EXISTING_ROOT="$TMP/root" EXISTING_DOMAIN=""; }
fetch_latest_version() { record "version $1"; echo 1.0.0; }
download_and_verify() { record "download $1"; }
download_and_verify_asset() { record "download $1"; }
download_asset_file() { record "download $2"; }
install_binaries() { shift; record "install $*"; }
generate_token() { record token; }
setup_tls() { record certificate; }
setup_cert_renewal() { record renewal; }
installed_server_pids() { echo 1; }
stop_service() { record stop; }
for fn in launchctl systemctl stop_installed_server; do
  eval "$fn() { record stop; }"
done
setup_launchd() { record start; exit 0; }

for fn in do_install do_install_client; do
  body=$(awk "/^${fn}\\(\\)/,/^\\}\$/" "$SRC")
  [ -n "$body" ] || fail "install.sh has no $fn"
  eval "$body"
done

PLATFORM=darwin IS_WSL=false INSTALL_DIR="$TMP/bin" CONFIG_DIR="$TMP/config" DEFAULT_ROOT="$TMP/root" SUDO=""

downloads="version server
download server
version client
download client
download demarkus-tui
download demarkus-mcp
version tools
download demarkus-tools_checksums.txt
download demarkus-token
download demarkus-publish"
before_stop="$downloads
install demarkus-server
install demarkus demarkus-tui demarkus-mcp
install demarkus-token demarkus-publish
token
certificate
renewal"

run do_install --domain demarkus.test
[ "$STATUS" -eq 0 ] || fail "install: want success, got: $(cat "$CALLS")"
[ "$(cat "$CALLS")" = "$before_stop"$'\nstop\nstart' ] || fail "install order: $(cat "$CALLS")"

while read -r FAIL_AT; do
  run do_install --domain demarkus.test
  [ "$STATUS" -ne 0 ] || fail "$FAIL_AT failed: install went on"
  if grep -qx stop "$CALLS"; then fail "$FAIL_AT failed after the server stopped"; fi
  if grep -qxF "$FAIL_AT" <<<"$downloads" && grep -q '^install' "$CALLS"; then
    fail "$FAIL_AT failed after a binary was replaced"
  fi
done <<<"$before_stop"

FAIL_AT="download demarkus-mcp"
run do_install_client 1.0.0
[ "$STATUS" -ne 0 ] || fail "client: $FAIL_AT failed: install went on"
if grep -q '^install' "$CALLS"; then fail "client: $FAIL_AT failed after a binary was replaced"; fi

echo "PASS: install stops the server last"
