#!/usr/bin/env bash
# Prints guidance file $1 as an injectSteps system message.
set -uo pipefail
text="$(awk '!body && (/^<!--.*-->$/ || /^$/) { next } { body = 1; print }' "$1")" || exit 1
text="${text//\\/\\\\}"
text="${text//\"/\\\"}"
text="${text//$'\t'/\\t}"
text="${text//$'\r'/\\r}"
text="${text//$'\n'/\\n}"
printf '{"injectSteps":[{"systemMessage":{"systemMessage":"%s"}}]}\n' "${text}"
