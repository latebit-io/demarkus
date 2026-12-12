#!/bin/bash
# Fails on touched comments over one line or 10 words.
set -euo pipefail

export LC_ALL=C
unset GIT_DIFF_OPTS GIT_ICASE_PATHSPECS GIT_GLOB_PATHSPECS GIT_NOGLOB_PATHSPECS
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

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# kind prints a file's comment syntax: slash, hash or nothing.
kind() {
  case "$1" in
    *.go | *.ts | *.tsx | *.js | *.mjs | *.cjs | go.mod | */go.mod | go.work | */go.work)
      echo slash ;;
    *.sh | *.bash | *.yml | *.yaml | *.toml | *.gitignore | *.helmignore | \
      *.dockerignore | Dockerfile* | */Dockerfile* | Makefile | */Makefile | *.mk | \
      *.tpl | *.tmpl | templates/*.txt | */templates/*.txt | layer-map.txt | layer-ratchet.txt)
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
  awk -v k="$2" '
    blk { p = index($0, "*/"); if (p) { blk = 0; if (substr($0, p + 2) !~ /^[ \t]*$/) exit }; next }
    /^(\/\/|#) Code generated .* DO NOT EDIT/ { found = 1; exit }
    k == "slash" && /^[ \t]*\/[*]/ {
      r = substr($0, index($0, "/*") + 2); p = index(r, "*/")
      if (!p) blk = 1; else if (substr(r, p + 2) !~ /^[ \t]*$/) exit
      next
    }
    !/^[ \t]*(\/\/|#|$)/ { exit }
    END { exit !found }
  ' "./$1"
}

# checked succeeds for a regular, hand-written file with comment syntax.
checked() {
  local k
  [ -f "$1" ] && [ ! -L "$1" ] || return 1
  k=$(kind "$1")
  [ -n "$k" ] && ! generated "$1" "$k"
}

# unsupported exits on a checked path with tab or newline.
unsupported() {
  case "$1" in
    *$'\t'* | *$'\n'*)
      if checked "$1"; then
        echo "check-comment-length: unsupported path: $1" >&2
        exit 1
      fi ;;
  esac
}

if ! git -c core.quotePath=false diff --name-status -z -M --no-relative \
  "$base" > "$tmp/changed"; then
  echo "check-comment-length: cannot read the diff against main" >&2
  exit 1
fi
# ok lists checked files, one per line.
: > "$tmp/ok"
while IFS= read -r -d '' st; do
  case "$st" in R* | C*) IFS= read -r -d '' f ;; esac
  IFS= read -r -d '' f
  unsupported "$f"
  if checked "$f"; then printf '%s\n' "$f" >> "$tmp/ok"; fi
done < "$tmp/changed"

# Touched lines as file<TAB>line; a third field marks deletions.
if [ ! -s "$tmp/ok" ]; then
  hits=""
