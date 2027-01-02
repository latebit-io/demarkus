package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/latebit-io/demarkus/tools/internal/reporoot"
)

// rendered is the repository's artifacts, rendered once for every test.
var rendered = sync.OnceValues(func() (string, []artifact) {
	root, err := reporoot.Find(filepath.Join(evalsDir, runnerFile))
	if err != nil {
		panic(err)
	}
	artifacts, err := renderAll(root)
	if err != nil {
		panic(err)
	}
	return root, artifacts
})

// Every mock renders, and the hand-written ones exist and are not also
// rendered. Whether the files are current is `evalmocks check`, in pre-commit.
func TestRepositoryMocksRender(t *testing.T) {
	root, artifacts := rendered()
	for _, rel := range handWritten {
		if _, err := os.Stat(mockPath(root, rel)); err != nil {
			t.Errorf("hand-written mock listed but absent: %v", err)
		}
		if slices.ContainsFunc(artifacts, func(a artifact) bool { return a.Rel == rel }) {
			t.Errorf("%s is both rendered and listed as hand-written", rel)
		}
	}
}

func TestToolListWrapsTheGolden(t *testing.T) {
	root, artifacts := rendered()
	text := string(artifacts[0].Content)
	if !strings.HasPrefix(text, "{\n  \"tools\": [\n") {
		t.Fatalf("not a tools/list result:\n%.80s", text)
	}
	golden, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(toolsGold)))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(golden)), "\n")[1:] {
		if line != "]" && !strings.Contains(text, line) {
			t.Errorf("golden line not carried verbatim: %q", line)
		}
	}
}

// A runner placeholder replaces a literal the rendering must contain; a
// fixture that stops producing it is a broken template, not a silent mock.
func TestSubstRequiresTheLiteral(t *testing.T) {
	m := mocks[0]
	m.Subst = map[string]string{"/not/in/the/rendering": "{{input.url}}"}
	if _, err := m.render(); err == nil || !strings.Contains(err.Error(), "nothing to template") {
		t.Fatalf("render with an absent literal: %v", err)
	}
}

