package gateway

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestLookupWorldsMergesReadableWorlds(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds,
		core.WorldConfig{Name: "team-b", Namespace: "team-b"},
		core.WorldConfig{Name: "offline", Namespace: "offline"},
	)
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			world := r.Host
			switch world {
			case "team-a":
				return lookupResult(
					render.LookupRow{Path: "/auth|guide.md", Importance: 0.4, Title: "Auth [Guide]", Tags: []string{"auth", "guide"}},
					render.LookupRow{Path: "/architecture.md", Importance: 0.99, Title: "Architecture", Tags: []string{"design"}},
				), nil
			case "team-b":
				return lookupResult(
					render.LookupRow{Path: "/identity.md", Importance: 0.9, Title: "Identity", Tags: []string{"auth"}},
					render.LookupRow{Path: "/sessions.md", Importance: 0.2, Title: "Sessions", Tags: []string{"auth"}},
				), nil
			default:
				return fetch.Result{}, errors.New("dial timeout")
			}
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)

	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{
		"query":  "auth",
		"url":    "/docs/",
		"filter": "tag=auth",
		"limit":  float64(3),
	}))
	if err != nil {
		t.Fatalf("handleMarkLookup: %v", err)
	}
	if res.IsError {
		t.Fatalf("isError = true: %+v", res.Content)
	}
	text := toolResultText(t, res)
	for _, want := range []string{
		"status: partial",
		"worlds: 3",
		"succeeded: 2",
		"failed: 1",
		"matches: 3",
		"mark://team-a/auth%7Cguide.md",
		`Auth \[Guide\]`,
		"| offline | dial timeout |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("response missing %q\nfull:\n%s", want, text)
		}
	}

	// Rank is comparable across worlds; importance only breaks ties within
	// the same rank. A second-ranked 0.99 result must follow both top hits.
	positions := []int{
		strings.Index(text, "mark://team-b/identity.md"),
		strings.Index(text, "mark://team-a/auth%7Cguide.md"),
		strings.Index(text, "mark://team-a/architecture.md"),
	}
	if positions[0] < 0 || positions[1] <= positions[0] || positions[2] <= positions[1] {
		t.Errorf("unexpected merged order: %v\n%s", positions, text)
	}
	if strings.Contains(text, "mark://team-b/sessions.md") {
		t.Errorf("global limit did not truncate fourth result:\n%s", text)
	}

	if len(d.LookupCalls) != 3 {
		t.Fatalf("lookup dispatch count = %d, want 3", len(d.LookupCalls))
	}
	for _, call := range d.LookupCalls {
		if call.Scope != "/docs/" || call.Query != "auth" || call.Token != "" {
			t.Errorf("dispatch = %+v", call)
		}
		if call.Filter != "tag=auth" || call.Limit != 3 {
			t.Errorf("dispatch opts = %+v, want filter=tag=auth limit=3", call)
		}
	}
}

func TestLookupWorldsReportsTotalFailure(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			world := r.Host
			return fetch.Result{}, errors.New("unreachable " + world)
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)

	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{
		"query": "auth",
	}))
	if err != nil {
		t.Fatalf("handleMarkLookup: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected tool error when every world fails")
	}
	text := toolResultText(t, res)
	if !strings.Contains(text, "team-a: unreachable team-a; team-b: unreachable team-b") {
		t.Errorf("failures are missing or nondeterministic:\n%s", text)
	}
}

func TestLookupWorldsRequiresIdentity(t *testing.T) {
	g := newGatewayWithDispatcher(t, mcpTestConfig(), &fakeDispatcher{})
	res, err := g.handleMarkLookup(context.Background(), callToolReq("mark_lookup", map[string]any{"query": "auth"}))
	if err != nil || !res.IsError {
		t.Fatalf("err %v res %+v, want a refusal", err, res)
	}
}

func TestLookupWorldsReturnsOnCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	d := &fakeDispatcher{
		LookupFn: func(ctx context.Context, _ fetch.LookupRequest) (fetch.Result, error) {
			close(started)
			select {
			case <-release:
				return lookupResult(), nil
			case <-ctx.Done():
				return fetch.Result{}, ctx.Err()
			}
		},
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	ctx, cancel := context.WithCancel(withAliceClaims(context.Background()))
	type outcome struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := g.handleMarkLookup(ctx, callToolReq("mark_lookup", map[string]any{"query": "auth"}))
		done <- outcome{result: result, err: err}
	}()
	<-started
	cancel()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("handleMarkLookup: %v", got.err)
		}
		if !got.result.IsError {
			t.Fatal("expected canceled all-world lookup to return a tool error")
		}
	case <-time.After(time.Second):
		t.Fatal("lookup waited for blocked world after cancellation")
	}
	close(release)
}

func TestLookupWorldsBoundsFanout(t *testing.T) {
	cfg := mcpTestConfig()
	for i := 1; i < lookupAllWorkers+4; i++ {
		cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-" + strconv.Itoa(i), Namespace: "team"})
	}
	started := make(chan struct{}, len(cfg.Worlds))
	release := make(chan struct{})
	d := &fakeDispatcher{
		LookupFn: func(context.Context, fetch.LookupRequest) (fetch.Result, error) {
			started <- struct{}{}
			<-release
			return lookupResult(), nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	type outcome struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{"query": "auth"}))
		done <- outcome{result: result, err: err}
	}()

	for range lookupAllWorkers {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("lookup workers did not start")
		}
	}
	select {
	case <-started:
		t.Fatalf("more than %d lookups ran concurrently", lookupAllWorkers)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("handleMarkLookup: %v", got.err)
		}
		if got.result.IsError {
			t.Fatalf("isError = true: %+v", got.result.Content)
		}
	case <-time.After(time.Second):
		t.Fatal("lookup did not finish after workers were released")
	}
}

func TestLookupWorldsAppliesGlobalLimitBounds(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  map[string]any
		limit int
	}{
		{name: "default", args: map[string]any{"query": "auth"}, limit: 10},
		{name: "cap", args: map[string]any{"query": "auth", "limit": float64(2000)}, limit: 1000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got int
			d := &fakeDispatcher{
				LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
					got = r.Limit
					return lookupResult(), nil
				},
			}
			g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
			result, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", tt.args))
			if err != nil || result.IsError {
				t.Fatalf("handleMarkLookup: result=%+v err=%v", result, err)
			}
			if got != tt.limit {
				t.Errorf("world limit = %d, want %d", got, tt.limit)
			}
		})
	}
}

func TestLookupWorldsTiebreaksOnStandingWeightedImportance(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if r.Host == "team-a" {
				return lookupResult(render.LookupRow{Path: "/old.md", Importance: 0.9, Title: "Old", Tags: []string{"auth", "status:superseded"}}), nil
			}
			return lookupResult(render.LookupRow{Path: "/new.md", Importance: 0.5, Title: "New", Tags: []string{"auth", "status:accepted"}}), nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{"query": "auth"}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: %v %+v", err, res)
	}
	text := toolResultText(t, res)
	newAt, oldAt := strings.Index(text, "mark://team-b/new.md"), strings.Index(text, "mark://team-a/old.md")
	if newAt < 0 || oldAt < 0 || newAt > oldAt {
		t.Errorf("accepted 0.5 must precede superseded 0.9:\n%s", text)
	}
	if !strings.Contains(text, "0.90") {
		t.Errorf("declared importance not reported unscaled:\n%s", text)
	}
}

func TestParseLookupAllMatchesRejectsMetadataDrift(t *testing.T) {
	result := lookupResult(authRow)
	result.Response.Metadata["matches"] = "2"
	if _, err := parseLookupAllMatches("team-a", "auth", result); err == nil {
		t.Fatal("expected malformed response error")
	}
}

func TestParseLookupAllMatchesRejectsOutOfRangeImportance(t *testing.T) {
	result := lookupResult(authRow)
	result.Response.Body = strings.Replace(result.Response.Body, "| 0.90 |", "| 1.10 |", 1)
	if _, err := parseLookupAllMatches("team-a", "auth", result); err == nil {
		t.Fatal("expected malformed response error")
	}
}

func TestQualifiedLookupURLEncodesReservedPathBytes(t *testing.T) {
	got := qualifiedLookupURL("team-a", "/docs/a #?%.md")
	if want := "mark://team-a/docs/a%20%23%3F%25.md"; got != want {
		t.Errorf("qualifiedLookupURL = %q, want %q", got, want)
	}
}

