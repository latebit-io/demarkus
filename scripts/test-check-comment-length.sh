#!/bin/bash
# Runs check-comment-length.sh against cases in a scratch repository.
set -euo pipefail

# Hook-exported git variables would point git at the real repository.
# shellcheck disable=SC2046
unset $(git rev-parse --local-env-vars)
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
unset GIT_DIFF_OPTS

check="$(cd "$(dirname "$0")" && pwd)/check-comment-length.sh"
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
cd "$repo"

git init -q -b main
git config user.email test@example.invalid
git config user.name test
git config commit.gpgsign false
git config core.hooksPath /dev/null

long="one two three four five six seven eight nine ten eleven"
ten="one two three four five six seven eight nine ten"
six="one two three four five six"
# utf8 names an installed UTF-8 locale, or nothing.
utf8=$(locale -a 2> /dev/null | grep -i -m1 -E '^(c|en_us)\.utf-?8$' || true)

printf 'package a\n\n// %s\nfunc A() {}\n' "$long" > a.go
printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\n// thirteen\nfunc B() {}\n' "$six" > b.go
printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\n// a b c d e f\nfunc C() {}\n' "$six" > c.go
{
  printf 'package a\n\n// %s\nfunc R() {}\n' "$long"
  for i in $(seq 30); do printf 'var v%d = %d\n' "$i" "$i"; done
} > big.go
printf 'package a\n\ntype T struct {\n\t// B is short.\n\tB int\n\t// %s\n\tA int\n}\n' "$long" > t.go
printf 'package a\n\nfunc S(p *int) {\n\t// %s\n\t*p = 1\n\t*p = 2\n}\n' "$long" > s.go
printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\n/* a */\nfunc D() {}\n' "$six" > d.go
printf '{{/* %s */}}\n{{/* seven eight nine ten eleven twelve */}}\n{{/* a */}}\nk: v\n' "$six" > h.yaml
printf '{{/*\n%s\nsix seven\n*/}}\n' "$long" > _b.tpl
printf '#!/bin/bash\necho a\n' > a.sh
git add .
git commit -qm base
basecommit=$(git rev-parse HEAD)
git checkout -qb feature

failed=0
# reset_repo restores the feature branch to the base commit.
reset_repo() {
  git checkout -qf feature
  git branch -f main "$basecommit"
  git reset -q --hard main
  git clean -fdq
  git update-ref -d refs/remotes/origin/main 2> /dev/null || true
  for k in diff.mnemonicPrefix diff.noprefix diff.external color.ui \
    diff.renames diff.interHunkContext; do
    git config --unset "$k" || true
  done
  unset GIT_DIFF_OPTS LC_ALL
}

# expect runs setup, then compares exit status and flagged locations.
expect() {
  local want=$1 locs=$2 name=$3 got=0 out found
  shift 3
  reset_repo
  "$@"
  out=$(bash "$check" 2>&1) || got=$?
  found=$(printf '%s\n' "$out" | sed -n 's/^\(.*:[0-9]*\): comment has .*/\1/p' | tr '\n' ' ')
  found=${found% }
  if [ "$got" -ne "$want" ] || [ "$found" != "$locs" ]; then
    echo "FAIL: $name: want exit $want at '$locs', got $got at '$found'" >&2
    printf '%s\n' "$out" | sed 's/^/  /' >&2
    failed=1
  fi
}

# expect_error runs setup, then wants exit 1 with message.
expect_error() {
  local msg=$1 name=$2 got=0 out
  shift 2
  reset_repo
  "$@"
  out=$(bash "$check" 2>&1) || got=$?
  if [ "$got" -ne 1 ] || [[ $out != *"$msg"* ]]; then
    echo "FAIL: $name: want exit 1 with '$msg', got $got" >&2
    printf '%s\n' "$out" | sed 's/^/  /' >&2
    failed=1
  fi
}

