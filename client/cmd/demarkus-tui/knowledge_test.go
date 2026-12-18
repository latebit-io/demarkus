package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/memtest"
	"github.com/latebit-io/demarkus/protocol/render"
)

type terminalGateway struct {
	requests []knowledge.Request
	login    string
	loginErr error
}

func (*terminalGateway) Origin() string { return "https://team.example" }

func (g *terminalGateway) LoginID() (string, error) {
	if g.loginErr != nil {
		return "", g.loginErr
	}
	if g.login == "" {
		return "first", nil
	}
	return g.login, nil
}

func (g *terminalGateway) Page(ctx context.Context, r knowledge.Request) (fetch.Result, error) {
	if err := ctx.Err(); err != nil {
		return fetch.Result{}, err
	}
	if g.login != "" && r.LoginID != g.login {
		return fetch.Result{}, knowledge.ErrLoginChanged
	}
	g.requests = append(g.requests, r)
	switch r.Action {
	case "worlds":
		body := "| world | url | address | writable |\n|-------|-----|---------|----------|\n| team | | mark://private:6309 | yes |\n"
		return fetch.Result{Response: protocol.Response{Status: "ok", Metadata: map[string]string{"count": "1"}, Body: body}}, nil
	case "search":
		body := "# Matches\n\n" + render.LookupHeader(render.Columns{}) + "| mark://other/guide%20one.md#setup | 0.70 | Getting started | go |\n\n## World failures\n\n| World | Error |\n|---|---|\n| team | offline |\n"
		return fetch.Result{Response: protocol.Response{Status: "partial", Metadata: map[string]string{"matches": "1", "failed": "1"}, Body: body}}, nil
	case "list":
		if strings.HasSuffix(r.Target, ".md/") {
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusNotFound}}, nil
		}
		if r.Cursor == "" {
			return fetchtest.ListPage("/", "second", "a.md"), nil
		}
		return fetchtest.ListPage("/", "", "b.md"), nil
	case "fetch":
		switch r.Target {
		case "mark://team", "mark://team/":
			return fetchtest.Head("# Authored hub\n\n[Open](a.md)\n", 7, map[string]string{"modified": "today"}), nil
		case "mark://team/a.md":
			return fetchtest.Head("# Guide\n\n[Other world](mark://other/guide.md)\n", 5, nil), nil
		}
		return fetchtest.Head("# Setup\n\n[More](other.md)\n", 1, nil), nil
	default:
		return fetch.Result{}, fmt.Errorf("unexpected request %q", r.Action)
	}
}

func terminalStep(t *testing.T, m model, msg tea.Msg, run bool) model {
	t.Helper()
	next, cmd := m.Update(msg)
	if run {
		if cmd == nil {
			t.Fatalf("missing command for %v", msg)
		}
		next, _ = next.Update(cmd())
	}
	return next.(model)
}

func TestKnowledgeNavigation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{}
	m := initialModel("", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
	m = terminalStep(t, m, m.initFetch(), false)
	if m.currentURL != "worlds" || m.graphStore == nil || m.graphStore.NodeCount() != 0 || m.bookmarkStore == nil || m.client != nil || len(m.links) != 2 || strings.Contains(m.rawBody, "private") {
		t.Fatalf("unexpected worlds page %q %v", m.rawBody, m.links)
	}
	key := func(code rune, run bool) { m = terminalStep(t, m, tea.KeyPressMsg{Code: code}, run) }
	key(tea.KeyTab, false)
	key(tea.KeyEnter, true)
	if g.requests[1].Action != "fetch" || !strings.Contains(m.rawBody, "Authored hub") || !strings.Contains(m.statusBarView(), "v7  today") || len(m.links) != 1 || m.links[0] != "mark://team/a.md" {
		t.Fatalf("authored page %q %q %v", m.rawBody, m.statusBarView(), m.links)
	}
	key('l', true)
	if g.requests[2].Action != "list" || len(m.links) != 1 || m.links[0] != "mark://team/a.md" || !strings.Contains(m.statusBarView(), "next page") {
		t.Fatalf("first page %v %v", m.links, m.err)
	}
	key('n', true)
	if g.requests[3].Cursor != "second" || m.links[0] != "mark://team/b.md" {
		t.Fatalf("second page %v", m.links)
	}
	key('[', false)
	if m.links[0] != "mark://team/a.md" {
		t.Fatal("history lost prior page")
	}
	key('/', false)
	m = terminalStep(t, m, tea.PasteMsg{Content: "café"}, false)
	key(tea.KeyEnter, true)
	if g.requests[4].Target != "café" || m.status != "partial" || !strings.Contains(m.rawBody, "offline") || len(m.links) != 1 {
		t.Fatalf("search %v %q %v", g.requests, m.rawBody, m.links)
	}
	key(tea.KeyTab, false)
	key(tea.KeyEnter, true)
	if g.requests[5].Target != "mark://other/guide%20one.md#setup" || m.links[0] != "mark://other/other.md" {
		t.Fatalf("section %v %v", g.requests, m.links)
	}
	key('d', true)
	if m.viewMode != viewGraph || m.crawling || len(m.graphNodes) == 0 || m.graphNodes[0].url != "mark://other/guide%20one.md" {
		t.Fatalf("Knowledge graph %v %v", m.graphNodes, m.err)
	}
	key(tea.KeyEscape, false)
	key('w', true)
	if m.currentURL != "worlds" {
		t.Fatal("world shortcut failed")
	}
	next, cmd := m.followLink("mark://other/slow.md")
	m = next.(model)
	key('[', false)
	m = terminalStep(t, m, cmd(), false)
	if m.currentURL != "worlds" || m.err != nil || m.loading {
		t.Fatal("stale result replaced the worlds page")
	}
}

func TestDirectDirectoryFetchKeepsIndex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	client := fetch.NewClient(fetch.Options{})
	defer client.Close()
	fake := &fetchtest.Client{FetchFn: func(_ context.Context, r fetch.FetchRequest) (fetch.Result, error) {
		return fetchtest.Head("# Authored "+r.Path, 1, nil), nil
	}}
	m := initialModel("", browserSource{direct: client}, "dark", nil)
	m.fetcher = fake
	cmd := m.startFetch("mark://example/docs/")
	defer m.cancelFetch()
	got := cmd().(fetchResult)
	if got.err != nil || got.result.Response.Body != "# Authored /docs/" || got.graphURL != "mark://example/docs/" {
		t.Fatalf("authored index %v", got)
	}
}

func TestKnowledgeMalformedAndEmptyPages(t *testing.T) {
	if _, err := worldLinks("https://example", "| bad:6309 | | | yes |", "1"); err == nil {
		t.Fatal("accepted world port")
	}
	if _, err := searchLinks("", protocol.Response{Body: "| https://outside | 1 | bad | |", Metadata: map[string]string{"matches": "1"}}); err == nil {
		t.Fatal("accepted external search result")
	}
	if _, err := searchLinks("", protocol.Response{Body: "", Metadata: map[string]string{"matches": "2"}}); err == nil {
		t.Fatal("silently lost results")
	}
	if got, err := searchLinks("", protocol.Response{Body: "", Metadata: map[string]string{"matches": "0"}}); err != nil || !strings.Contains(got, "No matches") {
		t.Fatalf("empty search %q %v", got, err)
	}
}

type largeGateway struct{}

func (largeGateway) Origin() string { return "https://large.example" }

func (largeGateway) LoginID() (string, error) { return "large", nil }

func (largeGateway) Page(context.Context, knowledge.Request) (fetch.Result, error) {
	body := render.LookupHeader(render.Columns{}) + strings.Repeat("| mark://team/guide.md | 0.7 | Guide | "+strings.Repeat("tag,", 125)+" |\n", 1000)
	return fetch.Result{Response: protocol.Response{Status: "ok", Body: body, Metadata: map[string]string{"matches": "1000"}}}, nil
}

func TestKnowledgeHistoryReleasesOriginalTables(t *testing.T) {
	var history []historyEntry
	retained := memtest.Retained(func() {
		for range 12 {
			page := (terminalReader{system: largeGateway{}}).load(t.Context(), pageRequest{address: "/guide"})
			if page.err != nil {
				t.Fatal(page.err)
			}
			if page.loginID != "large" {
				t.Fatalf("unexpected login %q", page.loginID)
			}
			history = append(history, historyEntry{rawBody: page.result.Response.Body, metadata: page.result.Response.Metadata})
		}
	})
	runtime.KeepAlive(history)
	if retained > 3<<20 {
		t.Fatalf("history retained %d bytes for twelve compact result pages", retained)
	}
}

