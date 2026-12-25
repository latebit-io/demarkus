package marktools_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/docwrite"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

func newTools(t *testing.T, backend marktools.Backend, hooks marktools.Hooks) *marktools.Tools {
	t.Helper()
	tools, err := marktools.New(backend, hooks)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func TestList(t *testing.T) {
	backend := &fetchtest.Client{}
	tools := newTools(t, backend, directHooks())

	got := tools.List(t.Context(), marktools.ListArgs{URL: "/docs/", IncludeArchived: true, Cursor: "b.md", PageSize: float64(25)})
	if got.IsError || got.Text != mcpfmt.Full(fetchtest.ListPage("/docs/", ""), "modified") {
		t.Errorf("List = %+v", got)
	}
	want := fetch.ListRequest{
		Host: "host:6309", Path: "/docs/", Token: "token-for-host:6309",
		IncludeArchived: true, Cursor: "b.md", PageSize: 25,
	}
	if len(backend.ListCalls) != 1 || backend.ListCalls[0] != want {
		t.Errorf("calls = %+v, want %+v", backend.ListCalls, want)
	}
}

// An adr listing carries the number the agent is about to take, counted over
// archived records too, so the skill no longer pages through them itself.
func TestListOfAnADRDirectoryNamesTheNextNumber(t *testing.T) {
	backend := &fetchtest.Client{ListFn: func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
		if r.IncludeArchived {
			return fetchtest.ListPage(r.Path, "", "0001-a.md", "0002-b.md", "0004-retired.md"), nil
		}
		return fetchtest.ListPage(r.Path, "", "0001-a.md", "0002-b.md"), nil
	}}
	tools := newTools(t, backend, directHooks())

	got := tools.List(t.Context(), marktools.ListArgs{URL: "/cwd/adr/"})
	if got.IsError || !strings.Contains(got.Text, "\nentries: 2\nnext: 0005\n") {
		t.Errorf("List = %+v", got)
	}
	if len(backend.ListCalls) != 2 || !backend.ListCalls[1].IncludeArchived {
		t.Errorf("calls = %+v, want the page then an archived walk", backend.ListCalls)
	}

	backend.ListFn = func(context.Context, fetch.ListRequest) (fetch.Result, error) {
		return fetch.Result{Response: protocol.Response{Status: protocol.StatusNotFound}}, nil
	}
	// A directory with no records yet starts the series; the skill keeps no branch for it.
	if got := tools.List(t.Context(), marktools.ListArgs{URL: "/cwd/adr/"}); got.IsError || !strings.Contains(got.Text, "\nnext: 0001\n") {
		t.Errorf("not-found adr listing = %+v, want next: 0001", got)
	}
}

func TestListRefusesBadArgumentsAndAStuckCursor(t *testing.T) {
	backend := &fetchtest.Client{}
	tools := newTools(t, backend, directHooks())
	for name, tt := range map[string]struct {
		args marktools.ListArgs
		want string
	}{
		"fraction":  {marktools.ListArgs{URL: "/", PageSize: 2.5}, "page_size must be an integer"},
		"string":    {marktools.ListArgs{URL: "/", PageSize: "ten"}, "page_size must be an integer"},
		"too small": {marktools.ListArgs{URL: "/", PageSize: 0}, "page_size must be between 1 and 1000"},
		"too large": {marktools.ListArgs{URL: "/", PageSize: protocol.MaxListPageSize + 1}, "page_size must be between 1 and 1000"},
		"bad url":   {marktools.ListArgs{URL: "bad", PageSize: "ten"}, "invalid URL: unsupported scheme"},
	} {
		if got := tools.List(t.Context(), tt.args); !got.IsError || got.Text != tt.want {
			t.Errorf("%s: got %+v, want %q", name, got, tt.want)
		}
	}
	if len(backend.ListCalls) != 0 {
		t.Error("refused arguments must not reach the backend")
	}

	backend.ListFn = func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
		return fetchtest.ListPage(r.Path, r.Cursor, "a.md"), nil // next-cursor repeats the one sent
	}
	got := tools.List(t.Context(), marktools.ListArgs{URL: "/", Cursor: "a.md"})
	if !got.IsError || got.Text != "list failed: continuation cursor is missing or did not advance" {
		t.Errorf("stuck cursor = %+v", got)
	}
}

