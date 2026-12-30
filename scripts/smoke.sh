#!/bin/bash
# Smoke test of built binaries over real QUIC: the file server on a temp root,
# the knowledge server on a file world with no GCS, and the knowledge server
# against fake-gcs-server in Docker.
#
# usage: bash scripts/smoke.sh [file|file-world|knowledge|all]   (default all)
# build: make server knowledge client tools
set -u

cd "$(dirname "$0")/.." || exit 2
MODE=${1:-all}
FILE_PORT=${SMOKE_FILE_PORT:-16409}
FILE_WORLD_PORT=${SMOKE_FILE_WORLD_PORT:-16412}
FILE_WORLD_HEALTH_PORT=${SMOKE_FILE_WORLD_HEALTH_PORT:-18183}
KNOWLEDGE_PORT=${SMOKE_KNOWLEDGE_PORT:-16410}
HEALTH_PORT=${SMOKE_HEALTH_PORT:-18181}
# A second knowledge replica over the same bucket, hinted by the first.
KNOWLEDGE_PORT_B=${SMOKE_KNOWLEDGE_PORT_B:-16411}
HEALTH_PORT_B=${SMOKE_HEALTH_PORT_B:-18182}
PEER_PORT=${SMOKE_PEER_PORT:-16420}
PEER_PORT_B=${SMOKE_PEER_PORT_B:-16421}
GCS_PORT=${SMOKE_GCS_PORT:-14443}
GCS_IMAGE=${SMOKE_GCS_IMAGE:-fsouza/fake-gcs-server:latest}
GCS_NAME="demarkus-smoke-gcs-$$"
STEP_LIMIT=${SMOKE_STEP_LIMIT:-15}
case "$STEP_LIMIT" in
'' | *[!0-9]* | 0*)
  echo "SMOKE_STEP_LIMIT must be a positive whole number of seconds (got '$STEP_LIMIT')" >&2
  exit 2
  ;;
esac
WORLD_ID=52b471f7-8d38-4c89-b44a-6f4f8b1a4f48
POLICY=/.well-known/demarkus/policy.md

for bin in server/bin/demarkus-server knowledge/bin/demarkus-knowledge client/bin/demarkus client/bin/demarkus-mcp tools/bin/demarkus-token; do
  if [ ! -x "$bin" ]; then
    echo "missing $bin: run make server knowledge client tools" >&2
    exit 2
  fi
done