type signingInGateway struct{ terminalGateway }

func (g *signingInGateway) LoginID() (string, error) {
	id := g.login
	g.login = "new"
	return id, nil
}

func TestKnowledgeFirstReadRequiresLogin(t *testing.T) {
	g := &signingInGateway{}
	m := initialModel("mark://team/", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	if m.err == nil || !strings.Contains(m.err.Error(), "knowledge login") || len(g.requests) != 0 || len(m.history) != 0 {
		t.Fatalf("unbound first page: %v %v", g.requests, m.err)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
	if m.err != nil || m.loginID != "new" || len(g.requests) != 1 || g.requests[0].LoginID != "new" {
		t.Fatalf("new login: %v %v", g.requests, m.err)
	}
}

func TestKnowledgeLoginChangeClearsHistoryAndCursor(t *testing.T) {
	for _, key := range []rune{'[', 'n'} {
		g := &terminalGateway{}
		m := initialModel("", browserSource{system: g}, "dark", nil)
		m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
		m = terminalStep(t, m, m.initFetch(), false)
		m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyTab}, false)
		m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, true)
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'l'}, true)
		if m.metadata["next-cursor"] == "" || len(m.history) != 3 || m.loginID != "first" {
			t.Fatalf("missing initial pages: %v %v", m.metadata, m.err)
		}
		g.login = "second"
		m = terminalStep(t, m, tea.KeyPressMsg{Code: key}, false)
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.histIdx != -1 || len(m.history) != 0 || m.metadata != nil || m.rawBody != "" || len(m.links) != 0 || m.loginID != "" {
			t.Fatalf("%c retained a page after switching accounts: %v", key, m.err)
		}
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
		if m.err != nil || m.currentURL != "worlds" || m.loginID != "second" || len(g.requests) != 4 || g.requests[3].Cursor != "" {
			t.Fatalf("restart: %v %v", g.requests, m.err)
		}
	}
}

func TestKnowledgeLoginMismatchSurvivesStoreFailure(t *testing.T) {
	g := &terminalGateway{}
	m := initialModel("", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	next, cmd := m.followLink("mark://team/")
	g.login = "second"
	page := cmd()
	g.loginErr = errors.New("unreadable session")
	m = terminalStep(t, next.(model), page, false)
	if !errors.Is(m.err, knowledge.ErrLoginChanged) || len(m.history) != 0 || m.rawBody != "" || m.loginID != "" || m.addressBar.Value() != "" {
		t.Fatalf("retained prior account after known login change: %v", m.err)
	}
}

func TestKnowledgeRejectsCompletedPageAfterLoginChange(t *testing.T) {
	g := &terminalGateway{}
	m := initialModel("", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
	m = terminalStep(t, m, m.initFetch(), false)
	next, cmd := m.followLink("mark://team/")
	page := cmd()
	g.login = "second"
	m = terminalStep(t, next.(model), page, false)
	if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.loading || m.currentURL != "" || m.rawBody != "" || len(m.history) != 0 || m.metadata != nil || len(m.links) != 0 {
		t.Fatalf("displayed stale page %q under new login: %v", m.currentURL, m.err)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
	if m.loginID != "second" || m.currentURL != "worlds" || len(m.history) != 1 {
		t.Fatalf("could not resume with new login: %v", m.err)
	}
}

func TestKnowledgeRechecksLoginBeforeDeferredDisplay(t *testing.T) {
	for _, change := range []string{"initial size", "viewport ready", "resize"} {
		g := &terminalGateway{}
		m := initialModel("mark://team/", browserSource{system: g}, "dark", nil)
		m = terminalStep(t, m, m.initFetch(), false)
		if !m.pendingRender || m.ready || m.loginID != "first" {
			t.Fatalf("page not pending: %v", m.err)
		}
		if change == "initial size" {
			g.login = "second"
		}
		first, ready := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		m = first.(model)
		if change != "initial size" {
			if ready == nil {
				t.Fatal("expected a deferred viewport update")
			}
			g.login = "second"
			if change == "resize" {
				m = terminalStep(t, m, tea.WindowSizeMsg{Width: 90, Height: 28}, false)
				if strings.Contains(m.viewport.View(), "a.md") {
					t.Error("resize displayed prior account")
				}
			}
			m = terminalStep(t, m, ready(), false)
		}
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.pendingRender || m.rawBody != "" || len(m.history) != 0 || m.addressBar.Value() != "" || strings.Contains(m.viewport.View(), "a.md") {
			t.Fatalf("%s retained prior account: %v", change, m.err)
		}
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
		if m.err != nil || m.loginID != "second" || m.currentURL != "worlds" {
			t.Fatalf("reload after account change: %v", m.err)
		}
	}
}

func TestKnowledgeResizeAfterLoginChange(t *testing.T) {
	for _, state := range []string{"retry", "help"} {
		g := &terminalGateway{}
		m := initialModel("mark://team/", browserSource{system: g}, "dark", nil)
		m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
		m = terminalStep(t, m, m.initFetch(), false)
		var pending tea.Msg
		if state == "retry" {
			m.fetchFailed(errors.New("offline"))
			m = terminalStep(t, m, tea.KeyPressMsg{Code: 'f'}, false)
			m.addressBar.SetValue("mark://team/a.md")
			next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			m, pending = next.(model), cmd()
		} else {
			m = terminalStep(t, m, tea.KeyPressMsg{Code: '?'}, false)
		}
		g.login = "second"
		m = terminalStep(t, m, tea.WindowSizeMsg{Width: 90, Height: 28}, false)
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || strings.Contains(m.viewport.View(), "a.md") {
			t.Errorf("resize during %s exposed the previous account: %v", state, m.err)
		}
		if pending != nil {
			m = terminalStep(t, m, pending, false)
		}
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.showHelp || m.loading || m.loginID != "" {
			t.Errorf("%s kept the prior page or hid the login error: %v", state, m.err)
		}
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
		if m.err != nil || m.loginID != "second" {
			t.Errorf("reload from %s failed: %v", state, m.err)
		}
	}
}

func TestKnowledgeRetryAdviceFitsViewport(t *testing.T) {
	m := initialModel("", browserSource{system: &terminalGateway{}}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 110, Height: 24}, false)
	m.viewport.SetContent(strings.Repeat("wide ", 80))
	m.viewport.SetXOffset(100)
	err := errors.New("connect to https://broker.example: transport error: failed to send request: failed to send request: Post https://broker.example/mcp: HTTP 429 Too Many Requests, retry after Fri, 18 Dec 2026 01:02:03 GMT")
	m = terminalStep(t, m, fetchResult{seq: m.fetchSeq, err: err}, false)
	for _, width := range []int{110, 46} {
		if m.width != width {
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: width, Height: 24}, false)
		}
		body := m.viewport.View()
		if rows := strings.Count(m.View().Content, "\n") + 1; rows != m.height {
			t.Errorf("width %d used %d rows, want %d", width, rows, m.height)
		}
		if !strings.Contains(body, "429") || !strings.Contains(body, "01:02:03") || !strings.Contains(body, "GMT") {
			t.Errorf("width %d clipped retry advice: %s", width, strings.TrimSpace(body))
		}
	}
}

func TestBareKnowledgeWorldPagination(t *testing.T) {
	g := &terminalGateway{}
	m := initialModel("mark://team", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'l'}, true)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'n'}, true)
	if len(g.requests) != 3 || g.requests[0].Action != "fetch" || g.requests[1].Target != "mark://team/" || g.requests[2].Cursor != "second" || m.links[0] != "mark://team/b.md" {
		t.Fatalf("pages %v links %v", g.requests, m.links)
	}
}

func TestKnowledgeEscapedResultTabOrder(t *testing.T) {
	body := render.LookupHeader(render.Columns{})
	for i, title := range []string{"First", "Install (v2)", "Third"} {
		body += fmt.Sprintf("| mark://team/%d.md | 0.5 | %s | |\n", i, render.Escape(title))
	}
	page, err := searchLinks("", protocol.Response{Body: body, Metadata: map[string]string{"matches": "3"}})
	if err != nil {
		t.Fatal(err)
	}
	m := initialModel("", browserSource{system: &terminalGateway{}}, "dark", nil)
	defer m.cancelFetch()
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
	m = fetched(t, m, "/install", page)
	for i := range 3 {
		m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		if m.linkIdx != i || !m.linkVisible(i) {
			t.Fatalf("tab %d selected %d, regions %v", i+1, m.linkIdx, m.linkSegs)
		}
	}
}