func TestLookup(t *testing.T) {
	rows := []render.LookupRow{{Path: "/docs/a.md", Importance: 0.5, Title: "A", Tags: []string{"x"}}}
	backend := &fetchtest.Client{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			return fetchtest.Lookup(r.Query, r.Scope, "", rows...), nil // a catalog answer to a body request
		},
	}
	tools := newTools(t, backend, directHooks())
	args := marktools.LookupArgs{URL: "/docs/", Query: "alpha", Filter: "tag=x", Limit: 3, Match: fetch.MatchBody, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}}

	got := tools.Lookup(t.Context(), args)
	wantReq := fetch.LookupRequest{
		Host: "host:6309", Scope: "/docs/", Token: "token-for-host:6309",
		Query: "alpha", Filter: "tag=x", Limit: 3, Match: fetch.MatchBody,
	}
	if len(backend.LookupCalls) != 1 || backend.LookupCalls[0] != wantReq {
		t.Fatalf("calls = %+v, want %+v", backend.LookupCalls, wantReq)
	}
	want := mcpfmt.Format(fetchtest.Lookup("alpha", "/docs/", "", rows...), args.Render) + mcpfmt.Note(mcpfmt.CatalogFallbackNote)
	if got.IsError || got.Text != want {
		t.Errorf("Lookup = %q\nwant     %q", got.Text, want)
	}
}

// A based-on filter asks for pins; a server that predates them answers
// without the column, and the tool says so.
func TestLookupBasedOnAsksPins(t *testing.T) {
	rows := []render.LookupRow{{Path: "/docs/a.md", Importance: 0.5, Title: "A", Tags: []string{"x"}, Pins: []string{"https://github.com/o/r/commit/abc1234"}}}
	for _, served := range []bool{true, false} {
		backend := &fetchtest.Client{
			LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
				return fetch.Result{Response: render.Lookup{Query: r.Query, Scope: r.Scope, Pins: served}.Response(rows)}, nil
			},
		}
		tools := newTools(t, backend, directHooks())
		got := tools.Lookup(t.Context(), marktools.LookupArgs{URL: "/", Query: "*", Filter: "based-on=https://github.com/o/r", Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}})
		if len(backend.LookupCalls) != 1 || !backend.LookupCalls[0].Pins {
			t.Fatalf("served=%v: calls = %+v, want pins asked", served, backend.LookupCalls)
		}
		hasPins := strings.Contains(got.Text, "| https://github.com/o/r/commit/abc1234 |")
		hasNote := strings.Contains(got.Text, mcpfmt.PinsMissingNote)
		if got.IsError || hasPins != served || hasNote == served {
			t.Errorf("served=%v: Lookup = %q", served, got.Text)
		}
	}
}

// The server answers a document scope not-found, which reads as a missing
// document; the tool refuses it first and names what to do instead.
func TestLookupRefusesADocumentScope(t *testing.T) {
	backend := &fetchtest.Client{}
	hooks := directHooks()
	// Production resolves through url.Parse, so the path arrives decoded.
	hooks.Resolve = func(_ context.Context, raw string) (marktools.Target, error) {
		u, err := url.Parse(raw)
		if err != nil {
			return marktools.Target{}, err
		}
		return marktools.Target{Host: "host:6309", Path: u.Path}, nil
	}
	tools := newTools(t, backend, hooks)
	for url, dir := range map[string]string{
		"/trade-bot/journal/2026-11-05.md": "/trade-bot/journal/",
		"mark://host:6309/docs/a.md#intro": "mark://host:6309/docs/",
		"/index.md":                        "/",
		"/docs/a%2Emd":                     "/docs/",
		"/docs%2Fa.md":                     "/docs/",
		"mark://host:6309/docs%2Fa.md":     "mark://host:6309/docs/",
	} {
		got := tools.Lookup(t.Context(), marktools.LookupArgs{URL: url, Query: "alpha", Match: fetch.MatchBody})
		if !got.IsError || !strings.Contains(got.Text, "is a document, not a lookup scope: mark_fetch it") || !strings.HasSuffix(got.Text, "look up in its directory "+dir) {
			t.Errorf("Lookup(%s) = %+v", url, got)
		}
	}
	if len(backend.LookupCalls) != 0 {
		t.Errorf("lookups sent: %+v", backend.LookupCalls)
	}
}