WORK=$(mktemp -d)
SERVER_PID=""
WATCH_PID=""
REPLICA_PID=""
cleanup() {
  [ -n "$WATCH_PID" ] && kill "$WATCH_PID" 2>/dev/null
  [ -n "$SERVER_PID" ] && kill "$SERVER_PID" 2>/dev/null
  [ -n "$REPLICA_PID" ] && kill "$REPLICA_PID" 2>/dev/null
  docker rm -f "$GCS_NAME" >/dev/null 2>&1
  if [ "${SMOKE_KEEP:-}" = 1 ]; then echo "kept $WORK"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT

C=(client/bin/demarkus -insecure -no-cache -v)
pass=0
fail=0

# bounded command...: kill it after STEP_LIMIT seconds, so one stalled QUIC
# request or curl call cannot hang the run. macOS ships no timeout(1).
bounded() {
  local pid dog status
  "$@" &
  pid=$!
  # Detached from stdout, or a command substitution would wait out the sleep.
  (
    sleep "$STEP_LIMIT"
    kill "$pid" 2>/dev/null
  ) >/dev/null 2>&1 &
  dog=$!
  wait "$pid"
  status=$?
  kill "$dog" 2>/dev/null
  wait "$dog" 2>/dev/null
  return $status
}

# check <want|avoid> <label> <pattern> -- command...
# avoid also needs the command to succeed: a crash must not read as "absent".
check() {
  local mode=$1 label=$2 pattern=$3 out status found=avoid
  shift 4
  out=$(bounded "$@" 2>&1 </dev/null)
  status=$?
  if printf '%s' "$out" | grep -qE -- "$pattern"; then found=want; fi
  if [ "$found" = "$mode" ] && { [ "$mode" = want ] || [ "$status" -eq 0 ]; }; then
    pass=$((pass + 1))
    echo "PASS  $label"
  else
    fail=$((fail + 1))
    echo "FAIL  $label ($mode /$pattern/, exit $status)"
    printf '%s\n' "$out" | head -8 | sed 's/^/      /'
  fi
}
expect() { check want "$@"; }
refute() { check avoid "$@"; }

# mint <label> <paths> <ops>: appends to the tokens file, prints the raw token.
mint() {
  tools/bin/demarkus-token generate -label "$1" -paths "$2" -ops "$3" -tokens "$WORK/tokens.toml" 2>/dev/null </dev/null | tail -1
}

# retry <what> command...: up to ten seconds for a service to come up.
retry() {
  local what=$1 tries=0
  shift
  until bounded "$@" >/dev/null 2>&1 </dev/null; do
    tries=$((tries + 1))
    if [ "$tries" -ge 50 ]; then
      echo "FAIL  $what never came up"
      fail=$((fail + 1))
      return 1
    fi
    sleep 0.2
  done
}

# setup_failed <step>: a setup step that fails must fail the run.
setup_failed() {
  fail=$((fail + 1))
  echo "FAIL  setup: $1"
  return 1
}

healthy() { "${C[@]}" "$1/health" 2>&1 | grep -q '^\[ok\]'; }

# start_server <url> <log> command...: background the server, wait for health.
start_server() {
  local url=$1 log=$2
  shift 2
  "$@" >>"$log" 2>&1 </dev/null &
  SERVER_PID=$!
  # A server that never answers must not outlive the run holding its port.
  retry "server at $url" healthy "$url" || { stop_server; return 1; }
}

stop_server() {
  [ -z "$SERVER_PID" ] && return 0
  kill -TERM "$SERVER_PID" 2>/dev/null
  wait "$SERVER_PID" 2>/dev/null
  local status=$?
  SERVER_PID=""
  return $status
}

# verbs <url>: every verb, auth, paging, archive and lookup through the CLI.
verbs() {
  local U=$1 n page1 page2 cursor hash
  expect "health" '^\[ok\]' -- "${C[@]}" "$U/health"
  expect "publish without token is unauthorized" 'unauthorized' -- "${C[@]}" -X PUBLISH -force -body "# A" "$U/docs/a.md"
  expect "publish with a read-only token is not permitted" 'not-permitted' -- "${C[@]}" -X PUBLISH -force -auth "$R" -body "# A" "$U/docs/a.md"
  expect "publish creates v1" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=smoke,alpha -body $'# A\none' "$U/docs/a.md"
  for n in b c d e; do
    expect "publish creates $n.md" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=smoke -body "# $n" "$U/docs/$n.md"
  done
  expect "stale expected-version conflicts" 'conflict' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 7 -body "# A2" "$U/docs/a.md"
  expect "create-only on an existing doc conflicts" 'conflict' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -body "# A2" "$U/docs/a.md"
  expect "non .md path is bad-request" 'bad-request' -- "${C[@]}" -X PUBLISH -force -auth "$W" -body "x" "$U/docs/a.txt"
  expect "append makes v2" 'created' -- "${C[@]}" -X APPEND -auth "$W" -expected-version 1 -body "two" "$U/docs/a.md"
  expect "publish without a version is refused before it is sent" 'requires -expected-version' -- "${C[@]}" -X PUBLISH -auth "$W" -body "x" "$U/docs/a.md"
  expect "a stale publish offers a merge candidate" 'merge-candidate.*publish-at-version=2' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 1 -body $'# A\none\nmine' "$U/docs/a.md"
  expect "on-conflict fail reports the bare conflict" '^\[conflict\]' -- "${C[@]}" -X PUBLISH -on-conflict fail -auth "$W" -expected-version 1 -body "x" "$U/docs/a.md"
  expect "append resolves its own version" 'created' -- "${C[@]}" -X APPEND -auth "$W" -body "more" "$U/docs/b.md"
  expect "fetch returns the joined body" '^two$' -- "${C[@]}" "$U/docs/a.md"
  expect "fetch carries version 2" 'version=2' -- "${C[@]}" "$U/docs/a.md"
  expect "fetch of v1 omits the append" '^one$' -- "${C[@]}" "$U/docs/a.md/v1"
  expect "versions has a valid chain" 'chain-valid=true' -- "${C[@]}" -X VERSIONS "$U/docs/a.md"
  expect "versions counts two" 'total=2' -- "${C[@]}" -X VERSIONS "$U/docs/a.md"
  expect "fetch of a missing doc is not-found" 'not-found' -- "${C[@]}" "$U/docs/missing.md"
  expect "traversal is not-found" 'not-found' -- "${C[@]}" "$U/docs/../../etc/passwd"
  page1=$("${C[@]}" -X LIST -page-size 2 "$U/docs/" 2>&1 </dev/null)
  expect "list page 1 has two entries" 'entries=2' -- printf '%s' "$page1"
  expect "list page 1 is marked incomplete" 'complete=false' -- printf '%s' "$page1"
  cursor=$(printf '%s' "$page1" | grep -oE 'next-cursor=[^ ]+' | head -1 | cut -d= -f2)
  page2=$("${C[@]}" -X LIST -page-size 2 -cursor "$cursor" "$U/docs/" 2>&1 </dev/null)
  expect "list page 2 starts at c.md" 'c\.md' -- printf '%s' "$page2"
  refute "list page 2 does not repeat a.md" 'a\.md' -- printf '%s' "$page2"
  expect "unpaged list is complete with five" 'entries=5' -- "${C[@]}" -X LIST "$U/docs/"
  expect "directory fetch generates an index" 'a\.md' -- "${C[@]}" "$U/docs/"
  expect "lookup by tag finds a.md" '/docs/a\.md' -- client/bin/demarkus lookup -insecure -query alpha "$U/"
  expect "lookup body match finds the appended word" '/docs/a\.md' -- client/bin/demarkus lookup -insecure -query two -match body "$U/"
  expect "archive" '^\[ok\]' -- "${C[@]}" -X ARCHIVE -auth "$W" "$U/docs/e.md"
  expect "archived doc leaves the listing" 'entries=4' -- "${C[@]}" -X LIST "$U/docs/"
  expect "archived doc shows with include-archived" 'entries=5' -- "${C[@]}" -X LIST -include-archived "$U/docs/"
  expect "publish to an archived doc is refused" 'archived' -- "${C[@]}" -X PUBLISH -force -auth "$W" -body "# E2" "$U/docs/e.md"
  expect "unarchive with an empty body" '^\[ok\]' -- "${C[@]}" -X PUBLISH -force -auth "$W" -body "" "$U/docs/e.md"
  expect "unarchived doc is listed again" 'entries=5' -- "${C[@]}" -X LIST "$U/docs/"
  expect "publish creates the private doc" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -body "# Secret" "$U/private/s.md"
  expect "private read without token is unauthorized" 'unauthorized' -- "${C[@]}" "$U/private/s.md"
  expect "private read with the reader token" '# Secret' -- "${C[@]}" -auth "$R" "$U/private/s.md"
  refute "private dir hidden from an anonymous root listing" 'private' -- "${C[@]}" -X LIST "$U/"
  expect "private dir visible with the reader token" 'private' -- "${C[@]}" -X LIST -auth "$R" "$U/"
  refute "lookup hides private rows from anonymous" 's\.md' -- client/bin/demarkus lookup -insecure -query Secret -match body "$U/"
  hash=$("${C[@]}" "$U/docs/b.md" 2>&1 </dev/null | grep -oE 'content-hash=sha256-[0-9a-f]+' | head -1 | cut -d= -f2)
  expect "fetch carries a content hash" 'sha256-[0-9a-f]{64}' -- echo "$hash"
  expect "a reserved hash path is not-found" 'not-found' -- "${C[@]}" "$U/$hash"
}

# start_watch <url>: a background `demarkus watch` on /watched/, one line per
# change into $WORK/watch.out. It reconnects on its own across a restart.
start_watch() {
  : >"$WORK/watch.out"
  client/bin/demarkus watch -insecure "$1/watched/" >"$WORK/watch.out" 2>"$WORK/watch.err" </dev/null &
  WATCH_PID=$!
  sleep 1
}

# stop_watch: Ctrl-C ends the watch with exit 0.
stop_watch() {
  [ -z "$WATCH_PID" ] && return 0
  kill -INT "$WATCH_PID" 2>/dev/null
  wait "$WATCH_PID" 2>/dev/null
  local status=$?
  WATCH_PID=""
  expect "watch exits cleanly on interrupt" '^0$' -- echo "$status"
  refute "watch printed no error" '.' -- cat "$WORK/watch.err"
}

# watch_lines <n>: waits up to STEP_LIMIT seconds for n lines of watch output.
watch_lines() {
  local tries=0
  until [ "$(wc -l <"$WORK/watch.out")" -ge "$1" ]; do
    tries=$((tries + 1))
    [ "$tries" -ge $((STEP_LIMIT * 10)) ] && return 0
    sleep 0.1
  done
}

# watch_stream <url>: the watch sees a publish, an append and an archive under
# its prefix, nothing beside it, and the append's hash fetches the body.
watch_stream() {
  local U=$1 hash
  expect "watched publish creates v1" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=domain:smoke -meta agent=smoke -body "# W" "$U/watched/w.md"
  # agent names one write and is never inherited (SPEC 6.6): the append states its own.
  expect "watched append makes v2" 'created' -- "${C[@]}" -X APPEND -auth "$W" -meta agent=smoke -body "more" "$U/watched/w.md"
  expect "publish beside the watched prefix" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=domain:smoke -body "# Beside" "$U/beside/b.md"
  watch_lines 2
  # The line ends with the agent then the user column, empty for a token write.
  expect "watch printed the publish" $'\tpublish\t/watched/w\.md\t1\tsha256-[0-9a-f]{64}\tsmoke\t$' -- cat "$WORK/watch.out"
  expect "watch printed the append" $'\tappend\t/watched/w\.md\t2\tsha256-[0-9a-f]{64}\tsmoke\t$' -- cat "$WORK/watch.out"
  # Hints carry no content: the version in the line fetches it.
  expect "the append's version fetches the joined body" '^more$' -- "${C[@]}" "$U/watched/w.md/v2"
  expect "watched archive" '^\[ok\]' -- "${C[@]}" -X ARCHIVE -auth "$W" "$U/watched/w.md"
  watch_lines 3
  expect "watch printed the archive" $'\tarchive\t/watched/w\.md\t2\t' -- cat "$WORK/watch.out"
  refute "watch printed nothing beside its prefix" 'beside' -- cat "$WORK/watch.out"
}

# replica_pair <url A> <url B>: with A running, a second replica B over the
# same bucket. A watch on B sees a write through A by A's hint, and after B
# restarts the watch resumes from its cursor without a resync.
replica_pair() {
  local A=$1 B=$2 lines run_start=0
  # Both runs append to one log: run_start scopes each check to its own run.
  start_replica_b() {
    run_start=$( { wc -l <"$WORK/knowledge-b.log"; } 2>/dev/null || echo 0)
    env STORAGE_EMULATOR_HOST="localhost:$GCS_PORT" knowledge/bin/demarkus-knowledge -server-config "$WORK/knowledge-b.yaml" >>"$WORK/knowledge-b.log" 2>&1 </dev/null &
    REPLICA_PID=$!
    retry "replica B at $B" healthy "$B"
  }
  # A forced drain exits 0 too: the log line proves the watch stream ended.
  stop_replica_b() {
    kill -TERM "$REPLICA_PID" 2>/dev/null
    wait "$REPLICA_PID" 2>/dev/null
    REPLICA_PID=""
    expect "replica B drained its connections" 'all connections drained' -- tail -n "+$((run_start + 1))" "$WORK/knowledge-b.log"
  }
  start_replica_b || return 1
  expect "replica B enabled peer hints" 'peer hints enabled' -- cat "$WORK/knowledge-b.log"
  start_watch "$B"
  expect "publish through A" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=domain:smoke -meta agent=smoke -body "# Via A" "$A/watched/via-a.md"
  watch_lines 1
  expect "B's watch printed A's publish" $'\tpublish\t/watched/via-a\.md\t1\t' -- cat "$WORK/watch.out"
  expect "A's hint reached B" '"msg":"peer hint"' -- cat "$WORK/knowledge-b.log"
  # Restart B under the open watch: the cursor is the world's, so B resumes
  # it from the receipt window rather than answering resync.
  stop_replica_b
  start_replica_b || return 1
  expect "publish through A after B restarted" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=domain:smoke -body "# Again" "$A/watched/again.md"
  watch_lines 2
  expect "B's restarted watch printed the next publish" $'\tpublish\t/watched/again\.md\t1\t' -- cat "$WORK/watch.out"
  refute "no resync across B's restart" 'resync' -- cat "$WORK/watch.out"
  lines=$(wc -l <"$WORK/watch.out" | tr -d ' ')
  expect "exactly the two publishes reached B's watch" '^2$' -- echo "$lines"
  stop_watch
  stop_replica_b
}

pruning() {
  local D="$1/pruning/p.md"
  expect "prune token publishes with retention" 'created' -- "${C[@]}" -X PUBLISH -yes -auth "$P" -expected-version 0 -meta retention=5 -body "# P1" "$D"
  expect "publish token updates a retained document" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 1 -body "# P2" "$D"
  expect "publish with retention names the missing prune" 'requires the prune operation' -- "${C[@]}" -X PUBLISH -yes -auth "$W" -expected-version 2 -meta retention=1 -body "# P3" "$D"
  expect "append with retention is not permitted" 'not-permitted' -- "${C[@]}" -X APPEND -yes -auth "$W" -expected-version 2 -meta retention=1 -body "more" "$D"
  expect "the refused writes kept both versions" 'total=2' -- "${C[@]}" -X VERSIONS "$D"
  expect "prune token deletes old versions" 'created' -- "${C[@]}" -X PUBLISH -yes -auth "$P" -expected-version 2 -meta retention=1 -body "# P3" "$D"
  expect "only the newest version is left" 'total=1' -- "${C[@]}" -X VERSIONS "$D"
}

# policy <url>: the write policy as the knowledge server enforces it.
policy() {
  local U=$1
  expect "seeded policy is version 1" 'version=1' -- "${C[@]}" "$U$POLICY"
  # publishpolicy.SeedAgent: the name outlived the binary.
  expect "seeded policy carries the seed marker" 'agent=demarkus-knowledge-server' -- "${C[@]}" "$U$POLICY"
  # A governance document takes the govern operation; publish is refused.
  expect "a publish token cannot rewrite the policy" 'not-permitted' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 1 -meta tags=category:governance -body $'strictness: warn\n' "$U$POLICY"
  expect "replace with a blocking policy" 'created' -- "${C[@]}" -X PUBLISH -auth "$G" -expected-version 1 -meta tags=category:governance -meta type=Policy -body $'# Write Policy\n\nstrictness: block\nrequire_tags: domain\n' "$U$POLICY"
  expect "untagged publish is bad-request" 'bad-request' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -body "# U" "$U/gated/u.md"
  expect "untagged publish names the violation" 'missing-tags' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -body "# U" "$U/gated/u.md"
  expect "tagged publish is created" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -meta tags=domain:smoke -body "# T" "$U/gated/t.md"
  expect "append inheriting tags is created" 'created' -- "${C[@]}" -X APPEND -auth "$W" -expected-version 1 -body "more" "$U/gated/t.md"
  expect "append replacing tags is bad-request" 'bad-request' -- "${C[@]}" -X APPEND -auth "$W" -expected-version 2 -meta tags=other:x -body "more" "$U/gated/t.md"
  expect "unenforceable candidate policy is bad-request" 'bad-request' -- "${C[@]}" -X PUBLISH -auth "$G" -expected-version 2 -meta tags=category:governance -body $'strictness: nonsense\n' "$U$POLICY"
  expect "archiving the required policy is bad-request" 'bad-request' -- "${C[@]}" -X ARCHIVE -auth "$G" "$U$POLICY"
  expect "the policy is still live" 'version=2' -- "${C[@]}" "$U$POLICY"
}

# mcp_call <url> <tool> <json arguments>: one tools/call through the built
# demarkus-mcp over stdio. HOME is private so the run never touches the user's
# graph store, cache or tokens. Stdin stays open until the call is answered,
# as a host keeps it: closing stdin ends the session and cancels the call.
mcp_call() {
  local url=$1 tool=$2 arguments=$3 answered="$WORK/mcp.answered" home="$WORK/${MCP_HOME:-mcphome}"
  mkdir -p "$home"
  rm -f "$answered"
  {
    printf '%s\n' \
      '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"smoke","version":"0"}}}' \
      '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
      "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"$tool\",\"arguments\":$arguments}}"
    waited=0
    while [ ! -e "$answered" ] && [ "$waited" -lt 300 ]; do
      sleep 0.1
      waited=$((waited + 1))
    done
  } | HOME="$home" client/bin/demarkus-mcp -host "$url" -token "$W" -insecure -no-cache 2>>"$WORK/mcp.log" | {
    while IFS= read -r line; do
      case $line in *'"id":2,'* | *'"id":2}'*) printf '%s\n' "$line"; break ;; esac
    done
    : >"$answered"
    cat >/dev/null
  }
}

