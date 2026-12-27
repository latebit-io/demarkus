package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/docframe"
	"github.com/latebit-io/demarkus/protocol/memtest"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestBrowserReadsFullPagesWithMetadata(t *testing.T) {
	const notice = "non-markdown or binary document (12 bytes); not rendered as text."
	body := "# Handbook\n\n## Über\n\nSection.\n\n## Next\n\n" + strings.Repeat("Paragraph.\n", 1000) + "End."
	system := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer terminal" {
			t.Error("wrong credential")
		}
		var call struct {
			ID     any
			Method string
			Params struct {
				Name      string
				URI       string
				Arguments map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch call.Method {
		case "server/discover":
			result = map[string]any{"supportedVersions": []string{mcp.ProtocolVersion20260728}, "capabilities": map[string]any{"tools": map[string]any{}, "resources": map[string]any{}}}
		case "resources/read":
			text := "# Context: /\n"
			if call.Params.URI == "mark://team/retired/.context" {
				text = "status: archived\n\nRetired project.\n"
			}
			result = map[string]any{"contents": []any{map[string]any{"uri": call.Params.URI, "text": text}}}
		case "tools/call":
			args := call.Params.Arguments
			if call.Params.Name != "mark_fetch" || args["force"] != true {
				t.Errorf("expected full FETCH, got %v", call.Params)
			}
			text := "status: ok\nversion: 3\nmodified: today\nrel-uses: /doc.md\n\n" + docframe.Frame(body)
			switch args["url"] {
			case "mark://team/", "mark://team/docs/":
			case "mark://team/image.bin":
				text = "status: ok\nversion: 1\nmode: binary\n\n" + notice
			case "mark://team/text.md":
				text = "status: ok\nversion: 1\nmode: binary\n\n" + docframe.Frame(notice)
			case "mark://team/missing.md":
				text = "status: not-found\n\nmissing.md not found"
			default:
				t.Errorf("unexpected target %v", args)
			}
			result = mcp.NewToolResultText(text)
		default:
			t.Errorf("unexpected method %s", call.Method)
		}
		respond(t, w, map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	}))
	t.Setenv("DEMARKUS_AUTH", "direct")
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "terminal")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.Origin())
	reader := system.NewReader()
	defer func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, path := range []string{"image.bin", "text.md"} {
		res, err := reader.Page(t.Context(), Request{Action: "fetch", Target: "mark://team/" + path})
		if err != nil || res.Binary() != (path == "image.bin") || res.Response.Body != notice || res.Response.Metadata["mode"] != "binary" {
			t.Fatalf("%s: %+v %v", path, res, err)
		}
	}
	for _, raw := range []string{"mark://team", "mark://team/", "mark://team/docs/"} {
		got, err := reader.Page(t.Context(), Request{Action: "fetch", Target: raw})
		if err != nil || got.Response.Status != protocol.StatusOK || got.Response.Body != body || got.Response.Metadata["version"] != "3" || got.Response.Metadata["rel-uses"] != "/doc.md" {
			t.Fatalf("fetch %q: %d bytes %v %v", raw, len(got.Response.Body), got.Response.Metadata, err)
		}
	}
	got, err := reader.Page(t.Context(), Request{Action: "fetch", Target: "mark://team/docs/#%C3%BCber"})
	if err != nil || !strings.Contains(got.Response.Body, "Section.") || strings.Contains(got.Response.Body, "Next") {
		t.Fatalf("section: %d bytes %v", len(got.Response.Body), err)
	}
	got, err = reader.Page(t.Context(), Request{Action: "fetch", Target: "mark://team/missing.md"})
	if err != nil || got.Response.Status != protocol.StatusNotFound || got.Response.Body != "missing.md not found" {
		t.Fatalf("missing page: %v %v", got, err)
	}
	for _, tc := range []struct{ path, status, body string }{
		{"/.context", protocol.StatusOK, "# Context: /\n"},
		{"/retired/.context", protocol.StatusArchived, "Retired project.\n"},
	} {
		got, err = reader.Page(t.Context(), Request{Action: "fetch", Target: "mark://team" + tc.path})
		if err != nil || got.Response.Status != tc.status || got.Response.Body != tc.body {
			t.Errorf("primer %q: %v %v", tc.path, got, err)
		}
	}
}

