package graph

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/latebit-io/demarkus/protocol/links"
)

// mockFetcher returns canned responses keyed by "host/path".
type mockFetcher struct {
	mu    sync.Mutex
	pages map[string]FetchResult
	calls []string // records fetch order for assertions
}

func newMockFetcher() *mockFetcher {
	return &mockFetcher{pages: make(map[string]FetchResult)}
}

func (m *mockFetcher) add(host, path, body string) {
	m.pages[host+path] = FetchResult{Status: "ok", Body: body}
}

func (m *mockFetcher) addWithMeta(host, path, body string, meta map[string]string) {
	m.pages[host+path] = FetchResult{Status: "ok", Body: body, Metadata: meta}
}

func (m *mockFetcher) Fetch(_ context.Context, target links.Target) (FetchResult, error) {
	host, path := target.DialHost(), target.Path
	m.mu.Lock()
	m.calls = append(m.calls, host+path)
	m.mu.Unlock()

	r, ok := m.pages[host+path]
	if !ok {
		return FetchResult{Status: "not-found"}, nil
	}
	return r, nil
}

func TestCrawlSinglePage(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/index.md", "# Home\n\nNo links here.")

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	if g.NodeCount() != 1 {
		t.Fatalf("NodeCount() = %d, want 1", g.NodeCount())
	}
	n := g.GetNode("mark://host/index.md")
	if n == nil {
		t.Fatal("start node not found")
	}
	if n.Title != "Home" {
		t.Errorf("Title = %q, want %q", n.Title, "Home")
	}
	if n.Status != "ok" {
		t.Errorf("Status = %q, want %q", n.Status, "ok")
	}
	if n.Depth != 0 {
		t.Errorf("Depth = %d, want 0", n.Depth)
	}
}

