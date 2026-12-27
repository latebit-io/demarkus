package gateway

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/mark3labs/mcp-go/mcp"
)

// crawlBody helps tests script doc bodies the graph crawler will
// follow links from. Returns markdown with a title + a list of
// links, matching what the links package extracts.
func crawlBody(title string, dests ...string) string {
	var b strings.Builder
	if title != "" {
		b.WriteString("# " + title + "\n\n")
	}
	for _, d := range dests {
		b.WriteString("- [link](" + d + ")\n")
	}
	return b.String()
}

func whoLinks(url string) mcp.CallToolRequest {
	return callToolReq("mark_explore", map[string]any{"url": url, "direction": "incoming"})
}

func crawlFrom(url string, depth int) mcp.CallToolRequest {
	return callToolReq("mark_explore", map[string]any{"url": url, "depth": float64(depth)})
}

// sharedWorldsConfig serves alice-w and bob-w on the knowledge gateway.
func sharedWorldsConfig() *core.Config {
	cfg := brokertest.NewMemoryConfig()
	for i := range cfg.Worlds {
		cfg.Worlds[i].Profile = core.ProfileKnowledge
	}
	return cfg
}

func TestKnowledgeGraphPreservesCrossWorldSources(t *testing.T) {
	d := seededDispatcher()
	d.Published["bob-w/source.md"] = fetch.Result{Response: protocol.Response{
		Status: protocol.StatusOK, Body: "# Shared source\n[reference](mark://alice-w/index.md)",
	}}
	g := newGatewayWithDispatcher(t, sharedWorldsConfig(), d)
	ctx := withAliceClaims(t.Context())
	res, err := g.handleMarkExplore(ctx, crawlFrom("mark://bob-w/source.md", 2))
	if err != nil || res == nil || res.IsError {
		t.Fatalf("cross-world crawl: err=%v result=%v", err, res)
	}
	for name, req := range graphQueries("mark://alice-w/index.md") {
		res, err := g.handleMarkExplore(ctx, *req)
		if err != nil || res == nil || res.IsError {
			t.Fatalf("%s: err=%v result=%v", name, err, res)
		}
		if text := toolResultText(t, res); !strings.Contains(text, "bob-w/source.md") || !strings.Contains(text, "Shared source") {
			t.Errorf("%s lost authorized cross-world source: %s", name, text)
		}
	}
}

func TestExploreAfterCrawlReturnsLinkedDocs(t *testing.T) {
	cfg := mcpTestConfig()
	d := &fakeDispatcher{
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			path := r.Path
			switch path {
			case "/index.md":
				return fetch.Result{Response: protocol.Response{
					Status: protocol.StatusOK,
					Body:   crawlBody("Index", "/about.md", "/contact.md"),
				}}, nil
			case "/about.md", "/contact.md":
				// Both link back to /index.md — that's the
				// backlink the test asserts on.
				return fetch.Result{Response: protocol.Response{
					Status: protocol.StatusOK,
					Body:   crawlBody(strings.TrimPrefix(path, "/"), "/index.md"),
				}}, nil
			}
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusNotFound}}, nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	ctx := withAliceClaims(context.Background())

	// Populate the ephemeral store.
	if res, err := g.handleMarkExplore(ctx, crawlFrom("mark://team-a/index.md", 2)); err != nil || res.IsError {
		t.Fatalf("crawl: err=%v isError=%v text=%s", err, res.IsError, toolResultText(t, res))
	}

	// Query backlinks for /index.md — should find /about.md
	// and /contact.md.
	res, err := g.handleMarkExplore(ctx, whoLinks("mark://team-a/index.md"))
	if err != nil {
		t.Fatalf("handleMarkExplore: %v", err)
	}
	if res.IsError {
		t.Fatalf("backlinks isError after crawl: %s", toolResultText(t, res))
	}
	text := toolResultText(t, res)
	for _, want := range []string{"about.md", "contact.md", "## Relations (2 documents)"} {
		if !strings.Contains(text, want) {
			t.Errorf("backlinks text missing %q\nfull:\n%s", want, text)
		}
	}
}