// Expansion reads each matched document, and the typed relations its
// metadata declares, with the token the lookup used.
func TestLookupExpandsWithinTheBudget(t *testing.T) {
	rows := []render.LookupRow{{Path: "/docs/a.md", Anchor: "intro", Importance: 0.5, Title: "A"}}
	bodies := map[string]protocol.Response{
		"/docs/a.md":   {Status: protocol.StatusOK, Body: "# A\n\n## Intro\n\nalpha text\n", Metadata: map[string]string{"version": "2", "rel-supersedes": "/docs/old.md"}},
		"/docs/old.md": {Status: protocol.StatusOK, Body: "# Old\n\nold text\n", Metadata: map[string]string{"version": "1"}},
	}
	backend := &fetchtest.Client{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			return fetchtest.Lookup(r.Query, r.Scope, fetch.MatchBody, rows...), nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			return fetch.Result{Response: bodies[r.Path]}, nil
		},
	}
	tools := newTools(t, backend, directHooks())
	got := tools.Lookup(t.Context(), marktools.LookupArgs{URL: "/", Query: "alpha", Match: fetch.MatchBody, Budget: 1500, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}})
	for _, want := range []string{">>> /docs/a.md/v2#intro\n\n## Intro\n\nalpha text", ">>> related: rel-supersedes /docs/old.md\n", ">>> /docs/old.md/v1#old\n\n# Old\n\nold text"} {
		if got.IsError || !strings.Contains(got.Text, want) {
			t.Errorf("expanded lookup missing %q:\n%s", want, got.Text)
		}
	}
	if len(backend.FetchCalls) != 2 || backend.FetchCalls[0].Token != "token-for-host:6309" || backend.FetchCalls[1].Token != "token-for-host:6309" || backend.FetchCalls[1].Path != "/docs/old.md" {
		t.Errorf("expansion fetches = %+v, want the row then the related document, both with the lookup's token", backend.FetchCalls)
	}
	// The table counts: a budget the table already fills expands nothing.
	backend.FetchCalls = nil
	got = tools.Lookup(t.Context(), marktools.LookupArgs{URL: "/", Query: "alpha", Match: fetch.MatchBody, Budget: 40, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}})
	if got.IsError || len(backend.FetchCalls) != 0 || !strings.Contains(got.Text, ">>> note: the table alone used") {
		t.Errorf("table-only budget: fetches = %+v, text = %q", backend.FetchCalls, got.Text)
	}
}

func TestLookupExpandsCatalogRowsAsFullMatches(t *testing.T) {
	backend := &fetchtest.Client{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			return fetchtest.Lookup(r.Query, r.Scope, "", render.LookupRow{Path: "/a.md", Title: "A"}, render.LookupRow{Path: "/b.md", Title: "B"}), nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			meta := map[string]string{"version": "1"}
			if r.Path == "/a.md" {
				meta["rel-supersedes"] = "/b.md#t"
			}
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# T\n\n" + r.Path + "\n", Metadata: meta}}, nil
		},
	}
	tools := newTools(t, backend, directHooks())
	got := tools.Lookup(t.Context(), marktools.LookupArgs{URL: "/", Query: "alpha", Budget: 1500, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}})
	if got.IsError || !strings.Contains(got.Text, ">>> note: expanded 2 of 2 rows within the budget") || strings.Contains(got.Text, "is within") {
		t.Errorf("want both rows once and no relation to a listed document:\n%s", got.Text)
	}
}

