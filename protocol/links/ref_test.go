package links

import (
	"strings"
	"testing"
)

func TestRefNamesWhatTheClientGraphResolves(t *testing.T) {
	const doc = "/plans/q3/index.md"
	tests := []struct{ dest, want string }{
		{"/adr/0001.md", "/adr/0001.md"},
		{"/adr/../adr//0001.md#context", "/adr/0001.md"},
		{"/adr/0001.md?x=1", "/adr/0001.md"},
		{"../../adr/0001.md", "/adr/0001.md"},
		{"sibling.md", "/plans/q3/sibling.md"},
		{"./sibling.md", "/plans/q3/sibling.md"},
		{"..", "/plans/"},
		{".", "/plans/q3/"},
		{"//Soul.Example/a.md", "mark://soul.example/a.md"},
		{"/a%20b.md", "/a b.md"},
		{"a%20b.md", "/plans/q3/a b.md"},
		{"/100%.md", "/100%.md"},
		{"/adr/", "/adr/"},
		{"mark://Soul.Example:6309/adr/0001.md#x", "mark://soul.example/adr/0001.md"},
		{"MARK://soul.example/adr/0001.md", "mark://soul.example/adr/0001.md"},
		{"mark://soul.example/a%20b.md", "mark://soul.example/a b.md"},
		{"mark://soul.example/adr/../a.md", "mark://soul.example/a.md"},
		{"mark://soul.example", "mark://soul.example/"},
		{"mark://", ""},
		{"https://example.com/a.md", ""},
		{"mailto:a@example.com", ""},
		{"#local", ""},
		{"", ""},
	}
	for _, tt := range tests {
		ref := ParseRef(tt.dest)
		if ref.External() != (tt.want == "") || ref.In(doc) != tt.want {
			t.Errorf("ParseRef(%q).In = %q (external %v), want %q", tt.dest, ref.In(doc), ref.External(), tt.want)
		}
		if bare := strings.TrimSuffix(tt.want, "/"); ref.Document(doc) != bare || bare != "" && !ref.Names(doc, bare) {
			t.Errorf("ParseRef(%q).Document = %q, want %q", tt.dest, ref.Document(doc), bare)
		}
		if ref.Names(doc, "/elsewhere/0001.md") || ref.Names(doc, "") {
			t.Errorf("ParseRef(%q) names a document it does not link to", tt.dest)
		}
	}
}
