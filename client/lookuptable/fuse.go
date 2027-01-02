package lookuptable

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
)

const (
	rankOffset = 60

	// MaxClosest bounds the left-out documents a merged answer names.
	MaxClosest = 3
	// FullAnswer rows end a server's left-out report and weak rows.
	FullAnswer = 10
	// HeadingSeparator joins a row's document title and heading.
	HeadingSeparator = " › "
)

// Place identifies a row: its document and section.
type Place struct{ Document, Anchor string }

// PlaceOf anchors a section without an anchor by its title.
func PlaceOf(document, anchor, title string) Place {
	if anchor == "" && strings.Contains(title, HeadingSeparator) {
		anchor = title
	}
	return Place{Document: document, Anchor: anchor}
}

// Ranked is a row, Full when holding every query word.
type Ranked[R any] struct {
	Row   R
	Full  bool
	Terms int // of a weak row: the query words it holds
}

// Answer is one query's rows and what it left out.
type Answer[R any] struct {
	Rows      []Ranked[R]
	Weak      []Ranked[R]
	Unmatched []string
	LeftOut   int
	Closest   []protocol.NearMiss
}

// Merged counts AllTerms before limit; Partial holds one-based positions.
type Merged[R any] struct {
	Answer[R]
	AllTerms int
	Partial  []int
}

// Merge fuses answers; body leads with the first's full match.
func Merge[R any](answers []Answer[R], place func(*R) Place, body bool, limit int) Merged[R] {
	var merged Merged[R]
	tables, weak := make([][]Ranked[R], len(answers)), make([][]Ranked[R], len(answers))
	for i := range answers {
		tables[i], weak[i] = answers[i].Rows, answers[i].Weak
		for _, term := range answers[i].Unmatched {
			if !slices.Contains(merged.Unmatched, term) {
				merged.Unmatched = append(merged.Unmatched, term)
			}
		}
	}
	rows := fuse(tables, place)
	if body {
		leadWithFull(rows, tables[0], place)
	}
	for i := range rows {
		switch {
		case rows[i].Full:
			merged.AllTerms++
		case i < limit:
			merged.Partial = append(merged.Partial, i+1)
		}
	}
	merged.Rows = rows[:min(len(rows), limit)]
	shown := make(map[string]bool, len(merged.Rows))
	for i := range merged.Rows {
		shown[place(&merged.Rows[i].Row).Document] = true
	}
	merged.Weak = fillWeak(fuse(weak, place), maps.Clone(shown), place, WeakRoom(len(rows), limit))
	merged.LeftOut, merged.Closest = mergeLeftOut(answers, shown)
	return merged
}

func fillWeak[R any](weak []Ranked[R], taken map[string]bool, place func(*R) Place, room int) []Ranked[R] {
	var fresh []Ranked[R]
	for i := range weak {
		document := place(&weak[i].Row).Document
		if len(fresh) < room && !taken[document] {
			taken[document] = true
			fresh = append(fresh, weak[i])
		}
	}
	return fresh
}

// WeakRoom is the places rows leave to weak ones.
func WeakRoom(rows, limit int) int { return max(min(limit, FullAnswer)-rows, 0) }

func mergeLeftOut[R any](answers []Answer[R], shown map[string]bool) (sections int, closest []protocol.NearMiss) {
	misses := make([][]Ranked[protocol.NearMiss], len(answers))
	for i := range answers {
		answer := &answers[i]
		if answer.LeftOut == 0 && len(answer.Rows) >= FullAnswer {
			return 0, nil
		}
		sections = max(sections, answer.LeftOut)
		for _, miss := range answer.Closest {
			misses[i] = append(misses[i], Ranked[protocol.NearMiss]{Row: miss})
		}
	}
	for _, miss := range fuse(misses, func(m *protocol.NearMiss) Place { return Place{Document: m.Path, Anchor: m.Anchor} }) {
		if len(closest) < MaxClosest && !shown[miss.Row.Path] {
			shown[miss.Row.Path] = true
			closest = append(closest, miss.Row)
		}
	}
	return sections, closest
}

type support struct {
	score        float64
	rank, answer int
}

func (s *support) add(rank, answer int) (best bool) {
	if best = s.score == 0 || rank < s.rank; best {
		s.rank, s.answer = rank, answer
	}
	s.score += 1 / float64(rankOffset+rank+1)
	return best
}

func (s *support) compare(o *support) int {
	return cmp.Or(cmp.Compare(o.score, s.score), cmp.Compare(s.rank, o.rank), cmp.Compare(s.answer, o.answer))
}

type fusedRow[R any] struct {
	support
	Ranked[R]
	anchored bool
}

type fusedDocument[R any] struct {
	support
	rows []*fusedRow[R]
}

func fuse[R any](answers [][]Ranked[R], place func(*R) Place) []Ranked[R] {
	var documents []*fusedDocument[R]
	byPath := make(map[string]*fusedDocument[R])
	byPlace := make(map[Place]*fusedRow[R])
	for answer, rows := range answers {
		counted := make(map[string]bool, len(rows))
		for i := range rows {
			at := place(&rows[i].Row)
			document := byPath[at.Document]
			if document == nil {
				document = &fusedDocument[R]{}
				byPath[at.Document] = document
				documents = append(documents, document)
			}
			if !counted[at.Document] {
				document.add(len(counted), answer)
				counted[at.Document] = true
			}
			row := byPlace[at]
			if row == nil {
				row = &fusedRow[R]{anchored: at.Anchor != ""}
				byPlace[at] = row
				document.rows = append(document.rows, row)
			}
			if row.add(i, answer) {
				row.Row = rows[i].Row
			}
			row.Full = row.Full || rows[i].Full
		}
	}
	slices.SortStableFunc(documents, func(a, b *fusedDocument[R]) int { return a.compare(&b.support) })
	fused := make([]Ranked[R], 0, len(byPlace))
	for _, document := range documents {
		slices.SortStableFunc(document.rows, func(a, b *fusedRow[R]) int {
			if a.anchored != b.anchored {
				if a.anchored {
					return -1
				}
				return 1
			}
			return a.compare(&b.support)
		})
		fused = append(fused, document.rows[0].Ranked)
	}
	for _, document := range documents {
		for _, row := range document.rows[1:] {
			fused = append(fused, row.Ranked)
		}
	}
	return fused
}

func leadWithFull[R any](fused, first []Ranked[R], place func(*R) Place) {
	if len(first) == 0 || !first[0].Full {
		return
	}
	lead := place(&first[0].Row)
	at := slices.IndexFunc(fused, func(r Ranked[R]) bool { return place(&r.Row) == lead })
	row := fused[at]
	copy(fused[1:at+1], fused[:at])
	fused[0] = row
}
