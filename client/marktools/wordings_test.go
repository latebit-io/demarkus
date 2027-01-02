package marktools_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

func wordingArgs(wordings ...string) marktools.LookupArgs {
	return marktools.LookupArgs{URL: "/", Query: "opening hours", Wordings: wordings, Limit: 3, Match: fetch.MatchBody, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}}
}

func answering(answers map[string]fetch.Result) *fetchtest.Client {
	return &fetchtest.Client{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		answer, ok := answers[r.Query]
		if !ok {
			return fetch.Result{}, errors.New("unexpected query " + r.Query)
		}
		return answer, nil
	}}
}

func bodyAnswer(l render.Lookup, rows ...render.LookupRow) fetch.Result {
	l.Scope, l.Match, l.Total = "/", protocol.MatchBody, len(rows)
	return fetch.Result{Response: l.Response(rows)}
}

func TestLookupWordingsMergeByRank(t *testing.T) {
	harbour := render.LookupRow{Path: "/har_bour.md", Anchor: "gate", Importance: 0.7, Title: "Harbour › Gate", Tags: []string{"port", "gate"}, Snippet: "the gate | shuts at ten"}
	backend := answering(map[string]fetch.Result{
		"opening hours": bodyAnswer(render.Lookup{Query: "opening hours", Unmatched: []string{"opening"}},
			render.LookupRow{Path: "/office.md", Anchor: "hours", Title: "Office", Snippet: "hours"}, harbour),
		"gate shuts": bodyAnswer(render.Lookup{Query: "gate shuts", AllTerms: 1}, harbour),
	})
	got := newTools(t, backend, directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
	want := "status: ok\nmatches: 2\nmatch: body\n\n" + render.LookupHeading("opening hours", "/") + render.LookupHeader(render.Columns{Snippet: true}) +
		"| /har\\_bour.md#gate | 0.70 | Harbour › Gate | port, gate | the gate \\| shuts at ten |\n" +
		"| /office.md#hours | 0.00 | Office |  | hours |\n" +
		"\nnote: merged from 2 wordings; rows matching only some terms: 2\n" + render.UnmatchedNote([]string{"opening"})
	if got.IsError || strings.ReplaceAll(got.Text, "\n\n\n", "\n\n") != strings.ReplaceAll(want, "\n\n\n", "\n\n") {
		t.Errorf("Lookup =\n%s\nwant\n%s", got.Text, want)
	}
	for _, call := range backend.LookupCalls {
		if call.Limit != 10 || call.Match != fetch.MatchBody || call.Scope != "/" || call.Token == "" {
			t.Errorf("request = %+v, want the call's own arguments at depth 10", call)
		}
	}
	if len(backend.LookupCalls) != 2 {
		t.Errorf("%d lookups, want 2", len(backend.LookupCalls))
	}
}

func TestLookupWordingsLimit(t *testing.T) {
	rows := make([]render.LookupRow, 1100)
	for i := range rows {
		rows[i] = render.LookupRow{Path: fmt.Sprintf("/%d.md", i), Title: "T"}
	}
	backend := &fetchtest.Client{LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		return bodyAnswer(render.Lookup{Query: r.Query, AllTerms: r.Limit}, rows[:min(r.Limit, len(rows))]...), nil
	}}
	for limit, want := range map[int]int{0: 10, 3: 3, 12: 12, 1100: 1000} {
		args := wordingArgs("gate shuts")
		args.Limit = limit
		got := newTools(t, backend, directHooks()).Lookup(t.Context(), args)
		if n := strings.Count(got.Text, "\n| /"); got.IsError || n != want {
			t.Errorf("limit %d shows %d rows, want %d", limit, n, want)
		}
	}
}

func TestLookupWordingsKeepTheOtherAnswers(t *testing.T) {
	ok := bodyAnswer(render.Lookup{AllTerms: 1}, render.LookupRow{Path: "/a.md", Title: "A"})
	refused := fetchtest.Refused(protocol.StatusBadRequest, "too many\nterms")
	malformed := fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "no table"}}
	for name, tt := range map[string]struct {
		answers map[string]fetch.Result
		want    string
	}{
		"wording refused":   {map[string]fetch.Result{"opening hours": ok, "gate shuts": refused}, `no answer for "gate shuts": bad-request: `},
		"wording unreached": {map[string]fetch.Result{"opening hours": ok}, `no answer for "gate shuts": lookup failed: unexpected query gate shuts; `},
		"wording malformed": {map[string]fetch.Result{"opening hours": ok, "gate shuts": malformed}, `no answer for "gate shuts": lookup failed: malformed LOOKUP response: result table missing; `},
		"query refused":     {map[string]fetch.Result{"opening hours": refused, "gate shuts": ok}, `no answer for "opening hours": bad-request: `},
	} {
		got := newTools(t, answering(tt.answers), directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
		if got.IsError || !strings.Contains(got.Text, "| /a.md |") || !strings.Contains(got.Text, "\nnote: "+tt.want) || strings.Count(got.Text, mcpfmt.NotAbsence) != 1 {
			t.Errorf("%s: %+v, want the answered rows and %q", name, got, tt.want)
		}
	}
}

