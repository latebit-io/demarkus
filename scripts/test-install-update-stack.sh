#!/usr/bin/env bash
# Test: update_stack_component refreshes an installed library in place,
# skips an absent one, and never touches config or units. Regression for a
# stack host whose library was installed once and never refreshed by `update`.
#
# Sourced out of install.sh against a fake INSTALL_DIR/SYSTEMD_DIR; no network.
#
# Usage: bash scripts/test-install-update-stack.sh [path/to/install.sh]
set -euo pipefail

SRC="${1:-$(cd "$(dirname "$0")/.." && pwd)/install.sh}"
[ -f "$SRC" ] || { echo "not found: $SRC" >&2; exit 1; }
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

log_info() { :; }
log_warn() { :; }
log_error() { :; }
log_step() { :; }

INSTALL_DIR="$TMP/bin"
SYSTEMD_DIR="$TMP/systemd"
# shellcheck disable=SC2034  # read by the functions sourced from install.sh
PLATFORM="linux"
# shellcheck disable=SC2034  # consumed by the function sourced from install.sh
SUDO=""
mkdir -p "$INSTALL_DIR" "$SYSTEMD_DIR"

# Record what the updater would have done instead of doing it.
CALLS="$TMP/calls"
: > "$CALLS"
fetch_library_binary() { echo "fetch_library $*" >> "$CALLS"; _LIBRARY_VERSION="9.9.9"; }
download_and_verify_asset() { echo "download $1 $2 $3" >> "$CALLS"; }
download_asset_file() { echo "download_file $1 $2" >> "$CALLS"; }
install_binary_atomic() { echo "install $(basename "$2")" >> "$CALLS"; }
# Stub systemctl so a restart is recorded, never executed.
systemctl() { echo "systemctl $*" >> "$CALLS"; }

eval "$(awk '/^stack_component_installed\(\)/,/^\}$/' "$SRC")"
eval "$(awk '/^update_stack_components\(\)/,/^\}$/' "$SRC")"
eval "$(awk '/^update_stack_component\(\)/,/^\}$/' "$SRC")"

fail() { echo "FAIL: $1" >&2; exit 1; }

# 1. Absent component: no download, no restart.
: > "$CALLS"
update_stack_component "demarkus-library" "demarkus-library" "" "$TMP"
[ ! -s "$CALLS" ] || fail "an uninstalled component must be skipped silently, got: $(cat "$CALLS")"

# 2. Installed via binary: refreshed and restarted.
: > "$CALLS"
touch "$INSTALL_DIR/demarkus-library"; chmod +x "$INSTALL_DIR/demarkus-library"
update_stack_component "demarkus-library" "demarkus-library" "" "$TMP"
grep -q "^fetch_library " "$CALLS" || fail "installed library was not refreshed"
grep -q "try-restart demarkus-library" "$CALLS" || fail "library was not restarted"

# 3. Installed via unit only (binary elsewhere): still refreshed.
: > "$CALLS"
rm -f "$INSTALL_DIR/demarkus-library"
touch "$SYSTEMD_DIR/demarkus-library.service"
update_stack_component "demarkus-library" "demarkus-library" "" "$TMP"
grep -q "^fetch_library " "$CALLS" || fail "unit-only install was not refreshed"
rm -f "$SYSTEMD_DIR/demarkus-library.service"

# 4. An explicit pin is honoured instead of resolving latest.
: > "$CALLS"
touch "$INSTALL_DIR/demarkus-library"; chmod +x "$INSTALL_DIR/demarkus-library"
update_stack_component "demarkus-library" "demarkus-library" "0.23.2" "$TMP"
grep -q "^fetch_library 0.23.2 " "$CALLS" || fail "pinned library version not passed through: $(cat "$CALLS")"
rm -f "$INSTALL_DIR/demarkus-library"

# 5. Default (empty) version reaches the resolver rather than being skipped.
: > "$CALLS"
touch "$INSTALL_DIR/demarkus-library"; chmod +x "$INSTALL_DIR/demarkus-library"
update_stack_component "demarkus-library" "demarkus-library" "" "$TMP"
grep -q "^fetch_library  " "$CALLS" || grep -q "^fetch_library $" "$CALLS" \
  || grep -qE "^fetch_library( |$)" "$CALLS" || fail "empty version did not reach the resolver: $(cat "$CALLS")"

# 6. A failed restart is recorded, not swallowed.
: > "$CALLS"
_STACK_RESTART_FAILED=0
systemctl() { echo "systemctl $*" >> "$CALLS"; return 1; }
update_stack_component "demarkus-library" "demarkus-library" "" "$TMP"
[ "${_STACK_RESTART_FAILED:-0}" = "1" ] || fail "a failed restart must be recorded"
systemctl() { echo "systemctl $*" >> "$CALLS"; }
_STACK_RESTART_FAILED=0
rm -f "$INSTALL_DIR/demarkus-library"

# 7. Non-linux hosts have no stack services.
: > "$CALLS"
PLATFORM="darwin"
update_stack_component "demarkus-library" "demarkus-library" "" "$TMP"
[ ! -s "$CALLS" ] || fail "stack update must be linux-only, got: $(cat "$CALLS")"
PLATFORM="linux"

