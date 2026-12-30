package graphstore

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/memtest"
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

func TestDirectoryValidationKeepsHighestRevision(t *testing.T) {
	for _, seen := range []int{0, 5} {
		s := New()
		s.ObserveDocument(aliasURL, aliasRead(true))
		previous := s.localSources[aliasURL]
		old := time.Now().Add(-2 * graph.FreshnessWindow)
		previous.Node.Observation.ObservedAt = old
		previous.Node.Observation.AttemptedAt = old
		previous.Node.Observation.HighestRevision = seen
		s.localSources[aliasURL] = previous
		s.rebuildSeedsLocked()
		s.ObserveDocument(aliasURL, aliasRead(false))
		node := s.GetNode(aliasURL)
		o := node.Observation
		if !node.DirectoryBase || !o.ObservedAt.After(old) || !o.AttemptedAt.After(old) || o.HighestRevision != seen || (o.Freshness() == "fresh") != (seen == 0) {
			t.Fatalf("validation lost evidence: %+v", node)
		}
	}
}

func generatedListing() graph.FetchResult {
	return graph.FetchResult{Directory: true, Status: "ok", Metadata: map[string]string{"entries": "1"}, Body: "# Directory\n\n[Child](child.md)"}
}

func TestGeneratedDirectoryKeepsSeparateIndexEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	s := loadAt(t, path)
	s.ObserveDocument(aliasURL, aliasRead(true))
	s.ObserveDocument(aliasURL, generatedListing())
	check := func(s *Store) {
		t.Helper()
		if len(s.Backlinks(aliasURL+"/journal/")) != 0 || len(s.Backlinks(aliasURL+"/child.md")) != 1 {
			t.Fatal("directory contains obsolete links")
		}
		obs, edges := s.LastIndexEdges(aliasURL)
		if obs.Revision != 3 || obs.Etag != "stable" || len(edges) != 2 || !slices.ContainsFunc(edges, func(e StoredEdge) bool { return e.To == aliasURL+"/journal/" }) {
			t.Fatalf("authored evidence missing: %+v %+v", obs, edges)
		}
		edges[0].To = "mutated"
		_, again := s.LastIndexEdges(aliasURL)
		if again[0].To == "mutated" {
			t.Fatal("caller mutated index evidence")
		}
	}
	check(s)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s = loadAt(t, path)
	check(s)
	s.ObserveDocument(aliasURL, generatedListing())
	check(s)
	older := aliasRead(true)
	older.Metadata["version"] = "2"
	s.ObserveDocument(aliasURL, older)
	check(s)
	restored := aliasRead(true)
	restored.Metadata["version"] = "4"
	s.ObserveDocument(aliasURL, restored)
	if obs, edges := s.LastIndexEdges(aliasURL); obs.Known() || len(edges) != 0 {
		t.Fatal("restored index retained shadow data")
	}
	checkAliasEdges(t, s)
}

