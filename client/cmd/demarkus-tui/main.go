package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	lipgloss "charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/internal/launcher"
	"github.com/latebit-io/demarkus/client/internal/termlinks"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/render"
	"golang.org/x/term"
)

type focus int

const (
	focusAddressBar focus = iota
	focusViewport
)

type historyEntry struct {
	listWarning string
	scope       string
	url         string
	kind        knowledge.PageKind
	rawBody     string
	status      string
	metadata    map[string]string
}

type model struct {
	accounts         soulAccounts
	tabs             []browserTab
	activeTab        int
	insecure, goHome bool
	panel            panel
	panelSeq         uint64
	panelCancel      context.CancelFunc
	diffView         viewport.Model
	recent           []string
	addressBar       textinput.Model
	system           knowledge.Browser
	loginID          string
	// authOrigin is the first host the user named; DEMARKUS_AUTH goes nowhere else.
	authOrigin    string
	viewport      viewport.Model
	focus         focus
	status        string
	metadata      map[string]string
	fromCache     bool
	err           error
	loading       bool
	client        *fetch.Client
	fetcher       documentFetcher
	pendingRender bool
	width         int
	height        int
	ready         bool

	// Cached markdown renderer (re-created only when width changes).
	renderer      *glamour.TermRenderer
	rendererWidth int

	// History navigation.
	history []historyEntry
	histIdx int

	// Link navigation
	rawBody    string              // raw markdown body of current page
	links      []string            // resolved absolute mark:// URLs
	linkIdx    int                 // -1 = none selected
	linkInfos  []links.LinkInfo    // extended link info with source positions
	rendered   string              // glamour output of rawBody, unhighlighted; "" when none
	renderedAt int                 // the wrap width rendered was made for
	linkSegs   []termlinks.Segment // each link's cells and bytes in rendered, per line
	hoverIdx   int                 // -1 = no hover, index of link under mouse cursor

	currentURL  string
	kind        knowledge.PageKind
	fetchSeq    uint64
	listWarning string
	pendingPage pageRequest
	fetchCancel context.CancelFunc
	initFetch   tea.Cmd

	// Graph view
	viewMode        viewMode
	graphSubView    graphSubView
	graphData       *graph.Graph
	graphNodes      []graphListItem
	graphIdx        int
	graphPageCursor string
	graphPageNext   string
	graphPageBack   []string
	graphPageTotal  int
	crawling        bool
	crawlSeq        uint64
	crawlCancel     context.CancelFunc
	graphWarning    string

	showHelp bool

	// Bookmarks
	bookmarkStore *bookmarks.Store
	bookmarkMsg   string
	saveErr       error
	bookmarkSeq   uint64 // sequence counter for stale clear prevention

	// Persistent graph
	graphStore           *graphstore.Store
	graphGeneration      uint64
	graphSavedGeneration uint64
	pendingGraphSaves    []*finalGraphSave

	// Terminal style — "dark" or "light", resolved once before Bubbletea starts.
	styleName string

	// External links: URL schemes (e.g. "http", "https") to open in the system
	// handler when followed. mark:// is always handled internally. Empty slice
	// disables external launching entirely.
	externalSchemes []string
}

type fetchResult struct {
	listWarning string
	readAt      time.Time
	scope       string
	result      fetch.Result
	kind        knowledge.PageKind
	err         error
	loginID     string
	graphURL    string
	url         string
	seq         uint64
}

// externalOpenResult is sent after an attempt to open a URL in the system handler.
type externalOpenResult struct {
	url string
	err error
}

// clearBookmarkMsg signals the transient bookmark message should be cleared.
// seq must match bookmarkSeq to avoid stale clears from rapid toggling.
type clearBookmarkMsg struct{ seq uint64 }

type viewportReady struct{}

// maxHistory caps the pages kept for back/forward.
const maxHistory = 50

// pushHistory appends entry after idx, dropping the forward entries and, past
// maxHistory, the oldest. Dropped entries are cleared: a reslice alone would
// keep their bodies reachable in the backing array.
func pushHistory(history []historyEntry, idx int, entry historyEntry) (updated []historyEntry, newIdx int) {
	clear(history[idx+1:])
	history = append(history[:idx+1], entry)
	if over := len(history) - maxHistory; over > 0 {
		history = slices.Delete(history, 0, over)
	}
	return history, len(history) - 1
}

// canGoBack reports whether backward navigation is possible.
func (m model) canGoBack() bool {
	return m.histIdx > 0
}

// canGoForward reports whether forward navigation is possible.
func (m model) canGoForward() bool {
	return m.histIdx < len(m.history)-1
}

func (m *model) restoreHistory() {
	if !m.checkLogin(m.loginID) {
		return
	}
	m.cancelFetch()
	entry := m.history[m.histIdx]
	m.addressBar.SetValue(entry.url)
	m.loading = false
	m.fromCache = false
	m.showDocument(&entry)
}

func relativeTarget(dest string) bool {
	return !strings.HasPrefix(dest, "/") && launcher.SchemeOf(dest) == ""
}

func (m *model) showDocument(entry *historyEntry) {
	base, err := links.ResolutionBase(strings.TrimPrefix(entry.url, listPrefix), entry.metadata, entry.kind == knowledge.Directory)
	if err != nil {
		m.fetchFailed(err)
		return
	}
	m.currentURL = entry.url
	m.kind = entry.kind
	m.status = entry.status
	m.metadata = entry.metadata
	m.rawBody = entry.rawBody
	m.listWarning = entry.listWarning
	m.linkInfos = links.ExtractWithPositions(entry.rawBody)
	if m.listWarning != "" {
		m.linkInfos = slices.DeleteFunc(m.linkInfos, func(li links.LinkInfo) bool { return relativeTarget(li.Dest) })
	}
	m.links = make([]string, 0, len(m.linkInfos))
	for _, li := range m.linkInfos {
		dest := li.Dest
		if li.Fragment != "" && !isExternalURL(dest) {
			dest += "#" + li.Fragment
		}
		m.links = append(m.links, links.Resolve(base, dest))
	}
	m.linkIdx = -1
	m.hoverIdx = -1
	m.err = nil
	if !m.ready {
		m.pendingRender = true
		return
	}
	m.pendingRender = false
	m.viewport.SetContent(m.renderBody(entry.rawBody))
	m.viewport.GotoTop()
}

