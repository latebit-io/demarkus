package graphstore

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
)

type sourceRecord struct {
	index *indexEvidence
	Node  StoredNode   `json:"node"`
	Edges []StoredEdge `json:"edges"`
}

// ObserveDocument merges one read into the local graph.
func (s *Store) ObserveDocument(docURL string, result graph.FetchResult) bool {
	docURL = links.CanonicalURL(docURL)
	if graph.IsGeneratedURL(docURL) {
		return false
	}
	doc, err := result.Resolve(docURL)
	if err != nil {
		log.Printf("graph observation failed: %s", hiddentext.Reveal(err.Error()))
		return false
	}
	node := doc.Node()
	node.Observation.Complete = graph.SourceComplete(node)
	representation := hashDocumentRepresentation(result.Body, result.Metadata, node.DirectoryBase)
	if s.refreshEqualDocument(node, representation) {
		return true
	}
	var extracted graph.ExtractedEdges
	if result.Status == protocol.StatusOK {
		extracted = doc.Edges()
		node.Title = links.ExtractTitle(result.Body)
		node.LinkCount = extracted.BodyLinkCount
	}
	if !node.Observation.Complete {
		node.Observation.Problem = "incomplete"
	}

	observed := graph.New()
	observed.AddNode(node)
	for _, edge := range extracted.Edges {
		observed.AddEdgeInfo(edge)
	}
	s.Merge(observed, nil)
	s.rememberDocumentRepresentation(node, extracted, representation)
	s.recordEvidence(node, extracted.Occurrences)
	return true
}

