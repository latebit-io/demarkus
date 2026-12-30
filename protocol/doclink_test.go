package protocol

import (
	"slices"
	"strings"
	"testing"
)

func TestDocLinksRoundTrip(t *testing.T) {
	links := []DocLink{
		{Count: 2, Anchor: "context", Label: "ADR 0001: a | b, c+d › é"},
		{Rel: "amends", Count: 1},
		{Rel: "odd-key", Count: 1, Label: "line\nbreak"},
	}
	value := FormatDocLinks(links)
	if strings.ContainsAny(value, "|,\n") {
		t.Errorf("value %q holds a character the table escapes", value)
	}
	got, err := ParseDocLinks(value)
	if err != nil || !slices.Equal(got, links) {
		t.Errorf("round trip = %+v, %v; want %+v", got, err, links)
	}
	if got, err := ParseDocLinks(""); err != nil || got != nil {
		t.Errorf("empty = %+v, %v", got, err)
	}
	if got, err := ParseDocLinks("1:amends:::later"); err != nil || len(got) != 1 {
		t.Errorf("a field added later = %+v, %v; want it ignored", got, err)
	}
	if got, err := ParseDocLinks("1:See_Also:: 1:a%0Ab:: 1:amends::"); err != nil || !slices.Equal(got, []DocLink{{Rel: "amends", Count: 1}}) {
		t.Errorf("an invalid predicate = %+v, %v; want it alone dropped", got, err)
	}
	for _, bad := range []string{"1:amends", "x:::", "0:::", "1:%zz::"} {
		if _, err := ParseDocLinks(bad); err == nil {
			t.Errorf("ParseDocLinks(%q) accepted", bad)
		}
	}
}

func TestDocLinkAbsorbKeepsTheFirstLabel(t *testing.T) {
	link := DocLink{Count: 1, Anchor: "top"}
	link.Absorb(DocLink{Count: 1, Anchor: "notes", Label: "first"})
	link.Absorb(DocLink{Count: 3, Anchor: "later", Label: "second"})
	if want := (DocLink{Count: 5, Anchor: "notes", Label: "first"}); link != want {
		t.Errorf("absorbed = %+v, want %+v", link, want)
	}
}
