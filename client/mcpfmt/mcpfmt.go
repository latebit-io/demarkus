// Package mcpfmt renders a wire response as MCP tool text. demarkus-mcp and
// the broker share it, which keeps the two surfaces byte-identical.
package mcpfmt

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/client/memory/lookupexpand"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/mark3labs/mcp-go/mcp"
)

// TagCap is how many tags a lean lookup row shows before "+N more".
const TagCap = 10

// verboseParam is the tool argument that selects the verbose envelope.
const verboseParam = "verbose"

// FetchKeys lead a fetch or explore rendering, every other key following
// sorted. Neither tool has a lean form: metadata is what a reader judges a
// document by and what a republish must carry.
var FetchKeys = []string{"version", "modified", "etag"}

// Envelope names what a tool with a lean form shows: Lean keys render in
// order and nothing else; verbose leads with the same keys and follows with
// every other key sorted.
type Envelope struct {
	Lean        []string
	CapTags     bool   // lean: cap each table row's Tags cell at TagCap
	VerboseDesc string // description of the verbose tool argument
}

// Envelopes of the tools with a lean form.
var (
	Lookup = Envelope{
		Lean:        []string{"matches", "total", "match"},
		CapTags:     true,
		VerboseDesc: "full tag lists per row (default false)",
	}
	LookupAll = Envelope{
		Lean:        []string{"worlds", "succeeded", "failed", "matches", "match"},
		CapTags:     true,
		VerboseDesc: Lookup.VerboseDesc,
	}
)

// Param declares the verbose argument on a tool.
func (e *Envelope) Param() mcp.ToolOption {
	return mcp.WithBoolean(verboseParam, mcp.Description(e.VerboseDesc))
}

// Options reads the verbose flag from a tool call.
func (e *Envelope) Options(req *mcp.CallToolRequest) Options {
	return Options{Envelope: e, Verbose: req.GetBool(verboseParam, false)}
}

// Options selects the envelope and mode for one rendering.
type Options struct {
	Envelope *Envelope
	Verbose  bool
}

// Format renders r: status line, metadata per the envelope, blank line, body.
func Format(r fetch.Result, o Options) string {
	return FormatWith(r, r.Response.Body, nil, o)
}

// FormatWith renders r with a replacement body and surface-added keys, which
// show in both modes.
func FormatWith(r fetch.Result, body string, extra map[string]string, o Options) string {
	meta := withExtra(r.Response.Metadata, extra)
	if o.Verbose {
		return render(r.Response.Status, meta, o.Envelope.Lean, true, body)
	}
	keys := append(slices.Clone(o.Envelope.Lean), slices.Sorted(maps.Keys(extra))...)
	if o.Envelope.CapTags {
		body = CapTableTags(body)
	}
	return render(r.Response.Status, meta, keys, false, body)
}

// Full renders every metadata key, the named ones first.
func Full(r fetch.Result, keys ...string) string {
	return FullWith(r, r.Response.Body, nil, keys...)
}

// FullStatus renders a write under a status line the surface words itself.
func FullStatus(status string, meta map[string]string, keys ...string) string {
	return render(status, meta, keys, true, "")
}

// FullWith is Full with a replacement body and surface-added keys.
func FullWith(r fetch.Result, body string, extra map[string]string, keys ...string) string {
	return render(r.Response.Status, withExtra(r.Response.Metadata, extra), keys, true, body)
}

// DriftKey heads the line on sources past their pin.
const DriftKey = "drift"

func withExtra(meta, extra map[string]string) map[string]string {
	merged := make(map[string]string, len(meta)+len(extra))
	maps.Copy(merged, meta)
	delete(merged, DriftKey)
	delete(merged, lookupexpand.LinkedFrom)
	maps.Copy(merged, extra)
	return merged
}

// render writes the named keys in order, then (with rest) every other key
// sorted so output is deterministic across map iterations.
func render(status string, meta map[string]string, keys []string, rest bool, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "status: %s\n", status)
	for _, key := range keys {
		if v, ok := meta[key]; ok {
			fmt.Fprintf(&b, "%s: %s\n", key, v)
		}
	}
	if rest {
		remaining := make([]string, 0, len(meta))
		for k := range meta {
			if !slices.Contains(keys, k) {
				remaining = append(remaining, k)
			}
		}
		sort.Strings(remaining)
		for _, k := range remaining {
			fmt.Fprintf(&b, "%s: %s\n", k, meta[k])
		}
	}
	if body != "" {
		b.WriteString("\n")
		b.WriteString(body)
	}
	return b.String()
}

// CapTags shortens a comma-separated tag list to TagCap entries plus
// "+N more". A list within the cap is returned unchanged.
func CapTags(tags string) string {
	if strings.Count(tags, ",") < TagCap {
		return tags
	}
	parts := strings.Split(tags, ",")
	kept := make([]string, 0, TagCap+1)
	for _, part := range parts[:TagCap] {
		kept = append(kept, strings.TrimSpace(part))
	}
	kept = append(kept, fmt.Sprintf("+%d more", len(parts)-TagCap))
	return strings.Join(kept, ", ")
}

