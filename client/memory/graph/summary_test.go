package graph

import (
	"fmt"
	"strings"
	"testing"
)

func TestSummaryNamesOnlyTheFirstFailures(t *testing.T) {
	g := New()
	g.AddNode(&Node{URL: "mark://w/a.md", Status: "ok"})
	g.AddNode(&Node{URL: "https://example.com", Status: "external"})
	if out := Summary(g, "mark://w/a.md", 2); out != "Crawled 2 nodes, 0 edges from mark://w/a.md\n" {
		t.Errorf("clean crawl = %q", out)
	}
	for i := range 4 {
		g.AddNode(&Node{URL: fmt.Sprintf("mark://w/gone-%d.md", i), Status: "not-found"})
	}
	out := Summary(g, "mark://w/a.md", 2)
	for _, want := range []string{"Not ok (4):\n", "mark://w/gone-0.md", "mark://w/gone-1.md", "  +2 more\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "gone-2.md") || strings.Contains(out, "example.com") {
		t.Errorf("listed past the limit or a followed link:\n%s", out)
	}
}

func TestEdgeSummaryAnnotations(t *testing.T) {
	for want, edge := range map[string]*Edge{
		"mark://w/b.md [supersedes]":                    {To: "mark://w/b.md", Rel: "supersedes"},
		`mark://w/c.md ("Getting started", #intro, x3)`: {To: "mark://w/c.md", Label: "Getting started", Anchor: "intro", Count: 3},
	} {
		if out := edgeSummary(edge); !strings.Contains(out, want) {
			t.Errorf("edge = %q, want %q", out, want)
		}
	}
}
