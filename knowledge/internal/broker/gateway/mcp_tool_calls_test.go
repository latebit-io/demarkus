package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/mark3labs/mcp-go/mcp"
)

type toolCallLine struct{ Tool, Client, Outcome string }

func toolCallLines(t *testing.T, logs string) []toolCallLine {
	t.Helper()
	var lines []toolCallLine
	for raw := range strings.Lines(logs) {
		var line struct {
			Msg string
			toolCallLine
		}
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("log line %q: %v", raw, err)
		}
		if line.Msg == "tool call" {
			lines = append(lines, line.toolCallLine)
		}
	}
	return lines
}

func callTool(ctx context.Context, g *Gateway, name string, args map[string]any) mcp.JSONRPCMessage {
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	if err != nil {
		panic(err)
	}
	return g.mcpServer.HandleMessage(ctx, raw)
}

func TestEveryToolCallIsLogged(t *testing.T) {
	d := authWorlds()
	d.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{}, errors.New("dial timeout")
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	logs := captureLogs(g)
	ctx := withAliceClaims(t.Context())
	callTool(ctx, g, "mark_lookup", map[string]any{"query": "secret plans"})
	callTool(ctx, g, "mark_fetch", map[string]any{"url": "mark://team-a/private/salaries.md"})
	callTool(ctx, g, "mark_worlds", nil)

	want := []toolCallLine{{"mark_lookup", "unknown", "ok"}, {"mark_fetch", "unknown", "error"}, {"mark_worlds", "unknown", "ok"}}
	if got := toolCallLines(t, logs.String()); !slices.Equal(got, want) {
		t.Errorf("logged %v, want %v", got, want)
	}
	for raw := range strings.Lines(logs.String()) {
		if strings.Contains(raw, `"msg":"tool call"`) && (strings.Contains(raw, "secret") || strings.Contains(raw, "salaries") || strings.Contains(raw, "alice") || strings.Contains(raw, "team-a")) {
			t.Errorf("a call log line names an argument, world or caller: %s", raw)
		}
	}
}

func TestToolCallLogReportsTheResultStatus(t *testing.T) {
	statuses := map[string]string{
		"/ok.md": protocol.StatusOK, "/gone.md": protocol.StatusNotFound, "/private.md": protocol.StatusNotPermitted,
		"/odd.md": "alice@example.com said no",
	}
	want := map[string]string{"/ok.md": "ok", "/gone.md": "not-found", "/private.md": "not-permitted", "/odd.md": "ok"}
	for path, status := range statuses {
		d := authWorlds()
		d.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: status, Body: "status: hidden\n"}}, nil
		}
		g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
		logs := captureLogs(g)
		callTool(withAliceClaims(t.Context()), g, "mark_fetch", map[string]any{"url": "mark://team-a" + path})
		if got := toolCallLines(t, logs.String()); !slices.Equal(got, []toolCallLine{{"mark_fetch", "unknown", want[path]}}) {
			t.Errorf("a %q answer logged %v, want outcome %s", status, got, want[path])
		}
	}
}

func TestToolCallLogSurvivesAPanic(t *testing.T) {
	g := newGatewayWithDispatcher(t, mcpTestConfig(), authWorlds())
	logs := captureLogs(g)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		handler := g.logToolCall(func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) { panic("boom") })
		if _, err := handler(t.Context(), callToolReq("mark_fetch", nil)); err != nil {
			t.Error(err)
		}
	}()
	if got := toolCallLines(t, logs.String()); !slices.Equal(got, []toolCallLine{{"mark_fetch", "unknown", "error"}}) {
		t.Errorf("logged %v", got)
	}
}

func TestToolCallLogNamesTheClient(t *testing.T) {
	for name, want := range map[string]string{
		"claude-code":                            "claude-code",
		"line\nbreak":                            "unknown",
		strings.Repeat("n", maxAgentBytes) + "n": "unknown",
	} {
		g := newGatewayWithDispatcher(t, mcpTestConfig(), authWorlds())
		logs := captureLogs(g)
		server := httptest.NewServer(g.Routes())
		t.Cleanup(server.Close)
		req := initializeRequest(1)
		req["params"].(map[string]any)["clientInfo"] = map[string]any{"name": name, "version": "1"}
		session := mcpRequest(t, server.URL, "alice-token", "", req).Headers[mcpSessionHeader]
		resp := mcpRequest(t, server.URL, "alice-token", session, map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "mark_worlds"},
		})
		if resp.HTTPStatus != http.StatusOK {
			t.Fatalf("client %q: %d %s", name, resp.HTTPStatus, resp.RawBody)
		}
		if got := toolCallLines(t, logs.String()); !slices.Equal(got, []toolCallLine{{"mark_worlds", want, "ok"}}) {
			t.Errorf("client %q logged %v, want client %q", name, got, want)
		}
	}
}

func TestToolCallLogCountsTenantRefusals(t *testing.T) {
	g := newMemoryGateway(t, brokertest.NewMemoryConfig(), authWorlds())
	logs := captureLogs(g)
	callTool(withAliceClaims(t.Context()), g, "mark_fetch", map[string]any{"url": "mark://bob-w/diary.md"})
	want := []toolCallLine{{"mark_fetch", "unknown", "error"}}
	if got := toolCallLines(t, logs.String()); !slices.Equal(got, want) {
		t.Errorf("logged %v, want %v", got, want)
	}
	for raw := range strings.Lines(logs.String()) {
		if strings.Contains(raw, `"msg":"tool call"`) && strings.Contains(raw, "bob") {
			t.Errorf("the refused world is in the call log: %s", raw)
		}
	}
}

func TestCallOutcomeIsTheStatusWord(t *testing.T) {
	for text, want := range map[string]string{
		"status: applied 1 of 2\n":     "applied",
		"status: not-found\n\nbody":    "not-found",
		"target: mark://root/a.md\n":   "ok",
		"# status: hidden\n":           "ok",
		"status: Alice Example said\n": "ok",
	} {
		if got := callOutcome(mcp.NewToolResultText(text), nil); got != want {
			t.Errorf("%q logs %q, want %q", text, got, want)
		}
	}
	if got := callOutcome(mcp.NewToolResultError("status: partial\n"), nil); got != "error" {
		t.Errorf("a failed call logs %q, want error", got)
	}
}
