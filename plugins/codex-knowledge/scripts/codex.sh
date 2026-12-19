#!/usr/bin/env bash
set -euo pipefail

helper="$HOME/.demarkus/bin/demarkus-plugin"
if [[ ${2-} == ConsultFirst && ! -s $HOME/.demarkus/plugin-knowledge.consult-first && ! -s ${PLUGIN_ROOT:?}/context/brand.json ]]; then
  exit 0
fi
probe() { "$@" </dev/null >/dev/null 2>&1; }
if [[ $1 != endpoint && $2 == SessionStart ]]; then
  bash "${PLUGIN_ROOT:?}/scripts/bootstrap.sh" </dev/null >&2 ||
    echo "[demarkus] bootstrap failed. Trying the installed helper." >&2
  if [[ ! -x $helper && -x $helper-codex ]]; then helper="$helper-codex"; fi
  if probe "$helper" hook supported; then
    exec "$helper" hook codex "$@"
  fi
  if [[ $1 == memory && -x $helper ]]; then
    "$helper" provision </dev/null >&2 || echo "[demarkus] provisioning failed" >&2
  fi
fi

if [[ -x $helper-codex ]] && ! probe "$helper" codex supported "$@" &&
  { probe "$helper-codex" codex supported "$@" || ! probe "$helper" codex supported; }; then
  exec "$helper-codex" codex "$@"
fi
exec "$helper" codex "$@"
