package main

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/memtest"
	"github.com/latebit-io/demarkus/protocol/render"
)

func directModel(t *testing.T, src *fetchtest.Client) model {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m := initialModel("", browserSource{}, "dark", nil)
	m.fetcher = src
	m.graphStore = nil
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 105, Height: 24}, false)
	return fetched(t, m, "mark://example:9031/docs/notes.md", "# Notes\n\n[Guide](guide.md)\n")
}

func showPanel(t *testing.T, m model, key rune) model {
	t.Helper()
	return terminalStep(t, m, tea.KeyPressMsg{Code: key}, true)
}

func TestDirectorySidebarAndPagination(t *testing.T) {
	src := &fetchtest.Client{ListFn: func(_ context.Context, req fetch.ListRequest) (fetch.Result, error) {
		switch req.Path {
		case "/docs/":
			if req.Cursor == "next" {
				return fetchtest.ListPage(req.Path, "", "other.md"), nil
			}
			return fetchtest.ListPage(req.Path, "next", "abc/", "mailto:one.md"), nil
		case "/docs/abc/":
			return fetchtest.ListPage(req.Path, "", "inside.md"), nil
		default:
			return fetch.Result{}, errors.New("wrong directory")
		}
	}}
	m := showPanel(t, directModel(t, src), 'e')
	if m.panel.next != "next" || m.panel.item().url != "mark://example:9031/docs/abc/" {
		t.Fatalf("%+v", m.panel)
	}
	m = showPanel(t, m, tea.KeyRight)
	if m.panel.item().label != "inside.md" {
		t.Fatal(m.panel)
	}
	m = showPanel(t, m, tea.KeyLeft)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'j'}, false)
	if m.panel.item().url != "mark://example:9031/docs/mailto:one.md" {
		t.Fatal(m.panel)
	}
	m = showPanel(t, m, 'n')
	if m.panel.item().label != "other.md" || m.histIdx != 0 {
		t.Fatal(m.panel)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEscape}, false)
	if m.panel.kind != "" || len(m.history) != 1 || m.viewport.Width() != m.width || len(m.links) != 1 {
		t.Fatal("file navigation damaged the document")
	}
}

func TestVersionsPanelAndOlderDiff(t *testing.T) {
	src := &fetchtest.Client{
		VersionsFn: func(_ context.Context, req fetch.VersionsRequest) (fetch.Result, error) {
			return fetchtest.Versions(req.Path, 4), nil
		},
		FetchFn: fetchtest.History("/docs/notes.md", map[string]string{"current-version": "4", "modified": "2026-01-01T00:00:00Z"}, "# First\n", "# Second\n\n[Guide](guide.md)\n", "# Third\n", "# Fourth\n"),
	}
	m := showPanel(t, directModel(t, src), 'v')
	if len(m.panel.items) != 4 || m.panel.item().version != 4 {
		t.Fatal(m.panel)
	}
	m.panel.move(2)
	m = showPanel(t, m, tea.KeyEnter)
	if !strings.HasSuffix(m.currentURL, "notes.md/v2") || !slices.Equal(m.links, []string{"mark://example:9031/docs/guide.md"}) {
		t.Fatalf("%q %v", m.currentURL, m.links)
	}
	m = showPanel(t, m, 'D')
	if !strings.Contains(m.diffView.View(), "-# First") || !strings.Contains(m.diffView.View(), "+# Second") || m.panel.note != "v1 → v2" {
		t.Fatal(m.View().Content)
	}
	m.closePanel()
	if m.histIdx != 1 || m.panel.diff != "" || !strings.Contains(m.viewport.View(), "Second") {
		t.Fatal("lost revision")
	}
	m = showPanel(t, m, 'v')
	if m.panel.item().version != 2 || src.VersionsCalls[2].Path != "/docs/notes.md" {
		t.Fatal("wrong selected revision")
	}
}

