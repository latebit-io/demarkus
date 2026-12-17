package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/listing"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

type knowledgeReader interface {
	Read(context.Context, knowledge.Request) (string, error)
	Origin() string
	LoginID() (string, error)
}

const knowledgeHelp = `
  Knowledge

  w               Browse worlds
  /               Search all worlds, then press Enter
  f               Edit address or search
  n               Next directory page
  Tab / Enter     Select / open link
  [ / ]           Back / forward
  j / k           Scroll down / up
  g / G           Top / bottom
  Esc             Cancel input or return from an error
  q / Ctrl+C      Quit
`

func (m model) knowledgeKey(key string) (tea.Model, tea.Cmd, bool) {
	switch key {
	case "n":
		if cursor := m.metadata["next-cursor"]; cursor != "" && !m.loading && knowledgeRequest(m.currentURL, cursor).Action == "list" {
			m.loading = true
			cmd := m.startPage(m.currentURL, cursor)
			return m, cmd, true
		}
		return m, nil, true
	case "w":
		next, cmd := m.followLink("worlds")
		return next, cmd, true
	case "/":
		m.focusAddress()
		m.addressBar.SetValue("/")
		m.addressBar.CursorEnd()
		return m, textinput.Blink, true
	case "b", "B", "d", "r":
		m.bookmarkMsg = "Local bookmarks and graphs are unavailable in Knowledge"
		next, cmd := m.startBookmarkMsgClear()
		return next, cmd, true
	}
	return m, nil, false
}

func knowledgeRequest(raw, cursor string) knowledge.Request {
	switch {
	case raw == "worlds":
		return knowledge.Request{Action: "worlds"}
	case strings.HasPrefix(raw, "/"):
		return knowledge.Request{Action: "search", Target: strings.TrimSpace(raw[1:])}
	case strings.HasSuffix(raw, "/") || (strings.HasPrefix(raw, "mark://") && !strings.ContainsAny(strings.TrimPrefix(raw, "mark://"), "/?#")):
		return knowledge.Request{Action: "list", Target: raw, Cursor: cursor}
	default:
		return knowledge.Request{Action: "fetch", Target: raw}
	}
}

func knowledgePage(ctx context.Context, system knowledgeReader, req knowledge.Request) (fetch.Result, string, error) {
	if req.LoginID == "" {
		id, err := system.LoginID()
		if err != nil {
			return fetch.Result{}, "", err
		}
		if id == "" {
			return fetch.Result{}, "", fmt.Errorf("no usable session, run demarkus knowledge login %s", system.Origin())
		}
		req.LoginID = id
	}
	text, err := system.Read(ctx, req)
	if err != nil {
		return fetch.Result{}, "", err
	}
	resp := protocol.Response{Status: protocol.StatusOK, Body: text}
	if req.Action != "fetch" {
		header, body, _ := strings.Cut(text, "\n\n")
		meta := map[string]string{}
		for line := range strings.Lines(strings.Clone(header)) {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
			if ok {
				meta[k] = v
			}
		}
		resp.Status, resp.Metadata, resp.Body = meta["status"], meta, body
		switch req.Action {
		case "worlds":
			resp.Body, err = worldLinks(system.Origin(), body, meta["count"])
		case "search":
			resp.Body, err = searchLinks(body, meta["matches"])
		case "list":
			resp.Body, err = directoryLinks(req, resp)
		}
	}
	return fetch.Result{Response: resp}, req.LoginID, err
}

func (m *model) checkHistoryLogin() bool {
	if m.system == nil || m.loginID == "" {
		return true
	}
	current, err := m.system.LoginID()
	if err == nil && current == m.loginID {
		return true
	}
	if err == nil {
		err = knowledge.ErrLoginChanged
	}
	m.cancelFetch()
	m.loading = false
	m.fetchFailed(err)
	return false
}

func worldLinks(origin, body, count string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "# Knowledge\n\n%s\n\n", render.Escape(origin))
	n := 0
	for line := range strings.Lines(body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || len(cells) != 4 || (cells[3] != "yes" && cells[3] != "no") {
			continue
		}
		name := cells[0]
		if name == "" || strings.ContainsAny(name, " /?#@:<>()[]\\\t") {
			return "", errors.New("invalid Knowledge world name")
		}
		access := "read only"
		if cells[3] == "yes" {
			access = "writable"
		}
		fmt.Fprintf(&b, "- [%s](mark://%s/) · [index](mark://%s/index.md) · %s\n", render.Escape(name), name, name, access)
		n++
	}
	if strconv.Itoa(n) != count {
		return "", errors.New("unexpected Knowledge worlds table")
	}
	if n == 0 {
		b.WriteString("No readable worlds.\n")
	}
	return b.String(), nil
}

func searchLinks(body, count string) (string, error) {
	var b strings.Builder
	n := 0
	for line := range strings.Lines(body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || len(cells) < 4 {
			b.WriteString(line)
			continue
		}
		if !lookuptable.IsDataRow(cells) {
			continue
		}
		loc, anchor := lookuptable.SplitLocation(cells[0])
		u, err := url.Parse(loc)
		if err != nil || u.Scheme != "mark" || u.Hostname() == "" || strings.ContainsAny(loc+anchor, "<>\r\n") {
			return "", errors.New("invalid Knowledge search result")
		}
		u.Fragment = anchor
		title := cells[2]
		if title == "" {
			title = cells[0]
		}
		fmt.Fprintf(&b, "- [%s](<%s>)\n", title, u.String())
		n++
	}
	if strconv.Itoa(n) != count {
		return "", errors.New("unexpected Knowledge search table")
	}
	if n == 0 {
		b.WriteString("\nNo matches.\n")
	}
	return b.String(), nil
}

func directoryLinks(req knowledge.Request, resp protocol.Response) (string, error) {
	u, err := url.Parse(req.Target)
	if err != nil {
		return "", err
	}
	dir := u.Path
	if dir == "" {
		dir = "/"
	}
	page, err := listing.ParsePage(dir, resp, "")
	if err != nil {
		return "", err
	}
	if len(page.Invalid) > 0 {
		return "", errors.New("invalid Knowledge directory entry")
	}
	if !page.Complete && page.NextCursor == req.Cursor {
		return "", errors.New("invalid Knowledge directory cursor")
	}
	var b strings.Builder
	b.WriteString(render.IndexHeading(dir))
	for _, entry := range page.Entries {
		name := entry.Name
		dest := url.URL{Scheme: "mark", Host: u.Host, Path: entry.Path}
		if entry.IsDir {
			name += "/"
			dest.Path += "/"
		}
		fmt.Fprintf(&b, "- [%s](<%s>)\n", render.Escape(name), dest.String())
	}
	if !page.Complete {
		b.WriteString("\nPress n for the next page.\n")
	}
	return b.String(), nil
}