func TestKnowledgePendingPageCannotInterruptSearch(t *testing.T) {
	g := &terminalGateway{}
	m := initialModel("", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
	m = terminalStep(t, m, m.initFetch(), false)
	next, cmd := m.followLink("mark://team/")
	ready := cmd()
	m = terminalStep(t, next.(model), tea.KeyPressMsg{Code: '/'}, false)
	m = terminalStep(t, m, tea.PasteMsg{Content: "café"}, false)
	m = terminalStep(t, m, ready, false)
	if m.focus != focusAddressBar || m.loading || m.addressBar.Value() != "/café" || len(m.links) != 2 {
		t.Fatalf("editing interrupted: %v %q %v", m.focus, m.addressBar.Value(), m.links)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, true)
	if m.currentURL != "/café" || g.requests[len(g.requests)-1].Target != "café" {
		t.Fatalf("search requests %v", g.requests)
	}
}

type directoryGateway struct{ terminalGateway }

func (g *directoryGateway) Page(_ context.Context, req knowledge.Request) (fetch.Result, error) {
	g.requests = append(g.requests, req)
	page := fetchtest.ListPage("/a b/", "", "docs:guide.md", "mailto:foo.md", "next:dir/")
	if req.Action == "fetch" {
		delete(page.Response.Metadata, "complete")
	}
	return page, nil
}

func TestKnowledgeDirectoryNamesStayInWorld(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const dir = "mark://team/a%20b/"
	for _, raw := range []string{dir, strings.TrimSuffix(dir, "/")} {
		g := &directoryGateway{}
		m := openWorld(t, g, raw)
		m.externalSchemes = []string{"mailto"}
		for _, key := range []rune{0, 'l'} {
			if key != 0 {
				m = terminalStep(t, m, tea.KeyPressMsg{Code: key}, true)
				if g.requests[1].Target != dir {
					t.Fatalf("listed wrong directory: %+v", g.requests[1])
				}
			}
			if m.err != nil || len(m.links) != 3 {
				t.Fatalf("links %v, err %v", m.links, m.err)
			}
			for i, name := range []string{"docs:guide.md", "mailto:foo.md", "next:dir/"} {
				if m.links[i] != dir+name || isExternalURL(m.links[i]) {
					t.Errorf("entry %q resolved to %q", name, m.links[i])
				}
			}
		}
		store := graphstore.New()
		_, err := store.CrawlAndPersist(t.Context(), raw, knowledge.GraphFetch(g, "first"), graphstore.CrawlOptions{MaxDepth: 0})
		if err != nil || len(store.Backlinks(dir+"mailto:foo.md")) != 1 {
			t.Fatalf("invalid graph destinations for %s: %v", raw, err)
		}
	}
}

func TestKnowledgeEditingSupersedesSubmittedSearch(t *testing.T) {
	for _, edit := range []tea.Msg{tea.KeyPressMsg{Code: '/'}, tea.KeyPressMsg{Code: 'f'}, tea.MouseClickMsg{Y: 0, Button: tea.MouseLeft}} {
		m := initialModel("", browserSource{system: &terminalGateway{}}, "dark", nil)
		m = terminalStep(t, m, m.initFetch(), false)
		m = terminalStep(t, m, tea.KeyPressMsg{Code: '/'}, false)
		m = terminalStep(t, m, tea.PasteMsg{Content: "old"}, false)
		next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m = next.(model)
		if m.focus != focusViewport || !m.loading {
			t.Fatal("submitted search retained editing focus")
		}
		result := cmd()
		m = terminalStep(t, m, edit, false)
		m.addressBar.SetValue("/new")
		m = terminalStep(t, m, result, false)
		if m.focus != focusAddressBar || m.addressBar.Value() != "/new" || m.currentURL != "worlds" || m.loading {
			t.Fatalf("stale search interrupted %v", edit)
		}
	}
}

func TestKnowledgeClickOnlyFollowsVisibleLinks(t *testing.T) {
	m := initialModel("", browserSource{system: &terminalGateway{}}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
	m = terminalStep(t, m, m.initFetch(), false)
	if len(m.linkSegs) == 0 {
		t.Fatal("no world links")
	}
	hit := m.linkSegs[0]
	click := tea.MouseClickMsg{X: hit.StartCol, Y: hit.Line + 2, Button: tea.MouseLeft}
	if m.linkAt(click.X, click.Y) != 0 {
		t.Fatal("world link not clickable")
	}
	help := pressed(t, m, tea.KeyPressMsg{Code: '?'})
	if next, _ := help.handleMouseClick(click); next.(model).loading {
		t.Fatal("followed link behind help")
	}
	m.viewport.SetHeight(hit.Line)
	if next, _ := m.handleMouseClick(click); next.(model).loading {
		t.Fatal("followed link through status bar")
	}
}

func openWorld(t *testing.T, system knowledge.Browser, raw string) model {
	t.Helper()
	m := initialModel(raw, browserSource{system: system}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 110, Height: 26}, false)
	m = terminalStep(t, m, m.initFetch(), false)
	if m.err != nil {
		t.Fatal(m.err)
	}
	return m
}

func TestKnowledgeBookmarksAndGraphsBelongToOneLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{login: "one"}
	m := openWorld(t, g, "mark://team/")
	m = pressed(t, m, tea.KeyPressMsg{Code: 'b'})
	if !m.bookmarkStore.Has("mark://team/") {
		t.Fatalf("bookmark: %s", m.bookmarkMsg)
	}
	m.flushGraphStore()
	m = openWorld(t, g, "mark://team/a.md")
	m = pressed(t, m, tea.KeyPressMsg{Code: 'B'})
	if len(m.links) != 1 || m.links[0] != "mark://team/" || !strings.Contains(m.rawBody, "Authored hub") {
		t.Fatalf("restart lost bookmark: %q %v", m.rawBody, m.links)
	}
	m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'r'}, true)
	if m.graphSubView != subViewBacklinks || !strings.Contains(m.viewport.View(), "incoming") || !strings.Contains(m.viewport.View(), "Authored hub") {
		t.Fatalf("missing backlink: %s", m.viewport.View())
	}
	m = pressed(t, m, tea.KeyPressMsg{Code: 't'})
	if !strings.Contains(m.viewport.View(), "Topology") || !strings.Contains(m.viewport.View(), "Guide") {
		t.Fatal(m.viewport.View())
	}
	m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m = pressed(t, m, tea.KeyPressMsg{Code: 'B'})
	m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, true)
	if m.currentURL != "mark://team/" || !m.bookmarkStore.Has(m.currentURL) {
		t.Fatalf("reopen: %s %v", m.currentURL, m.err)
	}
	m.flushGraphStore()

	direct := initialModel("", browserSource{}, "dark", nil)
	if direct.graphStore.NodeCount() != 0 || len(direct.bookmarkStore.List()) != 0 {
		t.Fatal("Knowledge data reached direct stores")
	}
	g.login = "two"
	m = pressed(t, m, tea.KeyPressMsg{Code: 'B'})
	if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.bookmarkStore != nil || m.graphStore != nil || m.graphNodes != nil || m.graphData != nil {
		t.Fatalf("login change retained local state: %v", m.err)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
	if m.graphStore.NodeCount() != 0 || len(m.bookmarkStore.List()) != 0 {
		t.Fatal("new login saw another login's bookmarks or graph")
	}
}

func TestKnowledgeGraphPreviewAndLoginHandoff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{login: "before"}
	m := openWorld(t, g, "mark://team")
	next, crawl := m.Update(tea.KeyPressMsg{Code: 'd'})
	m = next.(model)
	if !m.crawling || len(m.graphNodes) != 2 || m.graphNodes[1].url != "mark://team/a.md" || len(g.requests) != 1 {
		t.Fatalf("preview before crawl: %v", m.graphNodes)
	}
	done := crawl()
	for _, r := range g.requests {
		if r.LoginID != "before" || (r.Action != "fetch" && (r.Action != "list" || r.Limit != 1)) {
			t.Fatalf("unbound graph read: %+v", r)
		}
	}
	if len(g.requests) < 3 || g.requests[2].Target != "mark://team/a.md" {
		t.Fatalf("graph missed world document: %v", g.requests)
	}
	g.login = "after"
	m = terminalStep(t, m, done, false)
	if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.viewMode != viewDocument || m.crawling || len(m.graphNodes) != 0 || m.graphStore != nil || strings.Contains(m.viewport.View(), "Guide") {
		t.Fatalf("stale graph: %v %s", m.err, m.viewport.View())
	}
}

type truncatedGateway struct{ terminalGateway }

