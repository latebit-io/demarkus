package storetest

import (
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/latebit-io/demarkus/server/internal/catalog"
)

const linkedDecision = "/adr/0001.md"

func linksOpts() catalog.Options {
	return catalog.Options{Filter: []catalog.Predicate{catalog.LinksTo(linkedDecision)}}
}

func testLookupLinksTo(t *testing.T, b LookupBackend) {
	catalogPublish(t, b, linkedDecision, "# One\n\nfour hours\n", nil)
	assertLookup(t, b, "*", linksOpts())
	catalogPublish(t, b, "/adr/0002.md", "# Two\n\n## Context\n\n[ADR 0001](0001.md), [again](/adr/0001.md)\n", map[string]string{"importance": "0.9", "tags": "adr"})
	catalogPublish(t, b, "/plans/a.md", "# Plan\n", map[string]string{"importance": "0.7", "rel-implements": linkedDecision})
	catalogPublish(t, b, "/plans/b.md", "# Other\n\n[two](/adr/0002.md)\n", nil)

	assertLookup(t, b, "*", linksOpts(), "/adr/0002.md", "/plans/a.md")
	got := mustLookup(t, b, "*", linksOpts())
	want := [][]protocol.DocLink{{{Count: 2, Anchor: "context", Label: "ADR 0001"}}, {{Rel: "implements", Count: 1}}}
	for i := range want {
		if len(got) != len(want) || !slices.Equal(got[i].Links(linksOpts().Filter), want[i]) {
			t.Fatalf("links = %+v, want %+v", got, want)
		}
	}

	narrowed := linksOpts()
	narrowed.Scope = "/plans"
	assertLookup(t, b, "*", narrowed, "/plans/a.md")
	assertLookup(t, b, "adr", linksOpts(), "/adr/0002.md")
	inBody := linksOpts()
	inBody.Match = catalog.MatchBody
	if rows := mustLookup(t, b, "context", inBody); len(rows) != 1 || rows[0].Path != "/adr/0002.md" || !slices.Equal(rows[0].Links(inBody.Filter), want[0]) {
		t.Errorf("body mode = %+v, want the one linking section with its links", rows)
	}
}

func testLookupRelatesTo(t *testing.T, b LookupBackend) {
	opts := catalog.Options{Filter: []catalog.Predicate{catalog.RelatesTo(linkedDecision)}}
	catalogPublish(t, b, linkedDecision, "# One\n", nil)
	catalogPublish(t, b, "/adr/0002.md", "# Two\n\n[one](/adr/0001.md)\n", map[string]string{"rel-amends": linkedDecision, "rel-related": linkedDecision + "/v1"})
	catalogPublish(t, b, "/notes.md", "# Notes\n\n[one](/adr/0001.md)\n", nil)
	assertLookup(t, b, "*", opts, "/adr/0002.md")
	want := []protocol.DocLink{{Rel: "amends", Count: 1}, {Rel: "related", Count: 1}}
	if got := mustLookup(t, b, "*", opts); len(got) != 1 || !slices.Equal(got[0].Links(opts.Filter), want) {
		t.Errorf("links = %+v, want %+v alone", got, want)
	}
	catalogPublish(t, b, "/adr/0002.md", "# Two\n", map[string]string{"rel-amends": "", "rel-related": ""})
	assertLookup(t, b, "*", opts)

	catalogPublish(t, b, "/about.md", "# About\n\n[plans](/plans/)\n", map[string]string{"rel-related": "/plans/", "rel-based-on": "/plans/"})
	for _, target := range []string{"/plans", "/plans/"} {
		assertLookup(t, b, "*", catalog.Options{Filter: []catalog.Predicate{catalog.RelatesTo(target)}}, "/about.md")
		assertLookup(t, b, "*", catalog.Options{Filter: []catalog.Predicate{catalog.LinksTo(target)}}, "/about.md")
	}
}

func testLookupLinksToFollowsWrites(t *testing.T, b LookupBackend) {
	catalogPublish(t, b, linkedDecision, "# One\n", nil)
	catalogPublish(t, b, "/notes.md", "# Notes\n", nil)
	assertLookup(t, b, "*", linksOpts())
	catalogPublish(t, b, "/notes.md", "# Notes\n\n[one](/adr/0001.md)\n", nil)
	assertLookup(t, b, "*", linksOpts(), "/notes.md")
	catalogPublish(t, b, "/notes.md", "# Notes\n\nno more\n", map[string]string{"rel-amends": linkedDecision})
	assertLookup(t, b, "*", linksOpts(), "/notes.md")
	catalogArchive(t, b, "/notes.md")
	assertLookup(t, b, "*", linksOpts())
	catalogUnarchive(t, b, "/notes.md")
	assertLookup(t, b, "*", linksOpts(), "/notes.md")
	catalogPublish(t, b, "/notes.md", "# Notes\n", map[string]string{"rel-amends": ""})
	assertLookup(t, b, "*", linksOpts())
}

