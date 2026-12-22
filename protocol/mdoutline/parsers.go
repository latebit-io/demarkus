package mdoutline

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	maxOpenBlocks      = 100
	maxReferenceLines  = 4 << 10
	maxInlineCost      = 1 << 20
	inlineMarkupBytes  = "\\`*_[]!<"
	defaultTransformer = 100
)

var (
	blockParser = parser.NewParser(
		parser.WithBlockParsers(cappedBlockParsers()...),
		parser.WithParagraphTransformers(util.Prioritized(windowedReferences{parser.LinkReferenceParagraphTransformer}, defaultTransformer)),
	)
	inlineParser = parser.NewParser(
		parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
	)
)

func cappedBlockParsers() []util.PrioritizedValue {
	parsers := parser.DefaultBlockParsers()
	for i := range parsers {
		switch parsers[i].Value {
		case parser.NewListParser(), parser.NewBlockquoteParser():
			parsers[i].Value = cappedContainer{parsers[i].Value.(parser.BlockParser)}
		}
	}
	return parsers
}

type cappedContainer struct{ parser.BlockParser }

func (c cappedContainer) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	if len(pc.OpenedBlocks()) >= maxOpenBlocks {
		return nil, parser.NoChildren
	}
	return c.BlockParser.Open(parent, reader, pc)
}

type windowedReferences struct{ parser.ParagraphTransformer }

func (w windowedReferences) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	for {
		lines := node.Lines()
		cut := referenceWindow(lines, reader.Source())
		if cut == lines.Len() {
			w.ParagraphTransformer.Transform(node, reader, pc)
			return
		}
		head := ast.NewParagraph()
		head.Lines().AppendAll(lines.Sliced(0, cut))
		node.Parent().InsertBefore(node.Parent(), node, head)
		w.ParagraphTransformer.Transform(head, reader, pc)
		lines.SetSliced(cut, lines.Len())
		if head.Parent() != nil {
			head.Lines().AppendAll(lines.Sliced(0, lines.Len()))
			node.SetLines(head.Lines())
			head.Parent().RemoveChild(head.Parent(), head)
			return
		}
	}
}

func referenceWindow(lines *text.Segments, src []byte) int {
	if lines.Len() <= maxReferenceLines {
		return lines.Len()
	}
	for i := maxReferenceLines; i > 0; i-- {
		line := lines.At(i)
		value := util.TrimLeftSpace(line.Value(src))
		if bytes.HasPrefix(value, []byte{'['}) && bytes.Contains(value, []byte("]:")) {
			return i
		}
	}
	return maxReferenceLines
}

type headingContext struct {
	parser.Context
	document parser.Context
}

func (c headingContext) Reference(label string) (parser.Reference, bool) {
	return c.document.Reference(label)
}

type blankRunReader struct{ text.Reader }

func (r blankRunReader) AdvanceLine() {
	for {
		r.Reader.AdvanceLine()
		_, line := r.Position()
		if line.Start >= line.Stop || line.Stop >= len(r.Source()) {
			return
		}
		next, _, _ := bytes.Cut(r.Source()[line.Stop:], []byte{'\n'})
		if !util.IsBlank(r.Value(line)) || !util.IsBlank(next) {
			return
		}
	}
}

func headingText(h *ast.Heading, src []byte, document parser.Context) string {
	raw := h.Lines().Value(src)
	var b strings.Builder
	markup := 0
	for _, c := range raw {
		if strings.IndexByte(inlineMarkupBytes, c) >= 0 {
			markup++
		}
	}
	if markup == 0 || markup*len(raw) > maxInlineCost {
		for _, line := range h.Lines().Sliced(0, h.Lines().Len()) {
			line = line.TrimRightSpace(src)
			b.Write(line.Value(src))
		}
		return b.String()
	}
	pc := headingContext{Context: parser.NewContext(), document: document}
	walk(inlineParser.Parse(text.NewReader(raw), parser.WithContext(pc)), func(n ast.Node, entering bool) ast.WalkStatus {
		if t, ok := n.(*ast.Text); ok && entering {
			b.Write(t.Segment.Value(raw))
		}
		return ast.WalkContinue
	})
	return b.String()
}
