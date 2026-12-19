package gateway

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestPublishCarriesTheSessionAgentAcrossReplicas(t *testing.T) {
	t.Setenv("DEMARKUS_MCP_PLAIN_SESSION_IDS", "1")
	d := &fakeDispatcher{}
	replica := func() string {
		return newTestMCPGatewayWith(t, mcpTestConfig(), &brokertest.FakeVerifier{Claims: brokertest.AliceClaims()}, d).URL
	}
	transition := replica()
	t.Setenv("DEMARKUS_MCP_PLAIN_SESSION_IDS", "")
	first, second := replica(), replica()
	open := func(server, previous, name string) string {
		t.Helper()
		req := initializeRequest(1)
		req["params"].(map[string]any)["clientInfo"] = map[string]any{"name": name, "version": "1"}
		init := mcpRequest(t, server, "alice-token", previous, req)
		if init.HTTPStatus != http.StatusOK || init.Headers[mcpSessionHeader] == "" {
			t.Fatalf("initialize %q: %d %s", name, init.HTTPStatus, init.RawBody)
		}
		return init.Headers[mcpSessionHeader]
	}
	plain := open(transition, "", "legacy")
	if _, err := new(mcpserver.StatelessGeneratingSessionIdManager).Validate(plain); err != nil {
		t.Fatalf("upgrade mode issued an incompatible ID: %v", err)
	}
	codex := open(first, "", "codex-mcp-client")
	cursor := open(first, plain, "Cursor Agent")
	again := open(first, cursor, "new agent")
	unnamed := open(first, again, "")
	if got := parseSession(unnamed); got.name != "" {
		t.Fatalf("unnamed session carried %q", got.name)
	}
	for _, tc := range []struct {
		server, session, path, name string
	}{
		{transition, codex, "/transition.md", "codex-mcp-client"},
		{second, plain, "/plain.md", "unknown"},
		{second, again, "/reopened.md", "new agent"},
		{first, codex, "/here.md", "codex-mcp-client"},
		{second, cursor, "/cursor.md", "Cursor Agent"},
		{second, codex, "/there.md", "codex-mcp-client"},
		{first, codex, "/back.md", "codex-mcp-client"},
	} {
		resp := mcpRequest(t, tc.server, "alice-token", tc.session, map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{"name": "mark_publish", "arguments": map[string]any{
				"url": "mark://team-a" + tc.path, "body": "# Agent\n", "expected_version": 0,
				"metadata": map[string]any{"agent": "other", "user": "other@example.com"},
			}},
		})
		call := d.PublishCall(tc.path)
		if resp.HTTPStatus != http.StatusOK || call == nil {
			t.Fatalf("%s: %d %s", tc.path, resp.HTTPStatus, resp.RawBody)
		}
		if got := call.Metadata; got["agent"] != tc.name || got["user"] != "alice@example.com" {
			t.Errorf("%s: agent %q, user %q, want %q and alice@example.com", tc.path, got["agent"], got["user"], tc.name)
		}
	}
}

func TestSessionAgentRejectsInvalidLabels(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "bad\r\nagent", "\xff", strings.Repeat("x", maxAgentBytes+1)} {
		raw := "session." + base64.RawURLEncoding.EncodeToString([]byte(name))
		if got := parseSession(raw); got.id != raw || got.name != "" {
			t.Errorf("accepted %q: %+v", name, got)
		}
	}
	for _, raw := range []string{"session", "session.?", ".QWdlbnQ"} {
		if got := parseSession(raw); got.id != raw || got.name != "" {
			t.Errorf("changed %q: %+v", raw, got)
		}
	}
}