func testHandlerLinksColumn(t *testing.T, b LookupBackend) {
	h := newReadAuthHandler(b)
	publishDoc(t, h, linkedDecision, "# One\n", nil)
	publishDoc(t, h, "/adr/0002.md", "# Two\n\n[a | b](/adr/0001.md)\n", map[string]string{"rel-amends": linkedDecision})
	publishDoc(t, h, "/private/plan.md", "# Plan\n\n[one](/adr/0001.md)\n", nil)

	ask := map[string]string{"query": "*", "filter": "links-to=" + linkedDecision, "links": "true"}
	resp := lookup(t, h, "/", ask)
	if resp.Metadata["matches"] != "1" || resp.Metadata["total"] != "1" || strings.Contains(resp.Body, "/private/") {
		t.Errorf("without a token = %v, want the public document alone:\n%s", resp.Metadata, resp.Body)
	}
	for _, want := range []string{"| Path | Importance | Title | Tags | Links |", "| 1::two:a%20%7C%20b 1:amends:: |\n"} {
		if !strings.Contains(resp.Body, want) {
			t.Errorf("body lacks %q:\n%s", want, resp.Body)
		}
	}
	ask["auth"] = readSecret
	if resp := lookup(t, h, "/", ask); resp.Metadata["matches"] != "2" || !strings.Contains(resp.Body, "/private/plan.md") {
		t.Errorf("with a token the protected document is missing:\n%s", resp.Body)
	}

	resp = Send(t, h, request(protocol.VerbAppend, "/private/plan.md", map[string]string{"expected-version": "1"}, "\n[two](/adr/0002.md)\n"))
	if resp.Status != protocol.StatusCreated {
		t.Fatalf("append: %s %s", resp.Status, resp.Body)
	}
	ask["filter"] = "links-to=/adr/0002.md"
	if resp := lookup(t, h, "/", ask); !strings.Contains(resp.Body, "| /private/plan.md |") {
		t.Errorf("a link added by APPEND is missing:\n%s", resp.Body)
	}
	ask["filter"] = "links-to=/nobody.md"
	if resp := lookup(t, h, "/", ask); resp.Metadata["matches"] != "0" || !strings.Contains(resp.Body, "| Tags | Links |") {
		t.Errorf("an answer of none lost the column that makes it one:\n%s", resp.Body)
	}
	for _, bad := range []map[string]string{
		{"query": "*", "links": "true"},
		{"query": "*", "links": "yes", "filter": "links-to=/a.md"},
		{"query": "*", "filter": "links-to=https://example.com/a.md"},
		{"query": "*", "filter": "relates-to=a.md"},
	} {
		if resp := lookup(t, h, "/", bad); resp.Status != protocol.StatusBadRequest {
			t.Errorf("%v: status %q, want bad-request", bad, resp.Status)
		}
	}
}

func testHandlerLinksUnknown(t *testing.T, b LookupBackend) {
	h := NewHandler(LookupBackend{Store: fallbackStore{b.Store}})
	publishDoc(t, h, "/adr/0002.md", "# Two\n\n[one](/adr/0001.md)\n", map[string]string{"tags": "adr", "rel-amends": linkedDecision})
	related := lookup(t, h, "/", map[string]string{"query": "*", "filter": "relates-to=" + linkedDecision, "links": "true"})
	if related.Metadata["matches"] != "1" || !strings.Contains(related.Body, "| 1:amends:: |\n") || strings.Contains(related.Body, render.LinksUnknownNote) {
		t.Errorf("relations before the index is built: %v\n%s", related.Metadata, related.Body)
	}
	for _, match := range []string{"", "catalog", "body"} {
		meta := map[string]string{"query": "adr", "filter": "links-to=" + linkedDecision, "links": "true"}
		if match != "" {
			meta["match"] = match
		}
		resp := Send(t, h, request(protocol.VerbLookup, "/", meta, ""))
		if resp.Status != protocol.StatusOK || resp.Metadata["matches"] != "0" || strings.Contains(resp.Body, "Links |") || !strings.Contains(resp.Body, render.LinksUnknownNote) {
			t.Errorf("match %q before the index is built: %s %v, want an empty table that says it is no answer:\n%s", match, resp.Status, resp.Metadata, resp.Body)
		}
	}
}