func (m *model) renderBody(body string) string {
	warnings := m.knowledgeWarnings()
	rendered, err := m.renderMarkdown(body)
	if err != nil {
		m.rendered, m.linkSegs = "", nil
		return warnings + hiddentext.Reveal(body)
	}
	if m.listWarning != "" {
		rendered = termlinks.Disable(rendered, relativeTarget)
	}
	rendered = warnings + rendered
	shown := make([]termlinks.Link, len(m.linkInfos))
	for i, li := range m.linkInfos {
		shown[i] = termlinks.Link{Text: hiddentext.Reveal(render.Unescape(li.Text)), Dest: hiddentext.Reveal(li.Dest)}
	}
	m.rendered, m.renderedAt, m.linkSegs = rendered, m.rendererWidth, termlinks.Locate(rendered, shown)
	return m.paint()
}

// paint is the rendered document with the selected and hovered links lit.
// Selection changes repaint; they never render or lay out again.
func (m *model) paint() string {
	return termlinks.Paint(m.rendered, m.linkSegs, func(i int) bool { return i == m.linkIdx || i == m.hoverIdx })
}

// covering reports an error or the bookmarks shown over history[histIdx]:
// neither is a page, so neither has a URL.
func (m *model) covering() bool { return m.currentURL == "" && m.histIdx >= 0 }

// reshow puts the page back after the help or the graph hid it: the render
// in hand when it is still that page at this width, else a fresh one.
func (m *model) reshow() {
	entry := &m.history[m.histIdx]
	if !m.ready || m.rendered == "" || m.currentURL != entry.url || m.rawBody != entry.rawBody || m.renderedAt != m.wrapWidth() {
		m.restoreHistory()
		return
	}
	if !m.checkLogin(m.loginID) {
		return
	}
	m.addressBar.SetValue(entry.url)
	m.loading, m.fromCache = false, false
	m.linkIdx, m.hoverIdx, m.err = -1, -1, nil
	m.viewport.SetContent(m.paint())
	m.viewport.GotoTop()
}

func (m *model) leaveDocument() {
	m.rawBody, m.listWarning = "", ""
	m.clearLinks()
}

func (m *model) clearLinks() {
	m.links, m.linkInfos = nil, nil
	m.rendered, m.linkSegs = "", nil
	m.linkIdx, m.hoverIdx = -1, -1
}

const helpText = `  Keyboard shortcuts
  Tab / Enter        Select / open a link
  [ / ]              Back / forward (also Alt+Left / Alt+Right)
  j / k  ·  g / G    Scroll down / up  ·  top / bottom
  f / Ctrl+O         Edit address / open home
  /                  Search · ↑↓ preview · Enter to open
  e                  File browser · ← parent · → expand
  l / n              List files / next page
  v / D              Versions / compare with previous
  R                  Related documents beside this page
  d / r / t          Graph / relations / topology in graph
  b / B              Toggle bookmark / view bookmarks
  u                  Recently visited documents
  y / Y              Copy URL / CLI command
  Ctrl+T / T         Duplicate tab / open link in new tab
  Ctrl+N / Ctrl+P    Next / previous tab
  Ctrl+W / Ctrl+S    Close tab / save addresses for -restore
  Esc / ?            Return to document / help
  q / Ctrl+C         Quit`

type browserSource struct {
	accounts           soulAccounts
	noEnv              bool
	login              string
	insecure, restored bool
	direct             *fetch.Client
	system             knowledge.Browser
}

func initialModel(initialURL string, source browserSource, styleName string, externalSchemes []string) model {
	client, system := source.direct, source.system
	ti := textinput.New()
	ti.Placeholder = "mark://host:port/path"
	ti.Prompt = " "
	ti.SetValue(initialURL)
	ti.Focus()

	if system != nil {
		ti.Placeholder = "worlds, /search or mark://world/path"
		if initialURL == "" {
			initialURL = "worlds"
			ti.SetValue(initialURL)
		}
	}
	m := model{
		addressBar:      ti,
		system:          system,
		focus:           focusAddressBar,
		client:          client,
		fetcher:         client,
		histIdx:         -1,
		linkIdx:         -1,
		hoverIdx:        -1,
		authOrigin:      originHost(initialURL),
		accounts:        source.accounts,
		insecure:        source.insecure,
		loginID:         source.login,
		styleName:       styleName,
		externalSchemes: externalSchemes,
	}
	if source.restored || source.noEnv {
		m.authOrigin = ""
	}
	if system == nil {
		m.loadStores(bookmarks.DefaultPath(), graphstore.DefaultPath())
	}
	if initialURL != "" {
		m.initFetch = m.startFetch(initialURL)
	}
	return m
}

func (m *model) loadStores(bookmarkPath, graphPath string) {
	var bookmarkErr, graphErr error
	if m.bookmarkStore == nil {
		m.bookmarkStore, bookmarkErr = bookmarks.Load(bookmarkPath)
	}
	if m.graphStore == nil {
		m.graphStore, graphErr = graphstore.Load(graphPath)
	}
	var problems []string
	if bookmarkErr != nil {
		problems = append(problems, "Failed to load bookmarks: "+bookmarkErr.Error())
	}
	if graphErr != nil {
		problems = append(problems, "Failed to load graph store: "+graphErr.Error())
	}
	m.bookmarkMsg = strings.Join(problems, " | ")
}