// TestEphemeralGraphStoreResetsAcrossGatewayInstances pins the ephemeral
// design: a new Gateway starts with an empty store, as a pod restart does.
func TestEphemeralGraphStoreResetsAcrossGatewayInstances(t *testing.T) {
	cfg := mcpTestConfig()
	d := &fakeDispatcher{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{
				Status: protocol.StatusOK,
				Body:   crawlBody("only", "/other.md"),
			}}, nil
		},
	}

	g1 := newGatewayWithDispatcher(t, cfg, d)
	if res, err := g1.handleMarkExplore(withAliceClaims(context.Background()), crawlFrom("mark://team-a/seed.md", 2)); err != nil || res.IsError {
		t.Fatalf("first crawl: %v %v", err, res.IsError)
	}
	if g1.knowledgeGraph.graphStore.NodeCount() == 0 {
		t.Fatal("first crawl produced an empty graph; cannot exercise the reset property")
	}

	// Fresh gateway — simulates a broker pod restart. Even
	// using the SAME server config, the new Gateway
	// instance must have an empty graph store.
	g2 := newGatewayWithDispatcher(t, cfg, d)
	if got := g2.knowledgeGraph.graphStore.NodeCount(); got != 0 {
		t.Errorf("new gateway's graph store has %d nodes, want 0 (ephemeral semantics broken)", got)
	}

	res, err := g2.handleMarkExplore(withAliceClaims(context.Background()), whoLinks("mark://team-a/seed.md"))
	if err != nil || res.IsError {
		t.Fatalf("second-gateway backlinks: %v %v", err, res.IsError)
	}
	if !strings.Contains(toolResultText(t, res), "## Relations (0 documents)") {
		t.Errorf("expected no relations after restart; got:\n%s", toolResultText(t, res))
	}
}

func TestMCPGatewayExploreCrawlEndToEnd(t *testing.T) {
	cfg := mcpTestConfig()
	d := &fakeDispatcher{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{
				Status: protocol.StatusOK,
				Body:   crawlBody("seed", "/other.md"),
			}}, nil
		},
	}
	ts := newTestMCPGatewayWith(t, cfg, &brokertest.FakeVerifier{Claims: brokertest.AliceClaims()}, d)

	initR := mcpRequest(t, ts.URL, "alice-token", "", initializeRequest(1))
	if initR.HTTPStatus != http.StatusOK {
		t.Fatalf("initialize: status = %d", initR.HTTPStatus)
	}
	sessionID := initR.Headers[mcpSessionHeader]
	if sessionID == "" {
		t.Fatalf("initialize response missing %s header — session negotiation regressed", mcpSessionHeader)
	}

	resp := mcpRequest(t, ts.URL, "alice-token", sessionID, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "mark_explore",
			"arguments": map[string]any{
				"url":   "mark://team-a/seed.md",
				"depth": 1,
			},
		},
	})
	if resp.HTTPStatus != http.StatusOK {
		t.Fatalf("tools/call: status = %d, body = %s", resp.HTTPStatus, resp.RawBody)
	}
	if resp.Error != nil {
		t.Fatalf("tools/call JSON-RPC error: %+v", resp.Error)
	}
	isErr, _ := resp.Result["isError"].(bool)
	if isErr {
		t.Fatalf("tools/call isError = true: %+v", resp.Result)
	}
	contents, _ := resp.Result["content"].([]any)
	if len(contents) == 0 {
		t.Fatalf("content empty")
	}
	first, _ := contents[0].(map[string]any)
	text, _ := first["text"].(string)
	if !strings.Contains(text, "Crawled") {
		t.Errorf("end-to-end graph output missing 'Crawled' header; got:\n%s", text)
	}
}
