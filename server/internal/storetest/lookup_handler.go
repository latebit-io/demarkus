package storetest

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/neardup/neardtest"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/latebit-io/demarkus/server/internal/auth"
	"github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/catalog"
	"github.com/latebit-io/demarkus/server/internal/handler"
)

// RunLookupHandlerConformance exercises the wire contract of LOOKUP's match
// key through the handler: the echo, the fifth column, read-auth filtering
// per row, and the byte-identical catalog mode.
func RunLookupHandlerConformance(t *testing.T, factory LookupFactory) {
	subtests := []lookupSubtest{
		{"BodyEchoAndColumns", testHandlerBodyEchoAndColumns},
		{"CatalogByteIdentical", testHandlerCatalogByteIdentical},
		{"BodyUnknownModeBadRequest", testHandlerBodyUnknownMode},
		{"BodyReadAuthFiltering", testHandlerBodyReadAuth},
		{"BodyFallbackEchoesCatalog", testHandlerBodyFallback},
		{"PinsColumn", testHandlerPinsColumn},
		{"LinksColumn", testHandlerLinksColumn},
		{"LinksUnknown", testHandlerLinksUnknown},
		{"TotalCountsReadableMatches", testHandlerTotal},
		{"BodyPartialRows", testHandlerBodyPartial},
		{"BodyLongestHeadings", testHandlerBodyLongestHeadings},
	}
	for _, st := range subtests {
		t.Run(st.name, func(t *testing.T) {
			st.fn(t, factory(t))
		})
	}
}

const readSecret = "storetest-read-token"

// newReadAuthHandler is NewHandler plus a read token for /private/*, which
// makes that subtree read-protected.
func newReadAuthHandler(b LookupBackend) *handler.Handler {
	return newHandlerWithTokens(b, map[string]auth.Token{
		protocol.HashToken(readSecret): {Paths: []string{"/private/*"}, Operations: []string{"read"}},
	})
}

func publishDoc(t *testing.T, h *handler.Handler, path, body string, meta map[string]string) {
	t.Helper()
	if resp := Send(t, h, request(protocol.VerbPublish, path, meta, body)); resp.Status != protocol.StatusCreated {
		t.Fatalf("publish %s: status %q (%s)", path, resp.Status, resp.Body)
	}
}

func lookup(t *testing.T, h *handler.Handler, scope string, meta map[string]string) protocol.Response {
	t.Helper()
	return sendSettled(t, h, request(protocol.VerbLookup, scope, meta, ""))
}

func testHandlerBodyEchoAndColumns(t *testing.T, b LookupBackend) {
	h := NewHandler(b)
	publishDoc(t, h, "/debugging.md", debuggingDoc, map[string]string{"tags": "debugging,gotchas", "importance": "0.7"})
	publishDoc(t, h, "/plain.md", "a headingless note about hairpin nat\n", map[string]string{"title": "Plain"})

	resp := lookup(t, h, "/", map[string]string{"query": "sysctl", "match": "body"})
	if resp.Status != protocol.StatusOK || resp.Metadata["match"] != "body" || resp.Metadata["matches"] != "1" {
		t.Fatalf("status %q match %q matches %q, want ok body 1 (%s)", resp.Status, resp.Metadata["match"], resp.Metadata["matches"], resp.Body)
	}
	for _, want := range []string{
		"| Path | Importance | Title | Tags | Snippet |",
		"| /debugging.md#quic-udp-buffer-size-warning | 0.70 | Debugging › QUIC UDP Buffer Size Warning | debugging, gotchas | ",
	} {
		if !strings.Contains(resp.Body, want) {
			t.Errorf("body lacks %q:\n%s", want, resp.Body)
		}
	}
	if strings.Contains(resp.Body, "7168 kiB.\nRestricted") {
		t.Errorf("row carries more than a one-line snippet:\n%s", resp.Body)
	}

	resp = lookup(t, h, "/", map[string]string{"query": "hairpin", "match": "body"})
	if !strings.Contains(resp.Body, "| /plain.md | 0.50 | Plain | ") {
		t.Errorf("bare-path row missing or wrong:\n%s", resp.Body)
	}

	resp = lookup(t, h, "/", map[string]string{"query": "nothing-here", "match": "body"})
	if resp.Status != protocol.StatusOK || resp.Metadata["matches"] != "0" || resp.Metadata["match"] != "body" {
		t.Errorf("empty body lookup: status %q matches %q match %q, want ok 0 body", resp.Status, resp.Metadata["matches"], resp.Metadata["match"])
	}
}