func TestDirectSearchPreviewAndSubmission(t *testing.T) {
	src := &fetchtest.Client{LookupFn: func(_ context.Context, req fetch.LookupRequest) (fetch.Result, error) {
		if req.Match != protocol.MatchBody || req.Host != "example:9031" {
			return fetch.Result{}, errors.New("wrong search")
		}
		return fetchtest.Lookup(req.Query, "/", req.Match, render.LookupRow{Path: "/docs/guide.md", Anchor: "setup", Title: "Install (v2)", Snippet: "Search text"}), nil
	}}
	m := directModel(t, src)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: '/'}, false)
	m.addressBar.SetValue("/Search")
	cmd := m.startPanel(panelRequest{kind: searchPanel, target: "Search"})
	m = terminalStep(t, m, cmd(), false)
	if len(m.panel.items) != 1 || m.panel.selected != -1 || !strings.Contains(m.View().Content, "Search text") {
		t.Fatal(m.View().Content)
	}
	m = showPanel(t, m, tea.KeyEnter)
	if !slices.Equal(m.links, []string{"mark://example:9031/docs/guide.md#setup"}) || len(src.LookupCalls) != 2 {
		t.Fatalf("%v %+v", m.links, src.LookupCalls)
	}
	for _, key := range "bdr" {
		m = terminalStep(t, m, tea.KeyPressMsg{Code: key}, false)
	}
	if m.viewMode != viewDocument || len(m.bookmarkStore.List()) != 0 {
		t.Fatal("search stored as document")
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, false)
	if m.reader().scope != "mark://example:9031/" {
		t.Fatal("duplicated search lost the Soul")
	}
}

func TestSearchPanelLabelsPartialRows(t *testing.T) {
	for allTerms, want := range map[int]string{0: "All rows partial", 1: "Some rows partial", 2: ""} {
		src := &fetchtest.Client{LookupFn: func(_ context.Context, req fetch.LookupRequest) (fetch.Result, error) {
			return fetchtest.PartialLookup(req.Query, "/", allTerms, render.LookupRow{Path: "/a.md", Title: "A"}, render.LookupRow{Path: "/b.md", Title: "B"}), nil
		}}
		m := directModel(t, src)
		p, err := m.reader().matches(t.Context(), "wire transfer refunds")
		if err != nil || p.note != want || len(p.items) != 2 {
			t.Errorf("%d full rows: note %q, %d items, err %v; want %q", allTerms, p.note, len(p.items), err, want)
		}
	}
}

func TestSearchPanelNamesUnmatchedWords(t *testing.T) {
	src := &fetchtest.Client{LookupFn: func(_ context.Context, req fetch.LookupRequest) (fetch.Result, error) {
		answer := render.Lookup{Query: req.Query, Scope: "/", Match: fetch.MatchBody, Total: 1, Unmatched: []string{"payroll", "refunds"}}
		return fetch.Result{Response: answer.Response([]render.LookupRow{{Path: "/a.md", Title: "A"}})}, nil
	}}
	m := terminalStep(t, directModel(t, src), tea.WindowSizeMsg{Width: 80, Height: 24}, false)
	p, err := m.reader().matches(t.Context(), "payroll transfer refunds")
	if err != nil {
		t.Fatal(err)
	}
	m.setPanel(p)
	if view := m.View().Content; !strings.Contains(view, "No match: payroll, refunds") {
		t.Errorf("unmatched words not visible at 80 columns:\n%s", view)
	}
}

func TestSearchPanelCountsLeftOutSections(t *testing.T) {
	src := &fetchtest.Client{LookupFn: func(_ context.Context, req fetch.LookupRequest) (fetch.Result, error) {
		answer := render.Lookup{Query: req.Query, Scope: "/", Match: fetch.MatchBody, Total: 1, Unmatched: []string{"payroll"}, LeftOut: 4}
		return fetch.Result{Response: answer.Response([]render.LookupRow{{Path: "/a.md", Title: "A"}})}, nil
	}}
	m := terminalStep(t, directModel(t, src), tea.WindowSizeMsg{Width: 120, Height: 24}, false)
	p, err := m.reader().matches(t.Context(), "payroll transfer refunds")
	if err != nil {
		t.Fatal(err)
	}
	m.setPanel(p)
	if view := m.View().Content; !strings.Contains(view, "No match: payroll · All rows partial · 4 left out") {
		t.Errorf("notes not visible at 120 columns:\n%s", view)
	}
}

