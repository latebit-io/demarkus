package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
)

func TestKnowledgeCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	t.Setenv("DEMARKUS_AUTH", "direct")
	dir := filepath.Join(home, ".demarkus")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{"knowledge-systems": "team\n", "knowledge-urls": "team\thttps://example.org/mcp\n"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args, want string
		fails      bool
	}{
		{"systems", "team\thttps://example.org", false},
		{"systems -json", `[{"slug":"team","origin":"https://example.org"}]`, false},
		{"search -h", "-match catalog|body", false},
		{"search -match similar team identity", "catalog or body", true},
		{"search -match catalog team identity", "login https://example.org", true},
		{"search -match body team identity", "login https://example.org", true},
		{"worlds team", "login https://example.org", true},
		{"fetch team mark://team:6309/doc.md", "without credentials", true},
		{"search -limit 5 team identity", "login https://example.org", true},
		{"publish team mark://team/doc.md", "usage error", true},
		{"list team", "usage error", true},
	} {
		var out, stderr bytes.Buffer
		err := knowledgeCommand(t.Context(), strings.Fields(tc.args), &out, &stderr)
		got := out.String()
		if err != nil {
			got = err.Error()
		}
		if (err != nil) != tc.fails || !strings.Contains(got, tc.want) || strings.Contains(out.String(), "similar") {
			t.Errorf("%s: %q %v", tc.args, got, err)
		}
	}
}

func TestKnowledgeReadFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	t.Setenv("DEMARKUS_AUTH", "direct-only")
	const endpoint = "https://example.org"
	for _, tc := range []struct{ args, want string }{
		{"-knowledge=", "unknown Knowledge system"},
		{"-knowledge " + endpoint, "knowledge login"},
		{"-knowledge " + endpoint + " mark://team/", "knowledge login"},
		{"-knowledge " + endpoint + " -v -X VERSIONS mark://team/a.md", "knowledge login"},
		{"-knowledge " + endpoint + " -X LIST -page-size 2 mark://team/", "knowledge login"},
		{"-knowledge " + endpoint + " -X LIST -page-size 1001 mark://team/", "page-size"},
		{"-knowledge " + endpoint + " -X PUBLISH mark://team/a.md", "read-only"},
		{"-knowledge " + endpoint + " -insecure mark://team/", "-insecure cannot"},
		{"-knowledge " + endpoint + " -auth secret mark://team/", "-auth cannot"},
		{"-knowledge " + endpoint + " -page-size 2 mark://team/", "-page-size cannot"},
		{"-knowledge " + endpoint + " mark://team:6309/a.md", "without credentials"},
		{"-knowledge " + endpoint + " mark://team/a.md#token=secret", "without credentials"},
		{"-knowledge " + endpoint + " mark://team/ mark://other/", "expected one"},
	} {
		fs := flag.NewFlagSet("demarkus", flag.ContinueOnError)
		broker := knowledgeFlag(fs)
		verb := fs.String("X", "FETCH", "")
		size := fs.Int("page-size", 0, "")
		fs.String("auth", "", "")
		fs.Bool("insecure", false, "")
		fs.Bool("v", false, "")
		if err := fs.Parse(strings.Fields(tc.args)); err != nil {
			t.Fatal(err)
		}
		if !broker.selected {
			t.Fatal("explicit -knowledge did not select the gateway")
		}
		_, err := broker.request(t.Context(), *verb, fetch.ListRequest{PageSize: *size})
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "direct-only") {
			t.Errorf("%s: got %v, expected %s", tc.args, err, tc.want)
		}
	}
}

func TestBrowserProfileIsolation(t *testing.T) {
	t.Setenv(knowledge.SystemEnv, "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "one")
	open := func(origin string) *browserProfile {
		t.Helper()
		fs := flag.NewFlagSet("bookmark", flag.ContinueOnError)
		option := knowledgeFlag(fs)
		if origin != "" {
			t.Setenv("DEMARKUS_KNOWLEDGE_URL", origin)
			if err := fs.Parse([]string{"-knowledge", origin}); err != nil {
				t.Fatal(err)
			}
		}
		p, err := option.profile()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	direct := open("")
	if direct.reader != nil || direct.files.Bookmarks != bookmarks.DefaultPath() || direct.files.Graph != graphstore.DefaultPath() {
		t.Fatal("direct browsing lost its own stores")
	}
	first := open("https://first.example")
	second := open("https://second.example")
	if err := second.close(); err != nil {
		t.Fatal(err)
	}
	again := open("https://first.example/mcp")
	if err := again.close(); err != nil {
		t.Fatal(err)
	}
	if first.files != again.files {
		t.Fatal("same login did not reuse browser data")
	}
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "two")
	if err := first.close(); !errors.Is(err, knowledge.ErrLoginChanged) {
		t.Fatalf("login change: %v", err)
	}
	other := open("https://first.example")
	if err := other.close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*browserProfile{direct, second, other} {
		if first.files.Graph == p.files.Graph || first.files.Bookmarks == p.files.Bookmarks {
			t.Fatal("shared stores between origins or accounts")
		}
	}
}

func TestPrivateGraphExportReplacesPublicFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.md")
	if err := writeGraphExport(path, "public graph", false); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeGraphExport(path, "private graph", true); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "private graph" {
		t.Fatalf("export: %q %v", data, err)
	}
}
