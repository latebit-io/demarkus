package graphstore

import (
	"slices"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol/links"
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

type indexEvidence struct {
	DirectoryBase bool              `json:"directory_base,omitempty"`
	Observation   graph.Observation `json:"observation,omitzero"`
	Edges         []StoredEdge      `json:"edges,omitempty"`
}

func (r *sourceRecord) indexProblem(directory *sourceRecord) string {
	old, next := &directory.Node.Observation, &r.Node.Observation
	if (!old.GeneratedDirectory && !gone(directory.Node.Status)) || r.Node.Status != "ok" || next.GeneratedDirectory {
		return ""
	}
	if old.Source == next.Source && old.HighestRevision > next.Revision {
		if next.Revision == 0 {
			return "revision-conflict"
		}
		return "revision-regression"
	}
	index := directory.index
	if index == nil {
		return ""
	}
	switch graph.CompareRevision(next, &index.Observation) {
	case "older":
		return "revision-regression"
	case "newer":
		return ""
	case "equal":
		if r.Node.DirectoryBase != index.DirectoryBase || r.Node.Observation.View != index.Observation.View || slices.Equal(r.Edges, index.Edges) {
			return ""
		}
	}
	return "revision-conflict"
}

func (r *sourceRecord) replaces(other *sourceRecord) bool {
	if r.indexProblem(other) != "" {
		return false
	}
	if other.indexProblem(r) != "" {
		return true
	}
	return readLater(&r.Node, &other.Node)
}

func (r *sourceRecord) retainEvidence(other *sourceRecord) bool {
	if current := &r.Node.Observation; current.GeneratedDirectory || gone(r.Node.Status) {
		prior := &other.Node.Observation
		before := current.HighestRevision
		if current.Source == prior.Source && prior.Complete {
			current.HighestRevision = max(before, prior.HighestRevision, prior.Revision)
		}
		return r.retainIndex(other) || current.HighestRevision != before
	}
	if r.restoreIndexBase(other.index) {
		return true
	}
	return refreshDirectoryValidation(&r.Node, &other.Node)
}

func (r *sourceRecord) restoreIndexBase(index *indexEvidence) bool {
	if index == nil || !index.DirectoryBase || r.Node.DirectoryBase || r.Node.Status != "ok" ||
		r.Node.Observation.View != index.Observation.View || graph.CompareRevision(&r.Node.Observation, &index.Observation) != "equal" {
		return false
	}
	r.Node.DirectoryBase, r.Edges = true, index.Edges
	return true
}

func (r *sourceRecord) retainIndex(other *sourceRecord) bool {
	if !r.Node.Observation.GeneratedDirectory || !completeRecord(r) || other.Node.Seeded {
		return false
	}
	index := other.index
	if other.Node.Status == "ok" && other.Node.Observation.Known() {
		index = &indexEvidence{DirectoryBase: other.Node.DirectoryBase, Observation: other.Node.Observation, Edges: other.Edges}
	}
	if index == nil || index.Observation.Source != r.Node.Observation.Source {
		return false
	}
	if !index.supersedes(r.index) {
		return false
	}
	r.index = index
	return true
}

func (index *indexEvidence) supersedes(previous *indexEvidence) bool {
	if previous == nil {
		return true
	}
	switch graph.CompareRevision(&index.Observation, &previous.Observation) {
	case "newer":
		return true
	case "equal":
		return index.DirectoryBase && !previous.DirectoryBase && index.Observation.View == graph.ViewDocument && previous.Observation.View == graph.ViewDocument
	}
	return false
}

func (s *Store) loadDirectories(doc *document) {
	for key := range doc.GeneratedDirectories {
		index := doc.GeneratedDirectories[key]
		local, ok := s.localSources[key]
		o := &local.Node.Observation
		if !ok || local.Node.Status != "ok" || !o.Complete || o.Revision != 0 || o.View != graph.ViewDocument || o.Source == "" {
			continue
		}
		o.GeneratedDirectory = true
		o.HighestRevision = max(o.HighestRevision, doc.SourceRevisions[o.Source])
		if index.Observation.Known() && index.Observation.Source == o.Source {
			local.index = &index
		}
		s.localSources[key] = local
		if selected := s.nodes[key]; selected != nil && !selected.Seeded {
			selected.Observation = *o
		}
	}
}

// LastIndexEdges returns authored evidence behind a generated directory.
func (s *Store) LastIndexEdges(raw string) (graph.Observation, []StoredEdge) {
	key := links.CanonicalURL(raw)
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.localSources[key].index
	if index == nil {
		return graph.Observation{}, nil
	}
	return index.Observation, slices.Clone(index.Edges)
}