func TestNewerGeneratedDirectoryBeatsStaleSeedAcrossReload(t *testing.T) {
	seed := New()
	seed.ObserveDocument(aliasURL, aliasRead(true))
	nodes, edges := seed.Snapshot()
	path := filepath.Join(t.TempDir(), "graph.json")
	s := loadAt(t, path)
	s.ReplaceSeed("team", nodes, edges)
	read := func(context.Context, links.Target) (graph.FetchResult, error) { return generatedListing(), nil }
	if _, err := s.CrawlAndPersist(t.Context(), aliasURL, read, CrawlOptions{}); err != nil {
		t.Fatal(err)
	}
	check := func(s *Store) {
		t.Helper()
		node := s.GetNode(aliasURL)
		if node == nil || !node.Observation.GeneratedDirectory || node.Seeded || node.Observation.Problem != "" || len(s.Backlinks(aliasURL+"/journal/")) != 0 || len(s.Backlinks(aliasURL+"/child.md")) != 1 {
			t.Fatalf("stale seed replaced directory: %+v", node)
		}
	}
	check(s)
	s = loadAt(t, path)
	check(s)
	s.ReplaceSeed("team", nodes, edges)
	check(s)
	nodes[0].Observation.ObservedAt = time.Now().UTC()
	nodes[0].Observation.AttemptedAt = nodes[0].Observation.ObservedAt
	nodes[0].Observation.Revision++
	s.ReplaceSeed("team", nodes, edges)
	if !s.GetNode(aliasURL).Seeded {
		t.Fatal("ignored newer seed")
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s = loadAt(t, path)
	s.ReplaceSeed("team", nil, nil)
	check(s)
}

func TestDirectoryEvidenceTracksOnlyCurrentListings(t *testing.T) {
	s := New()
	cycle := func(version int) {
		for i := range 64 {
			url := fmt.Sprintf("mark://team/manual/%d/", i)
			authored := aliasRead(true)
			authored.Metadata["version"] = fmt.Sprint(version)
			authored.Body = fmt.Sprintf("[%s](guide-%d.md)\n", strings.Repeat("title", 120), version)
			s.ObserveDocument(url, authored)
			s.ObserveDocument(url, generatedListing())
		}
	}
	cycle(1)
	growth := memtest.Retained(func() {
		for v := 2; v <= 25; v++ {
			cycle(v)
		}
	})
	runtime.KeepAlive(s)
	if growth > 256<<10 {
		t.Fatalf("obsolete index evidence retained %d bytes", growth)
	}
}

func TestIndependentWritersKeepDirectoryAndLastIndex(t *testing.T) {
	for _, order := range []string{"index-first", "listing-first", "legacy-base"} {
		t.Run(order, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "graph.json")
			first, second := loadAt(t, path), loadAt(t, path)
			if order == "legacy-base" {
				second.ObserveDocument(aliasURL, aliasRead(false))
			}
			first.ObserveDocument(aliasURL, aliasRead(true))
			second.ObserveDocument(aliasURL, generatedListing())
			if order == "listing-first" {
				first, second = second, first
			}
			for _, writer := range []*Store{first, second} {
				if err := writer.Save(); err != nil {
					t.Fatal(err)
				}
			}
			got := loadAt(t, path)
			obs, edges := got.LastIndexEdges(aliasURL)
			if obs.Revision != 3 || len(edges) != 2 || len(got.Backlinks(aliasURL+"/child.md")) != 1 || len(got.Backlinks(aliasURL+"/journal/")) != 0 {
				t.Fatalf("lost directory or revision: %+v %+v", obs, edges)
			}
			got.ObserveDocument(aliasURL, aliasRead(false))
			checkAliasEdges(t, got)
		})
	}
}

func TestGeneratedDirectoryKeepsOnlyLocalIndexEvidence(t *testing.T) {
	local := aliasRead(true)
	local.Metadata["version"] = "2"
	seed := New()
	seed.ObserveDocument(aliasURL, aliasRead(true))
	nodes, edges := seed.Snapshot()
	s := New()
	s.ObserveDocument(aliasURL, local)
	s.ReplaceSeed("team", nodes, edges)
	s.ObserveDocument(aliasURL, local)
	s.ObserveDocument(aliasURL, generatedListing())
	s.ReplaceSeed("team", nil, nil)
	obs, saved := s.LastIndexEdges(aliasURL)
	if obs.Revision != 2 || len(saved) != 2 {
		t.Fatalf("seed replaced local evidence: %+v %+v", obs, saved)
	}
}

func TestDirectoryValidationClearsOnlyTransientFailures(t *testing.T) {
	s := New()
	s.ObserveDocument(aliasURL, aliasRead(true))
	s.ObserveDocument(aliasURL, graph.FetchResult{Status: "error"})
	s.ObserveDocument(aliasURL, aliasRead(false))
	checkAliasEdges(t, s)
	changed := aliasRead(true)
	changed.Body = "[Changed](changed.md)"
	s.ObserveDocument(aliasURL, changed)
	s.ObserveDocument(aliasURL, aliasRead(false))
	if got := s.GetNode(aliasURL).Observation.Problem; got != "revision-conflict" {
		t.Fatalf("validation hid revision conflict: %s", got)
	}
}

