package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/listing"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/contentcheck"
	"github.com/latebit-io/demarkus/protocol/docframe"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/render"
)

const knowledgeHelp = "  Knowledge  ·  w worlds  ·  / search all readable worlds\n\n"

const listPrefix = "list "

func (m *model) knowledgeWarnings() string {
	if !strings.HasPrefix(m.currentURL, "mark://") {
		return ""
	}
	var flags string
	if warning := m.metadata[contentcheck.WarningKey]; warning != "" {
		flags = contentcheck.WarningKey + ": " + hiddentext.Reveal(warning) + "\n"
	}
	if protocol.ClassifierFlagged(m.metadata) {
		flags += docframe.Flags("", m.metadata)
	}
	if m.listWarning != "" {
		flags += m.listWarning + "\n"
	}
	if flags == "" {
		return ""
	}
	return lipgloss.Wrap(flags, m.wrapWidth(), "")
}

func (m model) knowledgeKey(key string) (tea.Model, tea.Cmd, bool) {
	switch key {
	case "l":
		if !m.loading && strings.HasPrefix(strings.TrimPrefix(m.currentURL, listPrefix), "mark://") {
			req, err := m.directoryRequest()
			if err != nil {
				m.fetchFailed(err)
				return m, nil, true
			}
			next, cmd := m.navigate(req)
			return next, cmd, true
		}
		return m, nil, true
	case "n":
		if cursor := m.metadata["next-cursor"]; cursor != "" && !m.loading && m.directoryPage() {
			next, cmd := m.navigate(pageRequest{address: m.currentURL, cursor: cursor})
			return next, cmd, true
		}
		return m, nil, true
	case "w":
		if m.system == nil {
			return m, nil, false
		}
		next, cmd := m.followLink("worlds")
		return next, cmd, true
	case "/":
		m.focusAddress()
		if m.focus != focusAddressBar {
			return m, nil, true
		}
		m.addressBar.SetValue("/")
		m.addressBar.CursorEnd()
		return m, textinput.Blink, true
	case "b", "B", "d", "r":
		if m.system != nil && m.loginID == "" {
			return m, nil, true
		}
		if key != "B" && (m.loading || !strings.HasPrefix(m.currentURL, "mark://")) {
			return m, nil, true
		}
	}
	return m, nil, false
}

func (m *model) clearLogin() {
	m.tabs, m.activeTab, m.recent = nil, 0, nil
	m.closePanel()
	m.history, m.histIdx = nil, -1
	m.rawBody, m.loginID = "", ""
	m.addressBar.SetValue("")
	m.bookmarkStore, m.bookmarkMsg, m.saveErr = nil, "", nil
	if m.graphDirty() {
		m.pendingGraphSaves = append(m.pendingGraphSaves, finishGraphSave(m.graphStore))
	}
	m.graphStore = nil
	m.graphGeneration, m.graphSavedGeneration = 0, 0
}

func (m model) directoryPage() bool {
	return strings.HasPrefix(m.currentURL, listPrefix) || knowledge.GeneratedDirectory(m.metadata)
}

func (r terminalReader) normalize(raw string) (string, error) {
	if r.system != nil {
		return knowledge.NormalizeURL(raw)
	}
	u, err := knowledge.DirectURL(raw)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

func fetchPage(ctx context.Context, reader terminalReader, req knowledge.Request, raw string) fetchResult {
	if req.Action == "fetch" {
		normalized, err := reader.normalize(req.Target)
		if err != nil {
			return fetchResult{err: err, loginID: req.LoginID, url: raw}
		}
		raw, req.Target = normalized, normalized
	}
	if reader.system != nil && req.LoginID == "" {
		id, err := knowledge.RequireLogin(reader.system)
		if err != nil {
			return fetchResult{err: err, url: raw}
		}
		req.LoginID = id
	}
	result, err := knowledge.Browse(ctx, reader, req)
	if err != nil {
		if result.Kind != knowledge.Unresolved || !canShowFetch(ctx, err) {
			return fetchResult{err: err, loginID: req.LoginID, url: raw}
		}
		return fetchResult{
			result: result.Result, readAt: result.ReadAt, kind: result.Kind, loginID: req.LoginID, url: raw,
			listWarning: "Relative links disabled\n" + singleLine(fmt.Sprintf("%.256s", err.Error())),
		}
	}
	var preview protocol.Response
	if req.Action == "fetch" && result.Response.Status == protocol.StatusOK && knowledge.IncompleteDirectory(result.Response) {
		req.Target, err = links.DirectoryBase(req.Target)
		if err != nil {
			return fetchResult{err: err, loginID: req.LoginID, url: raw}
		}
		req.Action = "list"
		preview = result.Response
		result.Result, err = reader.Page(ctx, req)
	}
	if err == nil {
		err = formatPage(reader, req, &result.Response)
	}
	if err != nil && preview.Status == protocol.StatusOK {
		if canShowFetch(ctx, err) {
			err = withDirectoryPreview(err, req.Target, preview)
		}
		return fetchResult{err: err, loginID: req.LoginID, url: raw}
	}
	page := fetchResult{result: result.Result, readAt: result.ReadAt, kind: result.Kind, err: err, loginID: req.LoginID, url: raw}
	if req.Action != "fetch" {
		return page
	}
	resp := result.Response
	negative := resp.Status == protocol.StatusNotFound || resp.Status == protocol.StatusArchived
	if negative || (err == nil && !strings.Contains(raw, "#") && resp.Metadata["current-version"] == "") {
		page.graphURL = links.CanonicalURL(raw)
	}
	return page
}

func canShowFetch(ctx context.Context, err error) bool {
	return ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, knowledge.ErrLoginChanged)
}