func testHandlerCatalogByteIdentical(t *testing.T, b LookupBackend) {
	h := NewHandler(b)
	publishDoc(t, h, "/docs/auth.md", "# Auth\n\nsection text\n", map[string]string{"tags": "auth", "importance": "0.9"})

	plain := lookup(t, h, "/", map[string]string{"query": "auth"})
	echoed := lookup(t, h, "/", map[string]string{"query": "auth", "match": "catalog"})
	if _, present := plain.Metadata["match"]; present {
		t.Errorf("request without match got an echo %q", plain.Metadata["match"])
	}
	if echoed.Metadata["match"] != "catalog" {
		t.Errorf("match: catalog echoed as %q", echoed.Metadata["match"])
	}
	if plain.Body != echoed.Body || !strings.Contains(plain.Body, "| Path | Importance | Title | Tags |\n") {
		t.Errorf("catalog bodies differ or lost the four-column table:\n%s\n---\n%s", plain.Body, echoed.Body)
	}
	if plain.Metadata["matches"] != "1" || echoed.Metadata["matches"] != "1" {
		t.Errorf("matches = %q / %q, want 1", plain.Metadata["matches"], echoed.Metadata["matches"])
	}
}

// testHandlerPinsColumn: pins: true adds the Pins column, the values a
// based-on filter matches or all of them; a bad value is refused.
func testHandlerPinsColumn(t *testing.T, b LookupBackend) {
	h := NewHandler(b)
	pins := "https://github.com/o/r/tree/abc1234/auth, /notes/src.md/v2, https://github.com/o/other/commit/def5678"
	publishDoc(t, h, "/notes/auth.md", "# Auth\n\nsection text\n", map[string]string{"tags": "auth", "rel-based-on": pins})

	resp := lookup(t, h, "/", map[string]string{"query": "*", "filter": "based-on=https://github.com/o/r", "pins": "true"})
	for _, want := range []string{
		"| Path | Importance | Title | Tags | Pins |",
		"| /notes/auth.md | 0.50 | Auth | auth | https://github.com/o/r/tree/abc1234/auth |\n",
	} {
		if !strings.Contains(resp.Body, want) {
			t.Errorf("based-on pins: body lacks %q:\n%s", want, resp.Body)
		}
	}

	resp = lookup(t, h, "/", map[string]string{"query": "auth", "pins": "true"})
	if want := "| auth | https://github.com/o/r/tree/abc1234/auth, /notes/src.md/v2, https://github.com/o/other/commit/def5678 |\n"; !strings.Contains(resp.Body, want) {
		t.Errorf("all pins: body lacks %q:\n%s", want, resp.Body)
	}

	resp = lookup(t, h, "/", map[string]string{"query": "section", "match": "body", "pins": "true"})
	if !strings.Contains(resp.Body, "| Path | Importance | Title | Tags | Snippet | Pins |") || !strings.Contains(resp.Body, "| section text | "+pins+" |\n") {
		t.Errorf("body mode: Pins does not follow Snippet:\n%s", resp.Body)
	}

	resp = lookup(t, h, "/", map[string]string{"query": "*", "filter": "based-on=/elsewhere/", "pins": "true"})
	if resp.Metadata["matches"] != "0" || !strings.Contains(resp.Body, "| Path | Importance | Title | Tags | Pins |") {
		t.Errorf("empty result lost the Pins header: matches %q\n%s", resp.Metadata["matches"], resp.Body)
	}

	if resp := lookup(t, h, "/", map[string]string{"query": "auth", "pins": "yes"}); resp.Status != protocol.StatusBadRequest {
		t.Errorf("pins yes: status %q, want bad-request", resp.Status)
	}
}

func testHandlerBodyUnknownMode(t *testing.T, b LookupBackend) {
	h := NewHandler(b)
	publishDoc(t, h, "/a.md", "# A\n\nfig\n", nil)
	for _, mode := range []string{"bogus", "BODY", "body,catalog"} {
		if resp := lookup(t, h, "/", map[string]string{"query": "fig", "match": mode}); resp.Status != protocol.StatusBadRequest {
			t.Errorf("match %q: status %q, want bad-request", mode, resp.Status)
		}
	}
}

