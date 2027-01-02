package gateway

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpbind"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/lookupexpand"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/mdtext"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/mark3labs/mcp-go/mcp"
)

const lookupAllWorkers = 8

type lookupAllMatch struct {
	world      string
	path       string
	importance float64
	weighted   float64 // importance scaled by status: standing, the tiebreak
	title      string
	tags       string
	anchor     string // body mode: section anchor without '#'
	snippet    string // body mode only
	pins       string // pins requested: the wire's comma-separated cell
	links      []protocol.DocLink
	rank       int
	partial    bool
	terms      int
}

type lookupAllNearMiss struct {
	protocol.NearMiss
	world     string
	rank      int
	worldRows int
}

type lookupAllFailure struct {
	world string
	err   error
}

type lookupAllWorldResult struct {
	wording   int
	world     string
	matches   []lookupAllMatch
	weak      []lookupAllMatch
	full      int
	unmatched []string
	leftOut   int
	closest   []protocol.NearMiss
	catalog   bool // body match requested, world answered from its catalog
	pins      bool // the world's table had a Pins column
	links     bool
	lacking   bool
	err       error
}

func (g *Gateway) lookupWorlds(ctx context.Context, scope string, args *marktools.LookupArgs) (*mcp.CallToolResult, error) {
	if _, ok := core.ClaimsFromCtx(ctx); !ok {
		return mcp.NewToolResultError("internal: missing identity on tool-call context"), nil
	}
	if err := protocol.ValidateRequestPath(scope); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("invalid scope: %v", err)), nil
	}
	if refusal := mcpfmt.DocumentScope(scope, scope); refusal != "" {
		return mcp.NewToolResultError("invalid scope: " + refusal), nil
	}
	worlds := g.scopedWorlds(ctx)
	queries := args.Queries()
	lookup := fetch.LookupRequest{Scope: scope, Query: args.Query, Filter: args.Filter, Limit: args.Depth(), Match: args.Match}
	lookup.Pins, lookup.Weak = fetch.BasedOn(lookup.Filter), args.Weak()
	// The client validates per request, which never runs with no readable
	// worlds and would otherwise surface as an all-worlds failure.
	if _, err := protocol.ParseMatch(lookup.Match); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	columns := render.Columns{Snippet: lookup.Match == fetch.MatchBody, Pins: lookup.Pins, Links: fetch.LinksTo(lookup.Filter)}
	reports := make([]lookupAllReport, len(queries))
	for i, results := range g.lookupAllWorlds(ctx, worlds, lookup, queries) {
		reports[i] = lookupAllReport{query: queries[i], scope: scope, worlds: len(worlds), columns: columns}
		reports[i].collect(results)
		reports[i].rankMatches(lookup.Limit)
	}
	report := mergeLookupReports(reports, args.Rows())
	if len(worlds) > 0 && report.answered == 0 {
		return mcp.NewToolResultError(report.unanswered()), nil
	}
	g.logLookupWorlds(&report, &lookup)
	merged := report.result()
	text := mcpfmt.Format(merged, mcpfmt.Options{Envelope: &mcpfmt.LookupAll, Verbose: args.Render.Verbose})
	if args.Budget > 0 {
		reads := g.tools.Expander()
		text = lookupexpand.Append(ctx, text, lookupexpand.Input{
			Table: merged.Response.Body, Queries: queries, Full: report.shownFull(), Budget: args.Budget,
			Fetch: func(ctx context.Context, loc string) (lookupexpand.Document, error) {
				target, err := resolveToolTarget(ctx, loc)
				if err != nil {
					return lookupexpand.Document{}, err
				}
				return reads.Document(ctx, target, loc)
			},
		})
	}
	return mcpbind.Text(text), nil
}

// lookupAllReport is everything the merged table renders.
type lookupAllReport struct {
	query           string
	wordings        int
	answered        int
	wordingFailures []mcpfmt.WordingFailure
	scope           string
	worlds          int
	matches         []lookupAllMatch
	weak            []lookupAllMatch
	partialRows     []int
	allTerms        int
	unmatched       []string
	leftOut         int
	closest         []protocol.NearMiss
	failures        []lookupAllFailure
	columns         render.Columns
	catalogWorlds   []string
	pinlessWorlds   []string
	unlinkedWorlds  []string
	lackingWorlds   []string
}

func (r *lookupAllReport) rankMatches(limit int) {
	sortMatches(r.matches)
	sortMatches(r.weak)
	r.weak = r.weak[:min(len(r.weak), lookuptable.WeakRoom(len(r.matches), limit))]
	r.matches = r.matches[:min(limit, len(r.matches))]
}