func (g *truncatedGateway) Page(ctx context.Context, r knowledge.Request) (fetch.Result, error) {
	if r.Action != "fetch" {
		return g.terminalGateway.Page(ctx, r)
	}
	g.requests = append(g.requests, r)
	page := fetchtest.ListPage("/", "ignored", "a.md")
	delete(page.Response.Metadata, "next-cursor")
	delete(page.Response.Metadata, "complete")
	return page, nil
}

func TestKnowledgeTruncatedIndexFindsCursor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &truncatedGateway{}
	m := openWorld(t, g, "mark://team/docs")
	if len(g.requests) != 2 || g.requests[1].Target != "mark://team/docs/" || g.requests[1].Action != "list" || g.requests[1].LoginID != "first" || m.metadata["next-cursor"] != "second" {
		t.Fatalf("truncated index: %v %v", g.requests, m.metadata)
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'n'}, true)
	if len(m.links) != 1 || m.links[0] != "mark://team/docs/b.md" || g.requests[2].Target != g.requests[1].Target || m.graphStore.NodeCount() != 0 {
		t.Fatalf("incomplete index: %v graph size %d", m.links, m.graphStore.NodeCount())
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'l'}, true)
	if g.requests[3].Target != "mark://team/docs/" || m.links[0] != "mark://team/docs/a.md" {
		t.Fatalf("reopening a paged directory listed its parent: %v", g.requests)
	}
}

func TestKnowledgeFallbackListCannotReplaceIndex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const root = "mark://team/"
	for _, mode := range []string{"complete", "contradictory", "missing"} {
		t.Run(mode, func(t *testing.T) {
			g := &pageGateway{pages: map[string]fetch.Result{}}
			g.login = mode
			m := openWorld(t, g, root)
			g.pages["fetch "+root] = fetchtest.ListPage("/", "more", "new.md")
			list := fetchtest.ListPage("/", "", "new.md")
			switch mode {
			case "contradictory":
				list.Response.Body += render.ListTruncatedNote
			case "missing":
				list.Response.Status = protocol.StatusNotFound
			}
			g.pages["list "+root] = list
			next, cmd := m.followLink(root)
			m = terminalStep(t, next.(model), cmd(), false)
			if mode == "complete" {
				if m.err != nil || len(m.links) != 1 || m.links[0] != root+"new.md" {
					t.Fatalf("missing fallback listing: %v, %v", m.links, m.err)
				}
			} else if m.err == nil || !m.covering() || len(m.history) != 1 {
				t.Fatalf("failed fallback entered history: %v", m.err)
			} else if view := m.viewport.View(); !strings.Contains(view, "Incomplete directory preview") || !strings.Contains(view, "new.md") || len(m.links) != 0 {
				t.Fatalf("missing read-only preview: %q, %v", view, m.links)
			}
			if len(m.graphStore.Backlinks(root+"a.md")) != 1 || len(m.graphStore.Backlinks(root+"new.md")) != 0 {
				t.Fatal("fallback LIST replaced the authored index")
			}
		})
	}
}

func TestKnowledgeSectionsAndSearchKeepWholeDocumentGraph(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{}
	m := openWorld(t, g, "mark://team/a.md")
	for _, target := range []string{"mark://team/a.md#setup", "/notes", "worlds", "list mark://team/"} {
		next, cmd := m.followLink(target)
		m = terminalStep(t, next.(model), cmd(), false)
		if m.err != nil || m.graphStore.NodeCount() != 1 || len(m.graphStore.Backlinks("mark://other/guide.md")) != 1 {
			t.Fatalf("page %s changed document edges: %v %v", target, m.graphStore.AllNodes(), m.err)
		}
	}
}

func TestUnverifiedKnowledgeDirectoryRetainsPriorEdges(t *testing.T) {
	const root = "mark://team/"
	paged := fetchtest.ListPage("/", "more", "new.md")
	paged.Response.Body = strings.TrimSuffix(paged.Response.Body, render.ListTruncatedNote)
	untagged := fetchtest.ListPage("/", "", "new.md")
	untagged.Response.Body = "# No revision\n\n[New](new.md)"
	for name, reader := range map[string]knowledge.Browser{
		"truncation note": &truncatedGateway{},
		"cursor":          &pageGateway{pages: map[string]fetch.Result{"fetch " + root: paged}},
		"unverified":      &pageGateway{pages: map[string]fetch.Result{"fetch " + root: untagged}},
	} {
		t.Run(name, func(t *testing.T) {
			store := graphstore.New()
			store.ObserveDocument(root, graph.FetchResult{Status: "ok", Body: "[Earlier](z.md)", Metadata: map[string]string{"version": "7"}})
			crawled, err := store.CrawlAndPersist(t.Context(), root, knowledge.GraphFetch(reader, "first"), graphstore.CrawlOptions{MaxDepth: 0})
			if !errors.Is(err, graph.ErrIncomplete) || crawled == nil || crawled.Outcome.Complete {
				t.Fatalf("invalid directory crawl appeared complete: %v", err)
			}
			if len(store.Backlinks(root+"z.md")) != 1 || len(store.Backlinks(root+"new.md")) != 0 {
				t.Fatal("unverified source replaced known adjacency")
			}
		})
	}
}

func TestKnowledgeGraphErrorEscRestoresDocument(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/graph.md"
	m := openWorld(t, &terminalGateway{}, raw)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'd'}, true)
	if m.err == nil || m.viewMode != viewDocument || m.currentURL != "" || len(m.links) != 0 {
		t.Fatalf("graph failure left document active: %v %s", m.err, m.currentURL)
	}
	m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.err != nil || m.currentURL != raw || len(m.links) != 1 {
		t.Fatalf("Esc did not restore document: %v %s", m.err, m.currentURL)
	}
}

func TestKnowledgeInteractionAfterLoginChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		view rune
		msg  tea.Msg
	}{
		{'B', tea.KeyPressMsg{Code: tea.KeyTab}},
		{'B', tea.MouseWheelMsg{Button: tea.MouseWheelDown}},
		{'d', tea.MouseClickMsg{Y: 0, Button: tea.MouseLeft}},
		{'r', tea.KeyPressMsg{Code: 't'}},
	} {
		g := &terminalGateway{login: fmt.Sprintf("before-%c-%T", tc.view, tc.msg)}
		m := openWorld(t, g, "mark://team/")
		m = pressed(t, m, tea.KeyPressMsg{Code: 'b'})
		m = pressed(t, m, tea.KeyPressMsg{Code: tc.view})
		g.login = "after"
		m = terminalStep(t, m, tc.msg, false)
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.focus != focusViewport || m.viewMode != viewDocument || len(m.links) != 0 || strings.Contains(m.View().Content, "mark://team/") {
			t.Fatalf("%c %T: retained login state or focus: %v %v", tc.view, tc.msg, m.err, m.focus)
		}
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
		if m.err != nil || m.currentURL != "worlds" || m.loginID != "after" {
			t.Fatalf("%c %T: w did not reload worlds: %v", tc.view, tc.msg, m.err)
		}
	}
}

func TestKnowledgeSessionErrorLeavesGraph(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, key := range []rune{'d', 'r'} {
		g := &terminalGateway{}
		m := openWorld(t, g, "mark://team/")
		next, cmd := m.Update(tea.KeyPressMsg{Code: key})
		result := cmd()
		g.loginErr = errBoom
		m = terminalStep(t, next.(model), result, false)
		if !errors.Is(m.err, errBoom) || m.viewMode != viewDocument || m.crawling || m.crawlCancel != nil {
			t.Fatalf("%c remained in graph mode: %v", key, m.err)
		}
		g.loginErr = nil
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
		if m.err != nil || m.currentURL != "worlds" {
			t.Fatalf("%c could not resume: %v", key, m.err)
		}
	}
}

type pageGateway struct {
	terminalGateway
	pages map[string]fetch.Result
}

func (g *pageGateway) Page(ctx context.Context, r knowledge.Request) (fetch.Result, error) {
	if result, ok := g.pages[r.Action+" "+r.Target]; ok {
		g.requests = append(g.requests, r)
		return result, nil
	}
	return g.terminalGateway.Page(ctx, r)
}