func TestGeneratedDirectoryRejectsContradictoryIndex(t *testing.T) {
	for _, tc := range []struct {
		name, version, etag, problem string
	}{
		{"older", "2", "stale", "revision-regression"},
		{"missing", "", "unknown", "revision-conflict"},
		{"conflict", "3", "different", "revision-conflict"},
		{"changed links", "3", "stable", "revision-conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.ObserveDocument(aliasURL, aliasRead(true))
			s.ObserveDocument(aliasURL, generatedListing())
			changed := aliasRead(true)
			changed.Metadata["version"], changed.Metadata["etag"] = tc.version, tc.etag
			changed.Body = "[Old](obsolete.md)"
			seed := New()
			seed.ObserveDocument(aliasURL, changed)
			nodes, edges := seed.Snapshot()
			s.ReplaceSeed("team", nodes, edges)
			if len(s.Backlinks(aliasURL+"/child.md")) != 1 {
				t.Fatal("conflicting seed replaced directory")
			}
			s.ReplaceSeed("team", nil, nil)
			s.ObserveDocument(aliasURL, changed)
			if node := s.GetNode(aliasURL); !node.Observation.GeneratedDirectory || node.Observation.Problem != tc.problem || len(s.Backlinks(aliasURL+"/obsolete.md")) != 0 {
				t.Fatalf("contradictory read replaced directory: %+v", node)
			}
			s.ObserveDocument(aliasURL, aliasRead(true))
			checkAliasEdges(t, s)
		})
	}
}

func TestGoneDirectorySuppressesStaleIndexSeed(t *testing.T) {
	seed := New()
	seed.ObserveDocument(aliasURL, aliasRead(true))
	nodes, edges := seed.Snapshot()
	for _, status := range []string{"not-found", "archived"} {
		for _, local := range []bool{true, false} {
			s := New()
			if local {
				s.ObserveDocument(aliasURL, aliasRead(true))
			}
			s.ReplaceSeed("team", nodes, edges)
			s.ObserveDocument(aliasURL, generatedListing())
			s.ObserveDocument(aliasURL, graph.FetchResult{Status: status})
			node := s.GetNode(aliasURL)
			if node.Status != status || node.Seeded || s.EdgeCount() != 0 {
				t.Fatalf("stale seed replaced %s: %+v", status, node)
			}
			if local && (node.Observation.Revision != 3 || node.Observation.Etag != "stable") {
				t.Fatal("lost authored revision on deletion")
			}
			if obs, _ := s.LastIndexEdges(aliasURL); obs.Known() {
				t.Fatal("removed directory kept index evidence")
			}
		}
	}
}

func TestRestoredIndexKeepsVerifiedBase(t *testing.T) {
	for _, initial := range []bool{true, false} {
		s := New()
		s.ObserveDocument(aliasURL, aliasRead(initial))
		s.ObserveDocument(aliasURL, generatedListing())
		s.ObserveDocument(aliasURL, aliasRead(!initial))
		checkAliasEdges(t, s)
	}
}

func TestListingAfterAbsenceRejectsOlderIndex(t *testing.T) {
	for _, status := range []string{"not-found", "archived"} {
		t.Run(status, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "graph.json")
			s := loadAt(t, path)
			s.ObserveDocument(aliasURL, aliasRead(true))
			s.ObserveDocument(aliasURL, graph.FetchResult{Status: status})
			s.ObserveDocument(aliasURL, generatedListing())
			s.ObserveDocument(aliasURL, generatedListing())
			if err := s.Save(); err != nil {
				t.Fatal(err)
			}
			s = loadAt(t, path)
			older := aliasRead(true)
			older.Metadata["version"] = "2"
			older.Body = "[Obsolete](obsolete.md)"
			s.ObserveDocument(aliasURL, older)
			node := s.GetNode(aliasURL)
			if !node.Observation.GeneratedDirectory || node.Observation.HighestRevision != 3 || node.Observation.Problem != "revision-regression" || len(s.Backlinks(aliasURL+"/child.md")) != 1 || len(s.Backlinks(aliasURL+"/obsolete.md")) != 0 {
				t.Fatalf("older read displaced listing after %s: %+v", status, node)
			}
			s.ObserveDocument(aliasURL, aliasRead(true))
			checkAliasEdges(t, s)
		})
	}
}

