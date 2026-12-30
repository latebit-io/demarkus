// Package mdoutline splits a markdown body into heading sections and slugs
// their anchors. It is the one section rule for every surface: the client's
// url#anchor fetch and the server's LOOKUP body match must agree on section
// boundaries, so both call this package and nothing else.
package mdoutline

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Heading describes one heading in a markdown body and the section it opens.
type Heading struct {
	Level  int    // 1-6
	Text   string // rendered heading text (inline markup stripped)
	Anchor string // GitHub-style slug, deduplicated with -1, -2, ... suffixes
	Start  int    // byte offset of the heading's line start
	End    int    // byte offset where the section ends (next heading of level <= Level, or len(body))
	Lines  int    // line count of the section span [Start, End)
}

// Headings parses body as markdown and returns all headings in document
// order: ATX and setext, never # lines inside fences or indented code.
// Each helper reparses; bodies are small enough that sharing state buys nothing.
func Headings(body string) []Heading { return Parse(body).Headings }

// Document is one bounded block parse, shared by its readers.
type Document struct {
	Headings []Heading
	src      []byte
	root     ast.Node
	context  parser.Context
}

// Parse reads body's blocks and headings; Inlines reads the rest.
func Parse(body string) *Document {
	d := &Document{src: []byte(body), context: parser.NewContext()}
	d.root = blockParser.Parse(blankRunReader{text.NewReader(d.src)}, parser.WithContext(d.context))
	d.Headings = headings(d.root, d.src, d.context)
	return d
}

func headings(doc ast.Node, src []byte, pc parser.Context) []Heading {
	var hs []Heading
	walk(doc, func(n ast.Node, entering bool) ast.WalkStatus {
		if !entering {
			return ast.WalkContinue
		}
		h, ok := n.(*ast.Heading)
		if !ok {
			return ast.WalkContinue
		}
		lines := h.Lines()
		if lines.Len() == 0 {
			// Empty heading ("#" with no text): nothing to slice or anchor.
			return ast.WalkContinue
		}
		start := lines.At(0).Start
		for start > 0 && src[start-1] != '\n' {
			start--
		}
		hs = append(hs, Heading{
			Level: h.Level,
			Text:  headingText(h, src, pc),
			Start: start,
		})
		return ast.WalkContinue
	})

	used := make(map[string]bool, len(hs))
	suffix := make(map[string]int)
	for i := range hs {
		s := Slug(hs[i].Text)
		a := s
		for used[a] {
			suffix[s]++
			a = s + "-" + strconv.Itoa(suffix[s])
		}
		used[a] = true
		hs[i].Anchor = a
	}

	for i := range hs {
		end := len(src)
		for j := i + 1; j < len(hs); j++ {
			if hs[j].Level <= hs[i].Level {
				end = hs[j].Start
				break
			}
		}
		hs[i].End = end
		hs[i].Lines = countLines(src[hs[i].Start:end])
	}
	return hs
}

// walk is ast.Walk for a callback that cannot fail.
func walk(n ast.Node, visit func(n ast.Node, entering bool) ast.WalkStatus) {
	err := ast.Walk(n, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		return visit(n, entering), nil
	})
	if err != nil {
		// Unreachable: ast.Walk fails only when its callback does.
		panic("mdoutline: ast.Walk: " + err.Error())
	}
}

// Slug converts heading text to a GitHub-style anchor: lowercase, spaces to
// hyphens, everything but letters, numbers, underscore, and hyphen removed.
// Duplicate suffixes are Headings' job, since they depend on the whole body.
func Slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '-':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}
	return b.String()
}

// Section returns the heading line and subtree opened by anchor (leading '#'
// optional, case-insensitive). Raw heading text is re-slugged as a fallback so
// agents can pass "Problem Statement" instead of the slug.
func Section(body, anchor string) (string, bool) {
	h, found := Find(Headings(body), anchor)
	if !found {
		return "", false
	}
	return body[h.Start:h.End], true
}

// Find is Section's match rule over already parsed headings: the anchor as
// written (leading '#' optional, case-insensitive), then its re-slugged form.
func Find(headings []Heading, anchor string) (Heading, bool) {
	want := strings.TrimPrefix(strings.TrimSpace(anchor), "#")
	for _, h := range headings {
		if strings.EqualFold(h.Anchor, want) {
			return h, true
		}
	}
	slugged := Slug(want)
	for _, h := range headings {
		if h.Anchor == slugged {
			return h, true
		}
	}
	return Heading{}, false
}

