package graphstore

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/latebit-io/demarkus/client/links"
	"github.com/latebit-io/demarkus/client/memory/graph"
)

const aliasURL = "mark://team/fixture"

func aliasRead(directory bool) graph.FetchResult {
	return graph.FetchResult{
		Status: "ok", Body: "# Fixture\n\n[Journal](journal/#today)\n",
		Metadata:  map[string]string{"version": "3", "etag": "stable", "rel-uses": "guide.md#start"},
		Directory: directory,
	}
}

func checkAliasEdges(t *testing.T, s *Store) {
	t.Helper()
	node := s.GetNode(aliasURL)
	if node == nil || node.Observation.Freshness() != "fresh" {
		t.Fatalf("unexpected observation: %+v", node)
	}
	for _, target := range []string{"/journal/", "/guide.md"} {
		if got := s.Backlinks("mark://team" + target); len(got) != 0 {
			t.Fatalf("legacy edge to %s survived: %v", target, got)
		}
		if got := s.Backlinks(aliasURL + target); !slices.Equal(got, []string{aliasURL}) {
			t.Fatalf("missing corrected edge to %s: %v", target, got)
		}
	}
}

func TestDirectoryBaseReplacesCachedInterpretation(t *testing.T) {
	s := New()
	s.ObserveDocument(aliasURL, aliasRead(false))
	s.ObserveDocument(aliasURL, aliasRead(true))
	checkAliasEdges(t, s)
	s.ObserveDocument(aliasURL, aliasRead(false))
	checkAliasEdges(t, s)
	result, err := s.Neighborhood(aliasURL, NeighborhoodOptions{Direction: NeighborhoodOutgoing})
	if err != nil || len(result.Rows) != 2 {
		t.Fatalf("neighborhood: %+v %v", result, err)
	}
	for i := range result.Rows {
		row := &result.Rows[i]
		if len(row.Edges) != 1 || len(row.Edges[0].Occurrences) != 1 || row.Edges[0].Occurrences[0].To != row.Node.URL {
			t.Fatalf("wrong evidence: %+v", row)
		}
	}
	changed := aliasRead(true)
	changed.Body = "# Fixture\n\n[Elsewhere](later/)"
	s.ObserveDocument(aliasURL, changed)
	if s.GetNode(aliasURL).Observation.Problem != "revision-conflict" || len(s.Backlinks(aliasURL+"/later/")) != 0 {
		t.Fatal("accepted different content for the same directory revision")
	}
}

func TestDirectoryBaseSurvivesIndependentCrawls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	load := func() *Store {
		t.Helper()
		s, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	save := func(s *Store) {
		t.Helper()
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
	}
	legacy := load()
	legacy.ObserveDocument(aliasURL, aliasRead(false))
	save(legacy)
	s := load()
	f := func(context.Context, links.Target) (graph.FetchResult, error) { return aliasRead(true), nil }
	if _, err := s.CrawlAndPersist(t.Context(), aliasURL, f, CrawlOptions{MaxDepth: 0}); err != nil {
		t.Fatal(err)
	}
	s = load()
	checkAliasEdges(t, s)
	if _, ok := s.evidence[aliasURL]; ok {
		t.Fatal("legacy occurrences survived a new base")
	}
	legacy.ObserveDocument(aliasURL, aliasRead(false))
	save(legacy)
	s = load()
	checkAliasEdges(t, s)
	s.ObserveDocument(aliasURL, aliasRead(false))
	save(s)
	checkAliasEdges(t, load())
}

func TestDirectoryBaseDoesNotOverrideAnotherRevision(t *testing.T) {
	for _, field := range []string{"etag", "version"} {
		s := New()
		s.ObserveDocument(aliasURL, aliasRead(false))
		changed := aliasRead(true)
		changed.Metadata[field] = "2"
		s.ObserveDocument(aliasURL, changed)
		if s.GetNode(aliasURL).Observation.Problem == "" || len(s.Backlinks("mark://team/journal/")) != 1 {
			t.Fatalf("directory bypassed mismatched %s", field)
		}
	}
}

func TestDirectoryBaseSupersedesLegacySeed(t *testing.T) {
	seed := New()
	seed.ObserveDocument(aliasURL, aliasRead(false))
	nodes, edges := seed.Snapshot()
	s := New()
	s.ReplaceSeed("team", nodes, edges)
	s.ObserveDocument(aliasURL, aliasRead(true))
	checkAliasEdges(t, s)
}