func TestKnowledgeFailureKeepsHistoryAndObservesAbsence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const home, guide = "mark://team/", "mark://team/a.md"
	for _, status := range []string{protocol.StatusNotFound, protocol.StatusArchived, protocol.StatusServerError} {
		g := &pageGateway{pages: map[string]fetch.Result{}}
		m := openWorld(t, g, home)
		m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, true)
		m = pressed(t, m, tea.KeyPressMsg{Code: '['})
		target := guide
		if status == protocol.StatusArchived {
			target += "#setup"
		}
		g.pages["fetch "+target] = fetch.Result{Response: protocol.Response{Status: status, Body: "gateway detail\x1b[2J"}}
		next, cmd := m.followLink(target)
		m = terminalStep(t, next.(model), cmd(), false)
		if !m.covering() || m.err == nil || !strings.Contains(m.viewport.View(), "gateway detail") || !strings.Contains(m.err.Error(), status) || strings.Contains(m.viewport.View(), "\x1b[2J") {
			t.Fatalf("%s did not cover home: %v %q", status, m.err, m.viewport.View())
		}
		if len(m.history) != 2 || m.histIdx != 0 || !m.canGoForward() {
			t.Fatalf("failed %s changed history: %v", status, m.history)
		}
		backs := m.graphStore.Backlinks("mark://other/guide.md")
		if (len(backs) != 0) != (status == protocol.StatusServerError) {
			t.Fatalf("backlinks after %s: %v", status, backs)
		}
		m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if m.currentURL != home || m.err != nil {
			t.Fatalf("Esc from %s: %s %v", status, m.currentURL, m.err)
		}
		m = pressed(t, m, tea.KeyPressMsg{Code: ']'})
		if m.currentURL != guide || len(g.requests) != 3 {
			t.Fatalf("forward from %s: %s %v", status, m.currentURL, g.requests)
		}
	}
}

func TestKnowledgeWarningsStayOutsideDocument(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/warn.md"
	const body = "# Guide\n\n[Next](next.md)\n"
	g := &pageGateway{pages: map[string]fetch.Result{
		"fetch " + raw: fetchtest.Head(body, 2, map[string]string{
			"content-warning": "steering [Next](wrong.md)",
			"classifier":      "injection: unsafe instructions (test)",
		}),
	}}
	m := openWorld(t, g, raw)
	check := func() {
		t.Helper()
		view := m.viewport.View()
		if !strings.Contains(view, "content-warning: steering") || !strings.Contains(view, "classifier: injection") {
			t.Fatalf("missing warnings: %q", view)
		}
		if m.rawBody != body || len(m.links) != 1 || m.links[0] != "mark://team/next.md" || m.graphStore.EdgeCount() != 1 || m.graphStore.GetNode(raw).Title != "Guide" {
			t.Fatalf("warning changed body, links or graph: %q %v", m.rawBody, m.links)
		}
		if m.linkIdx < 0 {
			m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		}
		if m.linkIdx != 0 || len(m.linkSegs) == 0 || m.linkSegs[0].Line < 2 {
			t.Fatalf("warning broke link navigation: %v", m.linkSegs)
		}
	}
	check()
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 67, Height: 22}, false)
	check()
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
	m = pressed(t, m, tea.KeyPressMsg{Code: '['})
	check()
}

func TestKnowledgeDocumentWithPublisherCursorIsIndexed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/cursor.md"
	g := &pageGateway{pages: map[string]fetch.Result{
		"fetch " + raw: fetchtest.Head("# A\n\n[Next](next.md)", 2, map[string]string{"next-cursor": "arbitrary", "entries": "8"}),
	}}
	m := openWorld(t, g, raw)
	if m.directoryPage() || len(m.graphStore.Backlinks("mark://team/next.md")) != 1 {
		t.Fatalf("missing document: %v", m.graphStore.AllNodes())
	}
}

func TestKnowledgeNormalizesWorldAndLinkedAddresses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/"
	g := &pageGateway{pages: map[string]fetch.Result{
		"fetch " + raw: fetchtest.Head("# Guide\n\n[Child](MARK://TEAM/Guide.md)", 2, map[string]string{"content-warning": "test"}),
	}}
	m := openWorld(t, g, "MARK://TEAM/")
	if m.currentURL != raw || m.addressBar.Value() != raw || !strings.Contains(m.viewport.View(), "content-warning") {
		t.Fatalf("address %q bar %q", m.currentURL, m.addressBar.Value())
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'd'}, true)
	if len(m.graphNodes) < 2 || m.graphNodes[1].url != raw+"Guide.md" || m.graphNodes[1].status != protocol.StatusOK {
		t.Fatalf("wrong child: %v", m.graphNodes)
	}
}

func TestGraphRefreshFollowsSelectedURL(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/"
	m := openWorld(t, &terminalGateway{}, raw)
	next, crawl := m.Update(tea.KeyPressMsg{Code: 'd'})
	m = pressed(t, next.(model), tea.KeyPressMsg{Code: 'j'})
	if m.graphIdx != 1 || m.graphNodes[m.graphIdx].url != raw+"a.md" {
		t.Fatalf("unexpected preview: %v", m.graphNodes)
	}
	m = terminalStep(t, m, crawl(), false)
	if m.graphNodes[m.graphIdx].url != raw+"a.md" {
		t.Fatalf("selection jumped to %v", m.graphNodes[m.graphIdx])
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, true)
	if m.currentURL != raw+"a.md" {
		t.Fatalf("opened %q", m.currentURL)
	}
}

func TestGraphSelectionStaysVisibleDuringCrawlAndResize(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const root = "mark://team/"
	g := &pageGateway{pages: map[string]fetch.Result{}}
	var body strings.Builder
	body.WriteString("# Many links\n\n")
	for i := range 22 {
		name := fmt.Sprintf("doc%02d.md", i)
		fmt.Fprintf(&body, "- [%s](%s)\n", name, name)
		g.pages["fetch "+root+name] = fetchtest.Head("# "+name, 1, nil)
	}
	g.pages["fetch "+root] = fetchtest.Head(body.String(), 1, nil)
	m := openWorld(t, g, root)
	next, crawl := m.Update(tea.KeyPressMsg{Code: 'd'})
	m = next.(model)
	visible := func() {
		t.Helper()
		for line := range strings.Lines(m.viewport.View()) {
			if strings.HasPrefix(line, "> ") && strings.Contains(line, m.graphNodes[m.graphIdx].title) {
				return
			}
		}
		t.Fatalf("selection %s off screen at offset %d:\n%s", m.selectedGraphURL(), m.viewport.YOffset(), m.viewport.View())
	}
	for range 19 {
		m = pressed(t, m, tea.KeyPressMsg{Code: 'j'})
	}
	visible()
	target := m.selectedGraphURL()
	m = terminalStep(t, m, crawl(), false)
	if m.selectedGraphURL() != target {
		t.Fatalf("selection changed from %q to %q", target, m.selectedGraphURL())
	}
	visible()
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 80, Height: 10}, false)
	visible()
	for range 3 {
		m = pressed(t, m, tea.KeyPressMsg{Code: 'j'})
		visible()
	}
	for range 22 {
		m = pressed(t, m, tea.KeyPressMsg{Code: 'k'})
		visible()
	}
	if m.selectedGraphURL() != root || m.viewport.YOffset() != 0 {
		t.Fatal("returning to the root hid the graph summary")
	}
}

func TestKnowledgeGraphExternalLinksFollowPolicy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	const raw, external = "mark://team/", "https://docs.example/guide"
	g := &pageGateway{pages: map[string]fetch.Result{
		"fetch " + raw: fetchtest.Head("# Start\n\n[Guide]("+external+")", 1, nil),
	}}
	m := openWorld(t, g, raw)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'd'}, true)
	m = pressed(t, m, tea.KeyPressMsg{Code: 'j'})
	requests := len(g.requests)
	disabled := pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if disabled.loading || disabled.bookmarkMsg != "External links disabled" || disabled.addressBar.Value() != raw {
		t.Fatalf("external link bypassed policy: %s %q", disabled.addressBar.Value(), disabled.bookmarkMsg)
	}
	m.externalSchemes = []string{"https"}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, true)
	if m.loading || !strings.Contains(m.bookmarkMsg, "No URL handler") || m.currentURL != raw || len(g.requests) != requests {
		t.Fatalf("external target fetched as a world: %q %v", m.bookmarkMsg, g.requests)
	}
}

