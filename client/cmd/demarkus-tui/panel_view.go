package main

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
)

func (p panel) toggle() string {
	switch p.kind {
	case filesPanel:
		return "e"
	case versionsPanel:
		return "v"
	case diffPanel:
		return "D"
	case recentPanel:
		return "u"
	case relatedPanel:
		return "R"
	default:
		return ""
	}
}

func (p panel) hints() string {
	switch p.kind {
	case filesPanel:
		return "↑↓ select  ← parent  → expand  Enter open  n next  Esc close"
	case versionsPanel:
		return "↑↓ select  Enter open  D compare with previous  Esc close"
	case diffPanel:
		return "j/k scroll  Esc close"
	case searchPanel:
		return "↑↓ preview  Enter search or open  Esc cancel"
	case relatedPanel:
		return "← incoming  → outgoing  ↑↓ select  Enter open  n next  Esc close"
	default:
		return "↑↓ select  Enter open  Esc close"
	}
}

func (m model) panelWidth() int {
	if m.panel.kind == "" {
		return 0
	}
	if m.panel.kind == diffPanel || m.width < 74 {
		return m.width
	}
	if m.panel.kind == searchPanel {
		return min(60, m.width/2)
	}
	return min(48, max(32, m.width/3))
}

func (m model) documentWidth() int {
	w := m.panelWidth()
	if w == m.width {
		return m.width
	}
	return max(1, m.width-w)
}

func (m model) wrapWidth() int { return max(1, m.documentWidth()-4) }

func (m *model) resizePanel() {
	if m.panel.diff == "" || !m.ready {
		return
	}
	prev := m.diffView.YOffset()
	m.diffView = viewport.New(viewport.WithWidth(max(1, m.width)), viewport.WithHeight(max(1, m.viewport.Height()-1)))
	m.diffView.SetContent(renderDiff(m.panel.diff, max(m.width-2, 1)))
	m.diffView.SetYOffset(prev)
}

func renderDiff(body string, width int) string {
	var b strings.Builder
	for row := range strings.Lines(hiddentext.Reveal(body)) {
		line := strings.TrimSuffix(row, "\n")
		style := lipgloss.NewStyle()
		switch {
		case strings.HasPrefix(line, "+"):
			style = style.Foreground(lipgloss.Color("10"))
		case strings.HasPrefix(line, "-"):
			style = style.Foreground(lipgloss.Color("9"))
		case strings.HasPrefix(line, "@@"):
			style = style.Foreground(lipgloss.Color("14"))
		}
		b.WriteString(style.Render(lipgloss.Wrap(line, width, "")))
		b.WriteByte('\n')
	}
	return b.String()
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(hiddentext.Reveal(s)), " ")
}

func (p panel) itemHeight() int {
	switch p.kind {
	case searchPanel:
		return 3
	case relatedPanel:
		return 2
	default:
		return 1
	}
}

func (m model) panelPageSize() int {
	return max(1, (m.viewport.Height()-2)/m.panel.itemHeight())
}

func (m model) firstPanelRow() int {
	size := m.panelPageSize()
	return max(0, min(len(m.panel.items)-size, m.panel.selected-size/2))
}

func (m model) panelView() string {
	p := m.panel
	w, h := max(1, m.panelWidth()-2), m.viewport.Height()
	header := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	dim := lipgloss.NewStyle().Faint(true)
	label := " " + string(p.kind)
	if p.selected >= 0 && len(p.items) > 0 {
		label += fmt.Sprintf("   %d/%d", p.selected+1, len(p.items))
	}
	if p.next != "" {
		label += "   n next"
	}
	if p.diff != "" {
		return header.Render(truncateCells(label+"   "+p.note, w)) + "\n" + m.diffView.View()
	}
	rows := []string{header.Render(truncateCells(label, w))}
	subtitle := strings.TrimPrefix(p.target, "mark://")
	switch {
	case p.pending:
		subtitle = "Loading…"
	case p.note != "":
		subtitle = p.note
	case len(p.items) == 0:
		subtitle = "No entries"
	}
	if len(p.items) == 0 {
		rows = append(rows, lipgloss.Wrap(singleLine(subtitle), w, ""))
	} else {
		rows = append(rows, dim.Render(truncateCells(" "+singleLine(subtitle), w)))
		first := m.firstPanelRow()
		for i := first; i < min(first+m.panelPageSize(), len(p.items)); i++ {
			rows = append(rows, p.itemView(i, w)...)
		}
	}
	layout := lipgloss.NewStyle().Width(w + 1).PaddingLeft(1).Height(h).MaxHeight(h).MaxWidth(w + 1)
	if m.panelWidth() < m.width {
		layout = layout.BorderRight(true).BorderStyle(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("8")).MaxWidth(w + 2)
	}
	return layout.Render(strings.Join(rows, "\n"))
}

func (p panel) itemView(i, w int) []string {
	item := p.items[i]
	title := singleLine(item.label)
	if item.dir {
		title = "▸ " + title
	}
	title = truncateCells(title, max(1, w-2))
	if i == p.selected {
		title = lipgloss.NewStyle().Bold(true).Reverse(true).Render("› " + title)
	} else {
		title = "  " + title
	}
	rows := []string{title}
	if p.itemHeight() == 1 {
		return rows
	}
	dim := lipgloss.NewStyle().Faint(true)
	if p.kind == searchPanel {
		where := strings.TrimPrefix(item.url, "mark://")
		rows = append(rows, dim.Render(truncateCells("  "+where, w)))
	}
	return append(rows, dim.Render(truncateCells("  "+singleLine(item.detail), w)))
}

func (m model) documentView() string {
	if m.panel.kind == "" {
		return m.viewport.View()
	}
	side := m.panelView()
	if m.panelWidth() == m.width {
		return side
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, side, m.viewport.View())
}

func (m model) panelClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || msg.Y < 4 || msg.Y >= m.height-1 {
		return m, nil
	}
	idx := m.firstPanelRow() + (msg.Y-4)/m.panel.itemHeight()
	if idx >= len(m.panel.items) || idx >= m.firstPanelRow()+m.panelPageSize() {
		return m, nil
	}
	m.panel.selected = idx
	return m.openPanelItem()
}
