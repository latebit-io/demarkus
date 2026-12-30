package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	ambientGit = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_DIFF_OPTS"}
)

type touched struct {
	all   bool
	lines map[int]bool
	edges map[int]bool
	gaps  map[int]bool
}

func (t touched) covers(first, last int, standalone bool) bool {
	if t.all {
		return true
	}
	for line := first; line <= last; line++ {
		if t.lines[line] || standalone && t.edges[line] || line < last && t.gaps[line] {
			return true
		}
	}
	return false
}

type repository struct{ root string }

func openRepo(dir string) (repository, error) {
	root, err := repository{dir}.git("rev-parse", "--show-toplevel")
	return repository{strings.TrimSpace(root)}, err
}

func (r repository) git(args ...string) (string, error) {
	full := append([]string{"-C", r.root, "-c", "core.quotePath=false"}, args...)
	cmd := exec.Command("git", full...) //nolint:gosec // fixed binary, no shell
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains(ambientGit, name)
	})
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
	}
	return string(out), err
}

func (r repository) heads() ([]string, error) {
	_, err := r.git("rev-parse", "--quiet", "--verify", "MERGE_HEAD")
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return []string{"HEAD"}, nil
	}
	return []string{"HEAD", "MERGE_HEAD"}, err
}

func (r repository) mergeBase() (string, error) {
	heads, err := r.heads()
	if err != nil {
		return "", err
	}
	base, failed := "", []error{errors.New("no merge base with main")}
	for _, ref := range []string{"main", "origin/main"} {
		found, err := r.git(append([]string{"merge-base", ref}, heads...)...)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		found = strings.TrimSpace(found)
		if base != "" {
			common, err := r.git("merge-base", base, found)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(common) != base {
				continue
			}
		}
		base = found
	}
	if base == "" {
		return "", errors.Join(failed...)
	}
	return base, nil
}

func (r repository) changedFiles() (map[string]touched, error) {
	base, err := r.mergeBase()
	if err != nil {
		return nil, err
	}
	diff, err := r.git("diff", "-U0", "-M", "-l0", "--inter-hunk-context=0", "--text", "--no-color", "--no-ext-diff",
		"--no-textconv", "--no-relative", "--src-prefix=a/", "--dst-prefix=b/", base)
	if err != nil {
		return nil, err
	}
	files, err := parseDiff(diff)
	if err != nil {
		return nil, err
	}
	untracked, err := r.git("ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	for path := range strings.SplitSeq(untracked, "\x00") {
		if path != "" {
			files[path] = touched{all: true}
		}
	}
	return files, nil
}

func parseDiff(diff string) (map[string]touched, error) {
	files := map[string]touched{}
	var current touched
	lines := strings.Split(diff, "\n")
	for i := 0; i < len(lines); i++ {
		if name, ok := strings.CutPrefix(lines[i], "+++ "); ok {
			path, err := newPath(name)
			if err != nil {
				return nil, err
			}
			current = touched{lines: map[int]bool{}, edges: map[int]bool{}, gaps: map[int]bool{}}
			if path != "" {
				files[path] = current
			}
			continue
		}
		hunk := hunkHeader.FindStringSubmatch(lines[i])
		if hunk == nil {
			continue
		}
		removed, start, added := hunkCount(hunk[1]), hunkCount(hunk[2]), hunkCount(hunk[3])
		if i+removed >= len(lines) {
			return nil, fmt.Errorf("truncated diff at %q", lines[i])
		}
		current.addHunk(lines[i+1:i+1+removed], start, added)
		i += removed
		for skip := added; skip > 0 && i+1 < len(lines); i++ {
			if strings.HasPrefix(lines[i+1], "+") {
				skip--
			}
		}
	}
	return files, nil
}

func (t touched) addHunk(removed []string, start, added int) {
	for line := start; line < start+added; line++ {
		t.lines[line] = true
	}
	removed = slices.DeleteFunc(slices.Clone(removed), func(line string) bool { return directive.MatchString(removedText(line)) })
	if len(removed) == 0 {
		return
	}
	before, after := start-1, start+added
	if added == 0 {
		before, after = start, start+1
		t.gaps[start] = true
	}
	if strings.HasPrefix(removedText(removed[0]), "//") {
		t.edges[before] = true
	}
	if strings.HasPrefix(removedText(removed[len(removed)-1]), "//") {
		t.edges[after] = true
	}
}

func removedText(line string) string { return strings.TrimSpace(strings.TrimPrefix(line, "-")) }

func hunkCount(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return 1
}

func newPath(name string) (string, error) {
	name = strings.TrimSuffix(name, "\t")
	if strings.HasPrefix(name, `"`) {
		unquoted, err := strconv.Unquote(name)
		if err != nil {
			return "", fmt.Errorf("path %s: %w", name, err)
		}
		name = unquoted
	}
	path, _ := strings.CutPrefix(name, "b/")
	if name == "/dev/null" {
		return "", nil
	}
	return path, nil
}
