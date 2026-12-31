package marktools_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

func outsideBackend(whole func(fetch.Result) (fetch.Result, error)) *fetchtest.Client {
	store := []render.LookupRow{
		{Path: "/tug/a.md", Anchor: "intro", Importance: 0.5, Title: "A"},
		{Path: "/tugboats/b.md", Importance: 0.5, Title: "B"},
		{Path: "/quay/c.md", Importance: 0.4, Title: "C"},
		{Path: "/quay/d.md", Importance: 0.3, Title: "D"},
		{Path: "/quay/e.md", Importance: 0.2, Title: "E"},
	}
	return &fetchtest.Client{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			if r.Scope != "/" {
				return fetchtest.Lookup(r.Query, r.Scope, r.Match, store[:1]...), nil
			}
			return whole(fetchtest.Lookup(r.Query, r.Scope, r.Match, store...))
		},
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# A\n\n## Intro\n\nalpha text\n", Metadata: map[string]string{"version": "1"}}}, nil
		},
	}
}

func scopedLookup(budget int) marktools.LookupArgs {
	return marktools.LookupArgs{URL: "/tug/", Query: "alpha", Match: fetch.MatchBody, Budget: budget, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}}
}

func TestScopedLookupAddsRowsOutside(t *testing.T) {
	for name, budget := range map[string]int{"table": 0, "sections": 600, "budget the table fills": 40} {
		tools := newTools(t, outsideBackend(func(r fetch.Result) (fetch.Result, error) { return r, nil }), directHooks())
		plain := tools.Lookup(t.Context(), scopedLookup(budget)).Text
		tools.ShowOutside()
		got := tools.Lookup(t.Context(), scopedLookup(budget)).Text

		at := strings.Index(got, "\nBest matches outside /tug/:\n")
		if at < 0 {
			t.Fatalf("%s: no outside rows in:\n%s", name, got)
		}
		table, sections, _ := strings.Cut(got[at:], "\n>>> ")
		if sections != "" {
			sections = "\n>>> " + sections
		}
		if got[:at]+sections != plain {
			t.Errorf("%s: the directory's own answer changed:\n%s\nwas\n%s", name, got, plain)
		}
		for path, want := range map[string]bool{"/tug/a.md": false, "/tugboats/b.md": true, "/quay/c.md": true, "/quay/d.md": true, "/quay/e.md": false} {
			if strings.Contains(table, path) != want {
				t.Errorf("%s: %s listed = %v, want %v:\n%s", name, path, !want, want, table)
			}
		}
	}
}

func TestScopedLookupNotesAFailedSearchOutside(t *testing.T) {
	for want, whole := range map[string]func(fetch.Result) (fetch.Result, error){
		"lookup failed: gone": func(fetch.Result) (fetch.Result, error) { return fetch.Result{}, errors.New("gone") },
		"the answer has no table": func(fetch.Result) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK}}, nil
		},
		`malformed LOOKUP response: all-terms "x"`: func(r fetch.Result) (fetch.Result, error) {
			r.Response.Metadata["all-terms"] = "x"
			return r, nil
		},
		protocol.StatusServerError: func(fetch.Result) (fetch.Result, error) {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusServerError}}, nil
		},
	} {
		tools := newTools(t, outsideBackend(whole), directHooks())
		plain := tools.Lookup(t.Context(), scopedLookup(0)).Text
		tools.ShowOutside()
		if got := tools.Lookup(t.Context(), scopedLookup(0)); got.IsError || got.Text != plain+mcpfmt.Note("the store outside /tug/ was not searched: "+want) {
			t.Errorf("%s: Lookup = %+v, want the own answer and a note", want, got)
		}
	}
}

func TestLookupStaysInside(t *testing.T) {
	for name, args := range map[string]marktools.LookupArgs{
		"whole store":         {URL: "/", Query: "alpha"},
		"whole store, spelt":  {URL: "/.//", Query: "alpha"},
		"everything":          {URL: "/tug/", Query: "*"},
		"filter":              {URL: "/tug/", Query: "alpha", Filter: "tag=x"},
		"inside a project":    {URL: "/tug/lines/", Query: "alpha"},
		"root project's adr":  {URL: "/adr/", Query: "alpha"},
		"root project's days": {URL: "/journal", Query: "alpha"},
		"root project's plan": {URL: "/plans/", Query: "alpha"},
	} {
		backend := &fetchtest.Client{}
		tools := newTools(t, backend, directHooks())
		tools.ShowOutside()
		args.Render.Envelope = &mcpfmt.Lookup
		tools.Lookup(t.Context(), args)
		if n := len(backend.LookupCalls); n != 1 {
			t.Errorf("%s: %d lookups sent, want 1", name, n)
		}
	}
}