# 8. update_stack_components with no library installed is a no-op, not a
# failure; with one installed it reaches the library refresh.
# shellcheck disable=SC2034  # consumed by the functions sourced from install.sh
LIBRARY_SERVICE="demarkus-library"
: > "$CALLS"
( update_stack_components "" "$TMP" ) 2>/dev/null || fail "absent library must not fail the update"
[ ! -s "$CALLS" ] || fail "absent library triggered a refresh: $(cat "$CALLS")"
touch "$INSTALL_DIR/demarkus-library"; chmod +x "$INSTALL_DIR/demarkus-library"
update_stack_components "0.23.2" "$TMP"
grep -q "^fetch_library 0.23.2 " "$CALLS" || fail "update_stack_components did not refresh the library: $(cat "$CALLS")"
rm -f "$INSTALL_DIR/demarkus-library"

# 9. A non-linux host skips the whole refresh, even with a stray binary.
PLATFORM="darwin"
touch "$INSTALL_DIR/demarkus-library"; chmod +x "$INSTALL_DIR/demarkus-library"
: > "$CALLS"
( update_stack_components "" "$TMP" ) 2>/dev/null || fail "non-linux refresh must not fail the update"
[ ! -s "$CALLS" ] || fail "non-linux host attempted a component refresh: $(cat "$CALLS")"
rm -f "$INSTALL_DIR/demarkus-library"
# shellcheck disable=SC2034  # read by the functions sourced from install.sh
PLATFORM="linux"

# 10. install_binary_atomic must replace by rename, not write in place: writing
# over a live executable fails with ETXTBSY. A rename gives dest a new inode;
# an in-place copy keeps the old one, so the inode is the observable proof.
eval "$(awk '/^install_binary_atomic\(\)/,/^\}$/' "$SRC")"
inode_of() { ls -i "$1" | awk '{print $1}'; }
DEST="$TMP/bin/demarkus-fake"
printf 'old\n' > "$DEST"; chmod 755 "$DEST"
BEFORE=$(inode_of "$DEST")
printf 'new\n' > "$TMP/new-binary"
install_binary_atomic "$TMP/new-binary" "$DEST" || fail "atomic replace failed"
AFTER=$(inode_of "$DEST")
[ "$BEFORE" != "$AFTER" ] || fail "dest was written in place (inode unchanged); a live executable would give ETXTBSY"
grep -q "^new$" "$DEST" || fail "new content not in place"
[ -x "$DEST" ] || fail "replacement is not executable"
[ -z "$(find "$TMP/bin" -name 'demarkus-fake.new.*' 2>/dev/null)" ] || fail "staging file left behind"

eval "$(awk '/^install_binaries\(\)/,/^\}$/' "$SRC")"
mkdir "$TMP/archive"
for binary in demarkus-server demarkus-mcp; do
  printf 'old\n' > "$INSTALL_DIR/$binary"
  printf 'new\n' > "$TMP/archive/$binary"
done
SERVER_BEFORE=$(inode_of "$INSTALL_DIR/demarkus-server")
MCP_BEFORE=$(inode_of "$INSTALL_DIR/demarkus-mcp")
install_binaries "$TMP/archive" demarkus-server demarkus-mcp demarkus-absent
[ "$SERVER_BEFORE" != "$(inode_of "$INSTALL_DIR/demarkus-server")" ] || fail "demarkus-server was written in place"
[ "$MCP_BEFORE" != "$(inode_of "$INSTALL_DIR/demarkus-mcp")" ] || fail "demarkus-mcp was written in place"
for binary in demarkus-server demarkus-mcp; do
  grep -q "^new$" "$INSTALL_DIR/$binary" || fail "$binary was not updated"
  [ -x "$INSTALL_DIR/$binary" ] || fail "$binary is not executable"
done
[ ! -e "$INSTALL_DIR/demarkus-absent" ] || fail "a binary missing from the archive was installed"

set +e
(set -e; install_binary_atomic() { return 1; }; install_binaries "$TMP/archive" demarkus-server demarkus-mcp)
STATUS=$?
set -e
[ "$STATUS" -ne 0 ] || fail "a failed install was reported as success"

TARGET="$TMP/elsewhere"
printf 'old\n' > "$TARGET"
ln -s "$TARGET" "$TMP/bin/demarkus-linked"
install_binary_atomic "$TMP/new-binary" "$TMP/bin/demarkus-linked" || fail "linked replace failed"
[ -L "$TMP/bin/demarkus-linked" ] || fail "the link was replaced by a file"
grep -q "^new$" "$TARGET" || fail "the linked binary was not updated"

printf 'old\n' > "$TARGET"
(
  # shellcheck disable=SC2034  # read by install_binary_atomic
  SUDO=as_root
  as_root() { AS_ROOT=1 "$@"; }
  readlink() { [ "${AS_ROOT:-}" = 1 ] && command readlink "$@"; }
  install_binary_atomic "$TMP/new-binary" "$TMP/bin/demarkus-linked"
) || fail "a link only root can resolve was refused"
grep -q "^new$" "$TARGET" || fail "the binary behind a root-only link was not updated"

ln -s "$TMP/missing/demarkus" "$TMP/bin/demarkus-dangling"
if install_binary_atomic "$TMP/new-binary" "$TMP/bin/demarkus-dangling" 2>/dev/null; then
  fail "a link that cannot be resolved was reported as installed"
fi
[ -L "$TMP/bin/demarkus-dangling" ] || fail "the dangling link was replaced by a file"

if (install() { command install "$@"; return 1; }; install_binary_atomic "$TMP/new-binary" "$DEST"); then
  fail "a failed copy was reported as success"
fi
[ -z "$(find "$TMP/bin" -name '*.new.*')" ] || fail "a failed copy left its staging file"

echo "PASS: update_stack_component"
