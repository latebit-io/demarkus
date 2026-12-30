package marktools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchdedup"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/lookupexpand"
	"github.com/latebit-io/demarkus/client/memory/outline"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/contentcheck"
	"github.com/latebit-io/demarkus/protocol/docframe"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
)

// SeenStore remembers, for one agent, which version of a document was last
// returned in full. A surface scopes it: the process, or an MCP session.
type SeenStore interface {
	Lookup(ctx context.Context, key string) (fetchdedup.Doc, bool)
	Record(ctx context.Context, key string, d fetchdedup.Doc)
}

// FetchArgs are mark_fetch's arguments. URL may carry a #anchor.
type FetchArgs struct {
	URL   string
	Force bool
}

// Fetch answers mark_fetch: a section, an unchanged notice, an outline of a
// large document, or the full body, in that order of precedence.
func (t *Tools) Fetch(ctx context.Context, args FetchArgs) Result {
	docURL, anchor, _ := strings.Cut(args.URL, "#")
	target, bad := t.resolve(ctx, docURL)
	if bad != nil {
		return *bad
	}
	if isContextPath(target.Path) {
		return t.Context(ctx, docURL)
	}
	token := t.readToken(ctx, target.Host)
	linkedFrom := t.startLinkedFrom(ctx, target, docURL)
	result, err := t.backend.Fetch(ctx, fetch.FetchRequest{Host: target.Host, Path: target.Path, Token: token})
	if err != nil {
		return t.failed(SiteFetch, target.Host, err)
	}
	if result.Response.Status != protocol.StatusOK {
		return text(mcpfmt.Full(result, mcpfmt.FetchKeys...))
	}
	body := result.Response.Body

	// MCP text cannot carry binary faithfully; byte exact retrieval is the CLI's job.
	if binaryBody(body) {
		return text(mcpfmt.FullWith(result, nonMarkdownNotice(len(body)), map[string]string{"mode": "binary"}, mcpfmt.FetchKeys...))
	}
	// A section works at any size and skips dedup: it asks for content the
	// agent has not necessarily seen.
	var section string
	if anchor != "" {
		if section, err = sectionOf(body, docURL, anchor); err != nil {
			return failure("%v", err)
		}
	}
	extra := map[string]string{}
	addLine(extra, mcpfmt.DriftKey, t.driftLine(ctx, target, token, result.Response.Metadata))
	addLine(extra, lookupexpand.LinkedFrom, linkedFrom(linkedFromWait).line)
	if anchor != "" {
		extra["section"] = "#" + anchor
		addReadWarning(extra, section, result.Response.Metadata)
		return text(mcpfmt.FullWith(result, docframe.Frame(section), extra, mcpfmt.FetchKeys...))
	}
	return t.fullOrOutline(ctx, &fetched{target: target, docURL: docURL, result: result, extra: extra}, args)
}

func addLine(extra map[string]string, key, line string) {
	if line != "" {
		extra[key] = line
	}
}

// addReadWarning adds the steering findings in text to extra, if any: rules
// change after a write, so a read re-checks.
func addReadWarning(extra map[string]string, text string, meta map[string]string) {
	if w := contentcheck.ReadWarning(text, meta); w != "" {
		extra[contentcheck.WarningKey] = w
	}
}

// fetched is an ok, textual FETCH answer on its way to the agent.
type fetched struct {
	target Target
	docURL string
	result fetch.Result
	extra  map[string]string
}

func (t *Tools) fullOrOutline(ctx context.Context, f *fetched, args FetchArgs) Result {
	meta, body, extra := f.result.Response.Metadata, f.result.Response.Body, f.extra
	// Dedup needs an identity: with version and etag both absent, a changed
	// document would compare equal and be reported as unchanged.
	cur := fetchdedup.Doc{Version: meta["version"], Etag: meta["etag"]}
	key := f.target.Host + f.target.Path
	prev, seenBefore := t.seenLookup(ctx, key)
	if seenBefore && !args.Force && cur.Identified() && prev == cur {
		// Sources and linking documents can change under an unchanged body.
		lines := make([]string, 0, len(extra))
		for _, name := range slices.Sorted(maps.Keys(extra)) {
			lines = append(lines, name+": "+extra[name])
		}
		return text(fetchdedup.UnchangedNotice(cur, lines...))
	}
	if seenBefore && cur.Identified() && prev != cur {
		extra["note"] = fetchdedup.ChangedNote(prev, cur)
	}
	addReadWarning(extra, body, meta)
	// Size gate: a large document answers with its outline unless forced.
	if !args.Force && len(body) >= outline.Threshold {
		extra["mode"] = "outline"
		extra["size"] = fmt.Sprintf("%d bytes, %d lines", len(body), strings.Count(body, "\n")+1)
		return text(mcpfmt.FullWith(f.result, outline.Body(f.docURL, body), extra, mcpfmt.FetchKeys...))
	}
	if cur.Identified() && t.hooks.Seen != nil {
		t.hooks.Seen.Record(ctx, key, cur)
	}
	return text(mcpfmt.FullWith(f.result, docframe.Frame(body), extra, mcpfmt.FetchKeys...))
}

func (t *Tools) seenLookup(ctx context.Context, key string) (fetchdedup.Doc, bool) {
	if t.hooks.Seen == nil {
		return fetchdedup.Doc{}, false
	}
	return t.hooks.Seen.Lookup(ctx, key)
}

// sectionOf slices one section, or names the anchors that do exist.
func sectionOf(body, docURL, anchor string) (string, error) {
	section, ok := mdoutline.Section(body, anchor)
	if ok {
		return section, nil
	}
	available := strings.Join(mdoutline.Anchors(body), ", ")
	if available == "" {
		available = "(document has no headings)"
	}
	return "", fmt.Errorf("section #%s not found in %s; available anchors: %s", anchor, docURL, available)
}

// Resource is one MCP resource read.
type Resource struct {
	MIMEType, Text string
}

// ReadResource answers a resource read: the document, or the #anchor section.
func (t *Tools) ReadResource(ctx context.Context, rawURI string) (Resource, error) {
	docURL, anchor, _ := strings.Cut(rawURI, "#")
	target, err := t.hooks.Resolve(ctx, docURL)
	if err != nil {
		return Resource{}, fmt.Errorf("invalid resource URI %q: %w", rawURI, err)
	}
	if isContextPath(target.Path) {
		primer := t.Context(ctx, docURL)
		if primer.IsError {
			return Resource{}, errors.New(primer.Text)
		}
		return Resource{MIMEType: "text/markdown", Text: hiddentext.Reveal(primer.Text)}, nil
	}
	result, err := t.backend.Fetch(ctx, fetch.FetchRequest{
		Host: target.Host, Path: target.Path, Token: t.readToken(ctx, target.Host),
	})
	if err != nil {
		return Resource{}, fmt.Errorf("fetch %s: %w", docURL, err)
	}
	if result.Response.Status != protocol.StatusOK {
		return Resource{}, fmt.Errorf("%s: %s", docURL, result.Response.Status)
	}
	body := result.Response.Body
	// A binary body reads as a plain text notice, never as mojibake.
	if binaryBody(body) {
		return Resource{MIMEType: "text/plain", Text: nonMarkdownNotice(len(body))}, nil
	}
	if anchor != "" {
		if body, err = sectionOf(body, docURL, anchor); err != nil {
			return Resource{}, err
		}
	}
	// An attached resource reaches the model as a fetch does: framed, flagged.
	text := docframe.Frame(body) + docframe.Flags(body, result.Response.Metadata)
	return Resource{MIMEType: "text/markdown", Text: hiddentext.Reveal(text)}, nil
}
