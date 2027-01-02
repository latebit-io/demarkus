package handler

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/mdtext"
	"github.com/latebit-io/demarkus/protocol/neardup"
	"github.com/latebit-io/demarkus/protocol/render"
	storagebackend "github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/catalog"
)

// LOOKUP result bounds.
const (
	// defaultLookupLimit is the result count used when a request omits limit.
	defaultLookupLimit = 10
	// maxLookupResults is the hard cap on LOOKUP results regardless of limit.
	maxLookupResults = 1000
	// maxLookupTerms bounds distinct query terms: each one costs a scored
	// pass per document, and 64KB of frontmatter would otherwise buy tens
	// of thousands.
	maxLookupTerms = 128
)

// lookupRows converts catalog results into the rows protocol/render draws;
// with pins, each row carries the pins the filter matched.
func lookupRows(results []catalog.Result, spec *lookupSpec) []render.LookupRow {
	rows := make([]render.LookupRow, 0, len(results))
	for i := range results {
		r := &results[i]
		snippet := r.Snippet
		if r.Hit.Verdict != neardup.None {
			snippet = r.Hit.Why()
		}
		row := render.LookupRow{
			Path:       r.Path,
			Anchor:     r.LinkAnchor(),
			Importance: r.Importance,
			Title:      r.DisplayTitle(),
			Tags:       r.Tags,
			Snippet:    snippet,
			Terms:      r.Terms,
		}
		if spec.pins {
			row.Pins = r.Pins(spec.preds)
		}
		if spec.links {
			row.Links = r.Links(spec.preds)
		}
		rows = append(rows, row)
	}
	return rows
}

// lookupSpec is a LOOKUP request's validated fields.
type lookupSpec struct {
	query        string
	mode         catalog.Mode
	matchCarried bool
	limit        int
	preds        []catalog.Predicate
	pins         bool
	links        bool
	weak         bool
	draft        *neardup.Text
	draftErr     error
}

func (h *Handler) prepareLookup(ctx context.Context, req protocol.Request) (lookupSpec, error) {
	spec, err := parseLookup(req)
	if err != nil || spec.mode != catalog.MatchSimilar {
		return spec, err
	}
	spec.draft, spec.draftErr = analyzeDraft(ctx, h.draftAnalyses, req.Body)
	if spec.draftErr != nil {
		if logIt, suppressed := h.unjudgedDrafts.Allow(); logIt {
			h.logger.Warn("lookup draft not judged", "path", sanitize(req.Path), "bytes", len(req.Body), "error", spec.draftErr, "suppressed", suppressed)
		}
	}
	return spec, nil
}

// parseLookup validates the request's keys.
func parseLookup(req protocol.Request) (lookupSpec, error) {
	var spec lookupSpec
	matchValue, matchCarried := req.Metadata["match"]
	mode, err := catalog.ParseMode(matchValue)
	if err != nil {
		return spec, err
	}
	query := strings.TrimSpace(req.Metadata["query"])
	switch {
	case mode == catalog.MatchSimilar:
		// The draft is the body; query only names the report (SPEC 6.7).
		if strings.TrimSpace(req.Body) == "" {
			return spec, errors.New("match similar needs the draft as the request body")
		}
	// "*" is the match-all query (whole catalog under scope, importance
	// order); anything else needs at least 2 characters of subject.
	case query != "*" && len([]rune(query)) < 2:
		return spec, errors.New("query must be at least 2 characters")
	}
	// Bounded here, not per backend, so both reject the same queries.
	terms := catalog.CountTerms(query, maxLookupTerms)
	if mode == catalog.MatchBody {
		terms = max(terms, len(mdtext.QueryTerms(query)))
	}
	if terms > maxLookupTerms {
		return spec, fmt.Errorf("query has too many terms: %d > %d", terms, maxLookupTerms)
	}
	limit := defaultLookupLimit
	if lv := req.Metadata["limit"]; lv != "" {
		n, err := strconv.Atoi(lv)
		if err != nil || n < 1 {
			return spec, errors.New("invalid limit")
		}
		limit = n
	}
	preds, err := catalog.ParseFilter(req.Metadata["filter"])
	if err != nil {
		return spec, err
	}
	pins, err := protocol.ParseFlag("pins", req.Metadata["pins"])
	if err != nil {
		return spec, err
	}
	links, err := protocol.ParseFlag("links", req.Metadata["links"])
	if err != nil {
		return spec, err
	}
	if links && !catalog.ListsLinks(preds) {
		return spec, errors.New("links needs a links-to or relates-to filter")
	}
	weak, err := protocol.ParseFlag("weak", req.Metadata["weak"])
	if err != nil {
		return spec, err
	}
	return lookupSpec{query: query, mode: mode, matchCarried: matchCarried, limit: min(limit, maxLookupResults), preds: preds, pins: pins, links: links, weak: weak}, nil
}

func (h *Handler) handleLookup(ctx context.Context, call *readCall) {
	w, req, reader, spec := call.w, call.req, call.view, &call.spec
	lookup := storagebackend.CatalogReader(call.view)
	mode := spec.mode

	// Scope must be the whole-server root or an existing directory. A scope
	// the requester may not read is answered as if it existed, rows filtered:
	// not-found there would tell a protected directory from a missing one.
	token := req.Metadata["auth"]
	if req.Path != "/" && h.checkReadAuth(req.Path, token) == nil {
		isDir, derr := reader.IsDir(ctx, req.Path)
		if derr != nil && !errors.Is(derr, storagebackend.ErrNotFound) {
			h.logger.Error("lookup isdir check failed", "path", sanitize(req.Path), "error", derr)
			h.writeError(w, protocol.StatusServerError, "internal error")
			return
		}
		if !isDir {
			h.logger.Info("lookup scope not found", "path", sanitize(req.Path))
			h.writeError(w, protocol.StatusNotFound, req.Path+" not found")
			return
		}
	}

	// Unreadable documents are skipped before the cap, so they never displace
	// authorized matches nor reveal their existence (no path, not counted).
	opts := catalog.Options{Scope: req.Path, Filter: spec.preds, Max: spec.limit, Match: mode, Weak: spec.weak, Skip: h.unreadable(token), Prior: h.lookupPrior, Draft: spec.draft}
	var matches catalog.Matches
	linksUnknown := false
	err := spec.draftErr
	if err == nil {
		matches, err = lookup.Lookup(ctx, spec.query, opts)
	}
	if errors.Is(err, storagebackend.ErrBodyMatchUnavailable) {
		matches, err = catalog.Matches{}, nil
		linksUnknown = catalog.ReadsLinks(spec.preds)
		if mode != catalog.MatchSimilar && !linksUnknown {
			opts.Match = catalog.MatchCatalog
			matches, err = lookup.Lookup(ctx, spec.query, opts)
		}
		mode = catalog.MatchCatalog
	}
	if err != nil {
		h.logger.Error("lookup failed", "path", sanitize(req.Path), "error", err)
		h.writeError(w, protocol.StatusServerError, "internal error")
		return
	}

	// Echo match only when the request carried it.
	echo := ""
	if spec.matchCarried {
		echo = string(mode)
	}
	answer := render.Lookup{Query: spec.query, Scope: req.Path, Match: echo, Pins: spec.pins, Links: spec.links, LinksUnknown: linksUnknown, Total: matches.Total, AllTerms: matches.AllTerms, Unmatched: matches.Unmatched, LeftOut: matches.LeftOut, Closest: matches.Closest}
	h.writeResponse(w, answer.Response(lookupRows(matches.Rows, spec), lookupRows(matches.Weak, spec)...))
}
