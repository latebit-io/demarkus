package catalog

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// mustLookup runs a lookup and fails the test on error (the in-memory catalog
// never returns one; the signature exists for the LookupCatalog seam).
func mustLookup(t *testing.T, c *Catalog, query string, opts Options) []Result {
	t.Helper()
	return mustMatches(t, c, query, opts).Rows
}

func mustMatches(t *testing.T, c *Catalog, query string, opts Options) Matches {
	t.Helper()
	matches, err := c.Lookup(query, opts)
	if err != nil {
		t.Fatalf("Lookup(%q): %v", query, err)
	}
	return matches
}

// paths returns the result paths in order, for concise assertions.
func paths(rs []Result) []string {
	out := make([]string, len(rs))
	for i := range rs {
		r := &rs[i]
		out[i] = r.Path
	}
	return out
}

func equalPaths(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSetRemoveLen(t *testing.T) {
	c := New()
	if c.Len() != 0 {
		t.Fatalf("new catalog len = %d", c.Len())
	}
	c.Set(&Entry{Path: "/a.md", Tags: []string{"go"}})
	c.Set(&Entry{Path: "/b.md", Tags: []string{"go"}})
	if c.Len() != 2 {
		t.Fatalf("len after 2 sets = %d", c.Len())
	}
	// Set on the same path replaces, not appends.
	c.Set(&Entry{Path: "/a.md", Tags: []string{"rust"}})
	if c.Len() != 2 {
		t.Fatalf("len after replace = %d", c.Len())
	}
	c.Remove("/a.md")
	if c.Len() != 1 {
		t.Fatalf("len after remove = %d", c.Len())
	}
	c.Remove("/missing.md") // no-op
	if c.Len() != 1 {
		t.Fatalf("len after removing missing = %d", c.Len())
	}
}

func TestLookupMatching(t *testing.T) {
	c := New()
	c.Set(&Entry{Path: "/tagged.md", Tags: []string{"auth", "go"}, Title: "Unrelated"})
	c.Set(&Entry{Path: "/titled.md", Tags: []string{"misc"}, Title: "Auth Middleware Design"})
	c.Set(&Entry{Path: "/none.md", Tags: []string{"misc"}, Title: "Unrelated"})
	c.Set(&Entry{Path: "/rates.md", Tags: []string{"Harrow-Fuels", "smart-meter"}, Title: "Last one stays in force"})

	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{"tag match", "auth", []string{"/tagged.md", "/titled.md"}}, // title substring also matches
		{"title substring", "middleware", []string{"/titled.md"}},
		{"case insensitive", "AUTH", []string{"/tagged.md", "/titled.md"}},
		{"one part of a tag", "harrow", []string{"/rates.md"}},
		{"parts of one tag", "fuels harrow", []string{"/rates.md"}},
		{"whole hyphenated tag", "harrow-fuels", []string{"/rates.md"}},
		{"less than a part", "art", nil},
		{"more than a part", "fuels-smart", nil},
		{"no match", "kubernetes", nil},
		{"empty query", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := paths(mustLookup(t, c, tt.query, Options{}))
			if !equalPaths(got, tt.want) {
				t.Errorf("Lookup(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestLookupRanking(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New()
	// Matches one term, high importance.
	c.Set(&Entry{Path: "/one-term.md", Tags: []string{"auth"}, Importance: 0.99, Modified: recent})
	// Matches both terms — score should win over importance.
	c.Set(&Entry{Path: "/two-terms.md", Tags: []string{"auth", "middleware"}, Importance: 0.1, Modified: old})
	// Same score (1) as one-term but lower importance.
	c.Set(&Entry{Path: "/also-one.md", Tags: []string{"middleware"}, Importance: 0.5, Modified: recent})

	got := paths(mustLookup(t, c, "auth middleware", Options{}))
	want := []string{"/two-terms.md", "/one-term.md", "/also-one.md"}
	if !equalPaths(got, want) {
		t.Errorf("ranking = %v, want %v", got, want)
	}
}

func TestLookupRankingTiebreaks(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New()
	// All score 1 and importance 0.5: newer first, then path ascending.
	c.Set(&Entry{Path: "/b.md", Tags: []string{"go"}, Importance: 0.5, Modified: recent})
	c.Set(&Entry{Path: "/a.md", Tags: []string{"go"}, Importance: 0.5, Modified: recent})
	c.Set(&Entry{Path: "/c.md", Tags: []string{"go"}, Importance: 0.5, Modified: old})

	got := paths(mustLookup(t, c, "go", Options{}))
	want := []string{"/a.md", "/b.md", "/c.md"} // a,b newer (path tiebreak), c oldest last
	if !equalPaths(got, want) {
		t.Errorf("tiebreak = %v, want %v", got, want)
	}
}

func TestLookupScope(t *testing.T) {
	c := New()
	c.Set(&Entry{Path: "/docs/a.md", Tags: []string{"go"}})
	c.Set(&Entry{Path: "/docs/sub/b.md", Tags: []string{"go"}})
	c.Set(&Entry{Path: "/other/c.md", Tags: []string{"go"}})

	tests := []struct {
		name  string
		scope string
		want  []string
	}{
		{"root", "/", []string{"/docs/a.md", "/docs/sub/b.md", "/other/c.md"}},
		{"empty is root", "", []string{"/docs/a.md", "/docs/sub/b.md", "/other/c.md"}},
		{"subtree", "/docs/", []string{"/docs/a.md", "/docs/sub/b.md"}},
		{"subtree no trailing slash", "/docs", []string{"/docs/a.md", "/docs/sub/b.md"}},
		{"deeper subtree", "/docs/sub", []string{"/docs/sub/b.md"}},
		{"no prefix collision", "/oth", nil}, // must not match /other by raw prefix
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := paths(mustLookup(t, c, "go", Options{Scope: tt.scope}))
			if !equalPaths(got, tt.want) {
				t.Errorf("scope %q = %v, want %v", tt.scope, got, tt.want)
			}
		})
	}
}

// Total counts every admitted match, kept or cut by Max.
func TestLookupTotal(t *testing.T) {
	c := New()
	for _, p := range []string{"/a.md", "/b.md", "/c.md", "/d.md"} {
		c.Set(&Entry{Path: p, Tags: []string{"go"}, Importance: 0.5})
	}
	c.Set(&Entry{Path: "/other.md", Tags: []string{"rust"}, Importance: 0.5})
	hideA := func(p string) bool { return p == "/a.md" }
	rust, err := ParseFilter("tag=rust")
	if err != nil {
		t.Fatalf("ParseFilter: %v", err)
	}
	tests := []struct {
		name        string
		query       string
		opts        Options
		rows, total int
	}{
		{name: "cut by max", query: "go", opts: Options{Max: 2}, rows: 2, total: 4},
		{name: "max zero is uncapped", query: "go", rows: 4, total: 4},
		{name: "match all", query: "*", opts: Options{Max: 1}, rows: 1, total: 5},
		{name: "skipped rows not counted", query: "go", opts: Options{Max: 1, Skip: hideA}, rows: 1, total: 3},
		{name: "filtered rows not counted", query: "*", opts: Options{Filter: rust}, rows: 1, total: 1},
		{name: "empty scope", query: "*", opts: Options{Scope: "/nowhere/"}, rows: 0, total: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mustMatches(t, c, tt.query, tt.opts)
			if len(got.Rows) != tt.rows || got.Total != tt.total {
				t.Errorf("rows %d total %d, want %d and %d", len(got.Rows), got.Total, tt.rows, tt.total)
			}
		})
	}
}

func TestLookupWithFilter(t *testing.T) {
	c := New()
	c.Set(&Entry{Path: "/broker.md", Tags: []string{"go"}, Metadata: map[string]string{"project": "broker"}})
	c.Set(&Entry{Path: "/universe.md", Tags: []string{"go"}, Metadata: map[string]string{"project": "universe"}})

	preds, err := ParseFilter("project=broker")
	if err != nil {
		t.Fatal(err)
	}
	got := paths(mustLookup(t, c, "go", Options{Filter: preds}))
	want := []string{"/broker.md"}
	if !equalPaths(got, want) {
		t.Errorf("filtered lookup = %v, want %v", got, want)
	}
}

func TestLookupScorePopulated(t *testing.T) {
	c := New()
	c.Set(&Entry{Path: "/two.md", Tags: []string{"auth", "middleware"}})
	got := mustLookup(t, c, "auth middleware", Options{})
	if len(got) != 1 || got[0].Score != 2 {
		t.Fatalf("expected one result with score 2, got %+v", got)
	}
}

func TestLookupMatchAll(t *testing.T) {
	c := New()
	c.Set(&Entry{Path: "/low.md", Tags: []string{"go"}, Importance: 0.2})
	c.Set(&Entry{Path: "/hub.md", Tags: []string{"hub"}, Importance: 0.9})
	c.Set(&Entry{Path: "/mid.md", Tags: []string{"rust"}, Importance: 0.5})
	c.Set(&Entry{Path: "/docs/deep.md", Tags: []string{"go"}, Importance: 0.7})

	// "*" returns every catalogued doc, importance-ranked (scores all zero,
	// so the tiebreak chain starts at importance).
	got := paths(mustLookup(t, c, "*", Options{}))
	want := []string{"/hub.md", "/docs/deep.md", "/mid.md", "/low.md"}
	if !equalPaths(got, want) {
		t.Fatalf("match-all order = %v, want %v", got, want)
	}

	// Scope and filters still narrow the universe.
	if got := paths(mustLookup(t, c, "*", Options{Scope: "/docs/"})); !equalPaths(got, []string{"/docs/deep.md"}) {
		t.Errorf("scoped match-all = %v", got)
	}
	preds, perr := ParseFilter("tag=go")
	if perr != nil {
		t.Fatalf("ParseFilter: %v", perr)
	}
	if got := paths(mustLookup(t, c, "*", Options{Filter: preds})); !equalPaths(got, []string{"/docs/deep.md", "/low.md"}) {
		t.Errorf("filtered match-all = %v", got)
	}
	// Max caps it like any lookup.
	if got := paths(mustLookup(t, c, "*", Options{Max: 1})); !equalPaths(got, []string{"/hub.md"}) {
		t.Errorf("capped match-all = %v", got)
	}
	// Whitespace-padded star still counts; a star mixed with other terms is
	// a normal query (star becomes a literal term) — "go" matches its two
	// docs, NOT the whole catalog.
	if got := paths(mustLookup(t, c, "  *  ", Options{})); len(got) != 4 {
		t.Errorf("padded star = %v", got)
	}
	if got := paths(mustLookup(t, c, "* go", Options{})); len(got) != 2 {
		t.Errorf("star-with-terms must behave as a term query, got %v", got)
	}
}

// A bounded lookup keeps only its best results as it scans, and returns
// exactly what sorting every match and cutting would.
func TestBoundedLookupEqualsSortAndCut(t *testing.T) {
	c := New()
	base := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	for n := range 500 {
		c.Set(&Entry{
			Path:       fmt.Sprintf("/docs/%03d.md", n),
			Title:      fmt.Sprintf("Agent Run %d", n%7),
			Tags:       []string{"Agent", fmt.Sprintf("t%d", n%3)},
			Importance: float64(n%5) / 4,
			Modified:   base.Add(time.Duration(n%11) * time.Minute),
		})
	}
	for _, query := range []string{"agent", "agent t1", "run 3", "*"} {
		all := mustLookup(t, c, query, Options{})
		bounded := mustLookup(t, c, query, Options{Max: 20})
		if want := all[:min(20, len(all))]; !reflect.DeepEqual(bounded, want) {
			t.Errorf("Lookup(%q, max 20) differs from the first 20 of all %d", query, len(all))
		}
	}
}

// Scoring an ASCII entry allocates nothing, since it runs on every entry a
// lookup scans; a non-ASCII title is still matched case-insensitively.
func TestMatchScoreAllocatesNothingForASCII(t *testing.T) {
	e := &Entry{Title: "Agent Run Observation", Tags: []string{"Agent", "graph-store"}}
	terms := []string{"agent", "observation", "store", "missing"}
	if allocations := testing.AllocsPerRun(100, func() { matchScore(e, terms) }); allocations != 0 {
		t.Errorf("matchScore allocated %v times per call, want 0", allocations)
	}
	if got := matchScore(e, terms); got != 3 {
		t.Errorf("matchScore = %d, want 3", got)
	}
	if got := matchScore(&Entry{Title: "Übersicht der Läufe", Tags: []string{"Straße"}}, []string{"übersicht", "straße"}); got != 2 {
		t.Errorf("non-ASCII matchScore = %d, want 2", got)
	}
}

// Skip drops a row before Max counts it, so skipped rows never crowd out the rest.
func TestSkipAppliesBeforeMax(t *testing.T) {
	c := New()
	c.Set(&Entry{Path: "/hidden.md", Importance: 0.9})
	c.Set(&Entry{Path: "/shown.md", Importance: 0.1})
	rows := mustLookup(t, c, "*", Options{Max: 1, Skip: func(p string) bool { return p == "/hidden.md" }})
	if len(rows) != 1 || rows[0].Path != "/shown.md" {
		t.Errorf("rows = %+v, want /shown.md alone", rows)
	}
}

func TestSectionCells(t *testing.T) {
	short := strings.Repeat("a", namedAnchorBytes)
	tests := []struct {
		name                         string
		anchor, heading              string
		wantAnchor, wantDisplayTitle string
	}{
		{"bare path", "", "", "", "Doc"},
		{"at both caps", short, strings.Repeat("h", headingBytes), short, "Doc › " + strings.Repeat("h", headingBytes)},
		{"over both caps", short + "a", strings.Repeat("h", headingBytes+1), "", "Doc › " + strings.Repeat("h", headingBytes)},
		{"cut on a rune boundary", "a", strings.Repeat("h", headingBytes-1) + "é", "a", "Doc › " + strings.Repeat("h", headingBytes-1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Result{Title: "Doc", Anchor: tt.anchor, Heading: tt.heading}
			if got := r.LinkAnchor(); got != tt.wantAnchor {
				t.Errorf("LinkAnchor() = %q, want %q", got, tt.wantAnchor)
			}
			if got := r.DisplayTitle(); got != tt.wantDisplayTitle {
				t.Errorf("DisplayTitle() = %q, want %q", got, tt.wantDisplayTitle)
			}
		})
	}
}
