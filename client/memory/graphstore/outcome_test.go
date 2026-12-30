package graphstore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol/links"
)

func TestCrawlPersistsPartialObservationsWithoutReplacingSource(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	const root = "mark://host/root.md"
	const oldTarget = "mark://host/old.md"
	old := graph.New()
	old.AddNode(&graph.Node{URL: root, Title: "Last good", Status: "ok"})
	old.AddEdgeInfo(graph.Edge{From: root, To: oldTarget, Count: 5})
	s.Merge(old, map[string]string{root: "old-etag"})
	var body strings.Builder
	body.WriteString("[old](/old.md) [new](/new.md)\n")
	for i := range 100 {
		fmt.Fprintf(&body, "[child](/child-%d.md)\n", i)
	}
	f := func(context.Context, links.Target) (graph.FetchResult, error) {
		return graph.FetchResult{Status: "ok", Body: body.String(), Metadata: map[string]string{"etag": "new-etag"}}, nil
	}
	g, err := s.CrawlAndPersist(t.Context(), root, f, CrawlOptions{MaxDepth: 0, MaxOutputBytes: 1024})
	if !errors.Is(err, graph.ErrIncomplete) || g.EdgeCount() == 0 {
		t.Fatalf("partial crawl = %v", err)
	}
	restored, err := Load(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if n := restored.GetNode(root); n == nil || n.Title != "Last good" || n.Etag != "old-etag" {
		t.Fatalf("partial source replaced last good: %+v", n)
	}
	if edges := restored.BacklinksEnriched(oldTarget); len(edges) != 1 || edges[0].Count != 5 {
		t.Fatalf("partial count replaced last good: %+v", edges)
	}
	if len(restored.Backlinks("mark://host/new.md")) != 1 {
		t.Fatal("valid new boundary edge was lost")
	}
}

func TestFailedStatusDoesNotEraseSeed(t *testing.T) {
	for _, status := range []string{"unauthorized", "server-error", "rate-limited", "partial"} {
		t.Run(status, func(t *testing.T) {
			s := New()
			s.ReplaceSeed("host", []StoredNode{{URL: "mark://host/root.md", Status: "ok", Title: "Seed"}}, []StoredEdge{{From: "mark://host/root.md", To: "mark://host/child.md"}})
			g := graph.New()
			g.AddNode(&graph.Node{URL: "mark://host/root.md", Status: status})
			s.Merge(g, nil)
			if s.GetNode("mark://host/root.md").Title != "Seed" || s.EdgeCount() != 1 {
				t.Fatal("failed source erased seed")
			}
		})
	}
}

func TestCrawlExternalRootWithoutFetcher(t *testing.T) {
	s := New()
	const root = "https://example.com/"
	g, err := s.CrawlAndPersist(t.Context(), root, nil, CrawlOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !g.Outcome.Complete || g.Outcome.Fetches != 0 || s.GetNode(root).Status != "external" {
		t.Fatalf("external crawl = %+v", g.Outcome)
	}
}

func TestMixedCaseMarkRootRequiresFetcher(t *testing.T) {
	g, err := New().CrawlAndPersist(t.Context(), "MaRk://TEAM/", nil, CrawlOptions{})
	if g != nil || err == nil || !strings.Contains(err.Error(), "fetchFunc is required") {
		t.Fatalf("unvalidated root: %v, %v", g, err)
	}
}

func TestDelayedFailedCrawlPreservesNewerSuccess(t *testing.T) {
	for _, source := range []string{"local", "seed"} {
		t.Run(source, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "graph.json")
			s := loadAt(t, path)
			fail := func(context.Context, links.Target) (graph.FetchResult, error) {
				return graph.FetchResult{}, errors.New("offline")
			}
			var retained graph.Observation
			refresh := func(*graph.Node) {
				current := revisionGraph(3, "current")
				applyRevision(s, source, current)
				retained = s.GetNode(freshnessSource).Observation
			}
			_, err := s.CrawlAndPersist(t.Context(), freshnessSource, fail, CrawlOptions{OnNode: refresh})
			if !errors.Is(err, graph.ErrIncomplete) {
				t.Fatalf("failed crawl must still report its error: %v", err)
			}
			s = loadAt(t, path)
			requireTargets(t, s, "current")
			if got := s.GetNode(freshnessSource).Observation; got != retained {
				t.Fatalf("older failure changed newer success: %+v, want %+v", got, retained)
			}
			s.ObserveDocument(freshnessSource, graph.FetchResult{Status: "error"})
			if got := s.GetNode(freshnessSource).Observation; got.Problem != "incomplete" || !got.AttemptedAt.After(retained.AttemptedAt) {
				t.Fatalf("later failure missing: %+v", got)
			}
		})
	}
}

func TestPartialCrawlCannotMoveLastAttemptBackwards(t *testing.T) {
	for _, revision := range []int{2, 4} {
		s := New()
		s.Merge(revisionGraph(3, "current"), nil)
		partial := revisionGraph(revision, "obsolete")
		partial.GetNode(freshnessSource).Incomplete = true
		s.ObserveDocument(freshnessSource, graph.FetchResult{Status: "error"})
		retained := s.GetNode(freshnessSource).Observation
		s.Merge(partial, nil)
		requireTargets(t, s, "current")
		if got := s.GetNode(freshnessSource).Observation; got != retained {
			t.Fatalf("earlier attempt changed the latest failure: %+v, want %+v", got, retained)
		}
	}
}

