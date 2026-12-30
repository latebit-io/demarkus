package graph

import (
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/protocol/links"
)

// FreshnessWindow bounds claims of recent source validation, not source changes.
const FreshnessWindow = 5 * time.Minute

// Extraction views preserve the ordinary and federation target policies.
const (
	ViewDocument   = "document"
	ViewFederation = "federation"
	ViewServer     = "server"
)

// Observation describes source evidence.
type Observation struct {
	GeneratedDirectory bool      `json:"-"`
	Source             string    `json:"source,omitempty"`
	View               string    `json:"view,omitempty"`
	Revision           int       `json:"revision,omitempty"`
	HighestRevision    int       `json:"highest_revision,omitempty"`
	Etag               string    `json:"etag,omitempty"`
	Complete           bool      `json:"complete,omitempty"`
	ObservedAt         time.Time `json:"observed_at,omitzero"`
	AttemptedAt        time.Time `json:"attempted_at,omitzero"`
	Problem            string    `json:"problem,omitempty"`
}

// Document pairs a fetched source with its link resolution base.
type Document struct {
	result    *FetchResult
	url, base string
}

// Resolve validates the base before extracting a fetched document.
func (r *FetchResult) Resolve(raw string) (Document, error) {
	source := links.CanonicalURL(raw)
	base, err := links.ResolutionBase(source, r.Metadata, r.Directory)
	if err != nil {
		return Document{}, err
	}
	return Document{result: r, url: source, base: base}, nil
}

// Node records whether directory resolution changed the extraction base.
func (d Document) Node() *Node {
	return &Node{URL: d.url, Status: d.result.Status, Observation: d.result.Observation(d.url),
		DirectoryBase: d.result.Directory && d.base != d.url}
}

// Observation distinguishes verified directory listings from unversioned documents.
func (r *FetchResult) Observation(url string) Observation {
	if r.Source != "" {
		url = r.Source
	}
	o := Observe(url, r.Metadata)
	if !r.ReadAt.IsZero() && o.Source != "" {
		o.ObservedAt, o.AttemptedAt = r.ReadAt, r.ReadAt
	}
	o.GeneratedDirectory = r.Directory && r.Metadata["entries"] != "" && r.Metadata["version"] == ""
	return o
}

// Observe captures a FETCH revision, including metadata-only writes.
func Observe(source string, metadata map[string]string) Observation {
	if !strings.HasPrefix(source, "mark://") {
		return Observation{}
	}
	revision, err := strconv.Atoi(metadata["version"])
	if err != nil || revision < 1 {
		revision = 0 // Generated indexes and legacy peers have no document revision.
	}
	now := time.Now().UTC()
	return Observation{Source: links.CanonicalURL(source), View: ViewDocument, Revision: revision,
		Etag: metadata["etag"], ObservedAt: now, AttemptedAt: now}
}

// Known requires a complete, revision-bearing source observation.
func (o *Observation) Known() bool {
	return o != nil && o.Source != "" && o.Revision > 0 && o.Complete && o.KnownView() && !o.ObservedAt.IsZero()
}

// KnownView distinguishes complete projections from unspecified extraction.
func (o *Observation) KnownView() bool {
	return o != nil && (o.View == ViewDocument || o.View == ViewFederation)
}

// Freshness qualifies evidence by validation age and unresolved attempts.
func (o *Observation) Freshness() string {
	if !o.Known() {
		return "unknown"
	}
	if o.HighestRevision > o.Revision || o.Problem != "" || time.Since(o.ObservedAt) > FreshnessWindow || o.ObservedAt.After(time.Now()) {
		return "stale"
	}
	return "fresh"
}

// Annotation is shared by graph, backlink and topology consumers.
func (o *Observation) Annotation() string {
	if o == nil {
		return " [freshness: unknown]"
	}
	if o.View == ViewServer {
		return ""
	}
	s := " [freshness: " + o.Freshness()
	if o.View == ViewFederation {
		s += "; view: federation"
	}
	if o.Revision > 0 {
		s += "; source-v" + strconv.Itoa(o.Revision)
	}
	if o.HighestRevision > o.Revision {
		s += "; seen-v" + strconv.Itoa(o.HighestRevision)
	}
	if o.Problem != "" {
		s += "; " + o.Problem
	}
	return s + "]"
}

// CompareRevision returns older, equal, newer, or incomparable for one source.
// Etags establish equality only; they are not lexicographically ordered clocks.
func CompareRevision(a, b *Observation) string {
	if a.Source == "" || a.Source != b.Source || a.Revision < 1 || b.Revision < 1 {
		return "incomparable"
	}
	if a.Revision < b.Revision {
		return "older"
	}
	if a.Revision > b.Revision {
		return "newer"
	}
	if a.Etag != b.Etag {
		return "incomparable"
	}
	return "equal"
}