func TestKnowledgeSlashlessDocumentBase(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const parent = "mark://team/area/"
	for _, tc := range []struct {
		name, base string
		directory  bool
	}{
		{"docs", parent + "docs/", true},
		{"v2.1", parent + "v2.1/", true},
		{"folder.md", parent + "folder.md/", true},
		{"README", parent, false},
		{"overview.md", parent, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := parent + tc.name
			doc := fetchtest.Head("# Hub\n\n[Guide](guide.md#usage)\n", 4, map[string]string{"rel-uses": "related.md"})
			probe := fetch.Result{Response: protocol.Response{Status: protocol.StatusNotFound}}
			if tc.directory {
				probe = fetchtest.ListPage("/area/"+tc.name+"/", "next", "guide.md")
			}
			g := &pageGateway{pages: map[string]fetch.Result{
				"fetch " + raw: doc, "list " + raw + "/": probe,
				"list " + parent: fetchtest.ListPage("/area/", "", "guide.md"),
			}}
			m := openWorld(t, g, raw)
			check := func() {
				t.Helper()
				if len(m.links) != 1 || m.links[0] != tc.base+"guide.md#usage" || m.currentURL != raw {
					t.Fatalf("relative links at %s: %v", m.currentURL, m.links)
				}
			}
			check()
			if len(g.requests) != 2 || g.requests[1].LoginID != "first" || g.requests[1].Limit != 1 || g.requests[1].Cursor != "" {
				t.Fatalf("invalid directory probe: %+v", g.requests)
			}
			m = terminalStep(t, m, tea.KeyPressMsg{Code: 'l'}, true)
			if req := g.requests[len(g.requests)-1]; req.Target != tc.base || req.Action != "list" || req.Limit != 0 {
				t.Fatalf("listed wrong directory: %+v", req)
			}
			m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
			m = pressed(t, m, tea.KeyPressMsg{Code: '['})
			check()
			crawled := graphstore.New()
			if _, err := crawled.CrawlAndPersist(t.Context(), raw, knowledge.GraphFetch(g, "first"), graphstore.CrawlOptions{MaxDepth: 0}); err != nil {
				t.Fatal(err)
			}
			for _, store := range []*graphstore.Store{m.graphStore, crawled} {
				for _, target := range []string{"guide.md", "related.md"} {
					if backs := store.Backlinks(tc.base + target); len(backs) != 1 || backs[0] != raw {
						t.Errorf("wrong graph base %s%s: %v", tc.base, target, backs)
					}
				}
			}
		})
	}
}

func TestKnowledgeGeneratedDirectoryReplacesArchivedIndex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const root = "mark://team/"
	for _, mode := range []string{"navigate", "crawl", "missing-revision"} {
		t.Run(mode, func(t *testing.T) {
			g := &pageGateway{pages: map[string]fetch.Result{}}
			g.login = mode
			m := openWorld(t, g, root)
			if len(m.graphStore.Backlinks(root+"a.md")) != 1 {
				t.Fatal("missing authored edge")
			}
			replacement := fetchtest.ListPage("/", "", "new.md")
			delete(replacement.Response.Metadata, "complete")
			if mode == "missing-revision" {
				replacement = fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: "# Untagged\n\n[New](new.md)"}}
			}
			g.pages["fetch "+root] = replacement
			if mode == "navigate" {
				next, cmd := m.followLink(root)
				m = terminalStep(t, next.(model), cmd(), false)
				if m.err != nil {
					t.Fatal(m.err)
				}
				m.flushGraphStore()
			} else if _, err := m.graphStore.CrawlAndPersist(t.Context(), root, knowledge.GraphFetch(g, mode), graphstore.CrawlOptions{MaxDepth: 0}); err != nil {
				t.Fatal(err)
			}
			files, err := knowledge.Files(g.Origin(), mode)
			if err != nil {
				t.Fatal(err)
			}
			reloaded, err := graphstore.Load(files.Graph)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []*graphstore.Store{m.graphStore, reloaded} {
				node := s.GetNode(root)
				if mode == "missing-revision" {
					if node == nil || node.Observation.Problem != "revision-conflict" || len(s.Backlinks(root+"a.md")) != 1 {
						t.Fatalf("unconfirmed change erased versioned index: %+v", node)
					}
					continue
				}
				if node == nil || node.Title != "Index of /" || node.Observation.Revision != 0 || node.Observation.Problem != "" || len(s.Backlinks(root+"a.md")) != 0 || len(s.Backlinks(root+"new.md")) != 1 {
					t.Fatalf("stale generated index: %+v", node)
				}
			}
		})
	}
}

func TestKnowledgeWarningBeforeViewportReady(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const empty, guide = "mark://team/empty.md", "mark://team/guide.md"
	g := &pageGateway{pages: map[string]fetch.Result{
		"fetch " + empty: fetchtest.Head("", 2, map[string]string{"content-warning": "empty document"}),
		"fetch " + guide: fetchtest.Head("# Handbook\n\n[Next](next.md)", 3, map[string]string{"content-warning": "new document"}),
	}}
	m := initialModel(empty, browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	next, ready := m.Update(tea.WindowSizeMsg{Width: 100, Height: 22})
	if ready == nil {
		t.Fatal("warning-only page missing deferred render")
	}
	m = terminalStep(t, next.(model), ready(), false)
	if !strings.Contains(m.viewport.View(), "empty document") {
		t.Fatal("empty page lost warning")
	}
	next, read := m.followLink(guide)
	m = terminalStep(t, next.(model), read(), false)
	m = terminalStep(t, m, ready(), false)
	if view := m.viewport.View(); !strings.Contains(view, "new document") || !strings.Contains(view, "Handbook") || len(m.linkSegs) == 0 {
		t.Fatal("delayed ready message replaced a newer document")
	}
}

func TestKnowledgeKeyboardClearsPreviousLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/private.md"
	for _, key := range []rune{'j', 'G', 'f', '/'} {
		g := &pageGateway{pages: map[string]fetch.Result{"fetch " + raw: fetchtest.Head(strings.Repeat("A private line.\n\n", 60)+"Private footer", 1, nil)}}
		m := openWorld(t, g, raw)
		g.login = "new login"
		m = terminalStep(t, m, tea.KeyPressMsg{Code: key}, false)
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.rawBody != "" || len(m.history) > 0 || strings.Contains(m.viewport.View(), "Private footer") || m.graphStore != nil {
			t.Errorf("%c kept previous login visible", key)
		}
	}
}

func TestKnowledgeDefersLookupWithoutRelativeLinks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/area/topic.md"
	const parent = "mark://team/area/"
	for _, status := range []string{protocol.StatusOK, protocol.StatusNotFound, protocol.StatusServerError} {
		t.Run(status, func(t *testing.T) {
			list := fetch.Result{Response: protocol.Response{Status: status, Body: "unavailable"}}
			if status == protocol.StatusOK {
				list = fetchtest.ListPage("/area/topic.md/", "", "index.md")
			}
			g := &pageGateway{pages: map[string]fetch.Result{
				"fetch " + raw:      fetchtest.Head("# Hub\n\n[Absolute](/doc.md)", 2, nil),
				"list " + raw + "/": list, "list " + parent: fetchtest.ListPage("/area/", "", "topic.md"),
			}}
			m := openWorld(t, g, raw)
			if len(g.requests) != 1 || m.links[0] != "mark://team/doc.md" {
				t.Fatalf("unexpected directory lookup: %v", g.requests)
			}
			m = terminalStep(t, m, tea.KeyPressMsg{Code: 'l'}, true)
			switch status {
			case protocol.StatusOK:
				if len(g.requests) != 2 || m.currentURL != listPrefix+raw+"/" || m.links[0] != raw+"/index.md" {
					t.Fatalf("directory alias: %s %v", m.currentURL, g.requests)
				}
			case protocol.StatusNotFound:
				if len(g.requests) != 3 || m.currentURL != listPrefix+parent || m.addressBar.Value() != m.currentURL || m.links[0] != raw {
					t.Fatalf("document parent: %s %v", m.currentURL, g.requests)
				}
			case protocol.StatusServerError:
				if len(g.requests) != 2 || m.err == nil || !m.covering() {
					t.Fatalf("lookup failure bypassed: %v %v", m.err, g.requests)
				}
			}
		})
	}
}

func TestKnowledgeSlashlessRelationsChooseDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const raw = "mark://team/hub"
	g := &pageGateway{pages: map[string]fetch.Result{
		"fetch " + raw + "#usage": fetchtest.Head("# Usage\n\n[Next](next.md)", 3, nil),
		"fetch " + raw:            fetchtest.Head("# Hub", 3, map[string]string{"rel-uses": "notes.md"}),
		"list " + raw + "/":       fetchtest.ListPage("/hub/", "", "notes.md"),
	}}
	m := openWorld(t, g, raw+"#usage")
	if len(m.links) != 1 || m.links[0] != raw+"/next.md" || m.graphStore.NodeCount() != 0 {
		t.Fatalf("qualified section used wrong base: %v", m.links)
	}
	m = openWorld(t, g, raw)
	if len(m.graphStore.Backlinks(raw+"/notes.md")) != 1 {
		t.Fatal("relative metadata failed to establish the directory base")
	}
}

