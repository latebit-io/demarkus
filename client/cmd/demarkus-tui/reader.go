package main

import (
	"context"
	"errors"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"github.com/latebit-io/demarkus/client/memory/query"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

type terminalReader struct {
	system         knowledge.Browser
	direct         documentFetcher
	credentials    directCredentials
	scope, loginID string
}

func (m model) reader() terminalReader {
	r := terminalReader{system: m.system, direct: m.fetcher, loginID: m.loginID, credentials: directCredentials{origin: m.authOrigin, accounts: m.accounts}}
	if m.system == nil {
		for i := min(m.histIdx, len(m.history)-1); i >= 0; i-- {
			if m.history[i].scope != "" {
				r.scope = m.history[i].scope
				break
			}
			if target, err := links.ParseMark(strings.TrimPrefix(m.history[i].url, listPrefix)); err == nil {
				r.scope = target.AuthorityURL() + "/"
				break
			}
		}
	}
	return r
}

type directCredentials struct {
	origin   string
	accounts soulAccounts
	store    *tokens.Store
}

func (c directCredentials) Token(host string) string {
	if account, ok := c.accounts[host]; ok && account.token != "" {
		return account.token
	}
	if c.store == nil {
		c.store = tokens.LoadDefault()
	}
	return tokens.Resolve(tokens.Credential{Origin: c.origin}, host, c.store)
}

func (r terminalReader) Page(ctx context.Context, req knowledge.Request) (fetch.Result, error) {
	if r.system != nil {
		return r.system.Page(ctx, req)
	}
	d := knowledge.Direct{Client: r.direct, Credentials: r.credentials, Scope: r.scope}
	return d.Page(ctx, req)
}

func (r terminalReader) revisions(raw string) (query.Source, fetch.VersionsRequest, error) {
	target, err := links.ParseMark(raw)
	if err != nil {
		return nil, fetch.VersionsRequest{}, err
	}
	req := fetch.VersionsRequest{Host: target.DialHost(), Path: target.Path}
	if r.system != nil {
		if _, err := knowledge.NormalizeURL(raw); err != nil {
			return nil, req, err
		}
		return knowledge.Source{Browser: r.system, World: target.Hostname(), LoginID: r.loginID}, req, nil
	}
	src, ok := r.direct.(query.Source)
	if !ok {
		return nil, req, errors.New("versions unavailable")
	}
	req.Token = r.credentials.Token(req.Host)
	return src, req, nil
}

func (m model) directoryRequest() (pageRequest, error) {
	base, err := links.DocumentBase(strings.TrimPrefix(m.currentURL, listPrefix), m.metadata)
	if err != nil {
		return pageRequest{}, err
	}
	parent := links.Resolve(base, ".")
	req := pageRequest{address: listPrefix + parent}
	if m.kind != knowledge.Document || m.directoryPage() {
		dir, err := links.DirectoryBase(base)
		if err != nil {
			return pageRequest{}, err
		}
		req.address = listPrefix + dir
	}
	if m.kind == knowledge.Unresolved {
		req.parent = parent
	}
	return req, nil
}

func (r terminalReader) load(ctx context.Context, nav pageRequest) fetchResult {
	req, err := knowledgeRequest(nav.address, nav.cursor)
	if err != nil {
		return fetchResult{err: err, loginID: r.loginID, url: nav.address}
	}
	req.LoginID = r.loginID
	page := fetchPage(ctx, r, req, nav.address)
	if nav.parent != "" && page.result.Response.Status == protocol.StatusNotFound {
		req.Target = nav.parent
		page = fetchPage(ctx, r, req, listPrefix+nav.parent)
	}
	return page
}