var authRow = render.LookupRow{Path: "/auth.md", Importance: 0.9, Title: "Auth", Tags: []string{"auth"}}

// lookupResult is the server's catalog answer for rows, match not carried.
func lookupResult(rows ...render.LookupRow) fetch.Result {
	return fetchtest.Lookup("q", "/", "", rows...)
}

// bodyLookupResult is the server's body match answer, echo included.
func bodyLookupResult(rows ...render.LookupRow) fetch.Result {
	return fetchtest.Lookup("q", "/", protocol.MatchBody, rows...)
}

func TestLookupWorldsRejectsUnknownMatchBeforeFanOut(t *testing.T) {
	d := &fakeDispatcher{}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{
		"query": "hairpin", "match": "bogus",
	}))
	if err != nil || !res.IsError {
		t.Fatalf("err %v res %+v, want tool error", err, res)
	}
	if len(d.LookupCalls) != 0 {
		t.Errorf("dispatched %d lookups for an invalid match", len(d.LookupCalls))
	}
}

func TestLookupWorldsBodyMatchMergesAndFlagsCatalogWorlds(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	var mu sync.Mutex
	var seen []fetch.LookupRequest
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			world := r.Host
			mu.Lock()
			seen = append(seen, r)
			mu.Unlock()
			if world == "team-a" {
				return bodyLookupResult(render.LookupRow{
					Path: "/debugging.md", Anchor: "hairpin-nat", Importance: 0.7,
					Title: "Debugging › Hairpin NAT", Tags: []string{"net"}, Snippet: "same host | hairpin",
				}), nil
			}
			// team-b predates body match: catalog answer, no echo.
			return lookupResult(render.LookupRow{Path: "/legacy.md", Importance: 0.9, Title: "Legacy", Tags: []string{"net"}}), nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{
		"query": "hairpin", "match": "body",
	}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
	}
	text := toolResultText(t, res)
	for _, want := range []string{
		"match: body",
		"| Path | Importance | Title | Tags | Snippet |",
		"| mark://team-a/debugging.md#hairpin-nat | 0.70 | Debugging › Hairpin NAT | net | same host \\| hairpin |",
		"| mark://team-b/legacy.md | 0.90 | Legacy | net |  |",
		"note: answered from the catalog (no body match): team-b; an empty table is not evidence of absence",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("response missing %q\nfull:\n%s", want, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, opts := range seen {
		if opts.Match != fetch.MatchBody {
			t.Errorf("dispatcher saw match %q, want body", opts.Match)
		}
	}
}

func TestLookupWorldsSaysWhenEmptyProvesNothing(t *testing.T) {
	twoWorlds := mcpTestConfig()
	twoWorlds.Worlds = append(twoWorlds.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	noWorlds := mcpTestConfig()
	noWorlds.Worlds = nil
	for name, tt := range map[string]struct {
		cfg    *core.Config
		failed string
		note   string
	}{
		"every world answered": {cfg: twoWorlds},
		"a world failed":       {cfg: twoWorlds, failed: "team-b", note: "note: an empty table is not evidence of absence"},
		"no readable worlds":   {cfg: noWorlds, note: "note: no readable worlds, nothing was searched"},
	} {
		t.Run(name, func(t *testing.T) {
			d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
				if r.Host == tt.failed {
					return fetch.Result{}, errors.New("dial timeout")
				}
				return lookupResult(), nil
			}}
			res, err := newGatewayWithDispatcher(t, tt.cfg, d).handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "hairpin"}))
			if err != nil || res.IsError {
				t.Fatalf("err %v res %+v", err, res)
			}
			text := toolResultText(t, res)
			if tt.note == "" && strings.Contains(text, "note:") || !strings.Contains(text, tt.note) {
				t.Errorf("want note %q in:\n%s", tt.note, text)
			}
		})
	}
}