func TestGraphRefreshRelocatesSelection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const root, child = "mark://team/", "mark://team/a.md"
	m := openWorld(t, &terminalGateway{}, root)
	next, _ := m.Update(tea.KeyPressMsg{Code: 'd'})
	m = pressed(t, next.(model), tea.KeyPressMsg{Code: 'j'})
	refresh := func(children ...string) {
		t.Helper()
		g := graph.New()
		g.AddNode(&graph.Node{URL: root})
		for _, url := range children {
			g.AddNode(&graph.Node{URL: url, Depth: 1})
			g.AddEdge(root, url)
		}
		m = terminalStep(t, m, crawlResult{graph: g, seq: m.crawlSeq, url: root}, false)
	}
	refresh(root+"b.md", child)
	if m.graphIdx != 2 || m.selectedGraphURL() != child {
		t.Fatalf("wrong selection after reorder: %d %s", m.graphIdx, m.selectedGraphURL())
	}
	refresh(root + "b.md")
	if m.graphIdx != 0 || m.selectedGraphURL() != root {
		t.Fatalf("selection points to missing node: %d %s", m.graphIdx, m.selectedGraphURL())
	}
}

func TestDirectoryLinksAndListingShareDecodedScope(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	for _, raw := range []string{"mark://team/fixture/%2E/adr//", "mark://team/fixture/adr%2F", "mark://team/fixture%2Fadr/"} {
		m.showDocument(&historyEntry{url: raw, kind: knowledge.Directory, rawBody: "[Guide](guide.md)"})
		request, err := m.directoryRequest()
		if err != nil || len(m.links) != 1 || m.links[0] != "mark://team/fixture/adr/guide.md" || request.address != listPrefix+"mark://team/fixture/adr/" {
			t.Errorf("directory %s: %v, %+v, %v", raw, m.links, request, err)
		}
	}
}

func TestInvalidDirectoryNeverEntersHistory(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	const raw = "mark://team/%2e%2e/private"
	before := len(m.history)
	m = terminalStep(t, m, fetchResult{url: raw, seq: m.fetchSeq, kind: knowledge.Directory, result: fetchtest.Head("[Open](doc.md)", 2, nil)}, false)
	if m.err == nil || len(m.history) != before || len(m.links) != 0 {
		t.Fatalf("invalid base entered history: %v %v", m.err, m.links)
	}
	g := &terminalGateway{}
	page := (terminalReader{system: g}).load(t.Context(), pageRequest{address: raw, cursor: "next"})
	if page.err == nil || len(g.requests) != 0 {
		t.Fatalf("invalid cursor base requested: %v %v", page.err, g.requests)
	}
}

type probeGateway struct {
	terminalGateway
	doc, list fetch.Result
	err       error
}

func (g *probeGateway) Page(_ context.Context, req knowledge.Request) (fetch.Result, error) {
	if req.Action == "list" {
		return g.list, g.err
	}
	return g.doc, nil
}

func (g *probeGateway) model(mode string) model {
	if mode == "knowledge" {
		return initialModel("", browserSource{system: g}, "dark", nil)
	}
	m := initialModel("", browserSource{}, "dark", nil)
	m.fetcher = &fetchtest.Client{
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) { return g.doc, nil },
		ListFn:  func(context.Context, fetch.ListRequest) (fetch.Result, error) { return g.list, g.err },
	}
	return m
}

func TestDocumentSurvivesFailedDirectoryCheck(t *testing.T) {
	const raw = "mark://team/docs"
	const body = "# Readable\n\n[Guide](guide.md)\n\n[Guide](/guide.md)\n\n[Site](https://example.org)\n"
	for _, mode := range []string{"direct", "knowledge"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			g := &probeGateway{
				doc:  fetchtest.Head(body, 3, map[string]string{"content-warning": "review first", "rel-uses": "other.md"}),
				list: fetch.Result{Response: protocol.Response{Status: protocol.StatusServerError, Body: "LIST unavailable\x1b[2J"}},
			}
			if mode == "direct" {
				g.err = errors.New("LIST unavailable\x1b[2J")
			}
			m := g.model(mode)
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: 110, Height: 26}, false)
			m.graphStore = graphstore.New()
			m.graphStore.ObserveDocument(raw, graph.FetchResult{Status: "ok", Body: "[Old](/previous.md)", Metadata: map[string]string{"version": "2"}})
			read := m.startFetch(raw)
			m = terminalStep(t, m, read(), false)
			check := func() {
				t.Helper()
				view := m.viewport.View()
				if m.err != nil || m.currentURL != raw || m.rawBody != body || !strings.Contains(view, "Readable") ||
					!strings.Contains(view, "review first") || !strings.Contains(view, "Relative links disabled") || !strings.Contains(strings.Join(strings.Fields(view), " "), "LIST unavailable") || strings.Contains(view, "\x1b[2J") {
					t.Fatalf("failed to display fetched text and warnings: %q, %v", view, m.err)
				}
				if len(m.links) != 2 || m.links[0] != "mark://team/guide.md" || m.links[1] != "https://example.org" || len(m.linkSegs) < 2 {
					t.Fatalf("wrong enabled links: %v, %v", m.links, m.linkSegs)
				}
				if strings.Contains(m.rendered, ";guide.md\x1b") || strings.Contains(m.rendered, ";guide.md\x07") {
					t.Fatal("terminal can still open the ambiguous link")
				}
				selected := pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
				if selected.linkIdx != 0 || !strings.Contains(selected.statusBarView(), "mark://team/guide.md") {
					t.Fatalf("absolute link not selectable: %q", selected.statusBarView())
				}
			}
			check()
			if m.graphStore.EdgeCount() != 1 || len(m.graphStore.Backlinks("mark://team/previous.md")) != 1 || m.graphGeneration != 0 {
				t.Fatal("unresolved read changed the graph")
			}
			m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
			m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
			view := m.View().Content
			if !m.loading || !strings.Contains(view, "Relative links disabled") || strings.Contains(view, ";guide.md\x07") || strings.Contains(view, ";guide.md\x1b") {
				t.Fatalf("resize during navigation lost link restrictions: %q", view)
			}
			g.err = nil
			g.list = fetchtest.ListPage("/docs/", "", "guide.md")
			read = m.startFetch(raw)
			m = terminalStep(t, m, read(), false)
			if m.err != nil || len(m.links) != 3 || m.links[0] != raw+"/guide.md" || len(m.graphStore.Backlinks(raw+"/other.md")) != 1 || strings.Contains(m.viewport.View(), "Relative links disabled") {
				t.Fatalf("retry failed: %v, %v", m.err, m.links)
			}
			m = pressed(t, m, tea.KeyPressMsg{Code: '['})
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: 90, Height: 24}, false)
			check()
		})
	}
}

func TestDirectoryCheckDoesNotRevealCancelledDocument(t *testing.T) {
	for _, err := range []error{context.Canceled, knowledge.ErrLoginChanged} {
		g := &probeGateway{doc: fetchtest.Head("# Private\n\n[Next](child.md)", 2, nil), err: err}
		page := (terminalReader{system: g}).load(t.Context(), pageRequest{address: "mark://team/docs"})
		if !errors.Is(page.err, err) || page.result.Response.Body != "" || page.graphURL != "" {
			t.Fatalf("failed directory check exposed document: %+v", page)
		}
	}
}

func TestDirectoryWarningReleasesFailedListing(t *testing.T) {
	var history []historyEntry
	retained := memtest.Retained(func() {
		g := &probeGateway{doc: fetchtest.Head("# Note\n\n[Next](next.md)", 1, nil)}
		r := terminalReader{system: g}
		for range maxHistory {
			g.list.Response = protocol.Response{Status: protocol.StatusServerError, Body: "Unavailable " + strings.Repeat("listing ", 8192)}
			page := r.load(t.Context(), pageRequest{address: "mark://team/docs"})
			if page.err != nil || !strings.Contains(page.listWarning, "Unavailable") || len(page.listWarning) > 512 {
				t.Fatalf("warning: %v, length %d", page.err, len(page.listWarning))
			}
			history = append(history, historyEntry{rawBody: page.result.Response.Body, listWarning: page.listWarning})
		}
	})
	runtime.KeepAlive(history)
	if retained > 1<<20 {
		t.Fatalf("history retained %d bytes for short directory warnings", retained)
	}
}

func truncatedDirectory(names ...string) fetch.Result {
	doc := fetchtest.ListPage("/docs/", "more", names...)
	delete(doc.Response.Metadata, "next-cursor")
	delete(doc.Response.Metadata, "complete")
	return doc
}