type directoryPreviewError struct {
	error
	preview string
}

func (e *directoryPreviewError) Unwrap() error { return e.error }

func withDirectoryPreview(cause error, base string, resp protocol.Response) error {
	dir, err := links.ParseMark(base)
	if err != nil {
		return errors.Join(cause, err)
	}
	entries, err := listing.ParsePreview(dir.Path, resp)
	if err != nil {
		return errors.Join(cause, err)
	}
	var b strings.Builder
	for _, entry := range entries {
		name := hiddentext.Reveal(entry.Name)
		if strings.ContainsAny(name, "\t\r\n") {
			name = strconv.Quote(name)
		}
		b.WriteString("  ")
		b.WriteString(name)
		if entry.IsDir {
			b.WriteByte('/')
		}
		b.WriteByte('\n')
	}
	return &directoryPreviewError{error: cause, preview: b.String()}
}

func knowledgeRequest(raw, cursor string) (knowledge.Request, error) {
	switch {
	case raw == "worlds":
		return knowledge.Request{Action: "worlds"}, nil
	case strings.HasPrefix(raw, "/"):
		return knowledge.Request{Action: "search", Match: protocol.MatchBody, Target: strings.TrimSpace(raw[1:])}, nil
	case strings.HasPrefix(raw, listPrefix):
		return knowledge.Request{Action: "list", Target: strings.TrimPrefix(raw, listPrefix), Cursor: cursor}, nil
	case cursor != "":
		target, err := links.DirectoryBase(raw)
		if err != nil {
			return knowledge.Request{}, err
		}
		return knowledge.Request{Action: "list", Target: target, Cursor: cursor}, nil
	default:
		return knowledge.Request{Action: "fetch", Target: raw}, nil
	}
}

func formatPage(reader terminalReader, req knowledge.Request, resp *protocol.Response) error {
	if resp.Status != protocol.StatusOK && (req.Action != "search" || resp.Status != "partial") {
		return knowledge.ResponseError(*resp)
	}
	var err error
	switch {
	case req.Action == "worlds":
		resp.Body, err = worldLinks(reader.system.Origin(), resp.Body, resp.Metadata["count"])
	case req.Action == "search":
		fallback := protocol.Downgraded(req.Match, resp.Metadata["match"])
		resp.Body, err = searchLinks(reader.scope, *resp)
		if fallback {
			resp.Body = "Catalog results only. Body search is unavailable.\n\n" + resp.Body
		}
	case req.Action == "list" || knowledge.GeneratedDirectory(resp.Metadata):
		resp.Body, err = knowledge.DirectoryLinks(req, *resp)
		if err == nil && resp.Metadata["next-cursor"] != "" {
			resp.Body += "\nPress n for the next page.\n"
		}
	}
	return err
}

func (m *model) checkLogin(id string) bool {
	if m.system == nil || id == "" {
		return true
	}
	current, err := m.system.LoginID()
	if err == nil && current == id {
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
	worlds, err := knowledge.Worlds(body, count)
	if err != nil {
		return "", err
	}
	for _, world := range worlds {
		access := "read only"
		if world.Writable {
			access = "writable"
		}
		fmt.Fprintf(&b, "- [%s](%s) · [index](%sindex.md) · %s\n", render.Escape(world.Name), world.URL, world.URL, access)
	}
	if len(worlds) == 0 {
		b.WriteString("No readable worlds.\n")
	}
	return b.String(), nil
}

func searchLinks(base string, resp protocol.Response) (string, error) {
	matches, err := knowledge.Matches(base, resp)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	i := 0
	for line := range strings.Lines(resp.Body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || len(cells) < 4 {
			b.WriteString(line)
			continue
		}
		if !lookuptable.IsDataRow(cells) {
			continue
		}
		hit := matches[i]
		title := hit.Title
		if title == "" {
			title = hit.URL
		}
		fmt.Fprintf(&b, "- [%s](<%s>)\n", render.Escape(title), hit.URL)
		i++
	}
	if i == 0 {
		b.WriteString("\nNo matches.\n")
	}
	return b.String(), nil
}
