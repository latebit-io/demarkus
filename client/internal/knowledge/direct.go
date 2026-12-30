package knowledge

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/listwalk"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

// DirectURL validates a Soul address before navigation.
func DirectURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(u.Fragment, "=&") {
		return nil, errors.New("expected mark://host/path without credentials or query")
	}
	if _, err := links.ParseMark(raw); err != nil {
		return nil, err
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if _, err := links.ScopePath(u.Path); err != nil {
		return nil, err
	}
	return u, nil
}

// Direct reads pages from a Soul using host-scoped credentials.
type Direct struct {
	Client      graphstore.DocumentFetcher
	Credentials fetch.TokenResolver
	Scope       string
}

// GraphFetch crawls a Soul using the same directory resolution.
func (d Direct) GraphFetch() graphstore.FetchFunc { return graphRead(d, "") }

// GraphResult resolves an existing Soul read for graph extraction.
func (d Direct) GraphResult(ctx context.Context, raw string, result fetch.Result) (graph.FetchResult, error) {
	req := Request{Action: "fetch", Target: raw}
	page, err := resolvePage(ctx, d, req, result)
	if err != nil {
		return graph.FetchResult{ReadAt: page.ReadAt}, err
	}
	return page.graphResult(req)
}

// Page reads a document, directory or search page.
func (d Direct) Page(ctx context.Context, req Request) (fetch.Result, error) {
	raw := req.Target
	if req.Action == "search" {
		if d.Scope == "" {
			return fetch.Result{}, errors.New("open a Soul before searching")
		}
		raw = d.Scope
	}
	u, err := DirectURL(raw)
	if err != nil {
		return fetch.Result{}, err
	}
	host, err := links.DialHost(raw)
	if err != nil {
		return fetch.Result{}, err
	}
	token := d.Credentials.Token(host)
	switch req.Action {
	case "fetch":
		result, err := d.Client.Fetch(ctx, fetch.FetchRequest{Host: host, Path: u.Path, Token: token})
		if err == nil && u.Fragment != "" && result.Response.Status == protocol.StatusOK {
			result.Response.Body, err = links.Section(raw, result.Response.Body)
		}
		return result, err
	case "list":
		src, ok := d.Client.(listwalk.Lister)
		if !ok {
			return fetch.Result{}, errors.New("directory listing unavailable")
		}
		return src.List(ctx, fetch.ListRequest{Host: host, Path: u.Path, Token: token, Cursor: req.Cursor, PageSize: req.Limit})
	case "search":
		src, ok := d.Client.(interface {
			Lookup(context.Context, fetch.LookupRequest) (fetch.Result, error)
		})
		if !ok {
			return fetch.Result{}, errors.New("search unavailable")
		}
		return src.Lookup(ctx, fetch.LookupRequest{Host: host, Scope: "/", Token: token, Query: req.Target, Match: req.Match, Limit: req.Limit})
	}
	return fetch.Result{}, errors.New("unsupported direct read")
}
