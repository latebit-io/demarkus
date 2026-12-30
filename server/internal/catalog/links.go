package catalog

import (
	"cmp"
	"iter"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
	"github.com/latebit-io/demarkus/protocol/provenance"
)

const (
	relPrefix = "rel-"
	basedOn   = "based-on"

	maxLinkTargets = 8
)

type bodyLink struct {
	ref links.Ref
	protocol.DocLink
}

func indexLinks(doc *mdoutline.Document) []bodyLink {
	var out []bodyLink
	seen := make(map[links.Ref]int)
	for _, l := range links.AnchoredIn(doc) {
		ref := links.ParseRef(l.Dest)
		if ref.External() {
			continue
		}
		if len(l.Anchor) > namedAnchorBytes {
			l.Anchor = ""
		}
		link := protocol.DocLink{Count: 1, Anchor: l.Anchor, Label: strings.Clone(cutAtRune(l.Label, SnippetBytes))}
		if i, ok := seen[ref]; ok {
			out[i].Absorb(link)
			continue
		}
		seen[ref] = len(out)
		out = append(out, bodyLink{ref: ref.Clone(), DocLink: link})
	}
	return slices.Clone(out)
}

type relation struct{ rel, target string }

func relationsOf(e *Entry) []relation {
	var out []relation
	add := func(rel, source string) {
		if target := links.ParseRef(source).Document(e.Path); target != "" && target != e.Path {
			out = append(out, relation{rel: rel, target: target})
		}
	}
	for _, pin := range e.pins {
		add(basedOn, pin)
	}
	pinned := len(out)
	for key, value := range e.Metadata {
		rel, ok := strings.CutPrefix(key, relPrefix)
		if !ok || !protocol.IsValidMetaKey(rel) || rel == basedOn {
			continue
		}
		for _, pin := range provenance.Parse(value) {
			add(rel, pin.Source)
		}
	}
	slices.SortFunc(out[pinned:], func(a, b relation) int { return cmp.Or(cmp.Compare(a.rel, b.rel), cmp.Compare(a.target, b.target)) })
	return slices.Clone(slices.Compact(out))
}

// LinksTo matches documents that link to any of targets.
func LinksTo(targets ...string) Predicate { return namesAny(predLinksTo, targets) }

// RelatesTo matches documents declaring a relation to any of targets.
func RelatesTo(targets ...string) Predicate { return namesAny(predRelatesTo, targets) }

func namesAny(kind predKind, targets []string) Predicate {
	p := Predicate{kind: kind, targets: make([]string, len(targets))}
	for i, target := range targets {
		p.targets[i] = links.ParseRef(target).Document("/")
	}
	return p
}

func (p Predicate) linksOf(e *Entry, doc *DocSections) iter.Seq[protocol.DocLink] {
	return func(yield func(protocol.DocLink) bool) {
		if doc != nil && p.kind == predLinksTo {
			for i := range doc.links {
				link := &doc.links[i]
				if slices.ContainsFunc(p.targets, func(target string) bool { return link.ref.Names(e.Path, target) }) && !yield(link.DocLink) {
					return
				}
			}
		}
		for _, r := range e.relations {
			if slices.Contains(p.targets, r.target) && !yield(protocol.DocLink{Rel: r.rel, Count: 1}) {
				return
			}
		}
	}
}

func (p Predicate) linked(e *Entry, doc *DocSections) bool {
	for range p.linksOf(e, doc) {
		return true
	}
	return false
}

// ReadsLinks reports whether preds need the section index.
func ReadsLinks(preds []Predicate) bool {
	return slices.ContainsFunc(preds, func(p Predicate) bool { return p.kind == predLinksTo })
}

// ListsLinks reports whether preds can fill the Links column.
func ListsLinks(preds []Predicate) bool {
	return slices.ContainsFunc(preds, Predicate.listsLinks)
}

func (p Predicate) listsLinks() bool { return p.kind == predLinksTo || p.kind == predRelatesTo }

// Sectioned reports whether the lookup needs the section index.
func (opts *Options) Sectioned() bool {
	return protocol.MatchSectioned(string(opts.Match)) || ReadsLinks(opts.Filter)
}

// Links lists what preds match, one entry per relation.
func (r *Result) Links(preds []Predicate) []protocol.DocLink {
	var found []protocol.DocLink
	for _, p := range preds {
		if !p.listsLinks() {
			continue
		}
		for link := range p.linksOf(&r.Entry, r.doc) {
			i := slices.IndexFunc(found, func(have protocol.DocLink) bool { return have.Rel == link.Rel })
			if i < 0 {
				found = append(found, link)
			} else if link.Rel == "" {
				found[i].Absorb(link)
			}
		}
	}
	return found
}
