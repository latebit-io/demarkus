package knowledge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/listing"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/client/memory/primer"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/render"
)

// NormalizeURL validates and normalizes a Knowledge browser address.
func NormalizeURL(raw string) (string, error) {
	u, err := worldURL(raw, true)
	if err != nil {
		return "", err
	}
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

// Browser reads pages under a single gateway login.
type Browser interface {
	PageReader
	Origin() string
	LoginID() (string, error)
}

// PageReader reads a page through a selected transport.
type PageReader interface {
	Page(context.Context, Request) (fetch.Result, error)
}

// PageKind distinguishes confirmed directories from unresolved document addresses.
type PageKind uint8

// Page kinds determine how to resolve relative paths.
const (
	Document PageKind = iota
	Directory
	Unresolved
)

// BrowserPage retains the directory base for relative references.
type BrowserPage struct {
	fetch.Result
	ReadAt time.Time
	Kind   PageKind
}

// Browse resolves ambiguous index aliases for navigation and graph extraction.
func Browse(ctx context.Context, b PageReader, req Request) (BrowserPage, error) {
	result, err := b.Page(ctx, req)
	if err != nil {
		return BrowserPage{Result: result}, err
	}
	return resolvePage(ctx, b, req, result)
}

func resolvePage(ctx context.Context, b PageReader, req Request, result fetch.Result) (BrowserPage, error) {
	page := BrowserPage{Result: result, ReadAt: time.Now().UTC()}
	if req.Action != "fetch" || result.Response.Status != protocol.StatusOK {
		return page, nil
	}
	u, err := DirectURL(req.Target)
	if err != nil {
		return BrowserPage{ReadAt: page.ReadAt}, err
	}
	if GeneratedDirectory(result.Response.Metadata) || strings.HasSuffix(u.Path, "/") {
		page.Kind = Directory
		return page, nil
	}
	if result.Response.Metadata["version"] == "" || result.Response.Metadata["current-version"] != "" {
		return page, nil
	}
	if !needsDirectoryBase(result.Response) {
		page.Kind = Unresolved
		return page, nil
	}
	u.Fragment, u.RawFragment = "", ""
	probe := Request{Action: "list", Target: u.String() + "/", Limit: 1, LoginID: req.LoginID}
	failed := BrowserPage{Result: result, ReadAt: page.ReadAt, Kind: Unresolved}
	list, err := b.Page(ctx, probe)
	if err != nil {
		return failed, fmt.Errorf("check directory %s: %w", probe.Target, err)
	}
	if list.Response.Status == protocol.StatusNotFound {
		return page, nil
	}
	if err := ResponseError(list.Response); err != nil {
		return failed, fmt.Errorf("check directory %s: %w", probe.Target, err)
	}
	if _, err := fetch.ParseListPageMetadata(list.Response); err != nil {
		return failed, err
	}
	page.Kind = Directory
	return page, nil
}

func needsDirectoryBase(resp protocol.Response) bool {
	relative := func(dest string) bool {
		u, err := url.Parse(dest)
		return err == nil && !u.IsAbs() && !strings.HasPrefix(dest, "/") && dest != ""
	}
	for key, value := range resp.Metadata {
		if strings.HasPrefix(key, "rel-") {
			for target := range strings.SplitSeq(value, ",") {
				if relative(strings.TrimSpace(target)) {
					return true
				}
			}
		}
	}
	return strings.Contains(resp.Body, "[") && slices.ContainsFunc(links.Extract(resp.Body), relative)
}

// RequireLogin identifies the account before accessing its browsing state.
func RequireLogin(b Browser) (string, error) {
	id, err := b.LoginID()
	if err != nil {
		return "", err
	}
	if id == "" {
		return "", fmt.Errorf("no usable session, run demarkus knowledge login %s", b.Origin())
	}
	return id, nil
}

// BrowserFiles names the local stores for one Knowledge login.
type BrowserFiles struct {
	Bookmarks, Graph string
}

// Files separates browser data by gateway and login.
func Files(origin, loginID string) (BrowserFiles, error) {
	if origin == "" || loginID == "" {
		return BrowserFiles{}, errors.New("missing Knowledge origin or login")
	}
	path, err := sessionPath()
	if err != nil {
		return BrowserFiles{}, err
	}
	key := sha256.Sum256([]byte(origin + "\x00" + loginID))
	dir := filepath.Join(filepath.Dir(path), "browser", fmt.Sprintf("%x", key))
	return BrowserFiles{Bookmarks: filepath.Join(dir, "bookmarks.md"), Graph: filepath.Join(dir, "graph.json")}, nil
}

// Page returns a complete read with protocol metadata.
func (b *Reader) Page(ctx context.Context, req Request) (fetch.Result, error) {
	req.Verbose = true
	var anchor string
	if req.Action == "fetch" {
		target, err := worldURL(req.Target, true)
		if err != nil {
			return fetch.Result{}, err
		}
		if primer.IsLeaf(target.Path) {
			body, err := b.Read(ctx, req)
			if err != nil {
				return fetch.Result{}, err
			}
			if strings.HasPrefix(body, "status: ") {
				resp, err := parseResponse(body)
				return fetch.Result{Response: resp}, err
			}
			return fetch.Result{Response: protocol.Response{Status: protocol.StatusOK, Body: body}}, nil
		}
		anchor = localSection(target)
		req.Target = target.String()
	}
	text, err := b.run(ctx, req, callTool)
	if err != nil {
		return fetch.Result{}, err
	}
	resp, err := parseResponse(text)
	if err != nil {
		return fetch.Result{}, err
	}
	result := fetch.Result{Response: resp}
	if req.Action == "fetch" && resp.Status == protocol.StatusOK {
		result.BinaryNotice = resp.Metadata["mode"] == "binary" && strings.HasPrefix(resp.Body, "non-markdown or binary document (")
		result.Response.Body, err = resourceText(resp.Body, anchor)
	}
	return result, err
}

func parseResponse(text string) (protocol.Response, error) {
	header, body, _ := strings.Cut(text, "\n\n")
	first, fields, _ := strings.Cut(header, "\n")
	status, ok := strings.CutPrefix(first, "status: ")
	if !ok || status == "" || strings.ContainsAny(status, " \r\t") || hiddentext.Has(status) {
		return protocol.Response{}, errors.New("invalid Knowledge response status")
	}
	meta := make(map[string]string)
	for line := range strings.Lines(fields) {
		k, v, ok := strings.Cut(strings.TrimSuffix(line, "\n"), ": ")
		_, duplicate := meta[k]
		if !ok || k == "status" || duplicate || !protocol.IsValidMetaKey(k) || !protocol.IsValidMetaValue(v) || hiddentext.Has(v) {
			return protocol.Response{}, errors.New("invalid Knowledge response metadata")
		}
		meta[strings.Clone(k)] = strings.Clone(v)
	}
	return protocol.Response{Status: strings.Clone(status), Metadata: meta, Body: body}, nil
}

// ResponseError preserves the broker's diagnostic for unsuccessful reads.
func ResponseError(resp protocol.Response) error {
	if resp.Status == protocol.StatusOK {
		return nil
	}
	reason := resp.Status
	if body := strings.TrimSpace(resp.Body); strings.HasPrefix(body, "# ") {
		reason = resp.Refusal()
	} else if body != "" {
		reason += ": " + strings.Join(strings.Fields(body), " ")
	}
	return errors.New(hiddentext.Reveal(reason))
}

// GraphFetch keeps every graph read on the selected gateway.
func GraphFetch(b Browser, loginID string) graphstore.FetchFunc {
	if loginID == "" {
		return func(context.Context, links.Target) (graph.FetchResult, error) {
			return graph.FetchResult{}, ErrLoginChanged
		}
	}
	return graphRead(b, loginID)
}

func graphRead(b PageReader, loginID string) graphstore.FetchFunc {
	return func(ctx context.Context, target links.Target) (graph.FetchResult, error) {
		req := Request{Action: "fetch", Target: target.NodeURL(), LoginID: loginID}
		result, err := Browse(ctx, b, req)
		if err != nil {
			return graph.FetchResult{ReadAt: result.ReadAt}, errors.Join(fetch.ResponseBudgetError(ctx), err)
		}
		return result.graphResult(req)
	}
}

func (p *BrowserPage) graphResult(req Request) (graph.FetchResult, error) {
	resp := p.Response
	if resp.Status != protocol.StatusOK && resp.Status != protocol.StatusNotFound && resp.Status != protocol.StatusArchived {
		return graph.FetchResult{ReadAt: p.ReadAt}, ResponseError(resp)
	}
	if resp.Status == protocol.StatusOK && GeneratedDirectory(resp.Metadata) {
		body, err := DirectoryLinks(req, resp)
		if err != nil {
			return graph.FetchResult{ReadAt: p.ReadAt}, err
		}
		resp.Body = body
	}
	return graph.FetchResult{ReadAt: p.ReadAt, Status: resp.Status, Body: resp.Body, Metadata: resp.Metadata, Directory: p.Kind == Directory}, nil
}

// GeneratedDirectory recognizes a FETCH directory without an authored index.
func GeneratedDirectory(meta map[string]string) bool {
	return meta["entries"] != "" && meta["version"] == ""
}

// IncompleteDirectory identifies a listing that needs another page.
func IncompleteDirectory(resp protocol.Response) bool {
	return GeneratedDirectory(resp.Metadata) && (resp.Metadata["next-cursor"] != "" ||
		resp.Metadata["complete"] == "false" || strings.HasSuffix(resp.Body, render.ListTruncatedNote))
}

// DirectoryLinks validates directory entries and disambiguates scheme-like filenames.
func DirectoryLinks(req Request, resp protocol.Response) (string, error) {
	u, err := DirectURL(req.Target)
	if err != nil {
		return "", err
	}
	dir, err := links.ScopePath(u.Path)
	if err != nil {
		return "", err
	}
	if req.Action == "fetch" {
		if IncompleteDirectory(resp) {
			return "", fmt.Errorf("directory %s was truncated, use LIST to page through it", req.Target)
		}
		if !strings.HasPrefix(resp.Body, render.IndexHeading(dir)) {
			return "", fmt.Errorf("invalid directory index for %s", req.Target)
		}
		if _, ok := resp.Metadata["complete"]; !ok {
			resp.Metadata = map[string]string{"entries": resp.Metadata["entries"], "complete": "true"}
		}
	}
	page, err := listing.ParsePage(dir, resp, "")
	if err != nil {
		return "", err
	}
	if page.Complete && strings.HasSuffix(resp.Body, render.ListTruncatedNote) {
		return "", errors.New("complete Knowledge directory contains a truncation notice")
	}
	if len(page.Invalid) > 0 {
		return "", errors.New("invalid Knowledge directory entry")
	}
	if !page.Complete && page.NextCursor == req.Cursor {
		return "", errors.New("invalid Knowledge directory cursor")
	}
	relative := req.Action == "fetch" && strings.HasSuffix(dir, "/") && u.EscapedPath() == (&url.URL{Path: dir}).EscapedPath()
	var b strings.Builder
	b.WriteString(render.IndexHeading(dir))
	for _, entry := range page.Entries {
		if relative && !strings.Contains(entry.Name, ":") {
			b.WriteString(render.EntryLine(entry.Name, entry.IsDir))
			continue
		}
		name := entry.Name
		dest := url.URL{Scheme: "mark", Host: u.Host, Path: entry.Path}
		if entry.IsDir {
			name += "/"
			dest.Path += "/"
		}
		fmt.Fprintf(&b, "- [%s](<%s>)\n", render.Escape(name), dest.String())
	}
	return b.String(), nil
}