func TestBrowserRequests(t *testing.T) {
	for _, tc := range []struct {
		req  Request
		tool string
		args map[string]any
	}{
		{Request{Action: "search", Target: "guide", Verbose: true}, "mark_lookup", map[string]any{"query": "guide", "verbose": true}},
		{Request{Action: "search", Target: "guide", Scope: "/my docs/100%/"}, "mark_lookup", map[string]any{"query": "guide", "url": "/my%20docs/100%25/"}},
		{Request{Action: "list", Target: "mark://team", Cursor: "continue", IncludeArchived: true, Limit: 2}, "mark_list",
			map[string]any{"url": "mark://team/", "cursor": "continue", "page_size": 2, "include_archived": true}},
		{Request{Action: "lookup", Target: "café", Scope: "mark://team/notes/", Match: "body", Filter: "topic=test", Limit: 3}, "mark_lookup",
			map[string]any{"query": "café", "url": "mark://team/notes/", "match": "body", "filter": "topic=test", "limit": 3, "verbose": true}},
		{Request{Action: "versions", Target: "mark://team/notes/a.md"}, "mark_versions", map[string]any{"url": "mark://team/notes/a.md"}},
	} {
		tool, args, err := tc.req.tool()
		if err != nil || tool != tc.tool || !maps.Equal(args, tc.args) {
			t.Errorf("%s: got %s %v %v", tc.tool, tool, args, err)
		}
	}
	for _, r := range []Request{
		{Action: "lookup", Target: "test", Scope: "mark://team:6309/"},
		{Action: "lookup", Target: "test", Scope: "mark://team/", Match: "similar"},
		{Action: "search", Target: "test", Scope: "docs/"},
		{Action: "search", Target: "test", Scope: "mark://team/"},
		{Action: "list", Target: "mark://team", Limit: -1},
		{Action: "list", Target: "mark://team", Limit: protocol.MaxListPageSize + 1},
	} {
		if _, _, err := r.tool(); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestFramePadding(t *testing.T) {
	for _, body := range []string{"", "\n", "abc", "abc\n", "abc\n\n", docframe.Frame("inner")} {
		if got, err := resourceText(docframe.Frame(body), ""); err != nil || got != body {
			t.Errorf("frame round trip %q: got %q %v", body, got, err)
		}
	}
}

func TestBrowserRequiresPlainStatus(t *testing.T) {
	for _, text := range []string{"# Document", "status: ", "status: bad\x1b[2J", "status: ok\u202e", "status: ok\ninvalid\n\nbody"} {
		if _, err := parseResponse(text); err == nil {
			t.Errorf("accepted malformed envelope %q", text)
		}
	}
}

func TestBrowserRejectsAmbiguousMetadata(t *testing.T) {
	for _, fields := range []string{
		"status: not-found",
		"version: 1\nversion: 2",
		"invalid key: unsupported",
		"rel-uses: /one.md\r/two.md",
		"next-cursor: x\x1b[2J",
		"tags: a\u202eb",
		"title: \xff",
	} {
		if _, err := parseResponse("status: ok\n" + fields + "\n\nbody"); err == nil {
			t.Errorf("accepted malformed metadata %q", fields)
		}
	}
	const body = "status: not-found\nversion: 1\nversion: 2"
	got, err := parseResponse("status: ok\ntags: \ntitle: Guide: Café\n\n" + body)
	want := map[string]string{"tags": "", "title": "Guide: Café"}
	if err != nil || !maps.Equal(got.Metadata, want) || got.Body != body {
		t.Fatalf("valid metadata: got %+v, %v", got, err)
	}
}

func TestBrowserMetadataReleasesBodies(t *testing.T) {
	var pages []protocol.Response
	growth := memtest.Retained(func() {
		for i := range 24 {
			text := fmt.Sprintf("status: ok\nversion: %d\n\n%s", i, memtest.AgentGraphBody(i))
			resp, err := parseResponse(text)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body = ""
			pages = append(pages, resp)
		}
	})
	runtime.KeepAlive(pages)
	if growth > 1<<20 {
		t.Fatalf("response headers retained %d bytes", growth)
	}
}

func TestGraphReleasesUnrelatedKnowledgeMetadata(t *testing.T) {
	store := graphstore.New()
	summary := strings.Repeat("Knowledge document summary. ", 134)
	growth := memtest.Retained(func() {
		for i := range 2000 {
			text := fmt.Sprintf("status: ok\nversion: 7\netag: tag-%d\nsummary: %s\nrel-uses: /guide.md\n\n# Document %d\n", i, summary, i)
			resp, err := parseResponse(text)
			if err != nil {
				t.Fatal(err)
			}
			store.ObserveDocument(fmt.Sprintf("mark://team/doc-%d.md", i), graph.FetchResult{
				Status: resp.Status, Metadata: resp.Metadata, Body: resp.Body,
			})
		}
	})
	if store.NodeCount() != 2000 || len(store.Backlinks("mark://team/guide.md")) != 2000 || store.GetNode("mark://team/doc-10.md").Etag != "tag-10" {
		t.Fatal("lost graph evidence")
	}
	if growth > 7<<20 {
		t.Fatalf("graph retained %d bytes after releasing the response headers", growth)
	}
}

func TestKnowledgeGraphChargesHTTPReads(t *testing.T) {
	var attempts atomic.Int32
	system := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			ID     any
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch call.Method {
		case "server/discover":
			result = map[string]any{"supportedVersions": []string{mcp.ProtocolVersion20260728}, "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/call":
			switch attempts.Add(1) {
			case 1:
				result = mcp.NewToolResultText("status: ok\nversion: 1\n\n" + docframe.Frame(strings.Repeat("<", 450)))
			case 2:
				http.Error(w, strings.Repeat("e", 2048), http.StatusBadGateway)
				return
			case 3:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				if _, err := io.WriteString(w, strings.Repeat("r", 900)); err != nil {
					t.Error(err)
				}
				return
			default:
				result = mcp.NewToolResultText("status: ok\nversion: 1\n\n" + docframe.Frame("# Welcome"))
			}
		default:
			t.Errorf("unexpected method %s", call.Method)
			return
		}
		respond(t, w, map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	}))
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "read")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.Origin())
	b := system.NewReader()
	defer func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	}()
	id, err := RequireLogin(b)
	if err != nil {
		t.Fatal(err)
	}
	const root = "mark://team/doc.md"
	opts := graph.CrawlOptions{MaxFetchBytes: 1024}
	read := graphstore.NewEtagFetcher(GraphFetch(b, id))
	for _, scenario := range []string{"encoded", "failed", "retried"} {
		g, err := graph.Crawl(t.Context(), root, read, opts)
		if !errors.Is(err, graph.ErrIncomplete) || g.Outcome.ReadBytes != opts.MaxFetchBytes || !slices.Contains(g.Outcome.Reasons, graph.ReasonByteCap) || g.Outcome.Complete {
			t.Errorf("%s response escaped budget: %+v, %v", scenario, g.Outcome, err)
		}
	}
	g, err := graph.Crawl(t.Context(), root, read, opts)
	if err != nil || !g.Outcome.Complete || g.Outcome.ReadBytes <= g.Outcome.FetchedBytes || g.GetNode(root).Title != "Welcome" {
		t.Fatalf("next crawl: %+v, %v", g.Outcome, err)
	}
}