elif ! hits=$(git -c core.quotePath=false diff -U0 -M --inter-hunk-context=0 \
  --text --no-color --no-ext-diff --no-textconv --no-relative \
  --src-prefix=a/ --dst-prefix=b/ "$base" | awk -v okf="$tmp/ok" '
  function mark(n) { printf "%s\t%d\n", file, (n < 1 ? 1 : n) }
  function edge(n, k, x) { if (n >= 1) printf "%s\t%d\t%s\t%d\n", file, n, k, x }
  # done records neighbours of comment deletions at hunk edges.
  function done() {
    if (dels && first) edge(lo, "lo", fi)
    if (dels && last) edge(hi, "hi", ind)
    if (nd && len == 0) printf "%s\t%d\tgap\n", file, s
    dels = 0; nd = 0; first = 0; last = 0; len = -1; dsi = -1
  }
  # unq decodes a C-quoted git path.
  function unq(s,    o, i, c, n, e, k) {
    o = ""; n = length(s)
    for (i = 1; i <= n; i++) {
      c = substr(s, i, 1)
      if (c != "\\") { o = o c; continue }
      c = substr(s, ++i, 1)
      if (c ~ /[0-7]/) {
        e = 0; for (k = 0; k < 3; k++) e = e * 8 + substr(s, i + k, 1)
        o = o sprintf("%c", e); i += 2; continue
      }
      o = o (c == "t" ? "\t" : c == "n" ? "\n" : c == "r" ? "\r" : c == "a" ? "\007" : \
        c == "b" ? "\b" : c == "f" ? "\f" : c == "v" ? "\v" : c)
    }
    return o
  }
  # setf sets the file; unchecked files are skipped.
  function setf(f) {
    file = (f in ok) ? f : ""
    if (file ~ /\.(go|ts|tsx|js|mjs|cjs|mod|work)$/) {
      cre = "^-[ \t]*(//|/[*]|[*]([ \t/]|$))"; dre = "^-[ \t]*//(go:|nolint|line |export |lint:)"
      rre = "^-[ \t]*//.* //[ \t]*[^ \t]"
    } else {
      cre = "^-[ \t]*(#|[{][{]-?[ \t]*/[*]|[*]/[ \t]*-?[}][}])"
      dre = "^-[ \t]*(#!|#+[ \t]*(shellcheck |yaml-language-server:|syntax=|escape=|check=))"
      rre = "^-[ \t]*#[^!].* #[ \t]*[^ \t]"
      if (file !~ /(^|\/)templates\/.*\.tpl$/ &&
        (file ~ /\.(tpl|tmpl)$/ || file ~ /(^|\/)templates\/.*\.txt$/))
        cre = "^-[ \t]*([{][{]-?[ \t]*/[*]|[*]/[ \t]*-?[}][}])"
    }
    yml = file ~ /\.ya?ml$/ || file ~ /(^|\/)templates\/.*\.tpl$/
  }
  BEGIN { len = -1; while ((getline l < okf) > 0) ok[l] = 1 }
  /^diff --git / { done(); hdr = 1; file = ""; next }
  !hdr && file == "" { next }
  hdr && /^\+\+\+ \/dev\/null$/ { file = ""; next }
  hdr && /^\+\+\+ b\// { f = substr($0, 7); sub(/\t$/, "", f); setf(f); next }
  hdr && /^\+\+\+ "b\// {
    f = substr($0, 5); sub(/\t$/, "", f)
    setf(substr(unq(substr(f, 2, length(f) - 2)), 3)); next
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
  len >= 0 && /^-/ {
    t = substr($0, 2); ind = match(t, /[^ ]/) - 1
    if (yml && dsi >= 0 && (ind < 0 || ind > dsi)) c = 0
    else {
      dsi = -1; c = ($0 ~ cre && $0 !~ dre)
      if (yml && !c && t ~ /[:-]([ \t]+[!&][^ \t]*)*[ \t]+[|>][-+0-9]*[ \t]*(#.*)?$/) {
        match(t, /^[ ]*(-[ ]+)*/); dsi = substr(t, RLENGTH + 1) ~ /^[|>!&]/ ? ind : RLENGTH
      }
    }
    if ($0 !~ dre || $0 ~ rre) nd++
    if (!dels) { first = c; fi = ind }
    last = c; dels++
  }
  END { done() }
'); then
  echo "check-comment-length: cannot read the diff against main" >&2
  exit 1
fi

# Untracked files: every line is touched.
if ! git ls-files -z --others --exclude-standard > "$tmp/new"; then
  echo "check-comment-length: cannot list untracked files" >&2
  exit 1
fi
while IFS= read -r -d '' f; do
  if ! checked "$f"; then continue; fi
  unsupported "$f"
  hits+=$'\n'$(F="$f" awk '{ printf "%s\t%d\n", ENVIRON["F"], NR }' "./$f")
done < "$tmp/new"

slash=()
hash=()
while IFS= read -r f; do
  case "$(kind "$f")" in
    slash) slash+=("./$f") ;;
    hash) hash+=("./$f") ;;
  esac
