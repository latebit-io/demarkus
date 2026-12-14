package mcpconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
)

func TestCodexOwnership(t *testing.T) {
	home := registrytest.SetupHome(t)
	const broker = "https://team.example.org"
	const quic = "mark://team.example.org"
	const http = `[{"name":"team","enabled":true,"transport":{"type":"streamable_http","url":"https://team.example.org/mcp","http_headers":{"secret":"sensitive"}}}]`
	stdio := fmt.Sprintf(`[{"name":"team","enabled":true,"transport":{"type":"stdio","command":%q,"args":["mcp-serve","--memory","team"]}}]`, filepath.Join(home, ".demarkus", "bin", "demarkus-plugin"))
	disabled := strings.Replace(http, "true", "false", 1)
	for _, tc := range []struct {
		surface, address, servers string
		join                      bool
		want                      string
	}{
		{"knowledge", "", "[]", true, "unregistered"},
		{"knowledge", "", http, true, ""},
		{"knowledge", broker, "[]", false, "absent"},
		{"knowledge", broker, http, false, "match"},
		{"knowledge", broker, http, true, "match"},
		{"knowledge", broker, disabled, true, ""},
		{"knowledge", broker, disabled, false, "match"},
		{"knowledge", broker, stdio, false, ""},
		{"knowledge", broker, strings.Replace(http, "/mcp", "/mcp-other", 1), false, ""},
		{"knowledge", broker, strings.Replace(http, "team", "TEAM", 1), false, ""},
		{"knowledge", broker, http[:len(http)-1] + "," + http[1:], false, ""},
		{"knowledge", broker, "{}", false, ""},
		{"knowledge", broker, "null", false, ""},
		{"memory", quic, "[]", true, "absent"},
		{"memory", quic, stdio, true, "match"},
		{"memory", quic, strings.Replace(stdio, "--memory", "--other", 1), true, ""},
		{"memory", quic, strings.Replace(stdio, `"args"`, `"env":{"HOME":"sensitive"},"args"`, 1), true, ""},
		{"memory", broker, stdio, true, ""},
		{"memory", broker, http, true, "match"},
		{"memory", broker, disabled, false, ""},
		{"preview", "", http, true, ""},
		{"preview", "", "[]", true, "team"},
	} {
		store := codexTarget{surface: tc.surface, slug: "team", address: tc.address, joining: tc.join}
		got, err := store.check([]byte(tc.servers))
		if got != tc.want || (err == nil) != (tc.want != "") || strings.Contains(fmt.Sprint(err), "sensitive") {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
}

func TestCodexPreflight(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{
		"souls":             "Team_One\tmark://team-one.example.org\t0\t-\nwork\tmark://work.example.org\t1\t/private/token\n",
		"knowledge-systems": "docs\nlegacy\n",
		"knowledge-urls":    "docs\thttps://docs.example.org\n",
	})
	script := `#!/bin/sh
[ "$*" = "mcp list --json" ] || exit 2
printf '%s\n' "$servers"
exit "$status"
`
	if err := os.WriteFile(filepath.Join(home, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home)
	t.Setenv("servers", "[]")
	t.Setenv("status", "0")
	for _, tc := range []struct{ surface, target, expected, want string }{
		{"preview", "api.gw.example.org", "", "example"},
		{"preview", "mark://broker.Team__Two.example.org:6310", "", "team-two"},
		{"preview", "https://mcp.team.example.org/", "", "team"},
		{"preview", "mark://team.example.org#token=sensitive", "", ""},
		{"preview", "docs.example.org", "", ""},
		{"preview", "work.example.org", "", "existing work"},
		{"preview", "work.other.org", "", ""},
		{"preview", "demarkus-memory.example.org", "", ""},
		{"memory", "docs", "", ""},
		{"knowledge", "team-one", "", ""},
		{"knowledge", "docs", "https://docs.example.org", "absent"},
		{"knowledge", "docs", "https://docs.other", ""},
		{"knowledge", "legacy", "", ""},
	} {
		got, err := CodexEndpoint(tc.surface, tc.target, tc.expected)
		if got != tc.want || (err == nil) != (tc.want != "") || strings.Contains(fmt.Sprint(err), "sensitive") {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
	t.Setenv("status", "1")
	if _, err := CodexEndpoint("preview", "team.example.org", ""); err == nil {
		t.Fatal("accepted failed listing")
	}
	t.Setenv("status", "0")
	t.Setenv("servers", `[{"name":"TEAM_two"}]`)
	if _, err := CodexEndpoint("preview", "team-two.example.org", ""); err == nil {
		t.Fatal("accepted normalized collision")
	}
}