// Outline renders the heading tree as an indented list with anchors and
// section line counts. Returns "" for a body with no headings.
func Outline(body string) string {
	hs := Headings(body)
	if len(hs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, h := range hs {
		fmt.Fprintf(&b, "%s- %s (#%s, %d lines)\n", strings.Repeat("  ", h.Level-1), h.Text, h.Anchor, h.Lines)
	}
	return b.String()
}

// OpeningParagraph returns the first top-level paragraph of body as raw
// markdown, or "" when the document has none. A GFM table is not one.
func OpeningParagraph(body string) string {
	src := []byte(body)
	doc := goldmark.New(goldmark.WithExtensions(extension.Table)).Parser().Parse(text.NewReader(src))
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		p, ok := n.(*ast.Paragraph)
		if !ok {
			continue
		}
		lines := p.Lines()
		if lines.Len() == 0 {
			return ""
		}
		start := lines.At(0).Start
		stop := lines.At(lines.Len() - 1).Stop
		return strings.TrimSpace(string(src[start:stop]))
	}
	return ""
}

// Anchors returns the anchor of every heading in body, in document order.
func Anchors(body string) []string {
	hs := Headings(body)
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = h.Anchor
	}
	return out
}

// countLines counts the lines in span; a trailing partial line counts.
func countLines(span []byte) int {
	if len(span) == 0 {
		return 0
	}
	n := bytes.Count(span, []byte{'\n'})
	if span[len(span)-1] != '\n' {
		n++
	}
	return n
}

// Segment is a byte range [Start, Stop) of the body.
type Segment struct{ Start, Stop int }

// ProseSegments are the body's text ranges in document order: what a reader
// reads as words, never code, raw HTML, autolinks, link targets, reference
// labels or definitions. Editors that rewrite prose touch only these.
func ProseSegments(body string) []Segment {
	src := []byte(body)
	doc := goldmark.DefaultParser().Parse(text.NewReader(src))
	var segs []Segment
	walk(doc, func(n ast.Node, entering bool) ast.WalkStatus {
		if !entering {
			return ast.WalkContinue
		}
		switch v := n.(type) {
		case *ast.CodeSpan, *ast.RawHTML, *ast.AutoLink, *ast.HTMLBlock, *ast.FencedCodeBlock, *ast.CodeBlock:
			return ast.WalkSkipChildren
		case *ast.Link:
			if isLabel(v.Reference) {
				return ast.WalkSkipChildren
			}
		case *ast.Image:
			if isLabel(v.Reference) {
				return ast.WalkSkipChildren
			}
		case *ast.Text:
			segs = append(segs, Segment{Start: v.Segment.Start, Stop: v.Segment.Stop})
		}
		return ast.WalkContinue
	})
	return segs
}

// isLabel reports a reference whose text is its label ([a], [a][]):
// rewriting the text would part it from its definition.
func isLabel(r *ast.ReferenceLink) bool {
	return r != nil && r.Type != ast.ReferenceLinkFull
}

// IsParagraph reports whether s parses as exactly one paragraph, so set
// between blank lines it adds that and nothing else (no fence, no definition).
func IsParagraph(s string) bool {
	doc := goldmark.DefaultParser().Parse(text.NewReader([]byte(s)))
	_, ok := doc.FirstChild().(*ast.Paragraph)
	return ok && doc.FirstChild().NextSibling() == nil
}

// CodeSegments are the body's code ranges in document order: fenced and
// indented block lines, and code span text. Editors that must leave code
// alone skip them, so every surface agrees on what code is.
func CodeSegments(body string) []Segment {
	src := []byte(body)
	doc := goldmark.DefaultParser().Parse(text.NewReader(src))
	var segs []Segment
	walk(doc, func(n ast.Node, entering bool) ast.WalkStatus {
		if !entering {
			return ast.WalkContinue
		}
		switch v := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			lines := v.Lines()
			for i := 0; i < lines.Len(); i++ {
				l := lines.At(i)
				segs = append(segs, Segment{Start: l.Start, Stop: l.Stop})
			}
		case *ast.CodeSpan:
			for c := v.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					segs = append(segs, Segment{Start: t.Segment.Start, Stop: t.Segment.Stop})
				}
			}
			return ast.WalkSkipChildren
		}
		return ast.WalkContinue
	})
	return segs
}
