package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckFindsOptionalComments(t *testing.T) {
	tests := []struct {
		name string
		path string
		src  string
		want []int
	}{
		{"exported function", "a.go", "package a\n\n// Do runs.\nfunc Do() {}\n", nil},
		{"unexported function", "a.go", "package a\n\n// do runs.\nfunc do() {}\n", []int{3}},
		{"package comment", "a.go", "// Package a runs.\npackage a\n", []int{1}},
		{"method of exported type", "a.go", "package a\n\n// Do runs.\nfunc (t *T[K]) Do() {}\n", nil},
		{"method of exported type with two parameters", "a.go", "package a\n\n// Do runs.\nfunc (t T[K, V]) Do() {}\n", nil},
		{"exported method of unexported type", "a.go", "package a\n\n// Do runs.\nfunc (t *view) Do() {}\n", []int{3}},
		{"method the linter skips", "a.go", "package a\n\n// Error describes it.\nfunc (t T) Error() string { return \"\" }\n", []int{3}},
		{"interface method", "a.go", "package a\n\n// I runs.\ntype I interface {\n\t// Do runs.\n\tDo()\n}\n", []int{5}},
		{"struct fields", "a.go", "package a\n\n// T holds.\ntype T struct {\n\t// A counts.\n\tA int\n\tB int // B counts.\n}\n", []int{5, 7}},
		{"types in a group", "a.go", "package a\n\ntype (\n\t// T holds.\n\tT int\n\t// u holds.\n\tu int\n)\n", []int{6}},
		{"constants under one comment", "a.go", "package a\n\n// Limits.\nconst (\n\t// A limits.\n\tA = 1\n\tB = 2 // B limits.\n)\n", []int{5, 7}},
		{"constants without a block comment", "a.go", "package a\n\nconst (\n\t// A limits.\n\tA = 1\n\t// b limits.\n\tb = 2\n)\n", []int{6}},
		{"unexported variable", "a.go", "package a\n\n// low bound.\nvar low = 1\n", []int{3}},
		{"exported in main", "main.go", "package main\n\n// Do runs.\nfunc Do() {}\n", []int{3}},
		{"exported in a test", "a_test.go", "package a\n\n// Do runs.\nfunc Do() {}\n", []int{3}},
		{"inside a function", "a.go", "package a\n\nfunc do() {\n\t// First step.\n\tdo() // again\n\t/* last */\n}\n", []int{4, 5, 6}},
		{"ignored error", "a.go", "package a\n\nfunc do() {\n\t_ = f() // close error\n\t// write error\n\t_, _ = g()\n\tv, _ := h() // zero on error\n\t_ = v // unused\n}\n", []int{8}},
		{"ignored error in a deferred call", "a.go", "package a\n\nfunc do() {\n\tdefer func() { _ = f() }() // close error\n\t_ = g(func() {\n\t\tdo() // step\n\t}) // write error\n}\n", []int{6}},
		{"directives", "a.go", "//go:build linux\n\npackage a\n\n//go:generate tool\n\n//nolint:gocyclo // one switch\nfunc do() {\n\tx() //nolint:errcheck // logged by x\n\t//lint:ignore U1000 kept\n}\n", nil},
		{"prose above a directive", "a.go", "package a\n\n// do runs.\n//nolint:gocyclo // one switch\nfunc do() {}\n", []int{3}},
		{"example output", "a_test.go", "package a\n\nfunc ExampleDo() {\n\tDo()\n\t// Output:\n\t// one\n}\n\nfunc ExampleX() {\n\t// Unordered output: two\n}\n", nil},
		{"example output outside a test", "a.go", "package a\n\nfunc do() {\n\t// Output:\n\t// one\n}\n", []int{4}},
		{"cgo preamble", "a.go", "package a\n\n// #include <stdio.h>\nimport \"C\"\n\n// Files.\nimport \"os\"\n", []int{6}},
		{"exported variable", "a.go", "package a\n\n// High bound.\nvar High = 1\n", nil},
		{"group with only a directive above", "a.go", "package a\n\n//nolint:gochecknoglobals // shared\nvar (\n\t// A holds.\n\tA = 1\n)\n", nil},
		{"group with only a deprecation above", "a.go", "package a\n\n// Deprecated: use B.\nconst (\n\t// A limits.\n\tA = 1\n)\n", nil},
		{"group comment over documented types", "a.go", "package a\n\n// Types.\ntype (\n\t// T holds.\n\tT int\n)\n", []int{3}},
		{"group comment over an undocumented type", "a.go", "package a\n\n// T holds.\ntype (\n\tT int\n)\n", nil},
		{"deprecated field", "a.go", "package a\n\ntype t struct {\n\t// Deprecated: use b.\n\ta int\n}\n", nil},
		{"kept error", "a.go", "package a\n\nfunc do() {\n\t// copy it\n\tif _, err := f(); err != nil { // stop\n\t}\n\t_, _, err := g() // read\n}\n", []int{4, 5, 7}},
		{"two ignored errors", "a.go", "package a\n\nfunc do() {\n\t_, _ = f(), g() // close errors\n\t_ = f(func() { // write error\n\t})\n}\n", nil},
		{"trailing comment above an ignored error", "a.go", "package a\n\nfunc do() {\n\tdo() // step\n\t_ = f()\n}\n", []int{4}},
		{"line directives", "a.go", "package a\n\n//line gen.y:1\nfunc do() {\n\tdo() // step\n}\n\n/*line b.y:900:1*/\n\n// do runs.\nfunc again() {}\n", []int{5, 10}},
		{"directives for other tools", "a.go", "package a\n\n//export do\nfunc do() {\n\tf() // #nosec G204 -- fixed\n\tg() //#nosec\n\th() // nolint:errcheck\n\ti() //gosec:disable G204 -- fixed\n}\n\n//gocyclo:ignore\nfunc again() {}\n\n//revive:disable-next-line:exported\nfunc last() {}\n", nil},
		{"prose that looks like a directive", "a.go", "package a\n\nfunc do() {\n\t//todo:later\n\n\t//nolinting here\n\n\t// nolint this one\n}\n", []int{4, 6, 8}},
		{"output text that is not an example's", "a_test.go", "package a\n\nfunc ExampleDo() {\n\t// Output: first\n\tDo()\n\t// Output: last\n}\n\nfunc TestDo() {\n\t// Output: none\n}\n", []int{4, 10}},
		{"cgo preamble in a group", "a.go", "package a\n\nimport (\n\t// #include <math.h>\n\t\"C\"\n)\n", nil},
		{"generated file", "a.go", "// Code generated by tool. DO NOT EDIT.\n\npackage a\n\n// do runs.\nfunc do() {}\n", nil},
		{"comment marks in a string", "a.go", "package a\n\nconst a = \"// no\" + `\n// no\n`\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, found, err := check(tt.path, []byte(tt.src), touched{all: true})
			if err != nil {
				t.Fatal(err)
			}
			var got []int
			for _, f := range found {
				got = append(got, f.line)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("optional comments on lines %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckReportsDocsOnMethodsTheLinterSkips(t *testing.T) {
	for _, name := range undocumented {
		_, found, err := check("a.go", []byte("package a\n\n// "+name+" runs.\nfunc (T) "+name+"() {}\n"), touched{all: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 {
			t.Errorf("%s: %d findings, want 1", name, len(found))
		}
	}
}

func TestCheckReportsUnparsableFiles(t *testing.T) {
	if _, _, err := check("dir/a.go", []byte("package\n"), touched{all: true}); err == nil || !strings.Contains(err.Error(), "dir/a.go") {
		t.Errorf("err = %v, want one naming the file", err)
	}
}
