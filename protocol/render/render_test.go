package render

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
)

func TestEscapeRoundTrip(t *testing.T) {
	tests := []string{"", "plain", `a|b`, `back\slash`, "[x](y) *b* _i_ `c` ~s~ #h", `\|`, "trailing\\"}
	for _, in := range tests {
		t.Run(in, func(t *testing.T) {
			if got := Unescape(Escape(in)); got != in {
				t.Errorf("Unescape(Escape(%q)) = %q", in, got)
			}
		})
	}
}

func TestEscapeCellFoldsLineBreaks(t *testing.T) {
	for _, in := range []string{"a\nb", "a\r\nb", "a\rb"} {
		if got := EscapeCell(in); got != "a b" {
			t.Errorf("EscapeCell(%q) = %q, want one space", in, got)
		}
	}
}

func TestListShapes(t *testing.T) {
	tests := []struct{ name, got, want string }{
		{"root heading", IndexHeading("/"), "\n# Index of /\n\n"},
		{"heading gains slash", IndexHeading("/docs"), "\n# Index of /docs/\n\n"},
		{"heading keeps slash", IndexHeading("/docs/"), "\n# Index of /docs/\n\n"},
		{"file", EntryLine("a b_c.md", false), "- [a b\\_c.md](a%20b_c.md)\n"},
		{"directory", EntryLine("sub", true), "- [sub/](sub/)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestLookupShapes(t *testing.T) {
	row := &LookupRow{Path: "/a_b.md", Anchor: "sec-1", Importance: 0.5, Title: "T|itle\nmore", Tags: []string{"x", "y"}, Snippet: "hit", Pins: []string{"/s.md/v2", "https://h/o/r/tree/abc1234/x_y"}}
	tests := []struct{ name, got, want string }{
		{"catalog row drops snippet and pins", LookupRowLine(row, Columns{}), "| /a\\_b.md#sec-1 | 0.50 | T\\|itle more | x, y |\n"},
		{"body row", LookupRowLine(row, Columns{Snippet: true}), "| /a\\_b.md#sec-1 | 0.50 | T\\|itle more | x, y | hit |\n"},
		{"pins row", LookupRowLine(row, Columns{Pins: true}), "| /a\\_b.md#sec-1 | 0.50 | T\\|itle more | x, y | /s.md/v2, https://h/o/r/tree/abc1234/x\\_y |\n"},
		{"body and pins row", LookupRowLine(row, Columns{Snippet: true, Pins: true}), "| /a\\_b.md#sec-1 | 0.50 | T\\|itle more | x, y | hit | /s.md/v2, https://h/o/r/tree/abc1234/x\\_y |\n"},
		{"pins header", LookupHeader(Columns{Snippet: true, Pins: true}), "| Path | Importance | Title | Tags | Snippet | Pins |\n|------|------------|-------|------|---------|------|\n"},
		{"heading", LookupHeading("q", "/s/"), "\n# Lookup matches for \"q\" in /s/\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
	if strings.Count(LookupHeader(Columns{Snippet: true}), "|")-strings.Count(LookupHeader(Columns{}), "|") != 2 {
		t.Error("body header must add exactly one column to both header lines")
	}
}

func TestVersionsShapes(t *testing.T) {
	when := time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC)
	if got, want := VersionLine("/a b.md", 3, when), "- [v3](%2Fa%20b.md/v3) - 2026-09-20T10:00:00Z\n"; got != want {
		t.Errorf("VersionLine = %q, want %q", got, want)
	}
	if got, want := VersionsHeading("/a_b.md"), "\n# Version History: /a\\_b.md\n\n"; got != want {
		t.Errorf("VersionsHeading = %q, want %q", got, want)
	}
}

func TestLookupResponse(t *testing.T) {
	row := LookupRow{Path: "/a.md", Importance: 0.5, Title: "A | b", Tags: []string{"x", "y"}, Snippet: "line\nbreak"}
	tests := []struct {
		name      string
		match     string
		anchor    string
		wantMatch bool
		wantLine  string
	}{
		{"match not carried", "", "", false, "| /a.md | 0.50 | A \\| b | x, y |\n"},
		{"catalog echoed", protocol.MatchCatalog, "", true, "| /a.md | 0.50 | A \\| b | x, y |\n"},
		{"body table", protocol.MatchBody, "sec", true, "| /a.md#sec | 0.50 | A \\| b | x, y | line break |\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row.Anchor = tt.anchor
			resp := LookupResponse("q", "/", []LookupRow{row}, tt.match)
			if _, ok := resp.Metadata["match"]; ok != tt.wantMatch || resp.Metadata["matches"] != "1" || resp.Metadata["total"] != "1" {
				t.Errorf("metadata = %v", resp.Metadata)
			}
			if !strings.HasSuffix(resp.Body, tt.wantLine) {
				t.Errorf("body = %q, want suffix %q", resp.Body, tt.wantLine)
			}
		})
	}
}

func TestVersionsResponse(t *testing.T) {
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	history := []VersionEntry{{Version: 2, Modified: when}, {Version: 1, Modified: when}}
	tests := []struct {
		name       string
		versions   []VersionEntry
		chainValid bool
		want       map[string]string
	}{
		{"valid chain", history, true, map[string]string{"total": "2", "current": "2", "chain-valid": "true"}},
		{"broken chain", history, false, map[string]string{"total": "2", "current": "2", "chain-valid": "false", "chain-error": ChainErrorMessage}},
		{"no versions", nil, true, map[string]string{"total": "0", "current": "0", "chain-valid": "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := VersionsResponse("/doc.md", tt.versions, tt.chainValid)
			if len(resp.Metadata) != len(tt.want) {
				t.Errorf("metadata = %v, want %v", resp.Metadata, tt.want)
			}
			for k, v := range tt.want {
				if resp.Metadata[k] != v {
					t.Errorf("metadata[%q] = %q, want %q", k, resp.Metadata[k], v)
				}
			}
			if got := strings.Count(resp.Body, "\n- [v"); got != len(tt.versions) {
				t.Errorf("body lists %d versions, want %d:\n%s", got, len(tt.versions), resp.Body)
			}
		})
	}
}

func TestPartialNote(t *testing.T) {
	for _, tt := range []struct {
		allTerms, rows int
		want           string
	}{
		{0, 0, ""},
		{3, 3, ""},
		{5, 3, ""},
		{0, 2, "\nnote: no section matches every term; all rows match only some terms\n"},
		{2, 3, "\nnote: rows after the first 2 match only some terms\n"},
	} {
		if got := PartialNote(tt.allTerms, tt.rows); got != tt.want {
			t.Errorf("PartialNote(%d, %d) = %q, want %q", tt.allTerms, tt.rows, got, tt.want)
		}
	}
}

func TestLeftOutNote(t *testing.T) {
	for sections, want := range map[int]string{
		0: "",
		4: "\nnote: sections left out for holding too few of the query words: 4; search fewer words, or the catalog\n",
	} {
		if got := LeftOutNote(sections, nil); got != want {
			t.Errorf("LeftOutNote(%d) = %q, want %q", sections, got, want)
		}
	}
}

func TestLeftOutNoteNamesClosest(t *testing.T) {
	misses := []protocol.NearMiss{{Terms: 2, Path: "/notes/due_dates, old #1 50%.md", Anchor: "late-fees"}, {Terms: 1, Path: "/bare.md"}}
	resp := Lookup{Query: "q", Scope: "/", Match: protocol.MatchBody, LeftOut: 5, Closest: misses}.Response(nil)
	want := "\nnote: sections left out for holding too few of the query words: 5; closest: " + `/notes/due\_dates, old \#1 50%.md#late-fees, /bare.md` + "; fetch any that fits, search fewer words, or the catalog\n"
	if !strings.HasSuffix(resp.Body, want) {
		t.Errorf("note: want %q in:\n%s", want, resp.Body)
	}
	header := resp.Metadata["left-out-closest"]
	if want := "2:/notes/due_dates,%20old%20%231%2050%25.md#late-fees 1:/bare.md"; header != want {
		t.Errorf("header = %q, want %q", header, want)
	}
	if got, err := protocol.ParseNearMisses(header); err != nil || !slices.Equal(got, misses) {
		t.Errorf("ParseNearMisses(%q) = %v, %v; want %v", header, got, err, misses)
	}
	if _, sent := (Lookup{Match: protocol.MatchBody, LeftOut: 5}).Response(nil).Metadata["left-out-closest"]; sent {
		t.Error("header sent without names")
	}
}

func TestLookupLeftOutHeader(t *testing.T) {
	for _, tt := range []struct {
		match   string
		leftOut int
		want    string
	}{{protocol.MatchBody, 4, "4"}, {protocol.MatchBody, 0, ""}, {protocol.MatchCatalog, 4, ""}} {
		resp := Lookup{Query: "q", Scope: "/", Match: tt.match, LeftOut: tt.leftOut}.Response(nil)
		if got := resp.Metadata["left-out"]; got != tt.want || strings.Contains(resp.Body, "left out") != (tt.want != "") {
			t.Errorf("%s with %d: header %q, body:\n%s", tt.match, tt.leftOut, got, resp.Body)
		}
	}
}

func TestUnmatchedNote(t *testing.T) {
	for want, terms := range map[string][]string{
		"": nil,
		"\nnote: matched nothing in the documents searched, reword or drop: payroll, a\\|b\n": {"payroll", "a|b"},
	} {
		if got := UnmatchedNote(terms); got != want {
			t.Errorf("UnmatchedNote(%q) = %q, want %q", terms, got, want)
		}
	}
}

func TestWeakRowsFollowTheAnswer(t *testing.T) {
	rows := []LookupRow{{Path: "/a.md", Title: "A"}}
	weak := []LookupRow{{Path: "/b.md", Anchor: "x", Title: "B", Snippet: "one | two", Terms: 2}, {Path: "/c.md", Title: "C", Terms: 1}}
	lookup := Lookup{Query: "q", Scope: "/", Match: protocol.MatchBody, Total: 1, LeftOut: 2}
	before, after := lookup.Response(rows), lookup.Response(rows, weak...)
	answer, table := SplitWeak(after.Body)
	if answer != before.Body || after.Metadata["matches"] != "1" || after.Metadata["total"] != "1" || after.Metadata["weak-terms"] != "2 1" {
		t.Errorf("weak rows changed the answer: %v\n%s", after.Metadata, after.Body)
	}
	if !strings.HasSuffix(table, "| /b.md#x | 0.00 | B |  | one \\| two |\n| /c.md | 0.00 | C |  |  |\n") {
		t.Errorf("weak table:\n%s", table)
	}
	if _, sent := before.Metadata["weak-terms"]; sent {
		t.Error("weak-terms sent without weak rows")
	}
	if answer, table := SplitWeak(before.Body); answer != before.Body || table != "" {
		t.Errorf("SplitWeak cut an answer without weak rows: %q", table)
	}
}
