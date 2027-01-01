package gateway

import (
	"context"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/mcpfmt/mcpfmttest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestRecallNoFitGolden(t *testing.T) {
	const (
		subject = "fuzz testing"
		path    = "/adr/0002-fixtures-in-testdata.md"
		url     = "mark://team-b" + path
		body    = "# 0002. Fixtures in testdata\n\nSettles where the parser's test inputs live.\n\n## Decision\n\nParser tests read hand-written inputs from testdata, one file per case, each with the tree it must produce.\n"
	)
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	g := newGatewayWithDispatcher(t, cfg, &fakeDispatcher{
		Published: map[string]fetch.Result{"team-b" + path: fetchtest.Head(body, 2, map[string]string{"tags": "decision,parser,fixtures", "type": "Decision", "importance": "0.8"})},
		ListFn: func(context.Context, fetch.ListRequest) (fetch.Result, error) {
			return fetchtest.ListPage("/adr/", ""), nil
		},
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if r.Host != "team-b" || r.Match != protocol.MatchBody {
				return fetchtest.Lookup(r.Query, r.Scope, r.Match), nil
			}
			return fetchtest.PartialLookup(r.Query, r.Scope, 0, render.LookupRow{
				Path: path, Anchor: "decision", Importance: 0.8, Title: "0002. Fixtures in testdata › Decision", Tags: []string{"decision", "parser", "fixtures"},
				Snippet: "Parser tests read hand-written inputs from testdata, one file per case, each with the tree it must produce.",
			}), nil
		},
	})
	for name, call := range map[string]struct {
		handle func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
		args   map[string]any
	}{
		"lookup":      {g.handleMarkLookup, map[string]any{"query": subject}},
		"lookup-body": {g.handleMarkLookup, map[string]any{"query": subject, "match": "body", "wordings": []any{"random inputs for parser tests", "fuzzer"}}},
		"explore":     {g.handleMarkExplore, map[string]any{"url": url}},
		"fetch":       {g.handleMarkFetch, map[string]any{"url": url + "#decision"}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := call.handle(withAliceClaims(t.Context()), callToolReq(name, call.args))
			if err != nil {
				t.Fatal(err)
			}
			text := toolResultText(t, res)
			if res.IsError {
				t.Fatalf("tool failed: %s", text)
			}
			mcpfmttest.Golden(t, "testdata/recall-no-fit/"+name+".txt", []byte(text))
		})
	}
	prompt := mcpfmttest.PromptText(t, recallPrompt, map[string]string{"subject": subject})
	mcpfmttest.Golden(t, "testdata/recall-no-fit/prompt.txt", []byte(prompt+"\n"))
}