func TestLookupWordingsAllFailed(t *testing.T) {
	refused := fetchtest.Refused(protocol.StatusBadRequest, "too many terms")
	got := newTools(t, answering(map[string]fetch.Result{"opening hours": refused}), directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
	if want := mcpfmt.Format(refused, mcpfmt.Options{Envelope: &mcpfmt.Lookup}); got.IsError || got.Text != want {
		t.Errorf("query refused = %+v, want the server's answer %q", got, want)
	}
	got = newTools(t, answering(nil), directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
	if want := "lookup failed: unexpected query opening hours"; !got.IsError || got.Text != want {
		t.Errorf("nothing answered = %+v, want %q", got, want)
	}
}

func TestLookupWordingsSayCatalogFallback(t *testing.T) {
	catalog := fetchtest.Lookup("gate shuts", "/", protocol.MatchCatalog, render.LookupRow{Path: "/gate.md", Title: "Gate"})
	backend := answering(map[string]fetch.Result{"opening hours": bodyAnswer(render.Lookup{}), "gate shuts": catalog})
	got := newTools(t, backend, directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
	if got.IsError || !strings.Contains(got.Text, mcpfmt.CatalogFallbackNote) || !strings.Contains(got.Text, "| /gate.md |") || strings.Contains(got.Text, "Snippet") {
		t.Errorf("mixed answer = %+v", got)
	}
}

func TestLookupWordingsLeftOut(t *testing.T) {
	miss := func(path string) []protocol.NearMiss { return []protocol.NearMiss{{Terms: 1, Path: path, Anchor: "s"}} }
	first := bodyAnswer(render.Lookup{Query: "opening hours", LeftOut: 7, Closest: miss("/shown.md")}, render.LookupRow{Path: "/other.md", Title: "O"})
	second := bodyAnswer(render.Lookup{Query: "gate shuts", LeftOut: 4, Closest: miss("/near.md")}, render.LookupRow{Path: "/shown.md", Anchor: "s", Title: "S"})
	page := make([]render.LookupRow, 10)
	for i := range page {
		page[i] = render.LookupRow{Path: fmt.Sprintf("/%d.md", i), Title: "T"}
	}
	for name, tt := range map[string]struct {
		wording fetch.Result
		want    string
	}{
		"both left some out":    {second, render.LeftOutNote(7, []string{"/near.md#s"})},
		"wording found nothing": {bodyAnswer(render.Lookup{Query: "gate shuts"}), render.LeftOutNote(7, []string{"/shown.md#s"})},
		"wording found one row": {bodyAnswer(render.Lookup{Query: "gate shuts"}, page[0]), render.LeftOutNote(7, []string{"/shown.md#s"})},
		"wording filled a page": {bodyAnswer(render.Lookup{Query: "gate shuts"}, page...), ""},
		"wording failed":        {fetchtest.Refused(protocol.StatusBadRequest, "no"), render.LeftOutNote(7, []string{"/shown.md#s"})},
	} {
		got := newTools(t, answering(map[string]fetch.Result{"opening hours": first, "gate shuts": tt.wording}), directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
		if got.IsError || !strings.Contains(got.Text, tt.want) || strings.Contains(got.Text, "left out") != (tt.want != "") {
			t.Errorf("%s: answer lacks %q:\n%s", name, tt.want, got.Text)
		}
	}
}

func TestLookupWordingsColumns(t *testing.T) {
	row := render.LookupRow{Path: "/a.md", Title: "A", Pins: []string{"/src.md/v2"}, Links: []protocol.DocLink{{Rel: "amends", Count: 1}}}
	with := bodyAnswer(render.Lookup{Pins: true, Links: true, AllTerms: 1}, row)
	without := bodyAnswer(render.Lookup{AllTerms: 1}, render.LookupRow{Path: "/b.md", Title: "B"})
	for name, tt := range map[string]struct {
		wording fetch.Result
		want    string
	}{
		"both carry them": {with, "| /a.md | 0.00 | A |  |  | /src.md/v2 | " + protocol.FormatDocLinks([]protocol.DocLink{{Rel: "amends", Count: 1}}) + " |\n"},
		"one lacks them":  {without, "| /a.md | 0.00 | A |  |  |\n"},
	} {
		got := newTools(t, answering(map[string]fetch.Result{"opening hours": with, "gate shuts": tt.wording}), directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
		if got.IsError || !strings.Contains(got.Text, tt.want) {
			t.Errorf("%s: answer lacks %q:\n%s", name, tt.want, got.Text)
		}
	}
}

func TestLookupWordingsNameUnmatchedWordsOnce(t *testing.T) {
	backend := answering(map[string]fetch.Result{
		"opening hours": bodyAnswer(render.Lookup{Query: "opening hours", Unmatched: []string{"hours"}}),
		"gate hours":    bodyAnswer(render.Lookup{Query: "gate hours", Unmatched: []string{"gate", "hours"}}),
	})
	got := newTools(t, backend, directHooks()).Lookup(t.Context(), wordingArgs("gate hours"))
	if want := render.UnmatchedNote([]string{"hours", "gate"}); got.IsError || !strings.Contains(got.Text, want) {
		t.Errorf("answer lacks %q:\n%s", want, got.Text)
	}
}

func TestLookupWordingsExpandASectionFittingOneWording(t *testing.T) {
	long := "# Handbook\n\n## Access\n\nthe gate shuts at ten\n\n## Rest\n\n" + strings.Repeat("filler text\n", 1200)
	row := render.LookupRow{Path: "/handbook.md", Title: "Handbook"}
	backend := answering(map[string]fetch.Result{"opening hours": bodyAnswer(render.Lookup{AllTerms: 1}, row), "gate shuts": bodyAnswer(render.Lookup{AllTerms: 1}, row)})
	backend.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetchtest.Head(long, 1, nil), nil
	}
	args := wordingArgs("gate shuts")
	args.Budget = 6000
	got := newTools(t, backend, directHooks()).Lookup(t.Context(), args)
	if want := ">>> /handbook.md/v1#access\n\n## Access\n\nthe gate shuts at ten"; got.IsError || !strings.Contains(got.Text, want) {
		t.Errorf("answer lacks %q:\n%s", want, got.Text)
	}
}

func TestLookupWordingsExpandRowsBeforeRelatedDocuments(t *testing.T) {
	backend := answering(map[string]fetch.Result{
		"opening hours": bodyAnswer(render.Lookup{AllTerms: 1}, render.LookupRow{Path: "/full.md", Title: "F"}),
		"gate shuts":    bodyAnswer(render.Lookup{}, render.LookupRow{Path: "/some.md", Title: "S"}),
	})
	var fetched []string
	backend.FetchFn = func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
		fetched = append(fetched, r.Path)
		return fetchtest.Head("# T\n\n"+r.Path+"\n", 1, map[string]string{"rel-supersedes": "/old.md"}), nil
	}
	args := wordingArgs("gate shuts")
	args.Budget = 6000
	if got := newTools(t, backend, directHooks()).Lookup(t.Context(), args); got.IsError || !slices.Equal(fetched, []string{"/full.md", "/some.md", "/old.md"}) {
		t.Errorf("fetched %q, want both rows, then the related document:\n%s", fetched, got.Text)
	}
}

func TestLookupWordingsAreObservedOnce(t *testing.T) {
	backend := answering(map[string]fetch.Result{"opening hours": bodyAnswer(render.Lookup{}), "gate shuts": bodyAnswer(render.Lookup{AllTerms: 1}, render.LookupRow{Path: "/a.md", Title: "A"})})
	hooks := directHooks()
	var seen []map[string]string
	hooks.Looked = func(req fetch.LookupRequest, r fetch.Result) {
		if req.Query != "opening hours" {
			t.Errorf("observed query %q", req.Query)
		}
		seen = append(seen, r.Response.Metadata)
	}
	newTools(t, backend, hooks).Lookup(t.Context(), wordingArgs("gate shuts"))
	if len(seen) != 1 || seen[0]["wordings"] != "2" || seen[0]["all-terms"] != "1" || seen[0]["matches"] != "1" {
		t.Errorf("observed %v, want one merged answer", seen)
	}
}

func TestLookupWordingsKeepTheFullMatchFirstInBodyOnly(t *testing.T) {
	hours, both := render.LookupRow{Path: "/hours.md", Title: "H"}, render.LookupRow{Path: "/both.md", Title: "B"}
	for match, want := range map[string]string{protocol.MatchBody: "/hours.md", protocol.MatchCatalog: "/both.md"} {
		answer := func(query string, rows ...render.LookupRow) fetch.Result {
			l := render.Lookup{Query: query, Scope: "/", Match: match, Total: len(rows), AllTerms: len(rows)}
			return fetch.Result{Response: l.Response(rows)}
		}
		args := wordingArgs("gate shuts")
		args.Match = match
		got := newTools(t, answering(map[string]fetch.Result{"opening hours": answer("opening hours", hours, both), "gate shuts": answer("gate shuts", both)}), directHooks()).Lookup(t.Context(), args)
		_, rows, _ := strings.Cut(got.Text, "|\n| /")
		if first, _, _ := strings.Cut("/"+rows, " "); got.IsError || first != want {
			t.Errorf("match=%s starts with %q, want %q:\n%s", match, first, want, got.Text)
		}
	}
}

func TestLookupWordingsKeepBarePathSectionsApart(t *testing.T) {
	alpha, beta := render.LookupRow{Path: "/long.md", Title: "Long › Alpha"}, render.LookupRow{Path: "/long.md", Title: "Long › Beta"}
	backend := answering(map[string]fetch.Result{
		"opening hours": bodyAnswer(render.Lookup{AllTerms: 2}, alpha, beta),
		"gate shuts":    bodyAnswer(render.Lookup{AllTerms: 1}, beta),
	})
	got := newTools(t, backend, directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
	if n := strings.Count(got.Text, "| /long.md |"); got.IsError || n != 2 {
		t.Errorf("answer shows %d rows, want 2:\n%s", n, got.Text)
	}
}

func TestWeakRowsAreForReadersOfBodyMatches(t *testing.T) {
	for _, tt := range []struct {
		match         string
		verbose, want bool
	}{{fetch.MatchBody, false, true}, {fetch.MatchBody, true, false}, {fetch.MatchCatalog, false, false}, {"", false, false}} {
		args := marktools.LookupArgs{Match: tt.match, Render: mcpfmt.Options{Verbose: tt.verbose}}
		if got := args.Weak(); got != tt.want {
			t.Errorf("match %q, verbose %v: weak %v", tt.match, tt.verbose, got)
		}
	}
}

func TestWeakRowsKeepTheirSnippetBesideCatalogRows(t *testing.T) {
	catalog := fetchtest.Lookup("gate shuts", "/", protocol.MatchCatalog, render.LookupRow{Path: "/gate.md", Title: "Gate"})
	body := render.Lookup{Query: "opening hours", Scope: "/", Match: protocol.MatchBody}.Response(nil, render.LookupRow{Path: "/weak.md", Title: "W", Snippet: "opens late", Terms: 1})
	backend := answering(map[string]fetch.Result{"opening hours": {Response: body}, "gate shuts": catalog})
	got := newTools(t, backend, directHooks()).Lookup(t.Context(), wordingArgs("gate shuts"))
	if answer, weak := render.SplitWeak(got.Text); got.IsError || strings.Contains(answer, "Snippet") || !strings.Contains(weak, "| opens late |") {
		t.Errorf("mixed answer = %+v", got)
	}
}

func TestLookupSpendsOnlyWhatIsLeftOnWeakRows(t *testing.T) {
	row := render.LookupRow{Path: "/office.md", Title: "Office"}
	weak := make([]render.LookupRow, 9)
	for i := range weak {
		weak[i] = render.LookupRow{Path: fmt.Sprintf("/weak%d.md", i), Title: "W", Snippet: strings.Repeat("w", 200), Terms: 1}
	}
	for _, wordings := range [][]string{nil, {"gate shuts"}} {
		ask := func(budget int, rows []render.LookupRow) string {
			backend := &fetchtest.Client{
				LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
					answer := render.Lookup{Query: r.Query, Scope: "/", Match: protocol.MatchBody, Total: 1}
					return fetch.Result{Response: answer.Response([]render.LookupRow{row}, rows...)}, nil
				},
				FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
					return fetchtest.Head("# Office\n\n"+strings.Repeat("open ", 400)+"\n", 1, nil), nil
				},
			}
			args := wordingArgs(wordings...)
			args.Limit, args.Budget = 10, budget
			got := newTools(t, backend, directHooks()).Lookup(t.Context(), args)
			if got.IsError {
				t.Fatalf("Lookup = %+v", got)
			}
			return got.Text
		}
		for budget, want := range map[int]int{0: 9, 20000: 9, 3600: 4, 2400: 0, 100: 0} {
			plain, text := ask(budget, nil), ask(budget, weak)
			if shown := strings.Count(text, "\n| /weak"); shown != want || !strings.HasPrefix(text, plain) || (shown > 0 && budget > 0 && len(text) > budget) {
				t.Errorf("wordings %q, budget %d: %d weak rows in %d bytes, want %d after the same answer:\n%s", wordings, budget, shown, len(text), want, text)
			}
		}
	}
}