func (m *model) retryStores(login string) tea.Cmd {
	if m.graphStore != nil && m.bookmarkStore != nil {
		return nil
	}
	switch {
	case m.system == nil && m.client != nil:
		m.loadStores(bookmarks.DefaultPath(), graphstore.DefaultPath())
	case m.system != nil && login != "":
		m.loginID = login
		files, err := knowledge.Files(m.system.Origin(), login)
		if err != nil {
			m.bookmarkMsg = "Failed to open browser files: " + err.Error()
		} else {
			m.loadStores(files.Bookmarks, files.Graph)
		}
	default:
		return nil
	}
	if m.bookmarkMsg != "" {
		return m.clearNoticeLater()
	}
	return nil
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{textinput.Blink}
	if m.initFetch != nil {
		cmds = append(cmds, m.initFetch)
	}
	if m.bookmarkMsg != "" {
		cmds = append(cmds, tea.Tick(2*time.Second, func(time.Time) tea.Msg {
			return clearBookmarkMsg{seq: 0}
		}))
	}
	return tea.Batch(cmds...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if saves := next.(model).pendingGraphSaves; len(saves) > len(m.pendingGraphSaves) {
		return next, tea.Batch(cmd, saves[len(saves)-1].run)
	}
	return next, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.PasteMsg:
		if !m.checkLogin(m.loginID) {
			return m, nil
		}
	case tea.MouseClickMsg:
		return m.handleMouseClick(msg)
	case tea.MouseMotionMsg:
		return m.handleMouseMotion(msg)
	case tea.MouseWheelMsg:
		return m.handleMouseWheel(msg)
	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)
	case crawlResult:
		return m.handleCrawlResult(msg)
	case relationRefreshResult:
		return m.handleRelationRefreshResult(msg)
	case *finalGraphSave:
		m.pendingGraphSaves = slices.DeleteFunc(m.pendingGraphSaves, func(job *finalGraphSave) bool { return job == msg })
		return m, nil
	case graphSaveResult:
		if msg.store != m.graphStore {
			return m, nil
		}
		if msg.err == nil {
			m.graphSavedGeneration = max(m.graphSavedGeneration, msg.generation)
			return m, nil
		}
		m.bookmarkMsg = "Graph cache update failed: " + msg.err.Error()
		m.graphWarning = msg.err.Error()
		return m.startBookmarkMsgClear()
	case panelResult:
		return m.handlePanelResult(msg)
	case fetchResult:
		return m.handleFetchResult(msg)
	case externalOpenResult:
		return m.handleExternalOpenResult(msg)
	case viewportReady:
		return m.handleViewportReady()
	case clearBookmarkMsg:
		if msg.seq == m.bookmarkSeq {
			m.bookmarkMsg, m.saveErr = "", nil
		}
		return m, nil
	}
	if m.focus == focusAddressBar {
		return m.updateInput(msg)
	}
	return m, nil
}

func (m model) handleExternalOpenResult(msg externalOpenResult) (tea.Model, tea.Cmd) {
	switch {
	case msg.err == nil:
		m.bookmarkMsg = "Opened in system handler"
	case errors.Is(msg.err, launcher.ErrDisallowedScheme):
		m.bookmarkMsg = "Scheme not allowed: " + msg.url
	case errors.Is(msg.err, launcher.ErrNoHandler):
		m.bookmarkMsg = "No URL handler available on this system"
	default:
		m.bookmarkMsg = "Failed to open: " + msg.err.Error()
	}
	return m.startBookmarkMsgClear()
}

func (m *model) linkAt(x, y int) int {
	if !m.ready || m.viewMode != viewDocument || m.showHelp || m.err != nil || y < 2 || y >= m.viewport.Height()+2 {
		return -1
	}
	x -= m.panelWidth()
	line := y - 2 + m.viewport.YOffset()
	for _, region := range m.linkSegs {
		if region.Line == line && x >= region.StartCol && x < region.EndCol && region.Index >= 0 && region.Index < len(m.links) {
			return region.Index
		}
	}
	return -1
}

func (m model) handleMouseHover(msg tea.MouseMotionMsg) model {
	if m.rendered == "" || m.showHelp || m.err != nil {
		return m
	}
	newHover := m.linkAt(msg.X, msg.Y)
	if newHover != m.hoverIdx && m.checkLogin(m.loginID) {
		m.hoverIdx = newHover
		m.viewport.SetContent(m.paint())
	}
	return m
}

func (m model) handleMouseMotion(msg tea.MouseMotionMsg) (tea.Model, tea.Cmd) {
	if m.ready && m.viewMode == viewDocument {
		m = m.handleMouseHover(msg)
	}
	if m.ready {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m model) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if !m.ready || !m.checkLogin(m.loginID) {
		return m, nil
	}
	if msg.X < m.panelWidth() {
		if m.panel.kind == diffPanel {
			var cmd tea.Cmd
			m.diffView, cmd = m.diffView.Update(msg)
			return m, cmd
		}
		switch msg.Button {
		case tea.MouseWheelUp:
			m.panel.move(-1)
		case tea.MouseWheelDown:
			m.panel.move(1)
		}
		return m, nil
	}
	prevOffset := m.viewport.YOffset()
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	// A scroll moves another link under the cursor, so the hover is stale:
	// drop it and repaint. Document view only: the other views do not show
	// m.rendered, and a repaint there would paste the document over them.
	if m.viewMode == viewDocument && !m.showHelp && m.err == nil &&
		m.viewport.YOffset() != prevOffset && m.hoverIdx != -1 && m.rendered != "" {
		m.hoverIdx = -1
		m.viewport.SetContent(m.paint())
	}
	return m, cmd
}

