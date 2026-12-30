package gateway

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

const exploreTestDoc = `# Hub

The hub links everything together.

## Sections

- [Alpha](/alpha.md)
- [Beta](/docs/beta.md)

## More

See [Alpha](/alpha.md) again (deduped).
`

var exploreTestListing = []string{"alpha.md", "docs/", "hub.md", "notes.md"}

func exploreDispatcher() *fakeDispatcher {
	return &fakeDispatcher{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{
				Status:   protocol.StatusOK,
				Metadata: map[string]string{"version": "2", "modified": "2026-07-05T00:00:00Z", "etag": "xyz"},
				Body:     exploreTestDoc,
			}}, nil
		},
		ListFn: func(context.Context, fetch.ListRequest) (fetch.Result, error) {
			return fetchtest.ListPage("/", "", exploreTestListing...), nil
		},
	}
}

func exploreResultText(t *testing.T, g *Gateway, url string) string {
	t.Helper()
	res, err := g.handleMarkExplore(withAliceClaims(context.Background()), callToolReq("mark_explore", map[string]any{"url": url}))
	if err != nil {
		t.Fatalf("handleMarkExplore: %v", err)
	}
	if res.IsError {
		t.Fatalf("isError = true: %+v", res.Content)
	}
	return toolResultText(t, res)
}

func TestHandleMarkExploreCard(t *testing.T) {
	g := newGatewayWithDispatcher(t, mcpTestConfig(), exploreDispatcher())
	text := exploreResultText(t, g, "mark://team-a/hub.md")

	wants := []string{
		"status: ok",
		"version: 2",
		"size: ",
		"## Outline",
		"- Hub (#hub,",
		"  - Sections (#sections,",
		"## Opening",
		"The hub links everything together.",
		"## Outbound links (2)",
		"- [Alpha](/alpha.md)",
		"## Backlinks (0)",
		"(none recorded; depth on a hub crawls for them)",
		"## Siblings in / (3)",
		"- alpha.md",
		"- docs/",
		"fetch mark://team-a/hub.md#<anchor> for a section",
	}
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("card missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "- hub.md") {
		t.Error("siblings must exclude the document itself")
	}
	// /alpha.md is linked twice in the doc; outbound dedup lists it once.
	if strings.Count(text, "(/alpha.md)") != 1 {
		t.Errorf("outbound links should be deduplicated:\n%s", text)
	}
	if strings.Contains(text, "## Relations") || strings.Contains(text, "[source](") {
		t.Fatalf("default card expanded the relation neighborhood:\n%s", text)
	}
}

func TestHandleMarkExploreBacklinksFromGraphStore(t *testing.T) {
	g := newGatewayWithDispatcher(t, mcpTestConfig(), exploreDispatcher())
	gr := graph.New()
	observation := graph.Observe("mark://team-a/a.md", map[string]string{"version": "2"})
	observation.Complete = true
	gr.AddNode(&graph.Node{URL: "mark://team-a/a.md", Title: "Page A", Status: "ok", Observation: observation})
	gr.AddNode(&graph.Node{URL: "mark://team-a/hub.md", Title: "Hub", Status: "ok"})
	gr.AddEdge("mark://team-a/a.md", "mark://team-a/hub.md")
	g.knowledgeGraph.graphStore.Merge(gr, nil)

	text := exploreResultText(t, g, "mark://team-a/hub.md")
	for _, want := range []string{"## Backlinks (1)", "[Page A](mark://team-a/a.md)", "freshness: fresh"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected backlink %q in card:\n%s", want, text)
		}
	}
}

func TestHandleMarkExploreOrdinaryReadCachesTypedRelations(t *testing.T) {
	d := exploreDispatcher()
	d.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{
			Status:   protocol.StatusOK,
			Metadata: map[string]string{"version": "4", "rel-supersedes": "/old.md"},
			Body:     "# Current\n",
		}}, nil
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	res, err := g.handleMarkExplore(withAliceClaims(context.Background()), callToolReq("mark_explore", map[string]any{
		"url": "mark://team-a/current.md", "direction": "outgoing", "relations": []string{"supersedes"},
	}))
	if err != nil || res.IsError {
		t.Fatalf("handleMarkExplore: err=%v result=%+v", err, res)
	}
	text := toolResultText(t, res)
	for _, want := range []string{"## Relations (1 documents)", "mark://team-a/old.md", "outgoing [supersedes]", "[source](mark://team-a/current.md/v4)"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestHandleMarkExploreSectionCaps(t *testing.T) {
	var body strings.Builder
	body.WriteString("# Big hub\n\n")
	for i := range 15 {
		fmt.Fprintf(&body, "## Section %d\n\n", i)
		fmt.Fprintf(&body, "- [Doc %d](/doc-%d.md)\n\n", i, i)
	}
	d := &fakeDispatcher{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{
				Status:   protocol.StatusOK,
				Metadata: map[string]string{"version": "1"},
				Body:     body.String(),
			}}, nil
		},
		ListFn: func(context.Context, fetch.ListRequest) (fetch.Result, error) {
			return fetchtest.ListPage("/", ""), nil
		},
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	text := exploreResultText(t, g, "mark://team-a/hub.md")

	if !strings.Contains(text, "+6 more headings") {
		t.Errorf("expected heading overflow marker (16 headings, cap 10):\n%s", text)
	}
	if !strings.Contains(text, "+5 more links") {
		t.Errorf("expected link overflow marker (15 links, cap 10):\n%s", text)
	}
}

