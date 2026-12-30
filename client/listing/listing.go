// Package listing decodes directory entries and pagination.
package listing

import (
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/render"
)

// Entry is one decoded immediate child of the listed directory.
type Entry struct {
	Name  string
	Path  string
	IsDir bool
}

// Page is one validated LIST page. Invalid contains malformed link targets that
// callers may report, but never treat as complete inventory.
type Page struct {
	Entries    []Entry
	Invalid    []string
	Complete   bool
	NextCursor string
	LastName   string
}

// ParsePage validates entries, pagination and decoded name ordering.
func ParsePage(raw string, resp protocol.Response, after string) (Page, error) {
	dir, err := links.ScopePath(raw)
	if err != nil {
		return Page{}, err
	}
	meta, err := fetch.ParseListPageMetadata(resp)
	if err != nil {
		return Page{}, err
	}
	return parseEntries(dir, resp.Body, meta.Entries, Page{Complete: meta.Complete, NextCursor: meta.NextCursor, LastName: after})
}

// ParsePreview validates generated FETCH entries without assuming pagination.
func ParsePreview(raw string, resp protocol.Response) ([]Entry, error) {
	dir, err := links.ScopePath(raw)
	if err != nil {
		return nil, err
	}
	if resp.Status != protocol.StatusOK || len(resp.Body) > protocol.MaxBodyLength || !strings.HasPrefix(resp.Body, render.IndexHeading(dir)) {
		return nil, fmt.Errorf("invalid directory preview")
	}
	count, err := strconv.Atoi(resp.Metadata["entries"])
	if err != nil || count < 1 || count > protocol.MaxListPageSize {
		return nil, fmt.Errorf("invalid directory preview count")
	}
	page, err := parseEntries(dir, resp.Body, count, Page{})
	if err != nil {
		return nil, err
	}
	if len(page.Invalid) > 0 {
		return nil, fmt.Errorf("invalid directory preview entry")
	}
	return page.Entries, nil
}

func parseEntries(dir, body string, count int, page Page) (Page, error) {
	dests := links.Extract(body)
	if len(dests) != count {
		return Page{}, fmt.Errorf("metadata reports %d entries, body has %d", count, len(dests))
	}
	for _, dest := range dests {
		entry, ok := ResolveEntry(dir, dest)
		if !ok {
			page.Invalid = append(page.Invalid, dest)
			continue
		}
		if entry.Name <= page.LastName {
			return Page{}, fmt.Errorf("entries are not strictly ordered")
		}
		page.LastName = entry.Name
		page.Entries = append(page.Entries, entry)
	}
	return page, nil
}

// RenderPage renders entries as the server would, for fakes and fixtures, so
// a ParsePage consumer is tested against the real page shape. Only Name and
// IsDir are read; an empty nextCursor marks the last page.
func RenderPage(dir string, entries []Entry, nextCursor string) protocol.Response {
	rows := make([]render.ListEntry, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, render.ListEntry{Name: entry.Name, IsDir: entry.IsDir})
	}
	return render.ListResponse(dir, rows, nextCursor)
}

// ResolveEntry decodes and contains one relative LIST link target.
func ResolveEntry(dir, dest string) (Entry, bool) {
	name, err := url.PathUnescape(dest)
	if err != nil {
		return Entry{}, false
	}
	isDir := strings.HasSuffix(name, "/")
	name = strings.TrimSuffix(name, "/")
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "://") || strings.Contains(name, "/") {
		return Entry{}, false
	}
	joined := path.Join(dir, name)
	if joined == "/" || !strings.HasPrefix(joined, strings.TrimSuffix(dir, "/")+"/") {
		return Entry{}, false
	}
	return Entry{Name: name, Path: joined, IsDir: isDir}, true
}