func (m model) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if !m.checkLogin(m.loginID) {
		return m, nil
	}
	if msg.Button == tea.MouseLeft {
		if msg.Y == 0 && !m.showHelp {
			m.focusAddress()
			return m, textinput.Blink
		}
		if msg.X < m.panelWidth() {
			return m.panelClick(msg)
		}
		if i := m.linkAt(msg.X, msg.Y); i >= 0 {
			return m.followLink(m.links[i])
		}
		if msg.Y >= 2 && !m.loading {
			m.closePanel()
			m.addressBar.SetValue(m.currentURL)
			m.focus = focusViewport
			m.addressBar.Blur()
		}
	}
	if m.ready {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m model) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	m.addressBar.SetWidth(max(1, m.width-3))
	const headerHeight, footerHeight = 2, 1
	viewportHeight := max(m.height-headerHeight-footerHeight, 1)
	initial := !m.ready
	if initial {
		m.viewport = viewport.New(viewport.WithWidth(m.documentWidth()), viewport.WithHeight(viewportHeight))
		m.ready = true
	} else {
		m.viewport.SetWidth(m.documentWidth())
		m.viewport.SetHeight(viewportHeight)
	}
	if !m.checkLogin(m.loginID) {
		return m, nil
	}
	m.resizePanel()
	if !initial {
		m.rewrapContent()
	} else if m.pendingRender || m.err != nil {
		return m, func() tea.Msg { return viewportReady{} }
	}
	return m, nil
}

func (m *model) rewrapContent() {
	switch {
	case m.viewMode == viewGraph:
		m.showGraph()
	case m.showHelp:
		return
	case m.err != nil:
		m.showError()
	case m.rawBody != "" || m.currentURL != "":
		percent := m.viewport.ScrollPercent()
		if m.viewport.YOffset() == 0 {
			percent = 0
		}
		m.viewport.SetContent(m.renderBody(m.rawBody))
		if maxOffset := m.viewport.TotalLineCount() - m.viewport.Height(); maxOffset > 0 {
			m.viewport.SetYOffset(int(percent * float64(maxOffset)))
		} else {
			m.viewport.SetYOffset(0)
		}
	}
}

func (m model) handleViewportReady() (tea.Model, tea.Cmd) {
	if m.pendingRender {
		if !m.checkLogin(m.loginID) {
			return m, nil
		}
		m.viewport.SetContent(m.renderBody(m.rawBody))
		m.pendingRender = false
		m.viewport.GotoTop()
	} else if m.err != nil && m.checkLogin(m.loginID) {
		m.showError()
	}
	return m, nil
}

func (m model) handleCrawlResult(msg crawlResult) (tea.Model, tea.Cmd) {
	if msg.seq != m.crawlSeq || !m.checkLogin(m.loginID) {
		return m, nil
	}
	m.crawling = false
	if m.crawlCancel != nil {
		m.crawlCancel()
		m.crawlCancel = nil
	}
	if msg.err != nil && msg.graph == nil {
		m.fetchFailed(msg.err)
		return m, nil
	}
	m.graphData = msg.graph
	m.graphWarning = ""
	if warning := graph.CrawlWarning(msg.err, msg.graph.Outcome); warning != nil {
		m.graphWarning = warning.Error()
	}

	selected := m.selectedGraphURL()
	switch m.graphSubView {
	case subViewBacklinks:
		if queryErr := m.loadRelationsPage(msg.url, m.graphPageCursor); queryErr != nil {
			m.graphWarning = "query relations: " + queryErr.Error()
		}
	case subViewTopology:
		m.graphNodes = topologyList(m.graphStore)
	default:
		m.graphNodes = flattenGraph(msg.graph, msg.url)
	}
	m.selectGraphURL(selected)

	m.showGraph()
	return m, nil
}

func (m model) handleRelationRefreshResult(msg relationRefreshResult) (tea.Model, tea.Cmd) {
	if msg.seq != m.crawlSeq || m.graphSubView != subViewBacklinks || !m.checkLogin(m.loginID) {
		return m, nil
	}
	m.crawlCancel = nil
	if summary := strings.TrimSpace(msg.summary); summary != "" {
		m.graphWarning = summary
	}
	selected := m.selectedGraphURL()
	if err := m.loadRelationsPage(msg.url, m.graphPageCursor); err != nil {
		m.graphWarning = "query relations: " + err.Error()
	}
	m.selectGraphURL(selected)
	m.showGraph()
	return m, nil
}

func (m *model) fetchFailed(err error) {
	m.closePanel()
	m.closeGraph()
	if m.system != nil {
		m.showHelp = false
		m.focus = focusViewport
		m.addressBar.Blur()
		if errors.Is(err, knowledge.ErrLoginChanged) {
			m.clearLogin()
			err = fmt.Errorf("%w. Press w to reload worlds", err)
		}
	}
	m.currentURL = ""
	m.kind = knowledge.Document
	m.err = err
	m.pendingRender = false
	m.status = ""
	m.metadata = nil
	m.fromCache = false
	m.leaveDocument()
	if m.ready {
		m.showError()
	}
}

func (m model) handleFetchResult(msg fetchResult) (tea.Model, tea.Cmd) {
	if msg.seq != m.fetchSeq {
		return m, nil
	}
	if !errors.Is(msg.err, knowledge.ErrLoginChanged) && !m.checkLogin(msg.loginID) {
		return m, nil
	}
	m.releaseFetch()
	m.loading = false
	if msg.err != nil && msg.graphURL == "" {
		if _, ok := errors.AsType[*directoryPreviewError](msg.err); ok {
			m.loginID = msg.loginID
		}
		m.fetchFailed(msg.err)
		return m, nil
	}
	notice := m.retryStores(msg.loginID)
	m.fromCache = msg.result.FromCache
	var graphSave tea.Cmd
	if msg.graphURL != "" && m.graphStore != nil && m.graphStore.ObserveDocument(msg.graphURL, graph.FetchResult{
		ReadAt: msg.readAt, Status: msg.result.Response.Status, Body: msg.result.Response.Body,
		Metadata: msg.result.Response.Metadata, Directory: msg.kind == knowledge.Directory,
	}) {
		m.graphGeneration++
		graphSave = saveGraphStore(m.graphStore, m.graphGeneration)
	}
	if msg.err != nil {
		m.fetchFailed(msg.err)
		return m, tea.Batch(graphSave, notice)
	}
	m.addressBar.SetValue(msg.url)

	entry := historyEntry{
		url: msg.url, scope: msg.scope, kind: msg.kind, listWarning: msg.listWarning,
		rawBody: msg.result.Response.Body, status: msg.result.Response.Status, metadata: msg.result.Response.Metadata,
	}
	m.showDocument(&entry)
	if m.err != nil {
		return m, tea.Batch(graphSave, notice)
	}
	m.history, m.histIdx = pushHistory(m.history, m.histIdx, entry)
	m.remember(msg.url)

	m.focus = focusViewport
	m.addressBar.Blur()
	return m, tea.Batch(graphSave, notice)
}