# mcp_tools <url>: the MCP surface over real QUIC, after verbs has filled /docs.
mcp_tools() {
  local U=$1
  expect "mcp list shows a.md" 'a\.md' -- mcp_call "$U" mark_list '{"url":"/docs/"}'
  expect "mcp versions reports the current version" 'current: 2' -- mcp_call "$U" mark_versions '{"url":"/docs/a.md"}'
  expect "mcp fetch returns the body" 'two' -- mcp_call "$U" mark_fetch '{"url":"/docs/a.md"}'
  expect "mcp lookup body match finds a.md" '/docs/a\.md' -- mcp_call "$U" mark_lookup '{"url":"/","query":"two","match":"body"}'
  expect "mcp explore orients on a.md" 'a\.md' -- mcp_call "$U" mark_explore '{"url":"/docs/a.md"}'
  expect "mcp publish creates a document" 'created' -- mcp_call "$U" mark_publish '{"url":"/mcp/new.md","body":"# New\\n\\nfirst\\n","expected_version":0,"metadata":{"tags":"smoke,mcp","importance":"0.1"}}'
  expect "mcp publish at a stale version offers a merge" 'merge' -- mcp_call "$U" mark_publish '{"url":"/docs/a.md","body":"# A\\nmine\\n","expected_version":1}'
  expect "mcp append resolves the version itself" 'version' -- mcp_call "$U" mark_append '{"url":"/mcp/new.md","body":"second"}'
  expect "mcp fetch sees the append" 'second' -- mcp_call "$U" mark_fetch '{"url":"/mcp/new.md"}'
  expect "mcp publish links to a document" 'created' -- mcp_call "$U" mark_publish '{"url":"/mcp/linking.md","body":"# Linking\n\nReplaces [the first](/mcp/new.md).\n","expected_version":0,"metadata":{"tags":"smoke,mcp","importance":"0.1","rel-supersedes":"/mcp/new.md"}}'
  MCP_HOME=mcphome-second expect "mcp explore lists a link another client wrote" 'incoming: listed by this document.s store.*mcp/linking\.md' -- mcp_call "$U" mark_explore '{"url":"/mcp/new.md"}'
  MCP_HOME=mcphome-second expect "mcp fetch names a document that replaces this one" 'linked-from: /mcp/linking\.md \(supersedes\)' -- mcp_call "$U" mark_fetch '{"url":"/mcp/new.md"}'
  expect "mcp archive archives the linking document" 'archived' -- mcp_call "$U" mark_archive '{"url":"/mcp/linking.md"}'
  unlinked=$(MCP_HOME=mcphome-second mcp_call "$U" mark_explore '{"url":"/mcp/new.md"}')
  expect "mcp explore still lists after the archive" 'incoming: listed by this document.s store' -- printf '%s\n' "$unlinked"
  refute "mcp explore drops an archived link" 'mcp/linking\.md' -- printf '%s\n' "$unlinked"
  expect "mcp archive archives the document" 'archived' -- mcp_call "$U" mark_archive '{"url":"/mcp/new.md"}'
  expect "mcp append route today creates the journal" 'status: created' -- mcp_call "$U" mark_append '{"url":"/","route":"today","body":"Smoke entry.","tags":"smoke"}'
  expect "mcp append route today is idempotent" 'status: present' -- mcp_call "$U" mark_append '{"url":"/","route":"today","body":"Smoke entry.","tags":"smoke"}'
  expect "mcp context primer reads the hub and the journal" 'Journal 20[0-9][0-9]-' -- mcp_call "$U" mark_fetch '{"url":"/.context"}'
  expect "mcp publish seeds a hub to retire" 'created' -- mcp_call "$U" mark_publish '{"url":"/retired/index.md","body":"# Retired\n\nA project that ended.\n","expected_version":0,"metadata":{"tags":"smoke","importance":"0.1"}}'
  expect "mcp archive retires the hub" 'archived' -- mcp_call "$U" mark_archive '{"url":"/retired/index.md"}'
  expect "mcp append route today refuses an archived project" '/retired/ is archived; nothing written' -- mcp_call "$U" mark_append '{"url":"/retired/","route":"today","body":"Late entry.","tags":"smoke"}'
  expect "mcp context primer reports a retired project" 'status: archived' -- mcp_call "$U" mark_fetch '{"url":"/retired/.context"}'
  expect "mcp context primer reports a new project" 'status: new' -- mcp_call "$U" mark_fetch '{"url":"/fresh/.context"}'
  expect "mcp doctor audits the store" 'hygiene report' -- mcp_call "$U" mark_doctor '{"url":"/"}'
  expect "mcp publish seeds a document to curate" 'created' -- mcp_call "$U" mark_publish '{"url":"/curate/c.md","body":"# C\n\nWhat C settles for its readers.\n\n## Step (DONE 2026-01-01)\n\ntext\n","expected_version":0,"metadata":{"tags":"smoke","importance":"0.1"}}'
  expect "mcp curate reports a dated heading" 'status: edit' -- mcp_call "$U" mark_curate '{"url":"/curate/c.md"}'
  curate_hash=$(mcp_call "$U" mark_curate '{"url":"/curate/c.md"}' | sed -n 's/.*proposal: \([0-9a-f]*\).*/\1/p' | head -n1)
  expect "mcp curate report carries a proposal hash" '^[0-9a-f]{16}$' -- printf '%s\n' "$curate_hash"
  if [ -n "$curate_hash" ]; then
    expect "mcp curate apply writes the proposal" 'status: applied' -- mcp_call "$U" mark_curate "{\"url\":\"/curate/c.md\",\"apply\":true,\"proposal\":\"$curate_hash\"}"
    expect "mcp curate apply moved the status under the heading" 'Status: DONE' -- mcp_call "$U" mark_fetch '{"url":"/curate/c.md"}'
  fi
  expect "mcp archive recursive sweeps the directory" 'archived: 1 of 1' -- mcp_call "$U" mark_archive '{"url":"/curate/","recursive":true}'
  expect "mcp archive recursive hid the document" 'archived' -- mcp_call "$U" mark_fetch '{"url":"/curate/c.md"}'
  expect "mcp publish seeds a document to promote" 'created' -- mcp_call "$U" mark_publish '{"url":"/adr/0001-smoke.md","body":"# Smoke Decision\n\nWhat the smoke decides for its readers.\n","expected_version":0,"metadata":{"tags":"smoke","importance":"0.9","type":"Decision"}}'
  stage_out=$(mcp_call "$U" mark_promote '{"url":"/adr/0001-smoke.md","phase":"stage"}')
  expect "mcp promote stage reads the candidate" 'candidate: decision record' -- printf '%s\n' "$stage_out"
  stage_packet=$(printf '%s\n' "$stage_out" | sed -n 's/.*packet: \([0-9a-f]*\).*/\1/p' | head -n1)
  expect "mcp promote stage carries a packet" '^[0-9a-f]{16}$' -- printf '%s\n' "$stage_packet"
  draft='"url":"/shared/smoke.md","body":"# Smoke Decision\n\nWhat the smoke decides, for everyone.\n","metadata":{"tags":"smoke,shared","importance":"0.8","type":"Decision"},"source":"smoke"'
  dry_out=$(mcp_call "$U" mark_promote "{$draft,\"phase\":\"dry_run\"}")
  expect "mcp promote dry_run checks the draft" 'status: ready' -- printf '%s\n' "$dry_out"
  draft_packet=$(printf '%s\n' "$dry_out" | sed -n 's/.*packet: \([0-9a-f]*\).*/\1/p' | head -n1)
  expect "mcp promote dry_run carries a packet" '^[0-9a-f]{16}$' -- printf '%s\n' "$draft_packet"
  if [ -n "$draft_packet" ] && [ -n "$stage_packet" ]; then
    expect "mcp promote apply publishes the draft" 'status: published' -- mcp_call "$U" mark_promote "{$draft,\"phase\":\"apply\",\"packet\":\"$draft_packet\"}"
    expect "mcp promote apply recorded the provenance" 'promoted-from: smoke' -- mcp_call "$U" mark_fetch '{"url":"/shared/smoke.md"}'
    expect "mcp promote stamp writes the markers" 'status: stamped' -- mcp_call "$U" mark_promote "{\"url\":\"/adr/0001-smoke.md\",\"phase\":\"stamp\",\"target\":\"/shared/smoke.md@v1\",\"via\":\"smoke\",\"packet\":\"$stage_packet\"}"
    expect "mcp promote stamp landed under the title" 'promoted: /shared/smoke.md@v1' -- mcp_call "$U" mark_fetch '{"url":"/adr/0001-smoke.md"}'
    live='"url":"/adr/0001-smoke.md","phase":"refresh","body":"# Smoke Decision\n\nRevised.\n"'
    expect "mcp promote refresh sees the copy in sync" 'status: in-sync' -- mcp_call "$U" mark_promote "{$live,\"target\":\"/shared/smoke.md@v1\"}"
    refresh_out=$(mcp_call "$U" mark_promote "{$live,\"target\":\"/shared/smoke.md@v2\"}")
    expect "mcp promote refresh proposes the pull" 'status: stale' -- printf '%s\n' "$refresh_out"
    refresh_packet=$(printf '%s\n' "$refresh_out" | sed -n 's/.*packet: \([0-9a-f]*\).*/\1/p' | head -n1)
    if [ -n "$refresh_packet" ]; then
      expect "mcp promote refresh writes with the packet" 'status: refreshed' -- mcp_call "$U" mark_promote "{$live,\"target\":\"/shared/smoke.md@v2\",\"packet\":\"$refresh_packet\"}"
      expect "mcp promote refresh moved the marker" 'promoted: /shared/smoke.md@v2' -- mcp_call "$U" mark_fetch '{"url":"/adr/0001-smoke.md"}'
    fi
  fi
  refute "mcp stderr has no panic" 'panic|fatal error' -- cat "$WORK/mcp.log"
}

