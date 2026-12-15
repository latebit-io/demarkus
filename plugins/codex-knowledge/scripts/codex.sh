#!/usr/bin/env bash
set -euo pipefail

helper="$HOME/.demarkus/bin/demarkus-plugin"
if [[ ${2-} == ConsultFirst && ! -s $HOME/.demarkus/plugin-knowledge.consult-first ]]; then
  exit 0
fi
if [[ $1 != endpoint && $2 == SessionStart ]]; then
  bash "${PLUGIN_ROOT:?}/scripts/bootstrap.sh" </dev/null >&2
  if [[ $1 == memory ]]; then
    "$helper" provision </dev/null >&2 || echo "[demarkus] provisioning failed" >&2
  fi
fi

if [[ -x $helper-codex ]] && ! "$helper" codex supported </dev/null >/dev/null 2>&1; then
  helper="$helper-codex"
fi
exec "$helper" codex "$@"