func (m *model) graphDirty() bool {
	return m.graphStore != nil && m.graphSavedGeneration < m.graphGeneration
}

func (m *model) flushGraphStore() {
	for _, job := range m.pendingGraphSaves {
		job.save()
	}
	m.pendingGraphSaves = nil
	if !m.graphDirty() {
		return
	}
	if err := saveGraphCache(m.graphStore); err != nil {
		fmt.Fprintf(os.Stderr, "graph cache save failed during shutdown: %v\n", err)
		return
	}
	m.graphSavedGeneration = m.graphGeneration
}

func (m model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+o":
		m.goHome = true
		return m.quit()
	case "ctrl+s", "ctrl+w", "ctrl+t", "ctrl+n", "ctrl+p":
		return m.tabKey(msg.String())
	}
	if msg.Code == 'c' && msg.Mod == tea.ModCtrl {
		return m.quit()
	}

	if m.focus == focusAddressBar {
		if !m.checkLogin(m.loginID) {
			return m, nil
		}
		if m.panel.kind == searchPanel {
			switch msg.Code {
			case tea.KeyDown:
				m.panel.move(1)
				return m, nil
			case tea.KeyUp:
				m.panel.move(-1)
				return m, nil
			case tea.KeyEnter:
				if m.panel.item().url != "" {
					return m.openPanelItem()
				}
			}
		}
		switch msg.Code {
		case tea.KeyEnter:
			raw := m.addressBar.Value()
			if raw != "" {
				m.cancelCrawl()
				return m.navigate(pageRequest{address: raw})
			}
			return m, nil
		case tea.KeyEscape:
			m.closePanel()
			if !m.loading && m.currentURL != "" {
				m.addressBar.SetValue(m.currentURL)
			}
			m.focus = focusViewport
			m.addressBar.Blur()
			return m, nil
		case tea.KeyTab:
			m.closePanel()
			return m.toggleFocus(), nil
		}
		return m.updateInput(msg)
	}

	// Viewport focused.
	return m.handleViewportKey(msg)
}

func (m model) handleViewportKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if (key != "q" || m.panel.kind != "") && !m.checkLogin(m.loginID) {
		return m, nil
	}
	if m.panel.kind != "" {
		return m.panelKey(msg)
	}
	if m.viewMode == viewGraph {
		return m.handleGraphKey(msg)
	}

	if m.showHelp {
		return m.handleHelpDismiss(msg)
	}

	if m.loading && (key == "[" || key == "alt+left" || key == "esc") && m.histIdx >= 0 {
		m.restoreHistory()
		return m, nil
	}
	if m.loading && key == "?" {
		return m, nil
	}
	if next, cmd, handled := m.knowledgeKey(key); handled {
		return next, cmd
	}
	switch msg.String() {
	case "y", "Y":
		return m.copyAddress(msg.String() == "Y")
	case "T":
		if m.linkIdx >= 0 && m.linkIdx < len(m.links) {
			return m.newTab(m.links[m.linkIdx])
		}
		return m, nil
	case "u", "e", "R", "v", "D":
		if !m.loading && (msg.String() == "u" || strings.HasPrefix(m.currentURL, "mark://") || (msg.String() == "e" && strings.HasPrefix(m.currentURL, listPrefix))) {
			return m.panelAction(msg.String())
		}
		return m, nil
	}
	return m.documentKey(msg)
}

func (m model) documentKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m.quit()
	case "esc":
		if m.leaveOverlay() {
			return m, nil
		}
	case "?":
		m.showHelp = true
		if m.ready {
			if m.system != nil {
				m.viewport.SetContent(knowledgeHelp + helpText)
			} else {
				m.viewport.SetContent(helpText)
			}
			m.viewport.GotoTop()
		}
		return m, nil
	case "f":
		return m.toggleFocus(), textinput.Blink
	case "g":
		m.viewport.GotoTop()
		return m, nil
	case "G":
		m.viewport.GotoBottom()
		return m, nil
	case "[", "alt+left":
		m.goBack()
		return m, nil
	case "]", "alt+right":
		if m.canGoForward() {
			m.histIdx++
			m.restoreHistory()
		}
		return m, nil
	case "tab":
		return m.handleTabNavigation()
	case "enter":
		return m.handleLinkFollow()
	case "b":
		return m.handleBookmarkToggle()
	case "B":
		return m.handleBookmarkView()
	case "d":
		return m.handleGraphToggle()
	case "r":
		return m.handleRelationsToggle()
	}

	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// leaveOverlay leaves the bookmarks or a failed fetch for the page they
// covered; with no page under them the bookmarks just clear. It reports
// whether there was anything to leave.
func (m *model) leaveOverlay() bool {
	switch {
	case m.covering():
		m.restoreHistory()
	case m.status == "bookmarks":
		m.status = ""
		m.metadata = nil
		m.leaveDocument()
		if m.ready {
			m.viewport.SetContent("")
		}
	default:
		return false
	}
	return true
}

// goBack shows the previous page. From an error or the bookmarks that is
// the page they covered, not the one before it.
func (m *model) goBack() {
	switch {
	case m.covering():
		m.restoreHistory()
	case m.canGoBack():
		m.histIdx--
		m.restoreHistory()
	}
}

