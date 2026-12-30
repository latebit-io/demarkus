package marktools_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/render"
)

func listingTools(t *testing.T, answer func() (fetch.Result, error)) (*marktools.Tools, *fetchtest.Client) {
	t.Helper()
	backend := linkedBackend()
	backend.LookupFn = func(context.Context, fetch.LookupRequest) (fetch.Result, error) { return answer() }
	hooks := graphHooks(linkedStore(), new([]string))
	hooks.Resolve = func(_ context.Context, raw string) (marktools.Target, error) {
		return marktools.Target{Host: "host:6309", Path: raw, NodeURL: "mark://host" + strings.ReplaceAll(raw, " ", "%20"), Authority: "mark://host"}, nil
	}
	return newTools(t, backend, hooks), backend
}

func listed(total int, rows ...render.LookupRow) func() (fetch.Result, error) {
	return func() (fetch.Result, error) {
		return fetchtest.LinksLookup(total, rows...), nil
	}
}

func TestExploreShowsTheServersIncomingLinks(t *testing.T) {
	tools, backend := listingTools(t, listed(1, render.LookupRow{Path: "/new one.md", Title: "New", Links: []protocol.DocLink{{Count: 2, Anchor: "why", Label: "C"}, {Rel: "amends", Count: 1}}}))
	card := tools.Explore(t.Context(), exploreArgs("/c.md")).Text
	for _, want := range []string{"incoming: listed by this document's store; from other stores only what was crawled\n## Backlinks (2)\n", `[New](mark://host/new%20one.md) ("C", #why, x2)`} {
		if !strings.Contains(card, want) {
			t.Errorf("card lacks %q:\n%s", want, card)
		}
	}
	relations := tools.Explore(t.Context(), incoming("/c.md")).Text
	if !strings.Contains(relations, "incoming: listed by this document's store; from other stores only what was crawled\n") || !strings.Contains(relations, "incoming [amends]; [source](mark://host/new%20one.md)\n") {
		t.Errorf("relations:\n%s", relations)
	}
	for _, text := range []string{card, relations} {
		if _, section, _ := strings.Cut(text, "incoming: "); strings.Contains(section, "Page A") {
			t.Errorf("a document the server no longer lists is shown:\n%s", section)
		}
	}
	want := fetch.LookupRequest{Host: "host:6309", Scope: "/", Token: "token-for-host:6309", Query: "*", Filter: "links-to=/c.md,links-to=mark://host/c.md", Limit: 1000}
	if len(backend.LookupCalls) != 2 || backend.LookupCalls[0] != want {
		t.Errorf("asked %+v, want %+v", backend.LookupCalls, want)
	}
	tools.Explore(t.Context(), exploreArgs("/a, b.md"))
	if got := backend.LookupCalls[2].Filter; got != "links-to=/a%2C%20b.md,links-to=mark://host/a%2C%20b.md" {
		t.Errorf("filter = %q", got)
	}
}

func TestExploreSaysWhenTheListIsNotTheServers(t *testing.T) {
	answers := map[string]func() (fetch.Result, error){
		"a server without links-to": func() (fetch.Result, error) { return fetchtest.Lookup("*", "/", ""), nil },
		"an index not built yet": func() (fetch.Result, error) {
			return fetchtest.LinksUnknown(), nil
		},
		"a refusal": func() (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusBadRequest}}, nil
		},
		"a failure": func() (fetch.Result, error) { return fetch.Result{}, errors.New("timed out") },
	}
	for name, answer := range answers {
		tools, _ := listingTools(t, answer)
		got := tools.Explore(t.Context(), exploreArgs("/c.md"))
		if got.IsError || !strings.Contains(got.Text, "incoming: from this client's graph, may miss links: ") || !strings.Contains(got.Text, "[Page A](mark://host/a.md)") {
			t.Errorf("%s: the client's own list or its warning is missing:\n%s", name, got.Text)
		}
	}
	tools, _ := listingTools(t, listed(0))
	if got := tools.Explore(t.Context(), exploreArgs("/c.md")).Text; !strings.Contains(got, "## Backlinks (0)\n(none)\n") {
		t.Errorf("a server listing none:\n%s", got)
	}
	tools, _ = listingTools(t, listed(1500, render.LookupRow{Path: "/x.md", Title: "X", Links: []protocol.DocLink{{Count: 1}}}))
	if got := tools.Explore(t.Context(), exploreArgs("/c.md")).Text; !strings.Contains(got, "incoming: first 1 of 1500 documents this document's store lists; ") {
		t.Errorf("a cut list does not say so:\n%s", got)
	}
}