type envelopeGateway struct{ terminalGateway }

func (*envelopeGateway) Page(_ context.Context, r knowledge.Request) (fetch.Result, error) {
	res := fetchtest.PartialLookup(r.Target, "/", 0, render.LookupRow{Path: "mark://team/a.md", Title: "A"})
	text := mcpfmt.Format(res, mcpfmt.Options{Envelope: &mcpfmt.LookupAll, Verbose: r.Verbose})
	head, body, _ := strings.Cut(text, "\n\n")
	meta := map[string]string{}
	for line := range strings.Lines(head) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
		meta[key] = value
	}
	return fetch.Result{Response: protocol.Response{Status: meta["status"], Metadata: meta, Body: body}}, nil
}

func TestSystemSearchPanelLabelsPartialRows(t *testing.T) {
	p, err := (terminalReader{system: &envelopeGateway{}}).matches(t.Context(), "wire transfer refunds")
	if err != nil || p.note != "All rows partial" || len(p.items) != 1 {
		t.Errorf("note %q, %d items, err %v; want the partial row labelled", p.note, len(p.items), err)
	}
}

func TestSearchPanelJoinsCatalogAndPartialNotes(t *testing.T) {
	src := &fetchtest.Client{LookupFn: func(_ context.Context, req fetch.LookupRequest) (fetch.Result, error) {
		res := fetchtest.PartialLookup(req.Query, "/", 1, render.LookupRow{Path: "/a.md", Title: "A"}, render.LookupRow{Path: "/b.md", Title: "B"})
		res.Response.Body += "\nnote: answered from the catalog (no body match): team-b\n"
		return res, nil
	}}
	m := directModel(t, src)
	p, err := m.reader().matches(t.Context(), "wire transfer refunds")
	if err != nil || p.note != "Catalog only in some worlds · Some rows partial" {
		t.Errorf("note %q, err %v; want both notes", p.note, err)
	}
}

func TestPreviewCannotReplaceEditedAddress(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{}
	m := initialModel("", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: '/'}, false)
	m = terminalStep(t, m, tea.PasteMsg{Content: "Guide"}, false)
	seq := m.panelSeq
	m = terminalStep(t, m, tea.PasteMsg{Content: " today"}, false)
	m = terminalStep(t, m, panelResult{seq: seq, data: panel{kind: searchPanel, note: "stale"}}, false)
	if !m.panel.pending || m.panel.note != "" || m.addressBar.Value() != "/Guide today" {
		t.Fatal("stale preview")
	}
	m = showPanel(t, m, tea.KeyEnter)
	if m.panel.kind != "" || m.status != "partial" || g.requests[1].Match != protocol.MatchBody {
		t.Fatalf("submission lost preview mode: %v", g.requests)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: '/'}, false)
	m = terminalStep(t, m, tea.PasteMsg{Content: "hidden"}, false)
	g.login = "second"
	m = terminalStep(t, m, panelResult{seq: m.panelSeq, data: panel{kind: searchPanel, note: "private"}}, false)
	if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.panel.kind != "" || m.panelCancel != nil {
		t.Fatal("login did not discard previews")
	}
}

func TestPanelLayoutAndLinkOffsets(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	m.setPanel(panel{kind: relatedPanel, items: []panelItem{{label: strings.Repeat("漢", 120) + hostile, detail: hostile, url: "mark://x/"}}})
	for _, width := range []int{100, 42, 80} {
		m = terminalStep(t, m, tea.WindowSizeMsg{Width: width, Height: 24}, false)
		v := m.View().Content
		if lipgloss.Height(v) != 24 || lipgloss.Width(v) > width || strings.Contains(v, "\x1b]0;") {
			t.Fatalf("invalid dimensions or control bytes at %d: %dx%d\n%s", width, lipgloss.Width(v), lipgloss.Height(v), v)
		}
		if width > 74 {
			region := m.linkSegs[0]
			if m.linkAt(region.StartCol+m.panelWidth(), region.Line+2) != 0 || m.linkAt(region.StartCol, region.Line+2) != -1 {
				t.Fatal("incorrect pane offset")
			}
		}
	}
	m.closePanel()
	m = terminalStep(t, m, tea.KeyPressMsg{Code: '?'}, false)
	if !strings.Contains(m.viewport.View(), "Quit") {
		t.Fatal(m.viewport.View())
	}
}

