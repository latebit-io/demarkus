package mcpconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		{"knowledge", broker + "/", http, false, "match"},
		{"knowledge", broker + "//", http, true, "match"},
		{"knowledge", broker + "/", strings.Replace(http, "/mcp", "//mcp", 1), false, ""},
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
		servers, err := decodeServers([]byte(tc.servers))
		var got string
		if err == nil {
			got, err = store.check(servers)
		}
		if got != tc.want || (err == nil) != (tc.want != "") || strings.Contains(fmt.Sprint(err), "sensitive") {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
}

func stubCodex(t *testing.T, home string) {
	t.Helper()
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
}

func TestCodexPreflight(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{
		"souls":             "Team_One\tmark://team-one.example.org\t0\t-\nwork\tmark://work.example.org\t1\t/private/token\n",
		"knowledge-systems": "docs\nlegacy\n",
		"knowledge-urls":    "docs\thttps://docs.example.org/\n",
	})
	stubCodex(t, home)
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

func TestCodexSessionRefusesAnotherStoresPin(t *testing.T) {
	for _, c := range []struct{ pinned, file, added, server string }{
		{"team-", "souls", "team-\thttps://a.example\t0\t-\nteam\thttps://b.example\t0\t-\n", "team"},
		{"team.kb", "knowledge-systems", "team_kb\n", "team_kb"},
	} {
		home := registrytest.SetupHomeWith(t, map[string]string{"souls": c.pinned + "\thttps://a.example\t0\t-\n"})
		stubCodex(t, home)
		t.Setenv("servers", "[]")
		if err := PinCodexEndpoints("first"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".demarkus", c.file), []byte(c.added), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := VerifyCodexEndpoint("first", c.server, true); err == nil || !strings.Contains(err.Error(), "not registered at session start") {
			t.Errorf("%s with %s pinned: %v", c.server, c.pinned, err)
		}
	}
}

func TestCodexSessionReusedName(t *testing.T) {
	home := registrytest.SetupHome(t)
	stubCodex(t, home)
	setHost := func(host string) {
		t.Helper()
		row := "team-one\thttps://" + host + "\t0\t-\n"
		if err := os.WriteFile(filepath.Join(home, ".demarkus", "souls"), []byte(row), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("servers", fmt.Sprintf(`[{"name":"team-one","enabled":true,"transport":{"type":"streamable_http","url":"https://%s/mcp","http_headers":{"key":"sensitive"}}}]`, host))
	}
	setHost("old.example.org")
	if err := PinCodexEndpoints("first"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCodexEndpoint("first", "team_one", true); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCodexEndpoint("unknown", "team-one", true); err == nil {
		t.Fatal("unverified session allowed")
	}
	file, err := sessionPath("first")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(data), "sensitive") || strings.Contains(string(data), "example.org") {
		t.Fatalf("session data: %s, %v", data, err)
	}
	t.Setenv("servers", "[]")
	if err := VerifyCodexEndpoint("first", "team-one", true); err == nil {
		t.Fatal("detached endpoint allowed")
	}
	setHost("new.example.org")
	if err := PinCodexEndpoints("first"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCodexEndpoint("first", "team-one", true); err == nil {
		t.Fatal("reused name allowed in old session")
	}
	if err := VerifyCodexEndpoint("first", "unrelated", false); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(file, then, then); err != nil {
		t.Fatal(err)
	}
	if err := PinCodexEndpoints("second"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("expired session remains: %v", err)
	}
	if err := VerifyCodexEndpoint("second", "team-one", true); err != nil {
		t.Fatal(err)
	}
}

func TestCodexSessionBrokerDetach(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{
		"knowledge-systems": "docs\n",
		"knowledge-urls":    "docs\thttps://docs.example.org/\n",
	})
	stubCodex(t, home)
	const servers = `[{"name":"docs","enabled":true,"transport":{"type":"streamable_http","url":"https://docs.example.org/mcp"}}]`
	t.Setenv("servers", servers)
	t.Setenv("status", "1")
	if err := PinCodexEndpoints("failed"); err == nil {
		t.Fatal("failed listing accepted")
	}
	t.Setenv("status", "0")
	if err := PinCodexEndpoints("active"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCodexEndpoint("active", "docs", true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("servers", "[]")
	if err := VerifyCodexEndpoint("active", "docs", true); err == nil {
		t.Fatal("detached broker allowed")
	}
	t.Setenv("servers", strings.Replace(servers, "docs.example", "docs.other", 1))
	if err := os.WriteFile(filepath.Join(home, ".demarkus", "knowledge-urls"), []byte("docs\thttps://docs.other.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCodexEndpoint("active", "docs", true); err == nil {
		t.Fatal("replaced broker allowed")
	}
	if err := os.WriteFile(filepath.Join(home, ".demarkus", "knowledge-systems"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{"failed", "active"} {
		if err := VerifyCodexEndpoint(session, "docs", false); err == nil {
			t.Fatalf("%s session allowed removed broker", session)
		}
	}
}
