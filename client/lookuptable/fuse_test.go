package lookuptable

import (
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
)

func answerOf(full int, rows ...string) Answer[string] {
	out := Answer[string]{Rows: make([]Ranked[string], len(rows))}
	for i, row := range rows {
		out.Rows[i] = Ranked[string]{Row: row, Full: i < full}
	}
	return out
}

func TestMerge(t *testing.T) {
	for name, tt := range map[string]struct {
		answers []Answer[string]
		want    []string
		partial []int
	}{
		"no answers": {},
		"one answer keeps its order, one row per document first": {
			answers: []Answer[string]{answerOf(3, "/a.md#x", "/a.md#y", "/b.md#z")},
			want:    []string{"/a.md#x", "/b.md#z", "/a.md#y"},
		},
		"a document several answers name beats one answer's first": {
			answers: []Answer[string]{answerOf(0, "/a.md#1", "/shared.md#s"), answerOf(0, "/b.md#1", "/shared.md#s")},
			want:    []string{"/shared.md#s", "/a.md#1", "/b.md#1"},
			partial: []int{1, 2, 3},
		},
		"different sections of a document add up": {
			answers: []Answer[string]{answerOf(0, "/a.md#1", "/shared.md#s"), answerOf(0, "/b.md#1", "/shared.md#t")},
			want:    []string{"/shared.md#s", "/a.md#1", "/b.md#1", "/shared.md#t"},
			partial: []int{1, 2, 3, 4},
		},
		"many rows in one answer count once": {
			answers: []Answer[string]{answerOf(0, "/a.md#1", "/long.md#1", "/long.md#2", "/long.md#3")},
			want:    []string{"/a.md#1", "/long.md#1", "/long.md#2", "/long.md#3"},
			partial: []int{1, 2, 3, 4},
		},
		"a section stands for its document before the bare path": {
			answers: []Answer[string]{answerOf(1, "/a.md"), answerOf(0, "/b.md#1", "/a.md#s")},
			want:    []string{"/a.md#s", "/b.md#1", "/a.md"},
			partial: []int{1, 2},
		},
		"a row reads as the answer ranking it best has it": {
			answers: []Answer[string]{answerOf(0, "/b.md#1", "/a.md#s first"), answerOf(0, "/a.md#s second")},
			want:    []string{"/a.md#s second", "/b.md#1"},
			partial: []int{1, 2},
		},
		"full in any answer is full": {
			answers: []Answer[string]{answerOf(0, "/a.md#s"), answerOf(1, "/a.md#s")},
			want:    []string{"/a.md#s"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			merged := Merge(tt.answers, func(r *string) Place {
				location, _, _ := strings.Cut(*r, " ")
				document, anchor, _ := strings.Cut(location, "#")
				return Place{Document: document, Anchor: anchor}
			}, false, 10)
			var got []string
			for _, row := range merged.Rows {
				got = append(got, row.Row)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("rows = %q, want %q", got, tt.want)
			}
			if !slices.Equal(merged.Partial, tt.partial) || merged.AllTerms != len(tt.want)-len(tt.partial) {
				t.Errorf("partial = %v, full = %d, want %v", merged.Partial, merged.AllTerms, tt.partial)
			}
		})
	}
}

func TestMergeCountsFullRowsPastTheLimit(t *testing.T) {
	merged := Merge([]Answer[string]{answerOf(3, "/a.md", "/b.md", "/c.md"), answerOf(0, "/d.md", "/e.md")}, func(r *string) Place { return Place{Document: *r} }, false, 2)
	if len(merged.Rows) != 2 || merged.AllTerms != 3 || !slices.Equal(merged.Partial, []int{2}) {
		t.Errorf("merged = %+v, want 2 rows, 3 full, row 2 partial", merged)
	}
}

func TestLeadWithFull(t *testing.T) {
	place := func(r *string) Place { return Place{Document: *r} }
	for name, tt := range map[string]struct {
		first Answer[string]
		want  []string
	}{
		"full row moves up":  {answerOf(1, "/c.md", "/a.md"), []string{"/c.md", "/a.md", "/b.md", "/d.md"}},
		"already first":      {answerOf(1, "/a.md"), []string{"/a.md", "/b.md", "/c.md", "/d.md"}},
		"partial row stays":  {answerOf(0, "/c.md"), []string{"/a.md", "/b.md", "/c.md", "/d.md"}},
		"empty first answer": {Answer[string]{}, []string{"/a.md", "/b.md", "/c.md", "/d.md"}},
	} {
		rows := answerOf(0, "/a.md", "/b.md", "/c.md", "/d.md").Rows
		leadWithFull(rows, tt.first.Rows, place)
		for i := range rows {
			if rows[i].Row != tt.want[i] {
				t.Errorf("%s: row %d = %s, want %s", name, i+1, rows[i].Row, tt.want[i])
			}
		}
	}
}

