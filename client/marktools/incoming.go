package marktools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
)

const (
	maxIncoming  = 1000
	incomingWait = 5 * time.Second
)

var (
	errNotListed = errors.New("the server did not list them")
	errRefused   = errors.New("server answered")
)

type incomingLinks struct {
	listed *graphstore.Incoming
	note   string
}

func (in *incomingLinks) over(held *graphstore.Store) *graphstore.Store {
	if in.listed == nil {
		return held
	}
	return held.WithIncoming(in.listed)
}

func (t *Tools) askIncoming(ctx context.Context, target Target) incomingLinks {
	listed, err := t.incoming(ctx, target, incomingQuery{by: "links-to", limit: maxIncoming, wait: incomingWait})
	if err != nil {
		return heldIncoming(err)
	}
	shown := "listed by this document's store"
	if !listed.Complete() {
		shown = fmt.Sprintf("first %d of %d documents this document's store lists", len(listed.Documents), listed.Total)
	}
	return incomingLinks{listed: listed, note: "incoming: " + shown + "; from other stores only what was crawled\n"}
}

func heldIncoming(reason error) incomingLinks {
	return incomingLinks{note: fmt.Sprintf("incoming: from this client's graph, may miss links: %v\n", reason)}
}

type incomingQuery struct {
	by    string
	limit int
	wait  time.Duration
}

func (t *Tools) incoming(ctx context.Context, target Target, q incomingQuery) (*graphstore.Incoming, error) {
	ctx, cancel := context.WithTimeout(ctx, q.wait)
	defer cancel()
	path := strings.ReplaceAll(escapedPath(target.Path), ",", "%2C")
	filter := q.by + "=" + path + "," + q.by + "=" + target.Authority + path
	result, err := t.backend.Lookup(ctx, fetch.LookupRequest{
		Host: target.Host, Scope: "/", Token: t.readToken(ctx, target.Host),
		Query: "*", Filter: filter, Limit: q.limit,
	})
	if err != nil {
		return nil, err
	}
	if result.Response.Status != protocol.StatusOK {
		return nil, fmt.Errorf("%w %s", errRefused, result.Response.Status)
	}
	table, err := lookuptable.ParseTable(result.Response.Body)
	if err != nil {
		return nil, err
	}
	if !table.Links {
		return nil, errNotListed
	}
	total, err := strconv.Atoi(result.Response.Metadata["total"])
	if err != nil {
		return nil, fmt.Errorf("malformed LOOKUP total: %w", err)
	}
	listed := &graphstore.Incoming{URL: target.NodeURL, Authority: target.Authority, Total: total}
	for i := range table.Rows {
		row := &table.Rows[i]
		listed.Documents = append(listed.Documents, graphstore.LinkingDocument{URL: target.Authority + escapedPath(row.Path), Title: row.Title, Links: row.Links})
	}
	return listed, nil
}

func escapedPath(p string) string { return (&url.URL{Path: p}).EscapedPath() }