func TestExploreOutgoingAsksForNoIncomingLinks(t *testing.T) {
	tools, backend := listingTools(t, listed(0))
	args := exploreArgs("/c.md")
	args.Relations = &graphstore.NeighborhoodOptions{Direction: graphstore.NeighborhoodOutgoing}
	if got := tools.Explore(t.Context(), args); got.IsError || len(backend.LookupCalls) != 0 {
		t.Errorf("asked %+v", backend.LookupCalls)
	}
}

func TestCurateSplitFindsLinksAnotherClientWrote(t *testing.T) {
	backend := &fetchtest.Client{Published: map[string]fetch.Result{
		"host:6309/plans/big.md": fetchtest.Head(bigBody(), 2, map[string]string{"tags": "plan", "type": "Plan"}),
		"host:6309/other.md":     fetchtest.Head("# Other\n\n[beta](/plans/big.md#beta)\n", 1, nil),
	}}
	backend.LookupFn = func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		if !fetch.LinksTo(r.Filter) {
			return fetchtest.Lookup(r.Query, r.Scope, ""), nil
		}
		return listed(1, render.LookupRow{Path: "/other.md", Title: "Other", Links: []protocol.DocLink{{Count: 1}}})()
	}
	hooks := graphHooks(graphstore.New(), new([]string))
	hooks.Resolve = func(_ context.Context, raw string) (marktools.Target, error) {
		path := strings.TrimPrefix(raw, "mark://host")
		return marktools.Target{Host: "host:6309", Path: path, NodeURL: "mark://host" + path, Authority: "mark://host"}, nil
	}
	got := newTools(t, backend, hooks).Curate(t.Context(), marktools.CurateArgs{URL: "/plans/big.md"}).Text
	if !strings.Contains(got, "other.md") || strings.Contains(got, "no inbound links in the graph store") {
		t.Errorf("the split misses a link into the section it moves:\n%s", got[:min(len(got), 1500)])
	}
}

func TestExploreShowsOtherStoresAsJustReRead(t *testing.T) {
	g := graph.New()
	for _, from := range []string{"mark://other/dropped.md", "mark://other/kept.md"} {
		g.AddNode(&graph.Node{URL: from, Status: "ok"})
		g.AddEdge(from, "mark://host/c.md")
	}
	store := graphstore.New()
	store.Merge(g, nil)
	backend := linkedBackend()
	backend.LookupFn = func(context.Context, fetch.LookupRequest) (fetch.Result, error) { return listed(0)() }
	hooks := graphHooks(store, new([]string))
	hooks.Graph = func(context.Context) (*marktools.GraphScope, error) {
		return &marktools.GraphScope{Store: store, Fetch: func(_ context.Context, target links.Target) (graph.FetchResult, error) {
			body := "# Kept\n\n[c](mark://host/c.md)\n"
			if target.Path == "/dropped.md" {
				body = "# Dropped\n"
			}
			return graph.FetchResult{Status: protocol.StatusOK, Body: body, Metadata: map[string]string{"version": "2"}}, nil
		}}, nil
	}
	got := newTools(t, backend, hooks).Explore(t.Context(), incoming("/c.md")).Text
	if !strings.Contains(got, "## Relations (1 documents)\n- [Kept](mark://other/kept.md)") || strings.Contains(got, "dropped.md") {
		t.Errorf("relations are not what the re-read found:\n%s", got)
	}
}

func TestExploreNamesOneDocumentOneWay(t *testing.T) {
	for _, written := range []string{"/a(b)'s.md", "/a%28b%29%27s.md", "/%61(b)%27s.md"} {
		tools, backend := listingTools(t, listed(1, render.LookupRow{Path: "/a(b)'s.md", Title: "Paren", Links: []protocol.DocLink{{Count: 1}}}))
		backend.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# C\n\n[p](" + written + ")\n"}}, nil
		}
		args := exploreArgs("/c.md")
		args.Relations = &graphstore.NeighborhoodOptions{Direction: "both"}
		if got := tools.Explore(t.Context(), args).Text; !strings.Contains(got, "## Relations (1 documents)\n- [Paren](mark://host"+written+")\n") {
			t.Errorf("%s: the two directions name two documents:\n%s", written, got)
		}
	}
}

func TestExploreGivesUpOnASlowList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := linkedBackend()
		backend.LookupFn = func(ctx context.Context, _ fetch.LookupRequest) (fetch.Result, error) {
			<-ctx.Done()
			return fetch.Result{}, ctx.Err()
		}
		start := time.Now()
		got := newTools(t, backend, graphHooks(linkedStore(), new([]string))).Explore(t.Context(), exploreArgs("/c.md"))
		if waited := time.Since(start); got.IsError || waited > 5*time.Second || !strings.Contains(got.Text, "may miss links: context deadline exceeded") {
			t.Errorf("waited %v:\n%s", waited, got.Text)
		}
	})
}

