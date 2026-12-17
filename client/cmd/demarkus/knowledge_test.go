package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
