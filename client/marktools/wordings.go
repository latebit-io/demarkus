package marktools

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

const (
	defaultLookupLimit = 10
	maxLookupLimit     = 1000
)

// Queries lists the query, then its other wordings.
func (a *LookupArgs) Queries() []string {
	return append([]string{a.Query}, a.Wordings...)
}

// Rows is the most rows the answer shows.
func (a *LookupArgs) Rows() int {
	return min(cmp.Or(a.Limit, defaultLookupLimit), maxLookupLimit)
}

// Depth is the rows each query asks a server for.
func (a *LookupArgs) Depth() int {
	if len(a.Wordings) == 0 {
		return a.Rows()
	}
	return max(a.Rows(), lookuptable.FullAnswer)
}

// Weak is off for verbose, whose rows programs count.
func (a *LookupArgs) Weak() bool {
	return a.Match == fetch.MatchBody && !a.Render.Verbose
}

func (t *Tools) lookup(ctx context.Context, lookup fetch.LookupRequest, args *LookupArgs) (fetch.Result, error) {
	if len(args.Wordings) == 0 {
		return t.backend.Lookup(ctx, lookup)
	}
	queries := args.Queries()
	lookup.Limit = args.Depth()
	answers := make([]wordingAnswer, len(queries))
	var wg sync.WaitGroup
	for i, query := range queries {
		wg.Go(func() {
			request := lookup
			request.Query = query
			answers[i] = t.askWording(ctx, request)
		})
	}
	wg.Wait()
	if !slices.ContainsFunc(answers, func(a wordingAnswer) bool { return a.failure == "" }) {
		return answers[0].result, answers[0].err
	}
	return fetch.Result{Response: mergeWordings(&lookup, answers, args.Rows())}, nil
}

type wordingAnswer struct {
	fetch.LookupAnswer
	query   string
	result  fetch.Result
	err     error
	failure string
}

func (t *Tools) askWording(ctx context.Context, request fetch.LookupRequest) wordingAnswer {
	answer := wordingAnswer{query: request.Query}
	answer.result, answer.err = t.backend.Lookup(ctx, request)
	if response := answer.result.Response; answer.err == nil {
		if response.Status != protocol.StatusOK {
			answer.failure = response.Status + ": " + response.Body
			return answer
		}
		answer.LookupAnswer, answer.err = fetch.ReadLookup(response, request.Query)
	}
	if answer.err != nil {
		answer.failure = t.failed(SiteLookup, request.Host, answer.err).Text
	}
	return answer
}

func mergeWordings(lookup *fetch.LookupRequest, answers []wordingAnswer, limit int) protocol.Response {
	match := lookup.Match
	columns := render.Columns{Snippet: true, Pins: true, Links: true}
	tables := make([]lookuptable.Answer[lookuptable.Row], len(answers))
	var failures []mcpfmt.WordingFailure
	for i := range answers {
		answer := &answers[i]
		if answer.failure != "" {
			failures = append(failures, mcpfmt.WordingFailure{Wording: answer.query, Reason: answer.failure})
			continue
		}
		tables[i] = answer.Answer
		columns.Snippet = columns.Snippet && answer.Snippet
		columns.Pins = columns.Pins && answer.Pins
		columns.Links = columns.Links && answer.Links
		if fetch.AnsweredFromCatalog(*lookup, answer.result) {
			match = answer.result.Response.Metadata["match"]
		}
	}
	merged := lookuptable.Merge(tables, func(r *lookuptable.Row) lookuptable.Place {
		return lookuptable.PlaceOf(r.Path, r.Anchor, r.Title)
	}, match == protocol.MatchBody, limit)

	meta := map[string]string{"matches": strconv.Itoa(len(merged.Rows)), mcpfmt.WordingsKey: strconv.Itoa(len(answers))}
	if match != "" {
		meta["match"] = match
	}
	if len(failures) > 0 {
		meta[mcpfmt.WordingsFailedKey] = strconv.Itoa(len(failures))
	}
	var body strings.Builder
	body.WriteString(render.LookupHeading(lookup.Query, lookup.Scope))
	body.WriteString(render.LookupTable(lookupRows(merged.Rows), columns))
	body.WriteString(mcpfmt.WordingsNote(len(answers)-len(failures), len(answers), merged.Partial))
	if match == protocol.MatchBody {
		meta["all-terms"] = strconv.Itoa(merged.AllTerms)
		if len(merged.Unmatched) > 0 {
			meta["unmatched-terms"] = strings.Join(merged.Unmatched, " ")
		}
		body.WriteString(render.UnmatchedNote(merged.Unmatched))
		if merged.LeftOut > 0 {
			meta["left-out"] = strconv.Itoa(merged.LeftOut)
			body.WriteString(render.LeftOutNote(merged.LeftOut, render.Locations(merged.Closest)))
		}
	}
	body.WriteString(mcpfmt.WordingFailuresNote(failures))
	columns.Snippet = true
	body.WriteString(render.WeakTable(lookupRows(merged.Weak), columns))
	return protocol.Response{Status: protocol.StatusOK, Metadata: meta, Body: body.String()}
}

func lookupRows(ranked []lookuptable.Ranked[lookuptable.Row]) []render.LookupRow {
	rows := make([]render.LookupRow, len(ranked))
	for i := range ranked {
		row := &ranked[i].Row
		rows[i] = render.LookupRow{
			Path: row.Path, Anchor: row.Anchor, Importance: row.Importance, Title: row.Title,
			Tags: []string{row.Tags}, Snippet: row.Snippet, Pins: []string{row.Pins}, Links: row.Links,
		}
	}
	return rows
}
