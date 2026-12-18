package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/protocol/memtest"
)

func tabShortcut(t *testing.T, m model, key rune) model {
	t.Helper()
	return terminalStep(t, m, tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl}, false)
}

func TestTabsIsolateHistoryAndPendingReads(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	first := m.currentURL
	m = tabShortcut(t, m, 't')
	m = fetched(t, m, "mark://example:9031/second.md", "Second")
	m = tabShortcut(t, m, 'p')
	if m.currentURL != first || len(m.history) != 1 {
		t.Fatal("first tab lost its history")
	}
	m = tabShortcut(t, m, 'n')
	if m.histIdx != 1 || !strings.HasSuffix(m.currentURL, "second.md") {
		t.Fatal("wrong history after switch")
	}
	m = tabShortcut(t, m, 'w')
	const third = "mark://example:9031/third.md"
	next, cmd := m.newTab(third)
	m = tabShortcut(t, next.(model), 'p')
	m = terminalStep(t, m, cmd(), false)
	saved, err := m.snapshot()
	if err != nil || m.currentURL != first || !slices.Equal(saved.URLs, []string{first, third}) {
		t.Fatalf("lost pending tab: %+v %v", saved, err)
	}
	m = tabShortcut(t, m, 'n')
	defer m.cancelFetch()
	if !m.loading || m.pendingPage.address != third {
		t.Fatal("lazy tab lost its target")
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'd'}, false)
	if m.viewMode != viewDocument || m.crawling {
		t.Fatal("opened graph during navigation")
	}
}

func TestSavedTabsKeepOnlyAddressesForTheirLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{login: "alice"}
	m := initialModel("mark://team/", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	m = tabShortcut(t, m, 't')
	m = fetched(t, m, "mark://team/second.md#guide", "private body")
	m.remember("mark://team/doc#token=secret")
	m.remember("mark://me:password@team/doc")
	m.remember("/private query")
	m.remember("https://other.example")
	if err := m.saveSession(); err != nil {
		t.Fatal(err)
	}
	location, err := tabsPath(g, "alice")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(location)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("session permissions: %v %v", info, err)
	}
	content, err := os.ReadFile(location)
	if err != nil || strings.ContainsAny(string(content), "#@") || strings.Contains(string(content), "private") {
		t.Fatal("unexpected session content")
	}
	saved, err := loadTabs(g, "alice")
	if err != nil || saved.Active != 1 || !slices.Equal(saved.URLs, []string{"mark://team/", "mark://team/second.md"}) || len(saved.Recent) != 2 {
		t.Fatalf("saved: %+v %v", saved, err)
	}
	if _, err := loadTabs(nil, ""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("direct session: %v", err)
	}
	g.login = "bob"
	if _, err := loadTabs(g, "bob"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("other session: %v", err)
	}
	m = tabShortcut(t, m, 'n')
	if m.tabs != nil || m.recent != nil || m.history != nil || !errors.Is(m.err, knowledge.ErrLoginChanged) {
		t.Fatal("previous account left visible")
	}
}

func TestRecentAndClosedTabsReleaseResponseMemory(t *testing.T) {
	m := shownDocument(t, "mark://host/home.md")
	retained := memtest.Retained(func() {
		for i := range 100 {
			m = tabShortcut(t, m, 't')
			raw := fmt.Sprintf("mark://host/project/doc-%d.md", i)
			m = fetched(t, m, raw, "# Document\n\n"+strings.Repeat("Read the update. ", 13000))
			m.setPanel(panel{kind: searchPanel, items: []panelItem{{label: "Result", detail: strings.Repeat("change ", 20000)}}})
			m = tabShortcut(t, m, 'w')
		}
	})
	if len(m.recent) != maxRecent || len(m.tabs) != 1 || m.panel.kind != "" || m.currentURL != "mark://host/home.md" {
		t.Fatal("tab state survived close")
	}
	runtime.KeepAlive(m)
	if retained > 2<<20 {
		t.Fatalf("closed tabs and searches retained %d bytes", retained)
	}
}

func TestCopiedCommandsKeepCredentialsAtTheirOrigin(t *testing.T) {
	t.Setenv("DEMARKUS_AUTH", "private")
	m := model{authOrigin: "a:6309", accounts: soulAccounts{"a:6309": {token: "private", insecure: true}}}
	for _, tc := range []struct{ raw, expected string }{
		{"mark://b/guide.md#setup", "DEMARKUS_KNOWLEDGE_SYSTEM= DEMARKUS_AUTH= demarkus 'mark://b/guide.md#setup'"},
		{"mark://a/don't.md", "DEMARKUS_KNOWLEDGE_SYSTEM= DEMARKUS_AUTH= demarkus -insecure 'mark://a/don'\\''t.md'"},
	} {
		if got := m.cliCommand(tc.raw); got != tc.expected {
			t.Fatalf("copied %q", got)
		}
	}
	m.system = &terminalGateway{}
	if got := m.cliCommand("mark://a/doc"); got != "demarkus -knowledge 'https://team.example' 'mark://a/doc'" {
		t.Fatal(got)
	}
}

