package gateway

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/mcpfmt"
)

func rankedMatches(matches []lookupAllMatch) []lookuptable.Ranked[lookupAllMatch] {
	ranked := make([]lookuptable.Ranked[lookupAllMatch], len(matches))
	for i := range matches {
		ranked[i] = lookuptable.Ranked[lookupAllMatch]{Row: matches[i], Full: !matches[i].partial}
	}
	return ranked
}

func mergeLookupReports(reports []lookupAllReport, limit int) lookupAllReport {
	merged := reports[0]
	merged.wordings = len(reports)
	for i := range reports {
		if len(reports[i].failures)+len(reports[i].lackingWorlds) < reports[i].worlds {
			merged.answered++
		}
	}
	if len(reports) == 1 {
		return merged
	}
	answers := make([]lookuptable.Answer[lookupAllMatch], len(reports))
	for i := range reports {
		report := &reports[i]
		answers[i] = lookuptable.Answer[lookupAllMatch]{Rows: rankedMatches(report.matches), Weak: rankedMatches(report.weak), Unmatched: report.unmatched, LeftOut: report.leftOut, Closest: report.closest}
		merged.catalogWorlds = sortedUnion(merged.catalogWorlds, report.catalogWorlds)
		merged.pinlessWorlds = sortedUnion(merged.pinlessWorlds, report.pinlessWorlds)
		merged.unlinkedWorlds = sortedUnion(merged.unlinkedWorlds, report.unlinkedWorlds)
		merged.lackingWorlds = sortedUnion(merged.lackingWorlds, report.lackingWorlds)
	}
	merged.failures, merged.wordingFailures = splitFailures(reports)

	fused := lookuptable.Merge(answers, func(m *lookupAllMatch) lookuptable.Place {
		return lookuptable.PlaceOf(qualifiedLookupURL(m.world, m.path), m.anchor, m.title)
	}, merged.columns.Snippet, limit)
	merged.allTerms, merged.partialRows, merged.unmatched = fused.AllTerms, fused.Partial, fused.Unmatched
	merged.leftOut, merged.closest = fused.LeftOut, fused.Closest
	merged.matches, merged.weak = unrankedMatches(fused.Rows), unrankedMatches(fused.Weak)
	return merged
}

func unrankedMatches(ranked []lookuptable.Ranked[lookupAllMatch]) []lookupAllMatch {
	matches := make([]lookupAllMatch, len(ranked))
	for i := range ranked {
		matches[i] = ranked[i].Row
	}
	return matches
}

func splitFailures(reports []lookupAllReport) (worlds []lookupAllFailure, wordings []mcpfmt.WordingFailure) {
	failed := make(map[string]int)
	reasons := make(map[string][]string)
	for i := range reports {
		for _, failure := range reports[i].failures {
			failed[failure.world]++
		}
	}
	for i := range reports {
		query := reports[i].query
		for _, failure := range reports[i].failures {
			reason := failure.err.Error()
			if failed[failure.world] == len(reports) {
				reasons[failure.world] = union(reasons[failure.world], []string{reason})
				continue
			}
			at := slices.IndexFunc(wordings, func(w mcpfmt.WordingFailure) bool { return w.Wording == query && w.Reason == reason })
			if at < 0 {
				at = len(wordings)
				wordings = append(wordings, mcpfmt.WordingFailure{Wording: query, Reason: reason})
			}
			wordings[at].Worlds = append(wordings[at].Worlds, failure.world)
		}
	}
	for _, world := range slices.Sorted(maps.Keys(reasons)) {
		worlds = append(worlds, lookupAllFailure{world: world, err: errors.New(strings.Join(reasons[world], "; "))})
	}
	return worlds, wordings
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, value := range b {
		if !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out
}

func sortedUnion(a, b []string) []string {
	out := union(a, b)
	slices.Sort(out)
	return out
}