func sortMatches(matches []lookupAllMatch) {
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].partial != matches[j].partial {
			return matches[j].partial
		}
		if matches[i].terms != matches[j].terms {
			return matches[i].terms > matches[j].terms
		}
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		if matches[i].weighted != matches[j].weighted {
			return matches[i].weighted > matches[j].weighted
		}
		if matches[i].world != matches[j].world {
			return matches[i].world < matches[j].world
		}
		return matches[i].path < matches[j].path
	})
}

type lookupAllJob struct {
	wording int
	world   string
}

func (g *Gateway) lookupAllWorlds(ctx context.Context, worlds []core.WorldConfig, lookup fetch.LookupRequest, queries []string) [][]lookupAllWorldResult {
	pending := make([]lookupAllJob, 0, len(worlds)*len(queries))
	for i := range queries {
		for j := range worlds {
			pending = append(pending, lookupAllJob{wording: i, world: worlds[j].Name})
		}
	}
	jobs := make(chan lookupAllJob)
	results := make(chan lookupAllWorldResult, len(pending))
	workers := min(lookupAllWorkers, len(pending))

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for job := range jobs {
				select {
				case <-ctx.Done():
					results <- lookupAllWorldResult{wording: job.wording, world: job.world, err: ctx.Err()}
					continue
				default:
				}
				perWorld := lookup
				perWorld.Host, perWorld.Query = job.world, queries[job.wording]
				result, err := g.dispatcher.Lookup(ctx, perWorld)
				var answer lookupAllWorldResult
				switch {
				case err != nil:
				case result.Response.Status == protocol.StatusNotFound && lookup.Scope != "/":
					answer.lacking = true
				case result.Response.Status != protocol.StatusOK:
					err = fmt.Errorf("status %s%s", result.Response.Status, lookupFailureDetail(result.Response.Body))
				default:
					answer, err = parseLookupAllMatches(job.world, perWorld.Query, result)
				}
				answer.wording, answer.world, answer.err = job.wording, job.world, err
				answer.catalog = fetch.AnsweredFromCatalog(lookup, result)
				results <- answer
			}
		})
	}
	go func() {
		for _, job := range pending {
			if ctx.Err() != nil {
				close(jobs)
				wg.Wait()
				close(results)
				return
			}
			select {
			case jobs <- job:
			case <-ctx.Done():
				close(jobs)
				wg.Wait()
				close(results)
				return
			}
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	out := make([][]lookupAllWorldResult, len(queries))
	for range pending {
		select {
		case result, ok := <-results:
			if !ok {
				return completeCanceledLookupResults(out, worlds, ctx.Err())
			}
			out[result.wording] = append(out[result.wording], result)
		case <-ctx.Done():
			return completeCanceledLookupResults(out, worlds, ctx.Err())
		}
	}
	return out
}

func completeCanceledLookupResults(out [][]lookupAllWorldResult, worlds []core.WorldConfig, err error) [][]lookupAllWorldResult {
	if err == nil {
		err = errors.New("lookup workers stopped before all worlds returned")
	}
	for wording := range out {
		seen := make(map[string]bool, len(worlds))
		for i := range out[wording] {
			seen[out[wording][i].world] = true
		}
		for j := range worlds {
			if !seen[worlds[j].Name] {
				out[wording] = append(out[wording], lookupAllWorldResult{wording: wording, world: worlds[j].Name, err: err})
			}
		}
	}
	return out
}

// collect files each world's matches, failure and notes into the report.
func (r *lookupAllReport) collect(results []lookupAllWorldResult) {
	unmatched := make([][]string, 0, len(results))
	var closest []lookupAllNearMiss
	for i := range results {
		result := &results[i]
		if result.lacking {
			r.lackingWorlds = append(r.lackingWorlds, result.world)
			continue
		}
		unmatched = append(unmatched, result.unmatched)
		if result.err != nil {
			r.failures = append(r.failures, lookupAllFailure{world: result.world, err: result.err})
			continue
		}
		if result.catalog {
			r.catalogWorlds = append(r.catalogWorlds, result.world)
			result.full = 0
			for i := range result.matches {
				match := &result.matches[i]
				match.partial = !match.holdsEvery(r.query)
				if !match.partial {
					result.full++
				}
			}
		}
		if r.columns.Pins && !result.pins {
			r.pinlessWorlds = append(r.pinlessWorlds, result.world)
		}
		if r.columns.Links && !result.links {
			r.unlinkedWorlds = append(r.unlinkedWorlds, result.world)
		}
		r.matches = append(r.matches, result.matches...)
		r.weak = append(r.weak, result.weak...)
		r.allTerms += result.full
		r.leftOut += result.leftOut
		for i, miss := range result.closest {
			closest = append(closest, lookupAllNearMiss{NearMiss: miss, world: result.world, rank: i, worldRows: min(1, len(result.matches))})
		}
	}
	slices.SortFunc(closest, compareNearMisses)
	for _, miss := range closest[:min(len(closest), lookuptable.MaxClosest)] {
		miss.Path = qualifiedLookupURL(miss.world, miss.Path)
		r.closest = append(r.closest, miss.NearMiss)
	}
	r.unmatched = unmatchedEverywhere(unmatched)
	sort.Slice(r.failures, func(i, j int) bool { return r.failures[i].world < r.failures[j].world })
	sort.Strings(r.lackingWorlds)
	sort.Strings(r.catalogWorlds)
	sort.Strings(r.pinlessWorlds)
	sort.Strings(r.unlinkedWorlds)
}

func compareNearMisses(a, b lookupAllNearMiss) int {
	return cmp.Or(cmp.Compare(b.Terms, a.Terms), cmp.Compare(b.worldRows, a.worldRows), cmp.Compare(a.rank, b.rank), cmp.Compare(a.world, b.world))
}

func unmatchedEverywhere(answers [][]string) []string {
	if len(answers) == 0 {
		return nil
	}
	worlds := make(map[string]int)
	for _, terms := range answers {
		for _, term := range terms {
			worlds[term]++
		}
	}
	return slices.DeleteFunc(slices.Clone(answers[0]), func(term string) bool { return worlds[term] < len(answers) })
}

func parseLookupAllMatches(world, query string, result fetch.Result) (lookupAllWorldResult, error) {
	answer, err := fetch.ReadLookup(result.Response, query)
	if err != nil {
		return lookupAllWorldResult{}, err
	}
	matches := worldMatches(world, answer.Rows, 0)
	weak := worldMatches(world, answer.Weak, len(matches))

	want, err := strconv.Atoi(result.Response.Metadata["matches"])
	if err != nil || want != len(matches) {
		return lookupAllWorldResult{}, fmt.Errorf("malformed LOOKUP response: matches metadata does not match table")
	}
	return lookupAllWorldResult{matches: matches, weak: weak, full: answer.AllTerms, unmatched: answer.Unmatched, leftOut: answer.LeftOut, closest: answer.Closest, pins: answer.Pins, links: answer.Links}, nil
}

func worldMatches(world string, rows []lookuptable.Ranked[lookuptable.Row], firstRank int) []lookupAllMatch {
	matches := make([]lookupAllMatch, len(rows))
	for i := range rows {
		row := &rows[i].Row
		matches[i] = lookupAllMatch{
			world:      world,
			path:       row.Path,
			anchor:     row.Anchor,
			importance: row.Importance,
			weighted:   protocol.StandingOf(protocol.SplitTags(row.Tags)).Scale(row.Importance),
			title:      row.Title,
			tags:       row.Tags,
			snippet:    row.Snippet,
			pins:       row.Pins,
			links:      row.Links,
			rank:       firstRank + i,
			partial:    !rows[i].Full,
			terms:      rows[i].Terms,
		}
	}
	return matches
}

func (m *lookupAllMatch) holdsEvery(query string) bool {
	tags := protocol.SplitTags(m.tags)
	lacks := func(term string) bool { return !protocol.TermMatches(m.title, tags, term) }
	for field := range strings.FieldsSeq(strings.ToLower(query)) {
		if lacks(field) && slices.ContainsFunc(mdtext.QueryTerms(field), lacks) {
			return false
		}
	}
	return true
}

// result shapes the merged report as a wire-style response so the shared
// envelope renders it like a single-world lookup.
func (r *lookupAllReport) result() fetch.Result {
	status := "ok"
	if len(r.failures)+len(r.wordingFailures) > 0 {
		status = "partial"
	}
	meta := map[string]string{
		"worlds":    strconv.Itoa(r.worlds),
		"succeeded": strconv.Itoa(r.worlds - len(r.failures)),
		"failed":    strconv.Itoa(len(r.failures)),
		"matches":   strconv.Itoa(len(r.matches)),
	}
	if r.wordings > 1 {
		meta[mcpfmt.WordingsKey] = strconv.Itoa(r.wordings)
	}
	if len(r.wordingFailures) > 0 {
		meta[mcpfmt.WordingsFailedKey] = strconv.Itoa(mcpfmt.FailedWordings(r.wordingFailures))
	}
	if r.columns.Snippet {
		meta["match"] = fetch.MatchBody
		meta["all-terms"] = strconv.Itoa(r.allTerms)
		if len(r.unmatched) > 0 {
			meta["unmatched-terms"] = strings.Join(r.unmatched, " ")
		}
		if r.leftOut > 0 {
			meta["left-out"] = strconv.Itoa(r.leftOut)
		}
	}
	return fetch.Result{Response: protocol.Response{Status: status, Metadata: meta, Body: r.table()}}
}

func (r *lookupAllReport) shownFull() int {
	if i := slices.IndexFunc(r.matches, func(m lookupAllMatch) bool { return m.partial }); i >= 0 {
		return i
	}
	return len(r.matches)
}

func (r *lookupAllReport) table() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Lookup matches for \"%s\" across readable worlds\n\n", lookuptable.Escape(r.query))
	b.WriteString(render.LookupTable(qualifiedRows(r.matches), r.columns))
	if r.wordings > 1 {
		b.WriteString(mcpfmt.WordingsNote(r.answered, r.wordings, r.partialRows))
	} else if r.columns.Snippet {
		b.WriteString(render.PartialNote(r.shownFull(), len(r.matches)))
	}
	if r.columns.Snippet {
		b.WriteString(render.UnmatchedNote(r.unmatched))
		b.WriteString(render.LeftOutNote(r.leftOut, render.Locations(r.closest)))
	}
	if len(r.catalogWorlds) > 0 {
		b.WriteString(mcpfmt.Note("answered from the catalog (no body match): " + strings.Join(r.catalogWorlds, ", ") + "; " + mcpfmt.NotAbsence))
	}
	if len(r.pinlessWorlds) > 0 {
		b.WriteString(mcpfmt.Note(mcpfmt.PinsMissingNote + ": " + strings.Join(r.pinlessWorlds, ", ")))
	}
	if len(r.unlinkedWorlds) > 0 {
		b.WriteString(mcpfmt.Note(mcpfmt.LinksMissingNote + ": " + strings.Join(r.unlinkedWorlds, ", ")))
	}
	if len(r.lackingWorlds) > 0 {
		b.WriteString(mcpfmt.Note(r.lacking()))
	}
	b.WriteString(mcpfmt.WordingFailuresNote(r.wordingFailures))
	if len(r.failures) > 0 {
		b.WriteString("\n## World failures\n\n| World | Error |\n|-------|-------|\n")
		for _, failure := range r.failures {
			fmt.Fprintf(&b, "| %s | %s |\n", lookuptable.Escape(failure.world), lookuptable.Escape(failure.err.Error()))
		}
		b.WriteString(mcpfmt.Note(mcpfmt.NotAbsence))
	}
	if r.worlds == 0 {
		b.WriteString(mcpfmt.Note("no readable worlds, nothing was searched"))
	}
	b.WriteString(render.WeakTable(qualifiedRows(r.weak), r.columns))
	return b.String()
}