func TestMergeRanksASectionWithoutAnAnchor(t *testing.T) {
	type cells struct{ path, anchor, title string }
	place := func(c *cells) Place { return PlaceOf(c.path, c.anchor, c.title) }
	intro, section := cells{"/long.md", "intro", "Long › Intro"}, cells{"/long.md", "", "Long › Alpha"}
	retitled := cells{"/long.md", "intro", "Renamed › Intro"}
	whole, renamed := cells{"/long.md", "", "Long"}, cells{"/long.md", "", "Renamed"}
	for name, tt := range map[string]struct {
		first, second []cells
		want          []cells
	}{
		"it stands for its document when ranked best": {[]cells{{"/a.md", "x", "A"}, intro}, []cells{section}, []cells{section, {"/a.md", "x", "A"}, intro}},
		"an anchor outlasts a new title":              {[]cells{intro}, []cells{retitled}, []cells{intro}},
		"a whole document outlasts a new title":       {[]cells{whole}, []cells{renamed}, []cells{whole}},
	} {
		answers := make([]Answer[cells], 2)
		for i, rows := range [][]cells{tt.first, tt.second} {
			for _, row := range rows {
				answers[i].Rows = append(answers[i].Rows, Ranked[cells]{Row: row})
			}
		}
		merged := Merge(answers, place, false, 10).Rows
		got := make([]cells, len(merged))
		for i := range merged {
			got[i] = merged[i].Row
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: rows = %q, want %q", name, got, tt.want)
		}
	}
}

func TestMergeFillsWithWeakRows(t *testing.T) {
	place := func(r *string) Place {
		document, anchor, _ := strings.Cut(*r, "#")
		return Place{Document: document, Anchor: anchor}
	}
	weak := func(a Answer[string], rows ...string) Answer[string] {
		a.Weak, a.LeftOut = answerOf(0, rows...).Rows, len(rows)
		for i, row := range rows {
			a.Weak[i].Terms = len(row)
			at := place(&row)
			a.Closest = append(a.Closest, protocol.NearMiss{Terms: 1, Path: at.Document, Anchor: at.Anchor})
		}
		return a
	}
	nine := strings.Fields("/1 /2 /3 /4 /5 /6 /7 /8 /9")
	for name, tt := range map[string]struct {
		answers []Answer[string]
		limit   int
		want    []string
	}{
		"ranked among themselves, one per document": {
			[]Answer[string]{weak(answerOf(1, "/a.md#1"), "/x.md#1", "/y.md#1"), weak(answerOf(0), "/y.md#2", "/z.md#1")}, 10, []string{"/y.md#2", "/x.md#1", "/z.md#1"},
		},
		"never a document with a row": {
			[]Answer[string]{weak(answerOf(0), "/a.md#weak", "/x.md"), answerOf(1, "/a.md#1")}, 10, []string{"/x.md"},
		},
		"nor one the limit cut": {
			[]Answer[string]{weak(answerOf(2, "/a.md", "/b.md")), weak(answerOf(0), "/b.md#weak")}, 1, nil,
		},
		"as many as the limit leaves": {
			[]Answer[string]{weak(answerOf(1, "/a.md"), "/x.md", "/y.md", "/z.md")}, 3, []string{"/x.md", "/y.md"},
		},
		"up to ten rows in all": {
			[]Answer[string]{weak(answerOf(9, nine...), "/x.md", "/y.md")}, 50, []string{"/x.md"},
		},
	} {
		merged := Merge(tt.answers, place, true, tt.limit)
		var got []string
		for _, row := range merged.Weak {
			got = append(got, row.Row)
			if row.Terms != len(row.Row) {
				t.Errorf("%s: %s holds %d terms, want %d", name, row.Row, row.Terms, len(row.Row))
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: weak = %q, want %q", name, got, tt.want)
		}
		for i := range tt.answers {
			tt.answers[i].Weak = nil
		}
		if plain := Merge(tt.answers, place, true, tt.limit); !slices.Equal(plain.Rows, merged.Rows) || !slices.Equal(plain.Partial, merged.Partial) || plain.AllTerms != merged.AllTerms || plain.LeftOut != merged.LeftOut || !slices.Equal(plain.Closest, merged.Closest) {
			t.Errorf("%s: weak rows changed the answer: %+v, want %+v", name, merged, plain)
		}
	}
}
