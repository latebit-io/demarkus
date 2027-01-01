package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type testRepo struct {
	t   *testing.T
	dir string
}

func newTestRepo(t *testing.T, files map[string]string) testRepo {
	t.Helper()
	for key, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
	} {
		t.Setenv(key, value)
	}
	for _, key := range ambientGit {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	r := testRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	for path, body := range files {
		r.write(path, body)
	}
	r.commit()
	r.git("checkout", "-q", "-b", "work")
	return r
}

func (r testRepo) git(args ...string) {
	r.t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r testRepo) write(path, body string) {
	r.t.Helper()
	file := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r testRepo) commit() {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", "c")
}

func (r testRepo) expect(want ...string) {
	r.t.Helper()
	var out bytes.Buffer
	err := run(r.dir, &out)
	if (err != nil) != (len(want) > 0) {
		r.t.Fatalf("err = %v with output %q, want findings %v", err, out.String(), want)
	}
	if err != nil && !strings.Contains(err.Error(), "remove the comments") {
		r.t.Fatal(err)
	}
	var got []string
	for line := range strings.Lines(out.String()) {
		if at, _, found := strings.Cut(line, ": optional comment: "); found {
			got = append(got, at)
		}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		r.t.Errorf("findings %v, want %v", got, want)
	}
}

const before = `package a

// one stays.
func one() {}

// two spans
// three
// lines.
func two() {}

func three() int { return 1 }

/*
four
five
six
*/
func four() {
	four() // again
	// and again
	four()
}

// six is linted.
//nolint:gocyclo // later
func six() {}

// seven
//nolint:unused // later
// eight
func seven() {}
`

func TestRunChecksOnlyTouchedComments(t *testing.T) {
	tests := []struct {
		name     string
		old, new string
		want     []string
	}{
		{"code beside a comment", "func one() {}", "func one() { two() }", nil},
		{"code after a comment", "// lines.\nfunc two() {}", "// lines.\nfunc two() { one() }", nil},
		{"comment added", "func three()", "// three returns.\nfunc three()", []string{"a.go:11"}},
		{"trailing comment added", "return 1 }", "return 1 } // one", []string{"a.go:11"}},
		{"middle line edited", "// three\n", "// four\n", []string{"a.go:6"}},
		{"first line removed", "// two spans\n", "", []string{"a.go:6"}},
		{"last line removed", "// lines.\n", "", []string{"a.go:6"}},
		{"whole comment removed", "// one stays.\n", "", nil},
		{"first line removed with code", "\n// two spans\n", "", []string{"a.go:5"}},
		{"last line removed with code", "// lines.\nfunc two() {}\n", "", []string{"a.go:6"}},
		{"line removed inside a block comment", "five\n", "", []string{"a.go:13"}},
		{"comment removed below a trailing one", "\t// and again\n", "", nil},
		{"code removed above a comment", "func three() int { return 1 }\n\n", "", nil},
		{"comments joined", "func one() {}\n\n", "", []string{"a.go:3"}},
		{"line and directive removed", "// seven\n//nolint:unused // later\n", "", []string{"a.go:28"}},
		{"directive and line removed", "//nolint:unused // later\n// eight\n", "", []string{"a.go:28"}},
		{"directive removed below a comment", "//nolint:gocyclo // later\n", "", nil},
		{"code removed", "func three() int { return 1 }\n", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestRepo(t, map[string]string{"a.go": before})
			after := strings.Replace(before, tt.old, tt.new, 1)
			if after == before {
				t.Fatal("the edit changes nothing")
			}
			r.write("a.go", after)
			r.expect(tt.want...)
			r.commit()
			r.expect(tt.want...)
		})
	}
}

func TestRunChoosesFiles(t *testing.T) {
	const optional = "package a\n\n// do runs.\nfunc do() {}\n"
	r := newTestRepo(t, map[string]string{"old.go": before, "gone.go": before, ".gitignore": "ignored.go\n"})
	r.git("mv", "old.go", "moved.go")
	r.git("rm", "-q", "gone.go")
	r.expect()

	r.write("sub dir/näme.go", optional)
	r.write(`quo"te.go`, optional)
	r.write("untracked.go", optional)
	r.write("ignored.go", optional)
	r.write("testdata/a.go", optional)
	r.write("notes.md", optional)
	if err := os.Symlink("untracked.go", filepath.Join(r.dir, "link.go")); err != nil {
		t.Fatal(err)
	}
	want := []string{`quo"te.go:3`, "sub dir/näme.go:3", "untracked.go:3"}
	r.expect(want...)
	r.commit()
	r.expect(want...)
}