func TestIndependentWriterRespectsDirectoryRevisionAfterAbsence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	listing, legacy := loadAt(t, path), loadAt(t, path)
	listing.ObserveDocument(aliasURL, aliasRead(true))
	listing.ObserveDocument(aliasURL, graph.FetchResult{Status: "archived"})
	listing.ObserveDocument(aliasURL, generatedListing())
	if err := listing.Save(); err != nil {
		t.Fatal(err)
	}
	stale := aliasRead(true)
	stale.Metadata["version"] = "2"
	legacy.ObserveDocument(aliasURL, stale)
	if err := legacy.Save(); err != nil {
		t.Fatal(err)
	}
	s := loadAt(t, path)
	if len(s.Backlinks(aliasURL+"/child.md")) != 1 || len(s.Backlinks(aliasURL+"/journal/")) != 0 {
		t.Fatal("stale writer replaced listing")
	}
}

func TestDirectoryFloorSurvivesSeedWithdrawal(t *testing.T) {
	for _, source := range []string{"direct", "new seed", "independent save"} {
		t.Run(source, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "graph.json")
			s := loadAt(t, path)
			s.ObserveDocument(aliasURL, aliasRead(true))
			s.ObserveDocument(aliasURL, graph.FetchResult{Status: "not-found"})
			s.ObserveDocument(aliasURL, generatedListing())
			seedRevision(s, "team", revisionGraphFor(aliasURL, 5, "newer"))
			if !s.GetNode(aliasURL).Seeded {
				t.Fatal("missing newer seed")
			}
			s.ReplaceSeed("team", nil, nil)
			older := aliasRead(true)
			older.Metadata["version"] = "4"
			switch source {
			case "direct":
				s.ObserveDocument(aliasURL, older)
			case "new seed":
				seedRevision(s, "team", revisionGraphFor(aliasURL, 4, "obsolete"))
			case "independent save":
				other := loadAt(t, path)
				other.ObserveDocument(aliasURL, older)
				if err := other.Save(); err != nil {
					t.Fatal(err)
				}
				if err := s.Save(); err != nil {
					t.Fatal(err)
				}
				s = loadAt(t, path)
			}
			node := s.GetNode(aliasURL)
			if node.Observation.HighestRevision != 5 || !node.Observation.GeneratedDirectory || len(s.Backlinks(aliasURL+"/child.md")) != 1 || s.EdgeCount() != 1 {
				t.Fatalf("older source displaced listing: %+v", node)
			}
		})
	}
}

func TestRepeatedAbsenceDoesNotReuseListingEtag(t *testing.T) {
	s := New()
	s.ObserveDocument(aliasURL, aliasRead(true))
	gone := graph.FetchResult{Status: "archived"}
	s.ObserveDocument(aliasURL, gone)
	listing := generatedListing()
	listing.Metadata["etag"] = "listing"
	s.ObserveDocument(aliasURL, listing)
	s.ObserveDocument(aliasURL, gone)
	older := aliasRead(true)
	older.Metadata["version"] = "2"
	s.ObserveDocument(aliasURL, older)
	if node := s.GetNode(aliasURL); node.Status != "archived" || s.EdgeCount() != 0 {
		t.Fatalf("obsolete revision restored: %+v", node)
	}
	s.ObserveDocument(aliasURL, aliasRead(true))
	checkAliasEdges(t, s)
}