untouched() { printf 'func C() {}\n' >> a.go; }
go_long() { printf '\n// %s\nfunc C() {}\n' "$long" >> a.go; }
go_ten() { printf '\n// %s\nfunc C() {}\n' "$ten" >> a.go; }
trailing() { printf '\nvar x = 1 // %s\n' "$long" >> a.go; }
trailing_apart() { printf '\n// %s\nvar x = 1 // %s\n' "$six" "$six" >> a.go; }
in_string() { printf '\nvar s = "// %s"\n' "$long" >> a.go; }
in_raw() { printf '\nvar r = `\n// %s\n`\n' "$long" >> a.go; }
raw_plus_lines() { printf '\nvar r = `\n++ /dev/null\n`\n\n// %s\nfunc C() {}\n' "$long" >> a.go; }
quote_rune() { printf "\nvar q = '\"' // %s\n" "$long" >> a.go; }
tick_rune() { printf "\nvar q = '\`' // %s\n" "$long" >> a.go; }
directive() { printf '\n//go:generate %s\nfunc C() {}\n' "$long" >> a.go; }
nolint_reason() { printf '\nvar _ = f() //nolint:errcheck // %s\n' "$long" >> a.go; }
directive_beside() { printf 'package a\n\n// %s\n//go:noinline\nfunc A() {}\n' "$long" > a.go; }
block() { printf '\n/* %s */\nfunc C() {}\n' "$long" >> a.go; }
block_after_code() { printf '\nvar x = 1 /* %s\nseven eight nine ten eleven twelve */\n' "$six" >> a.go; }
tick_in_block() { printf '\n/* stray ` tick */\n\n// %s\nfunc C() {}\n' "$long" >> a.go; }
quote_in_block() { printf '\nvar x = 1 /* it'\''s */ // %s\n' "$ten" >> a.go; }
multibyte() { if [ -n "$utf8" ]; then export LC_ALL=$utf8; fi; printf 'package a\n\nvar π = 3\n' > m.go; }
example_output() { printf 'package a\n\nfunc ExampleA() {\n\t// Output:\n\t// %s\n}\n' "$long" > a_test.go; }
output_mid_block() { printf 'package a\n\n// %s\n// Output: seven eight nine ten eleven\nfunc TestX() {}\n' "$six" > a_test.go; }
output_non_test() { printf '\n// Output: %s\nfunc C() {}\n' "$long" >> a.go; }
touch_block() { printf 'package a\n\n// %s changed\nfunc A() {}\n' "$long" > a.go; }
touch_beside() { printf 'package a\n\n// %s\nfunc A2() {}\n' "$long" > a.go; }
delete_beside() { printf 'package a\n\n// %s\n' "$long" > a.go; }
delete_last_in_block() { printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\nfunc B() {}\n' "$six" > b.go; }
delete_and_edit() { printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\nfunc B2() {}\n' "$six" > b.go; }
delete_first_in_block() { printf 'package a\n\n// seven eight nine ten eleven twelve\n// a b c d e f\nfunc C() {}\n' > c.go; }
deleted_file() { git rm -q a.go; }
committed() { go_long; git commit -qam long; }
renamed() { git mv big.go r.go; printf '\n// %s\nfunc C() {}\n' "$long" >> r.go; }
renamed_no_detect() { git config diff.renames false; renamed; }
untracked() { printf 'package a\n\n// %s\nfunc E() {}\n' "$long" > e.go; }
assignment_name() { printf 'package a\n\n// %s\n' "$long" > k=v.go; }
symlink() { ln -s a.go l.go; }
spaced() { printf 'package a\n\n// %s\n' "$long" > 's p.go'; git add .; git commit -qm s; }
config() {
  git config diff.mnemonicPrefix true
  git config diff.noprefix true
  git config diff.external /bin/false
  git config color.ui always
  go_long
}
hunk_context() {
  git config diff.interHunkContext 5
  export GIT_DIFF_OPTS=-u3
  printf 'package b\n\n// %s\nfunc A2() {}\n' "$long" > a.go
}
stale_main() {
  printf '\n// %s\nfunc U() {}\n' "$long" >> a.go
  git commit -qam upstream
  git update-ref refs/remotes/origin/main HEAD
}
generated() { printf '// Code generated by test; DO NOT EDIT.\n\npackage a\n\n// %s\nfunc G() {}\n' "$long" > g.go; }
generated_hash() { printf '# Code generated by test; DO NOT EDIT.\n# %s\n' "$long" > gen.yaml; }
shell_long() { printf '# %s\n' "$long" >> a.sh; }
shell_trailing() { printf 'echo b # %s\n' "$long" >> a.sh; }
shell_semicolon() { printf 'echo b;# %s\n' "$long" >> a.sh; }
shell_trailing_apart() { printf '# %s\necho b # %s\n' "$six" "$six" >> a.sh; }
shell_not_comment() { printf 'echo ${#x} $# "a # %s" b#c\n' "$long" >> a.sh; }
shell_escaped_quote() { printf "echo it\\\\'s # %s\\n" "$long" >> a.sh; }
shell_escaped_dquote() { printf 'echo "x \\" # y" # %s\n' "$ten" >> a.sh; }
shell_pipe_hash() { printf '  /^(a|#) %s/ { x }\n' "$long" >> a.sh; }
shell_plus_lines() { printf '++ echo traced\n' >> a.sh; }
shell_directive() { printf '# shellcheck disable=SC2034 %s\n' "$long" >> a.sh; }
shell_directive_reason() { printf '# shellcheck disable=SC2046 # %s\n' "$long" >> a.sh; }
yaml_long() { printf '# %s\nk: v\n' "$long" > c.yaml; }
yaml_trailing() { printf 'k: v # %s\n' "$long" > d.yaml; }
yaml_crlf() { printf '# %s\r\n#\r\n# seven eight nine ten\r\nk: v\r\n' "$six" > e.yaml; }
helm_inline() { printf '{{- /* %s */}}\nk: v\n' "$long" > t.yaml; }
helm_tpl() { printf '{{/*\n%s\n*/}}\n\n# not a comment %s\n' "$long" "$long" > _h.tpl; }
script_no_ext() { printf '#!/bin/sh\n# %s\n' "$long" > hook; }
makefile() { printf 'all:\n\t# %s\n' "$long" > Makefile; }
dockerfile() { printf '# syntax=docker/dockerfile:1\n# %s\nFROM scratch\n' "$long" > Dockerfile; }
dockerfile_check() { printf '# check=skip=JSONArgsRecommended\n# %s\nFROM scratch\n' "$ten" > Dockerfile; }
gomod() { printf 'module x\n\n// %s\n' "$long" > go.mod; }
toml() { printf '# %s\nk = 1\n' "$long" > x.toml; }
ts_long() { printf '// %s\nexport const x = 1\n' "$long" > x.ts; }
ts_jsdoc() { printf '/**\n * %s\n */\nexport const y = 1\n' "$long" > y.ts; }
ts_regex() { printf 'const u = /x\\//; const w = "%s"\n' "$long" > u.ts; }
ts_regex_tick() { printf 'const s = t.replace(/`/g, "")\n// %s\n' "$long" > v.ts; }
ts_division() { printf 'const d = a / b // %s\n' "$long" > d.ts; }
ts_multibyte() { if [ -n "$utf8" ]; then export LC_ALL=$utf8; fi; printf 'const re = /⚠️ x/\n' > m.ts; }
quoted() { printf 'package a\n' > 'q"b.go'; git add .; git commit -qm q; }
tab_name() { printf 'x\n' > "$(printf 't\tb.go')"; }
no_main() { git branch -qm main trunk; }
delete_decl() { printf 'package a\n\ntype T struct {\n\t// %s\n\tA int\n}\n' "$long" > t.go; }
delete_star() { printf 'package a\n\nfunc S(p *int) {\n\t// %s\n\t*p = 2\n}\n' "$long" > s.go; }
delete_block_end() { printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\nfunc D() {}\n' "$six" > d.go; }
delete_tpl_end() { printf '{{/* %s */}}\n{{/* seven eight nine ten eleven twelve */}}\nk: v\n' "$six" > h.yaml; }
delete_tpl_inner() { printf '{{/*\n%s\n*/}}\n' "$long" > _b.tpl; }
ts_escaped_tick() { printf 'export const help = `run \\`x\\` first`\n\n// %s\n' "$long" > t.ts; }
ts_return_regex() { printf 'function f(s) { return /`/.test(s) }\n// %s\n' "$long" > k.ts; }
ts_regex_class() { printf 'const r = /[/`]/\n// %s\n' "$long" > c.ts; }
unterminated() { printf 'package a\n\nvar r = `\n// %s\n' "$long" > u.go; }
nolint_ends_block() { printf '\n// %s\ndefer f.Close() //nolint:errcheck\n// %s\n' "$six" "$six" >> a.go; }
helm_notes() { mkdir -p ch/templates; printf '{{- /* %s */}}\n' "$long" > ch/templates/NOTES.txt; }
layer_map() { printf 'server/x store # %s\n' "$long" > layer-map.txt; }
yaml_apostrophe() { printf 'jobs:\n  - name: Check the plugin'\''s pins # %s\n' "$long" > c2.yml; }
binary_attr() { printf 'a.go -diff\n' > .gitattributes; git add .gitattributes; git commit -qm attrs; go_long; }
local_main_newer() {
  git checkout -q main
  printf '\n// %s\nfunc M() {}\n' "$long" >> a.go
  git commit -qam local
  git update-ref refs/remotes/origin/main "$basecommit"
  git checkout -q feature
  git reset -q --hard main
}

expect 0 "" "untouched long comment" untouched
expect 1 "a.go:6" "new Go comment over limit" go_long
expect 0 "" "new Go comment at limit" go_ten
expect 1 "a.go:6" "trailing Go comment" trailing
expect 0 "" "trailing comment is its own block" trailing_apart
expect 0 "" "// inside string" in_string
expect 0 "" "// inside raw string" in_raw
expect 1 "a.go:10" "diff-header text inside raw string" raw_plus_lines
expect 1 "a.go:6" "double quote rune" quote_rune
expect 1 "a.go:6" "backtick rune" tick_rune
expect 0 "" "directive" directive
expect 1 "a.go:6" "nolint reason" nolint_reason
expect 0 "" "directive beside long block" directive_beside
expect 1 "a.go:6" "block comment" block
expect 1 "a.go:6" "block comment after code spans lines" block_after_code
expect 1 "a.go:8" "backtick inside block comment" tick_in_block
expect 1 "a.go:6" "quote inside block comment" quote_in_block
expect 0 "" "non-ASCII identifier" multibyte
expect 0 "" "example output" example_output
expect 1 "a_test.go:3" "Output: inside a block" output_mid_block
expect 1 "a.go:6" "Output: outside a test" output_non_test
expect 1 "a.go:3" "edited line in long block" touch_block
expect 0 "" "edit beside long block" touch_beside
expect 0 "" "deletion beside long block" delete_beside
expect 1 "b.go:3" "deletion at end of long block" delete_last_in_block
expect 1 "b.go:3" "deletion plus edit in one hunk" delete_and_edit
expect 1 "c.go:3" "deletion at start of long block" delete_first_in_block
expect 0 "" "deleted file" deleted_file
expect 1 "a.go:6" "committed on branch" committed
expect 1 "r.go:36" "rename plus edit" renamed
expect 1 "r.go:36" "rename with diff.renames off" renamed_no_detect
expect 1 "e.go:3" "untracked file" untracked
expect 1 "k=v.go:3" "file name that looks like an assignment" assignment_name
expect 0 "" "untracked symlink" symlink
expect 1 "s p.go:3" "path with a space" spaced
expect 1 "a.go:6" "diff config overrides" config
expect 0 "" "hunk context settings" hunk_context
expect 0 "" "stale local main" stale_main
expect 0 "" "generated Go file" generated
expect 0 "" "generated YAML file" generated_hash
expect 1 "a.sh:3" "shell comment" shell_long
expect 1 "a.sh:3" "trailing shell comment" shell_trailing
expect 1 "a.sh:3" "shell comment after semicolon" shell_semicolon
expect 0 "" "trailing shell comment is its own block" shell_trailing_apart
expect 0 "" "shell # that is not a comment" shell_not_comment
expect 1 "a.sh:3" "escaped quote before shell comment" shell_escaped_quote
expect 0 "" "escaped double quote in shell string" shell_escaped_dquote
expect 0 "" "# after a pipe in embedded code" shell_pipe_hash
expect 0 "" "added line that looks like a diff header" shell_plus_lines
expect 0 "" "shellcheck directive" shell_directive
expect 1 "a.sh:3" "shellcheck directive reason" shell_directive_reason
expect 1 "c.yaml:1" "yaml comment" yaml_long
expect 1 "d.yaml:1" "trailing yaml comment" yaml_trailing
expect 0 "" "CRLF line endings" yaml_crlf
expect 1 "t.yaml:1" "Helm template comment" helm_inline
expect 1 "_h.tpl:1" "template file comment" helm_tpl
expect 1 "hook:2" "extensionless shell script" script_no_ext
expect 1 "Makefile:2" "Makefile comment" makefile
expect 1 "Dockerfile:2" "Dockerfile comment" dockerfile
expect 0 "" "Dockerfile check directive" dockerfile_check
expect 1 "go.mod:3" "go.mod comment" gomod
expect 1 "x.toml:1" "toml comment" toml
expect 1 "x.ts:1" "TypeScript comment" ts_long
expect 1 "y.ts:1" "TypeScript JSDoc" ts_jsdoc
expect 0 "" "TypeScript regex literal" ts_regex
expect 1 "v.ts:2" "TypeScript regex with a backtick" ts_regex_tick
expect 1 "d.ts:1" "TypeScript division" ts_division
expect 0 "" "TypeScript non-ASCII regex" ts_multibyte
expect 0 "" "deleted commented field beside long comment" delete_decl
expect 0 "" "deleted line starting with *" delete_star
expect 1 "d.go:3" "deleted block comment at block end" delete_block_end
expect 1 "h.yaml:1" "deleted template comment at block end" delete_tpl_end
expect 1 "_b.tpl:1" "deleted line inside template comment" delete_tpl_inner
expect 1 "t.ts:3" "escaped backtick in template literal" ts_escaped_tick
expect 1 "k.ts:2" "regex after return" ts_return_regex
expect 1 "c.ts:2" "slash inside regex class" ts_regex_class
expect 0 "" "trailing nolint ends a block" nolint_ends_block
expect 1 "ch/templates/NOTES.txt:1" "Helm NOTES.txt comment" helm_notes
expect 1 "layer-map.txt:1" "layer-map.txt trailing comment" layer_map
expect 1 "c2.yml:2" "apostrophe in plain YAML value" yaml_apostrophe
expect 1 "a.go:6" "file marked -diff" binary_attr
expect 0 "" "local main newer than origin/main" local_main_newer
expect_error "cannot parse" "unterminated raw string" unterminated
expect_error "unsupported path" "quoted path" quoted
expect_error "unsupported path" "tab in untracked path" tab_name
expect_error "cannot resolve merge-base" "no main branch" no_main

if [ "$failed" -ne 0 ]; then exit 1; fi
echo "✓ check-comment-length cases pass"
