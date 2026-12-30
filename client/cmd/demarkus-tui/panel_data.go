package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/listing"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/client/memory/history"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

type panelKind string

const (
	filesPanel    panelKind = "Files"
	versionsPanel panelKind = "Versions"
	diffPanel     panelKind = "Changes"
	relatedPanel  panelKind = "Related"
	searchPanel   panelKind = "Search"
	recentPanel   panelKind = "Recent"
)

type panelItem struct {
	label, detail, url string
	dir                bool
	version            int
}

type panelRequest struct {
	kind                          panelKind
	target, parent, cursor, after string
	unresolved                    bool
	version                       int
}

type panel struct {
	kind                panelKind
	target, next, after string
	items               []panelItem
	selected            int
	pending             bool
	note                string
	diff                string
}

type panelResult struct {
	seq  uint64
	data panel
	err  error
}

func (r terminalReader) loadPanel(ctx context.Context, req panelRequest) (panel, error) {
	switch req.kind {
	case filesPanel:
		return r.files(ctx, req)
	case searchPanel:
		return r.matches(ctx, req.target)
	case versionsPanel, diffPanel:
		return r.history(ctx, req)
	}
	return panel{}, errors.New("unknown panel")
}

func (r terminalReader) files(ctx context.Context, req panelRequest) (panel, error) {
	read := func(raw string) (protocol.Response, error) {
		result, err := r.Page(ctx, knowledge.Request{Action: "list", Target: raw, Cursor: req.cursor, Limit: 100, LoginID: r.loginID})
		return result.Response, err
	}
	resp, err := read(req.target)
	if err == nil && resp.Status == protocol.StatusNotFound && req.parent != "" {
		req.target = req.parent
		resp, err = read(req.target)
	}
	if err != nil {
		return panel{}, err
	}
	if err := knowledge.ResponseError(resp); err != nil {
		return panel{}, err
	}
	u, err := knowledge.DirectURL(req.target)
	if err != nil {
		return panel{}, err
	}
	page, err := listing.ParsePage(u.Path, resp, req.after)
	if err != nil {
		return panel{}, err
	}
	if len(page.Invalid) > 0 || (!page.Complete && page.NextCursor == req.cursor) {
		return panel{}, errors.New("invalid directory page")
	}
	p := panel{kind: filesPanel, target: req.target, next: page.NextCursor, after: page.LastName}
	for _, entry := range page.Entries {
		name, dest := entry.Name, entry.Path
		if entry.IsDir {
			name += "/"
			dest += "/"
		}
		raw := (&url.URL{Scheme: "mark", Host: u.Host, Path: dest}).String()
		p.items = append(p.items, panelItem{label: strings.Clone(name), url: raw, dir: entry.IsDir})
	}
	return p, nil
}

func (r terminalReader) matches(ctx context.Context, query string) (panel, error) {
	res, err := r.Page(ctx, knowledge.Request{Action: "search", Target: query, Match: protocol.MatchBody, Limit: 10, Verbose: true, LoginID: r.loginID})
	if err != nil {
		return panel{}, err
	}
	resp := res.Response
	p := panel{kind: searchPanel, selected: -1}
	if resp.Status != "partial" {
		if err := knowledge.ResponseError(resp); err != nil {
			return panel{}, err
		}
	}
	matches, err := knowledge.Matches(r.scope, resp)
	if err != nil {
		return panel{}, err
	}
	full, err := fetch.AllTerms(resp, len(matches))
	if err != nil {
		return panel{}, err
	}
	leftOut, err := fetch.LeftOut(resp)
	if err != nil {
		return panel{}, err
	}
	var notes []string
	switch {
	case protocol.Downgraded(protocol.MatchBody, resp.Metadata["match"]):
		notes = append(notes, "Catalog only · body search unavailable")
	case strings.Contains(resp.Body, "\nnote: answered from the catalog (no body match)"):
		notes = append(notes, "Catalog only in some worlds")
	}
	if unmatched := fetch.UnmatchedTerms(resp, query); len(unmatched) > 0 {
		notes = append(notes, "No match: "+strings.Join(unmatched, ", "))
	}
	switch {
	case full >= len(matches):
	case full == 0:
		notes = append(notes, "All rows partial")
	default:
		notes = append(notes, "Some rows partial")
	}
	if leftOut > 0 {
		notes = append(notes, fmt.Sprintf("%d left out", leftOut))
	}
	p.note = strings.Join(notes, " · ")
	if resp.Status == "partial" {
		p.note = "Partial results · " + cmp.Or(p.note, "Enter for details")
	}
	for _, row := range matches {
		title, detail := row.Title, row.Snippet
		if title == "" {
			title = row.URL
		}
		if detail == "" {
			detail = strings.TrimPrefix(row.URL, "mark://")
		}
		p.items = append(p.items, panelItem{label: strings.Clone(title), detail: strings.Clone(detail), url: row.URL})
	}
	return p, nil
}