func (m *model) focusAddress() {
	m.closePanel()
	if m.viewMode == viewGraph {
		m.closeGraph()
		if m.histIdx >= 0 {
			m.reshow()
			if m.err != nil {
				return
			}
		}
	}
	if m.loading {
		if m.histIdx >= 0 {
			m.restoreHistory()
			if m.err != nil {
				return
			}
		} else {
			m.cancelFetch()
			m.loading = false
		}
	}
	m.focus = focusAddressBar
	m.addressBar.Focus()
}

func (m model) toggleFocus() model {
	if m.focus == focusAddressBar {
		m.focus = focusViewport
		m.addressBar.Blur()
	} else {
		m.focusAddress()
	}
	return m
}

func (m model) handleHelpDismiss(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m.quit()
	case "j", "k", "up", "down", "pgup", "pgdown", "g", "G":
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	m.showHelp = false
	switch {
	case m.err != nil && m.ready:
		m.showError()
	case m.histIdx >= 0:
		m.reshow()
	case m.ready:
		m.viewport.SetContent("")
	}
	return m, nil
}

// linkVisible reports whether link idx's rendered region is within the
// current viewport window. Returns false if the link has no region (e.g.
// an empty-text link that was skipped by marker injection).
func (m model) linkVisible(idx int) bool {
	top := m.viewport.YOffset()
	bottom := top + m.viewport.Height()
	// A wrapped link is visible when any of its lines is.
	for _, r := range m.linkSegs {
		if r.Index == idx && r.Line >= top && r.Line < bottom {
			return true
		}
	}
	return false
}

// firstVisibleLinkIdx returns the index (into m.links) of the first link
// whose rendered region falls inside the current viewport window, or -1
// if no link is currently visible.
func (m model) firstVisibleLinkIdx() int {
	top := m.viewport.YOffset()
	bottom := top + m.viewport.Height()
	for _, r := range m.linkSegs {
		if r.Line >= top && r.Line < bottom {
			return r.Index
		}
	}
	return -1
}

func (m model) handleTabNavigation() (tea.Model, tea.Cmd) {
	if len(m.links) > 0 {
		// If the current selection is outside the viewport (typically because
		// the user wheel-scrolled away), resume tabbing from the first link
		// visible in the current scroll window rather than snapping back.
		if m.rendered != "" && (m.linkIdx < 0 || !m.linkVisible(m.linkIdx)) {
			if first := m.firstVisibleLinkIdx(); first >= 0 {
				m.linkIdx = first - 1
			}
		}
		m.linkIdx = (m.linkIdx + 1) % (len(m.links) + 1)
		if m.linkIdx == len(m.links) {
			m.linkIdx = -1
		}
		// Re-highlight without re-rendering glamour.
		if m.rendered != "" {
			m.viewport.SetContent(m.paint())
			// Scroll to keep the selected link visible.
			if m.linkIdx >= 0 {
				for _, r := range m.linkSegs {
					if r.Index != m.linkIdx {
						continue
					}
					if r.Line < m.viewport.YOffset() {
						m.viewport.SetYOffset(r.Line)
					} else if r.Line >= m.viewport.YOffset()+m.viewport.Height() {
						m.viewport.SetYOffset(r.Line - m.viewport.Height() + 1)
					}
					break
				}
			}
		}
	}
	return m, nil
}

func (m model) handleLinkFollow() (tea.Model, tea.Cmd) {
	if m.linkIdx >= 0 && m.linkIdx < len(m.links) {
		return m.followLink(m.links[m.linkIdx])
	}
	return m, nil
}

// followLink dispatches the target URL based on its scheme. mark:// URLs
// fetch normally; allowlisted external schemes are handed to the system
// handler without changing the current document.
func (m model) followLink(target string) (tea.Model, tea.Cmd) {
	if isExternalURL(target) {
		return m.openExternal(target)
	}
	return m.navigate(pageRequest{address: target})
}

type pageRequest struct {
	address string
	cursor  string
	parent  string
}

func (m model) navigate(req pageRequest) (tea.Model, tea.Cmd) {
	m.addressBar.SetValue(req.address)
	cmd := m.startPage(req)
	return m, cmd
}

// openExternal launches target in the user's system handler if its scheme
// is in the allowlist. Current page state is preserved — the TUI stays on
// the document that contained the link.
func (m model) openExternal(target string) (tea.Model, tea.Cmd) {
	if len(m.externalSchemes) == 0 {
		m.bookmarkMsg = "External links disabled"
		return m.startBookmarkMsgClear()
	}
	return m, func() tea.Msg {
		err := launcher.Open(target, m.externalSchemes)
		return externalOpenResult{url: target, err: err}
	}
}

func (m model) startBookmarkMsgClear() (tea.Model, tea.Cmd) {
	cmd := m.clearNoticeLater()
	return m, cmd
}

func (m *model) clearNoticeLater() tea.Cmd {
	m.bookmarkSeq++
	seq := m.bookmarkSeq
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return clearBookmarkMsg{seq: seq}
	})
}

// isExternalURL reports whether raw has a non-empty, non-mark scheme.
// Bare paths, relative references, and mark:// URLs are treated as internal.
func isExternalURL(raw string) bool {
	scheme := launcher.SchemeOf(raw)
	return scheme != "" && scheme != "mark"
}