func TestDirectGraphSharesTheAuthoredIndexBase(t *testing.T) {
	src := &fetchtest.Client{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			return fetchtest.Head("# Hub\n[Guide](guide.md)", 3, map[string]string{"rel-uses": "related.md"}), nil
		},
		ListFn: func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
			if r.Path != "/area/docs/" {
				return fetch.Result{}, errors.New("unexpected probe")
			}
			return fetchtest.ListPage(r.Path, "", "guide.md"), nil
		},
	}
	m := directModel(t, src)
	const raw = "mark://example:9031/area/docs"
	next, cmd := m.followLink("MARK://example:9031/area/docs")
	m = terminalStep(t, next.(model), cmd(), false)
	if m.currentURL != raw || !slices.Equal(m.links, []string{raw + "/guide.md"}) {
		t.Fatalf("%q links %v", m.currentURL, m.links)
	}
	store := graphstore.New()
	if _, err := store.CrawlAndPersist(t.Context(), raw, m.reader().graphFetch(), graphstore.CrawlOptions{MaxDepth: 0}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"related.md", "guide.md"} {
		if back := store.Backlinks(raw + "/" + name); !slices.Equal(back, []string{raw}) {
			t.Fatalf("backlinks of %s: %v", name, back)
		}
	}
}

func TestLoginChangeCannotUncoverPreviousPanel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{login: "old"}
	m := openWorld(t, g, "mark://team/a.md")
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 52, Height: 22}, false)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'u'}, false)
	g.login = "new"
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'q'}, false)
	if !errors.Is(m.err, knowledge.ErrLoginChanged) || strings.Contains(m.View().Content, "Guide") {
		t.Fatal("previous login was visible")
	}
	g.loginErr = errors.New("cannot read session")
	m.loginID = "new"
	m = tabShortcut(t, m, 'o')
	if !m.goHome {
		t.Fatal("unable to leave a session")
	}
}

func TestDiffStorageTracksContentNotWindowWidth(t *testing.T) {
	var shown string
	heap := memtest.Retained(func() {
		shown = renderDiff(strings.Repeat("+added\n", 10000), 180)
	})
	runtime.KeepAlive(shown)
	if heap > 1<<20 {
		t.Fatalf("short lines retained %d bytes", heap)
	}
}

func TestRetryAfterFailedHomeLoadKeepsEnvironmentIsolated(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_AUTH", "other-host")
	src := &fetchtest.Client{}
	m := initialModel("mark://example/", browserSource{noEnv: true}, "dark", nil)
	m = terminalStep(t, m, fetchResult{seq: m.fetchSeq, err: errBoom}, false)
	m.fetcher = src
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'f'}, false)
	m = showPanel(t, m, tea.KeyEnter)
	if len(src.FetchCalls) != 1 || src.FetchCalls[0].Token != "" || m.authOrigin != "" {
		t.Fatal("retried with an unrelated environment token")
	}
}

func TestSearchLabelsCatalogFallback(t *testing.T) {
	m := directModel(t, &fetchtest.Client{LookupFn: func(context.Context, fetch.LookupRequest) (fetch.Result, error) {
		return fetchtest.Lookup("word", "/", ""), nil
	}})
	p, err := m.reader().matches(t.Context(), "word")
	if err != nil || !strings.Contains(p.note, "Catalog only") {
		t.Fatalf("%+v: %v", p, err)
	}
	result := m.reader().load(t.Context(), pageRequest{address: "/word"})
	if result.err != nil || !strings.Contains(result.result.Response.Body, "Catalog results only") {
		t.Fatalf("%+v", result)
	}
}