func TestAbsenceKeepsRevisionFromOtherWriter(t *testing.T) {
	for _, status := range []string{"not-found", "archived"} {
		for _, reverse := range []bool{false, true} {
			path := filepath.Join(t.TempDir(), "graph.json")
			a, b := loadAt(t, path), loadAt(t, path)
			a.ObserveDocument(aliasURL, aliasRead(true))
			a.ObserveDocument(aliasURL, generatedListing())
			b.ObserveDocument(aliasURL, graph.FetchResult{Status: status})
			if reverse {
				a, b = b, a
			}
			if err := a.Save(); err != nil {
				t.Fatal(err)
			}
			if err := b.Save(); err != nil {
				t.Fatal(err)
			}
			s := loadAt(t, path)
			if node := s.GetNode(aliasURL); node.Status != status || node.Observation.HighestRevision != 3 {
				t.Fatalf("lost revision during %s (reverse %t): %+v", status, reverse, node)
			}
			s.ObserveDocument(aliasURL, generatedListing())
			stale := aliasRead(true)
			stale.Metadata["version"] = "2"
			s.ObserveDocument(aliasURL, stale)
			if len(s.Backlinks(aliasURL+"/child.md")) != 1 || s.EdgeCount() != 1 {
				t.Fatal("older read replaced listing")
			}
		}
	}
}

func TestLateCrawlCannotReplaceRestoredIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	crawler := loadAt(t, path)
	crawler.ObserveDocument(aliasURL, aliasRead(true))
	if err := crawler.Save(); err != nil {
		t.Fatal(err)
	}
	other := loadAt(t, path)
	restore := func(node *graph.Node) {
		if !node.Observation.GeneratedDirectory {
			t.Fatal("expected generated directory")
		}
		restored := aliasRead(true)
		restored.Metadata["version"] = "4"
		other.ObserveDocument(aliasURL, restored)
		if err := other.Save(); err != nil {
			t.Fatal(err)
		}
	}
	read := func(context.Context, links.Target) (graph.FetchResult, error) { return generatedListing(), nil }
	if _, err := crawler.CrawlAndPersist(t.Context(), aliasURL, read, CrawlOptions{OnNode: restore}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Store{crawler, loadAt(t, path)} {
		if node := s.GetNode(aliasURL); node.Observation.Revision != 4 || node.Observation.GeneratedDirectory || len(s.Backlinks(aliasURL+"/child.md")) > 0 {
			t.Fatalf("late crawl displaced restored index: %+v", node)
		}
		checkAliasEdges(t, s)
	}
}

func TestUnrelatedSavePreservesAbsenceAfterSeedWithdrawal(t *testing.T) {
	for _, listing := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "graph.json")
		s := loadAt(t, path)
		s.ObserveDocument(aliasURL, aliasRead(true))
		seedRevision(s, "hub", revisionGraphFor(aliasURL, 5, "seed"))
		s.ReplaceSeed("hub", nil, nil)
		if listing {
			s.ObserveDocument(aliasURL, generatedListing())
		}
		saveWriters(t, s)
		other := loadAt(t, path)
		other.ObserveDocument(aliasURL, graph.FetchResult{Status: "not-found"})
		s.Merge(revisionGraphFor("mark://source/other", 1, ""), nil)
		saveWriters(t, other, s)
		restored := loadAt(t, path)
		if node := restored.GetNode(aliasURL); node.Status != "not-found" || restored.EdgeCount() != 0 {
			t.Fatalf("unrelated save revived absent links: %+v", node)
		}
	}
}

func TestDelayedSaveCannotReplaceIndexEvidenceBelowSeedRevision(t *testing.T) {
	for _, seedFirst := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "graph.json")
		a, b := loadAt(t, path), loadAt(t, path)
		a.ObserveDocument(aliasURL, aliasRead(true))
		a.ObserveDocument(aliasURL, generatedListing())
		seedRevision(a, "hub", revisionGraphFor(aliasURL, 5, "seed"))
		b.Merge(revisionGraphFor(aliasURL, 4, "obsolete"), nil)
		if !seedFirst {
			a, b = b, a
		}
		saveWriters(t, a, b)
		s := loadAt(t, path)
		s.ReplaceSeed("hub", nil, nil)
		index, edges := s.LastIndexEdges(aliasURL)
		if index.Revision != 3 || len(edges) != 2 || len(s.Backlinks(aliasURL+"/child.md")) != 1 {
			t.Fatalf("stale writer displaced local evidence: %+v %+v", index, edges)
		}
	}
}