func TestDirectoryLinksCanonicalizeDecodedScopes(t *testing.T) {
	res := render.ListResponse("/fixture/adr/", []render.ListEntry{{Name: "docs:guide.md"}}, "")
	for _, action := range []string{"fetch", "list"} {
		req := Request{Action: action, Target: "mark://team/fixture/%2E/adr//"}
		body, err := DirectoryLinks(req, res)
		if err != nil || !strings.HasPrefix(body, render.IndexHeading("/fixture/adr/")) || !strings.Contains(body, "mark://team/fixture/adr/docs:guide.md") {
			t.Fatalf("%s: %s %v", action, body, err)
		}
		req.Target = "mark://team/disallowed/%2E%2E/fixture/adr/"
		if _, err := DirectoryLinks(req, res); err == nil {
			t.Fatal("accepted traversal")
		}
	}
}

func TestBrowserAddressesRejectTraversalBeforeNormalization(t *testing.T) {
	for _, raw := range []string{"mark://team/fixture/%2E%2E/docs/", "mark://team/fixture/../docs/", "mark://team/fixture%2F..%2Fdocs/", "mark://team/%5C"} {
		if _, err := DirectURL(raw); err == nil {
			t.Errorf("direct accepted %s", raw)
		}
		if _, err := NormalizeURL(raw); err == nil {
			t.Errorf("gateway accepted %s", raw)
		}
	}
}

type directoryProbe func(Request) (fetch.Result, error)

func (read directoryProbe) Page(_ context.Context, req Request) (fetch.Result, error) {
	return read(req)
}

func TestFailedDirectoryProbePreservesNewerRead(t *testing.T) {
	const root = "mark://team/docs"
	for _, failure := range []string{"transport", "status", "metadata"} {
		t.Run(failure, func(t *testing.T) {
			store := graphstore.New()
			var newer graph.Observation
			reader := directoryProbe(func(req Request) (fetch.Result, error) {
				if req.Action == "fetch" {
					return fetch.Result{Response: protocol.Response{
						Status: protocol.StatusOK, Body: "[Old](old.md)", Metadata: map[string]string{"version": "1", "etag": "old"},
					}}, nil
				}
				if req.Action != "list" || req.Target != root+"/" {
					t.Errorf("unexpected probe: %+v", req)
				}
				store.ObserveDocument(root, graph.FetchResult{
					Status: protocol.StatusOK, Body: "[New](new.md)", Directory: true, Metadata: map[string]string{"version": "2", "etag": "new"},
				})
				newer = store.GetNode(root).Observation
				switch failure {
				case "transport":
					return fetch.Result{}, errors.New("offline")
				case "status":
					return fetch.Result{Response: protocol.Response{Status: protocol.StatusServerError, Body: "offline"}}, nil
				default:
					return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK}}, nil
				}
			})
			g, err := store.CrawlAndPersist(t.Context(), root, graphRead(reader, ""), graphstore.CrawlOptions{})
			if !errors.Is(err, graph.ErrIncomplete) || g.GetNode(root).Error == "" {
				t.Fatalf("missing failure: %v", err)
			}
			if got := store.GetNode(root).Observation; got != newer || got.Freshness() != "fresh" {
				t.Fatalf("probe changed newer read: %+v, want %+v", got, newer)
			}
			if len(store.Backlinks(root+"/new.md")) != 1 || store.EdgeCount() != 1 {
				t.Fatal("failed probe changed the current links")
			}
		})
	}
}
