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

const (
	defaultLookupAllLimit = 10
	maxLookupAllResults   = 1000
	lookupAllWorkers      = 8
	lookupAllClosest      = 3
)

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
	world     string
	matches   []lookupAllMatch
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
	limit := min(cmp.Or(args.Limit, defaultLookupAllLimit), maxLookupAllResults)

	worlds := g.scopedWorlds(ctx)
	lookup := fetch.LookupRequest{Scope: scope, Query: args.Query, Filter: args.Filter, Limit: limit, Match: args.Match}
	lookup.Pins = fetch.BasedOn(lookup.Filter)
	// The client validates per request, which never runs with no readable
	// worlds and would otherwise surface as an all-worlds failure.
	if _, err := protocol.ParseMatch(lookup.Match); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	report := lookupAllReport{query: args.Query, scope: scope, worlds: len(worlds), columns: render.Columns{Snippet: lookup.Match == fetch.MatchBody, Pins: lookup.Pins, Links: fetch.LinksTo(lookup.Filter)}}
	report.collect(g.lookupAllWorlds(ctx, worlds, lookup))
	if len(worlds) > 0 && len(report.failures)+len(report.lackingWorlds) == len(worlds) {
		return mcp.NewToolResultError(report.unanswered()), nil
	}

	matches := report.matches
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].partial != matches[j].partial {
			return matches[j].partial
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
	g.logLookupWorlds(&report, &lookup)
	report.matches = matches[:min(limit, len(matches))]
	merged := report.result()
	text := mcpfmt.Format(merged, mcpfmt.Options{Envelope: &mcpfmt.LookupAll, Verbose: args.Render.Verbose})
	if args.Budget > 0 {
		reads := g.tools.Expander()
		text += lookupexpand.Expand(ctx, lookupexpand.Input{
			Table: merged.Response.Body, Query: args.Query, Full: report.shownFull(), Budget: args.Budget, Spent: len(text),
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
	query          string
	scope          string
	worlds         int
	matches        []lookupAllMatch
	allTerms       int
	unmatched      []string
	leftOut        int
	closest        []string
	failures       []lookupAllFailure
	columns        render.Columns // Snippet: body match requested; Pins: pins requested
	catalogWorlds  []string       // worlds that answered a body request from the catalog
	pinlessWorlds  []string       // worlds whose table had no Pins column
	unlinkedWorlds []string
	lackingWorlds  []string
}

// lookupAllWorlds sends lookup to every world; Host is filled in per world.
func (g *Gateway) lookupAllWorlds(ctx context.Context, worlds []core.WorldConfig, lookup fetch.LookupRequest) []lookupAllWorldResult {
	jobs := make(chan core.WorldConfig)
	results := make(chan lookupAllWorldResult, len(worlds))
	workers := min(lookupAllWorkers, len(worlds))

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for world := range jobs {
				select {
				case <-ctx.Done():
					results <- lookupAllWorldResult{world: world.Name, err: ctx.Err()}
					continue
				default:
				}
				perWorld := lookup
				perWorld.Host = world.Name
				result, err := g.dispatcher.Lookup(ctx, perWorld)
				var answer lookupAllWorldResult
				switch {
				case err != nil:
				case result.Response.Status == protocol.StatusNotFound && lookup.Scope != "/":
					answer.lacking = true
				case result.Response.Status != protocol.StatusOK:
					err = fmt.Errorf("status %s%s", result.Response.Status, lookupFailureDetail(result.Response.Body))
				default:
					answer, err = parseLookupAllMatches(world.Name, lookup.Query, result)
				}
				answer.world, answer.err = world.Name, err
				answer.catalog = fetch.AnsweredFromCatalog(lookup, result)
				results <- answer
			}
		})
	}
	go func() {
		for j := range worlds {
			if ctx.Err() != nil {
				close(jobs)
				wg.Wait()
				close(results)
				return
			}
			select {
			case jobs <- worlds[j]:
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

	out := make([]lookupAllWorldResult, 0, len(worlds))
	for len(out) < len(worlds) {
		select {
		case result, ok := <-results:
			if !ok {
				return completeCanceledLookupResults(out, worlds, ctx.Err())
			}
			out = append(out, result)
		case <-ctx.Done():
			return completeCanceledLookupResults(out, worlds, ctx.Err())
		}
	}
	return out
}

func completeCanceledLookupResults(out []lookupAllWorldResult, worlds []core.WorldConfig, err error) []lookupAllWorldResult {
	if err == nil {
		err = errors.New("lookup workers stopped before all worlds returned")
	}
	seen := make(map[string]bool, len(out))
	for i := range out {
		seen[out[i].world] = true
	}
	for j := range worlds {
		if !seen[worlds[j].Name] {
			out = append(out, lookupAllWorldResult{world: worlds[j].Name, err: err})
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
		r.allTerms += result.full
		r.leftOut += result.leftOut
		for i, miss := range result.closest {
			closest = append(closest, lookupAllNearMiss{NearMiss: miss, world: result.world, rank: i, worldRows: min(1, len(result.matches))})
		}
	}
	slices.SortFunc(closest, compareNearMisses)
	for _, miss := range closest[:min(len(closest), lookupAllClosest)] {
		r.closest = append(r.closest, render.Location(qualifiedLookupURL(miss.world, miss.Path), miss.Anchor))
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
	table, err := lookuptable.ParseTable(result.Response.Body)
	if err != nil {
		return lookupAllWorldResult{}, err
	}
	full, err := fetch.AllTerms(result.Response, len(table.Rows))
	if err != nil {
		return lookupAllWorldResult{}, err
	}
	leftOut, err := fetch.LeftOut(result.Response)
	if err != nil {
		return lookupAllWorldResult{}, err
	}
	closest, err := fetch.Closest(result.Response)
	if err != nil {
		return lookupAllWorldResult{}, err
	}
	matches := make([]lookupAllMatch, 0, len(table.Rows))
	for i := range table.Rows {
		row := &table.Rows[i]
		matches = append(matches, lookupAllMatch{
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
			rank:       i,
			partial:    i >= full,
		})
	}

	want, err := strconv.Atoi(result.Response.Metadata["matches"])
	if err != nil || want != len(matches) {
		return lookupAllWorldResult{}, fmt.Errorf("malformed LOOKUP response: matches metadata does not match table")
	}
	return lookupAllWorldResult{matches: matches, full: full, unmatched: fetch.UnmatchedTerms(result.Response, query), leftOut: leftOut, closest: closest, pins: table.Pins, links: table.Links}, nil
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
	if len(r.failures) > 0 {
		status = "partial"
	}
	meta := map[string]string{
		"worlds":    strconv.Itoa(r.worlds),
		"succeeded": strconv.Itoa(r.worlds - len(r.failures)),
		"failed":    strconv.Itoa(len(r.failures)),
		"matches":   strconv.Itoa(len(r.matches)),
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
	b.WriteString(render.LookupHeader(r.columns))
	for i := range r.matches {
		match := &r.matches[i]
		b.WriteString(render.LookupRowLine(&render.LookupRow{
			Path: qualifiedLookupURL(match.world, match.path), Anchor: match.anchor, Importance: match.importance,
			Title: match.title, Tags: []string{match.tags}, Snippet: match.snippet, Pins: []string{match.pins}, Links: match.links,
		}, r.columns))
	}
	if r.columns.Snippet {
		b.WriteString(render.PartialNote(r.shownFull(), len(r.matches)))
		b.WriteString(render.UnmatchedNote(r.unmatched))
		b.WriteString(render.LeftOutNote(r.leftOut, r.closest))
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
	return b.String()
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
	detail := strings.Join(strings.Fields(body), " ")
	if detail == "" {
		return ""
	}
	const maxRunes = 256
	runes := []rune(detail)
	if len(runes) > maxRunes {
		detail = string(runes[:maxRunes]) + "..."
	}
	return ": " + detail
}