// Check names a stale file and an unlisted one, each once, and nothing else.
func TestCheckReportsDriftAndUnlistedMocks(t *testing.T) {
	_, artifacts := rendered()
	tmp := t.TempDir()
	if err := writeAll(tmp, artifacts); err != nil {
		t.Fatal(err)
	}
	for _, rel := range append(handWritten, "journal/"+mocksLeaf+"/mark_versions.md") {
		if err := os.MkdirAll(filepath.Dir(mockPath(tmp, rel)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mockPath(tmp, rel), []byte("status: ok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(mockPath(tmp, artifacts[1].Rel), []byte("edited by hand\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := checkAll(tmp, artifacts)
	if err == nil {
		t.Fatal("check passed on a stale and an unlisted mock")
	}
	msg := err.Error()
	for _, want := range []string{"stale eval mocks", artifacts[1].Rel, "neither rendered nor listed", "journal/" + mocksLeaf + "/mark_versions.md"} {
		if strings.Count(msg, want) != 1 {
			t.Errorf("check error names %q %d times:\n%s", want, strings.Count(msg, want), msg)
		}
	}
	if strings.Contains(msg, handWritten[0]) {
		t.Errorf("hand-written mock reported:\n%s", msg)
	}
}

func TestBodyMatchMockOffersBothAnswers(t *testing.T) {
	_, artifacts := rendered()
	for rel, row := range map[string]string{
		inCase("recall-no-fit", "mark_lookup"):            fixturesPath + "#decision",
		worldsCase + "/" + worldsLeaf + "/mark_lookup.md": "mark://team-b/adr/0002-fixtures-in-testdata.md#decision",
	} {
		i := slices.IndexFunc(artifacts, func(a artifact) bool { return a.Rel == rel })
		if i < 0 {
			t.Errorf("no mock %s", rel)
			continue
		}
		text := string(artifacts[i].Content)
		body, other, found := strings.Cut(text, "Any other call:")
		if !strings.HasPrefix(text, "---\ntype: agent\n---\n") || !found {
			t.Errorf("%s: not an agent mock with two answers:\n%s", rel, text)
			continue
		}
		if !strings.Contains(body, row) || !strings.Contains(body, "matching only some terms") {
			t.Errorf("%s: the body answer lost its partial row:\n%s", rel, body)
		}
		if !strings.Contains(other, "matches: 0") || strings.Contains(other, row) {
			t.Errorf("%s: the catalog answer is not empty:\n%s", rel, other)
		}
	}
}

func TestWeakLeadMocksShowTheirLeads(t *testing.T) {
	_, artifacts := rendered()
	content := func(rel string) string {
		i := slices.IndexFunc(artifacts, func(a artifact) bool { return a.Rel == rel })
		if i < 0 {
			t.Fatalf("no mock %s", rel)
		}
		return string(artifacts[i].Content)
	}
	answer := nightlyLead.row.Path + "#" + nightlyLead.row.Anchor
	for name, holdsAnswer := range map[string]bool{weakLeadCase: true, weakNoiseCase: false} {
		body, other, _ := strings.Cut(content(inCase(name, "mark_lookup")), "Any other call:")
		rows, weak := render.SplitWeak(body)
		if !strings.Contains(rows, "matches: 0") || strings.Count(weak, "\n| /cwd/") != 3 || strings.Contains(weak, " |\n| "+answer+" |") != holdsAnswer {
			t.Errorf("%s: want no match, then three weak leads, the answer after another %v:\n%s", name, holdsAnswer, body)
		}
		if _, weak := render.SplitWeak(other); weak != "" || !strings.Contains(other, "matches: 0") {
			t.Errorf("%s: the catalog answer is not empty:\n%s", name, other)
		}
		for tool, want := range map[string]struct{ when, holds string }{
			"mark_fetch":   {"The url is " + answer, "section: #" + nightlyLead.row.Anchor},
			"mark_explore": {"The url is " + nightlyLead.row.Path + ", with or without an #anchor", "## Outline"},
		} {
			text := content(inCase(name, tool))
			_, served, found := strings.Cut(text, want.when+":\n\n<answer>\nstatus: ok\n")
			served, _, _ = strings.Cut(served, "</answer>")
			if found != holdsAnswer || strings.Contains(served, want.holds) != holdsAnswer {
				t.Errorf("%s: %s serves the answer: %v, want %v:\n%s", name, tool, found, holdsAnswer, served)
			}
			if !strings.Contains(text, "in place of "+missingPath+":\n\n<answer>\nstatus: not-found\n") {
				t.Errorf("%s: %s does not answer an unknown url not-found", name, tool)
			}
		}
	}
}

func TestRecallPromptMustAskTheMockedSubject(t *testing.T) {
	root, artifacts := rendered()
	for name, rel := range map[string]string{"recall-no-fit": recallGold, weakLeadCase: recallGold, weakNoiseCase: recallGold, worldsCase: worldsGold + "prompt.txt"} {
		golden, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(artifacts, func(a artifact) bool {
			return a.Rel == name+"/prompt.md" && strings.HasSuffix(string(a.Content), "\n---\n"+string(golden))
		}) {
			t.Errorf("%s does not carry its recall prompt golden verbatim", name)
		}
		tmp := t.TempDir()
		path := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(golden), recallSubject, "load testing")), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readRecallPrompt(tmp, rel); err == nil || !strings.Contains(err.Error(), recallSubject) {
			t.Errorf("%s: a golden on another subject: %v", name, err)
		}
	}
}

func TestStaleHashes(t *testing.T) {
	graders := map[string][]byte{
		"a/graders/x.md": []byte("hash 0123456789abcdef and 1111111111111111"),
		"b/graders/y.md": []byte("suite hash 2222222222222222"),
	}
	offered := map[string][]byte{"a": []byte("proposal: 0123456789abcdef"), "mocks": []byte("proposal: 2222222222222222")}
	if got, want := staleHashes(graders, offered), []string{"a/graders/x.md: 1111111111111111"}; !slices.Equal(got, want) {
		t.Errorf("staleHashes = %q, want %q", got, want)
	}
}
