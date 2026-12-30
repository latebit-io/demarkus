package query

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/render"
)

func inventory(earliest int) *fetchtest.Client {
	zone := time.FixedZone("east", 3*3600)
	stamp := func(v int) time.Time { return time.Date(2026, 3, 10+v, 1, 30, 0, 0, zone) }
	return &fetchtest.Client{
		ListFn: func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
			if r.PageSize == 1 {
				return fetchtest.Refused(protocol.StatusNotFound, "file"), nil
			}
			if r.Cursor == "" {
				return fetchtest.ListPage("/", "more", "docs/"), nil
			}
			return fetchtest.ListPage("/", "", "other.md"), nil
		},
		VersionsFn: func(_ context.Context, r fetch.VersionsRequest) (fetch.Result, error) {
			var rows []render.VersionEntry
			for v := 3; v >= earliest; v-- {
				rows = append(rows, render.VersionEntry{Version: v, Modified: stamp(v)})
			}
			return fetch.Result{Response: render.VersionsResponse(r.Path, rows, true)}, nil
		},
		FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			v, user, tags, body := 3, "lee", "topic:CI, go, CI, status:verified, type:adr", "[A](a.md) [new](new.md) [again](new.md#top)"
			switch {
			case strings.HasSuffix(r.Path, "/v1"):
				v, user, tags, body = 1, "kim", "status:draft", "[before](old.md)"
			case strings.HasSuffix(r.Path, "/v2"):
				v, user, tags, body = 2, "kim", "status:draft", "[A](a.md) [before](old.md)"
			}
			return fetchtest.Head("# Title\n\n"+body, v, map[string]string{
				"modified": stamp(v).Format(time.RFC3339), "tags": tags, "project": "alpha", "user": user, "agent": "terminal", "rel-uses": "a.md",
			}), nil
		},
	}
}

func scan(t *testing.T, src *fetchtest.Client, root string, o *Options) []Row {
	t.Helper()
	target, err := links.ParseMark(root)
	if err != nil {
		t.Fatal(err)
	}
	var rows []Row
	err = o.Scan(t.Context(), Target{target, src, "private"}, func(r *Row) error { rows = append(rows, *r); return nil })
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestHistoryFilterReadsPreviousVersion(t *testing.T) {
	src := inventory(1)
	since := time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)
	window := Window{Since: since, Until: since.Add(24 * time.Hour)}
	o := Options{History: true, Window: window, Where: []Filter{{"status", "verified"}, {"topic", "ci"}, {"tag", "Go"}, {"project", "alpha"}, {"user", "lee"}}}
	rows := scan(t, src, "mark://TEAM/docs/a%20b.md", &o)
	if len(rows) != 1 {
		t.Fatalf("got %d rows", len(rows))
	}
	r := rows[0]
	if r.World != "team" || r.Path != "/docs/a b.md" || r.URL != "mark://team/docs/a%20b.md" || r.Day != "2026-03-12" || r.User != "lee" || r.Agent != "terminal" || !slices.Equal(r.Topics, []string{"ci", "go"}) {
		t.Fatalf("wrong row: %+v", r)
	}
	if len(r.Links) != 3 || !r.Changes.Known || !slices.Equal(r.Changes.Added, []Link{{"mark://team/docs/new.md", ""}}) || !slices.Equal(r.Changes.Removed, []Link{{"mark://team/docs/old.md", ""}}) {
		t.Fatalf("wrong link changes: %+v", r.Changes)
	}
	if len(src.FetchCalls) != 2 || src.FetchCalls[1].Path != "/docs/a b.md/v2" {
		t.Fatalf("unneeded fetches %v", src.FetchCalls)
	}
}

func TestUnknownBaselineIsNotCreation(t *testing.T) {
	for _, first := range []int{1, 2} {
		rows := scan(t, inventory(first), "mark://team/doc.md", &Options{History: true})
		if rows[0].Changes.Known != (first == 1) || rows[0].Version != first || rows[0].User != "kim" {
			t.Fatalf("wrong baseline: %+v", rows[0])
		}
		if first == 2 && rows[0].Changes.Added != nil {
			t.Fatal("invented newly added links")
		}
		if !rows[1].Changes.Known {
			t.Fatal("lost adjacent version comparison")
		}
	}
}

