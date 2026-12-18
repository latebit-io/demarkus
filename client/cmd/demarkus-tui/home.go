package main

import (
	"errors"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
)

type homeModel struct {
	items                []destination
	index, width, height int
	editing              bool
	address              textinput.Model
	warning              string
	chosen               *destination
}

func newHome(previous error) homeModel {
	list, err := homeSources()
	input := textinput.New()
	input.Placeholder = "mark://host/path"
	input.Prompt = " "
	h := homeModel{items: list, address: input}
	if err := errors.Join(previous, err); err != nil {
		h.warning = err.Error()
	}
	return h
}

func (h homeModel) Init() tea.Cmd { return nil }

func (h homeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch key := msg.(type) {
	case tea.WindowSizeMsg:
		h.width, h.height = key.Width, key.Height
		h.address.SetWidth(max(1, h.width-6))
		return h, nil
	case tea.KeyPressMsg:
		if key.String() == "ctrl+c" {
			return h, tea.Quit
		}
		if !h.editing {
			return h.key(key.String())
		}
		switch key.Code {
		case tea.KeyEscape:
			h.editing = false
			h.address.Blur()
			return h, nil
		case tea.KeyEnter:
			raw := strings.TrimSpace(h.address.Value())
			if _, err := knowledge.DirectURL(raw); err != nil {
				h.warning = err.Error()
				return h, nil
			}
			h.chosen = &destination{address: raw}
			return h, tea.Quit
		}
	}
	if h.editing {
		var cmd tea.Cmd
		h.address, cmd = h.address.Update(msg)
		return h, cmd
	}
	return h, nil
}

func (h homeModel) key(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "esc":
		return h, tea.Quit
	case "up", "k", "shift+tab":
		h.index = max(0, h.index-1)
	case "down", "j", "tab":
		h.index = max(0, min(len(h.items)-1, h.index+1))
	case "enter", "s":
		if len(h.items) > 0 {
			d := h.items[h.index]
			if key == "s" {
				if d.system == "" {
					return h, nil
				}
				d.restore = true
			}
			h.chosen = &d
			return h, tea.Quit
		}
		fallthrough
	case "f":
		h.editing = true
		h.address.Focus()
		return h, textinput.Blink
	}
	return h, nil
}

func (h homeModel) View() tea.View {
	w := max(1, h.width-4)
	highlight := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	muted := lipgloss.NewStyle().Faint(true)
	warnings := strings.Split(h.warning, "\n")
	lines := []string{"", highlight.Render("  Demarkus   /   Home"), ""}
	switch {
	case h.editing:
		lines = append(lines, "  Open a Soul", " "+h.address.View())
	case len(h.items) == 0:
		lines = append(lines, "  Press f to open a mark:// address.", "  Join a Knowledge system or a Soul to see it here.")
	default:
		count := max(1, (h.height-6-len(warnings))/2)
		start := max(0, min(len(h.items)-count, h.index-count/2))
		for i := start; i < min(start+count, len(h.items)); i++ {
			d := h.items[i]
			name, addr := d.label, d.address
			if d.system != "" {
				addr = d.system
			}
			if d.insecure {
				name += " · self-signed"
			}
			name = truncateCells(singleLine(name), max(1, w-2))
			if i == h.index {
				name = highlight.Render("› " + name)
			} else {
				name = "  " + name
			}
			lines = append(lines, "  "+name, muted.Render("    "+truncateCells(singleLine(addr), w)))
		}
	}
	lines = append(lines, "")
	for _, warning := range warnings {
		lines = append(lines, "  "+truncateCells(singleLine(warning), w))
	}
	hint := "↑↓ select   Enter open   f address   s restore Knowledge tabs   q quit"
	if h.editing {
		hint = "Enter open   Esc cancel"
	}
	lines = append(lines, muted.Render("  "+truncateCells(hint, w)))
	v := tea.NewView(lipgloss.NewStyle().MaxWidth(max(1, h.width)).MaxHeight(max(1, h.height)).Render(strings.Join(lines, "\n")))
	v.AltScreen = true
	return v
}

type browserOptions struct {
	style    string
	external []string
	insecure bool
}

func (o browserOptions) launch(d destination) error {
	home := d.system == "" && d.address == "" && !d.restore
	var warning error
	for {
		if home {
			menu := newHome(warning)
			result, err := tea.NewProgram(menu).Run()
			if err != nil {
				return err
			}
			chosen := result.(homeModel).chosen
			if chosen == nil {
				return nil
			}
			d = *chosen
		}
		back, err := o.open(d)
		if err != nil && home {
			warning = err
			continue
		}
		if err != nil || !back {
			return err
		}
		home, warning = true, nil
	}
}

func (o browserOptions) open(d destination) (back bool, err error) {
	source := browserSource{restored: d.restore, insecure: o.insecure, noEnv: d.label != ""}
	if d.system != "" {
		system, resolveErr := knowledge.Resolve(d.system)
		if resolveErr != nil {
			return false, resolveErr
		}
		reader := system.NewReader()
		defer func() { err = errors.Join(err, reader.Close()) }()
		source.system = reader
		if d.restore {
			source.login, err = knowledge.RequireLogin(reader)
			if err != nil {
				return false, err
			}
		}
	}
	var saved savedTabs
	if d.restore {
		saved, err = loadTabs(source.system, source.login)
		if err != nil {
			return false, err
		}
		d.address = saved.URLs[saved.Active]
	}
	if source.system == nil {
		source.accounts, err = d.accounts(saved.URLs)
		if err != nil {
			return false, err
		}
		source.direct = fetch.NewClient(source.accounts.options(o.insecure))
		defer source.direct.Close()
	}
	m := initialModel(d.address, source, o.style, o.external)
	if d.restore {
		m.restoreTabs(saved)
	}
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return false, err
	}
	return final.(model).goHome, nil
}