func TestHandleMarkExploreListFailureDegrades(t *testing.T) {
	d := exploreDispatcher()
	d.ListFn = func(context.Context, fetch.ListRequest) (fetch.Result, error) {
		return fetch.Result{}, fmt.Errorf("boom")
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	text := exploreResultText(t, g, "mark://team-a/hub.md")
	if !strings.Contains(text, "(listing unavailable)") {
		t.Errorf("LIST failure should degrade to a note:\n%s", text)
	}
	if !strings.Contains(text, "## Outline") {
		t.Error("card should still render the rest")
	}
}

func TestHandleMarkExploreInvalidURL(t *testing.T) {
	g := newGatewayWithDispatcher(t, mcpTestConfig(), &fakeDispatcher{})
	res, err := g.handleMarkExplore(withAliceClaims(context.Background()), callToolReq("mark_explore", map[string]any{
		"url": "mark:///no-world.md",
	}))
	if err != nil {
		t.Fatalf("handleMarkExplore: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected tool error for missing world name")
	}
}

func TestHandleMarkExploreConfirmedAbsenceClearsAdjacency(t *testing.T) {
	d := exploreDispatcher()
	d.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{Status: protocol.StatusNotFound, Metadata: map[string]string{"version": "2"}}}, nil
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	world, ok := g.deps.Worlds.Find("team-a")
	if !ok {
		t.Fatal("team-a world missing")
	}
	g.knowledgeGraph.graphStore.ObserveDocument("mark://team-a/missing.md", graph.FetchResult{
		Source: links.NodeURL(world.Address(), "/missing.md"), Status: "ok", Body: "# Old\n\n[target](/target.md)",
		Metadata: map[string]string{"version": "1"},
	})
	res, err := g.handleMarkExplore(withAliceClaims(context.Background()), callToolReq("mark_explore", map[string]any{
		"url": "mark://team-a/missing.md",
	}))
	if err != nil || res.IsError || !strings.Contains(toolResultText(t, res), "status: not-found") {
		t.Fatalf("handleMarkExplore: err=%v result=%+v", err, res)
	}
	if got := g.knowledgeGraph.graphStore.Backlinks("mark://team-a/target.md"); len(got) != 0 {
		t.Fatalf("confirmed absence retained stale adjacency: %v", got)
	}
}

func TestHandleMarkExploreBinaryNotice(t *testing.T) {
	d := exploreDispatcher()
	d.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{
			Status: protocol.StatusOK, Metadata: map[string]string{"version": "1", "etag": "abc"},
			Body: "[false relation](/false.md)\xff",
		}}, nil
	}
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	text := exploreResultText(t, g, "mark://team-a/img.png")
	if !strings.Contains(text, "non-markdown or binary document") {
		t.Errorf("binary body should return the notice, got:\n%s", text)
	}
	if strings.Contains(text, "## Outline") {
		t.Error("binary body must not be run through the outline builder")
	}
	if got := g.knowledgeGraph.graphStore.Backlinks("mark://team-a/false.md"); len(got) != 0 {
		t.Fatalf("binary body cached false relation: %v", got)
	}
}

func TestHandleMarkExploreDefaultSkipsRevalidation(t *testing.T) {
	d := exploreDispatcher()
	g := newGatewayWithDispatcher(t, mcpTestConfig(), d)
	gr := graph.New()
	observation := graph.Observe("mark://team-a/a.md", map[string]string{"version": "2"})
	observation.Complete = true
	observation.ObservedAt = time.Now().Add(-time.Hour)
	observation.AttemptedAt = observation.ObservedAt
	gr.AddNode(&graph.Node{URL: "mark://team-a/a.md", Title: "Page A", Status: "ok", Observation: observation})
	gr.AddNode(&graph.Node{URL: "mark://team-a/hub.md", Title: "Hub", Status: "ok"})
	gr.AddEdge("mark://team-a/a.md", "mark://team-a/hub.md")
	g.knowledgeGraph.graphStore.Merge(gr, nil)

	text := exploreResultText(t, g, "mark://team-a/hub.md")
	if !strings.Contains(text, "## Backlinks (1)") || !strings.Contains(text, "freshness: stale") {
		t.Fatalf("default card must render cached backlinks with their freshness:\n%s", text)
	}
	if strings.Contains(text, "revalidation:") {
		t.Fatalf("default explore must not revalidate sources:\n%s", text)
	}
	d.Lock()
	defer d.Unlock()
	for _, call := range d.FetchCalls {
		if call.Path == "/a.md" {
			t.Fatalf("default explore fetched a backlink source: %+v", d.FetchCalls)
		}
	}
}
