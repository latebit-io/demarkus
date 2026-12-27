package marktools_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/links"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
)

// graphHooks is a surface with one graph store; targets are keyed by identity.
func graphHooks(store *graphstore.Store, seeded *[]string) marktools.Hooks {
	hooks := writingHooks()
	hooks.Resolve = func(_ context.Context, raw string) (marktools.Target, error) {
		return marktools.Target{Host: "host:6309", Path: raw, NodeURL: "mark://host" + raw}, nil
	}
	hooks.Graph = func(context.Context) (*marktools.GraphScope, error) {
		if store == nil {
			return nil, errors.New("graph store not available")
		}
		return &marktools.GraphScope{
			Store: store,
			Fetch: func(_ context.Context, target links.Target) (graph.FetchResult, error) {
				return graph.FetchResult{Status: protocol.StatusOK, Body: linkedBody(target.Path)}, nil
			},
			Seed: func(_ context.Context, target marktools.Target) { *seeded = append(*seeded, target.Host) },
		}, nil
	}
	return hooks
}

// linkedBody is one corpus: /a.md and /b.md link to /c.md.
func linkedBody(path string) string {
	if path == "/a.md" || path == "/b.md" {
		return "# " + path + "\n\n[Page C](/c.md)\n"
	}
	return "# " + path + "\n"
}

func linkedBackend() *fetchtest.Client {
	return &fetchtest.Client{
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: linkedBody(r.Path)}}, nil
		},
		ListFn: hubBackend("a.md", "c.md").ListFn,
	}
}

func linkedStore() *graphstore.Store {
	g := graph.New()
	g.AddNode(&graph.Node{URL: "mark://host/a.md", Title: "Page A", Status: "ok"})
	g.AddNode(&graph.Node{URL: "mark://host/c.md", Title: "Page C", Status: "ok"})
	g.AddEdge("mark://host/a.md", "mark://host/c.md")
	store := graphstore.New()
	store.Merge(g, nil)
	return store
}

func incoming(url string) marktools.ExploreArgs {
	return marktools.ExploreArgs{URL: url, Relations: &graphstore.NeighborhoodOptions{Direction: "incoming"}}
}

func TestExploreAnswersWhoLinksHere(t *testing.T) {
	for name, response := range map[string]protocol.Response{
		"ok":        {Status: protocol.StatusOK},
		"binary":    {Status: protocol.StatusOK, Body: "\x89PNG\x00\xff"},
		"not found": {Status: protocol.StatusNotFound},
		"archived":  {Status: protocol.StatusArchived},
		"refused":   {Status: protocol.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			var seeded []string
			backend := &fetchtest.Client{FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
				return fetch.Result{Response: response}, nil
			}}
			tools := newTools(t, backend, graphHooks(linkedStore(), &seeded))
			got := tools.Explore(t.Context(), incoming("/c.md"))
			if got.IsError || !strings.HasPrefix(got.Text, "status: "+response.Status) || !strings.Contains(got.Text, "mark://host/a.md") {
				t.Errorf("Explore = %+v, want the linking document", got)
			}
		})
	}
}

func TestExploreCrawlsFromTheIdentityAndClampsDepth(t *testing.T) {
	var seeded []string
	store := graphstore.New()
	tools := newTools(t, linkedBackend(), graphHooks(store, &seeded))
	got := tools.Explore(t.Context(), marktools.ExploreArgs{URL: "/a.md", Depth: 99})
	for _, want := range []string{"## Outline\n", "## Crawl\n", "depth: 5; outcome: complete", "## Backlinks (0)\n", "## Siblings"} {
		if got.IsError || !strings.Contains(got.Text, want) {
			t.Fatalf("card missing %q: %+v", want, got)
		}
	}
	if store.GetNode("mark://host/c.md") == nil || len(seeded) != 1 {
		t.Errorf("linked node stored = %v, seeded = %v", store.GetNode("mark://host/c.md") != nil, seeded)
	}
	if plain := tools.Explore(t.Context(), marktools.ExploreArgs{URL: "/a.md"}); strings.Contains(plain.Text, "## Crawl") {
		t.Errorf("crawled without a depth:\n%s", plain.Text)
	}
}

func TestExploreCrawlFillsBacklinks(t *testing.T) {
	var seeded []string
	tools := newTools(t, linkedBackend(), graphHooks(graphstore.New(), &seeded))
	if got := tools.Explore(t.Context(), exploreArgs("/c.md")); !strings.Contains(got.Text, "depth on a hub crawls for them") {
		t.Fatalf("an empty store does not say how to fill it:\n%s", got.Text)
	}
	tools.Explore(t.Context(), marktools.ExploreArgs{URL: "/a.md", Depth: 1})
	if got := tools.Explore(t.Context(), exploreArgs("/c.md")); !strings.Contains(got.Text, "## Backlinks (1)") {
		t.Errorf("the crawl did not record the link:\n%s", got.Text)
	}
}

func TestExploreLaterPagesAreRelationsAlone(t *testing.T) {
	source := graph.New()
	source.AddNode(&graph.Node{URL: "mark://host/c.md", Status: "ok"})
	for _, from := range []string{"mark://host/a.md", "mark://host/b.md"} {
		source.AddNode(&graph.Node{URL: from, Status: "ok"})
		source.AddEdge(from, "mark://host/c.md")
	}
	store := graphstore.New()
	store.Merge(source, nil)
	page, err := store.Neighborhood("mark://host/c.md", graphstore.NeighborhoodOptions{Direction: "both", PageSize: 1})
	if err != nil || page.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	backend := linkedBackend()
	tools := newTools(t, backend, graphHooks(store, new([]string)))
	got := tools.Explore(t.Context(), marktools.ExploreArgs{URL: "/c.md", Depth: 3, Relations: &graphstore.NeighborhoodOptions{Direction: "both", PageSize: 1, Cursor: page.NextCursor}})
	if got.IsError || !strings.HasPrefix(got.Text, "status: ok") || !strings.Contains(got.Text, "## Relations (2 documents)") {
		t.Fatalf("second page = %+v", got)
	}
	if strings.Contains(got.Text, "## Outline") || strings.Contains(got.Text, "## Crawl") || len(backend.ListCalls) != 0 {
		t.Errorf("the card or crawl ran again:\n%s", got.Text)
	}
}

func TestExploreKeepsTheCardWhenTheCrawlFails(t *testing.T) {
	var seeded []string
	tools := newTools(t, linkedBackend(), graphHooks(graphstore.New(), &seeded))
	got := tools.Explore(t.Context(), marktools.ExploreArgs{URL: "/graph/shards/a/1.md", Depth: 1})
	if got.IsError || !strings.Contains(got.Text, "## Outline\n") || !strings.Contains(got.Text, "## Crawl\n(crawl failed: ") {
		t.Errorf("card = %+v", got)
	}
}