func (r terminalReader) history(ctx context.Context, pr panelRequest) (panel, error) {
	src, doc, err := r.revisions(pr.target)
	if err != nil {
		return panel{}, err
	}
	if pr.unresolved || strings.HasSuffix(doc.Path, "/") {
		doc.Path, err = history.ResolveDocument(ctx, src, doc)
		if err != nil {
			return panel{}, err
		}
	}
	u, err := url.Parse(pr.target)
	if err != nil {
		return panel{}, err
	}
	u.Path, u.RawPath, u.Fragment, u.RawFragment = doc.Path, "", "", ""
	p := panel{kind: pr.kind, target: u.String()}
	if pr.kind == diffPanel {
		comparison, err := history.Compare(ctx, src, doc, history.Pair{To: pr.version})
		if err != nil {
			return panel{}, err
		}
		p.diff = comparison.Diff
		p.note = fmt.Sprintf("v%d → v%d", comparison.From.Version, comparison.To.Version)
		if p.diff == "" {
			p.diff = "No body changes."
		}
		return p, nil
	}
	data, err := src.Versions(ctx, doc)
	if err != nil {
		return panel{}, err
	}
	revisions, err := history.Parse(doc.Path, data.Response)
	if err != nil {
		return panel{}, err
	}
	for _, rev := range revisions {
		if rev.Version == pr.version {
			p.selected = len(p.items)
		}
		label := fmt.Sprintf("v%d  %s", rev.Version, rev.Modified.UTC().Format(time.RFC3339))
		p.items = append(p.items, panelItem{label: label, url: protocol.VersionPath(p.target, rev.Version), version: rev.Version})
	}
	return p, nil
}

func (m model) related(cursor string) (panel, error) {
	base, err := links.DocumentBase(m.currentURL, m.metadata)
	if err != nil {
		return panel{}, err
	}
	root := links.CanonicalURL(base)
	page, err := graphNeighborhoodList(m.graphStore, root, graphstore.NeighborhoodOptions{
		Direction: graphstore.NeighborhoodBoth, PageSize: graphNeighborhoodPageSize, Cursor: cursor,
	})
	if err != nil {
		return panel{}, err
	}
	p := panel{kind: relatedPanel, target: root, next: page.nextCursor}
	for i := range page.items {
		node := &page.items[i]
		label := node.title
		if label == "" {
			label = strings.TrimPrefix(node.url, "mark://")
		}
		var in, out bool
		for j := range node.edges {
			e := node.edges[j].Edge
			in = in || e.To == root
			out = out || e.From == root
		}
		switch {
		case in && out:
			label = "↔ " + label
		case in:
			label = "← " + label
		default:
			label = "→ " + label
		}
		p.items = append(p.items, panelItem{label: label, url: node.url, detail: strings.TrimPrefix(node.url, "mark://")})
	}
	return p, nil
}
