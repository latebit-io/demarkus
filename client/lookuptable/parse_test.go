package lookuptable

import (
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

// The input is what the server renders, so parser and producer cannot drift.
func TestParseTableReadsServerRendering(t *testing.T) {
	rows := []render.LookupRow{
		{Path: "/a_b.md", Anchor: "sec", Importance: 0.9, Title: "Pipes | and [brackets]", Tags: []string{"x", "y"}, Snippet: "a hit\nwrapped", Pins: []string{"/s.md/v2", "https://h/o/r/tree/abc1234/x_y"},
			Links: []protocol.DocLink{{Count: 2, Anchor: "sec_a", Label: "a | b"}, {Rel: "amends", Count: 1}}},
		{Path: "/plain.md", Importance: 0, Title: "Plain", Tags: nil},
	}
	for _, c := range []render.Columns{{}, {Snippet: true}, {Pins: true}, {Links: true}, {Snippet: true, Pins: true}, {Snippet: true, Pins: true, Links: true}} {
		var b strings.Builder
		b.WriteString(render.LookupHeading("q", "/"))
		b.WriteString(render.LookupHeader(c))
		for i := range rows {
			b.WriteString(render.LookupRowLine(&rows[i], c))
		}
		table, err := ParseTable(b.String())
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if table.Columns != c || len(table.Rows) != len(rows) {
			t.Fatalf("%+v: table = %+v", c, table)
		}
		got := table.Rows[0]
		if got.Path != "/a_b.md" || got.Anchor != "sec" || got.Importance != 0.9 || got.Title != "Pipes | and [brackets]" || got.Tags != "x, y" {
			t.Errorf("%+v: row = %+v", c, got)
		}
		if wantSnippet := map[bool]string{false: "", true: "a hit wrapped"}[c.Snippet]; got.Snippet != wantSnippet {
			t.Errorf("%+v: snippet = %q, want %q", c, got.Snippet, wantSnippet)
		}
		if wantPins := map[bool]string{false: "", true: "/s.md/v2, https://h/o/r/tree/abc1234/x_y"}[c.Pins]; got.Pins != wantPins {
			t.Errorf("%+v: pins = %q, want %q", c, got.Pins, wantPins)
		}
		if wantLinks := map[bool][]protocol.DocLink{true: rows[0].Links}[c.Links]; !slices.Equal(got.Links, wantLinks) {
			t.Errorf("%+v: links = %+v, want %+v", c, got.Links, wantLinks)
		}
	}
}

func TestParseTableRejectsMalformed(t *testing.T) {
	header := render.LookupHeader(render.Columns{})
	tests := []struct {
		name string
		body string
	}{
		{name: "no table", body: "# Lookup\n\nnothing here\n"},
		{name: "wrong width", body: header + "| /a.md | 0.50 | T |\n"},
		{name: "importance out of range", body: header + "| /a.md | 1.50 | T | x |\n"},
		{name: "importance not a number", body: header + "| /a.md | high | T | x |\n"},
		{name: "relative path", body: header + "| a.md | 0.50 | T | x |\n"},
		{name: "pins row under catalog header", body: header + "| /a.md | 0.50 | T | x | /s.md/v1 |\n"},
		{name: "pins before snippet", body: "| Path | Importance | Title | Tags | Pins | Snippet |\n|---|---|---|---|---|---|\n| /a.md | 0.50 | T | x | p | s |\n"},
		{name: "links before pins", body: "| Path | Importance | Title | Tags | Links | Pins |\n|---|---|---|---|---|---|\n| /a.md | 0.50 | T | x | 1::: | p |\n"},
		{name: "links unreadable", body: render.LookupHeader(render.Columns{Links: true}) + "| /a.md | 0.50 | T | x | amends |\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseTable(tt.body); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestParseTableStopsAtNotes(t *testing.T) {
	answer := render.Lookup{Query: "payroll", Scope: "/", Match: protocol.MatchBody, Unmatched: []string{"payroll", "a|b"}, LeftOut: 2}
	for want, rows := range map[int][]render.LookupRow{0: nil, 1: {{Path: "/a.md", Title: "A"}}} {
		table, err := ParseTable(answer.Response(rows).Body)
		if err != nil || len(table.Rows) != want {
			t.Errorf("%d rows, err %v; want %d", len(table.Rows), err, want)
		}
	}
}
