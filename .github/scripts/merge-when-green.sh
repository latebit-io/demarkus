#!/usr/bin/env bash
set -euo pipefail

pr=$1
sha=$2
pause=${POLL_SECONDS:-15}

ci_state() {
  gh run list --workflow ci.yml --event pull_request --commit "$sha" --limit 1 \
    --json status,conclusion --jq '.[] | .status + " " + .conclusion'
}

state=""
for (( poll = 0; poll < 120; poll++ )); do
  state=$(ci_state) || state=""
  if [[ $state == completed* ]]; then break; fi
  sleep "$pause"
done
if [[ $state != "completed success" ]]; then
  echo "::error::CI for $sha: ${state:-no run}" >&2
  exit 1
fi

gh pr review "$pr" --approve
for (( try = 0; try < 5; try++ )); do
  if GH_TOKEN=$MERGE_TOKEN gh pr merge "$pr" --squash --match-head-commit "$sha" --body ""; then exit 0; fi
  sleep "$pause"
done
echo "::error::could not merge $pr" >&2
exit 1
