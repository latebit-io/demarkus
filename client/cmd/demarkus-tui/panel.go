package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/protocol/links"
)

func (m *model) cancelPanel() {
	if m.panelCancel != nil {
		m.panelCancel()
		m.panelCancel = nil
	}
	m.panelSeq++
}

func (m *model) setPanel(p panel) {
	m.cancelPanel()
	m.panel = p
	m.diffView = viewport.Model{}
	m.resizePanel()
	if m.ready && m.viewport.Width() != m.documentWidth() {
		m.hoverIdx = -1
		m.viewport.SetWidth(m.documentWidth())
		m.rewrapContent()
	}
}

func (m *model) closePanel() {
	if m.panel.kind != "" {
		m.setPanel(panel{})
	}
}

func (m *model) startPanel(req panelRequest) tea.Cmd {
	m.setPanel(panel{kind: req.kind, target: req.target, pending: true, selected: -1})
	ctx, cancel := context.WithCancel(context.Background())
	m.panelCancel = cancel
	seq, r := m.panelSeq, m.reader()
	return func() tea.Msg {
		if req.kind == searchPanel {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(350 * time.Millisecond):
			}
		}
		data, err := r.loadPanel(ctx, req)
		return panelResult{seq: seq, data: data, err: err}
	}
}

func (m model) handlePanelResult(res panelResult) (tea.Model, tea.Cmd) {
	if res.seq != m.panelSeq || !m.panel.pending || !m.checkLogin(m.loginID) {
		return m, nil
	}
	if errors.Is(res.err, knowledge.ErrLoginChanged) {
		m.fetchFailed(res.err)
		return m, nil
	}
	if res.err != nil {
		m.setPanel(panel{kind: m.panel.kind, note: res.err.Error(), selected: -1})
	} else {
		m.setPanel(res.data)
	}
	return m, nil
}

func (m model) updateInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	before := m.addressBar.Value()
	var cmd tea.Cmd
	m.addressBar, cmd = m.addressBar.Update(msg)
	value := m.addressBar.Value()
	if before == value {
		return m, cmd
	}
	query, search := strings.CutPrefix(value, "/")
	query = strings.TrimSpace(query)
	if !search || query == "" || (m.system != nil && m.loginID == "") {
		m.closePanel()
		return m, cmd
	}
	preview := m.startPanel(panelRequest{kind: searchPanel, target: query})
	return m, tea.Batch(cmd, preview)
}

func (m model) panelAction(key string) (tea.Model, tea.Cmd) {
	var req panelRequest
	switch key {
	case "u":
		p := panel{kind: recentPanel}
		for _, raw := range m.recent {
			p.items = append(p.items, panelItem{url: raw, label: strings.TrimPrefix(raw, "mark://")})
		}
		m.setPanel(p)
		return m, nil
	case "e":
		dir, err := m.directoryRequest()
		if err != nil {
			m.setPanel(panel{kind: filesPanel, note: err.Error()})
			return m, nil
		}
		req = panelRequest{kind: filesPanel, target: strings.TrimPrefix(dir.address, listPrefix), parent: dir.parent}
	case "R":
		m.showRelated("")
		return m, nil
	case "v", "D":
		raw, err := links.ResolutionBase(m.currentURL, m.metadata, m.kind == knowledge.Directory)
		if err != nil {
			m.setPanel(panel{kind: versionsPanel, note: err.Error()})
			return m, nil
		}
		req = panelRequest{kind: versionsPanel, target: raw, unresolved: m.kind == knowledge.Unresolved}
		if v, err := strconv.Atoi(m.metadata["version"]); err == nil && v > 0 {
			req.version = v
		}
		if key == "D" {
			req.kind = diffPanel
		}
	}
	cmd := m.startPanel(req)
	return m, cmd
}

func (m *model) showRelated(cursor string) {
	p, err := m.related(cursor)
	if err != nil {
		p = panel{kind: relatedPanel, note: err.Error()}
	}
	m.setPanel(p)
}

func (p *panel) move(step int) {
	if n := len(p.items); n > 0 {
		p.selected = max(-1, min(n-1, p.selected+step))
		if p.kind != searchPanel {
			p.selected = max(0, p.selected)
		}
	}
}

func (p *panel) item() panelItem {
	if p.selected < 0 || p.selected >= len(p.items) {
		return panelItem{}
	}
	return p.items[p.selected]
}

func (m model) openPanelItem() (tea.Model, tea.Cmd) {
	item := m.panel.item()
	if item.url == "" {
		return m, nil
	}
	m.closePanel()
	m.addressBar.Blur()
	m.focus = focusViewport
	return m.followLink(item.url)
}

func (m model) panelKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "esc" || key == "q" || key == m.panel.toggle() {
		m.closePanel()
		return m, nil
	}
	if m.panel.kind == diffPanel {
		var cmd tea.Cmd
		m.diffView, cmd = m.diffView.Update(msg)
		return m, cmd
	}
	p := &m.panel
	switch key {
	case "down", "j", "tab":
		p.move(1)
	case "up", "k", "shift+tab":
		p.move(-1)
	case "pgdown":
		p.move(m.panelPageSize())
	case "pgup":
		p.move(-m.panelPageSize())
	case "g", "home":
		p.selected = 0
	case "G", "end":
		p.selected = len(p.items) - 1
	case "enter":
		return m.openPanelItem()
	default:
		return m.panelNavigate(key)
	}
	return m, nil
}

func (m model) panelNavigate(key string) (tea.Model, tea.Cmd) {
	p := &m.panel
	selected := p.item()
	var req panelRequest
	switch key {
	case "right", "l":
		if p.kind == filesPanel && selected.dir {
			req = panelRequest{kind: filesPanel, target: selected.url}
		}
	case "left", "h":
		if p.kind == filesPanel && p.target != "" {
			parent := links.Resolve(p.target, "../")
			if parent != p.target {
				req = panelRequest{kind: filesPanel, target: parent}
			}
		}
	case "n", "]":
		if p.next != "" {
			if p.kind == relatedPanel {
				m.showRelated(p.next)
				return m, nil
			}
			req = panelRequest{kind: filesPanel, target: p.target, cursor: p.next, after: p.after}
		}
	case "D":
		if p.kind == versionsPanel && selected.version > 0 {
			req = panelRequest{kind: diffPanel, target: p.target, version: selected.version}
		}
	}
	if req.kind != "" {
		cmd := m.startPanel(req)
		return m, cmd
	}
	return m, nil
}