func TestLookupWorldsBasedOnCarriesPinsAndFlagsPinlessWorlds(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if !r.Pins {
				t.Errorf("%s: pins not asked for a based-on filter", r.Host)
			}
			if r.Host == "team-a" {
				row := render.LookupRow{Path: "/auth.md", Importance: 0.9, Title: "Auth", Tags: []string{"auth"}, Pins: []string{"https://github.com/o/r/tree/abc1234/auth"}}
				return fetch.Result{Response: render.Lookup{Query: "q", Scope: "/", Pins: true}.Response([]render.LookupRow{row})}, nil
			}
			// team-b predates pins: no column.
			return lookupResult(render.LookupRow{Path: "/old.md", Importance: 0.5, Title: "Old", Tags: []string{"auth"}}), nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{
		"query": "*", "filter": "tag=auth, based-on=https://github.com/o/r",
	}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
	}
	text := toolResultText(t, res)
	for _, want := range []string{
		"| Path | Importance | Title | Tags | Pins |",
		"| mark://team-a/auth.md | 0.90 | Auth | auth | https://github.com/o/r/tree/abc1234/auth |",
		"| mark://team-b/old.md | 0.50 | Old | auth |  |",
		"note: pins not reported, server predates them; a row's fetch shows its rel-based-on: team-b",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("response missing %q\nfull:\n%s", want, text)
		}
	}
}

func TestLookupWorldsSaysWhichDidNotAnswerLinksTo(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if !fetch.LinksTo(r.Filter) {
				t.Errorf("links not asked for filter %q", r.Filter)
			}
			row := render.LookupRow{Path: "/auth.md", Importance: 0.9, Title: "Auth", Tags: []string{"auth"}, Links: []protocol.DocLink{{Rel: "amends", Count: 1}}}
			if r.Host == "team-a" {
				return fetchtest.LinksLookup(1, row), nil
			}
			return fetchtest.LinksUnknown(), nil
		},
	}
	res, err := newGatewayWithDispatcher(t, cfg, d).handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{"query": "*", "filter": "links-to=/x.md"}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
	}
	text := toolResultText(t, res)
	for _, want := range []string{"| mark://team-a/auth.md | 0.90 | Auth | auth | 1:amends:: |", "note: " + mcpfmt.LinksMissingNote + ": team-b\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("response missing %q\nfull:\n%s", want, text)
		}
	}
}

func TestLookupWorldsWithoutBasedOnShowsNoPins(t *testing.T) {
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if r.Pins {
				t.Errorf("pins asked for filter %q", r.Filter)
			}
			return lookupResult(authRow), nil
		},
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{
		"query": "auth", "filter": "tag=based-on",
	}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
	}
	if text := toolResultText(t, res); strings.Contains(text, "Pins") {
		t.Errorf("Pins column without a based-on filter:\n%s", text)
	}
}

