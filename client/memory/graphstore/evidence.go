package graphstore

import (
	"slices"

	"github.com/latebit-io/demarkus/client/links"
	"github.com/latebit-io/demarkus/client/memory/graph"
)

type sourceEvidence struct {
	DirectoryBase bool               `json:"directory_base,omitempty"`
	Revision      int                `json:"revision"`
	Etag          string             `json:"etag,omitempty"`
	Occurrences   []graph.Occurrence `json:"occurrences"`
}

func (e *sourceEvidence) current(node *StoredNode) bool {
	return node != nil && !node.Seeded && node.DirectoryBase == e.DirectoryBase && node.Observation.Revision == e.Revision && node.Observation.Etag == e.Etag
}

func (s *Store) recordEvidence(node *graph.Node, occurrences []graph.Occurrence) {
	s.mu.Lock()
	defer s.mu.Unlock()
	observation := &node.Observation
	accepted, exists := s.localSources[node.URL]
	if !exists {
		delete(s.evidence, node.URL)
		return
	}
	selected := &accepted.Node.Observation
	if node.Status != "ok" || !observation.Complete || observation.View != graph.ViewDocument ||
		selected.Problem != "" || accepted.Node.DirectoryBase != node.DirectoryBase || selected.Revision != observation.Revision || selected.Etag != observation.Etag {
		if prior, ok := s.evidence[node.URL]; !ok || !prior.current(&accepted.Node) {
			delete(s.evidence, node.URL)
		}
		return
	}
	if s.evidence == nil {
		s.evidence = make(map[string]sourceEvidence)
	}
	s.evidence[node.URL] = sourceEvidence{DirectoryBase: node.DirectoryBase, Revision: observation.Revision, Etag: observation.Etag, Occurrences: slices.Clone(occurrences)}
}

func (s *Store) pruneEvidenceLocked(urls []string) {
	for _, url := range urls {
		e, held := s.evidence[url]
		if !held {
			continue
		}
		if accepted, exists := s.localSources[url]; !exists || !e.current(&accepted.Node) {
			delete(s.evidence, url)
		}
	}
}

// edgeOccurrencesLocked is the current evidence behind one selected edge.
func (s *Store) edgeOccurrencesLocked(edge *StoredEdge, source *StoredNode) []graph.Occurrence {
	e, ok := s.evidence[edge.From]
	if !ok || !e.current(source) {
		return nil
	}
	var out []graph.Occurrence
	for i := range e.Occurrences {
		if o := &e.Occurrences[i]; o.To == edge.To && o.Rel == edge.Rel {
			out = append(out, *o)
		}
	}
	return out
}

func (s *Store) loadEvidence(doc *document) {
	for url, e := range doc.Evidence {
		url = links.CanonicalURL(url)
		if accepted, exists := s.localSources[url]; exists && e.current(&accepted.Node) {
			if s.evidence == nil {
				s.evidence = make(map[string]sourceEvidence)
			}
			s.evidence[url] = e
		}
	}
}