func TestLookupExpandsPartialRowsLast(t *testing.T) {
	allTerms := "1"
	backend := &fetchtest.Client{
		LookupFn: func(_ context.Context, r fetch.LookupRequest) (fetch.Result, error) {
			res := fetchtest.PartialLookup(r.Query, r.Scope, 1, render.LookupRow{Path: "/full.md", Title: "F"}, render.LookupRow{Path: "/lead.md", Title: "L"})
			res.Response.Metadata["all-terms"] = allTerms
			return res, nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			meta := map[string]string{"version": "1"}
			if r.Path == "/full.md" {
				meta["rel-supersedes"] = "/old.md"
			}
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# T\n\n" + r.Path + "\n", Metadata: meta}}, nil
		},
	}
	tools := newTools(t, backend, directHooks())
	args := marktools.LookupArgs{URL: "/", Query: "alpha beta gamma", Match: fetch.MatchBody, Budget: 1500, Render: mcpfmt.Options{Envelope: &mcpfmt.Lookup}}
	got := tools.Lookup(t.Context(), args)
	if calls := backend.FetchCalls; got.IsError || len(calls) != 3 || calls[0].Path != "/full.md" || calls[1].Path != "/old.md" || calls[2].Path != "/lead.md" {
		t.Errorf("fetches = %+v, want the full match, its relation, then the partial row", calls)
	}
	allTerms = "x"
	if got = tools.Lookup(t.Context(), args); !got.IsError {
		t.Errorf("malformed all-terms answered %q, want an error", got.Text)
	}
}

func TestArchive(t *testing.T) {
	backend := &fetchtest.Client{}
	hooks := directHooks()
	var verbs []string
	hooks.Writer = func(_ context.Context, target marktools.Target, verb string) (marktools.WriteFunc, error) {
		verbs = append(verbs, verb+" "+target.Path)
		if target.Path == "/locked.md" {
			return nil, errors.New("archive requires a token")
		}
		return docwrite.SendOnce("write-token"), nil
	}
	tools := newTools(t, backend, hooks)

	got := tools.Archive(t.Context(), marktools.ArchiveArgs{URL: "/doc.md"})
	wantText := mcpfmt.Full(fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Metadata: map[string]string{"version": "3", "archived": "true"}}}, "version")
	if got.IsError || got.Text != wantText {
		t.Errorf("Archive = %+v, want %q", got, wantText)
	}
	want := fetch.ArchiveRequest{Host: "host:6309", Path: "/doc.md", Token: "write-token"}
	if len(backend.ArchiveCalls) != 1 || backend.ArchiveCalls[0] != want {
		t.Errorf("calls = %+v, want %+v", backend.ArchiveCalls, want)
	}

	// The surface's refusal is the tool's answer, word for word, and nothing is sent.
	if got := tools.Archive(t.Context(), marktools.ArchiveArgs{URL: "/locked.md"}); !got.IsError || got.Text != "archive requires a token" {
		t.Errorf("refused = %+v", got)
	}
	if len(backend.ArchiveCalls) != 1 || strings.Join(verbs, ",") != "archive /doc.md,archive /locked.md" {
		t.Errorf("calls = %d, verbs = %v", len(backend.ArchiveCalls), verbs)
	}

	noWriter := newTools(t, backend, directHooks())
	if got := noWriter.Archive(t.Context(), marktools.ArchiveArgs{URL: "/doc.md"}); !got.IsError || !strings.Contains(got.Text, "no writer") {
		t.Errorf("a surface without a Writer must refuse writes, got %+v", got)
	}
}

func TestDiscover(t *testing.T) {
	manifest := fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# Agent Manifest\n", Metadata: map[string]string{"version": "2"}}}
	backend := &fetchtest.Client{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) { return manifest, nil },
	}
	hooks := directHooks()
	hooks.Resolve = func(_ context.Context, raw string) (marktools.Target, error) {
		if raw == "" {
			return marktools.Target{}, marktools.Verbatim("no server specified: provide a URL or set -host")
		}
		return marktools.Target{Host: "host:6309", Path: raw}, nil
	}
	tools := newTools(t, backend, hooks)

	got := tools.Discover(t.Context(), "/some/doc.md")
	if got.IsError || got.Text != mcpfmt.Full(manifest, "version", "modified") {
		t.Errorf("Discover = %+v", got)
	}
	// Whatever the URL names, discovery reads the server's manifest, and with the
	// host's token like any other read: a server may require one.
	want := fetch.FetchRequest{Host: "host:6309", Path: protocol.WellKnownManifestPath, Token: "token-for-host:6309"}
	if len(backend.FetchCalls) != 1 || backend.FetchCalls[0] != want {
		t.Errorf("calls = %+v, want %+v", backend.FetchCalls, want)
	}
	if got := tools.Discover(t.Context(), ""); !got.IsError || got.Text != "no server specified: provide a URL or set -host" {
		t.Errorf("no server = %+v", got)
	}
}