func TestExploreUnreadDocumentSaysItsLinksMayBePartial(t *testing.T) {
	backend := &fetchtest.Client{FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{}, errors.New("connection refused")
	}}
	got := newTools(t, backend, graphHooks(linkedStore(), new([]string))).Explore(t.Context(), incoming("/c.md"))
	if !strings.Contains(got.Text, "incoming: from this client's graph, may miss links: ") || !strings.Contains(got.Text, "mark://host/a.md") || len(backend.LookupCalls) != 0 {
		t.Errorf("unread document:\n%s", got.Text)
	}
}

func TestCurateAsksAHumanWhileOtherStoresAreUnknown(t *testing.T) {
	backend := &fetchtest.Client{Published: map[string]fetch.Result{
		"host:6309/doc.md": fetchtest.Head(curateDoc, 4, map[string]string{"tags": "a", "description": "What the doc settles for its readers today."}),
	}}
	backend.LookupFn = func(context.Context, fetch.LookupRequest) (fetch.Result, error) { return listed(0)() }
	surface := &clientSurface{DefaultHost: "mark://host:6309", Token: "tok", Store: graphstore.New()}
	got := surface.tools(t, backend).Curate(t.Context(), marktools.CurateArgs{URL: "/doc.md"}).Text
	if !strings.Contains(got, "approval: required\n") || !strings.Contains(got, "note: incoming: listed by this document's store; from other stores only what was crawled\n") {
		t.Errorf("a heading moves with no word on other stores' links:\n%s", got)
	}
}

func TestCurateReportsAHeldSourceOnce(t *testing.T) {
	const source = "/o(the)r's.md"
	link := "[s](/doc.md#step-3-done-2026-10-12)"
	backend := &fetchtest.Client{Published: map[string]fetch.Result{
		"host:6309/doc.md":   fetchtest.Head(curateDoc, 4, map[string]string{"tags": "a", "description": "What the doc settles for its readers today."}),
		"host:6309" + source: fetchtest.Head("# Other\n\n"+link+"\n", 1, nil),
	}}
	backend.LookupFn = func(context.Context, fetch.LookupRequest) (fetch.Result, error) {
		return listed(1, render.LookupRow{Path: source, Title: "Other", Links: []protocol.DocLink{{Count: 1}}})()
	}
	surface := &clientSurface{DefaultHost: "mark://host:6309", Token: "tok", Store: graphstore.New()}
	tools := surface.tools(t, backend)
	surface.Store.ObserveDocument("mark://host:6309"+source, graph.FetchResult{Status: protocol.StatusOK, Body: link})
	got := tools.Curate(t.Context(), marktools.CurateArgs{URL: "/doc.md"}).Text
	if n := strings.Count(got, " -> /doc.md#step-3\n"); n != 1 {
		t.Errorf("%d links to repoint, want 1:\n%s", n, got)
	}
}

func TestCurateAsksAHumanAboutASourceItCannotRead(t *testing.T) {
	backend := &fetchtest.Client{Published: map[string]fetch.Result{
		"host:6309/doc.md": fetchtest.Head(curateDoc, 4, map[string]string{"tags": "a", "description": "What the doc settles for its readers today."}),
	}}
	backend.LookupFn = func(context.Context, fetch.LookupRequest) (fetch.Result, error) { return listed(0)() }
	surface := &clientSurface{DefaultHost: "mark://host:6309", Token: "tok", Store: graphstore.New()}
	tools := surface.tools(t, backend)
	surface.Store.ObserveDocument("mark://host:6309/private.md", graph.FetchResult{Status: protocol.StatusOK, Body: "[s](/doc.md#step-3-done-2026-10-12)"})
	got := tools.Curate(t.Context(), marktools.CurateArgs{URL: "/doc.md"}).Text
	if !strings.Contains(got, "approval: required\n") || !strings.Contains(got, "private.md not read: ") {
		t.Errorf("a linking document the server left out is not mentioned:\n%s", got)
	}
}

func TestLookupSaysWhenLinksToWasNotAnswered(t *testing.T) {
	for name, tt := range map[string]struct {
		answer func() (fetch.Result, error)
		noted  bool
	}{
		"older server": {func() (fetch.Result, error) { return fetchtest.Lookup("*", "/", ""), nil }, true},
		"none":         {listed(0), false},
		"still indexing": {func() (fetch.Result, error) {
			return fetchtest.LinksUnknown(), nil
		}, false},
	} {
		tools, _ := listingTools(t, tt.answer)
		got := tools.Lookup(t.Context(), marktools.LookupArgs{Query: "*", Filter: "tag=x, links-to=/c.md", Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}}).Text
		if strings.Contains(got, mcpfmt.LinksMissingNote) != tt.noted {
			t.Errorf("%s: note = %v, want %v:\n%s", name, !tt.noted, tt.noted, got)
		}
	}
}
