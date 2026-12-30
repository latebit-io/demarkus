package mdoutline

import (
	"bytes"
	"cmp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const maxLinkTarget = 1 << 10

var (
	linkParser = parser.NewLinkParser()
	tagParsers = []parser.InlineParser{parser.NewAutoLinkParser(), parser.NewRawHTMLParser()}
)

// Inlines visits the bounded inline parse of blocks holding marker.
func (d *Document) Inlines(marker byte, visit func(blockStart int, src []byte, inline ast.Node)) {
	walk(d.root, func(n ast.Node, entering bool) ast.WalkStatus {
		if !entering || n.Type() != ast.TypeBlock || n.IsRaw() || n.Lines().Len() == 0 {
			return ast.WalkContinue
		}
		raw := n.Lines().Value(d.src)
		if bytes.IndexByte(raw, marker) < 0 {
			return ast.WalkContinue
		}
		inlineWindows(raw, d.context, func(src, parsed []byte) {
			if bytes.IndexByte(src, marker) >= 0 {
				inline := headingContext{Context: parser.NewContext(), document: d.context}
				visit(n.Lines().At(0).Start, src, inlineParser.Parse(text.NewReader(parsed), parser.WithContext(inline)))
			}
		})
		return ast.WalkContinue
	})
}

func inlineWindows(raw []byte, document parser.Context, visit func(src, parsed []byte)) {
	markup := 0
	for _, c := range raw {
		markup += markupByte(c)
	}
	if markup*len(raw) <= maxInlineCost {
		visit(raw, raw)
		return
	}
	b := scanInline(raw, document)
	for start := 0; start < len(raw); {
		end, parsed := b.window(start)
		if util.IsSpace(parsed[0]) {
			parsed = append([]byte{'.'}, parsed[1:]...)
		}
		visit(raw[start:end], parsed)
		start = end
	}
}

type inlineBlock struct {
	raw    []byte
	ends   []int
	markup []int
}

type inlineScan struct {
	*inlineBlock
	lastTicks map[int]int
	open      []int
	lastLink  int
	link      []byte
	lineEnd   int
	reader    text.Reader
	context   parser.Context
}

func scanInline(raw []byte, document parser.Context) *inlineBlock {
	b := &inlineBlock{raw: raw, ends: make([]int, len(raw)), markup: make([]int, len(raw)+1)}
	for i, c := range raw {
		b.markup[i+1] = b.markup[i] + markupByte(c)
	}
	s := inlineScan{
		inlineBlock: b, lastTicks: map[int]int{}, lastLink: -1,
		reader: text.NewReader(raw), context: headingContext{Context: parser.NewContext(), document: document},
	}
	for i := 0; i < len(raw); {
		n := ticks(raw[i:])
		if n > 0 {
			s.lastTicks[n] = i
		}
		i += max(n, 1)
	}
	for i := 0; i < len(raw); {
		i = s.step(i)
	}
	return b
}

func (s *inlineScan) step(i int) int {
	switch s.raw[i] {
	case '\\':
		if escapes(s.raw, i) {
			return i + 2
		}
	case '`':
		n := ticks(s.raw[i:])
		if s.lastTicks[n] <= i {
			return i + n
		}
		s.ends[i] = codeSpanEnd(s.raw, i+n, n)
		return s.ends[i]
	case '<':
		if end := s.tagEnd(i); end > 0 {
			s.ends[i] = end
			return end
		}
	case '!':
		if i+1 < len(s.raw) && s.raw[i+1] == '[' {
			s.open = append(s.open, i)
			return i + 2
		}
	case '[':
		s.open = append(s.open, i)
	case ']':
		if top := len(s.open) - 1; top >= 0 {
			start := s.open[top]
			s.open = s.open[:top]
			s.ends[start] = s.linkEnd(start, i)
			return s.ends[start]
		}
	}
	return i + 1
}

func (s *inlineScan) tagEnd(i int) int {
	if i >= s.lineEnd {
		s.lineEnd = len(s.raw)
		if n := bytes.IndexByte(s.raw[i:], '\n'); n >= 0 {
			s.lineEnd = i + n + 1
		}
	}
	for _, tag := range tagParsers {
		s.reader.SetPosition(0, text.NewSegment(i, s.lineEnd))
		s.reader.Advance(0)
		if tag.Parse(nil, s.reader, s.context) != nil {
			_, rest := s.reader.Position()
			return rest.Start
		}
	}
	return 0
}

func (s *inlineScan) linkEnd(start, closing int) int {
	next, image := closing+1, s.raw[start] == '!'
	if next == len(s.raw) || s.raw[next] != '(' && s.raw[next] != '[' || !image && s.lastLink > start {
		return next
	}
	s.link = append(append(s.link[:0], '['), s.raw[closing:min(closing+maxLinkTarget, len(s.raw))]...)
	reader, label := text.NewReader(s.link), ast.NewParagraph()
	label.AppendChild(label, linkParser.Parse(label, reader, s.context))
	if linkParser.Parse(label, reader, s.context) == nil {
		return next
	}
	if !image {
		s.lastLink = start
	}
	_, rest := reader.Position()
	return closing + rest.Start - 1
}

func (b *inlineBlock) window(start int) (end int, parsed []byte) {
	gap := 0
	for i := start; i < len(b.raw); {
		next := b.unitEnd(i)
		if b.cost(start, next) > maxInlineCost {
			if i > start {
				end = cmp.Or(gap, i)
				return end, b.raw[start:end]
			}
			if b.raw[i] == '`' || b.raw[i] == '<' {
				return next, b.raw[start:next]
			}
			if parsed := b.plainLabel(start, next); parsed != nil {
				return next, parsed
			}
			next = i + 1
			if b.raw[i] == '!' {
				next++
			}
		}
		i = next
		if c := b.raw[i-1]; c == ' ' || c == '\n' || c == ')' {
			gap = i
		}
	}
	return len(b.raw), b.raw[start:]
}

func (b *inlineBlock) unitEnd(i int) int {
	switch {
	case b.ends[i] > 0:
		return b.ends[i]
	case escapes(b.raw, i):
		return i + 2
	}
	return i + 1
}

func (b *inlineBlock) cost(start, end int) int {
	return (b.markup[end] - b.markup[start]) * (end - start)
}

func (b *inlineBlock) plainLabel(start, end int) []byte {
	label := start + bytes.IndexByte(b.raw[start:end], '[') + 1
	if label > start+2 || label == start {
		return nil
	}
	closing := label
	for closing < end && b.raw[closing] != ']' {
		if b.raw[closing] == '[' {
			return nil
		}
		closing = b.unitEnd(closing)
	}
	outside := b.markup[label] - b.markup[start] + b.markup[end] - b.markup[closing]
	if closing >= end || outside*(end-start) > maxInlineCost {
		return nil
	}
	parsed := bytes.Clone(b.raw[start:end])
	for i := label; i < closing; i++ {
		parsed[i-start] = 'x'
	}
	return parsed
}

func markupByte(c byte) int {
	if strings.IndexByte(inlineMarkupBytes, c) >= 0 {
		return 1
	}
	return 0
}

func ticks(raw []byte) int {
	return len(raw) - len(bytes.TrimLeft(raw, "`"))
}

func codeSpanEnd(raw []byte, from, n int) int {
	for {
		from += bytes.IndexByte(raw[from:], '`')
		run := ticks(raw[from:])
		from += run
		if run == n {
			return from
		}
	}
}

func escapes(raw []byte, i int) bool {
	return raw[i] == '\\' && i+1 < len(raw) && util.IsPunct(raw[i+1])
}