done < <(printf '%s\n' "$hits" | cut -f1 | sort -u)

# Shared by both parsers: hit list first, then the files.
common='
NR == FNR {
  if ($3 == "gap") gap[$1, $2] = 1
  else if ($3 == "lo") { elo[$1, $2] = 1; lind[$1, $2] = $4 }
  else if ($3 == "hi") { ehi[$1, $2] = 1; hind[$1, $2] = $4 }
  else hit[$1, $2] = 1
  next
}
function flush() {
  if (marked && words > max) printf "%s:%d: comment has %d words, limit %d\n", fname, start, words, max
  else if (marked && lines > 1) printf "%s:%d: comment has %d lines, limit 1\n", fname, start, lines
  words = 0; lines = 0; start = 0; skip = 0; marked = 0; pend = 0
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
  if (dir && !cont && text ~ /^[ \t]*$/) {
    if (!full) flush()
    else if (start && (hit[fname, FNR] || gap[fname, FNR - 1])) pend = 1
    return
  }
  alone = !full || dir
  own = alone || blk || cont
  if (own && !cont) flush()
  if (hit[fname, FNR] || (start && gap[fname, FNR - 1]) || pend) marked = 1
  if (elo[fname, FNR] && !alone && !(yaml && ad >= 0 && lind[fname, FNR] >= ad)) marked = 1
  if (ehi[fname, FNR] && !alone && !(yaml && wd >= 0 && hind[fname, FNR] >= wd)) marked = 1
  if (test && start == 0 && text ~ /^[ \t]*(Unordered output|Output):/) skip = 1
  if (start == 0) start = FNR
  if (!skip) { count(text); lines++ }
  if (own && !open) flush()
}
END { eof(); flush() }
'

printf '%s\n' "$hits" > "$tmp/hits"

# scan runs awk program $1 over hits and files, batched.
scan() {
  local prog=$1
  shift
  if [ "$#" -eq 0 ]; then return 0; fi
  printf '%s\0' "$@" | xargs -0 awk -F'\t' -v max="$max" "$prog" "$tmp/hits"
}

slash_prog=$common'
# scan sets text, has, full, dir, cont, open per line.
function scan(line,    i, c, two, n, rest, p, pc, w, lw, wdot, gap, ctl) {
  n = length(line); text = ""; code = 0; dir = 0; blk = 0; pc = ""; w = ""; lw = ""; wdot = 0; gap = 0; ctl = 0
  cont = (state == "block"); has = cont
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1); two = substr(line, i, 2)
    if (state == "block") {
      if (two == "*/") { state = "code"; i++; text = text " " } else text = text c
      continue
    }
    if (state == "raw") {
      code = 1
      if (js && c == "\\") i++
      else if (c == "`") state = "code"
      else if (js && two == "${") {
        tsp++; tdep[tsp] = 0; state = "code"; i++; pc = "{"; w = ""; gap = 0; ctl = 0
      }
      continue
    }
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
    if (two == "/*") { has = 1; blk = 1; state = "block"; i++; continue }
    if (c == " " || c == "\t") { gap = 1; continue }
    code = 1
    if (c == "\\") { i++; continue }
    if (js && c == "/" && (pc == "" || ctl || index("(,=:[!&|?{};+-*%<>~^", pc) ||
      (!wdot && w ~ /^(return|typeof|instanceof|in|of|new|delete|void|throw|case|do|else|yield|await)$/))) {
      state = "re"; pc = "/"; w = ""; gap = 0; ctl = 0; continue
    }
    if (js && tsp && c == "}" && tdep[tsp] == 0) {
      tsp--; state = "raw"; pc = "`"; w = ""; gap = 0; ctl = 0; continue
    }
    if (js && tsp && c == "{") tdep[tsp]++
    if (js && tsp && c == "}") tdep[tsp]--
    if (js && c == "(") {
      pd++; pctl[pd] = !wdot && (w ~ /^(if|while|for|with)$/ || (w == "await" && lw == "for"))
    }
    if (js && c == ")") { ctl = (pd > 0 && pctl[pd]); if (pd > 0) pd-- } else ctl = 0
    if (c == "`") state = "raw"
    else if (c == "\"") state = "str"
    else if (c == "\047") state = "rune"
    if (c !~ /[A-Za-z0-9_$]/) { lw = ""; w = "" }
    else if (pc ~ /[A-Za-z0-9_$]/ && !gap) w = w c
    else { lw = w; w = c; wdot = (pc == ".") }
    pc = c; gap = 0
  }
  if (state != "block" && state != "raw") state = "code"
  open = (state == "block")
  unterm = (state == "block" || state == "raw" || tsp > 0)
  full = !code
}
FNR == 1 {
  begin(); state = "code"; tsp = 0; pd = 0
  test = (fname ~ /_test\.go$/); js = (fname ~ /\.(ts|tsx|js|mjs|cjs)$/)
}
{ sub(/\r$/, ""); scan($0); add() }
'