func TestScopedLookupKnowsItsRowsHoweverSpelt(t *testing.T) {
	for _, scope := range []string{"/tug", "/tug//", "//tug/", "/./tug/"} {
		tools := newTools(t, outsideBackend(func(r fetch.Result) (fetch.Result, error) { return r, nil }), directHooks())
		tools.ShowOutside()
		args := scopedLookup(0)
		args.URL = scope
		_, table, found := strings.Cut(tools.Lookup(t.Context(), args).Text, "\nBest matches outside /tug/:\n")
		if !found || strings.Contains(table, "/tug/a.md") {
			t.Errorf("%s: outside rows = %q, want them without /tug/a.md", scope, table)
		}
	}
}

func TestOutsideRowsSayWhatTheyMiss(t *testing.T) {
	const (
		everyPartial = "\nnote: every row outside /tug/ matches only some terms\n"
		laterPartial = "\nnote: outside /tug/, rows after the first 1 match only some terms\n"
		mayBeMissing = "\nnote: matches outside /tug/ may be missing: its own rows filled that search; use other words or search another directory\n"
	)
	for name, tt := range map[string]struct {
		match            string
		inside, allTerms int
		outside          int
		want             string
	}{
		"all full":                      {match: fetch.MatchBody, inside: 1, outside: 2, allTerms: 3},
		"full inside, partial outside":  {match: fetch.MatchBody, inside: 1, outside: 2, allTerms: 1, want: everyPartial},
		"one full outside":              {match: fetch.MatchBody, inside: 1, outside: 2, allTerms: 2, want: laterPartial},
		"none full":                     {match: fetch.MatchBody, inside: 1, outside: 2, want: everyPartial},
		"twelve full rows, one outside": {match: fetch.MatchBody, inside: 11, outside: 1, allTerms: 12},
		"nine rows":                     {match: fetch.MatchBody, inside: 9, allTerms: 9},
		"ten rows, none outside":        {match: fetch.MatchBody, inside: 10, want: mayBeMissing},
		"ten rows, two outside":         {match: fetch.MatchBody, inside: 8, outside: 2, want: everyPartial + mayBeMissing},
		"ten rows, three outside":       {match: fetch.MatchBody, inside: 7, outside: 3, want: everyPartial},
		"catalog, ten rows":             {inside: 10, allTerms: 10},
		"catalog, as many as asked for": {inside: 49, outside: 1, allTerms: 50, want: mayBeMissing},
	} {
		var rows []render.LookupRow
		for i := range tt.inside {
			rows = append(rows, render.LookupRow{Path: fmt.Sprintf("/tug/%d.md", i), Title: "In"})
		}
		for i := range tt.outside {
			rows = append(rows, render.LookupRow{Path: fmt.Sprintf("/quay/%d.md", i), Title: "Out"})
		}
		tools := newTools(t, outsideBackend(func(fetch.Result) (fetch.Result, error) {
			answer := render.Lookup{Query: "alpha", Scope: "/", Match: tt.match, Total: len(rows), AllTerms: tt.allTerms}
			return fetch.Result{Response: answer.Response(rows)}, nil
		}), directHooks())
		args := scopedLookup(0)
		args.Match = tt.match
		plain := tools.Lookup(t.Context(), args).Text
		tools.ShowOutside()
		added := strings.TrimPrefix(tools.Lookup(t.Context(), args).Text, plain)
		if listed := strings.Count(added, "| /quay/"); listed != tt.outside || strings.Contains(added, "| /tug/") {
			t.Errorf("%s: %d rows outside, want %d:\n%s", name, listed, tt.outside, added)
		}
		if at := strings.Index(added+"\nnote: ", "\nnote: "); added[at:] != tt.want {
			t.Errorf("%s: notes = %q, want %q", name, added[at:], tt.want)
		}
	}
}