func testHandlerBodyReadAuth(t *testing.T, b LookupBackend) {
	h := newReadAuthHandler(b)
	publishDoc(t, h, "/public/doc.md", "# Public\n\nrosetta stone\n", map[string]string{"importance": "0.3"})
	publishDoc(t, h, "/private/secret.md", "# Secret\n\nrosetta stone\n\n## Hidden\n\nrosetta again\n", map[string]string{"importance": "0.9"})

	resp := lookup(t, h, "/", map[string]string{"query": "rosetta", "match": "body", "limit": "1"})
	if resp.Metadata["matches"] != "1" || strings.Contains(resp.Body, "/private/") || strings.Contains(resp.Body, "Secret") {
		t.Errorf("protected sections leaked or displaced the public row:\n%s", resp.Body)
	}
	if !strings.Contains(resp.Body, "/public/doc.md#public") {
		t.Errorf("public row missing:\n%s", resp.Body)
	}

	resp = lookup(t, h, "/", map[string]string{"query": "rosetta", "match": "body", "auth": readSecret})
	if resp.Metadata["matches"] != "3" || !strings.Contains(resp.Body, "/private/secret.md#hidden") {
		t.Errorf("authorized requester should see both private sections (matches %q):\n%s", resp.Metadata["matches"], resp.Body)
	}
}

func testHandlerBodyPartial(t *testing.T, b LookupBackend) {
	h := newReadAuthHandler(b)
	publishDoc(t, h, "/public/full.md", "# Full\n\nwire transfer approval\n", nil)
	publishDoc(t, h, "/public/most.md", "# Most\n\nwire transfer\n", nil)
	publishDoc(t, h, "/private/most.md", "# Secret\n\nwire transfer\n", nil)
	tests := []struct {
		name                     string
		meta                     map[string]string
		matches, total, allTerms string
		unmatched, note          string
		leftOut                  int
		closest                  []protocol.NearMiss
	}{
		{name: "full then partial", meta: map[string]string{"query": "wire transfer approval"}, matches: "2", total: "2", allTerms: "1", note: "\nnote: rows after the first 1 match only some terms\n"},
		{name: "private counted for its reader", meta: map[string]string{"query": "wire transfer approval", "auth": readSecret}, matches: "3", total: "3", allTerms: "1", note: "\nnote: rows after the first 1 match only some terms\n"},
		{name: "limit leaves full rows only", meta: map[string]string{"query": "wire transfer approval", "limit": "1"}, matches: "1", total: "2", allTerms: "1"},
		{name: "partial only", meta: map[string]string{"query": "wire transfer refunds"}, matches: "2", total: "2", allTerms: "0", unmatched: "refunds", note: "\nnote: no section matches every term; all rows match only some terms\n"},
		{name: "nothing", meta: map[string]string{"query": "refunds payroll"}, matches: "0", total: "0", allTerms: "0", unmatched: "refunds payroll"},
		{name: "private word unmatched without its token", meta: map[string]string{"query": "secret approval"}, matches: "0", total: "0", allTerms: "0", unmatched: "secret", leftOut: 1, closest: []protocol.NearMiss{{Terms: 1, Path: "/public/full.md", Anchor: "full"}}},
		{name: "private word matched for its reader", meta: map[string]string{"query": "secret approval", "auth": readSecret}, matches: "0", total: "0", allTerms: "0", leftOut: 2, closest: []protocol.NearMiss{{Terms: 1, Path: "/private/most.md", Anchor: "secret"}, {Terms: 1, Path: "/public/full.md", Anchor: "full"}}},
	}
	for i := range tests {
		tt := &tests[i]
		t.Run(tt.name, func(t *testing.T) {
			tt.meta["match"] = "body"
			resp := lookup(t, h, "/", tt.meta)
			if resp.Metadata["matches"] != tt.matches || resp.Metadata["total"] != tt.total || resp.Metadata["all-terms"] != tt.allTerms {
				t.Errorf("matches %q total %q all-terms %q, want %s, %s, %s", resp.Metadata["matches"], resp.Metadata["total"], resp.Metadata["all-terms"], tt.matches, tt.total, tt.allTerms)
			}
			if unmatched, sent := resp.Metadata["unmatched-terms"]; unmatched != tt.unmatched || sent != (tt.unmatched != "") {
				t.Errorf("unmatched-terms %q sent %v, want %q", unmatched, sent, tt.unmatched)
			}
			if leftOut, sent := resp.Metadata["left-out"]; sent != (tt.leftOut > 0) || sent && leftOut != strconv.Itoa(tt.leftOut) {
				t.Errorf("left-out %q sent %v, want %d", leftOut, sent, tt.leftOut)
			}
			misses, err := protocol.ParseNearMisses(resp.Metadata["left-out-closest"])
			if err != nil || !slices.Equal(misses, tt.closest) {
				t.Errorf("left-out-closest %v, %v; want %v", misses, err, tt.closest)
			}
			var closest []string
			for _, miss := range tt.closest {
				closest = append(closest, render.Location(miss.Path, miss.Anchor))
			}
			note := tt.note + render.UnmatchedNote(strings.Fields(tt.unmatched)) + render.LeftOutNote(tt.leftOut, closest)
			if got := strings.Contains(resp.Body, "\nnote: "); got != (note != "") || !strings.HasSuffix(resp.Body, note) {
				t.Errorf("note: want %q in:\n%s", note, resp.Body)
			}
			if tt.meta["auth"] == "" && strings.Contains(resp.Body, "/private/") {
				t.Errorf("protected section leaked:\n%s", resp.Body)
			}
			tt.meta["weak"] = "true"
			answer, weak := render.SplitWeak(lookup(t, h, "/", tt.meta).Body)
			leads := strings.Count(weak, "\n| /")
			for _, location := range closest {
				if !strings.Contains(weak, "\n| "+location+" |") {
					leads = -1
				}
			}
			if answer != resp.Body || leads != len(closest) {
				t.Errorf("want the same answer, then weak rows %q:\n%s%s", closest, answer, weak)
			}
		})
	}
	if _, sent := lookup(t, h, "/", map[string]string{"query": "wire", "match": "catalog"}).Metadata["all-terms"]; sent {
		t.Error("catalog answer carries all-terms")
	}
}