hash_prog=$common'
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
  has = 1; blk = 1; full = (substr(line, 1, RSTART - 1) ~ /^[ \t]*$/)
  rest = substr(line, RSTART + RLENGTH); p = index(rest, "*/")
  if (!p) { text = rest; tblock = 1; open = 1; return }
  text = substr(rest, 1, p - 1)
  if (substr(rest, p + 2) !~ /^[ \t]*-?[}][}][ \t]*$/) full = 0
}
# action skips a Helm action from i; returns its end.
function action(line, i,    c, n, p, q) {
  n = length(line)
  if (!act) {
    p = i + 2
    if (substr(line, p, 4) ~ /^-?[ \t]*(\/|$)/) {
      if (substr(line, p, 1) == "-") p++
      while (substr(line, p, 1) ~ /[ \t]/) p++
      if (substr(line, p, 2) == "/*") {
        q = index(substr(line, p + 2), "*/")
        if (!q) return n
        p += q + 3; q = index(substr(line, p), "}}")
        return q ? p + q : n
      }
    }
    act = 1; i += 2
  }
  for (; i <= n; i++) {
    c = substr(line, i, 1)
    if (aq != "") { if (c == "\\" && aq != "`") i++; else if (c == aq) aq = ""; continue }
    if (c == "\"" || c == "`" || c == "\047") { aq = c; continue }
    if (substr(line, i, 2) == "}}") { act = 0; return i + 1 }
  }
  return n
}
# acts tracks Helm actions from i where hscan skips.
function acts(line, i,    n) {
  n = length(line)
  if (aq != "`") aq = ""
  for (; i <= n; i++) if (act || substr(line, i, 2) == "{{") i = action(line, i)
}
# hscan finds an unquoted # comment; sh forces shell quoting.
function hscan(line, sh,    i, c, n, q, p, pv, y) {
  n = length(line); q = ""; pv = ""; y = yaml && !sh
  if (aq != "`") aq = ""
  for (i = 1; i <= n; i++) {
    c = substr(line, i, 1)
    if (tmpl && (act || substr(line, i, 2) == "{{")) { i = action(line, i); pv = "}"; continue }
    if (q != "") {
      if (c == "\\" && q != "\047") i++
      else if (c == (q == "$" ? "\047" : q)) q = ""
      continue
    }
    if (!y && c == "$" && substr(line, i + 1, 1) == "\047") { q = "$"; i++; continue }
    if ((c == "\"" || c == "\047") && (!y || pv == "" || index(":-[{,?", pv))) { q = c; continue }
    if (c == "\\" && !y) { i++; continue }
    if (c != " " && c != "\t" && c != "#") pv = c
    if (c == "#" && (i == 1 || substr(line, i - 1, 1) ~ /[ \t;]/)) {
      full = (substr(line, 1, i - 1) ~ /^[ \t]*$/)
      if (full && substr(line, i + 1, 1) == "!") return
      has = 1; hpos = i
      text = substr(line, i); sub(/^#+/, "", text)
      if (text ~ /^[ \t]*(shellcheck |yaml-language-server:|syntax=|escape=|check=)/) {
        dir = 1; p = index(text, " #")
        text = p ? substr(text, p + 2) : ""
      }
      return
    }
  }
}
# inscalar succeeds inside the open YAML block scalar.
function inscalar(line,    n) {
  if (sind < 0) return 0
  if (line ~ /^[ \t]*$/ || (tmpl && line ~ /^[ \t]*[{][{].*[}][}][ \t]*$/)) return 1
  n = match(line, /[^ ]/) - 1
  if (cind < 0 && n > sind) cind = n
  if (cind >= 0 && n >= cind) return 1
  sind = -1; cind = -1; shell = 0; flush()
  return 0
}
# ykey returns the key of a "key:" line, unquoted.
function ykey(s) {
  sub(/^[ ]*(-[ ]+)*/, "", s); sub(/:[ \t]*$/, "", s)
  if (s ~ /^".*"$/ || s ~ /^\047.*\047$/) s = substr(s, 2, length(s) - 2)
  return s
}
# opens starts a YAML block scalar at | or >.
function opens(line,    c, k) {
  c = hpos ? substr(line, 1, hpos - 1) : line
  if (c ~ /:[ \t]*$/) {
    lkey = ykey(c)
    return
  }
  if (c !~ /[ \t][|>][-+0-9]*[ \t]*$/) return
  sub(/[ \t]+[|>][-+0-9]*[ \t]*$/, "", c)
  while (sub(/[ \t]+[!&][^ \t]*$/, "", c)) {}
  if (c ~ /^[ ]*(-[ ]+)*-$/) { sind = length(c) - 1; k = lkey }
  else if (c ~ /:$/) {
    match(c, /^[ ]*(-[ ]+)*/); sind = RLENGTH
    k = ykey(c)
  } else return
  cind = -1; shell = (k ~ /^(run|args|command|entrypoint)$/)
}
FNR == 1 {
  begin(); tblock = 0; sind = -1; cind = -1; shell = 0; lkey = ""; act = 0; aq = ""
  helm = (fname ~ /(^|\/)templates\/.*\.tpl$/)
  yaml = helm || fname ~ /\.ya?ml$/
  tpl = !helm && (fname ~ /\.(tpl|tmpl)$/ || fname ~ /(^|\/)templates\/.*\.txt$/)
  tmpl = tpl || (yaml && fname ~ /(^|\/)templates\//)
}
FNR == 1 && /^#!/ { next }
{
  sub(/\r$/, "")
  has = 0; full = 0; text = ""; dir = 0; blk = 0; cont = 0; open = 0; hpos = 0
  wd = (sind < 0 || shell) ? -1 : (cind >= 0 ? cind : sind + 1)
  data = yaml && inscalar($0)
  wasblk = tblock
  if (tmpl) tscan($0)
  t = has
  if (!has && !tpl && (!data || shell)) hscan($0, data)
  else if (tmpl && !(wasblk && tblock)) acts($0, wasblk ? index($0, "*/") + 2 : 1)
  if (yaml && !data && !t) opens($0)
  ad = (sind < 0 || shell) ? -1 : (cind >= 0 ? cind : sind + 1)
  add()
  unterm = tblock
}
'

if ! slash_out=$(scan "$slash_prog" ${slash[@]+"${slash[@]}"}) ||
  ! hash_out=$(scan "$hash_prog" ${hash[@]+"${hash[@]}"}); then
  echo "check-comment-length: cannot scan the touched files" >&2
  exit 1
fi

if [ -n "$slash_out$hash_out" ]; then
  for o in "$slash_out" "$hash_out"; do
    if [ -n "$o" ]; then echo "$o"; fi
  done
  echo "check-comment-length: touched comments over one line or $max words (AGENTS.md)" >&2
  exit 1
fi