func (m model) handleGraphToggle() (tea.Model, tea.Cmd) {
	url := links.CanonicalURL(m.currentURL)
	if url == "" {
		return m, nil
	}

	m.viewMode = viewGraph
	m.graphSubView = subViewLinks
	m.crawling = true
	if m.crawlCancel != nil {
		m.crawlCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.crawlCancel = cancel
	m.graphWarning = ""
	m.graphPageCursor = ""
	m.graphPageNext = ""
	m.graphPageBack = nil
	m.graphPageTotal = 0
	m.crawlSeq++
	m.graphIdx = 0

	m.graphData = previewGraph(m.graphStore, url)
	m.graphNodes = flattenGraph(m.graphData, url)

	m.showGraph()
	return m, m.startCrawl(ctx, url)
}

func (m model) handleBookmarkToggle() (tea.Model, tea.Cmd) {
	url := m.currentURL
	if url == "" || m.bookmarkStore == nil {
		return m, nil
	}
	title := links.ExtractTitle(m.rawBody)
	if title == "" {
		title = url
	}
	switch added, err := m.bookmarkStore.Toggle(url, title); {
	case err != nil:
		m.bookmarkMsg = "Failed to update bookmarks: " + err.Error()
	case added:
		m.bookmarkMsg = "Bookmarked!"
	default:
		m.bookmarkMsg = "Bookmark removed"
	}
	return m.startBookmarkMsgClear()
}

func (m model) handleBookmarkView() (tea.Model, tea.Cmd) {
	if m.bookmarkStore == nil {
		return m, nil
	}
	m.addressBar.SetValue("")
	m.loading = false
	m.cancelFetch()
	m.fromCache = false
	// The list is a document of its own with no URL, so it covers the
	// history page: Esc or back returns to it.
	m.showDocument(&historyEntry{status: "bookmarks", rawBody: m.bookmarkStore.Render()})
	return m, nil
}

func (m model) View() tea.View {
	if !m.ready {
		v := tea.NewView("Loading...")
		v.AltScreen = true
		v.MouseMode = tea.MouseModeAllMotion
		return v
	}

	var b strings.Builder

	// Address bar.
	barStyle := lipgloss.NewStyle().
		Padding(0, 1).
		Width(m.width)
	if m.focus == focusAddressBar {
		barStyle = barStyle.Bold(true)
	}
	b.WriteString(barStyle.Render(m.addressBar.View()))
	b.WriteByte('\n')

	// Divider.
	b.WriteString(m.divider())
	b.WriteByte('\n')

	// Viewport.
	b.WriteString(m.documentView())
	b.WriteByte('\n')

	// Status bar.
	b.WriteString(m.statusBarView())

	v := tea.NewView(b.String())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	return v
}

func (m model) statusBarView() string {
	if m.saveErr != nil {
		msg := singleLine("Save failed: " + saveDiagnostic(m.saveErr))
		return lipgloss.NewStyle().Foreground(lipgloss.Color("9")).
			Padding(0, min(1, m.width/3)).MaxWidth(m.width).Render(msg)
	}
	style := lipgloss.NewStyle().
		Width(m.width).
		Padding(0, 1).MaxHeight(1)

	if m.panel.kind != "" {
		return style.Render(m.panel.hints())
	}
	if m.viewMode == viewGraph {
		if m.crawling {
			return style.Render("Crawling...")
		}
		var viewName string
		switch m.graphSubView {
		case subViewBacklinks:
			viewName = "Backlinks"
		case subViewTopology:
			viewName = "Topology"
		default:
			viewName = "Links"
		}
		if m.graphData != nil || m.graphSubView != subViewLinks {
			var hint string
			if m.graphData != nil {
				hint = fmt.Sprintf("%s  |  %d nodes, %d edges  |  d/r/t views  |  ↑↓ select  |  Enter navigate",
					viewName, m.graphData.NodeCount(), m.graphData.EdgeCount())
			} else {
				hint = fmt.Sprintf("%s  |  d/r/t views  |  ↑↓ select  |  Enter navigate", viewName)
			}
			return style.Foreground(lipgloss.Color("14")).Render(hint)
		}
		return style.Render("")
	}
	if m.showHelp {
		return style.Faint(true).Render("↑↓ scroll   Esc dismiss")
	}
	if m.loading {
		return style.Render("Loading...")
	}
	if m.err != nil {
		return style.Foreground(lipgloss.Color("9")).MaxHeight(1).Render(hiddentext.Reveal("Error: " + m.err.Error()))
	}

	if m.bookmarkMsg != "" {
		return style.Foreground(lipgloss.Color("10")).Render(hiddentext.Reveal(m.bookmarkMsg))
	}
	if m.linkIdx >= 0 && m.linkIdx < len(m.links) {
		target := m.links[m.linkIdx]
		prefix := ""
		if isExternalURL(target) {
			prefix = "↗ "
		}
		hint := fmt.Sprintf("[%d/%d] %s%s", m.linkIdx+1, len(m.links), prefix, target)
		return style.Foreground(lipgloss.Color("12")).Render(hiddentext.Reveal(hint))
	}

	if m.status == "" {
		return style.Faint(true).Render("Enter a mark:// URL and press Enter  |  ? for help")
	}

	return m.documentStatus(style)
}

func (m model) documentStatus(style lipgloss.Style) string {
	parts := []string{"[" + m.status + "]"}
	if m.system != nil && !strings.HasPrefix(m.currentURL, "mark://") {
		parts = append(parts, "w worlds", "/ search", "l files", "? help")
	}
	if m.directoryPage() && m.metadata["next-cursor"] != "" {
		parts = append(parts, "n next page")
	}
	if m.status != "bookmarks" && m.bookmarkStore != nil && m.bookmarkStore.Has(m.currentURL) {
		parts = append(parts, "★")
	}
	if m.fromCache {
		parts = append(parts, "(cached)")
	}
	if v, ok := m.metadata["version"]; ok {
		parts = append(parts, "v"+v)
	}
	if mod, ok := m.metadata["modified"]; ok {
		parts = append(parts, mod)
	}
	scroll := fmt.Sprintf("%d%%", int(m.viewport.ScrollPercent()*100))
	parts = append(parts, scroll)
	if strings.HasPrefix(m.currentURL, "mark://") && m.width >= 74 {
		parts = append(parts, "e files", "/ search", "? help")
	}

	if m.status != protocol.StatusOK && m.status != "bookmarks" {
		style = style.Foreground(lipgloss.Color("11"))
	}
	// Status and metadata are the server's words: revealed like a body.
	return style.MaxHeight(1).Render(hiddentext.Reveal(strings.Join(parts, "  ")))
}

// originHost returns the dial host of a user-entered URL, or "" when it does not parse.
func originHost(raw string) string {
	host, err := links.DialHost(raw)
	if err != nil {
		return ""
	}
	return host
}

// documentFetcher is the one verb the document view needs.
type documentFetcher interface {
	Fetch(ctx context.Context, r fetch.FetchRequest) (fetch.Result, error)
}

// startFetch supersedes the fetch in flight and returns the command for raw.
func (m *model) startFetch(raw string) tea.Cmd {
	return m.startPage(pageRequest{address: raw})
}

func (m *model) startPage(page pageRequest) tea.Cmd {
	m.closePanel()
	m.cancelFetch()
	m.clearLinks()
	m.loading, m.pendingRender, m.err = true, false, nil
	m.focus = focusViewport
	m.addressBar.Blur()
	ctx, cancel := context.WithCancel(context.Background())
	m.fetchCancel = cancel
	m.pendingPage = page
	return m.doFetch(ctx, page)
}

// cancelFetch ends the fetch in flight and makes its result read as stale.
func (m *model) cancelFetch() {
	m.releaseFetch()
	m.fetchSeq++
}

// releaseFetch frees the context of a fetch that finished or is unwanted.
func (m *model) releaseFetch() {
	m.initFetch = nil
	m.pendingPage = pageRequest{}
	if m.fetchCancel != nil {
		m.fetchCancel()
		m.fetchCancel = nil
	}
}

func (m model) doFetch(ctx context.Context, nav pageRequest) tea.Cmd {
	seq, reader := m.fetchSeq, m.reader()
	return func() tea.Msg {
		page := reader.load(ctx, nav)
		if strings.HasPrefix(nav.address, "/") {
			page.scope = reader.scope
		}
		page.seq = seq
		return page
	}
}

func (m *model) renderMarkdown(body string) (string, error) {
	wrapWidth := m.wrapWidth()
	if m.renderer == nil || m.rendererWidth != wrapWidth {
		r, err := glamour.NewTermRenderer(
			glamour.WithStandardStyle(m.styleName),
			glamour.WithWordWrap(wrapWidth),
		)
		if err != nil {
			return "", err
		}
		m.renderer = r
		m.rendererWidth = wrapWidth
	}
	// Stored versions may predate the server's hidden-text gate.
	return m.renderer.Render(hiddentext.Reveal(body))
}

func (m *model) showError() {
	m.viewport.SetContent(lipgloss.Wrap(errorView(m.err), max(1, m.viewport.Width()), ""))
	m.viewport.SetXOffset(0)
	m.viewport.GotoTop()
}

func errorView(err error) string {
	message := hiddentext.Reveal(fmt.Sprintf("\n  Error: %s\n", err.Error()))
	if listing, ok := errors.AsType[*directoryPreviewError](err); ok {
		message += "\n  Incomplete directory preview\n\n" + listing.preview
	}
	return message
}

// detectStyle probes the terminal background and returns "dark" or "light".
// Must be called before Bubbletea starts, since Bubbletea takes over stdin.
func detectStyle() string {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return "dark"
	}
	if lipgloss.HasDarkBackground(os.Stdin, os.Stdout) {
		return "dark"
	}
	return "light"
}