no_errors() {
  # awk prints only the offending lines and exits 0. A peer closing with code 0
  # mid response is a client leaving, as the short lived MCP process does; the
  # server still logs that at ERROR (finding S37).
  refute "$1 log has no ERROR lines" 'level=ERROR' -- \
    awk '/level=ERROR/ && !/write response failed.*Application error 0x0 \(remote\)/' "$2"
}

smoke_file() {
  local U="mark://localhost:$FILE_PORT" before_restart
  echo "== file server"
  mkdir -p "$WORK/root"
  # start_file [VAR=value...]: extra environment for this start.
  start_file() {
    start_server "$U" "$WORK/file.log" env "$@" DEMARKUS_ROOT="$WORK/root" DEMARKUS_PORT="$FILE_PORT" \
      DEMARKUS_TOKENS="$WORK/tokens.toml" server/bin/demarkus-server
  }
  start_file || return 1
  verbs "$U"
  pruning "$U"
  mcp_tools "$U"
  start_watch "$U"
  watch_stream "$U"
  stop_server
  expect "drain with an open watch completes" 'all connections drained' -- tail -n 8 "$WORK/file.log"
  before_restart=$(wc -l <"$WORK/file.log")
  # A watch opening is logged at debug; the reconnect check below waits on it.
  start_file DEMARKUS_LOG_LEVEL=debug || return 1
  expect "restart rebuilds the index and catalog" 'document index built.*entries=[1-9]' -- tail -n "+$((before_restart + 1))" "$WORK/file.log"
  expect "restart serves the same data" 'version=2' -- "${C[@]}" "$U/docs/a.md"
  expect "restart keeps a valid chain" 'chain-valid=true' -- "${C[@]}" -X VERSIONS "$U/docs/a.md"
  # The watch outlives the restart without a resync: the change journal
  # keeps the epoch and sequence, so the cursor resumes where it was.
  expect "restart restored the change journal" 'msg="change journal restored"' -- tail -n "+$((before_restart + 1))" "$WORK/file.log"
  retry "watch reconnected after the restart" sh -c "tail -n +$((before_restart + 1)) '$WORK/file.log' | grep -q 'msg=watch '"
  expect "publish after the restart" 'created' -- "${C[@]}" -X PUBLISH -auth "$W" -expected-version 0 -body "# Again" "$U/watched/again.md"
  watch_lines 4
  refute "no resync across the file server restart" 'resync' -- cat "$WORK/watch.out"
  expect "watch delivers after the restart" $'\tpublish\t/watched/again\.md\t1\t' -- cat "$WORK/watch.out"
  stop_watch
  stop_server
  no_errors "file server" "$WORK/file.log"
}

