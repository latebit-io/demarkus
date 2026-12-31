package marktools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/audit"
	"github.com/latebit-io/demarkus/client/memory/lookupexpand"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/layout"
)

// ListArgs are mark_list's arguments as the surface read them.
type ListArgs struct {
	URL             string
	IncludeArchived bool
	Cursor          string
	PageSize        any // the raw JSON value; nil when the argument is absent
}

// List answers mark_list: one page of a directory listing.
func (t *Tools) List(ctx context.Context, args ListArgs) Result {
	target, bad := t.resolve(ctx, args.URL)
	if bad != nil {
		return *bad
	}
	pageSize, err := listPageSize(args.PageSize)
	if err != nil {
		return failure("%v", err)
	}
	list := fetch.ListRequest{
		Host: target.Host, Path: target.Path, Token: t.readToken(ctx, target.Host),
		IncludeArchived: args.IncludeArchived,
		Cursor:          args.Cursor,
		PageSize:        pageSize,
	}
	result, err := t.backend.List(ctx, list)
	if err != nil {
		return t.failed(SiteList, target.Host, err)
	}
	// An agent that follows a cursor which does not move would loop forever.
	if result.Response.Metadata["complete"] == "false" {
		if next := result.Response.Metadata["next-cursor"]; next == "" || next == list.Cursor {
			return failure("list failed: continuation cursor is missing or did not advance")
		}
	}
	var extra map[string]string
	status := result.Response.Status
	if args.Cursor == "" && (status == protocol.StatusOK || status == protocol.StatusNotFound) && layout.IsADRDir(target.Path) {
		// The number an agent is about to take, on the first page only: every
		// page of the directory, archived included; a missing directory starts.
		store := &audit.ClientStore{Client: t.backend, Host: target.Host, Token: list.Token}
		next, err := audit.NextADR(ctx, store, target.Path)
		if err != nil {
			return failure("list %s: next decision number: %v", target.Path, err)
		}
		extra = map[string]string{"next": next}
	}
	return text(mcpfmt.FullWith(result, result.Response.Body, extra, "modified"))
}

// listPageSize reads page_size from its JSON value: a whole number in range.
func listPageSize(raw any) (int, error) {
	var size int
	switch value := raw.(type) {
	case nil:
		return 0, nil
	case int:
		size = value
	case float64:
		if value != math.Trunc(value) {
			return 0, errors.New("page_size must be an integer")
		}
		size = int(value)
	default:
		return 0, errors.New("page_size must be an integer")
	}
	if size < 1 || size > protocol.MaxListPageSize {
		return 0, fmt.Errorf("page_size must be between 1 and %d", protocol.MaxListPageSize)
	}
	return size, nil
}

// LookupArgs are mark_lookup's arguments. Budget excludes rows outside scope.
type LookupArgs struct {
	URL, Query    string
	Filter, Match string
	Limit, Budget int
	Render        mcpfmt.Options
}

// Lookup answers mark_lookup: the ranked catalog table, then any expansion.
func (t *Tools) Lookup(ctx context.Context, args LookupArgs) Result {
	target, bad := t.resolve(ctx, args.URL)
	if bad != nil {
		return *bad
	}
	if args.URL == "" {
		target = target.at("/")
	}
	if refusal := mcpfmt.DocumentScope(args.URL, target.Path); refusal != "" {
		return failure("%s", refusal)
	}
	lookup := fetch.LookupRequest{
		Host: target.Host, Scope: target.Path, Token: t.readToken(ctx, target.Host),
		Query: args.Query, Filter: args.Filter, Limit: args.Limit, Match: args.Match,
		Pins: fetch.BasedOn(args.Filter),
	}
	wide, cancel := context.WithCancel(ctx)
	defer cancel()
	var outside string
	var wg sync.WaitGroup
	wg.Go(func() { outside = t.outside(wide, lookup, args.Render.Verbose) })
	result, err := t.backend.Lookup(ctx, lookup)
	if err != nil || result.Response.Status != protocol.StatusOK {
		cancel()
	}
	wg.Wait()
	if err != nil {
		return t.failed(SiteLookup, target.Host, err)
	}
	if t.hooks.Looked != nil {
		t.hooks.Looked(lookup, result)
	}
	out := mcpfmt.Format(result, args.Render) + mcpfmt.CatalogFallback(lookup, result) + mcpfmt.PinsMissing(lookup, result) + mcpfmt.LinksMissing(lookup, result)
	spent := len(out)
	if result.Response.Status == protocol.StatusOK {
		out += outside
	}
	if args.Budget > 0 && result.Response.Status == protocol.StatusOK {
		full, err := fetch.AllTerms(result.Response, math.MaxInt)
		if err != nil {
			return t.failed(SiteLookup, target.Host, err)
		}
		reads := t.Expander()
		out += lookupexpand.Expand(ctx, lookupexpand.Input{
			Table: result.Response.Body, Query: args.Query, Full: full, Budget: args.Budget, Spent: spent,
			Fetch: func(ctx context.Context, path string) (lookupexpand.Document, error) {
				return reads.Document(ctx, target.at(path), path)
			},
		})
	}
	return text(out)
}

func fetchBody(r fetch.Result, err error) (lookupexpand.Document, error) {
	if err != nil {
		return lookupexpand.Document{}, err
	}
	if r.Response.Status != protocol.StatusOK {
		return lookupexpand.Document{}, errors.New(r.Response.Status)
	}
	// An absent or malformed version leaves the block unpinned, as before.
	version, err := strconv.Atoi(r.Response.Metadata["version"])
	if err != nil {
		version = 0
	}
	return lookupexpand.Document{Body: r.Response.Body, Version: version, Metadata: r.Response.Metadata}, nil
}
