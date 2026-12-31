package marktools_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

// outsideBackend holds one document under /tug/ and four outside it.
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

func TestLookupStaysInsideWhenNotASubject(t *testing.T) {
	for name, args := range map[string]marktools.LookupArgs{
		"whole store": {URL: "/", Query: "alpha"},
		"everything":  {URL: "/tug/", Query: "*"},
		"filter":      {URL: "/tug/", Query: "alpha", Filter: "tag=x"},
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