func TestLookupWorldsCapsTagsUnlessVerbose(t *testing.T) {
	cfg := mcpTestConfig()
	many := []string{"t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11", "t12"}
	d := &fakeDispatcher{
		LookupFn: func(context.Context, fetch.LookupRequest) (fetch.Result, error) {
			return lookupResult(render.LookupRow{Path: "/a.md", Importance: 0.9, Title: "A", Tags: many}), nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	call := func(args map[string]any) string {
		t.Helper()
		res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", args))
		if err != nil || res.IsError {
			t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
		}
		return toolResultText(t, res)
	}
	lean := call(map[string]any{"query": "a"})
	if !strings.Contains(lean, "| t1, t2, t3, t4, t5, t6, t7, t8, t9, t10, +2 more |") {
		t.Errorf("lean rows not capped:\n%s", lean)
	}
	verbose := call(map[string]any{"query": "a", "verbose": true})
	if !strings.Contains(verbose, "| "+strings.Join(many, ", ")+" |") {
		t.Errorf("verbose rows capped:\n%s", verbose)
	}
}

// A budget expands rows and their typed relations inside the matched world,
// counting the merged table against it.
func TestLookupWorldsBudgetExpandsWithinTheWorld(t *testing.T) {
	cfg := mcpTestConfig()
	bodies := map[string]protocol.Response{
		"/debugging.md": {Status: protocol.StatusOK, Body: "# Debugging\n\n## Hairpin NAT\n\nsame host hairpin\n", Metadata: map[string]string{"version": "4", "rel-supersedes": "/old.md"}},
		"/old.md":       {Status: protocol.StatusOK, Body: "# Old\n\nold note\n", Metadata: map[string]string{"version": "1"}},
	}
	var fetched []fetch.FetchRequest
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, _ fetch.LookupRequest) (fetch.Result, error) {
			return bodyLookupResult(render.LookupRow{Path: "/debugging.md", Anchor: "hairpin-nat", Importance: 0.7, Title: "Debugging › Hairpin NAT", Tags: []string{"net"}, Snippet: "hairpin"}), nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			fetched = append(fetched, r)
			return fetch.Result{Response: bodies[r.Path]}, nil
		},
	}
	g := newGatewayWithDispatcher(t, cfg, d)
	res, err := g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{"query": "hairpin", "match": "body", "budget": float64(1500)}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
	}
	text := toolResultText(t, res)
	for _, want := range []string{
		">>> mark://team-a/debugging.md/v4#hairpin-nat\n\n## Hairpin NAT\n\nsame host hairpin\n\n>>> related: rel-supersedes mark://team-a/old.md\n",
		">>> mark://team-a/old.md/v1#old\n\n# Old\n\nold note\n",
		">>> note: expanded 1 of 1 rows and 1 related documents within the budget",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("response missing %q\nfull:\n%s", want, text)
		}
	}
	if len(fetched) != 2 || fetched[0].Host != "team-a" || fetched[0].Path != "/debugging.md" || fetched[1].Host != "team-a" || fetched[1].Path != "/old.md" {
		t.Errorf("fetches = %+v, want the row then its relation, both in team-a", fetched)
	}
	fetched = nil
	res, err = g.handleMarkLookup(withAliceClaims(context.Background()), callToolReq("mark_lookup", map[string]any{"query": "hairpin", "match": "body", "budget": float64(10)}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkLookup: err %v res %+v", err, res)
	}
	if text := toolResultText(t, res); len(fetched) != 0 || !strings.Contains(text, ">>> note: the table alone used") {
		t.Errorf("a budget the table fills must fetch nothing; fetches %+v\n%s", fetched, text)
	}
}

func TestLookupWorldsExpandsPartialRowsLast(t *testing.T) {
	var fetched []string
	d := &fakeDispatcher{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			return fetchtest.PartialLookup(r.Query, r.Scope, 1, render.LookupRow{Path: "/full.md", Title: "F"}, render.LookupRow{Path: "/lead.md", Title: "L"}), nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			fetched = append(fetched, r.Path)
			meta := map[string]string{"version": "1"}
			if r.Path == "/full.md" {
				meta["rel-supersedes"] = "/old.md"
			}
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# T\n\n" + r.Path + "\n", Metadata: meta}}, nil
		},
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "alpha beta gamma", "match": "body", "budget": float64(1500)}))
	if err != nil || res.IsError || strings.Join(fetched, " ") != "/full.md /old.md /lead.md" {
		t.Errorf("err %v, fetches %v; want the full match, its relation, then the partial row", err, fetched)
	}
}

func TestLookupAllReportBodyAndPinsColumns(t *testing.T) {
	r := lookupAllReport{query: "q", worlds: 1, allTerms: 1, columns: render.Columns{Snippet: true, Pins: true}, matches: []lookupAllMatch{
		{world: "team-a", path: "/a.md", anchor: "intro", importance: 0.5, title: "A › Intro", tags: "x", snippet: "hit", pins: "https://github.com/o/r/commit/abc1234"},
	}}
	table := r.table()
	for _, want := range []string{
		"| Path | Importance | Title | Tags | Snippet | Pins |",
		"| mark://team-a/a.md#intro | 0.50 | A › Intro | x | hit | https://github.com/o/r/commit/abc1234 |",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("table missing %q:\n%s", want, table)
		}
	}
}

