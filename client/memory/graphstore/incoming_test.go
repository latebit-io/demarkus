package graphstore

import (
	"slices"
	"testing"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol"
)

func TestWithIncomingReplacesOnlyWhatTheServerCanList(t *testing.T) {
	const center = "mark://soul.example/adr/0001.md"
	g := graph.New()
	for _, url := range []string{center, "mark://soul.example/gone.md", "mark://soul.example/hub/", "mark://other.example/far.md"} {
		g.AddNode(&graph.Node{URL: url, Title: "held " + url, Status: "ok"})
	}
	g.AddEdge("mark://soul.example/gone.md", center)
	g.AddEdge("mark://soul.example/hub/", center)
	g.AddEdge("mark://other.example/far.md", center)
	g.AddEdge(center, "mark://soul.example/adr/0009.md")
	store := New()
	store.Merge(g, nil)
	store.ObserveDocument("mark://soul.example/adr/", graph.FetchResult{Status: protocol.StatusOK, Directory: true, Metadata: map[string]string{"entries": "1"}, Body: "- [0001.md](0001.md)\n"})

	view := store.WithIncoming(&Incoming{URL: center, Authority: "mark://soul.example", Documents: []LinkingDocument{
		{URL: "mark://soul.example/adr/0002.md", Title: "Two", Links: []protocol.DocLink{{Count: 2, Anchor: "context", Label: "one"}, {Rel: "amends", Count: 1}}},
	}})
	want := []string{"mark://other.example/far.md", "mark://soul.example/adr/", "mark://soul.example/adr/0002.md"}
	if got := view.Backlinks(center); !slices.Equal(slices.Compact(got), want) {
		t.Errorf("backlinks = %v, want %v", got, want)
	}
	page, err := view.Neighborhood(center, NeighborhoodOptions{PageSize: 2})
	if err != nil || page.TotalRows != 4 || page.NextCursor == "" {
		t.Fatalf("page = %+v, %v; want 2 of 4 rows and a cursor", page, err)
	}
	page, err = view.Neighborhood(center, NeighborhoodOptions{PageSize: 2, Cursor: page.NextCursor})
	if err != nil || len(page.Rows) != 2 {
		t.Fatalf("second page = %+v, %v", page, err)
	}
	row := page.Rows[0]
	if row.Node.Title != "Two" || len(row.Edges) != 2 || row.Edges[0].Edge.Count != 2 || row.Edges[0].Edge.Anchor != "context" || row.Edges[1].Edge.Rel != "amends" || row.Edges[0].Source.Observation.Annotation() != "" {
		t.Errorf("listed row = %+v", row)
	}
	if got := store.Backlinks(center); slices.Contains(got, "mark://soul.example/adr/0002.md") || !slices.Contains(got, "mark://soul.example/gone.md") {
		t.Errorf("the client's own graph changed: %v", got)
	}
}

func TestWithIncomingKeepsHeldSourcesPastACutList(t *testing.T) {
	const center = "mark://soul.example/adr/0001.md"
	g := graph.New()
	for _, from := range []string{"mark://soul.example/held.md", "mark://soul.example/listed.md"} {
		g.AddNode(&graph.Node{URL: from, Title: "held", Status: "ok"})
		g.AddEdgeInfo(graph.Edge{From: from, To: center, Rel: "amends"})
	}
	store := New()
	store.Merge(g, nil)
	view := store.WithIncoming(&Incoming{URL: center, Authority: "mark://soul.example", Total: 1500, Documents: []LinkingDocument{
		{URL: "mark://soul.example/listed.md", Title: "Listed", Links: []protocol.DocLink{{Count: 1}}},
	}})
	got := view.BacklinksEnriched(center)
	if len(got) != 2 || got[0].URL != "mark://soul.example/held.md" || got[0].Rel != "amends" || got[1].Title != "Listed" || got[1].Rel != "" {
		t.Errorf("backlinks = %+v, want the held source and the listed one as the server has it", got)
	}
}