func testHandlerTotal(t *testing.T, b LookupBackend) {
	h := newReadAuthHandler(b)
	for _, p := range []string{"/public/a.md", "/public/b.md", "/public/c.md", "/private/d.md", "/private/e.md"} {
		publishDoc(t, h, p, "# Doc\n\nkiwi\n", map[string]string{"tags": "kiwi"})
	}
	tests := []struct {
		name           string
		meta           map[string]string
		matches, total string
	}{
		{name: "limit cuts rows, not total", meta: map[string]string{"query": "kiwi", "limit": "1"}, matches: "1", total: "3"},
		{name: "authorized reader counts private", meta: map[string]string{"query": "kiwi", "limit": "1", "auth": readSecret}, matches: "1", total: "5"},
		{name: "body sections", meta: map[string]string{"query": "kiwi", "match": "body", "limit": "1"}, matches: "1", total: "3"},
	}
	for _, tt := range tests {
		resp := lookup(t, h, "/", tt.meta)
		if resp.Metadata["matches"] != tt.matches || resp.Metadata["total"] != tt.total {
			t.Errorf("%s: matches %q total %q, want %s and %s", tt.name, resp.Metadata["matches"], resp.Metadata["total"], tt.matches, tt.total)
		}
	}
}

// FallbackStore wraps a store so every section-index lookup mode answers
// ErrBodyMatchUnavailable, as a bucket store does before its index covers
// the snapshot; catalog mode answers as before.
type FallbackStore struct{ handler.DocumentStore }

type fallbackStore = FallbackStore

func (s fallbackStore) OpenReadView(ctx context.Context) (backend.ReadView, error) {
	view, err := s.DocumentStore.OpenReadView(ctx)
	if err != nil {
		return nil, err
	}
	return fallbackView{view}, nil
}

type fallbackView struct{ backend.ReadView }

