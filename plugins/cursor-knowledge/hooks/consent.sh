#!/usr/bin/env bash
# beforeMCPExecution consent check; the generator wires it into opt-in brands.
set -uo pipefail
BIN="${HOME}/.demarkus/bin/demarkus-plugin"
DEMARKUS_BRAND_FILE="$(dirname "$0")/../context/brand.json"
export DEMARKUS_BRAND_FILE
# Exit 2 denies: a missing, failing or older binary.
if [ ! -x "${BIN}" ]; then
  echo "[demarkus] ${BIN} missing, so consent is unchecked; call blocked" >&2
  exit 2
fi
"${BIN}" consent --format cursor || {
  echo "[demarkus] consent check failed (exit $?); call blocked. Retry, or reinstall ${BIN}" >&2
  exit 2
}