func qualifiedRows(matches []lookupAllMatch) []render.LookupRow {
	rows := make([]render.LookupRow, len(matches))
	for i := range matches {
		match := &matches[i]
		rows[i] = render.LookupRow{
			Path: qualifiedLookupURL(match.world, match.path), Anchor: match.anchor, Importance: match.importance,
			Title: match.title, Tags: []string{match.tags}, Snippet: match.snippet, Pins: []string{match.pins}, Links: match.links,
		}
	}
	return rows
}

func (r *lookupAllReport) lacking() string {
	return "no " + r.scope + " in: " + strings.Join(r.lackingWorlds, ", ")
}

func (r *lookupAllReport) unanswered() string {
	if len(r.failures) == 0 {
		return "no readable world has " + r.scope
	}
	refusal := "lookup failed in all worlds: " + formatLookupAllFailureList(r.failures)
	if len(r.lackingWorlds) > 0 {
		refusal += "; " + r.lacking()
	}
	return refusal
}

func qualifiedLookupURL(world, path string) string {
	return (&url.URL{Scheme: "mark", Host: world, Path: path}).String()
}

func formatLookupAllFailureList(failures []lookupAllFailure) string {
	parts := make([]string, 0, len(failures))
	for _, failure := range failures {
		parts = append(parts, failure.world+": "+failure.err.Error())
	}
	return strings.Join(parts, "; ")
}

func lookupFailureDetail(body string) string {
	detail := mcpfmt.OneLine(body)
	if detail == "" {
		return ""
	}
	return ": " + detail
}