func TestListingPaginationAndRefusal(t *testing.T) {
	src := inventory(1)
	original := src.ListFn
	src.ListFn = func(ctx context.Context, r fetch.ListRequest) (fetch.Result, error) {
		if r.Path == "/docs" {
			return fetchtest.ListPage("/docs", "", "one.md"), nil
		}
		return original(ctx, r)
	}
	rows := scan(t, src, "mark://host:7890/", &Options{})
	if len(rows) != 2 || rows[0].Path != "/docs/one.md" || rows[1].Path != "/other.md" || rows[0].World != "host:7890" || len(src.VersionsCalls) != 0 {
		t.Fatalf("unexpected inventory: %v", rows)
	}
	if len(src.ListCalls) != 3 || src.ListCalls[2].Cursor != "more" || src.FetchCalls[0].Token != "private" {
		t.Fatal("lost pagination or authorization")
	}
	src.ListFn = func(context.Context, fetch.ListRequest) (fetch.Result, error) {
		return fetchtest.Refused(protocol.StatusServerError, "unavailable"), nil
	}
	root, err := links.ParseMark("mark://host/")
	if err != nil {
		t.Fatal(err)
	}
	o := Options{}
	if err := o.Scan(t.Context(), Target{root, src, ""}, func(*Row) error { return errors.New("unexpected result") }); err == nil || !strings.Contains(err.Error(), "server-error") {
		t.Fatalf("ignored refusal: %v", err)
	}
}

func TestArchivedAndConcurrentUpdate(t *testing.T) {
	src := inventory(1)
	read := src.FetchFn
	src.FetchFn = func(ctx context.Context, r fetch.FetchRequest) (fetch.Result, error) {
		if r.Path == "/gone.md" {
			return fetchtest.Refused(protocol.StatusArchived, "archived"), nil
		}
		return read(ctx, r)
	}
	rows := scan(t, src, "mark://team/gone.md", &Options{IncludeArchived: true})
	if len(rows) != 1 || !rows[0].Archived || src.FetchCalls[1].Path != "/gone.md/v3" {
		t.Fatal("archived head not fetched by version")
	}
	src.VersionsFn = func(_ context.Context, r fetch.VersionsRequest) (fetch.Result, error) {
		return fetchtest.Versions(r.Path, 4), nil
	}
	root, err := links.ParseMark("mark://team/doc.md")
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{History: true}
	if err := opts.Scan(t.Context(), Target{root, src, ""}, func(*Row) error { return nil }); err == nil || !strings.Contains(err.Error(), "changed during") {
		t.Fatalf("accepted an inconsistent history: %v", err)
	}
}

func TestQueryBasesAndPublisherTitles(t *testing.T) {
	src := inventory(1)
	src.ListFn = func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
		if r.Path == "/docs/" {
			return fetchtest.ListPage(r.Path, "", "index.md"), nil
		}
		return fetchtest.Refused(protocol.StatusNotFound, "not a directory"), nil
	}
	src.FetchFn = func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
		if r.Path != "/docs/index.md" && r.Path != "/docs/index.md/v1" {
			return fetchtest.Refused(protocol.StatusNotFound, "not here"), nil
		}
		meta := map[string]string{"modified": "2026-06-01T00:05:00Z", "title": "Curated title"}
		if strings.HasSuffix(r.Path, "/v1") {
			meta["current-version"] = "2"
		}
		return fetchtest.Head("# First heading\n\n[Next](next.md)", 1, meta), nil
	}
	for _, raw := range []string{"mark://team/docs", "mark://team/docs/index.md/v1"} {
		rows := scan(t, src, raw, &Options{})
		if len(rows) != 1 || rows[0].Title != "Curated title" || !slices.Equal(rows[0].Links, []Link{{To: "mark://team/docs/next.md"}}) {
			t.Fatal(rows)
		}
	}
}

func TestHistoryNeverInventsLinksForFilteredVersions(t *testing.T) {
	src := inventory(1)
	rows := scan(t, src, "mark://team/a.md", &Options{History: true, Where: []Filter{{"status", "verified"}}})
	if len(rows) != 1 || !slices.Equal(rows[0].Changes.Added, []Link{{To: "mark://team/new.md"}}) || len(rows[0].Changes.Removed) != 1 {
		t.Fatal(rows)
	}
}