# localhost_cert: the self-signed certificate every knowledge world serves.
localhost_cert() {
  [ -f "$WORK/cert.pem" ] && return 0
  openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost \
    -addext subjectAltName=DNS:localhost \
    -keyout "$WORK/key.pem" -out "$WORK/cert.pem" >/dev/null 2>&1 || setup_failed "generate the localhost certificate"
}

# The knowledge server on a directory: the soul's layout under a world, no
# bucket, no peers, and no GCS client (credentials point at a missing file).
smoke_file_world() {
  local U="mark://localhost:$FILE_WORLD_PORT" first_lines status
  echo "== knowledge server, file world"
  localhost_cert || return 1
  cat >"$WORK/file-world.yaml" <<EOF
version: 1
listen:
  address: ":$FILE_WORLD_PORT"
health:
  address: ":$FILE_WORLD_HEALTH_PORT"
tls:
  certFile: $WORK/cert.pem
  keyFile: $WORK/key.pem
worlds:
  - name: smoke
    authorities: [localhost]
    dir: $WORK/world
    auth:
      tokensFile: $WORK/tokens.toml
    limits:
      requestTimeout: 10s
    # policy() checks the govern gate; open is the default since #703
    policy:
      governance: restricted
EOF
  start_file_world() {
    start_server "$U" "$WORK/file-world.log" env GOOGLE_APPLICATION_CREDENTIALS="$WORK/no-such-credentials.json" \
      knowledge/bin/demarkus-knowledge -server-config "$WORK/file-world.yaml"
  }
  start_file_world || return 1
  expect "the directory was created and seeded" 'policy.md' -- ls "$WORK/world/.well-known/demarkus"
  expect "the policy seed is logged" 'seeded the initial write policy' -- cat "$WORK/file-world.log"
  refute "no GCS client was built" 'GCS' -- cat "$WORK/file-world.log"
  verbs "$U"
  pruning "$U"
  policy "$U"
  start_watch "$U"
  watch_stream "$U"
  stop_watch
  stop_server
  status=$?
  expect "SIGTERM exits cleanly" '^0$' -- echo "$status"
  first_lines=$(wc -l <"$WORK/file-world.log")
  start_file_world || return 1
  refute "restart does not reseed" 'seeded the initial write policy' -- tail -n "+$((first_lines + 1))" "$WORK/file-world.log"
  expect "restart restored the change journal" 'change journal restored' -- tail -n "+$((first_lines + 1))" "$WORK/file-world.log"
  expect "restart serves the curated policy" 'require_tags: domain' -- "${C[@]}" "$U$POLICY"
  expect "restart serves the same data" 'version=2' -- "${C[@]}" "$U/docs/a.md"
  expect "restart keeps a valid chain" 'chain-valid=true' -- "${C[@]}" -X VERSIONS "$U/docs/a.md"
  stop_server
  no_errors "file world" "$WORK/file-world.log"
}

