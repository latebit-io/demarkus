#!/bin/bash
# Fails when a touched comment block exceeds 10 words.
set -euo pipefail

export LC_ALL=C
unset GIT_DIFF_OPTS
max=10
cd "$(git rev-parse --show-toplevel)"

# Base: the newer merge-base of main and origin/main.
base=""
for ref in main origin/main; do
  if b=$(git merge-base "$ref" HEAD 2>/dev/null); then
    if [ -z "$base" ] || git merge-base --is-ancestor "$base" "$b"; then base=$b; fi
  fi
done
if [ -z "$base" ]; then
  echo "check-comment-length: cannot resolve merge-base with main" >&2
  exit 1
fi

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

# kind prints a file's comment syntax: slash, hash or nothing.
kind() {
  case "$1" in
    *.go | *.ts | *.tsx | *.js | *.mjs | *.cjs | go.mod | */go.mod | go.work | */go.work)
      echo slash ;;
    *.sh | *.bash | *.yml | *.yaml | *.toml | *.gitignore | *.helmignore | \
      *.dockerignore | Dockerfile* | */Dockerfile* | Makefile | */Makefile | *.mk | \
      *.tpl | *.tmpl | */templates/*.txt | layer-map.txt | layer-ratchet.txt)
      echo hash ;;
    *)
      if [[ ${1##*/} != *.* ]] && [ -f "$1" ] &&
        head -c 256 "./$1" | head -n1 | grep -qE '^#!.*(/|env )(ba|z)?sh'; then
        echo hash
      fi ;;
  esac
  return 0
}

# generated succeeds when the file header says Code generated.
generated() {
  awk '
    /^(\/\/|#) Code generated .* DO NOT EDIT/ { found = 1; exit }
    !/^[ \t]*(\/\/|#|$)/ { exit }
    END { exit !found }
  ' "./$1"
}

# Touched lines as file<TAB>line; file<TAB>line<TAB>gap is a deletion after line.
if ! hits=$(git -c core.quotePath=false diff -U0 -M --inter-hunk-context=0 \
  --text --no-color --no-ext-diff --no-textconv --no-relative \
  --src-prefix=a/ --dst-prefix=b/ "$base" | awk '
  function mark(n) { printf "%s\t%d\n", file, (n < 1 ? 1 : n) }
  # done marks hunk neighbours where an edge deletes a comment.
  function done() {
    if (dels && first) mark(lo)
    if (dels && last) mark(hi)
    if (dels && len == 0) printf "%s\t%d\tgap\n", file, s
    dels = 0; first = 0; last = 0; len = -1
  }
  BEGIN { len = -1 }
  /^diff --git / { done(); hdr = 1; file = ""; next }
  hdr && /^\+\+\+ \/dev\/null$/ { file = ""; next }
  hdr && /^\+\+\+ b\// {
    file = substr($0, 7); sub(/\t$/, "", file)
    cre = file ~ /\.(go|ts|tsx|js|mjs|cjs|mod|work)$/ ? "^-[ \t]*(//|/[*]|[*]([ \t/]|$))" : "^-[ \t]*(#|[{][{]-?[ \t]*/[*])"
    next
  }
  hdr && /^\+\+\+ / { print "check-comment-length: unsupported path: " $0 > "/dev/stderr"; exit 2 }
  /^@@/ {
    done(); hdr = 0
    if (file != "" && match($0, /\+[0-9]+(,[0-9]+)?/)) {
      split(substr($0, RSTART + 1, RLENGTH - 1), a, ",")
      s = a[1] + 0; len = (a[2] == "" ? 1 : a[2] + 0)
      lo = (len == 0 ? s : s - 1); hi = (len == 0 ? s + 1 : s + len)
      for (i = 0; i < len; i++) mark(s + i)
    }
    next
  }
  hdr { next }
  len >= 0 && /^-/ { c = ($0 ~ cre); if (!dels) first = c; last = c; dels++ }
  END { done() }
'); then
  echo "check-comment-length: cannot read the diff against main" >&2
  exit 1
fi

# Untracked files: every line is touched.
if ! git ls-files -z --others --exclude-standard > "$tmp"; then
  echo "check-comment-length: cannot list untracked files" >&2
  exit 1
fi
while IFS= read -r -d '' f; do
  case "$f" in
    *$'\t'* | *$'\n'*)
      echo "check-comment-length: unsupported path: $f" >&2
      exit 1 ;;
  esac
  if [ -f "$f" ] && [ -n "$(kind "$f")" ]; then
    hits+=$'\n'$(F="$f" awk '{ printf "%s\t%d\n", ENVIRON["F"], NR }' "./$f")
  fi
done < "$tmp"

slash=()
hash=()
while IFS= read -r f; do
  if [ ! -f "$f" ] || [ -L "$f" ]; then continue; fi
  if generated "$f"; then continue; fi
  case "$(kind "$f")" in
    slash) slash+=("./$f") ;;
    hash) hash+=("./$f") ;;
  esac
