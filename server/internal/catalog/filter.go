package catalog

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/provenance"
	"github.com/latebit-io/demarkus/protocol/storefmt"
)

// predKind distinguishes the supported filter predicate forms.
type predKind int

const (
	predExact     predKind = iota // declared metadata key equals value
	predTag                       // membership in the document's tags (key "tag")
	predModAfter                  // modification time after a date
	predModBefore                 // modification time before a date
	predBasedOn                   // a rel-based-on pin on a source, any version
	predLinksTo
	predRelatesTo
)

// Predicate is one parsed filter clause. A document must satisfy every
// predicate in a filter to be included in results.
type Predicate struct {
	kind  predKind
	key   string    // predExact: the metadata key
	value string    // predExact, predTag: the value to compare; predBasedOn: the source
	t     time.Time // predModAfter, predModBefore: the boundary

	targets []string // predLinksTo, predRelatesTo: any one satisfies it
}

// ParseFilter joins repeated links-to, relates-to; unknown keys match exactly.
func ParseFilter(s string) ([]Predicate, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var preds []Predicate
	var linked, related []string
	for clause := range strings.SplitSeq(s, ",") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		key, value, ok := strings.Cut(clause, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || key == "" || value == "" {
			return nil, fmt.Errorf("malformed filter clause %q", clause)
		}
		switch key {
		case "modified-after", "modified-before":
			t, err := parseFilterTime(value)
			if err != nil {
				return nil, fmt.Errorf("filter %s: %w", key, err)
			}
			kind := predModAfter
			if key == "modified-before" {
				kind = predModBefore
			}
			preds = append(preds, Predicate{kind: kind, t: t})
		case "tag":
			preds = append(preds, Predicate{kind: predTag, value: value})
		case "based-on":
			preds = append(preds, BasedOn(value))
		case "links-to", "relates-to":
			targets := &linked
			if key == "relates-to" {
				targets = &related
			}
			if links.ParseRef(value).External() || !strings.HasPrefix(value, "/") && !strings.HasPrefix(strings.ToLower(value), "mark://") {
				return nil, fmt.Errorf("filter %s: %q is no path or mark:// URL", key, value)
			}
			if len(*targets) == maxLinkTargets {
				return nil, fmt.Errorf("filter %s: more than %d targets", key, maxLinkTargets)
			}
			*targets = append(*targets, value)
		default:
			preds = append(preds, Predicate{kind: predExact, key: key, value: value})
		}
	}
	if len(linked) > 0 {
		preds = append(preds, LinksTo(linked...))
	}
	if len(related) > 0 {
		preds = append(preds, RelatesTo(related...))
	}
	return preds, nil
}

// BasedOn matches documents pinning source, or anything under it, at any
// version: a document path, a directory, a repository URL or a path in one.
// source reads as a pin does, so a version it names is dropped.
func BasedOn(source string) Predicate {
	source = provenance.ParsePin(source).Source
	if !strings.Contains(source, "://") {
		source = storefmt.CanonicalPath(source)
	}
	return Predicate{kind: predBasedOn, value: source}
}

// Pins lists the entry's rel-based-on values as written, in written order:
// those a based-on predicate in preds matches, or all when preds has none.
// It parses again rather than keep the values, so only result rows pay.
func (e *Entry) Pins(preds []Predicate) []string {
	all := !slices.ContainsFunc(preds, func(p Predicate) bool { return p.kind == predBasedOn })
	var out []string
	for _, pin := range provenance.Parse(e.Metadata[provenance.Key]) {
		target := pin.Target(e.Path)
		if all || slices.ContainsFunc(preds, func(p Predicate) bool { return p.pinMatches(target) }) {
			out = append(out, pin.Ref)
		}
	}
	return out
}

// pinMatches reports whether p is a based-on predicate a pin on target meets:
// the one rule the filter and the Pins column share.
func (p Predicate) pinMatches(target string) bool {
	return p.kind == predBasedOn && provenance.Under(target, p.value)
}

// parseFilterTime accepts an RFC 3339 timestamp or a bare date (YYYY-MM-DD).
func parseFilterTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid date %q (want RFC 3339 or YYYY-MM-DD)", s)
}

// MatchesAll reports whether every predicate holds; doc may be nil.
func MatchesAll(e *Entry, doc *DocSections, preds []Predicate) bool {
	for _, p := range preds {
		if !p.matches(e, doc) {
			return false
		}
	}
	return true
}

func (p Predicate) matches(e *Entry, doc *DocSections) bool {
	switch p.kind {
	case predExact:
		return e.Metadata[p.key] == p.value
	case predTag:
		for _, t := range e.Tags {
			if strings.EqualFold(t, p.value) {
				return true
			}
		}
		return false
	case predModAfter:
		return e.Modified.After(p.t)
	case predModBefore:
		return e.Modified.Before(p.t)
	case predBasedOn:
		return slices.ContainsFunc(e.pins, p.pinMatches)
	case predLinksTo, predRelatesTo:
		return p.linked(e, doc)
	default:
		return false
	}
}
