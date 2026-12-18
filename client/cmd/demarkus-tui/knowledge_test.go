package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/mcpfmt"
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

func (g *terminalGateway) Read(ctx context.Context, r knowledge.Request) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if g.login != "" && r.LoginID != g.login {
		return "", knowledge.ErrLoginChanged
	}
	g.requests = append(g.requests, r)
	switch r.Action {
	case "worlds":
		return "status: ok\ncount: 1\n\n| world | url | address | writable |\n|-------|-----|---------|----------|\n| team | | mark://private:6309 | yes |\n", nil
	case "search":
		return "status: partial\nmatches: 1\nfailed: 1\n\n# Matches\n\n" + render.LookupHeader(render.Columns{}) + "| mark://other/guide%20one.md#setup | 0.70 | Getting started | go |\n\n## World failures\n\n| World | Error |\n|---|---|\n| team | offline |\n", nil
	case "list":
		if r.Cursor == "" {
			return mcpfmt.Full(fetchtest.ListPage("/", "second", "a.md")), nil
		}
		return mcpfmt.Full(fetchtest.ListPage("/", "", "b.md")), nil
	case "fetch":
		return "# Setup\n\n[More](other.md)\n", nil
	default:
		return "", fmt.Errorf("unexpected request %q", r.Action)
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
	g := &terminalGateway{}
	m := initialModel("", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 24}, false)
	m = terminalStep(t, m, m.initFetch(), false)
	if m.currentURL != "worlds" || m.graphStore != nil || m.bookmarkStore != nil || m.client != nil || len(m.links) != 2 || strings.Contains(m.rawBody, "private") {
		t.Fatalf("unexpected worlds page %q %v", m.rawBody, m.links)
	}
	key := func(code rune, run bool) { m = terminalStep(t, m, tea.KeyPressMsg{Code: code}, run) }
	key(tea.KeyTab, false)
	key(tea.KeyEnter, true)
	if len(m.links) != 1 || m.links[0] != "mark://team/a.md" || !strings.Contains(m.statusBarView(), "next page") {
		t.Fatalf("first page %v %v", m.links, m.err)
	}
	key('n', true)
	if g.requests[2].Cursor != "second" || m.links[0] != "mark://team/b.md" {
		t.Fatalf("second page %v", m.links)
	}
	key('[', false)
	if m.links[0] != "mark://team/a.md" {
		t.Fatal("history lost prior page")
	}
	key('/', false)
	m = terminalStep(t, m, tea.PasteMsg{Content: "café"}, false)
	key(tea.KeyEnter, true)
	if g.requests[3].Target != "café" || m.status != "partial" || !strings.Contains(m.rawBody, "offline") || len(m.links) != 1 {
		t.Fatalf("search %v %q %v", g.requests, m.rawBody, m.links)
	}
	key(tea.KeyTab, false)
	key(tea.KeyEnter, true)
	if g.requests[4].Target != "mark://other/guide%20one.md#setup" || m.links[0] != "mark://other/other.md" {
		t.Fatalf("section %v %v", g.requests, m.links)
	}
	key('d', false)
	if m.viewMode != viewDocument || m.crawling {
		t.Fatal("Knowledge started a direct crawl")
	}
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
	if _, err := searchLinks("| https://outside | 1 | bad | |", "1"); err == nil {
		t.Fatal("accepted external search result")
	}
	if _, err := searchLinks("", "2"); err == nil {
		t.Fatal("silently lost results")
	}
	if got, err := searchLinks("", "0"); err != nil || !strings.Contains(got, "No matches") {
		t.Fatalf("empty search %q %v", got, err)
	}
}

type largeGateway struct{}

func (largeGateway) Origin() string { return "https://large.example" }

func (largeGateway) LoginID() (string, error) { return "large", nil }

func (largeGateway) Read(context.Context, knowledge.Request) (string, error) {
	return "status: ok\nmatches: 1000\n\n" + render.LookupHeader(render.Columns{}) + strings.Repeat("| mark://team/guide.md | 0.7 | Guide | "+strings.Repeat("tag,", 125)+" |\n", 1000), nil
}

func TestKnowledgeHistoryReleasesOriginalTables(t *testing.T) {
	var history []historyEntry
	retained := memtest.Retained(func() {
		for range 12 {
			page, id, err := knowledgePage(t.Context(), largeGateway{}, knowledgeRequest("/guide", ""))
			if err != nil {
				t.Fatal(err)
			}
			if id != "large" {
				t.Fatalf("unexpected login %q", id)
			}
			history = append(history, historyEntry{rawBody: page.Response.Body, metadata: page.Response.Metadata})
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
		if m.metadata["next-cursor"] == "" || len(m.history) != 2 || m.loginID != "first" {
			t.Fatalf("missing initial pages: %v %v", m.metadata, m.err)
		}
		g.login = "second"
		m = terminalStep(t, m, tea.KeyPressMsg{Code: key}, key == 'n')
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.histIdx != -1 || len(m.history) != 0 || m.metadata != nil || m.rawBody != "" || len(m.links) != 0 || m.loginID != "" {
			t.Fatalf("%c retained a page after switching accounts: %v", key, m.err)
		}
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'w'}, true)
		if m.err != nil || m.currentURL != "worlds" || m.loginID != "second" || len(g.requests) != 3 || g.requests[2].Cursor != "" {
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
		if m.pendingBody == "" || m.ready || m.loginID != "first" {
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
		if !errors.Is(m.err, knowledge.ErrLoginChanged) || m.pendingBody != "" || m.rawBody != "" || len(m.history) != 0 || m.addressBar.Value() != "" || strings.Contains(m.viewport.View(), "a.md") {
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
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'n'}, true)
	if len(g.requests) != 2 || g.requests[1].Cursor != "second" || m.links[0] != "mark://team/b.md" {
		t.Fatalf("pages %v links %v", g.requests, m.links)
	}
}

func TestKnowledgeEscapedResultTabOrder(t *testing.T) {
	body := render.LookupHeader(render.Columns{})
	for i, title := range []string{"First", "Install (v2)", "Third"} {
		body += fmt.Sprintf("| mark://team/%d.md | 0.5 | %s | |\n", i, render.Escape(title))
	}
	page, err := searchLinks(body, "3")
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

func (*directoryGateway) Read(context.Context, knowledge.Request) (string, error) {
	return mcpfmt.Full(fetchtest.ListPage("/a b/", "", "docs:guide.md", "mailto:foo.md", "next:dir/")), nil
}

func TestKnowledgeDirectoryNamesStayInWorld(t *testing.T) {
	m := initialModel("mark://team/a%20b/", browserSource{system: &directoryGateway{}}, "dark", []string{"mailto"})
	m = terminalStep(t, m, m.initFetch(), false)
	if m.err != nil || len(m.links) != 3 {
		t.Fatalf("links %v, err %v", m.links, m.err)
	}
	for i, name := range []string{"docs:guide.md", "mailto:foo.md", "next:dir/"} {
		if m.links[i] != "mark://team/a%20b/"+name || isExternalURL(m.links[i]) {
			t.Errorf("entry %q resolved to %q", name, m.links[i])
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