// CapTableTags applies CapTags to the Tags cell of every result row in a
// lookup table. Rows within the cap, and every other line, pass through
// byte for byte.
func CapTableTags(table string) string {
	lines := strings.Split(table, "\n")
	changed := false
	for i, line := range lines {
		if strings.Count(line, ",") < TagCap {
			continue
		}
		cells, ok := lookuptable.SplitRow(line)
		if !ok || !lookuptable.IsDataRow(cells) {
			continue
		}
		capped := CapTags(cells[3])
		if capped == cells[3] {
			continue
		}
		cells[3] = capped
		lines[i] = lookuptable.JoinRow(cells)
		changed = true
	}
	if !changed {
		return table
	}
	return strings.Join(lines, "\n")
}

// Note renders the trailer surfaces append to a tool result.
func Note(text string) string {
	return "\nnote: " + text + "\n"
}

const (
	// WordingsKey counts the queries a merged lookup answer asked for.
	WordingsKey = "wordings"
	// WordingsFailedKey counts those with a failed lookup; absent without one.
	WordingsFailedKey = "wordings-failed"

	maxWordingShown = 60
	maxReasonShown  = 256
)

// WordingFailure is a wording's failed lookup; Worlds may be empty.
type WordingFailure struct {
	Wording, Reason string
	Worlds          []string
}

// WordingFailuresNote names failed wordings; empty without one.
func WordingFailuresNote(failures []WordingFailure) string {
	if len(failures) == 0 {
		return ""
	}
	parts := make([]string, len(failures))
	for i := range failures {
		failure := &failures[i]
		parts[i] = strconv.Quote(clip(failure.Wording, maxWordingShown))
		if len(failure.Worlds) > 0 {
			parts[i] += " in " + strings.Join(failure.Worlds, ", ")
		}
		parts[i] += ": " + OneLine(failure.Reason)
	}
	return Note("no answer for " + strings.Join(parts, "; ") + "; " + NotAbsence)
}

// FailedWordings counts the distinct wordings among failures.
func FailedWordings(failures []WordingFailure) int {
	wordings := make(map[string]bool, len(failures))
	for i := range failures {
		wordings[failures[i].Wording] = true
	}
	return len(wordings)
}

// OneLine collapses whitespace and cuts s to 256 characters.
func OneLine(s string) string { return clip(strings.Join(strings.Fields(s), " "), maxReasonShown) }

func clip(s string, limit int) string {
	if runes := []rune(s); len(runes) > limit {
		return string(runes[:limit]) + "..."
	}
	return s
}

// WordingsNote trails a merged table; partial holds one-based row positions.
func WordingsNote(answered, asked int, partial []int) string {
	note := "merged from " + strconv.Itoa(asked) + " wordings"
	if answered < asked {
		note = "merged from " + strconv.Itoa(answered) + " of " + strconv.Itoa(asked) + " wordings"
	}
	if len(partial) > 0 {
		note += "; rows matching only some terms: " + ranges(partial)
	}
	return Note(note)
}

func ranges(ascending []int) string {
	var parts []string
	for start := 0; start < len(ascending); {
		end := start
		for end+1 < len(ascending) && ascending[end+1] == ascending[end]+1 {
			end++
		}
		part := strconv.Itoa(ascending[start])
		if end > start {
			part += "-" + strconv.Itoa(ascending[end])
		}
		parts = append(parts, part)
		start = end + 1
	}
	return strings.Join(parts, ", ")
}

// PinsMissingNote is what a tool reports when it asked for pins and the
// table came back without them.
const PinsMissingNote = "pins not reported, server predates them; a row's fetch shows its rel-based-on"

// PinsMissing is the note appended when req asked for pins and the ok
// answer's table has no Pins column; else "". No table at all gets no note:
// the agent sees the body as sent.
func PinsMissing(req fetch.LookupRequest, r fetch.Result) string {
	if !req.Pins || r.Response.Status != protocol.StatusOK {
		return ""
	}
	if columns, ok := lookuptable.HeaderOf(r.Response.Body); !ok || columns.Pins {
		return ""
	}
	return Note(PinsMissingNote)
}

// LinksMissingNote reports a links-to filter the server did not answer.
const LinksMissingNote = "links-to not answered: the server predates it or is still indexing; no rows is not none"

// LinksMissing notes an answer without a Links column.
func LinksMissing(req fetch.LookupRequest, r fetch.Result) string {
	if !fetch.LinksUnanswered(req, r) {
		return ""
	}
	return Note(LinksMissingNote)
}

// CatalogFallbackNote is what a tool reports when body match was requested
// and the server answered from the catalog instead.
const CatalogFallbackNote = "server answered from the catalog (no body match); " + NotAbsence

// NotAbsence ends notes on incomplete lookup answers.
const NotAbsence = "an empty table is not evidence of absence"

// CatalogFallback is the note appended to a lookup result when body match
// was requested and the server answered from the catalog; else "".
func CatalogFallback(req fetch.LookupRequest, r fetch.Result) string {
	if !fetch.AnsweredFromCatalog(req, r) {
		return ""
	}
	return Note(CatalogFallbackNote)
}