// Lookup answers catalog mode only: a section-index mode is refused as a
// bucket store does before its index covers the snapshot.
func (v fallbackView) Lookup(ctx context.Context, query string, opts catalog.Options) (catalog.Matches, error) {
	if opts.Sectioned() {
		return catalog.Matches{}, backend.ErrBodyMatchUnavailable
	}
	return v.ReadView.Lookup(ctx, query, opts)
}

func testHandlerBodyFallback(t *testing.T, b LookupBackend) {
	h := NewHandler(LookupBackend{Store: fallbackStore{b.Store}})
	publishDoc(t, h, "/docs/doc.md", "# Doc\n\n## Section\n\npapaya\n", map[string]string{"tags": "fruit", "importance": "0.6"})
	publishDoc(t, h, "/docs/more.md", "# More\n\nmango\n", map[string]string{"tags": "fruit", "importance": "0.4"})
	// A similar request without a section index has no catalog answer: an
	// empty table that says so.
	if resp := Send(t, h, request(protocol.VerbLookup, "/", map[string]string{"match": "similar"}, neardtest.RewordedDoc)); resp.Status != protocol.StatusOK || resp.Metadata["match"] != "catalog" || resp.Metadata["matches"] != "0" {
		t.Errorf("similar fallback: %s match %q matches %q, want ok catalog 0", resp.Status, resp.Metadata["match"], resp.Metadata["matches"])
	}

	for _, scope := range []string{"/", "/docs"} {
		body := Send(t, h, request(protocol.VerbLookup, scope, map[string]string{"query": "fruit", "match": "body"}, ""))
		plain := Send(t, h, request(protocol.VerbLookup, scope, map[string]string{"query": "fruit", "match": "catalog"}, ""))
		if body.Status != protocol.StatusOK || body.Metadata["match"] != "catalog" || body.Metadata["matches"] != "2" {
			t.Errorf("scope %s: status %q match %q matches %q, want ok catalog 2 (%s)", scope, body.Status, body.Metadata["match"], body.Metadata["matches"], body.Body)
		}
		if body.Body != plain.Body {
			t.Errorf("scope %s: fallback answer differs from the catalog answer:\n%s\n---\n%s", scope, body.Body, plain.Body)
		}
	}
	cut := Send(t, h, request(protocol.VerbLookup, "/", map[string]string{"query": "fruit", "match": "body", "limit": "1"}, ""))
	if cut.Metadata["matches"] != "1" || cut.Metadata["total"] != "2" {
		t.Errorf("fallback with limit 1: matches %q total %q, want 1 and 2", cut.Metadata["matches"], cut.Metadata["total"])
	}
	// A term only the body holds finds nothing in the catalog, and the echo
	// says so instead of claiming the body was searched.
	resp := Send(t, h, request(protocol.VerbLookup, "/", map[string]string{"query": "papaya", "match": "body"}, ""))
	if resp.Metadata["match"] != "catalog" || resp.Metadata["matches"] != "0" || strings.Contains(resp.Body, "Snippet") {
		t.Errorf("body-only term: match %q matches %q, want catalog 0 and four columns:\n%s", resp.Metadata["match"], resp.Metadata["matches"], resp.Body)
	}
}

func testHandlerBodyLongestHeadings(t *testing.T, b LookupBackend) {
	h := NewHandler(b)
	const docs = 10
	for i := range docs {
		start, end := fmt.Sprintf("# Doc %d\n\n## ", i), "\n\nzebra ledger line\n"
		heading := strings.Repeat("x", protocol.MaxBodyLength-len(start)-len(end))
		publishDoc(t, h, fmt.Sprintf("/anchor/%d.md", i), start+heading+end, nil)
	}

	resp := lookup(t, h, "/anchor/", map[string]string{"query": "zebra ledger", "match": "body", "limit": strconv.Itoa(docs)})
	if resp.Status != protocol.StatusOK || resp.Metadata["matches"] != strconv.Itoa(docs) {
		t.Fatalf("status %q matches %q, want ok %d", resp.Status, resp.Metadata["matches"], docs)
	}
	if most := docs * 1024; len(resp.Body) > most {
		t.Errorf("body is %d bytes, want at most %d", len(resp.Body), most)
	}
	if !strings.Contains(resp.Body, "| /anchor/0.md | 0.50 | Doc 0 › xxx") {
		t.Errorf("row lacks the bare path and cut heading:\n%.500s", resp.Body)
	}
}
