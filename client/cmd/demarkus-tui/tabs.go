package main

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/links"
)

const (
	maxTabs   = 12
	maxRecent = 25
)

type browserTab struct {
	history       []historyEntry
	index, scroll int
	pending       pageRequest
}

func (t browserTab) address() string {
	if t.pending.address != "" {
		return t.pending.address
	}
	if t.index >= 0 && t.index < len(t.history) {
		return t.history[t.index].url
	}
	return ""
}

func (m model) currentTab() browserTab {
	return browserTab{history: m.history, index: m.histIdx, scroll: m.viewport.YOffset(), pending: m.pendingPage}
}

func (m *model) remember(raw string) {
	raw = saveAddress(raw)
	if raw == "" {
		return
	}
	old := slices.Index(m.recent, raw)
	if old >= 0 {
		m.recent = slices.Delete(m.recent, old, old+1)
	}
	if len(m.recent) >= maxRecent {
		m.recent = slices.Delete(m.recent, maxRecent-1, len(m.recent))
	}
	m.recent = slices.Insert(m.recent, 0, raw)
}

func (m *model) clearPage() {
	m.cancelFetch()
	m.closeGraph()
	m.closePanel()
	m.leaveDocument()
	m.loading, m.showHelp, m.pendingRender, m.fromCache = false, false, false, false
	m.currentURL, m.rawBody, m.status, m.metadata, m.err = "", "", "", nil, nil
	m.history, m.histIdx = nil, -1
	m.addressBar.Blur()
	m.addressBar.SetValue("")
	m.focus = focusViewport
	if m.ready {
		m.viewport.SetContent("")
		m.viewport.GotoTop()
	}
}

func (m model) activateTab(idx int) (tea.Model, tea.Cmd) {
	m.clearPage()
	tab := m.tabs[idx]
	m.activeTab = idx
	m.tabs[idx] = browserTab{}
	if len(tab.history) > 0 {
		m.history, m.histIdx = tab.history, tab.index
		m.restoreHistory()
		if m.err != nil {
			return m, nil
		}
		if m.ready {
			m.viewport.SetYOffset(tab.scroll)
		}
	}
	if tab.pending.address != "" {
		return m.navigate(tab.pending)
	}
	if len(tab.history) > 0 {
		return m, nil
	}
	m.focusAddress()
	return m, textinput.Blink
}

func (m model) newTab(target string) (tea.Model, tea.Cmd) {
	if len(m.tabs) >= maxTabs {
		m.bookmarkMsg = "Close a tab first with Ctrl+W"
		return m.startBookmarkMsgClear()
	}
	if target != "" && isExternalURL(target) {
		return m.openExternal(target)
	}
	if len(m.tabs) == 0 {
		m.tabs = []browserTab{{}}
	}
	m.tabs[m.activeTab] = m.currentTab()
	tab := browserTab{pending: pageRequest{address: target}}
	if target == "" && m.histIdx >= 0 {
		tab.history = []historyEntry{m.history[m.histIdx]}
		tab.scroll = m.viewport.YOffset()
	}
	m.tabs = append(m.tabs, tab)
	return m.activateTab(len(m.tabs) - 1)
}

func (m model) tabKey(key string) (tea.Model, tea.Cmd) {
	if !m.checkLogin(m.loginID) {
		return m, nil
	}
	switch key {
	case "ctrl+s":
		m.bookmarkMsg = ""
		m.saveErr = m.saveSession()
		if m.saveErr == nil {
			m.bookmarkMsg = "Saved tab addresses · use -restore to reopen"
		}
		return m.startBookmarkMsgClear()
	case "ctrl+t":
		return m.newTab("")
	}
	if len(m.tabs) < 2 {
		return m, nil
	}
	if key == "ctrl+w" {
		m.tabs = slices.Delete(m.tabs, m.activeTab, m.activeTab+1)
		return m.activateTab(min(m.activeTab, len(m.tabs)-1))
	}
	m.tabs[m.activeTab] = m.currentTab()
	step := 1
	if key == "ctrl+p" {
		step = -1
	}
	return m.activateTab((m.activeTab + step + len(m.tabs)) % len(m.tabs))
}

func (m model) divider() string {
	if len(m.tabs) <= 1 {
		return strings.Repeat("─", m.width)
	}
	var b strings.Builder
	fmt.Fprintf(&b, " Tab %d/%d ", m.activeTab+1, len(m.tabs))
	for i, tab := range m.tabs {
		if i == m.activeTab {
			tab = m.currentTab()
		}
		name := strings.TrimPrefix(tab.address(), "mark://")
		if name == "" {
			name = "New"
		}
		label := " " + truncateCells(singleLine(name), 24) + " "
		if i == m.activeTab {
			label = lipgloss.NewStyle().Reverse(true).Render(label)
		}
		b.WriteString(label)
	}
	return lipgloss.NewStyle().Width(m.width).MaxHeight(1).Render(b.String())
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func (m model) cliCommand(raw string) string {
	if m.system != nil {
		return "demarkus -knowledge " + shellQuote(m.system.Origin()) + " " + shellQuote(raw)
	}
	cmd := "DEMARKUS_KNOWLEDGE_SYSTEM= "
	host := originHost(raw)
	account := m.accounts[host]
	if m.authOrigin == "" || host != m.authOrigin || account.token != "" {
		cmd += "DEMARKUS_AUTH= "
	}
	cmd += "demarkus "
	if m.insecure || account.insecure {
		cmd += "-insecure "
	}
	if account.tokenFile != "" {
		cmd += "-auth-file " + shellQuote(account.tokenFile) + " "
	}
	return cmd + shellQuote(raw)
}

func (m model) copyAddress(command bool) (tea.Model, tea.Cmd) {
	raw := m.currentURL
	if _, err := knowledge.DirectURL(raw); err != nil {
		return m, nil
	}
	if command {
		raw = m.cliCommand(raw)
	}
	m.bookmarkMsg = "Sent to terminal clipboard"
	notice := m.clearNoticeLater()
	return m, tea.Batch(tea.SetClipboard(raw), notice)
}

func (m model) quit() (tea.Model, tea.Cmd) {
	m.cancelPanel()
	m.cancelFetch()
	m.cancelCrawl()
	m.flushGraphStore()
	return m, tea.Quit
}

func saveAddress(raw string) string {
	if _, err := knowledge.DirectURL(raw); err != nil {
		return ""
	}
	return strings.Clone(links.CanonicalURL(raw))
}