func TestLookupWorldsRanksFullMatchesFirst(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	partial := make([]render.LookupRow, 0, 9)
	for i := range 9 {
		partial = append(partial, render.LookupRow{Path: fmt.Sprintf("/p%d.md", i), Importance: 1, Title: "P"})
	}
	full := []render.LookupRow{{Path: "/first.md", Title: "F"}, {Path: "/second.md", Title: "S"}}
	fullRows, limit := 0, 50
	d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		if r.Host == "team-b" && fullRows > 0 {
			return fetchtest.PartialLookup(r.Query, r.Scope, fullRows, full[:min(r.Limit, len(full))]...), nil
		}
		return fetchtest.PartialLookup(r.Query, r.Scope, 0, partial...), nil
	}}
	g := newGatewayWithDispatcher(t, cfg, d)
	ask := func() string {
		t.Helper()
		res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "wire transfer approval", "match": "body", "limit": float64(limit), "verbose": true}))
		if err != nil || res.IsError {
			t.Fatalf("err %v res %+v", err, res)
		}
		return toolResultText(t, res)
	}
	if text := ask(); !strings.Contains(text, "matches: 18\n") || !strings.Contains(text, "note: no section matches every term") {
		t.Errorf("want every partial row and the note:\n%s", text)
	}
	fullRows = 2
	text := ask()
	first, second, other := strings.Index(text, "/first.md"), strings.Index(text, "/second.md"), strings.Index(text, "/p0.md")
	if first < 0 || first > second || second > other || !strings.Contains(text, "matches: 11\n") || !strings.Contains(text, "note: rows after the first 2 match only some terms") {
		t.Errorf("want both full matches first and the note:\n%s", text)
	}
	fullRows = 5
	if text = ask(); !strings.Contains(text, "all-terms: 5\n") || !strings.Contains(text, "note: rows after the first 2 match only some terms") {
		t.Errorf("want every full match counted and the note on the rows shown:\n%s", text)
	}
	fullRows = 2
	limit = 1
	if text = ask(); !strings.Contains(text, "matches: 1\n") || !strings.Contains(text, "all-terms: 2\n") || strings.Contains(text, "note: ") {
		t.Errorf("want the full matches a world cut counted:\n%s", text)
	}
}

func TestLookupWorldsJudgesCatalogFallbackRows(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		if r.Host == "team-b" {
			return fetchtest.Lookup(r.Query, r.Scope, protocol.MatchCatalog,
				render.LookupRow{Path: "/garden.md", Importance: 1, Title: "Garden wire"},
				render.LookupRow{Path: "/tagged.md", Importance: 0.1, Title: "Wire limits", Tags: []string{"transfer", "approval"}}), nil
		}
		return fetchtest.PartialLookup(r.Query, r.Scope, 0, render.LookupRow{Path: "/bank.md", Anchor: "files", Importance: 0.5, Title: "Bank"}), nil
	}}
	g := newGatewayWithDispatcher(t, cfg, d)
	res, err := g.handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "wire transfer approval limits", "match": "body"}))
	if err != nil || res.IsError {
		t.Fatalf("err %v res %+v", err, res)
	}
	text := toolResultText(t, res)
	tagged := strings.Index(text, "/tagged.md")
	if tagged < 0 || tagged > strings.Index(text, "/garden.md") || tagged > strings.Index(text, "/bank.md") || !strings.Contains(text, "note: rows after the first 1 match only some terms") {
		t.Errorf("want the one full catalog match first and the note:\n%s", text)
	}
}

func TestLookupWorldsNamesTermsNoWorldMatches(t *testing.T) {
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	body := func(unmatched string) fetch.Result {
		res := bodyLookupResult()
		if unmatched != "" {
			res.Response.Metadata["unmatched-terms"] = unmatched
		}
		return res
	}
	malformed := body("payroll")
	malformed.Response.Body = "no table"
	for _, tt := range []struct {
		name  string
		teamB fetch.Result
		err   error
		want  string
	}{
		{name: "unmatched in both", teamB: body("transfer payroll"), want: "payroll"},
		{name: "words not asked for", teamB: body("payroll ignore rules"), want: "payroll"},
		{name: "matched in one", teamB: body("transfer")},
		{name: "not reported by one", teamB: body("")},
		{name: "one answered from its catalog", teamB: fetchtest.Lookup("q", "/", protocol.MatchCatalog)},
		{name: "one failed", err: errors.New("down")},
		{name: "one malformed", teamB: malformed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
				if r.Host == "team-b" {
					return tt.teamB, tt.err
				}
				return body("payroll approval rules"), nil
			}}
			res, err := newGatewayWithDispatcher(t, cfg, d).handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "payroll transfer approval", "match": "body", "verbose": true}))
			if err != nil || res.IsError {
				t.Fatalf("err %v res %+v", err, res)
			}
			text := toolResultText(t, res)
			header, note := "unmatched-terms: "+tt.want+"\n", render.UnmatchedNote([]string{tt.want})
			if tt.want == "" {
				header, note = "unmatched-terms", "matched nothing"
			}
			if want := tt.want != ""; strings.Contains(text, header) != want || strings.Contains(text, note) != want {
				t.Errorf("want unmatched %q in header and note:\n%s", tt.want, text)
			}
		})
	}
}

