package mcpfmt

import (
	"strings"
	"testing"
)

func TestWordingsNoteListsRowRanges(t *testing.T) {
	for want, partial := range map[string][]int{
		"merged from 3 wordings":                                             nil,
		"merged from 3 wordings; rows matching only some terms: 2":           {2},
		"merged from 3 wordings; rows matching only some terms: 1-3, 5, 7-8": {1, 2, 3, 5, 7, 8},
	} {
		if got := WordingsNote(3, 3, partial); got != "\nnote: "+want+"\n" {
			t.Errorf("WordingsNote(3, %v) = %q, want %q", partial, got, want)
		}
	}
}

func TestWordingFailuresNote(t *testing.T) {
	if note := WordingFailuresNote(nil); note != "" {
		t.Errorf("no failure noted as %q", note)
	}
	if note := WordingsNote(1, 2, nil); note != "\nnote: merged from 1 of 2 wordings\n" {
		t.Errorf("one of two answered: %q", note)
	}
	failures := []WordingFailure{
		{Wording: strings.Repeat("w", 400), Reason: "a\n b " + strings.Repeat("é", 4000), Worlds: []string{"team-a", "team-b"}},
		{Wording: "door", Reason: "x"}, {Wording: "door", Reason: "y"},
	}
	want := "\nnote: no answer for \"" + strings.Repeat("w", 60) + "...\" in team-a, team-b: a b " + strings.Repeat("é", 252) + "...; \"door\": x; \"door\": y; " + NotAbsence + "\n"
	if note := WordingFailuresNote(failures); note != want || FailedWordings(failures) != 2 {
		t.Errorf("note = %q, %d wordings; want %q, 2", note, FailedWordings(failures), want)
	}
}