func TestExplicitRevisionRequiresCurrentArchiveState(t *testing.T) {
	src := inventory(1)
	src.FetchFn = func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
		switch r.Path {
		case "/old.md/v1":
			return fetchtest.Head("# Old", 1, map[string]string{"current-version": "2", "modified": "2025-09-01T12:33:00Z"}), nil
		case "/old.md":
			return fetchtest.Archived(), nil
		default:
			return fetch.Result{}, errors.New("unexpected fetch")
		}
	}
	const raw = "mark://team/old.md/v1"
	rows := scan(t, src, raw, &Options{IncludeArchived: true})
	if len(rows) != 1 || !rows[0].Archived || !rows[0].Pinned || rows[0].Version != 1 {
		t.Fatalf("wrong archive result: %v", rows)
	}
	target, err := links.ParseMark(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Options{}).Scan(t.Context(), Target{Root: target, Source: src}, func(*Row) error { return nil }); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("archive state ignored: %v", err)
	}
}

func TestVersionNamedDocumentKeepsRelativeLinksAcrossHistory(t *testing.T) {
	const doc = "/api/v2"
	const body = "[Journal](journal/)"
	read := fetchtest.History(doc, map[string]string{"modified": "2026-01-01T00:00:00Z", "rel-uses": "a.md"}, body, body, body)
	for _, archived := range []bool{false, true} {
		client := inventory(1)
		client.VersionsFn = func(_ context.Context, r fetch.VersionsRequest) (fetch.Result, error) {
			return fetchtest.Versions(r.Path, 3), nil
		}
		client.FetchFn = func(ctx context.Context, r fetch.FetchRequest) (fetch.Result, error) {
			if archived && r.Path == doc {
				return fetchtest.Archived(), nil
			}
			res, err := read(ctx, r)
			if err == nil && r.Path != doc && res.Response.Status == protocol.StatusOK {
				res.Response.Metadata["current-version"] = "3"
			}
			return res, err
		}
		rows := scan(t, client, "mark://team"+doc, &Options{History: true, IncludeArchived: archived})
		want := []Link{{To: "mark://team/api/a.md", Rel: "uses"}, {To: "mark://team/api/journal/"}}
		if len(rows) != 3 {
			t.Fatal(rows)
		}
		for i := range rows {
			r := &rows[i]
			if r.Pinned || r.URL != "mark://team"+doc || r.Title != "v2" || !slices.Equal(r.Links, want) || !r.Changes.Known ||
				(i > 0 && len(r.Changes.Added)+len(r.Changes.Removed) != 0) {
				t.Fatalf("v%d archived=%t title=%q: %v changes %+v", r.Version, archived, r.Title, r.Links, r.Changes)
			}
		}
	}
}

func TestPublisherModeDoesNotChangeDocumentHistory(t *testing.T) {
	src := inventory(1)
	read := src.FetchFn
	src.FetchFn = func(ctx context.Context, r fetch.FetchRequest) (fetch.Result, error) {
		res, err := read(ctx, r)
		if err != nil {
			return res, err
		}
		res.Response.Body = "# Text\n\n[Guide](guide.md)"
		if res.Response.Metadata["version"] == "2" {
			res.Response.Metadata["mode"] = "binary"
		}
		return res, nil
	}
	rows := scan(t, src, "mark://team/docs/note.md", &Options{History: true})
	if len(rows) != 3 || rows[1].Title != "Text" || rows[1].Metadata["mode"] != "binary" || !slices.Equal(rows[1].Links, rows[0].Links) ||
		len(rows[1].Changes.Removed) != 0 || len(rows[2].Changes.Added) != 0 {
		t.Fatalf("publisher mode changed valid text: %+v", rows)
	}
}

func TestQueryCanonicalDirectoryScope(t *testing.T) {
	src := inventory(1)
	src.ListFn = func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
		if r.Path != "/fixture/adr/" {
			return fetch.Result{}, errors.New("unexpected scope " + r.Path)
		}
		return fetchtest.ListPage(r.Path, "", "guide.md"), nil
	}
	rows := scan(t, src, "mark://team/fixture/./adr//", &Options{})
	if len(rows) != 1 || rows[0].URL != "mark://team/fixture/adr/guide.md" {
		t.Fatal(rows)
	}
	root, err := links.ParseMark("mark://team/fixture/%2e%2e/adr/")
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Options{}).Scan(t.Context(), Target{Root: root, Source: src}, func(*Row) error { return nil }); err == nil || len(src.ListCalls) != 1 {
		t.Fatalf("traversal: %v %v", err, src.ListCalls)
	}
}