// A slow sibling must not let a longer path claim the depth-boundary node.
func TestCrawlCompetingDepths(t *testing.T) {
	f := &competingFetcher{mockFetcher: newMockFetcher()}
	f.add("host:6309", "/root.md", "[long](/long.md) [short](/short.md)")
	f.add("host:6309", "/long.md", "[middle](/middle.md)")
	f.add("host:6309", "/middle.md", "[join](/join.md)")
	f.add("host:6309", "/short.md", "[join](/join.md)")
	f.add("host:6309", "/join.md", "[leaf](/leaf.md)")
	f.add("host:6309", "/leaf.md", "# Leaf")
	g, err := Crawl(t.Context(), "mark://host/root.md", f, CrawlOptions{MaxDepth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if n := g.GetNode("mark://host/join.md"); n == nil || n.Depth != 2 {
		t.Errorf("join = %+v, want depth 2", n)
	}
	if n := g.GetNode("mark://host/leaf.md"); n == nil || n.Depth != 3 {
		t.Errorf("leaf = %+v, want depth 3", n)
	}
}

type competingFetcher struct{ *mockFetcher }

func (f *competingFetcher) Fetch(ctx context.Context, target links.Target) (FetchResult, error) {
	if target.Path == "/short.md" {
		time.Sleep(50 * time.Millisecond)
	}
	return f.mockFetcher.Fetch(ctx, target)
}

func TestExtractDocumentEdges(t *testing.T) {
	extracted := ExtractDocumentEdges(
		"mark://host:6309/docs/deep/source.md",
		"# Heading Title\n\n## References\n\n[first](sibling.md) [second](sibling.md) [parent](../peer.md) [root](/root.md) [web](https://example.com/doc)\n",
		map[string]string{
			"title":          "Declared Title",
			"rel-related":    "../old.md, mark://foreign:6309/typed.md",
			"rel-depends-on": "/root.md",
		},
	)

	if extracted.BodyLinkCount != 5 {
		t.Errorf("BodyLinkCount = %d, want 5", extracted.BodyLinkCount)
	}
	want := []Edge{
		{From: "mark://host/docs/deep/source.md", To: "mark://host/docs/deep/sibling.md", Label: "first", Anchor: "references", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "mark://host/docs/deep/sibling.md", Label: "second", Anchor: "references", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "mark://host/docs/peer.md", Label: "parent", Anchor: "references", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "mark://host/root.md", Label: "root", Anchor: "references", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "https://example.com/doc", Label: "web", Anchor: "references", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "mark://host/root.md", Rel: "depends-on", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "mark://host/docs/old.md", Rel: "related", Count: 1},
		{From: "mark://host/docs/deep/source.md", To: "mark://foreign/typed.md", Rel: "related", Count: 1},
	}
	if !slices.Equal(extracted.Edges, want) {
		t.Errorf("Edges = %+v, want %+v", extracted.Edges, want)
	}

}

func TestCrawlFollowsLinks(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/index.md", "# Home\n\nGo to [about](about.md).")
	f.add("host:6309", "/about.md", "# About\n\nBack to [home](index.md).")

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	if g.NodeCount() != 2 {
		t.Fatalf("NodeCount() = %d, want 2", g.NodeCount())
	}
	if g.EdgeCount() != 2 {
		t.Fatalf("EdgeCount() = %d, want 2", g.EdgeCount())
	}

	about := g.GetNode("mark://host/about.md")
	if about == nil {
		t.Fatal("about node not found")
	}
	if about.Depth != 1 {
		t.Errorf("about.Depth = %d, want 1", about.Depth)
	}
}

func TestCrawlRespectsDepthLimit(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/a.md", "# A\n\n[b](b.md)")
	f.add("host:6309", "/b.md", "# B\n\n[c](c.md)")
	f.add("host:6309", "/c.md", "# C\n\n[d](d.md)")
	f.add("host:6309", "/d.md", "# D\n\nEnd.")

	g, err := Crawl(context.Background(), "mark://host/a.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	// a(0) -> b(1) -> c(2) -> d would be depth 3, should not be crawled
	if g.GetNode("mark://host/a.md") == nil {
		t.Error("a not found")
	}
	if g.GetNode("mark://host/b.md") == nil {
		t.Error("b not found")
	}
	if g.GetNode("mark://host/c.md") == nil {
		t.Error("c not found")
	}
	// d should not be fetched (depth 3), but it may exist as an unfetched node
	// since c links to it — however c is at depth 2 so its links are NOT followed
	if n := g.GetNode("mark://host/d.md"); n != nil {
		t.Errorf("d should not be discovered, but found with status %q", n.Status)
	}
}

func TestCrawlHandlesNotFound(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/index.md", "# Home\n\n[missing](missing.md)")
	// missing.md is not added, so it returns not-found

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	missing := g.GetNode("mark://host/missing.md")
	if missing == nil {
		t.Fatal("missing node not found in graph")
	}
	if missing.Status != "not-found" {
		t.Errorf("missing.Status = %q, want %q", missing.Status, "not-found")
	}
}

func TestCrawlExternalLinksNotCrawled(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/index.md", "# Home\n\n[ext](https://example.com)")

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	ext := g.GetNode("https://example.com")
	if ext == nil {
		t.Fatal("external node not found in graph")
	}
	if ext.Status != "external" {
		t.Errorf("ext.Status = %q, want %q", ext.Status, "external")
	}
	if g.EdgeCount() != 1 {
		t.Errorf("EdgeCount() = %d, want 1", g.EdgeCount())
	}
}

func TestCrawlCancellation(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/a.md", "# A\n\n[b](b.md)")
	f.add("host:6309", "/b.md", "# B\n\n[c](c.md)")
	f.add("host:6309", "/c.md", "# C")

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	g, err := Crawl(ctx, "mark://host/a.md", f, CrawlOptions{MaxDepth: 2})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrIncomplete) {
		t.Fatalf("Crawl() error = %v, want cancelled incomplete outcome", err)
	}

	if g.NodeCount() != 0 || len(f.calls) != 0 || g.Outcome.Complete {
		t.Fatalf("pre-cancelled crawl did work: %+v", g.Outcome)
	}
}

func TestCrawlOnNodeCallback(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/a.md", "# A\n\n[b](b.md)")
	f.add("host:6309", "/b.md", "# B")

	var mu sync.Mutex
	var discovered []string
	onNode := func(n *Node) {
		mu.Lock()
		discovered = append(discovered, n.URL)
		mu.Unlock()
	}

	g, err := Crawl(context.Background(), "mark://host/a.md", f, CrawlOptions{MaxDepth: 2, OnNode: onNode})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	if len(discovered) != g.NodeCount() {
		t.Errorf("OnNode called %d times, but graph has %d nodes", len(discovered), g.NodeCount())
	}
}

func TestCrawlNoCycles(t *testing.T) {
	f := newMockFetcher()
	// Create a cycle: a -> b -> c -> a
	f.add("host:6309", "/a.md", "# A\n\n[b](b.md)")
	f.add("host:6309", "/b.md", "# B\n\n[c](c.md)")
	f.add("host:6309", "/c.md", "# C\n\n[a](a.md)")

	g, err := Crawl(context.Background(), "mark://host/a.md", f, CrawlOptions{MaxDepth: 10})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	if g.NodeCount() != 3 {
		t.Errorf("NodeCount() = %d, want 3 (should not re-crawl cycle)", g.NodeCount())
	}

	// Edges should be 3: a->b, b->c, c->a
	if g.EdgeCount() != 3 {
		t.Errorf("EdgeCount() = %d, want 3", g.EdgeCount())
	}
}

func findEdge(t *testing.T, g *Graph, from, to, rel string) Edge {
	t.Helper()
	for _, e := range g.GetEdges() {
		if e.From == from && e.To == to && e.Rel == rel {
			return e
		}
	}
	t.Fatalf("edge %s -> %s [%s] not found in %+v", from, to, rel, g.GetEdges())
	return Edge{}
}

func TestCrawlRecordsLabelAndAnchor(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/index.md", "# Home\n\n## Section\n\nSee [About page](about.md).")
	f.add("host:6309", "/about.md", "# About\n")

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	e := findEdge(t, g, "mark://host/index.md", "mark://host/about.md", "")
	if e.Label != "About page" || e.Anchor != "section" || e.Count != 1 {
		t.Errorf("edge = %+v, want Label=About page Anchor=section Count=1", e)
	}
}

func TestCrawlRecordsLinkInsideInlineFormatting(t *testing.T) {
	f := newMockFetcher()
	f.add("host:6309", "/index.md", "# Home\n\n## Section\n\n**[Bold link](about.md)**")
	f.add("host:6309", "/about.md", "# About\n")

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	e := findEdge(t, g, "mark://host/index.md", "mark://host/about.md", "")
	if e.Label != "Bold link" || e.Anchor != "section" {
		t.Errorf("edge = %+v, want Label=Bold link Anchor=section", e)
	}
}

func TestCrawlAggregatesRepeatedLinks(t *testing.T) {
	f := newMockFetcher()
	f.addWithMeta("host:6309", "/docs/index.md", "# Heading Home\n\n[first](about.md) then [second](about.md)", map[string]string{"title": "Declared Home"})
	f.add("host:6309", "/docs/about.md", "# About\n")

	g, err := Crawl(context.Background(), "mark://host:6309/docs/index.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	e := findEdge(t, g, "mark://host/docs/index.md", "mark://host/docs/about.md", "")
	if e.Count != 2 {
		t.Errorf("Count = %d, want 2", e.Count)
	}
	if e.Label != "first" {
		t.Errorf("Label = %q, want first (first label wins)", e.Label)
	}
	if n := g.GetNode("mark://host/docs/index.md"); n.LinkCount != 2 || n.Title != "Heading Home" {
		t.Errorf("node = %+v, want LinkCount 2 and heading title", n)
	}
}

func TestCrawlIngestsRelMetadata(t *testing.T) {
	f := newMockFetcher()
	f.addWithMeta("host:6309", "/adr/0004.md", "# ADR 0004\n", map[string]string{
		"rel-supersedes": "/adr/0002.md, /adr/0003.md",
		"title":          "ADR 0004",
	})
	f.add("host:6309", "/adr/0002.md", "# ADR 0002\n")
	f.add("host:6309", "/adr/0003.md", "# ADR 0003\n")

	g, err := Crawl(context.Background(), "mark://host/adr/0004.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}

	for _, target := range []string{"mark://host/adr/0002.md", "mark://host/adr/0003.md"} {
		e := findEdge(t, g, "mark://host/adr/0004.md", target, "supersedes")
		if e.Count != 1 || e.Label != "" {
			t.Errorf("edge = %+v, want Count=1 empty Label", e)
		}
		n := g.GetNode(target)
		if n == nil || n.Status != "ok" {
			t.Errorf("rel target %s not crawled: %+v", target, n)
		}
	}

	// rel- edges do not count as body links.
	if n := g.GetNode("mark://host/adr/0004.md"); n.LinkCount != 0 {
		t.Errorf("LinkCount = %d, want 0", n.LinkCount)
	}
}

func TestCrawlSkipsMalformedRelRefs(t *testing.T) {
	f := newMockFetcher()
	f.addWithMeta("host:6309", "/doc.md", "# Doc\n", map[string]string{
		"rel-supersedes": " , bad ref with spaces, bad\nnewline",
		"rel-":           "/other.md",
		"rel-self":       "/doc.md",
	})

	g, err := Crawl(context.Background(), "mark://host/doc.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}
	if g.EdgeCount() != 0 {
		t.Errorf("EdgeCount = %d, want 0: %+v", g.EdgeCount(), g.GetEdges())
	}
}

// A rel- target that points back at the document is a self-reference even when
// the caller addressed the document by its dial address, so comparing raw
// strings would emit a bogus self-edge.
func TestRelEdgesSkipsSelfReferenceAcrossURLForms(t *testing.T) {
	for _, docURL := range []string{"mark://host:6309/doc.md", "mark://host/doc.md"} {
		refs := RelEdges(docURL, map[string]string{"rel-supersedes": "/doc.md, /other.md"}).Refs
		if len(refs) != 1 {
			t.Fatalf("RelEdges(%q) = %+v, want only the non-self target", docURL, refs)
		}
		if refs[0].Target != "mark://host/other.md" {
			t.Errorf("target = %q, want mark://host/other.md", refs[0].Target)
		}
	}
}

// A pin names a version of a document; its edge lands on the document.
func TestRelEdgesPinLandsOnTheDocument(t *testing.T) {
	refs := RelEdges("mark://host/notes/a.md", map[string]string{"rel-based-on": "../adr/x.md/v5#rules, /api/v2, mark://other/y.md/v3"}).Refs
	got := make([]string, 0, len(refs))
	for _, ref := range refs {
		got = append(got, ref.Target+"#"+ref.Fragment)
	}
	want := []string{"mark://host/adr/x.md#rules", "mark://host/api/v2#", "mark://other/y.md#"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("targets = %q, want %q", got, want)
	}
}

// A bracketed IPv6 authority carries the default port for dialing and drops it
// for identity, the same as any other host.
func TestCrawlIPv6Identity(t *testing.T) {
	f := newMockFetcher()
	f.add("[::1]:6309", "/doc.md", "# Doc\n\n[Other](/other.md)\n")
	f.add("[::1]:6309", "/other.md", "# Other\n")

	g, err := Crawl(context.Background(), "mark://[::1]/doc.md", f, CrawlOptions{MaxDepth: 2})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}
	n := g.GetNode("mark://[::1]/doc.md")
	if n == nil || n.Status != "ok" {
		t.Fatalf("node = %+v, want an ok node under the identity key", n)
	}
	if g.GetNode("mark://[::1]/other.md") == nil {
		t.Error("linked IPv6 node missing under its identity key")
	}
	for _, e := range g.GetEdges() {
		if strings.Contains(e.From, ":6309") || strings.Contains(e.To, ":6309") {
			t.Errorf("edge %s -> %s kept the dial port", e.From, e.To)
		}
	}
}

// The path classes are protocol's; this pins the URL shapes around them.
func TestIsGeneratedURL(t *testing.T) {
	for _, raw := range []string{"mark://host/graph.md", "mark://host/%67raph.md", "/%67raph.md"} {
		if !IsGeneratedURL(raw) {
			t.Errorf("%q should be generated graph data", raw)
		}
	}
	for _, raw := range []string{"mark://host", "mark://host/", "mark://host/docs/graph.md", "mark://host/100%25.md", "mark://host/%zz.md", "https://example.com/graph.md", "graph.md", ""} {
		if IsGeneratedURL(raw) {
			t.Errorf("%q should not be generated graph data", raw)
		}
	}
}

// Generated graph data is neither read for links nor an edge's target, so a
// crawl never fetches it and never reaches documents only it names.
func TestCrawlLeavesGeneratedGraphDataOut(t *testing.T) {
	const export = "# Document Graph\n\n[home](/index.md) [hidden](/hidden.md)\n"
	f := newMockFetcher()
	f.addWithMeta("host:6309", "/index.md",
		"# Home\n\n[graph](/graph.md) [shard](/graph/shards/a/nodes-000.md) [about](about.md) [web](https://example.com/graph.md)\n",
		map[string]string{"rel-related": "/graph/manifest.md"})
	f.add("host:6309", "/about.md", "# About\n")
	f.add("host:6309", "/graph.md", export)
	f.add("host:6309", "/hidden.md", "# Hidden\n")

	g, err := Crawl(context.Background(), "mark://host/index.md", f, CrawlOptions{MaxDepth: 3})
	if err != nil {
		t.Fatalf("Crawl() error: %v", err)
	}
	if slices.ContainsFunc(f.calls, func(call string) bool { return strings.Contains(call, "/graph") || strings.Contains(call, "/hidden") }) {
		t.Errorf("fetches = %v, want none of generated graph data or what only it names", f.calls)
	}
	if home := g.GetNode("mark://host/index.md"); home == nil || home.LinkCount != 2 {
		t.Errorf("hub = %+v, want 2 counted links", home)
	}
	if g.Outcome.RejectedRels != 1 {
		t.Errorf("RejectedRels = %d, want the relation to the manifest", g.Outcome.RejectedRels)
	}
	if extracted := ExtractDocumentEdges("mark://host/graph.md", export, nil); len(extracted.Edges) != 0 || extracted.BodyLinkCount != 0 {
		t.Errorf("export as a source = %+v, want no edges", extracted)
	}
	// A single store names documents by rooted path (lookup expansion).
	if rel := RelEdges("/doc.md", map[string]string{"rel-related": "/graph/manifest.md, /other.md"}); len(rel.Refs) != 1 || len(rel.Rejected) != 1 {
		t.Errorf("bare-path relations = %+v, want one kept and the manifest rejected", rel)
	}
	calls := len(f.calls)
	if g, err := Crawl(context.Background(), "mark://host/graph.md", f, CrawlOptions{}); err == nil || g != nil || len(f.calls) != calls {
		t.Errorf("crawl from the export = %v, %v after %d fetches, want a refusal before any fetch", g, err, len(f.calls)-calls)
	}
}

func TestHistoricalSourceKeepsIdentityAndResolvesFromDocument(t *testing.T) {
	const raw = "mark://team/docs/notes%20one.md/v2"
	resp := FetchResult{Body: "[Guide](guide.md)", Metadata: map[string]string{"version": "2", "current-version": "4", "rel-uses": "related.md"}}
	doc, err := resp.Resolve(raw)
	if err != nil {
		t.Fatal(err)
	}
	edges := doc.Edges().Edges
	if got := ExtractDocumentEdges(raw, resp.Body, resp.Metadata); !slices.Equal(got.Edges, edges) {
		t.Fatalf("historical extraction disagrees: %+v", got)
	}
	if len(edges) != 2 || edges[0].To != "mark://team/docs/guide.md" || edges[1].To != "mark://team/docs/related.md" {
		t.Fatalf("wrong targets: %+v", edges)
	}
	if edges[0].From != raw || edges[1].From != raw {
		t.Fatal("lost historical source")
	}
	delete(resp.Metadata, "current-version")
	doc, err = resp.Resolve(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Edges().Edges[0].To; got != "mark://team/docs/notes%20one.md/guide.md" {
		t.Fatal("rewrote an ordinary path")
	}
}

func TestDirectoryEdgesUseCanonicalDecodedScope(t *testing.T) {
	r := FetchResult{Directory: true, Body: "[Guide](guide.md)", Metadata: map[string]string{"rel-uses": "notes.md"}}
	for _, alias := range []string{"fixture/%2E/adr//", "fixture/adr%2F", "fixture%2Fadr/", "fixture%2fadr", "fixture/adr/"} {
		raw := "mark://team/" + alias
		doc, err := r.Resolve(raw)
		if err != nil {
			t.Fatal(err)
		}
		got := doc.Edges().Edges
		if len(got) != 2 || got[0].From != raw || got[0].To != "mark://team/fixture/adr/guide.md" || got[1].From != raw || got[1].To != "mark://team/fixture/adr/notes.md" {
			t.Errorf("edges for %s: %+v", raw, got)
		}
		if doc.Node().DirectoryBase != (alias != "fixture/adr/") {
			t.Errorf("incorrect extraction identity for %s", raw)
		}
	}
}

func TestDirectoryRelationRejectsAliasAndSource(t *testing.T) {
	result := FetchResult{Directory: true, Metadata: map[string]string{"rel-uses": "mark://TEAM:6309/fixture#top, mark://team/fixture/, guide.md"}}
	doc, err := result.Resolve("mark://team/fixture")
	if err != nil {
		t.Fatal(err)
	}
	got := doc.Edges()
	if len(got.Edges) != 1 || got.Edges[0].To != "mark://team/fixture/guide.md" || len(got.RejectedRels) != 2 {
		t.Fatalf("unexpected relations: %+v", got)
	}
	for _, rejected := range got.RejectedRels {
		if rejected.Reason != "self reference" {
			t.Fatalf("unexpected rejection: %+v", rejected)
		}
	}
}

func TestCrawlReportsInvalidDirectoryBase(t *testing.T) {
	const raw = "mark://team/../private/"
	f := newMockFetcher()
	f.pages["team:6309/../private/"] = FetchResult{Status: "ok", Directory: true, Body: "[Link](file.md)"}
	g, err := Crawl(t.Context(), raw, f, CrawlOptions{})
	if !errors.Is(err, ErrIncomplete) || g == nil || g.EdgeCount() != 0 {
		t.Fatalf("invalid base was crawled: %v %v", g, err)
	}
	node := g.GetNode(raw)
	if node == nil || node.Status != "error" || node.Observation.Complete || node.Error == "" {
		t.Fatalf("missing address error: %+v", node)
	}
}

func TestCrawlDatesReadsBeforeWaitingForOtherWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fetch := fetchFunc(func(_ context.Context, target links.Target) (FetchResult, error) {
			if target.Path == "/" {
				return FetchResult{Status: "ok", Body: "[fast](/fast) [slow](/slow)"}, nil
			}
			if target.Path == "/slow" {
				time.Sleep(time.Minute)
			}
			return FetchResult{Status: "ok"}, nil
		})
		g, err := Crawl(t.Context(), "mark://host/", fetch, CrawlOptions{MaxDepth: 1, Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		fast := g.GetNode("mark://host/fast").Observation
		slow := g.GetNode("mark://host/slow").Observation
		if slow.ObservedAt.Sub(fast.ObservedAt) != time.Minute || !fast.AttemptedAt.Equal(fast.ObservedAt) {
			t.Fatalf("read times were lost: fast=%+v slow=%+v", fast, slow)
		}
	})
}