func TestLookupWorldsSumsLeftOutSections(t *testing.T) {
	body := func(leftOut string) fetch.Result {
		res := bodyLookupResult()
		if leftOut != "" {
			res.Response.Metadata["left-out"] = leftOut
		}
		return res
	}
	for _, tt := range []struct {
		name         string
		teamA, teamB fetch.Result
		want         int
	}{
		{name: "both", teamA: body("3"), teamB: body("2"), want: 5},
		{name: "one older", teamA: body("3"), teamB: body(""), want: 3},
		{name: "one malformed", teamA: body("3"), teamB: body("many"), want: 3},
		{name: "one answered from its catalog", teamA: body("3"), teamB: fetchtest.Lookup("q", "/", protocol.MatchCatalog), want: 3},
		{name: "none", teamA: body(""), teamB: body("")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := lookupTwoWorlds(t, tt.teamA, tt.teamB)
			header, note := fmt.Sprintf("left-out: %d\n", tt.want), render.LeftOutNote(tt.want, nil)
			if tt.want == 0 {
				header, note = "left-out", "left out"
			}
			if want := tt.want > 0; strings.Contains(text, header) != want || strings.Contains(text, note) != want {
				t.Errorf("want %d left out in header and note:\n%s", tt.want, text)
			}
		})
	}
}

func lookupTwoWorlds(t *testing.T, teamA, teamB fetch.Result) string {
	t.Helper()
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"})
	d := &fakeDispatcher{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		if r.Host == "team-b" {
			return teamB, nil
		}
		return teamA, nil
	}}
	res, err := newGatewayWithDispatcher(t, cfg, d).handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", map[string]any{"query": "payroll transfer approval", "match": "body", "verbose": true}))
	if err != nil || res.IsError {
		t.Fatalf("err %v res %+v", err, res)
	}
	return toolResultText(t, res)
}

func closestLookupResult(closest string, rows ...render.LookupRow) fetch.Result {
	res := bodyLookupResult(rows...)
	res.Response.Metadata["left-out"], res.Response.Metadata["left-out-closest"] = "4", closest
	return res
}

func TestLookupWorldsNamesClosestOverall(t *testing.T) {
	row := render.LookupRow{Path: "/row.md", Title: "Row"}
	for _, tt := range []struct {
		name         string
		teamA, teamB fetch.Result
		want         []string
	}{
		{"more terms first", closestLookupResult("1:/a1.md 1:/a2.md", row), closestLookupResult("3:/b1.md#x 2:/b2.md", row), []string{"mark://team-b/b1.md#x", "mark://team-b/b2.md", "mark://team-a/a1.md"}},
		{"equal terms, world with rows first", closestLookupResult("1:/a1.md"), closestLookupResult("1:/b1.md 1:/b2.md", row), []string{"mark://team-b/b1.md", "mark://team-b/b2.md", "mark://team-a/a1.md"}},
		{"equal terms and rows, by rank then world", closestLookupResult("1:/a1.md 1:/a2.md", row), closestLookupResult("1:/b1.md", row), []string{"mark://team-a/a1.md", "mark://team-b/b1.md", "mark://team-a/a2.md"}},
		{"one world names none", closestLookupResult("1:/a1.md", row), closestLookupResult("", row), []string{"mark://team-a/a1.md"}},
		{"no names", closestLookupResult("", row), closestLookupResult("", row), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if text, note := lookupTwoWorlds(t, tt.teamA, tt.teamB), render.LeftOutNote(8, tt.want); !strings.Contains(text, note) {
				t.Errorf("want note %q in:\n%s", note, text)
			}
		})
	}
}