func TestOutsideSearchAsksForItsOwnRows(t *testing.T) {
	backend := outsideBackend(func(r fetch.Result) (fetch.Result, error) { return r, nil })
	tools := newTools(t, backend, directHooks())
	tools.ShowOutside()
	args := scopedLookup(0)
	args.Limit = 1
	tools.Lookup(t.Context(), args)
	limits := map[string]int{}
	for _, call := range backend.LookupCalls {
		limits[call.Scope] = call.Limit
	}
	if want := map[string]int{"/tug/": 1, "/": 50}; !maps.Equal(limits, want) {
		t.Errorf("limits sent = %v, want %v", limits, want)
	}
}

func TestOutsideRowsFollowOnlyAnAnswer(t *testing.T) {
	answers := outsideBackend(func(r fetch.Result) (fetch.Result, error) { return r, nil })
	backend := &fetchtest.Client{LookupFn: func(ctx context.Context, r fetch.LookupRequest) (fetch.Result, error) {
		if r.Scope == "/" {
			return answers.LookupFn(ctx, r)
		}
		return fetch.Result{Response: protocol.Response{Status: protocol.StatusNotFound}}, nil
	}}
	tools := newTools(t, backend, directHooks())
	plain := tools.Lookup(t.Context(), scopedLookup(0)).Text
	tools.ShowOutside()
	if got := tools.Lookup(t.Context(), scopedLookup(0)).Text; got != plain {
		t.Errorf("Lookup = %q, want %q", got, plain)
	}
}

func TestOutsideRowsRenderLikeTheOwn(t *testing.T) {
	tags := make([]string, mcpfmt.TagCap+2)
	for i := range tags {
		tags[i] = fmt.Sprintf("t%d", i)
	}
	for verbose, last := range map[bool]string{false: "+2 more", true: "t11"} {
		tools := newTools(t, outsideBackend(func(fetch.Result) (fetch.Result, error) {
			return fetchtest.Lookup("alpha", "/", fetch.MatchBody, render.LookupRow{Path: "/quay/c.md", Title: "C", Tags: tags}), nil
		}), directHooks())
		tools.ShowOutside()
		args := scopedLookup(0)
		args.URL, args.Render.Verbose = "/my_tug/", verbose
		_, table, _ := strings.Cut(tools.Lookup(t.Context(), args).Text, "\nBest matches outside /my\\_tug/:\n")
		if !strings.Contains(table, "t9, "+last) && !strings.Contains(table, "t10, "+last) {
			t.Errorf("verbose %v: outside table = %q, want tags ending in %q", verbose, table, last)
		}
	}
}

func TestOutsideSearchHoldsAnAnswerOneSecond(t *testing.T) {
	const late = "\nnote: the store outside /tug/ was not searched: lookup failed: no answer 1s after the directory's own\n"
	for name, tt := range map[string]struct {
		own, outside, want time.Duration
		ownErr             error
		note               string
	}{
		"stalled":                {outside: time.Hour, want: time.Second, note: late},
		"slow like the own one":  {own: 3 * time.Second, outside: 3500 * time.Millisecond, want: 3500 * time.Millisecond},
		"own search already bad": {outside: time.Hour, ownErr: errors.New("gone")},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				answers := outsideBackend(func(r fetch.Result) (fetch.Result, error) { return r, nil })
				backend := &fetchtest.Client{LookupFn: func(ctx context.Context, r fetch.LookupRequest) (fetch.Result, error) {
					wait, err := tt.own, tt.ownErr
					if r.Scope == "/" {
						wait, err = tt.outside, nil
					}
					select {
					case <-ctx.Done():
						return fetch.Result{}, ctx.Err()
					case <-time.After(wait):
					}
					if err != nil {
						return fetch.Result{}, err
					}
					return answers.LookupFn(ctx, r)
				}}
				tools := newTools(t, backend, directHooks())
				tools.ShowOutside()
				start := time.Now()
				got := tools.Lookup(t.Context(), scopedLookup(0))
				if took := time.Since(start); took != tt.want {
					t.Errorf("Lookup took %v, want %v", took, tt.want)
				}
				if got.IsError != (tt.ownErr != nil) || !strings.HasSuffix(got.Text, tt.note) {
					t.Errorf("Lookup = %+v, want note %q", got, tt.note)
				}
				if listed := strings.Contains(got.Text, "/quay/c.md"); listed != (tt.note == "" && tt.ownErr == nil) {
					t.Errorf("outside rows listed = %v:\n%s", listed, got.Text)
				}
			})
		})
	}
}
