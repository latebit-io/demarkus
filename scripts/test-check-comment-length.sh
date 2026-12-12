#!/bin/bash
# Runs check-comment-length.sh against cases in a scratch repository.
set -euo pipefail

# Unset git variables that point at the enclosing repository.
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
mkdir -p ch/templates
printf '{{/* %s */}}\n{{/* seven eight nine ten eleven twelve */}}\n{{/* a */}}\nk: v\n' "$six" > ch/templates/h.yaml
printf 'package a\n\nvar x = 1 // %s\n// Short note.\nvar y = 2\n\n// Short note.\nvar z = 3 // %s\n' "$long" "$long" > n.go
printf 'package a\n' > 'q"x\y.go'
printf 'x\n' > "$(printf 't\tb.txt')"
printf 'package a\n' > "$(printf 't\tc.go')"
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
  unset GIT_DIFF_OPTS LC_ALL GIT_ICASE_PATHSPECS GIT_GLOB_PATHSPECS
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
two_lines() { printf '\n// one\n// two\nfunc C() {}\n' >> a.go; }
blank_doc_line() { printf '\n// one\n//\nfunc C() {}\n' >> a.go; }
block_two_lines() { printf '\n/* one\ntwo */\nfunc C() {}\n' >> a.go; }
directive_after_line() { printf '\n// one\n//go:noinline\nfunc C() {}\n' >> a.go; }
adjacent_blocks() { printf '\n/* one */\n/* two */\nfunc C() {}\n' >> a.go; }
line_then_block() { printf '\n// one\n/* two */\nfunc C() {}\n' >> a.go; }
block_then_line() { printf '\n/* one */\n// two\nfunc C() {}\n' >> a.go; }
adjacent_templates() { printf '{{/* one */}}\n{{/* two */}}\nk: v\n' > ch/templates/b.yaml; }
block_directive_close() { printf '\n/* note\n*/ //nolint:revive\nfunc C() {}\n' >> a.go; }
block_then_directive() { printf '\n/* one */\n//go:noinline\nfunc C() {}\n' >> a.go; }
untouched_block() { printf 'func C2() {}\n' >> b.go; }
shell_two_lines() { printf '# one\n# two\n' >> a.sh; }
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
yaml_crlf() { printf '# %s\r\nk: v\r\n' "$ten" > e.yaml; }
helm_inline() { printf '{{- /* %s */}}\nk: v\n' "$long" > ch/templates/t.yaml; }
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
quoted() { printf '\n// %s\n' "$long" >> 'q"x\y.go'; }
control_name() { printf 'package a\n\n// %s\n' "$long" > "$(printf 'c\001d.go')"; git add .; git commit -qm c; }
tracked_tab_other() { printf 'y\n' >> "$(printf 't\tb.txt')"; }
tracked_tab_go() { printf '\n// %s\n' "$long" >> "$(printf 't\tc.go')"; }
untracked_tab_other() { printf 'x\n' > "$(printf 'u\tb.txt')"; }
delete_note_below_trailing() { printf 'package a\n\nvar x = 1 // %s\nvar y = 2\n\n// Short note.\nvar z = 3 // %s\n' "$long" "$long" > n.go; }
delete_note_above_trailing() { printf 'package a\n\nvar x = 1 // %s\n// Short note.\nvar y = 2\n\nvar z = 3 // %s\n' "$long" "$long" > n.go; }
generated_after_license() { printf '/*\n * License.\n */\n\n// Code generated by test; DO NOT EDIT.\n\npackage a\n\n// %s\n' "$long" > g2.go; }
generated_after_code() { printf '/* License. */ package a\n\n// Code generated by test; DO NOT EDIT.\n// %s\n' "$long" > g3.go; }
ts_nested_template() { printf 'const s = `outer ${`// %s`}`\n// %s\n' "$long" "$long" > n.ts; }
ts_interpolation_comment() { printf 'const s = `a ${x // %s\n}`\n' "$long" > i.ts; }
ts_interpolation_braces() { printf 'const s = `a ${f({ b: 1 }, `// %s`)} c`\n// %s\n' "$long" "$long" > j.ts; }
ts_unterminated_interpolation() { printf 'const s = `a ${x\n' > o.ts; }
ts_control_regex() { printf 'if (ok) /`/.test(v)\n// %s\n' "$long" > r.ts; }
ts_paren_division() { printf 'const d = (a) / b // %s\n' "$long" > p.ts; }
shell_ansi_c() { printf "x=\$'it\\\\'s # %s'\n" "$long" >> a.sh; }
shell_ansi_c_comment() { printf "x=\$'a' # %s\n" "$long" >> a.sh; }
yaml_helm_syntax() { printf '# Format {{/* x */}} %s\nk: v\n' "$long" > p.yaml; }
yaml_scalar_data() { printf 'p:\n  initialPolicy: |\n    # Write Policy %s\n\n    Ours.\nk: v\n' "$long" > s.yaml; }
yaml_scalar_end() { printf 'k: |\n  text\n# %s\nj: v\n' "$long" > s.yaml; }
yaml_scalar_seq_key() { printf 'steps:\n  - name: |\n      text\n    # %s\n    run: x\n' "$long" > s.yml; }
yaml_scalar_empty() { printf 'steps:\n  - name: |\n    run: x\n    # %s\n' "$long" > s.yml; }
yaml_run_comment() { printf 'steps:\n  - run: |\n      # %s\n      echo "a # %s"\n' "$long" "$long" > s.yml; }
yaml_args_comment() { printf 'args:\n  - --flag\n  - |\n    echo hi # %s\n' "$long" > s.yaml; }
tab_name() { printf 'x\n' > "$(printf 't\tb.go')"; }
no_main() { git branch -qm main trunk; }
delete_decl() { printf 'package a\n\ntype T struct {\n\t// %s\n\tA int\n}\n' "$long" > t.go; }
delete_star() { printf 'package a\n\nfunc S(p *int) {\n\t// %s\n\t*p = 2\n}\n' "$long" > s.go; }
delete_block_end() { printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\nfunc D() {}\n' "$six" > d.go; }
delete_tpl_end() { printf '{{/* %s */}}\n{{/* seven eight nine ten eleven twelve */}}\nk: v\n' "$six" > ch/templates/h.yaml; }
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
# on_main commits setup on main, then resets feature to it.
on_main() {
  git checkout -q main
  "$@"
  git add -A
  git commit -qm m
  git checkout -q feature
  git reset -q --hard main
}
gen_after_hash_block() { printf '/* a */\n# Code generated by x; DO NOT EDIT.\n# %s\n' "$long" > x.sh; }
ts_interpolation_regex() { printf 'const s = `${/`/.test(v) ? "a" : "b"}`\n' > a2.ts; }
ts_interpolation_regex_miss() {
  printf 'function f(v: string) {\n  return `${/`/.test(v)}`\n}\n// %s\nexport const y = "`"\n' "$long" > b2.ts
}
sh_directive() { printf '#!/bin/bash\n# %s\n# shellcheck disable=SC2034\nFOO=1\n' "$long" > a.sh; }
delete_directive() { on_main directive_beside; printf 'package a\n\n// %s\nfunc A() {}\n' "$long" > a.go; }
delete_shellcheck() { on_main sh_directive; printf '#!/bin/bash\n# %s\nFOO=1\n' "$long" > a.sh; }
scalar_hash() { printf 'key: |\n  text\n  # data: x\n# %s\nj: v\n' "$long" > s.yaml; }
delete_scalar_hash() { on_main scalar_hash; printf 'key: |\n  text\n# %s\nj: v\n' "$long" > s.yaml; }
tpl_text() { printf '{{/* %s */}}\n{{/* %s */}}\n# Plain heading\nText.\n' "$six" "$six" > a.tpl; }
delete_tpl_text() { on_main tpl_text; printf '{{/* %s */}}\n{{/* %s */}}\nText.\n' "$six" "$six" > a.tpl; }
yaml_scalar_tag() { printf 'notes: !!str |\n  # %s\nanchor: &n |\n  # %s\n' "$long" "$long" > b.yaml; }
yaml_scalar_dotted_key() { printf 'args:\n  - x\ndata.list:\n  - |\n    # %s\n' "$long" > a.yaml; }
helm_scalar_action() {
  mkdir -p ch/templates
  printf 'data:\n  notes.md: |\n{{- if .Values.x }}\n    # %s\n{{- end }}\n' "$long" > ch/templates/c.yaml
}
yaml_scalar_between() { printf 'a:\n  k: |\n    text\n   # %s\n  j: v\n' "$long" > d.yaml; }
helm_nested_txt() {
  mkdir -p ch/templates/sub
  printf '{{- /* %s */}}\n# Plain heading %s\n' "$long" "$long" > ch/templates/sub/x.txt
}
helm_root_notes() { mkdir -p templates; printf '{{- /* %s */}}\n' "$long" > templates/NOTES.txt; }
shell_heredoc() { printf 'cat > R.md <<EOF\n# Heading %s\nEOF\n# %s\n' "$long" "$long" >> a.sh; }
run_block() {
  printf 'jobs:\n  t:\n    steps:\n      - run: |\n          echo a\n          # short\n          # %s\n          echo b\n' "$long" > w.yml
}
delete_in_run_block() {
  on_main run_block
  printf 'jobs:\n  t:\n    steps:\n      - run: |\n          echo a\n          # %s\n          echo b\n' "$long" > w.yml
}
helm_partial() {
  mkdir -p ch/templates
  printf '{{- define "x" }}\n  # %s\n{{- end }}\n' "$long" > ch/templates/_x.tpl
}
partial_pair() {
  mkdir -p ch/templates
  printf '{{- define "x" }}\nk: v\n# short\n# %s\n{{- end }}\n' "$long" > ch/templates/_y.tpl
}
delete_in_helm_partial() {
  on_main partial_pair
  printf '{{- define "x" }}\nk: v\n# %s\n{{- end }}\n' "$long" > ch/templates/_y.tpl
}
shebang_header() { printf '#!/bin/bash\n# %s\nset -e\n' "$long" > b2.sh; }
edit_shebang() { on_main shebang_header; printf '#!/usr/bin/env bash\n# %s\nset -e\n' "$long" > b2.sh; }
scalar_under_tpl() {
  mkdir -p ch/templates
  printf 'stringData:\n  config.yaml: |\n    oidc:\n      {{- /* %s */}}\n      # legacy key\n      secret: x\n' "$long" > ch/templates/s.yaml
}
edit_scalar_under_tpl() {
  on_main scalar_under_tpl
  printf 'stringData:\n  config.yaml: |\n    oidc:\n      {{- /* %s */}}\n      # legacy key, kept\n      secret: x\n' "$long" > ch/templates/s.yaml
}
tpl_multiline_pair() {
  mkdir -p ch/templates
  printf '{{/*\nshort\n*/}}\n{{/* %s */}}\n{{- define "x" }}\n{{- end }}\n' "$long" > ch/templates/_h.tpl
}
delete_tpl_multiline() {
  on_main tpl_multiline_pair
  printf '{{/* %s */}}\n{{- define "x" }}\n{{- end }}\n' "$long" > ch/templates/_h.tpl
}
empty_scalar_pair() { printf 'steps:\n  - name: |\n    # note\n    # %s\n    run: x\n' "$long" > s.yml; }
delete_empty_scalar_header() { on_main empty_scalar_pair; printf 'steps:\n    # %s\n    run: x\n' "$long" > s.yml; }
run_then_yaml_comment() { printf 'steps:\n  - run: |\n      echo a\n      # %s\n  # %s\n  - run: b\n' "$six" "$six" > w.yml; }
run_block_below() {
  printf 'jobs:\n  t:\n    steps:\n      - run: |\n          echo a\n          # %s\n          # short\n          echo b\n' "$long" > w.yml
}
delete_below_in_run_block() {
  on_main run_block_below
  printf 'jobs:\n  t:\n    steps:\n      - run: |\n          echo a\n          # %s\n          echo b\n' "$long" > w.yml
}
tpl_then_dedent() {
  mkdir -p ch/templates
  printf 'stringData:\n  config.yaml: |\n      oidc: x\n      {{- /* %s */}}\n    # short\n  k: v\n' "$long" > ch/templates/s2.yaml
}
delete_dedented_comment() {
  on_main tpl_then_dedent
  printf 'stringData:\n  config.yaml: |\n      oidc: x\n      {{- /* %s */}}\n  k: v\n' "$long" > ch/templates/s2.yaml
}
reasoned_pair() {
  printf 'package a\n\n// %s\n//nolint:revive // naming exception\n// %s\nfunc X() {}\n' "$six" "$six" > x.go
}
delete_reasoned_directive() {
  on_main reasoned_pair
  printf 'package a\n\n// %s\n// %s\nfunc X() {}\n' "$six" "$six" > x.go
}
reasoned_sh_pair() { printf '# %s\n# shellcheck disable=SC2034 # kept on purpose\n# %s\nFOO=1\n' "$six" "$six" > c.sh; }
delete_reasoned_sh_directive() { on_main reasoned_sh_pair; printf '# %s\n# %s\nFOO=1\n' "$six" "$six" > c.sh; }
reasoned_beside_long() { printf 'package a\n\n// %s\n//nolint:errcheck // dropped\nvar x = f()\n' "$long" > y.go; }
delete_reasoned_beside_long() { on_main reasoned_beside_long; printf 'package a\n\n// %s\nvar x = f()\n' "$long" > y.go; }
ts_member_keyword() { printf 'const n = o.if(4) / 2 // %s\nconst m = o.return / 2 // %s\n' "$long" "$long" > m.ts; }
yaml_quoted_run() { printf 'steps:\n  - "run": |\n      # %s\n' "$long" > s.yml; }
yaml_quoted_args() { printf "'args':\\n  - |\\n    # %s\\n" "$long" > q.yaml; }
helm_action_string() {
  mkdir -p ch/templates
  printf '{{- $message := "label # %s" -}}\n' "$long" > ch/templates/_m.tpl
  printf 'k: {{ .Values.x | default "a # %s" }}\nj: {{ .y | default "}} # %s" }}\n' "$long" "$long" > ch/templates/d.yaml
}
helm_multiline_action() {
  mkdir -p ch/templates
  printf 'env:\n{{- range $e := list\n      (dict "n" "a # %s") }}\n- name: x\n{{- end }}\n' "$long" > ch/templates/e.yaml
}
helm_comment_after_action() {
  mkdir -p ch/templates
  printf 'k: {{ .x }} # %s\nv: "{{ .x | default "a" }}" # %s\n' "$long" "$long" > ch/templates/f.yaml
}
helm_quote_in_template_comment() {
  mkdir -p ch/templates
  printf '{{/* it is "open */}}\nk: v\n# %s\nj: v\n' "$long" > ch/templates/g.yaml
}
helm_action_from_scalar() {
  mkdir -p ch/templates
  printf 'data:\n  config.yaml: |\n      {{- range $e := list\n    (dict "n" "a # %s") }}\n      x\n      {{- end }}\n' "$long" > ch/templates/h2.yaml
}
reasoned_then_plain_sh() {
  printf '# %s\n# shellcheck disable=SC2034 # kept on purpose\n# shellcheck source=lib.sh\n# %s\nFOO=1\n' "$six" "$six" > c2.sh
}
delete_reasoned_before_plain_sh() {
  on_main reasoned_then_plain_sh
  printf '# %s\n# shellcheck source=lib.sh\n# %s\nFOO=1\n' "$six" "$six" > c2.sh
}
reasoned_then_plain_go() {
  printf 'package a\n\n// %s\n//nolint:revive // naming exception\n//nolint:gocyclo\n// %s\nfunc X() {}\n' "$six" "$six" > x2.go
}
delete_reasoned_before_plain_go() {
  on_main reasoned_then_plain_go
  printf 'package a\n\n// %s\n//nolint:gocyclo\n// %s\nfunc X() {}\n' "$six" "$six" > x2.go
}
drop_reason() {
  on_main reasoned_pair
  printf 'package a\n\n// %s\n//nolint:revive\n// %s\nfunc X() {}\n' "$six" "$six" > x.go
}
blank_pair() { printf 'package a\n\n// %s\n\n// %s\nfunc X() {}\n' "$six" "$six" > x.go; }
blank_to_directive() {
  on_main blank_pair
  printf 'package a\n\n// %s\n//nolint:revive\n// %s\nfunc X() {}\n' "$six" "$six" > x.go
}
reason_leads_block() { printf 'package a\n\n//nolint:revive // naming exception\n// %s\nfunc X() {}\n' "$long" > x3.go; }
drop_leading_reason() {
  on_main reason_leads_block
  printf 'package a\n\n//nolint:revive\n// %s\nfunc X() {}\n' "$long" > x3.go
}
reason_then_code() {
  printf 'package a\n\n// %s\n//nolint:revive // naming\nvar x = 1\n// %s\nfunc X() {}\n' "$six" "$long" > x4.go
}
drop_reason_before_code() {
  on_main reason_then_code
  printf 'package a\n\n// %s\n//nolint:revive\nvar x = 1\n// %s\nfunc X() {}\n' "$six" "$long" > x4.go
}
yaml_spaced_key() { printf 'data:\n  "pre run": |\n    # %s\n  pre run: |\n    # %s\n' "$long" "$long" > c.yaml; }
icase_env() { export GIT_ICASE_PATHSPECS=1; go_long; }
glob_env() { export GIT_GLOB_PATHSPECS=1; go_long; }
helm_char_constant() {
  mkdir -p ch/templates
  printf "k: {{ if eq (index .Values.s 0) '\`' }}y{{ end }}\\nj: v # %s\\n" "$long" > ch/templates/a.yaml
}
action_closed_beside_comment() {
  mkdir -p ch/templates
  printf '{{- $message := "ok"\n-}} {{/* note */}}\n# %s\n' "$long" > ch/templates/_n.tpl
}
gap_template_comment() {
  mkdir -p ch/templates
  printf "{{-   /* it's */ -}}\nk: v\n{{      /* it's */}}\nk: v\n# %s\n" "$long" > ch/templates/w.yaml
}
raw_on_comment_opener() {
  mkdir -p ch/templates
  printf '{{/* see {{ `x\n*/}}\nk: v\n# %s\n' "$long" > ch/templates/o.yaml
}
raw_in_template_comment() {
  mkdir -p ch/templates
  printf '{{/*\nsee {{ `x\n*/}}\nk: v\n# %s\n' "$long" > ch/templates/r.yaml
}
gen_file() { printf '// Code generated by test; DO NOT EDIT.\n\npackage a\n' > gt.go; }
generated_tracked() { on_main gen_file; printf '\n// %s\n' "$long" >> gt.go; go_long; }
util_pair() {
  mkdir -p x y
  for d in x y; do
    printf 'package a\n\n// %s\nfunc F() {}\n' "$long" > $d/util.go
    for i in $(seq 40); do printf 'var %s%d = %d\n' "$d" "$i" "$i" >> $d/util.go; done
  done
}
rename_pairing() {
  on_main util_pair
  mkdir -p a1 a2
  git show main:x/util.go | sed -e 's/^var x\([3-9]\) = /var x\1 = 1000/' -e 's/^var x10 = /var x10 = 9/' > a2/util.go
  git mv x/util.go a1/b.go
  sed -e 's/^var x1 = 1$/var x1 = 100/' -e 's/^var x2 = 2$/var x2 = 200/' a1/b.go > a1/t && mv a1/t a1/b.go
  git rm -q y/util.go
  git add -A
}
other_only() { printf 'notes\n' > n.txt; }
shebang_in_heredoc() { printf 'cat > h <<EOF\n#!/bin/sh\n# %s\nexit 0\nEOF\n' "$ten" >> a.sh; }
directive_in_sh_block() {
  printf 'echo a\n# %s\n# shellcheck disable=SC2034\n# seven eight nine ten eleven twelve\nFOO=1\n' "$six" > a.sh
}
directive_in_go_block() {
  printf 'package a\n\n// %s\n//go:generate x\n// seven eight nine ten eleven twelve\nfunc A() {}\n' "$six" > a.go
}
delete_directive_in_sh_block() {
  on_main directive_in_sh_block
  printf 'echo a\n# %s\n# seven eight nine ten eleven twelve\nFOO=1\n' "$six" > a.sh
}
delete_directive_in_go_block() {
  on_main directive_in_go_block
  printf 'package a\n\n// %s\n// seven eight nine ten eleven twelve\nfunc A() {}\n' "$six" > a.go
}
whole_scalar() { printf 'a: 1\nk: |\n  # data\n# %s\nj: v\n' "$long" > s.yaml; }
delete_whole_scalar() { on_main whole_scalar; printf 'a: 1\n# %s\nj: v\n' "$long" > s.yaml; }
between_pair() { printf 'a:\n  k: |\n      text\n    # short\n    # %s\n  j: v\n' "$long" > s.yaml; }
delete_between_pair() { on_main between_pair; printf 'a:\n  k: |\n      text\n    # %s\n  j: v\n' "$long" > s.yaml; }
ts_template_division() { printf 'const h = `${a}px` / 2 // %s\n' "$long" > h.ts; }
ts_for_await_regex() {
  printf 'async function f() {\n  for await (const x of y) /`/.test(x)\n}\n// %s\n' "$long" > f.ts
}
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
expect 1 "a.go:6" "two-line comment" two_lines
expect 1 "a.go:6" "blank doc comment line" blank_doc_line
expect 1 "a.go:6" "two-line block comment" block_two_lines
expect 0 "" "directive after one-line comment" directive_after_line
expect 0 "" "untouched multi-line comment" untouched_block
expect 0 "" "adjacent one-line block comments" adjacent_blocks
expect 0 "" "line comment then block comment" line_then_block
expect 0 "" "block comment then line comment" block_then_line
expect 0 "" "adjacent one-line template comments" adjacent_templates
expect 1 "a.go:6" "block closed beside a directive" block_directive_close
expect 0 "" "directive after one-line block comment" block_then_directive
expect 1 "a.sh:3" "two-line shell comment" shell_two_lines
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
expect 1 "ch/templates/t.yaml:1" "Helm template comment" helm_inline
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
expect 0 "" "deleted template comment leaves separate blocks" delete_tpl_end
expect 0 "" "deleted note below a trailing comment" delete_note_below_trailing
expect 0 "" "deleted note above a trailing comment" delete_note_above_trailing
expect 0 "" "generated Go file after a block license" generated_after_license
expect 1 "g3.go:3" "generated marker after code" generated_after_code
expect 1 "n.ts:2" "nested template literal" ts_nested_template
expect 1 "i.ts:1" "comment inside interpolation" ts_interpolation_comment
expect 1 "j.ts:2" "braces inside interpolation" ts_interpolation_braces
expect 1 "r.ts:2" "regex after if condition" ts_control_regex
expect 1 "p.ts:1" "division after parenthesized expression" ts_paren_division
expect 0 "" "escaped apostrophe in ANSI-C string" shell_ansi_c
expect 1 "a.sh:3" "comment after ANSI-C string" shell_ansi_c_comment
expect 1 "p.yaml:1" "Helm delimiters in plain YAML comment" yaml_helm_syntax
expect 0 "" "comment-like line in YAML block scalar" yaml_scalar_data
expect 1 "s.yaml:3" "comment after YAML block scalar" yaml_scalar_end
expect 1 "s.yml:4" "block scalar under sequence key" yaml_scalar_seq_key
expect 1 "s.yml:4" "empty block scalar in sequence item" yaml_scalar_empty
expect 1 "s.yml:3" "shell comment in run block" yaml_run_comment
expect 1 "s.yaml:4" "shell comment in args block" yaml_args_comment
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
expect 1 "x.sh:2" "block comment before marker in hash file" gen_after_hash_block
expect 0 "" "regex first in interpolation" ts_interpolation_regex
expect 1 "b2.ts:4" "comment after regex in interpolation" ts_interpolation_regex_miss
expect 0 "" "deleted directive beside long block" delete_directive
expect 0 "" "deleted shellcheck directive beside long block" delete_shellcheck
expect 0 "" "deleted block scalar line beside long comment" delete_scalar_hash
expect 0 "" "deleted template text beside long comment" delete_tpl_text
expect 0 "" "block scalar with tag or anchor" yaml_scalar_tag
expect 0 "" "block scalar under dotted key" yaml_scalar_dotted_key
expect 0 "" "Helm action at column 0 inside block scalar" helm_scalar_action
expect 1 "d.yaml:4" "comment indented between key and content" yaml_scalar_between
expect 1 "ch/templates/sub/x.txt:1" "nested Helm text template" helm_nested_txt
expect 1 "templates/NOTES.txt:1" "chart at repository root" helm_root_notes
expect 1 "a.sh:4 a.sh:6" "heredoc body comments count" shell_heredoc
expect 1 "w.yml:6" "deletion above a comment in a run block" delete_in_run_block
expect 1 "ch/templates/_x.tpl:2" "YAML comment in a Helm partial" helm_partial
expect 1 "ch/templates/_y.tpl:3" "deletion above a comment in a Helm partial" delete_in_helm_partial
expect 0 "" "shebang inside a heredoc" shebang_in_heredoc
expect 1 "x.go:3" "deleted directive with reason between blocks" delete_reasoned_directive
expect 1 "c.sh:1" "deleted shellcheck directive with reason between blocks" delete_reasoned_sh_directive
expect 0 "" "deleted directive with reason beside long block" delete_reasoned_beside_long
expect 1 "m.ts:1 m.ts:2" "keyword used as member name" ts_member_keyword
expect 1 "s.yml:3" "quoted run key" yaml_quoted_run
expect 1 "q.yaml:3" "quoted args key" yaml_quoted_args
expect 0 "" "hash inside Helm action string" helm_action_string
expect 0 "" "hash inside multi-line Helm action" helm_multiline_action
expect 1 "ch/templates/f.yaml:1 ch/templates/f.yaml:2" "YAML comment after Helm action" helm_comment_after_action
expect 1 "ch/templates/g.yaml:3" "quote inside template comment" helm_quote_in_template_comment
expect 0 "" "Helm action starting inside a block scalar" helm_action_from_scalar
expect 0 "" "only files without comment syntax changed" other_only
expect 1 "ch/templates/_n.tpl:3" "action closed beside a template comment" action_closed_beside_comment
expect 1 "ch/templates/r.yaml:1 ch/templates/r.yaml:5" "raw string inside a template comment" raw_in_template_comment
expect 1 "ch/templates/w.yaml:5" "spaced template comment openers" gap_template_comment
expect 1 "ch/templates/o.yaml:1 ch/templates/o.yaml:4" "raw string on a template comment opener" raw_on_comment_opener
expect 1 "a2/util.go:3" "rename pairing matches name-status" rename_pairing
expect 1 "a.go:6" "tracked generated file" generated_tracked
expect 1 "c2.sh:1" "deleted reasoned directive before a plain one" delete_reasoned_before_plain_sh
expect 1 "x2.go:3" "deleted reasoned nolint before a plain one" delete_reasoned_before_plain_go
expect 1 "x.go:3" "reason removed between blocks" drop_reason
expect 1 "x.go:3" "blank line replaced by directive between blocks" blank_to_directive
expect 0 "" "reason removed above a block" drop_leading_reason
expect 0 "" "reason removed before code" drop_reason_before_code
expect 0 "" "quoted or spaced key ending in run" yaml_spaced_key
expect 1 "a.go:6" "GIT_ICASE_PATHSPECS set" icase_env
expect 1 "a.go:6" "GIT_GLOB_PATHSPECS set" glob_env
expect 1 "ch/templates/a.yaml:2" "char constant in Helm action" helm_char_constant
expect 1 "w.yml:6" "deletion below a comment in a run block" delete_below_in_run_block
expect 1 "ch/templates/s2.yaml:4" "deleted comment that ended a block scalar" delete_dedented_comment
expect 0 "" "edited shebang above a long header" edit_shebang
expect 0 "" "edited block scalar data below a template comment" edit_scalar_under_tpl
expect 1 "ch/templates/_h.tpl:1" "deleted multi-line template comment" delete_tpl_multiline
expect 1 "s.yml:2" "deleted empty block scalar header" delete_empty_scalar_header
expect 0 "" "shell comment ends with its run block" run_then_yaml_comment
expect 0 "" "deleted shellcheck directive inside a block" delete_directive_in_sh_block
expect 0 "" "deleted go directive inside a block" delete_directive_in_go_block
expect 0 "" "deleted block scalar before a comment" delete_whole_scalar
expect 1 "s.yaml:4" "deletion between key and content indent" delete_between_pair
expect 1 "h.ts:1" "division after template with interpolation" ts_template_division
expect 1 "f.ts:4" "regex after for await condition" ts_for_await_regex
expect_error "cannot parse" "unterminated raw string" unterminated
expect_error "cannot parse" "unterminated interpolation" ts_unterminated_interpolation
expect 1 'q"x\y.go:3' "quoted path" quoted
expect 1 "$(printf 'c\001d.go'):3" "control character in path" control_name
expect 0 "" "tracked tab path without comment syntax" tracked_tab_other
expect_error "unsupported path" "tracked tab path with comment syntax" tracked_tab_go
expect 0 "" "untracked tab path without comment syntax" untracked_tab_other
expect_error "unsupported path" "tab in untracked path" tab_name
expect_error "cannot resolve merge-base" "no main branch" no_main

# fails_with runs the check with a failing tool shim.
fails_with() {
  local tool=$1 pattern=$2 msg=$3 got=0 out shim="$repo/.git/shim"
  mkdir -p "$shim"
  printf '#!/bin/bash\ncase " $* " in *%s*) exit 2 ;; esac\nexec "%s" "$@"\n' \
    "$pattern" "$(command -v "$tool")" > "$shim/$tool"
  chmod +x "$shim/$tool"
  reset_repo
  go_long
  out=$(PATH="$shim:$PATH" bash "$check" 2>&1) || got=$?
  rm -rf "$shim"
  if [ "$got" -ne 1 ] || [[ $out != *"$msg"* ]]; then
    echo "FAIL: failing $tool: want exit 1 with '$msg', got $got" >&2
    printf '%s\n' "$out" | sed 's/^/  /' >&2
    failed=1
  fi
}
fails_with git '" -U0 "' "cannot read the diff against main"
fails_with awk '" max=10 "' "cannot scan the touched files"

if [ "$failed" -ne 0 ]; then exit 1; fi
echo "✓ check-comment-length cases pass"
