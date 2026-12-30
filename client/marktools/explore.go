package marktools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/listing"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/docframe"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
)

// exploreSectionCap bounds each section of the card; overflow reads "+N more".
const exploreSectionCap = 10

// ExploreArgs are mark_explore's arguments; Depth zero skips the crawl.
type ExploreArgs struct {
	URL       string
	Relations *graphstore.NeighborhoodOptions
	Depth     int
}

// Explore summarizes a document and its graph neighborhood.
func (t *Tools) Explore(ctx context.Context, args ExploreArgs) Result { //nolint:gocritic // arguments by value, like every tool
	docURL, _, _ := strings.Cut(args.URL, "#")
	target, bad := t.resolve(ctx, docURL)
	if bad != nil {
		return *bad
	}
	doc := fetch.FetchRequest{Host: target.Host, Path: target.Path, Token: t.readToken(ctx, target.Host)}
	result, err := t.backend.Fetch(ctx, doc)
	if err != nil {
		return t.cachedRelations(ctx, target, args.Relations, t.failed(SiteExplore, target.Host, err))
	}
	body := result.Response.Body
	binary := binaryBody(body)
	observed := result
	if binary {
		observed.Response.Body = ""
	}
	scope, scopeErr := t.graphScope(ctx)
	section := graphSection{scope: scope, unavailable: scopeErr, target: target, relations: args.Relations}
	cacheWarning := observe(ctx, scope, &target, observed)
	if result.Response.Status != protocol.StatusOK {
		out := mcpfmt.Full(result, mcpfmt.FetchKeys...)
		if cacheWarning != "" {
			out += mcpfmt.Note(strings.TrimSuffix(cacheWarning, "\n"))
		}
		return t.withRelations(ctx, out, section)
	}
	if binary {
		notice := nonMarkdownNotice(len(body))
		if cacheWarning != "" {
			notice += "\n" + cacheWarning
		}
		out := mcpfmt.FullWith(result, notice, map[string]string{"mode": "binary"}, mcpfmt.FetchKeys...)
		return t.withRelations(ctx, out, section)
	}

	if args.Relations != nil && args.Relations.Cursor != "" {
		return t.withRelations(ctx, mcpfmt.FullWith(result, cacheWarning, nil, mcpfmt.FetchKeys...), section)
	}

	var b strings.Builder
	writeDocumentSections(&b, body)
	b.WriteByte('\n')
	b.WriteString(cacheWarning)
	if args.Depth > 0 {
		section.writeCrawl(ctx, &b, args.Depth)
	}
	if bad := t.writeGraphSection(ctx, &b, section); bad != nil {
		return *bad
	}
	t.writeSiblingsSection(ctx, &b, doc)
	fmt.Fprintf(&b, "\nfetch %s#<anchor> for a section; mark_fetch force=true for the full body\n", docURL)

	extra := map[string]string{"size": fmt.Sprintf("%d bytes, %d lines", len(body), strings.Count(body, "\n")+1)}
	addReadWarning(extra, body, result.Response.Metadata)
	return text(mcpfmt.FullWith(result, b.String(), extra, mcpfmt.FetchKeys...))
}

func (t *Tools) cachedRelations(ctx context.Context, target Target, relations *graphstore.NeighborhoodOptions, unread Result) Result {
	if relations == nil || ctx.Err() != nil {
		return unread
	}
	scope, err := t.graphScope(ctx)
	if err != nil {
		unread.Text += fmt.Sprintf("; relations: %v", err)
		return unread
	}
	scope.seed(ctx, target)
	section := graphSection{scope: scope, target: target, relations: relations}
	incoming := heldIncoming(errors.New("the document was not read"))
	found, rows, err := section.queryRelations(ctx, &incoming)
	if err != nil {
		unread.Text += fmt.Sprintf("; query relations: %v", err)
		return unread
	}
	if rows == 0 {
		return unread
	}
	return text(unread.Text + "\n\n" + found)
}

func (t *Tools) withRelations(ctx context.Context, out string, g graphSection) Result {
	if g.relations == nil {
		return text(out)
	}
	if g.scope != nil {
		g.scope.seed(ctx, g.target)
	}
	var b strings.Builder
	b.WriteString(out + "\n")
	if bad := t.writeGraphSection(ctx, &b, g); bad != nil {
		return *bad
	}
	return text(b.String())
}

func observe(ctx context.Context, scope *GraphScope, target *Target, result fetch.Result) string {
	if scope == nil {
		return ""
	}
	read := graph.FetchResult{Status: result.Response.Status, Body: result.Response.Body, Metadata: result.Response.Metadata}
	if read.Status == protocol.StatusOK {
		var err error
		if scope.ResolveRead != nil {
			read, err = scope.ResolveRead(ctx, target.NodeURL, result)
		}
		scope.seed(ctx, *target)
		if err != nil {
			return fmt.Sprintf("graph cache read failed: %v\n", err)
		}
	}
	seen := observed{*target, read}
	if err := scope.record([]observed{seen}); err != nil {
		return fmt.Sprintf("graph cache save failed: %v\n", err)
	}
	return ""
}