func TestOlderPartialCannotDisplaceAnotherWritersSuccess(t *testing.T) {
	for _, successFirst := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "graph.json")
		a, b := loadAt(t, path), loadAt(t, path)
		partial := revisionGraph(4, "obsolete")
		partial.GetNode(freshnessSource).Incomplete = true
		a.Merge(partial, nil)
		b.Merge(revisionGraph(3, "current"), nil)
		if successFirst {
			a, b = b, a
		}
		saveWriters(t, a, b)
		s := loadAt(t, path)
		requireTargets(t, s, "current")
		if got := s.GetNode(freshnessSource).Observation; got.Freshness() != "fresh" {
			t.Fatalf("older failure displaced current observation: %+v", got)
		}
	}
}

func TestOutputLimitRecordsNewAttempt(t *testing.T) {
	s := New()
	s.Merge(revisionGraph(3, "current"), nil)
	last := s.GetNode(freshnessSource).Observation
	read := func(context.Context, links.Target) (graph.FetchResult, error) {
		return graph.FetchResult{Status: "ok", Body: "# " + strings.Repeat("large title ", 200), Metadata: map[string]string{"version": "4"}}, nil
	}
	_, err := s.CrawlAndPersist(t.Context(), freshnessSource, read, CrawlOptions{MaxOutputBytes: 1024})
	if !errors.Is(err, graph.ErrIncomplete) {
		t.Fatalf("capped crawl: %v", err)
	}
	requireTargets(t, s, "current")
	got := s.GetNode(freshnessSource).Observation
	if got.Problem != "incomplete" || !got.AttemptedAt.After(last.AttemptedAt) || !got.ObservedAt.Equal(last.ObservedAt) {
		t.Fatalf("capped attempt: %+v, previous: %+v", got, last)
	}
}

func TestFailedWritersPreserveLatestAttempt(t *testing.T) {
	for _, owner := range []string{"local", "seed"} {
		for _, newerFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/newerFirst=%t", owner, newerFirst), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "graph.json")
				s := loadAt(t, path)
				current := revisionGraph(3, "current")
				applyRevision(s, owner, current)
				saveWriters(t, s)
				a, b := loadAt(t, path), loadAt(t, path)
				partial := revisionGraph(4, "obsolete")
				partial.GetNode(freshnessSource).Incomplete = true
				a.Merge(partial, nil)
				b.ObserveDocument(freshnessSource, graph.FetchResult{Status: "error"})
				latest := b.GetNode(freshnessSource).Observation
				if newerFirst {
					a, b = b, a
				}
				saveWriters(t, a, b)
				s = loadAt(t, path)
				requireTargets(t, s, "current")
				if got := s.GetNode(freshnessSource).Observation; got != latest {
					t.Fatalf("retained earlier attempt: %+v, want %+v", got, latest)
				}
			})
		}
	}
}

func applyRevision(s *Store, source string, g *graph.Graph) {
	if source == "seed" {
		seedRevision(s, "hub", g)
		s.SetSeedEtag("hub", g.GetNode(freshnessSource).Observation.Etag)
		return
	}
	s.Merge(g, nil)
}

func TestEarlierSuccessKeepsLaterFailure(t *testing.T) {
	for _, initial := range []string{"empty", "local", "seed", "matching local", "matching seed"} {
		for _, source := range []string{"local", "seed"} {
			for _, order := range []string{"delayed", "saved first", "saved last"} {
				t.Run(initial+"/"+source+"/"+order, func(t *testing.T) {
					checkEarlierSuccess(t, initial, source, order)
				})
			}
		}
	}
}

func checkEarlierSuccess(t *testing.T, initial, source, order string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.json")
	if initial != "empty" {
		s := loadAt(t, path)
		if owner, matched := strings.CutPrefix(initial, "matching "); matched {
			applyRevision(s, owner, revisionGraph(3, "current"))
		} else {
			applyRevision(s, initial, revisionGraph(2, "previous"))
		}
		saveWriters(t, s)
	}
	failed := loadAt(t, path)
	writer := failed
	if order != "delayed" {
		writer = loadAt(t, path)
	}
	success := revisionGraph(3, "current")
	failed.ObserveDocument(freshnessSource, graph.FetchResult{Status: "error"})
	attempt := failed.GetNode(freshnessSource).Observation.AttemptedAt
	applyRevision(writer, source, success)
	switch order {
	case "delayed":
		saveWriters(t, failed)
	case "saved first":
		saveWriters(t, writer, failed)
	case "saved last":
		saveWriters(t, failed, writer)
	}
	restored := loadAt(t, path)
	requireTargets(t, restored, "current")
	got := restored.GetNode(freshnessSource).Observation
	if got.Revision != 3 || got.Problem != "incomplete" || !got.AttemptedAt.Equal(attempt) {
		t.Fatalf("latest failure lost: %+v, want %v", got, attempt)
	}
	restored.Merge(revisionGraph(4, "recovered"), nil)
	requireTargets(t, restored, "recovered")
	if fresh := restored.GetNode(freshnessSource).Observation; fresh.Freshness() != "fresh" {
		t.Fatalf("failed to recover: %+v", fresh)
	}
}