done < <(printf '%s\n' "$hits" | cut -f1 | sort -u)

# Shared by both parsers: hit list first, then the files.
common='
NR == FNR { if ($3 == "gap") gap[$1, $2] = 1; else hit[$1, $2] = 1; next }
function flush() {
  if (words > max && marked) printf "%s:%d: comment has %d words, limit %d\n", fname, start, words, max
  words = 0; start = 0; skip = 0; marked = 0
}
function count(s,    n, i, p) {
  n = split(s, p, " ")
  for (i = 1; i <= n; i++) if (p[i] !~ /^\/?[*]+\/?$/) words++
}
# eof fails a file left inside a string or comment.
function eof() {
  if (fname != "" && unterm) printf "%s: cannot parse: unterminated string or comment\n", fname
  unterm = 0
}
function begin() { eof(); flush(); fname = FILENAME; sub(/^\.\//, "", fname) }
# add counts one comment line; alone lines are own blocks.
function add() {
  if (!has) { flush(); return }
  if (dir && text ~ /^[ \t]*$/) { if (!full) flush(); return }
  alone = !full || dir
  if (alone && !cont) flush()
  if (hit[fname, FNR] || (start && gap[fname, FNR - 1])) marked = 1
  if (test && start == 0 && text ~ /^[ \t]*(Unordered output|Output):/) skip = 1
  if (start == 0) start = FNR
  if (!skip) count(text)
  if (alone && !open) flush()
}
END { eof(); flush() }
'

slash_out=$(printf '%s\n' "$hits" | awk -F'\t' -v max="$max" "$common"'
# scan sets text, has, full, dir, cont, open per line.
function scan(line,    i, c, two, n, rest, p, pc, w, gap) {
  n = length(line); text = ""; code = 0; dir = 0; pc = ""; w = ""; gap = 0
  cont = (state == "block"); has = cont
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1); two = substr(line, i, 2)
    if (state == "block") {
      if (two == "*/") { state = "code"; i++; text = text " " } else text = text c
      continue
    }
    if (state == "raw") { code = 1; if (js && c == "\\") i++; else if (c == "`") state = "code"; continue }
    if (state == "str") { if (c == "\\") i++; else if (c == "\"") state = "code"; continue }
    if (state == "rune") { if (c == "\\") i++; else if (c == "\047") state = "code"; continue }
    if (state == "re") { if (c == "\\") i++; else if (c == "[") state = "class"; else if (c == "/") state = "code"; continue }
    if (state == "class") { if (c == "\\") i++; else if (c == "]") state = "re"; continue }
    if (two == "//") {
      has = 1; rest = substr(line, i + 2)
      if (rest ~ /^(go:|nolint|line |export |lint:)/) {
        dir = 1; p = index(rest, " //")
        rest = p ? substr(rest, p + 3) : ""
      }
      text = text " " rest
      break
    }
    if (two == "/*") { has = 1; state = "block"; i++; continue }
    if (c == " " || c == "\t") { gap = 1; continue }
    code = 1
    if (c == "\\") { i++; continue }
    if (js && c == "/" && (pc == "" || index("(,=:[!&|?{};+-*%<>~^", pc) ||
      w ~ /^(return|typeof|instanceof|in|of|new|delete|void|throw|case|do|else|yield|await)$/)) {
      state = "re"; pc = "/"; w = ""; gap = 0; continue
    }
    if (c == "`") state = "raw"
    else if (c == "\"") state = "str"
    else if (c == "\047") state = "rune"
    if (c ~ /[A-Za-z0-9_$]/) w = (pc ~ /[A-Za-z0-9_$]/ && !gap) ? w c : c
    else w = ""
    pc = c; gap = 0
  }
  if (state != "block" && state != "raw") state = "code"
  open = (state == "block")
  unterm = (state == "block" || state == "raw")
  full = !code
}
FNR == 1 {
  begin(); state = "code"
  test = (fname ~ /_test\.go$/); js = (fname ~ /\.(ts|tsx|js|mjs|cjs)$/)
}
{ sub(/\r$/, ""); scan($0); add() }
' - ${slash[@]+"${slash[@]}"})

hash_out=$(printf '%s\n' "$hits" | awk -F'\t' -v max="$max" "$common"'
# tscan reads a Go template comment, {{/* */}}.
function tscan(line,    p, rest) {
  if (tblock) {
    has = 1; cont = 1; p = index(line, "*/")
    if (!p) { text = line; full = 1; open = 1; return }
    text = substr(line, 1, p - 1); tblock = 0
    full = (substr(line, p + 2) ~ /^[ \t]*-?[}][}][ \t]*$/)
    return
  }
  if (!match(line, /[{][{]-?[ \t]*\/[*]/)) return
  has = 1; full = (substr(line, 1, RSTART - 1) ~ /^[ \t]*$/)
  rest = substr(line, RSTART + RLENGTH); p = index(rest, "*/")
  if (!p) { text = rest; tblock = 1; open = 1; return }
  text = substr(rest, 1, p - 1)
  if (substr(rest, p + 2) !~ /^[ \t]*-?[}][}][ \t]*$/) full = 0
}
# hscan reads a # comment outside quotes.
function hscan(line,    i, c, n, q, p, pv) {
  n = length(line); q = ""; pv = ""
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1)
    if (q != "") { if (c == "\\" && q == "\"") i++; else if (c == q) q = ""; continue }
    if ((c == "\"" || c == "\047") && (!yaml || pv == "" || index(":-[{,?", pv))) { q = c; continue }
    if (c == "\\" && !yaml) { i++; continue }
    if (c != " " && c != "\t" && c != "#") pv = c
    if (c == "#" && (i == 1 || substr(line, i - 1, 1) ~ /[ \t;]/)) {
      has = 1; full = (substr(line, 1, i - 1) ~ /^[ \t]*$/)
      text = substr(line, i); sub(/^#+/, "", text)
      if (text ~ /^[ \t]*(shellcheck |yaml-language-server:|syntax=|escape=|check=)/) {
        dir = 1; p = index(text, " #")
        text = p ? substr(text, p + 2) : ""
      }
      return
    }
  }
}
FNR == 1 {
  begin(); tblock = 0
  yaml = (fname ~ /\.ya?ml$/)
  tpl = (fname ~ /\.(tpl|tmpl)$/ || fname ~ /(^|\/)templates\/[^\/]*\.txt$/)
  tmpl = tpl || yaml
}
FNR == 1 && /^#!/ { next }
{
  sub(/\r$/, "")
  has = 0; full = 0; text = ""; dir = 0; cont = 0; open = 0
  if (tmpl) tscan($0)
  if (!has && !tpl) hscan($0)
  add()
  unterm = tblock
}
' - ${hash[@]+"${hash[@]}"})

if [ -n "$slash_out$hash_out" ]; then
  for o in "$slash_out" "$hash_out"; do
    if [ -n "$o" ]; then echo "$o"; fi
  done
  echo "check-comment-length: touched comments over $max words (AGENTS.md)" >&2
  exit 1
fi
