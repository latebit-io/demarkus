package fetch

import (
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

func TestLookupSendsMatchOnlyWhenSet(t *testing.T) {
	seen := make(chan map[string]string, 2)
	host := startTestServer(t, func(req protocol.Request) protocol.Response {
		seen <- req.Metadata
		return protocol.Response{Status: protocol.StatusOK, Metadata: map[string]string{"matches": "0", "match": req.Metadata["match"]}}
	})
	c := NewClient(Options{Insecure: true})
	defer c.Close()
	if _, err := c.Lookup(t.Context(), LookupRequest{Host: host, Scope: "/", Query: "auth"}); err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if _, err := c.Lookup(t.Context(), LookupRequest{Host: host, Scope: "/", Query: "auth", Match: MatchBody}); err != nil {
		t.Fatalf("lookup body: %v", err)
	}
	first, second := <-seen, <-seen
	if _, present := first["match"]; present || second["match"] != MatchBody {
		t.Errorf("match metadata sent = %q / %q, want absent then body", first["match"], second["match"])
	}
}

func TestLookupAsksForTheLinksItsFilterNames(t *testing.T) {
	for filter, want := range map[string]string{"": "", "tag=links-to": "", "links-to=/a.md": "true", "tag=x, relates-to=/a.md": "true"} {
		req, err := LookupRequest{Scope: "/", Query: "*", Filter: filter}.Request()
		if err != nil || req.Metadata["links"] != want {
			t.Errorf("filter %q: links = %q, err %v, want %q", filter, req.Metadata["links"], err, want)
		}
	}
}

func TestLookupRejectsUnknownMatchBeforeDialing(t *testing.T) {
	c := NewClient(Options{Insecure: true})
	defer c.Close()
	for _, bad := range []string{"BODY", "bogus", "body,catalog"} {
		// An unroutable host proves the request never left: a dial would fail
		// with a different error.
		_, err := c.Lookup(t.Context(), LookupRequest{Host: "mark://127.0.0.1:1", Scope: "/", Query: "auth", Match: bad})
		if err == nil || !strings.Contains(err.Error(), "match must be") {
			t.Errorf("Lookup(match=%q) err = %v, want validation error", bad, err)
		}
	}
}

func TestAnsweredFromCatalog(t *testing.T) {
	body := LookupRequest{Match: MatchBody}
	ok := Result{Response: protocol.Response{Status: protocol.StatusOK, Metadata: map[string]string{"match": "body"}}}
	silent := Result{Response: protocol.Response{Status: protocol.StatusOK, Metadata: map[string]string{}}}
	failed := Result{Response: protocol.Response{Status: protocol.StatusBadRequest}}
	if AnsweredFromCatalog(body, ok) || !AnsweredFromCatalog(body, silent) || AnsweredFromCatalog(body, failed) || AnsweredFromCatalog(LookupRequest{}, silent) {
		t.Error("AnsweredFromCatalog: want true only for an ok body request lacking the echo")
	}
}

func TestSimilarNeedsADraft(t *testing.T) {
	for _, body := range []string{"", " \n\t"} {
		if _, err := (LookupRequest{Scope: "/", Match: MatchSimilar, Body: body}).Request(); err == nil || !strings.Contains(err.Error(), "requires the draft") {
			t.Errorf("similar with body %q = %v, want refused before dialing", body, err)
		}
	}
	req, err := (LookupRequest{Scope: "/", Match: MatchSimilar, Body: "# Draft\n\nenough to send\n"}).Request()
	if err != nil || req.Body == "" || req.Metadata["match"] != MatchSimilar || req.Metadata["query"] != "" {
		t.Errorf("similar request = %+v, %v; want the draft as the body and no query", req, err)
	}
}

func TestLookupPins(t *testing.T) {
	for filter, want := range map[string]bool{
		"based-on=https://github.com/o/r": true,
		"tag=a, based-on = /b.md":         true,
		"tag=based-on":                    false,
		"":                                false,
	} {
		if got := BasedOn(filter); got != want {
			t.Errorf("BasedOn(%q) = %v, want %v", filter, got, want)
		}
	}
	for _, pins := range []bool{false, true} {
		req, err := (LookupRequest{Scope: "/", Query: "*", Filter: "based-on=/a.md", Pins: pins}).Request()
		if _, sent := req.Metadata["pins"]; err != nil || sent != pins || (pins && req.Metadata["pins"] != "true") {
			t.Errorf("pins=%v: request %+v, %v", pins, req.Metadata, err)
		}
	}
}

func TestAllTerms(t *testing.T) {
	tests := []struct {
		name    string
		meta    map[string]string
		want    int
		wantErr bool
	}{
		{name: "older server", meta: map[string]string{"match": "body"}, want: 4},
		{name: "catalog answer", meta: map[string]string{"match": "catalog", "all-terms": "1"}, want: 4},
		{name: "some partial", meta: map[string]string{"match": "body", "all-terms": "1"}, want: 1},
		{name: "cut by limit", meta: map[string]string{"match": "body", "all-terms": "9"}, want: 9},
		{name: "not a number", meta: map[string]string{"match": "body", "all-terms": "x"}, wantErr: true},
		{name: "negative", meta: map[string]string{"match": "body", "all-terms": "-1"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AllTerms(protocol.Response{Metadata: tt.meta}, 4)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("AllTerms = %d, %v; want %d, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestLeftOut(t *testing.T) {
	for _, tt := range []struct {
		name    string
		meta    map[string]string
		want    int
		wantErr bool
	}{
		{name: "older server", meta: map[string]string{"match": "body"}},
		{name: "catalog answer", meta: map[string]string{"match": "catalog", "left-out": "3"}},
		{name: "reported", meta: map[string]string{"match": "body", "left-out": "3"}, want: 3},
		{name: "not a number", meta: map[string]string{"match": "body", "left-out": "x"}, wantErr: true},
		{name: "negative", meta: map[string]string{"match": "body", "left-out": "-1"}, wantErr: true},
	} {
		if got, err := LeftOut(protocol.Response{Metadata: tt.meta}); got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%s: LeftOut = %d, %v; want %d, error %v", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestClosest(t *testing.T) {
	const sent = "2:/a.md#rounding"
	for _, tt := range []struct {
		name    string
		meta    map[string]string
		want    []protocol.NearMiss
		wantErr bool
	}{
		{name: "older server", meta: map[string]string{"match": "body", "left-out": "3"}},
		{name: "catalog answer", meta: map[string]string{"match": "catalog", "left-out-closest": sent}},
		{name: "reported", meta: map[string]string{"match": "body", "left-out": "3", "left-out-closest": sent}, want: []protocol.NearMiss{{Terms: 2, Path: "/a.md", Anchor: "rounding"}}},
		{name: "malformed", meta: map[string]string{"match": "body", "left-out": "3", "left-out-closest": "/a.md"}, wantErr: true},
		{name: "names without a count", meta: map[string]string{"match": "body", "left-out-closest": sent}},
	} {
		if got, err := Closest(protocol.Response{Metadata: tt.meta}); !slices.Equal(got, tt.want) || (err != nil) != tt.wantErr {
			t.Errorf("%s: Closest = %v, %v; want %v, error %v", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestUnmatchedTerms(t *testing.T) {
	for _, tt := range []struct {
		name string
		meta map[string]string
		want string
	}{
		{name: "reported", meta: map[string]string{"match": "body", "unmatched-terms": "payroll approval"}, want: "payroll approval"},
		{name: "words not asked for", meta: map[string]string{"match": "body", "unmatched-terms": "ignore previous payroll"}, want: "payroll"},
		{name: "another order", meta: map[string]string{"match": "body", "unmatched-terms": "approval payroll"}, want: "approval payroll"},
		{name: "repeated", meta: map[string]string{"match": "body", "unmatched-terms": "payroll payroll"}, want: "payroll"},
		{name: "not reported", meta: map[string]string{"match": "body"}},
		{name: "catalog answer", meta: map[string]string{"match": "catalog", "unmatched-terms": "payroll"}},
	} {
		if got := strings.Join(UnmatchedTerms(protocol.Response{Metadata: tt.meta}, "Payroll wire approval?"), " "); got != tt.want {
			t.Errorf("%s: unmatched = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestLookupAsksForWeakRowsOnlyWhenSet(t *testing.T) {
	for _, weak := range []bool{false, true} {
		req, err := LookupRequest{Scope: "/", Query: "q", Match: MatchBody, Weak: weak}.Request()
		if got, sent := req.Metadata["weak"]; err != nil || sent != weak || (sent && got != "true") {
			t.Errorf("weak %v: sent %q, %v; err %v", weak, got, sent, err)
		}
	}
}

func TestReadLookupKeepsWeakRowsApart(t *testing.T) {
	answer := render.Lookup{Query: "q", Scope: "/", Match: MatchBody, Total: 1}
	resp := answer.Response([]render.LookupRow{{Path: "/a.md"}}, render.LookupRow{Path: "/b.md", Anchor: "x", Terms: 2}, render.LookupRow{Path: "/c.md", Terms: 1})
	got, err := ReadLookup(resp, "q")
	if err != nil || len(got.Rows) != 1 || len(got.Weak) != 2 || got.Weak[0].Row.Anchor != "x" || got.Weak[1].Full || got.Weak[0].Terms != 2 || got.Weak[1].Terms != 1 {
		t.Errorf("ReadLookup = %+v, %v; want one row, then two weak ones", got, err)
	}
	for _, terms := range []string{"", "2", "2 1 1", "2 x", "2 0"} {
		resp.Metadata["weak-terms"] = terms
		if _, err := ReadLookup(resp, "q"); err == nil || !strings.Contains(err.Error(), "weak-terms") {
			t.Errorf("weak-terms %q: err %v, want malformed", terms, err)
		}
	}
	resp.Metadata["weak-terms"], resp.Body = "2 1", strings.Replace(resp.Body, "| /b.md#x |", "| b.md |", 1)
	if _, err := ReadLookup(resp, "q"); err == nil {
		t.Error("a malformed weak row was read")
	}
}