smoke_knowledge() {
  local U="mark://localhost:$KNOWLEDGE_PORT" first_lines status
  echo "== knowledge server"
  docker info >/dev/null 2>&1 || { setup_failed "docker is not available"; return 1; }
  docker run -d --rm --name "$GCS_NAME" -p "$GCS_PORT:4443" "$GCS_IMAGE" \
    -scheme http -public-host "localhost:$GCS_PORT" >/dev/null || { setup_failed "start fake-gcs-server"; return 1; }
  retry "fake-gcs-server bucket" curl -fsS -X POST -H 'Content-Type: application/json' \
    -d '{"name":"smoke-world"}' "http://localhost:$GCS_PORT/storage/v1/b" || return 1
  localhost_cert || return 1
  # knowledge_config <file> <port> <health port> <peer port> <peer's port>:
  # one replica's config; the two share the bucket and hint each other.
  knowledge_config() {
    cat >"$1" <<EOF
version: 1
listen:
  address: ":$2"
health:
  address: ":$3"
peers:
  listen: "127.0.0.1:$4"
  addresses: ["127.0.0.1:$5"]
tls:
  certFile: $WORK/cert.pem
  keyFile: $WORK/key.pem
worlds:
  - name: smoke
    authorities: [localhost]
    bucket:
      url: gs://smoke-world
      worldID: $WORLD_ID
    auth:
      tokensFile: $WORK/tokens.toml
    limits:
      requestTimeout: 10s
    # policy() checks the govern gate; open is the default since #703
    policy:
      governance: restricted
EOF
  }
  knowledge_config "$WORK/knowledge.yaml" "$KNOWLEDGE_PORT" "$HEALTH_PORT" "$PEER_PORT" "$PEER_PORT_B"
  knowledge_config "$WORK/knowledge-b.yaml" "$KNOWLEDGE_PORT_B" "$HEALTH_PORT_B" "$PEER_PORT_B" "$PEER_PORT"
  start_knowledge() {
    start_server "$U" "$WORK/knowledge.log" env STORAGE_EMULATOR_HOST="localhost:$GCS_PORT" \
      knowledge/bin/demarkus-knowledge -server-config "$WORK/knowledge.yaml"
  }
  start_knowledge || return 1
  expect "genesis in the empty bucket is logged" 'created a new world' -- cat "$WORK/knowledge.log"
  expect "the policy seed is logged" 'seeded the initial write policy' -- cat "$WORK/knowledge.log"
  verbs "$U"
  pruning "$U"
  policy "$U"
  start_watch "$U"
  watch_stream "$U"
  stop_watch
  stop_server
  status=$?
  expect "SIGTERM exits cleanly" '^0$' -- echo "$status"
  first_lines=$(wc -l <"$WORK/knowledge.log")
  start_knowledge || return 1
  refute "restart does not reseed" 'seeded the initial write policy' -- tail -n "+$((first_lines + 1))" "$WORK/knowledge.log"
  expect "restart serves the curated policy" 'require_tags: domain' -- "${C[@]}" "$U$POLICY"
  expect "restart keeps a valid chain" 'chain-valid=true' -- "${C[@]}" -X VERSIONS "$U/docs/a.md"
  replica_pair "$U" "mark://localhost:$KNOWLEDGE_PORT_B"
  stop_server
  no_errors "knowledge server" "$WORK/knowledge.log"
}

: >"$WORK/tokens.toml"
chmod 600 "$WORK/tokens.toml"
W=$(mint writer '/**' publish)
P=$(mint pruner '/**' publish,prune)
G=$(mint governor '/.well-known/demarkus/**' govern)
R=$(mint reader '/private/**' read)
if [ -z "$W" ] || [ -z "$P" ] || [ -z "$G" ] || [ -z "$R" ]; then
  echo "FAIL  setup: mint tokens" >&2
  exit 1
fi

case "$MODE" in
file) smoke_file ;;
file-world) smoke_file_world ;;
knowledge) smoke_knowledge ;;
all)
  smoke_file
  smoke_file_world
  smoke_knowledge
  ;;
*)
  echo "usage: bash scripts/smoke.sh [file|file-world|knowledge|all]" >&2
  exit 2
  ;;
esac

echo
echo "passed=$pass failed=$fail"
[ "$fail" -eq 0 ]