func TestHomeAndRestoreUseOnlyMatchingAccounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEMARKUS_AUTH", "foreign")
	dir := filepath.Join(home, ".demarkus")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"plugin-memory.conf":  "PORT=6310\nMODE=default\n",
		"plugin-memory.token": "private\n",
		"souls":               "remote\tmark://other:7001\t0\t" + filepath.Join(dir, "soul-remote.token") + "\nunrelated\tmark://external\t1\t-\n",
		"soul-remote.token":   "other-private\n",
		"knowledge-systems":   "work\n", "knowledge-urls": "work\thttps://gateway.example/mcp\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := newHome()
	if len(h.items) != 4 || h.warning != "" || !h.items[0].local || h.items[3].system != "https://gateway.example" {
		t.Fatal(h.items, h.warning)
	}
	h.width, h.height = 90, 22
	if strings.Contains(h.View().Content, "private") || strings.Contains(h.View().Content, ".token") {
		t.Fatal("home exposed credentials")
	}
	d := destination{restore: true}
	accounts, err := d.accounts([]string{"mark://localhost:6310/doc", "mark://other:7001/a", "mark://host/"})
	if err != nil {
		t.Fatal(err)
	}
	c := directCredentials{accounts: accounts}
	if c.Token("localhost:6310") != "private" || c.Token("other:7001") != "other-private" || c.Token("host:6309") != "" || c.Token("localhost:6311") != "" {
		t.Fatal("wrong token scope")
	}
	opts := accounts.options(false)
	if opts.Insecure || len(opts.Endpoints) != 1 || !opts.Endpoints["localhost:6310"].Insecure {
		t.Fatal("wrong TLS scope")
	}
}

func TestTabResumesLinkWithoutDiscardingHistory(t *testing.T) {
	src := &fetchtest.Client{FetchFn: func(ctx context.Context, req fetch.FetchRequest) (fetch.Result, error) {
		if err := ctx.Err(); err != nil {
			return fetch.Result{}, err
		}
		if req.Path != "/docs/guide.md" {
			return fetch.Result{}, errors.New("wrong link")
		}
		return fetchtest.Head("# Guide", 2, nil), nil
	}}
	m := directModel(t, src)
	const target = "mark://example:9031/docs/guide.md"
	first := m.currentURL
	m = tabShortcut(t, m, 't')
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyTab}, false)
	pending, slow := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if slow == nil {
		t.Fatal("link did not start")
	}
	m = tabShortcut(t, pending.(model), 'p')
	if err := m.saveSession(); err != nil {
		t.Fatal(err)
	}
	saved, err := loadTabs(nil, "")
	if err != nil || !slices.Equal(saved.URLs, []string{first, target}) || saved.Active != 0 {
		t.Errorf("pending address not saved: %+v %v", saved, err)
	}
	next, retry := m.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	m = next.(model)
	if retry == nil || !m.loading || m.addressBar.Value() != target || m.histIdx != 0 {
		t.Fatalf("did not resume %q with history: %q, loading %t", target, m.addressBar.Value(), m.loading)
	}
	m = terminalStep(t, m, slow(), false)
	if !m.loading || m.err != nil {
		t.Fatal("canceled fetch replaced retry")
	}
	m = terminalStep(t, m, retry(), false)
	if m.err != nil || m.currentURL != target || m.histIdx != 1 || len(m.history) != 2 {
		t.Fatalf("lost navigation: %v %s", m.err, m.currentURL)
	}
	m = pressed(t, m, tea.KeyPressMsg{Code: '['})
	if m.currentURL != first || !m.canGoForward() {
		t.Fatal("back lost the source page")
	}
}

func TestTabResumesDirectoryCursorAndFallback(t *testing.T) {
	for _, tc := range []struct {
		request pageRequest
		want    []string
	}{
		{pageRequest{address: "list mark://example:9031/docs/", cursor: "next"}, []string{"/docs/ next"}},
		{pageRequest{address: "list mark://example:9031/docs/notes.md/", parent: "mark://example:9031/docs/"}, []string{"/docs/notes.md/ ", "/docs/ "}},
	} {
		var calls []string
		src := &fetchtest.Client{ListFn: func(_ context.Context, r fetch.ListRequest) (fetch.Result, error) {
			calls = append(calls, r.Path+" "+r.Cursor)
			if r.Path == "/docs/notes.md/" {
				return fetchtest.Refused("not-found", "file"), nil
			}
			return fetchtest.ListPage(r.Path, "", "guide.md"), nil
		}}
		m := tabShortcut(t, directModel(t, src), 't')
		next, _ := m.navigate(tc.request)
		m = tabShortcut(t, next.(model), 'p')
		m = terminalStep(t, m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}, true)
		if !slices.Equal(calls, tc.want) || m.err != nil || m.histIdx != 1 {
			t.Fatalf("resumed calls: %v %v", calls, m.err)
		}
	}
}

