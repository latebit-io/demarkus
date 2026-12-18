package marktools

import (
	"context"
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

// ExploreArgs are mark_explore's arguments. Relations switches the graph
// section from backlinks to a page of the document's neighborhood.
type ExploreArgs struct {
	URL       string
	Relations *RelationsArgs
}

// RelationsArgs page through a document's relations.
type RelationsArgs struct {
	Options graphstore.NeighborhoodOptions
	// Revalidate refreshes the linking sources first; incoming relations need it.
	Revalidate bool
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
		return t.failed(SiteExplore, target.Host, err)
	}
	body := result.Response.Body
	binary := binaryBody(body)
	observed := result
	if binary {
		observed.Response.Body = ""
	}
	scope, _ := t.graphScope(ctx)
	cacheWarning := observe(ctx, scope, &target, observed)
	if result.Response.Status != protocol.StatusOK {
		out := mcpfmt.Full(result, mcpfmt.FetchKeys...)
		if cacheWarning != "" {
			out += mcpfmt.Note(strings.TrimSuffix(cacheWarning, "\n"))
		}
		return text(out)
	}
	if binary {
		notice := nonMarkdownNotice(len(body))
		if cacheWarning != "" {
			notice += "\n" + cacheWarning
		}
		return text(mcpfmt.FullWith(result, notice, map[string]string{"mode": "binary"}, mcpfmt.FetchKeys...))
	}

	var b strings.Builder
	writeDocumentSections(&b, body)
	b.WriteByte('\n')
	b.WriteString(cacheWarning)
	if bad := t.writeGraphSection(ctx, &b, graphSection{scope: scope, target: target, relations: args.Relations}); bad != nil {
		return *bad
	}
	t.writeSiblingsSection(ctx, &b, doc)
	fmt.Fprintf(&b, "\nfetch %s#<anchor> for a section; mark_fetch force=true for the full body\n", docURL)

	extra := map[string]string{"size": fmt.Sprintf("%d bytes, %d lines", len(body), strings.Count(body, "\n")+1)}
	addReadWarning(extra, body, result.Response.Metadata)
	return text(mcpfmt.FullWith(result, b.String(), extra, mcpfmt.FetchKeys...))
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

// graphSection is what the card's graph part needs.
type graphSection struct {
	scope     *GraphScope
	target    Target
	relations *RelationsArgs
}

// writeGraphSection writes backlinks, or a page of relations when asked. A
// relations query that fails is the one graph problem that fails the card.
func (t *Tools) writeGraphSection(ctx context.Context, b *strings.Builder, g graphSection) *Result {
	if g.scope == nil {
		section := "Backlinks"
		if g.relations != nil {
			section = "Relations"
		}
		fmt.Fprintf(b, "## %s\n(graph store unavailable)\n", section)
		return nil
	}
	if g.relations == nil {
		b.WriteString(mcpfmt.FormatExploreBacklinks(g.scope.Store.BacklinksEnriched(g.target.NodeURL)))
		return nil
	}
	if g.relations.Revalidate {
		b.WriteString(g.scope.Store.RevalidateBacklinks(ctx, g.target.NodeURL, g.scope.Fetch))
	}
	page, err := g.scope.Store.Neighborhood(g.target.NodeURL, g.relations.Options)
	if err != nil {
		bad := failure("query relations: %v", err)
		return &bad
	}
	b.WriteString(mcpfmt.FormatNeighborhood(g.target.NodeURL, page))
	return nil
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