func TestRunIgnoresDiffSettings(t *testing.T) {
	settings := []string{
		"color.ui=always", "diff.external=false", "diff.interHunkContext=50", "diff.mnemonicPrefix=true",
		"diff.noprefix=true", "diff.relative=true", "diff.renameLimit=1", "diff.renames=false",
	}
	for _, setting := range settings {
		t.Run(setting, func(t *testing.T) {
			r := newTestRepo(t, map[string]string{
				".gitattributes": "*.go -diff\n",
				"a.go":           before,
				"b/c.go":         before,
				"old1.go":        before + strings.Repeat("\nvar x int\n", 9),
				"old2.go":        before + strings.Repeat("\nvar y string\n", 9),
			})
			key, value, _ := strings.Cut(setting, "=")
			r.git("config", key, value)
			t.Setenv("GIT_DIFF_OPTS", "-u5")
			edited := strings.NewReplacer("func one() {}", "func one() { two() }", "func two() {}", "func two() { one() }").Replace(before)
			r.write("a.go", edited)
			r.write("b/c.go", edited)
			r.git("mv", "old1.go", "new1.go")
			r.git("mv", "old2.go", "new2.go")
			r.write("new1.go", edited+strings.Repeat("\nvar x int\n", 9))
			r.write("new2.go", edited+strings.Repeat("\nvar y string\n", 9))
			r.expect()
			r.write("b/c.go", strings.Replace(before, "func three()", "// three returns.\nfunc three()", 1))
			r.expect("b/c.go:11")
		})
	}
}

func TestRunComparesWithNewestMain(t *testing.T) {
	r := newTestRepo(t, map[string]string{"a.go": "package a\n"})
	r.write("b.go", "package a\n\n// do runs.\nfunc do() {}\n")
	r.commit()
	r.expect("b.go:3")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.expect()
	r.git("branch", "-D", "main")
	r.expect()
}

func TestRunIgnoresOlderOriginMain(t *testing.T) {
	r := newTestRepo(t, map[string]string{"a.go": "package a\n"})
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.write("b.go", "package a\n\n// do runs.\nfunc do() {}\n")
	r.commit()
	r.git("branch", "-f", "main", "HEAD")
	r.expect()
}

func TestRunDuringMergeOfMain(t *testing.T) {
	r := newTestRepo(t, map[string]string{"a.go": "package a\n"})
	r.write("work.go", "package a\n")
	r.commit()
	r.git("checkout", "-q", "main")
	r.write("b.go", "package a\n\n// do runs.\nfunc do() {}\n")
	r.commit()
	r.git("checkout", "-q", "work")
	r.git("merge", "-q", "--no-commit", "--no-ff", "main")
	r.expect()
	r.write("work.go", "package a\n\n// again runs.\nfunc again() {}\n")
	r.expect("work.go:3")
	r.commit()
	r.expect("work.go:3")
}

func TestRunDuringMergeOfOlderBranch(t *testing.T) {
	r := newTestRepo(t, map[string]string{"a.go": "package a\n"})
	r.git("branch", "older")
	r.git("checkout", "-q", "main")
	r.write("b.go", "package a\n\n// do runs.\nfunc do() {}\n")
	r.commit()
	r.git("checkout", "-q", "work")
	r.git("merge", "-q", "--ff-only", "main")
	r.git("checkout", "-q", "older")
	r.write("c.go", "package a\n")
	r.commit()
	r.git("checkout", "-q", "work")
	r.git("merge", "-q", "--no-commit", "--no-ff", "older")
	r.expect()
}

func TestRunIgnoresAmbientRepository(t *testing.T) {
	other := newTestRepo(t, map[string]string{"a.go": "package a\n"})
	r := newTestRepo(t, map[string]string{"sub/a.go": before})
	r.write("b.go", "package a\n\n// do runs.\nfunc do() {}\n")
	t.Setenv("GIT_DIR", filepath.Join(other.dir, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other.dir, ".git", "index"))
	r.dir = filepath.Join(r.dir, "sub")
	r.expect("b.go:3")
}

func TestRunNeedsMain(t *testing.T) {
	r := newTestRepo(t, map[string]string{"a.go": "package a\n"})
	r.git("branch", "-D", "main")
	if err := run(r.dir, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "no merge base with main") {
		t.Errorf("err = %v, want no merge base with main", err)
	}
}

func TestParseDiffReadsPlusLinesAsContent(t *testing.T) {
	files, err := parseDiff("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n--- a\n\\ No newline at end of file\n+@@ -1 +9 @@\n+++ b/fake.go\n\\ No newline at end of file\n@@ -5,0 +7 @@\n+x\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("files = %v, want a.go alone", files)
	}
	for line, want := range map[int]bool{1: true, 2: true, 7: true, 9: false} {
		if files["a.go"].lines[line] != want {
			t.Errorf("line %d touched = %v, want %v", line, !want, want)
		}
	}
}

func TestParseDiffRejectsTruncatedHunks(t *testing.T) {
	if _, err := parseDiff("+++ b/a.go\n@@ -1,3 +1 @@\n-a\n"); err == nil || !strings.Contains(err.Error(), "truncated diff") {
		t.Errorf("err = %v, want a truncated diff", err)
	}
}