func startupSystem(explicit *string, restore bool) *string {
	if explicit != nil || restore {
		return explicit
	}
	if selected := os.Getenv(knowledge.SystemEnv); selected != "" {
		return &selected
	}
	return nil
}

func main() {
	var broker *string
	restore := flag.Bool("restore", false, "restore explicitly saved tabs for this login or direct browsing")
	home := flag.Bool("home", false, "start at home, ignoring the default Knowledge system")
	flag.Func("knowledge", "Knowledge slug or HTTPS broker (env: DEMARKUS_KNOWLEDGE_SYSTEM)", func(raw string) error {
		broker = &raw
		return nil
	})
	insecure := flag.Bool("insecure", false, "skip TLS certificate verification")
	style := flag.String("style", "auto", "color style: dark, light, or auto")
	externalLinks := flag.String("external-links", strings.Join(launcher.DefaultAllowlist, ","),
		"comma-separated URL schemes to open in the system handler; empty string disables")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: demarkus-tui [options] [mark://host/path]")
		fmt.Fprintln(os.Stderr, "       demarkus-tui -knowledge SYSTEM [worlds | /query | mark://world/path]")
		fmt.Fprintln(os.Stderr, "Sign in first with demarkus knowledge login SYSTEM.")
		flag.PrintDefaults()
	}
	flag.Parse()

	styleName := *style
	if styleName == "auto" {
		styleName = detectStyle()
	}
	switch styleName {
	case "dark", "light":
	default:
		fmt.Fprintf(os.Stderr, "invalid style %q: must be dark, light, or auto\n", styleName)
		os.Exit(1)
	}

	externalSchemes, err := launcher.ParseSchemes(*externalLinks)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid -external-links value: %v\n", err)
		os.Exit(1)
	}

	if flag.NArg() > 1 || (*restore && flag.NArg() > 0) || (*home && (flag.NArg() > 0 || *restore)) {
		flag.Usage()
		os.Exit(2)
	}
	d := destination{address: flag.Arg(0), restore: *restore}
	if broker := startupSystem(broker, *restore); broker != nil && !*home {
		if *insecure {
			fmt.Fprintln(os.Stderr, "-insecure cannot be used with Knowledge")
			os.Exit(2)
		}
		system, err := knowledge.Resolve(*broker)
		if err != nil {
			fmt.Fprintln(os.Stderr, hiddentext.Reveal(err.Error()))
			os.Exit(2)
		}
		d.system = system.Origin()
	}
	opts := browserOptions{style: styleName, external: externalSchemes, insecure: *insecure}
	if err := opts.launch(d); err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", hiddentext.Reveal(err.Error()))
		os.Exit(1)
	}
}
