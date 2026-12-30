package graphstore

import (
	"cmp"
	"slices"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

// LinkingDocument is one document and its links to the target.
type LinkingDocument struct {
	URL, Title string
	Links      []protocol.DocLink
}

// Incoming is a server's list of links to URL.
type Incoming struct {
	URL       string
	Authority string
	Documents []LinkingDocument
	Total     int
}

// Complete reports whether Documents holds every linking document.
func (in *Incoming) Complete() bool { return len(in.Documents) >= in.Total }

func (in *Incoming) replaces() func(source *StoredNode) bool {
	if in == nil {
		return func(*StoredNode) bool { return false }
	}
	listed := make(map[string]bool, len(in.Documents))
	for i := range in.Documents {
		listed[decoded(in.Documents[i].URL)] = true
	}
	return func(source *StoredNode) bool {
		if !in.Complete() || source.Observation.GeneratedDirectory {
			return listed[decoded(source.URL)]
		}
		target, err := links.ParseMark(source.URL)
		return err == nil && target.AuthorityURL() == in.Authority
	}
}

func (s *Store) unlistedSources(url string, in *Incoming) []string {
	sources, replaced := s.Backlinks(url), in.replaces()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.DeleteFunc(sources, func(source string) bool {
		node := s.nodes[source]
		return node != nil && replaced(node)
	})
}

func decoded(url string) string { return links.ParseRef(url).In("/") }

// WithIncoming copies the neighborhood, taking covered sources from in.
func (s *Store) WithIncoming(in *Incoming) *Store {
	center, replaced := links.CanonicalURL(in.URL), in.replaces()
	view := New()
	view.evidence = make(map[string]sourceEvidence)
	s.mu.RLock()
	defer s.mu.RUnlock()
	keep := func(url string) {
		if node := s.nodes[url]; node != nil {
			copied := *node
			view.nodes[url] = &copied
		}
	}
	keep(center)
	held := map[string]string{decoded(center): center}
	var edges []StoredEdge
	for _, index := range slices.Concat(s.outgoing[center], s.incoming[center]) {
		edge := s.edges[index]
		held[decoded(edge.From)], held[decoded(edge.To)] = edge.From, edge.To
		if source := s.nodes[edge.From]; edge.To == center && source != nil && replaced(source) {
			continue
		}
		edges = append(edges, edge)
		keep(edge.From)
		keep(edge.To)
		if evidence, ok := s.evidence[edge.From]; ok {
			view.evidence[edge.From] = evidence
		}
	}
	for i := range in.Documents {
		doc := &in.Documents[i]
		from := cmp.Or(held[decoded(doc.URL)], links.CanonicalURL(doc.URL))
		if from != center {
			view.nodes[from] = &StoredNode{URL: from, Title: doc.Title, Status: protocol.StatusOK, Observation: graph.Observation{View: graph.ViewServer}}
		}
		for _, link := range doc.Links {
			edges = append(edges, StoredEdge{From: from, To: center, Rel: link.Rel, Label: link.Label, Anchor: link.Anchor, Count: link.Count})
		}
	}
	view.addEdgesLocked(edges)
	return view
}