func (s *Store) refreshEqualDocument(incoming *graph.Node, representation [sha256.Size]byte) bool {
	next := &incoming.Observation
	if incoming.Status != protocol.StatusOK || next.Etag == "" || !next.Known() {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	selected := s.nodes[incoming.URL]
	local, exists := s.localSources[incoming.URL]
	cachedRepresentation, cached := s.representations[incoming.URL]
	if !exists || !cached || cachedRepresentation != representation || selected == nil || selected.Seeded || local.Node.Seeded ||
		!sameDocumentRepresentation(&local.Node, incoming) || !sameDocumentRepresentation(selected, incoming) ||
		local.Node.Observation.Problem != "" || selected.Observation.Problem != "" ||
		local.Node.Observation.HighestRevision > next.Revision || selected.Observation.HighestRevision > next.Revision ||
		s.sourceRevisions[next.Source] > next.Revision ||
		next.ObservedAt.Before(local.Node.Observation.ObservedAt) || next.ObservedAt.Before(selected.Observation.ObservedAt) {
		return false
	}

	now := time.Now().UTC()
	local.Node.Observation = *next
	local.Node.CrawledAt = now
	s.localSources[incoming.URL] = local
	selected.Observation = *next
	selected.CrawledAt = now
	return true
}

func (s *Store) rememberDocumentRepresentation(node *graph.Node, extracted graph.ExtractedEdges, representation [sha256.Size]byte) {
	expected := sourceRecord{
		Node: StoredNode{
			URL: node.URL, Title: node.Title, Status: node.Status, LinkCount: node.LinkCount,
			Observation: node.Observation, Etag: node.Observation.Etag,
		},
		Edges: make([]StoredEdge, 0, len(extracted.Edges)),
	}
	for _, edge := range extracted.Edges {
		expected.Edges = append(expected.Edges, StoredEdge{
			From: edge.From, To: edge.To, Rel: edge.Rel, Label: edge.Label, Anchor: edge.Anchor, Count: max(edge.Count, 1),
		})
	}
	slices.SortFunc(expected.Edges, compareSnapshotEdges)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.representations == nil {
		s.representations = make(map[string][sha256.Size]byte)
	}
	accepted, exists := s.localSources[node.URL]
	if !exists || accepted.Node.Title != node.Title || accepted.Node.LinkCount != node.LinkCount ||
		accepted.Node.Observation.Problem != "" || !sameDocumentRepresentation(&accepted.Node, node) || !sameAdjacency(&accepted, &expected) {
		delete(s.representations, node.URL)
		return
	}
	s.representations[node.URL] = representation
}

func hashDocumentRepresentation(body string, metadata map[string]string, directoryBase bool) [sha256.Size]byte {
	keys := make([]string, 0, len(metadata))
	for key := range metadata {
		if strings.HasPrefix(key, "rel-") {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)

	digest := sha256.New()
	var length [8]byte
	var scratch [1024]byte
	writeField := func(value string) {
		binary.LittleEndian.PutUint64(length[:], uint64(len(value)))
		_, _ = digest.Write(length[:]) // hash.Hash.Write cannot fail.
		for value != "" {
			n := copy(scratch[:], value)
			_, _ = digest.Write(scratch[:n]) // hash.Hash.Write cannot fail.
			value = value[n:]
		}
	}
	writeField(body)
	if directoryBase {
		writeField("directory")
	}
	for _, key := range keys {
		writeField(key)
		writeField(metadata[key])
	}
	var sum [sha256.Size]byte
	return [sha256.Size]byte(digest.Sum(sum[:0]))
}

func sameDocumentRepresentation(current *StoredNode, incoming *graph.Node) bool {
	old, next := &current.Observation, &incoming.Observation
	return current.DirectoryBase == incoming.DirectoryBase && current.Status == incoming.Status && current.Etag == next.Etag && old.Known() &&
		old.Source == next.Source && old.View == next.View && old.Revision == next.Revision && old.Etag == next.Etag
}

// IsGeneratedGraphPath is kept for importers outside this repository.
//
// Deprecated: use protocol.IsGeneratedGraphPath.
func IsGeneratedGraphPath(docPath string) bool { return protocol.IsGeneratedGraphPath(docPath) }

// sourceRecords groups rows by source, canonical. Generated graph data an
// older crawl or a foreign export still carries is dropped.
func sourceRecords(nodes []StoredNode, edges []StoredEdge) map[string]sourceRecord { //nolint:gocritic // normalize private candidate copies
	records := make(map[string]sourceRecord, len(nodes))
	for i := range nodes {
		node := nodes[i]
		node.URL = links.CanonicalURL(node.URL)
		if graph.IsGeneratedURL(node.URL) {
			continue
		}
		if node.Observation.Source != "" {
			node.Observation.Source = links.CanonicalURL(node.Observation.Source)
		}
		records[node.URL] = sourceRecord{Node: node}
	}
	for _, edge := range edges {
		edge.From, edge.To = links.CanonicalURL(edge.From), links.CanonicalURL(edge.To)
		if graph.IsGeneratedURL(edge.From) || graph.IsGeneratedURL(edge.To) {
			continue
		}
		edge.Count = max(edge.Count, 1)
		record := records[edge.From]
		if record.Node.URL == "" {
			record.Node.URL = edge.From
		}
		record.Edges = append(record.Edges, edge)
		records[edge.From] = record
	}
	for key := range records {
		record := records[key]
		slices.SortFunc(record.Edges, compareSnapshotEdges)
	}
	return records
}

func recordsData(records map[string]sourceRecord) seedGraphData {
	var data seedGraphData
	for _, key := range slices.Sorted(maps.Keys(records)) {
		record := records[key]
		data.Nodes = append(data.Nodes, record.Node)
		data.Edges = append(data.Edges, record.Edges...)
	}
	return data
}

func sameAdjacency(a, b *sourceRecord) bool {
	return a.Node.Status == b.Node.Status && slices.Equal(a.Edges, b.Edges)
}

func completeRecord(record *sourceRecord) bool {
	return observedStatus(record.Node.Status) && (record.Node.Observation.Source == "" || (record.Node.Observation.Complete && record.Node.Observation.KnownView()))
}

func (r *sourceRecord) supersededFailure(current *StoredNode) bool {
	return current != nil && r.Node.Observation.AttemptedAt.Before(current.Observation.AttemptedAt) && !completeRecord(r)
}

func (r *sourceRecord) retainLaterFailure(other *sourceRecord) bool {
	current, last := &r.Node.Observation, &other.Node.Observation
	if last.Problem != "incomplete" || !last.AttemptedAt.After(current.AttemptedAt) {
		return false
	}
	if current.Source != "" && last.Source != "" && current.Source != last.Source {
		return false
	}
	current.Problem, current.AttemptedAt = last.Problem, last.AttemptedAt
	return true
}

func reconcileObservation(previous, incoming sourceRecord, direct bool) sourceRecord { //nolint:gocritic // candidates must remain independent of their stored owners
	if incoming.supersededFailure(&previous.Node) {
		return previous
	}
	if !observedStatus(previous.Node.Status) && completeRecord(&incoming) {
		return incoming
	}
	old, next := previous.Node.Observation, incoming.Node.Observation
	order := graph.CompareRevision(&next, &old)
	problem := incoming.indexProblem(&previous)
	if order == "older" {
		problem = "revision-regression"
	}
	if problem != "" {
		if direct {
			previous.rejectedRead(&incoming, problem)
		}
		return previous
	}
	if !completeRecord(&incoming) {
		previous.Node.Observation.Problem = "incomplete"
		previous.Node.Observation.AttemptedAt = next.AttemptedAt
		if previous.Node.DirectoryBase == incoming.Node.DirectoryBase && old.GeneratedDirectory == next.GeneratedDirectory {
			retainPartialEdges(&previous, &incoming)
		}
		return previous
	}
	if order == "newer" {
		return incoming
	}
	if preferred := preferredExtraction(&previous, &incoming, order); preferred != nil {
		if direct && preferred == &previous {
			refreshDirectoryValidation(&previous.Node, &incoming.Node)
		}
		return *preferred
	}
	if direct && next.Source != "" && (old.Source == "" || old.Source == next.Source) {
		if next.ObservedAt.Before(old.ObservedAt) {
			previous.retainEvidence(&incoming)
			return previous
		}
		if acceptDirect(&previous, &incoming, order) {
			return incoming
		}
	}
	if order == "equal" && sameAdjacency(&previous, &incoming) {
		refreshValidation(&previous.Node.Observation, &next)
		return previous
	}
	if old.Source == "" && next.Source == "" {
		return incoming
	}
	previous.rejectedRead(&incoming, "revision-conflict")
	return previous
}

func (r *sourceRecord) rejectedRead(incoming *sourceRecord, problem string) {
	o := &r.Node.Observation
	attempt := incoming.Node.Observation.AttemptedAt
	if attempt.Before(o.AttemptedAt) {
		return
	}
	refreshDirectoryValidation(&r.Node, &incoming.Node)
	o.Problem, o.AttemptedAt = problem, attempt
}

func (r *sourceRecord) lastRevision() *graph.Observation {
	if r.index != nil {
		return &r.index.Observation
	}
	return &r.Node.Observation
}

func acceptDirect(previous, incoming *sourceRecord, order string) bool {
	old, next := &previous.Node.Observation, &incoming.Node.Observation
	if next.GeneratedDirectory && incoming.Node.Status == protocol.StatusOK {
		return true
	}
	if gone(incoming.Node.Status) {
		old = previous.lastRevision()
		next.Revision = max(next.Revision, old.Revision)
		if next.Etag == "" {
			next.Etag = old.Etag
		}
		return true
	}
	return !old.Known() || order == "equal" && (sameAdjacency(previous, incoming) || previous.Node.Status != incoming.Node.Status)
}

func retainPartialEdges(previous, incoming *sourceRecord) {
	seen := make(map[edgeKey]bool, len(previous.Edges))
	for _, edge := range previous.Edges {
		seen[edge.key()] = true
	}
	previous.Edges = slices.Clone(previous.Edges)
	for _, edge := range incoming.Edges {
		if !seen[edge.key()] {
			previous.Edges = append(previous.Edges, edge)
			seen[edge.key()] = true
		}
	}
	slices.SortFunc(previous.Edges, compareSnapshotEdges)
}

func differentBases(a, b *StoredNode) bool {
	return a.DirectoryBase != b.DirectoryBase && a.Status == protocol.StatusOK && b.Status == protocol.StatusOK &&
		a.Observation.View == graph.ViewDocument && b.Observation.View == graph.ViewDocument &&
		a.Observation.Known() && b.Observation.Known()
}

func refreshDirectoryValidation(current, incoming *StoredNode) bool {
	if !current.DirectoryBase || !differentBases(current, incoming) || graph.CompareRevision(&current.Observation, &incoming.Observation) != "equal" {
		return false
	}
	now := time.Now()
	old, next := &current.Observation, &incoming.Observation
	updated := false
	if next.ObservedAt.After(old.ObservedAt) && !next.ObservedAt.After(now) {
		old.ObservedAt = next.ObservedAt
		updated = true
	}
	if next.AttemptedAt.After(old.AttemptedAt) && !next.AttemptedAt.After(now) {
		if old.Problem == "incomplete" && next.Problem == "" {
			old.Problem = ""
		}
		old.AttemptedAt = next.AttemptedAt
		updated = true
	}
	return updated
}

func preferredExtraction(a, b *sourceRecord, order string) *sourceRecord {
	if order != "equal" || a.Node.Status != b.Node.Status {
		return nil
	}
	if differentBases(&a.Node, &b.Node) {
		if b.Node.DirectoryBase {
			return b
		}
		return a
	}
	old, next := &a.Node.Observation, &b.Node.Observation
	if !old.KnownView() || !next.KnownView() || old.View == next.View {
		return nil
	}
	if next.View == graph.ViewDocument {
		return b
	}
	return a
}

func refreshValidation(current, next *graph.Observation) {
	if next.ObservedAt.After(current.ObservedAt) && !next.ObservedAt.After(time.Now()) {
		*current = *next
	}
}

func (s *Store) localRecordLocked(key string) (sourceRecord, bool) {
	record, found := s.localSources[key]
	if !found {
		return record, false
	}
	o := &record.Node.Observation
	if o.Source == "" && s.sourceRevisions[key] > 0 {
		o.Source = key
	}
	if highest := s.sourceRevisions[o.Source]; highest > o.Revision {
		o.HighestRevision = max(o.HighestRevision, highest)
	}
	return record, true
}

func (s *Store) selectSourcesLocked() map[string]sourceRecord {
	order := slices.Sorted(maps.Keys(s.seedGraphs))
	selected := make(map[string]sourceRecord)
	pick := func(key string) {
		if _, done := selected[key]; !done {
			selected[key], _ = s.selectSourceLocked(key, order)
		}
	}
	for _, owner := range order {
		for key := range s.seedGraphs[owner] {
			pick(key)
		}
	}
	for key := range s.localSources {
		pick(key)
	}
	return selected
}

func (s *Store) selectSourceLocked(key string, order []string) (selected sourceRecord, found bool) {
	for _, owner := range order {
		candidate, held := s.seedGraphs[owner][key]
		switch {
		case !held:
		case !found:
			selected, found = candidate, true
		default:
			selected = chooseSource(selected, candidate)
		}
	}
	candidate, held := s.localRecordLocked(key)
	switch {
	case !held:
		return selected, found
	case !found:
		return candidate, true
	}
	chosen := chooseSource(candidate, selected)
	if chosen.Node.Seeded {
		chosen.Node.CrawledAt = candidate.Node.CrawledAt
	}
	chosen.retainLaterFailure(&candidate)
	return chosen, true
}

func newerUnversionedRead(current, seed *StoredNode) bool {
	old, next := &current.Observation, &seed.Observation
	verified := old.GeneratedDirectory && current.Status == protocol.StatusOK || gone(current.Status)
	return verified && !current.Seeded && seed.Seeded && old.Revision == 0 && old.Source != "" &&
		old.Source == next.Source && old.ObservedAt.After(next.ObservedAt)
}

func chooseSource(incumbent, candidate sourceRecord) sourceRecord { //nolint:gocritic // selection annotates only the returned copy
	if !completeRecord(&incumbent) && completeRecord(&candidate) {
		return candidate
	}
	if !completeRecord(&candidate) {
		return incumbent
	}
	old, next := incumbent.Node.Observation, candidate.Node.Observation
	if newerUnversionedRead(&incumbent.Node, &candidate.Node) || candidate.indexProblem(&incumbent) != "" {
		return incumbent
	}
	if !old.Known() && next.Known() && (old.Source == "" || old.Source == next.Source) {
		candidate.restoreIndexBase(incumbent.index)
		return candidate
	}
	if !incumbent.Node.Seeded && old.Known() && next.Revision == 0 && (next.Source == "" || next.Source == old.Source) {
		return incumbent
	}
	order := graph.CompareRevision(&candidate.Node.Observation, &incumbent.Node.Observation)
	if !incumbent.Node.Seeded && order == "equal" && incumbent.Node.Status != candidate.Node.Status {
		return incumbent
	}
	if order == "newer" {
		return candidate
	}
	if order == "older" {
		return incumbent
	}
	if preferred := preferredExtraction(&incumbent, &candidate, order); preferred != nil {
		return *preferred
	}
	if order == "equal" && sameAdjacency(&incumbent, &candidate) {
		refreshValidation(&incumbent.Node.Observation, &next)
		return incumbent
	}
	if order != "equal" || !sameAdjacency(&incumbent, &candidate) {
		incumbent.Node.Observation.Problem = "revision-conflict"
	}
	return incumbent
}

// MarkSeedFailure discloses failed refresh without deleting owned observations.
func (s *Store) MarkSeedFailure(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	records := s.seedGraphs[owner]
	for key := range records {
		record := records[key]
		record.Node.Observation.Problem = "seed-refresh-failed"
		records[key] = record
	}
	s.rebuildSeedsLocked()
}

// FreshnessSummaryFor counts only the given sources, so a card reports its own
// backlinks rather than the whole store. Unknown URLs count as unknown.
func (s *Store) FreshnessSummaryFor(urls []string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	counts := map[string]int{}
	for _, url := range urls {
		var observation *graph.Observation
		if node := s.nodes[links.CanonicalURL(url)]; node != nil {
			observation = &node.Observation
		}
		counts[observation.Freshness()]++
	}
	return fmt.Sprintf("freshness: %d fresh, %d stale, %d unknown", counts["fresh"], counts["stale"], counts["unknown"])
}

// Keep time-dependent validation separate from deterministic revision selection.
func dueObservation(node *StoredNode, now time.Time) bool {
	return node.Observation.AttemptedAt.IsZero() || node.Observation.AttemptedAt.After(now) || now.Sub(node.Observation.AttemptedAt) >= graph.FreshnessWindow
}