func TestAddressSubmissionDropsPreviousLink(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyTab}, false)
	if m.linkIdx != 0 || len(m.linkSegs) == 0 {
		t.Fatal("fixture has no selected link")
	}
	link := m.linkSegs[0]
	m = terminalStep(t, m, tea.KeyPressMsg{Code: 'f'}, false)
	const target = "mark://example:9031/docs/other.md"
	m.addressBar.SetValue(target)
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}, false)
	defer m.cancelFetch()
	seq := m.fetchSeq
	for _, key := range []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEnter}, tea.MouseClickMsg{Button: tea.MouseLeft, X: link.StartCol, Y: link.Line + 2}} {
		next, cmd := m.Update(key)
		got := next.(model)
		if cmd != nil || !got.loading || got.fetchSeq != seq || got.addressBar.Value() != target || got.linkIdx != -1 || got.linkAt(link.StartCol, link.Line+2) != -1 {
			got.cancelFetch()
			t.Fatalf("previous link replaced typed address with %q", got.addressBar.Value())
		}
	}
	m = terminalStep(t, m, tea.KeyPressMsg{Code: tea.KeyEscape}, false)
	if m.loading || len(m.links) != 1 {
		t.Fatal("cancel did not restore the original links")
	}
}

func TestInvalidPendingKnowledgeTabCannotOverwriteSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := &terminalGateway{login: "alice"}
	m := initialModel("mark://team/", browserSource{system: g}, "dark", nil)
	m = terminalStep(t, m, m.initFetch(), false)
	if err := m.saveSession(); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"mark://team:7000/foo", "mark://team:6309/foo"} {
		newTab, _ := m.newTab(raw)
		switched := tabShortcut(t, newTab.(model), 'p')
		if err := switched.saveSession(); err == nil {
			t.Errorf("saved invalid pending tab %s", raw)
		}
		s, err := loadTabs(g, "alice")
		if err != nil || !slices.Equal(s.URLs, []string{"mark://team/"}) {
			t.Fatalf("lost restorable session: %+v %v", s, err)
		}
	}
}

func TestSessionFailureVisibleOverContextualHints(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	if err := os.MkdirAll(filepath.Join(os.Getenv("HOME"), ".mark", "tabs.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"panel", "graph", "help", "loading"} {
		viewModel := m
		switch view {
		case "panel":
			viewModel = terminalStep(t, m, tea.KeyPressMsg{Code: 'u'}, false)
		case "graph":
			viewModel.viewMode, viewModel.crawling = viewGraph, true
		case "help":
			viewModel = terminalStep(t, m, tea.KeyPressMsg{Code: '?'}, false)
		case "loading":
			viewModel.loading = true
		}
		viewModel = tabShortcut(t, viewModel, 's')
		if !strings.Contains(viewModel.View().Content, "Save failed") {
			t.Errorf("%s hid %v", view, viewModel.saveErr)
		}
		viewModel = terminalStep(t, viewModel, clearBookmarkMsg{seq: viewModel.bookmarkSeq}, false)
		if strings.Contains(viewModel.statusBarView(), "Save failed") {
			t.Errorf("%s kept an expired notice", view)
		}
	}
}

func TestOversizedSessionPreservesRestorableTabs(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	if err := m.saveSession(); err != nil {
		t.Fatal(err)
	}
	m.pendingPage = pageRequest{address: "mark://" + strings.Repeat("x", 1<<20) + "/"}
	if err := m.saveSession(); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized save: %v", err)
	}
	s, err := loadTabs(nil, "")
	if err != nil || !slices.Equal(s.URLs, []string{m.currentURL}) {
		t.Fatalf("lost previous session: %v", err)
	}
}

func TestTransientNoticeDoesNotHideCrawlProgress(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	m.bookmarkMsg = "External links disabled"
	m.viewMode, m.crawling = viewGraph, true
	if got := m.statusBarView(); !strings.Contains(got, "Crawling...") {
		t.Fatalf("progress obscured by previous notification: %q", got)
	}
}

func TestSaveFailureShowsCauseBeforeLongPaths(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	m.width = 45
	path := strings.Repeat("/long", 50) + "/tabs.json"
	for _, err := range []error{
		&os.LinkError{Op: "rename", Old: path + ".tmp", New: path, Err: os.ErrPermission},
		&os.PathError{Op: "write", Path: path, Err: os.ErrPermission},
	} {
		m.saveErr = errors.Join(err)
		if got := m.statusBarView(); !strings.Contains(got, "Save failed: "+os.ErrPermission.Error()) {
			t.Errorf("missing filesystem error: %q", got)
		}
	}
}

func TestSaveFailureFitsTerminalCells(t *testing.T) {
	m := directModel(t, &fetchtest.Client{})
	m.saveErr = &os.PathError{Op: "write", Path: strings.Repeat("☀️🌈", 30) + "/tabs.json", Err: os.ErrPermission}
	for _, width := range []int{1, 2, 3, 40, 45, 80} {
		m.width = width
		got := m.statusBarView()
		if lipgloss.Width(got) > width || strings.Contains(got, "\n") || width >= 40 && !strings.Contains(got, "🌈") {
			t.Errorf("width %d: %q", width, got)
		}
	}
}
