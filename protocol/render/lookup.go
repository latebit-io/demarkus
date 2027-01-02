package render

import (
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
)

// Lookup is what a LOOKUP response echoes besides its rows.
type Lookup struct {
	Query, Scope, Match string
	Pins                bool
	Links               bool
	LinksUnknown        bool
	Total               int
	AllTerms            int
	Unmatched           []string
	LeftOut             int
	Closest             []protocol.NearMiss
}

// LinksUnknownNote trails a table that cannot answer links-to yet.
const LinksUnknownNote = "\nnote: links are not indexed yet, so this is no answer to links-to; retry\n"

// PartialNote trails a table that holds partial rows.
func PartialNote(allTerms, rows int) string {
	switch {
	case rows <= allTerms:
		return ""
	case allTerms == 0:
		return "\nnote: no section matches every term; all rows match only some terms\n"
	default:
		return "\nnote: rows after the first " + strconv.Itoa(allTerms) + " match only some terms\n"
	}
}

// UnmatchedNote names query terms that matched no searched document.
func UnmatchedNote(terms []string) string {
	if len(terms) == 0 {
		return ""
	}
	return "\nnote: matched nothing in the documents searched, reword or drop: " + Escape(strings.Join(terms, ", ")) + "\n"
}

// LeftOutNote counts left-out sections and names the closest locations.
func LeftOutNote(sections int, closest []string) string {
	if sections <= 0 {
		return ""
	}
	advice := "; "
	if len(closest) > 0 {
		advice = "; closest: " + strings.Join(closest, ", ") + "; fetch any that fits, "
	}
	return "\nnote: sections left out for holding too few of the query words: " + strconv.Itoa(sections) + advice + "search fewer words, or the catalog\n"
}

const weakHeading = "\n## Weak leads, holding too few of the query words\n\n"

// LookupTable is the header, then a line per row.
func LookupTable(rows []LookupRow, c Columns) string {
	var sb strings.Builder
	sb.WriteString(LookupHeader(c))
	for i := range rows {
		sb.WriteString(LookupRowLine(&rows[i], c))
	}
	return sb.String()
}

// WeakTable ends an answer with its weak rows.
func WeakTable(rows []LookupRow, c Columns) string {
	if len(rows) == 0 {
		return ""
	}
	return weakHeading + LookupTable(rows, c)
}

// SplitWeak cuts text before its weak table.
func SplitWeak(text string) (answer, weak string) {
	if at := strings.LastIndex(text, weakHeading); at >= 0 {
		return text[:at], text[at:]
	}
	return text, ""
}

// Locations renders misses as LeftOutNote names them.
func Locations(misses []protocol.NearMiss) []string {
	locations := make([]string, len(misses))
	for i, miss := range misses {
		locations[i] = Location(miss.Path, miss.Anchor)
	}
	return locations
}

// LookupResponse is the LOOKUP response for rows, without the Pins column.
func LookupResponse(query, scope string, rows []LookupRow, match string) protocol.Response {
	return Lookup{Query: query, Scope: scope, Match: match, Total: len(rows), AllTerms: len(rows)}.Response(rows)
}

// Response renders rows under l's heading, weak ones last.
func (l Lookup) Response(rows []LookupRow, weak ...LookupRow) protocol.Response {
	columns := Columns{Snippet: protocol.MatchSectioned(l.Match), Pins: l.Pins, Links: l.Links && !l.LinksUnknown}
	var sb strings.Builder
	sb.WriteString(LookupHeading(l.Query, l.Scope))
	sb.WriteString(LookupTable(rows, columns))
	meta := map[string]string{"matches": strconv.Itoa(len(rows)), "total": strconv.Itoa(l.Total)}
	if l.Match != "" {
		meta["match"] = l.Match
	}
	if l.Match == protocol.MatchBody {
		meta["all-terms"] = strconv.Itoa(l.AllTerms)
		sb.WriteString(PartialNote(l.AllTerms, len(rows)))
		if len(l.Unmatched) > 0 {
			meta["unmatched-terms"] = strings.Join(l.Unmatched, " ")
			sb.WriteString(UnmatchedNote(l.Unmatched))
		}
		if l.LeftOut > 0 {
			meta["left-out"] = strconv.Itoa(l.LeftOut)
			if len(l.Closest) > 0 {
				meta["left-out-closest"] = protocol.FormatNearMisses(l.Closest)
			}
			sb.WriteString(LeftOutNote(l.LeftOut, Locations(l.Closest)))
		}
	}
	if l.LinksUnknown {
		sb.WriteString(LinksUnknownNote)
	}
	if len(weak) > 0 {
		terms := make([]string, len(weak))
		for i := range weak {
			terms[i] = strconv.Itoa(weak[i].Terms)
		}
		meta["weak-terms"] = strings.Join(terms, " ")
		sb.WriteString(WeakTable(weak, columns))
	}
	return protocol.Response{Status: protocol.StatusOK, Metadata: meta, Body: sb.String()}
}