// writeDocumentSections writes what the body alone tells: outline, opening, links.
func writeDocumentSections(b *strings.Builder, body string) {
	b.WriteString("## Outline\n")
	if tree := mdoutline.Outline(body); tree != "" {
		cappedList(b, strings.Split(strings.TrimRight(tree, "\n"), "\n"), exploreSectionCap, "headings")
	} else {
		b.WriteString("(no headings)\n")
	}
	if para := mdoutline.OpeningParagraph(body); para != "" {
		b.WriteString("\n## Opening\n")
		b.WriteString(docframe.Frame(para))
	}
	out := linkLines(body)
	fmt.Fprintf(b, "\n## Outbound links (%d)\n", len(out))
	if len(out) == 0 {
		b.WriteString("(none)\n")
		return
	}
	cappedList(b, out, exploreSectionCap, "links")
}

type graphSection struct {
	scope       *GraphScope
	unavailable error
	target      Target
	relations   *graphstore.NeighborhoodOptions
}

func (g *graphSection) writeCrawl(ctx context.Context, b *strings.Builder, depth int) {
	b.WriteString("## Crawl\n")
	if g.scope == nil {
		fmt.Fprintf(b, "(%v)\n\n", g.unavailable)
		return
	}
	found, err := g.scope.crawl(ctx, &g.target, depth)
	if err != nil {
		found = fmt.Sprintf("(crawl failed: %v)\n", err)
	}
	b.WriteString(found + "\n")
}

func (t *Tools) writeGraphSection(ctx context.Context, b *strings.Builder, g graphSection) *Result {
	if g.scope == nil {
		section := "Backlinks"
		if g.relations != nil {
			section = "Relations"
		}
		fmt.Fprintf(b, "## %s\n(%v)\n", section, g.unavailable)
		return nil
	}
	if g.relations == nil {
		incoming := t.askIncoming(ctx, g.target)
		b.WriteString(incoming.note)
		b.WriteString(mcpfmt.FormatExploreBacklinks(incoming.over(g.scope.Store).BacklinksEnriched(g.target.NodeURL), incoming.listed != nil))
		return nil
	}
	var incoming incomingLinks
	if g.relations.Direction != graphstore.NeighborhoodOutgoing {
		incoming = t.askIncoming(ctx, g.target)
	}
	found, _, err := g.queryRelations(ctx, &incoming)
	if err != nil {
		bad := failure("query relations: %v", err)
		return &bad
	}
	b.WriteString(found)
	return nil
}

func (g *graphSection) queryRelations(ctx context.Context, incoming *incomingLinks) (found string, rows int, err error) {
	if g.relations.Direction != graphstore.NeighborhoodOutgoing {
		found = incoming.note + g.scope.Store.RevalidateBacklinks(ctx, g.target.NodeURL, incoming.listed, g.scope.Fetch)
	}
	page, err := incoming.over(g.scope.Store).Neighborhood(g.target.NodeURL, *g.relations)
	if err != nil {
		return "", 0, err
	}
	return found + mcpfmt.FormatNeighborhood(g.target.NodeURL, page), page.TotalRows, nil
}

// writeSiblingsSection lists the document's directory. A failed LIST degrades
// to a note, never an error.
func (t *Tools) writeSiblingsSection(ctx context.Context, b *strings.Builder, doc fetch.FetchRequest) {
	dir := doc.Path[:strings.LastIndex(doc.Path, "/")+1]
	self := doc.Path[strings.LastIndex(doc.Path, "/")+1:]

	fmt.Fprintf(b, "\n## Siblings in %s", dir)
	// Two past the cap: the document itself is one entry, and one more is what
	// tells "exactly the cap" from "more than the cap".
	result, err := t.backend.List(ctx, fetch.ListRequest{Host: doc.Host, Path: dir, Token: doc.Token, PageSize: exploreSectionCap + 2})
	if err != nil || result.Response.Status != protocol.StatusOK {
		b.WriteString("\n(listing unavailable)\n")
		return
	}
	page, err := listing.ParsePage(dir, result.Response, "")
	if err != nil || len(page.Invalid) > 0 {
		b.WriteString("\n(listing unavailable)\n")
		return
	}
	var lines []string
	for _, entry := range page.Entries {
		name := entry.Name
		if entry.IsDir {
			name += "/"
		}
		if name != self {
			lines = append(lines, "- "+name)
		}
	}
	if page.Complete {
		fmt.Fprintf(b, " (%d)\n", len(lines))
	} else {
		b.WriteString(" (first page)\n")
	}
	if len(lines) == 0 {
		b.WriteString("(none)\n")
		return
	}
	cappedList(b, lines, exploreSectionCap, "siblings")
}