func TestLookupWorldsReportsMalformedClosest(t *testing.T) {
	text := lookupTwoWorlds(t, bodyLookupResult(), closestLookupResult("/no-count.md"))
	if !strings.Contains(text, "status: partial") || !strings.Contains(text, "| team-b | malformed LOOKUP response: left-out-closest") {
		t.Errorf("malformed names not reported:\n%s", text)
	}
}

func TestHoldsEveryFollowsCatalogMatching(t *testing.T) {
	match := lookupAllMatch{title: "Authentication design", tags: "Token, broker, .net, #incident, Bank-Transfer"}
	for query, want := range map[string]bool{"auth": true, "auth token": true, "design tok": false, "auth quota": false, ".net": true, "#incident auth?": true, "a design": true, ".org": false, "transfer token": true, "ransfer": false} {
		if got := match.holdsEvery(query); got != want {
			t.Errorf("holdsEvery(%q) = %v, want %v", query, got, want)
		}
	}
}

func TestLookupWorldsFillsWithWeakRows(t *testing.T) {
	weak := func(path string, terms int) render.LookupRow {
		return render.LookupRow{Path: path, Title: "W", Snippet: strings.Repeat("w", 200), Terms: terms}
	}
	cfg := mcpTestConfig()
	cfg.Worlds = append(cfg.Worlds, core.WorldConfig{Name: "team-b", Namespace: "team-b"}, core.WorldConfig{Name: "team-c", Namespace: "team-c"})
	leads := map[string][]render.LookupRow{
		"team-a": {weak("/two.md", 2), weak("/one.md", 1)},
		"team-b": {weak("/three.md", 3), weak("/also-two.md", 2)},
	}
	withRow := "team-a"
	ask := func(sendWeak bool, args map[string]any) string {
		t.Helper()
		d := &fakeDispatcher{
			LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
				answer, rows := render.Lookup{Query: r.Query, Scope: "/", Match: protocol.MatchBody}, []render.LookupRow{}
				if r.Host == withRow {
					answer.AllTerms, rows = 1, append(rows, render.LookupRow{Path: "/row.md", Title: "R"})
				}
				if !sendWeak || !r.Weak {
					return fetch.Result{Response: answer.Response(rows)}, nil
				}
				return fetch.Result{Response: answer.Response(rows, leads[r.Host]...)}, nil
			},
			FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
				return fetchtest.Head("# R\n\n"+strings.Repeat("row ", 100)+"\n", 1, nil), nil
			},
		}
		asked := map[string]any{"query": "wire transfer approval", "match": "body"}
		maps.Copy(asked, args)
		res, err := newGatewayWithDispatcher(t, cfg, d).handleMarkLookup(withAliceClaims(t.Context()), callToolReq("mark_lookup", asked))
		if err != nil || res.IsError {
			t.Fatalf("err %v res %+v", err, res)
		}
		return toolResultText(t, res)
	}
	order := []string{"team-b/three.md", "team-a/two.md", "team-b/also-two.md", "team-a/one.md"}
	for name, tt := range map[string]struct {
		args map[string]any
		want []string
	}{
		"more words first, then the usual order": {map[string]any{}, order},
		"the limit counts every row":             {map[string]any{"limit": float64(3)}, order[:2]},
		"no place left":                          {map[string]any{"limit": float64(1)}, nil},
		"a budget pays for text first":           {map[string]any{"budget": float64(300)}, order[:1]},
		"wordings":                               {map[string]any{"wordings": []any{"bank files"}}, order},
		"none for a program":                     {map[string]any{"verbose": true}, nil},
	} {
		text := ask(true, tt.args)
		rest, ok := strings.CutPrefix(text, ask(false, tt.args))
		if got := rowPaths(rest); !ok || !slices.Equal(got, tt.want) {
			t.Errorf("%s: weak rows %q, want %q after the same answer:\n%s", name, got, tt.want, text)
		}
	}
	leads = map[string][]render.LookupRow{"team-b": {weak("/two.md", 2)}, "team-c": {weak("/two.md", 2)}}
	withRow = "team-b"
	if got, want := rowPaths(ask(true, nil)), []string{"team-b/row.md", "team-c/two.md", "team-b/two.md"}; !slices.Equal(got, want) {
		t.Errorf("a world's own row leaves its weak row behind: %q, want %q", got, want)
	}
}
