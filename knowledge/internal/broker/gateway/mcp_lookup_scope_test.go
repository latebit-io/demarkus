package gateway

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/mark3labs/mcp-go/mcp"
)

func authWorlds() *fakeDispatcher {
	return &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		return fetchtest.Lookup(r.Query, r.Scope, r.Match, authRow), nil
	}}
}

func searched(d *fakeDispatcher) []string {
	calls := d.Calls().Lookup
	places := make([]string, len(calls))
	for i := range calls {
		places[i] = calls[i].Host + calls[i].Scope
	}
	slices.Sort(places)
	return places
}

func TestLookupURLPicksTheWorlds(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	for _, tt := range []struct {
		name string
		url  any
		want []string
	}{
		{"absent", nil, []string{"team-a/", "team-b/"}},
		{"empty", "", []string{"team-a/", "team-b/"}},
		{"root path", "/", []string{"team-a/", "team-b/"}},
		{"directory", "/my%20docs/", []string{"team-a/my docs/", "team-b/my docs/"}},
		{"one world", "mark://team-b", []string{"team-b/"}},
		{"directory of one world", "mark://team-b/docs/", []string{"team-b/docs/"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := authWorlds()
			g := newGatewayWithDispatcher(t, cfg, d)
			res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "auth", "url": tt.url}))
			if err != nil || res.IsError {
				t.Fatalf("err %v res %+v", err, res)
			}
			if got := searched(d); !slices.Equal(got, tt.want) {
				t.Errorf("searched %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLookupRefusesAMalformedURL(t *testing.T) {
	for raw, want := range map[any]string{
		"//team-a/docs/": "mark://{worldName}/{path}",
		"/docs/?rev=1":   "query parameters are not supported",
		"/docs/#intro":   "fragments are not supported",
		"/docs/a.md":     "is a document",
		"docs/":          "unsupported scheme",
		"/docs/%0A/":     "control characters",
		float64(3):       "url must be a string",
	} {
		d := authWorlds()
		g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
		res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "auth", "url": raw}))
		if err != nil || !res.IsError || !strings.Contains(toolResultText(t, res), want) {
			t.Errorf("url %v: err %v res %+v, want a refusal with %q", raw, err, res, want)
		}
		if got := searched(d); len(got) != 0 {
			t.Errorf("url %v searched %v", raw, got)
		}
	}
}

func TestLookupMissingRootIsAFailure(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		if r.Host == "team-b" {
			return fetchtest.Refused(protocol.StatusNotFound, "/ not found"), nil
		}
		return fetchtest.Lookup(r.Query, r.Scope, r.Match, authRow), nil
	}}
	res, err := newGatewayWithDispatcher(t, cfg, d).handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "auth"}))
	if err != nil || res.IsError {
		t.Fatalf("err %v res %+v", err, res)
	}
	if text := toolResultText(t, res); !strings.Contains(text, "status: partial") || !strings.Contains(text, "| team-b | status not-found") {
		t.Errorf("a world without a root is not reported as failed:\n%s", text)
	}
}

func TestLookupAcrossWorldsWithoutTheDirectory(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"}, core.WorldConfig{Name: "team-c", Namespace: "team-c"})
	for _, tt := range []struct {
		name    string
		lacking []string
		down    string
		want    []string
		isError bool
	}{
		{"some worlds lack it", []string{"team-b", "team-c"}, "", []string{"status: ok", "succeeded: 3", "failed: 0", "matches: 1", "no /docs/ in: team-b, team-c", "unmatched-terms: ghost"}, false},
		{"one lacks it, one is down", []string{"team-b"}, "team-c", []string{"status: partial", "failed: 1", "no /docs/ in: team-b", "| team-c | dial timeout |"}, false},
		{"every world lacks it", []string{"team-a", "team-b", "team-c"}, "", []string{"no readable world has /docs/"}, true},
		{"none answers", []string{"team-a", "team-b"}, "team-c", []string{"lookup failed in all worlds: team-c: dial timeout; no /docs/ in: team-a, team-b"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
				if r.Host == tt.down {
					return fetch.Result{}, errors.New("dial timeout")
				}
				if slices.Contains(tt.lacking, r.Host) {
					return fetchtest.Refused(protocol.StatusNotFound, "/docs/ not found"), nil
				}
				result := fetchtest.PartialLookup(r.Query, r.Scope, 0, authRow)
				result.Response.Metadata["unmatched-terms"] = "ghost"
				return result, nil
			}}
			g := newGatewayWithDispatcher(t, cfg, d)
			res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "auth ghost", "url": "/docs/", "match": "body", "verbose": true}))
			if err != nil || res.IsError != tt.isError {
				t.Fatalf("err %v res %+v", err, res)
			}
			text := toolResultText(t, res)
			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in:\n%s", want, text)
				}
			}
		})
	}
}

func TestMemoryLookupWithoutAWorldStaysHome(t *testing.T) {
	for url, want := range map[string]string{"": "alice-w/", "/plans/": "alice-w/plans/"} {
		d := authWorlds()
		g := newMemoryGateway(t, brokertest.NewMemoryConfig(), d)
		res, err := g.tenantGate(g.handleMarkLookup)(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "auth", "url": url}))
		if err != nil || res.IsError {
			t.Fatalf("url %q: err %v res %+v", url, err, res)
		}
		if got := searched(d); !slices.Equal(got, []string{want}) {
			t.Errorf("url %q searched %v, want %s", url, got, want)
		}
	}
}

func TestMemoryLookupRefusesForeignWorlds(t *testing.T) {
	for _, call := range []mcp.CallToolRequest{
		callToolReq("mark_lookup", map[string]any{"query": "auth", "url": "//bob-w/"}),
		callToolReq("mark_lookup", map[string]any{"query": "auth", "url": "mark://bob-w/"}),
	} {
		d := authWorlds()
		g := newMemoryGateway(t, brokertest.NewMemoryConfig(), d)
		res, err := g.tenantGate(g.toolHandlers()[call.Params.Name])(withAliceClaims(t.Context()), call)
		if err != nil || !res.IsError {
			t.Errorf("%+v: err %v res %+v, want a refusal", call.Params, err, res)
		}
		if got := searched(d); len(got) != 0 {
			t.Errorf("%+v searched %v", call.Params, got)
		}
	}
}
