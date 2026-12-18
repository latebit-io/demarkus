package graphstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadsUpgradeCapture(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "upgrade", "home", ".mark", "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	var header struct{ Version int }
	if err := json.Unmarshal(raw, &header); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "graph.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load(captured graph.json): %v", err)
	}
	backlinks := s.Backlinks("mark://localhost:6310/fixture/adr/0001-decision.md")
	hub := slices.Contains(backlinks, "mark://localhost:6310/fixture/index.md")
	if current := header.Version >= sharedSchema && header.Version <= schemaVersion; hub != current || !current && s.NodeCount() != 0 {
		t.Fatalf("schema %d of %d: %d nodes, ADR backlinks %v", header.Version, schemaVersion, s.NodeCount(), backlinks)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("save after loading the capture: %v", err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("reload after save: %v", err)
	}
}

func TestDirectoryDataRequiresNewWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.json")
	s := loadAt(t, path)
	version := func() int {
		t.Helper()
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var h struct{ Version int }
		if err := json.Unmarshal(raw, &h); err != nil {
			t.Fatal(err)
		}
		return h.Version
	}
	s.ObserveDocument(aliasURL, aliasRead(false))
	if got := version(); got != 4 {
		t.Fatalf("ordinary graph requires schema %d", got)
	}
	s = loadAt(t, path)
	if len(s.Backlinks("mark://team/journal/")) != 1 {
		t.Fatal("version 4 graph was discarded")
	}
	s.ObserveDocument(aliasURL, aliasRead(true))
	if got := version(); got <= 4 {
		t.Fatalf("verified base uses schema %d", got)
	}
	s.ObserveDocument(aliasURL, generatedListing())
	if got := version(); got <= 4 {
		t.Fatalf("saved index uses schema %d", got)
	}
	s = loadAt(t, path)
	obs, edges := s.LastIndexEdges(aliasURL)
	if obs.Revision != 3 || len(edges) != 2 {
		t.Fatal("graph upgrade lost index evidence")
	}
}

func TestSeedDirectoryBaseRequiresNewWriter(t *testing.T) {
	seed := New()
	seed.ObserveDocument(aliasURL, aliasRead(true))
	nodes, edges := seed.Snapshot()
	s := New()
	s.ReplaceSeed("team", nodes, edges)
	doc, _ := s.saveDocument()
	if doc.Version <= 4 {
		t.Fatal("a version 4 writer can discard the seeded directory base")
	}
}
