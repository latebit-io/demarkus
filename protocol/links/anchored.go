package links

import (
	"strings"

	"github.com/latebit-io/demarkus/protocol/mdoutline"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"
)

// AnchoredLink is a body link, its label and section anchor.
type AnchoredLink struct {
	Dest     string // destination, fragment stripped (same filtering as Extract)
	Fragment string // destination fragment (no '#'), "" for the whole document
	Label    string // rendered link text, "" for [](x.md)
	Anchor   string // enclosing section anchor (no '#'), "" above the first heading
}

// AnchoredLinks matches Extract, with destinations unescaped.
func AnchoredLinks(body string) []AnchoredLink { return AnchoredIn(mdoutline.Parse(body)) }

// AnchoredIn is AnchoredLinks for a body already parsed.
func AnchoredIn(doc *mdoutline.Document) []AnchoredLink {
	hs, anchor := doc.Headings, ""
	var out []AnchoredLink
	doc.Inlines(']', func(blockStart int, src []byte, inline ast.Node) {
		for len(hs) > 0 && hs[0].Start <= blockStart {
			anchor, hs = hs[0].Anchor, hs[1:]
		}
		walk(inline, func(n ast.Node, entering bool) ast.WalkStatus {
			link, ok := n.(*ast.Link)
			if !ok || !entering {
				return ast.WalkContinue
			}
			dest, fragment, _ := strings.Cut(unescaped(link.Destination), "#")
			if dest != "" {
				_, _, label := brackets(link, src)
				out = append(out, AnchoredLink{Dest: dest, Fragment: fragment, Label: label, Anchor: anchor})
			}
			return ast.WalkContinue
		})
	})
	return out
}

func unescaped(dest []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(dest))))
}