func TestDirectoryPreviewSurvivesUnavailableList(t *testing.T) {
	const raw = "mark://team/docs/"
	for _, mode := range []string{"direct", "knowledge"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			g := &probeGateway{
				doc: truncatedDirectory("API (v2).md", "docs:guide.md", "examples/", "two  spaces\x1b[2J.md"),
				err: errors.New("LIST unavailable\x1b[2J"),
			}
			m := g.model(mode)
			cmd := m.startFetch(raw)
			m = terminalStep(t, m, cmd(), false)
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: 110, Height: 26}, true)
			check := func() {
				t.Helper()
				view := m.viewport.View()
				for _, text := range []string{"LIST unavailable", "Incomplete directory preview", "API (v2).md", "docs:guide.md", "examples/", "two  spaces<U+001B>[2J.md"} {
					if !strings.Contains(view, text) {
						t.Fatalf("missing %q in %q", text, view)
					}
				}
				if !errors.Is(m.err, g.err) || strings.Contains(view, "\x1b[2J") || strings.Contains(m.statusBarView(), "docs:guide.md") ||
					len(m.links) > 0 || len(m.history) > 0 || len(m.recent) > 0 || m.currentURL != "" || m.graphGeneration != 0 {
					t.Fatalf("preview leaked into navigation or status: %v, %q", m.err, m.View().Content)
				}
			}
			check()
			m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: 72, Height: 24}, false)
			check()
			m = pressed(t, m, tea.KeyPressMsg{Code: '?'})
			m = pressed(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
			check()
			if mode == "knowledge" {
				g.login = "other"
				m = pressed(t, m, tea.KeyPressMsg{Code: 'j'})
				if !errors.Is(m.err, knowledge.ErrLoginChanged) || strings.Contains(m.View().Content, "docs:guide.md") {
					t.Fatalf("login change preserved private preview: %q", m.View().Content)
				}
				return
			}
			g.err = nil
			g.list = fetchtest.ListPage("/docs/", "more", "available.md")
			cmd = m.startFetch(raw)
			m = terminalStep(t, m, cmd(), false)
			if m.err != nil || len(m.history) != 1 || len(m.links) != 1 || m.links[0] != raw+"available.md" || strings.Contains(m.viewport.View(), "preview") {
				t.Fatalf("recovered list: %v, %v", m.err, m.links)
			}
		})
	}
}

func TestDirectoryPreviewRejectsUnusableResponses(t *testing.T) {
	const raw = "mark://team/docs"
	for _, err := range []error{context.Canceled, knowledge.ErrLoginChanged} {
		g := &probeGateway{doc: truncatedDirectory("private.md"), list: fetchtest.ListPage("/docs/", "", "other.md"), err: err}
		page := (terminalReader{system: g}).load(t.Context(), pageRequest{address: raw})
		if !errors.Is(page.err, err) || strings.Contains(errorView(page.err), "private.md") || page.result.Response.Body != "" || page.graphURL != "" {
			t.Fatalf("cancelled listing retained document: %+v", page)
		}
	}
	for _, doc := range []fetch.Result{truncatedDirectory("../private.md"), truncatedDirectory("z.md", "private.md"), fetchtest.ListPage("/other/", "more", "private.md")} {
		g := &probeGateway{doc: doc, err: errors.New("offline")}
		page := (terminalReader{system: g}).load(t.Context(), pageRequest{address: raw})
		if !errors.Is(page.err, g.err) || strings.Contains(errorView(page.err), "private.md") || page.graphURL != "" {
			t.Fatalf("invalid directory preview: %v", page.err)
		}
	}
}

func TestDirectoryPreviewRetainsOnlyNames(t *testing.T) {
	names := make([]string, protocol.MaxListPageSize)
	for i := range names {
		names[i] = fmt.Sprintf("%04d-%s.md", i, strings.Repeat("頁", 28))
	}
	var previews []error
	retained := memtest.Retained(func() {
		for range 12 {
			g := &probeGateway{doc: truncatedDirectory(names...), err: errors.New("offline")}
			page := (terminalReader{system: g}).load(t.Context(), pageRequest{address: "mark://team/docs"})
			if !errors.Is(page.err, g.err) || !strings.Contains(errorView(page.err), names[len(names)-1]) {
				t.Fatal("missing preview of large directory")
			}
			previews = append(previews, page.err)
		}
	})
	runtime.KeepAlive(previews)
	if retained > 3<<20 {
		t.Fatalf("previews retained %d bytes for 1 MiB of names", retained)
	}
}

func TestKnowledgeLoginFinishesOutstandingGraphWrites(t *testing.T) {
	const home = "mark://team/"
	for _, order := range []string{"committed", "failed", "late failure", "quit before retry", "quit during delivery"} {
		t.Run(order, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			g := &terminalGateway{login: "old"}
			m := initialModel(home, browserSource{system: g}, "dark", nil)
			m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
			next, save := m.Update(m.initFetch())
			m = next.(model)
			files, err := knowledge.Files(g.Origin(), g.login)
			if err != nil {
				t.Fatal(err)
			}
			if save == nil || !m.graphDirty() {
				t.Fatal("missing pending graph change")
			}
			if order != "committed" {
				if err := os.MkdirAll(files.Graph+".lock", 0o700); err != nil {
					t.Fatal(err)
				}
			}
			result := save().(graphSaveResult)
			if (result.err == nil) != (order == "committed") {
				t.Fatalf("first save: %v", result.err)
			}
			if order == "committed" || order == "failed" {
				m = terminalStep(t, m, result, false)
			}
			g.login = "next"
			next, retry := m.Update(tea.KeyPressMsg{Code: 'j'})
			m = next.(model)
			if m.graphStore != nil || m.graphGeneration != 0 || m.graphSavedGeneration != 0 || !errors.Is(m.err, knowledge.ErrLoginChanged) {
				t.Fatal("retained the old graph in the active view")
			}
			if order == "committed" {
				if retry != nil || len(m.pendingGraphSaves) > 0 {
					t.Fatal("retried a committed write")
				}
			} else {
				if retry == nil || len(m.pendingGraphSaves) != 1 {
					t.Fatal("lost pending graph change")
				}
				if err := os.Rename(files.Graph+".lock", files.Graph+".obstacle"); err != nil {
					t.Fatal(err)
				}
			}
			m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
			if order == "late failure" {
				m = terminalStep(t, m, result, false)
			}
			if m.loginID != "next" || m.graphStore == nil || m.graphStore.NodeCount() != 0 || m.graphSavedGeneration != 0 || strings.Contains(m.View().Content, files.Graph) {
				t.Fatal("old graph or error reached new login")
			}
			if order == "failed" || order == "late failure" {
				m = terminalStep(t, m, retry(), false)
				if len(m.pendingGraphSaves) > 0 {
					t.Fatal("completed write still pending")
				}
			}
			if order == "quit during delivery" {
				retry()
			}
			next, _ = m.quit()
			m = next.(model)
			if len(m.pendingGraphSaves) > 0 {
				t.Fatal("shutdown left outstanding writes")
			}
			old, err := graphstore.Load(files.Graph)
			if err != nil {
				t.Fatal(err)
			}
			if len(old.Backlinks(home+"a.md")) != 1 || m.graphStore.NodeCount() != 0 {
				t.Fatal("lost or misdirected graph write")
			}
			if retry != nil {
				if err := os.Rename(files.Graph, files.Graph+".saved"); err != nil {
					t.Fatal(err)
				}
				retry()
				if _, err := os.Stat(files.Graph); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("repeated write: %v", err)
				}
			}
		})
	}
}

func TestFinishedLoginWritesReleaseGraphsBeforeDelivery(t *testing.T) {
	m := model{}
	retained := memtest.Retained(func() {
		for login := range 4 {
			store := graphstore.New()
			for i := range 800 {
				raw := fmt.Sprintf("mark://team%d/docs/%d.md", login, i)
				store.ObserveDocument(raw, graph.FetchResult{Status: protocol.StatusOK, Body: fmt.Sprintf("# Document %d\n\n[Next](%d.md)\n", i, i+1)})
			}
			if store.EdgeCount() != 800 {
				t.Fatal("missing edges")
			}
			m.graphStore, m.graphGeneration = store, 1
			m.clearLogin()
			m.pendingGraphSaves[login].run()
		}
	})
	runtime.KeepAlive(m)
	if retained > 1<<20 {
		t.Fatalf("finished writes held %d bytes of prior graphs", retained)
	}
}
