package mdoutline

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const sampleDoc = `# Title

Opening paragraph spanning
two lines.

## Setup

Setup body.

### Details

Detail body.

## Usage

Usage body.
`

func TestHeadings(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		levels  []int
		anchors []string
	}{
		{
			"atx tree",
			sampleDoc,
			[]int{1, 2, 3, 2},
			[]string{"title", "setup", "details", "usage"},
		},
		{
			"setext headings",
			"Title\n=====\n\nbody\n\nSection\n-------\n\nmore\n",
			[]int{1, 2},
			[]string{"title", "section"},
		},
		{
			"hash inside code fence is not a heading",
			"# Real\n\n```\n# not a heading\n## also not\n```\n\n## After\n",
			[]int{1, 2},
			[]string{"real", "after"},
		},
		{
			"hash inside tilde fence is not a heading",
			"# Real\n\n~~~sh\n# comment\n~~~\n",
			[]int{1},
			[]string{"real"},
		},
		{
			"hash in indented code block is not a heading",
			"# Real\n\n    # indented code\n",
			[]int{1},
			[]string{"real"},
		},
		{
			"duplicate headings get suffixed anchors",
			"## Notes\n\n## Notes\n\n## Notes\n",
			[]int{2, 2, 2},
			[]string{"notes", "notes-1", "notes-2"},
		},
		{
			"duplicate collides with explicit -1 heading",
			"## Notes\n\n## Notes\n\n## Notes-1\n",
			[]int{2, 2, 2},
			[]string{"notes", "notes-1", "notes-1-1"},
		},
		{
			"empty body",
			"",
			nil,
			nil,
		},
		{
			"no headings",
			"just a paragraph\n",
			nil,
			nil,
		},
		{
			"empty atx heading is skipped",
			"#\n\n## Real\n",
			[]int{2},
			[]string{"real"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hs := Headings(tt.body)
			var levels []int
			var anchors []string
			for _, h := range hs {
				levels = append(levels, h.Level)
				anchors = append(anchors, h.Anchor)
			}
			if !reflect.DeepEqual(levels, tt.levels) {
				t.Errorf("levels = %v, want %v", levels, tt.levels)
			}
			if !reflect.DeepEqual(anchors, tt.anchors) {
				t.Errorf("anchors = %v, want %v", anchors, tt.anchors)
			}
		})
	}
}

func TestHeadingSpans(t *testing.T) {
	hs := Headings(sampleDoc)
	if len(hs) != 4 {
		t.Fatalf("got %d headings, want 4", len(hs))
	}

	// Title (level 1) spans the whole document.
	if hs[0].Start != 0 || hs[0].End != len(sampleDoc) {
		t.Errorf("title span = [%d, %d), want [0, %d)", hs[0].Start, hs[0].End, len(sampleDoc))
	}
	// Setup (level 2) includes its Details subsection and ends at Usage.
	setup := sampleDoc[hs[1].Start:hs[1].End]
	if !strings.HasPrefix(setup, "## Setup") {
		t.Errorf("setup span starts with %q", setup[:20])
	}
	if !strings.Contains(setup, "### Details") {
		t.Error("setup span should include the Details subsection")
	}
	if strings.Contains(setup, "## Usage") {
		t.Error("setup span should end before Usage")
	}
	// Usage (last section) runs to EOF.
	if hs[3].End != len(sampleDoc) {
		t.Errorf("usage End = %d, want %d", hs[3].End, len(sampleDoc))
	}
}

func TestHeadingLines(t *testing.T) {
	hs := Headings("## A\n\nline1\nline2\n\n## B\nno trailing newline")
	if len(hs) != 2 {
		t.Fatalf("got %d headings, want 2", len(hs))
	}
	if hs[0].Lines != 5 {
		t.Errorf("section A lines = %d, want 5", hs[0].Lines)
	}
	if hs[1].Lines != 2 {
		t.Errorf("section B lines = %d, want 2 (trailing partial line counts)", hs[1].Lines)
	}
}

func TestSlug(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"simple", "Problem", "problem"},
		{"spaces to hyphens", "Problem Statement", "problem-statement"},
		{"punctuation removed", "What's next?", "whats-next"},
		{"em dash removed, double hyphen kept", "W1 — outline mode", "w1--outline-mode"},
		{"slash removed", "outline/section mode", "outlinesection-mode"},
		{"underscores kept", "mark_fetch tool", "mark_fetch-tool"},
		{"hyphens kept", "size-adaptive", "size-adaptive"},
		{"unicode letters kept", "Über uns", "über-uns"},
		{"digits kept", "Phase 2 plan", "phase-2-plan"},
		{"only punctuation", "!!!", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Slug(tt.text); got != tt.want {
				t.Errorf("Slug(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestHeadingTextWithInlineCode(t *testing.T) {
	hs := Headings("## The `mark_fetch` tool\n")
	if len(hs) != 1 {
		t.Fatalf("got %d headings, want 1", len(hs))
	}
	if hs[0].Text != "The mark_fetch tool" {
		t.Errorf("text = %q, want backtick content without backticks", hs[0].Text)
	}
	if hs[0].Anchor != "the-mark_fetch-tool" {
		t.Errorf("anchor = %q, want the-mark_fetch-tool", hs[0].Anchor)
	}
}

func TestSection(t *testing.T) {
	tests := []struct {
		name         string
		anchor       string
		wantFound    bool
		wantPrefix   string
		wantContains string
		wantExcludes string
	}{
		{"exact anchor", "setup", true, "## Setup", "### Details", "## Usage"},
		{"leading hash stripped", "#setup", true, "## Setup", "", ""},
		{"case insensitive", "SETUP", true, "## Setup", "", ""},
		{"raw heading text re-slugged", "Opening paragraph", false, "", "", ""},
		{"raw text matches heading", "Details", true, "### Details", "", ""},
		{"last section runs to eof", "usage", true, "## Usage", "Usage body.", ""},
		{"missing anchor", "nope", false, "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := Section(sampleDoc, tt.anchor)
			if found != tt.wantFound {
				t.Fatalf("found = %v, want %v", found, tt.wantFound)
			}
			if !found {
				return
			}
			if !strings.HasPrefix(got, tt.wantPrefix) {
				t.Errorf("section starts with %q, want prefix %q", got[:min(len(got), 30)], tt.wantPrefix)
			}
			if tt.wantContains != "" && !strings.Contains(got, tt.wantContains) {
				t.Errorf("section should contain %q", tt.wantContains)
			}
			if tt.wantExcludes != "" && strings.Contains(got, tt.wantExcludes) {
				t.Errorf("section should not contain %q", tt.wantExcludes)
			}
		})
	}
}

func TestSectionDuplicateAnchors(t *testing.T) {
	body := "## Notes\n\nfirst\n\n## Notes\n\nsecond\n"
	got, found := Section(body, "notes-1")
	if !found {
		t.Fatal("notes-1 not found")
	}
	if !strings.Contains(got, "second") {
		t.Errorf("notes-1 = %q, want the second Notes section", got)
	}
}

func TestOutline(t *testing.T) {
	t.Run("tree shape", func(t *testing.T) {
		got := Outline(sampleDoc)
		want := "- Title (#title, 16 lines)\n" +
			"  - Setup (#setup, 8 lines)\n" +
			"    - Details (#details, 4 lines)\n" +
			"  - Usage (#usage, 3 lines)\n"
		if got != want {
			t.Errorf("outline =\n%q\nwant\n%q", got, want)
		}
	})
	t.Run("no headings", func(t *testing.T) {
		if got := Outline("plain text\n"); got != "" {
			t.Errorf("outline = %q, want empty", got)
		}
	})
}

func TestOpeningParagraph(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"after h1", sampleDoc, "Opening paragraph spanning\ntwo lines."},
		{"before any heading", "Intro text.\n\n# Title\n", "Intro text."},
		{"no paragraph", "# Only headings\n\n## Nothing else\n", ""},
		{"empty body", "", ""},
		{"skips list to nothing", "# T\n\n- a list item\n", ""},
		{"skips a table", "# T\n\n| a | b |\n|---|:-:|\n| 1 | 2 |\n\nAfter the table.\n", "After the table."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OpeningParagraph(tt.body); got != tt.want {
				t.Errorf("OpeningParagraph = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCodeSegments(t *testing.T) {
	body := "a `x` b\n\n~~~\n```\nin\n~~~\n\n    indented\n\n``y ` z`` end\n````\nq\n``` o\n````\n"
	segs := CodeSegments(body)
	got := make([]string, 0, len(segs))
	for _, s := range segs {
		got = append(got, body[s.Start:s.Stop])
	}
	want := []string{"x", "```\n", "in\n", "indented\n", "y ` z", "q\n", "``` o\n"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CodeSegments = %q, want %q", got, want)
	}
}

func TestProseSegments(t *testing.T) {
	body := "# T — u\n\na `x` [l — m](/p—q.md \"t\") <https://h/a—b> <b>raw</b> [r][ref] [ref] [Ref][] ![ref]\n\n<div>\nblock\n</div>\n\n    code\n\n[ref]: /r—s.md\n"
	segs := ProseSegments(body)
	got := make([]string, 0, len(segs))
	for _, s := range segs {
		got = append(got, body[s.Start:s.Stop])
	}
	want := []string{"T — u", "a ", " ", "l — m", " ", " ", "raw", " ", "r", " ", " ", " "}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ProseSegments = %q, want %q", got, want)
	}
}

func TestIsParagraph(t *testing.T) {
	for text, want := range map[string]bool{
		"What it settles, see [x](/x.md).": true,
		"```go":                            false,
		"<!-- open":                        false,
		"[r]: /x.md":                       false,
		"# Title":                          false,
		"- item":                           false,
		"":                                 false,
	} {
		if got := IsParagraph(text); got != want {
			t.Errorf("IsParagraph(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestAnchors(t *testing.T) {
	got := Anchors(sampleDoc)
	want := []string{"title", "setup", "details", "usage"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Anchors = %v, want %v", got, want)
	}
}

func TestAnchorsMatchSequentialSuffixing(t *testing.T) {
	words := []string{"a", "a", "b", "a-1", "a-2", "a-1-1", "b-1"}
	rng := rand.New(rand.NewPCG(1, 2))
	const count = 60
	for range 200 {
		var body strings.Builder
		want := make([]string, 0, count)
		used := map[string]bool{}
		for range count {
			slug := words[rng.IntN(len(words))]
			fmt.Fprintf(&body, "# %s\n", slug)
			anchor := slug
			for n := 1; used[anchor]; n++ {
				anchor = slug + "-" + strconv.Itoa(n)
			}
			used[anchor] = true
			want = append(want, anchor)
		}
		got := make([]string, 0, count)
		for _, h := range Headings(body.String()) {
			got = append(got, h.Anchor)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("anchors = %v, want %v for\n%s", got, want, body.String())
		}
	}
}

func TestBlankLinesAllocateNothing(t *testing.T) {
	nested := strings.Repeat("- ", 200) + "a\n"
	allocated := func(body string) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		Headings(body)
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	const blanks = 256 << 10
	one, many := allocated(nested+"\n"), allocated(nested+strings.Repeat("\n", blanks))
	if grown := int64(many) - int64(one); grown > 4*blanks {
		t.Errorf("%d blank lines allocated %d bytes", blanks, grown)
	}
}

func TestHostileMarkdownStaysLinear(t *testing.T) {
	const size = 1 << 19
	repeat := func(unit string) func(n int) string {
		return func(n int) string { return strings.Repeat(unit, n/len(unit)) }
	}
	parse := func(body string) time.Duration {
		start := time.Now()
		Headings(body)
		return time.Since(start)
	}
	for name, body := range map[string]func(n int) string{
		"repeated headings":  repeat("# a\n"),
		"open links":         repeat("[a]("),
		"open images":        repeat("![]("),
		"reversed links":     repeat("]("),
		"links in a heading": func(n int) string { return "# " + repeat("[a](")(n) },
		"nested quotes":      repeat(">"),
		"nested lists":       repeat("1. "),
		"nested, then blank": func(n int) string { return strings.Repeat("- ", 200) + "a\n" + repeat("\n")(n) },
		"definitions":        repeat("[a]: b\n"),
		"open definitions":   repeat("[a]: b\n(\n"),
		"split labels":       repeat("[a\n]:b\n"),
		"title, then labels": func(n int) string {
			return "[a]: b\n\"" + repeat("a\n")(n/2) + "\"\n" + repeat("[a]: b\n")(n/2)
		},
		"long titles": repeat("[a]: b\n\"" + strings.Repeat("a\n", 1000) + "\"\n"),
	} {
		t.Run(name, func(t *testing.T) {
			quarter, whole := parse(body(size/4)), parse(body(size))
			if whole > time.Second && whole > 8*quarter {
				t.Errorf("%d bytes took %v, a quarter of them %v", size, whole, quarter)
			}
		})
	}
}

func fullParse(body string) []Heading {
	src := []byte(body)
	var hs []Heading
	walk(goldmark.DefaultParser().Parse(text.NewReader(src)), func(n ast.Node, entering bool) ast.WalkStatus {
		h, ok := n.(*ast.Heading)
		if !ok || !entering || h.Lines().Len() == 0 {
			return ast.WalkContinue
		}
		var b strings.Builder
		walk(h, func(n ast.Node, entering bool) ast.WalkStatus {
			if t, ok := n.(*ast.Text); ok && entering {
				b.Write(t.Segment.Value(src))
			}
			return ast.WalkContinue
		})
		start := strings.LastIndexByte(body[:h.Lines().At(0).Start], '\n') + 1
		hs = append(hs, Heading{Level: h.Level, Text: b.String(), Start: start})
		return ast.WalkContinue
	})
	return hs
}

func outline(body string) []Heading {
	hs := Headings(body)
	for i := range hs {
		hs[i].Anchor, hs[i].End, hs[i].Lines = "", 0, 0
	}
	return hs
}

func TestLongReferenceListsMatchFullParse(t *testing.T) {
	for _, tail := range []string{"", "text after\n", "[z]: /z\n\"title\nover lines\"\n===\n"} {
		var releases, definitions strings.Builder
		definitions.WriteString("[first]: /first\n")
		for i := range 1500 {
			fmt.Fprintf(&releases, "## [1.%d.0] and [notes][n%d]\n\ntext\n\n", i, i)
			fmt.Fprintf(&definitions, "[1.%d.0]: https://example.com/compare/v1.%d.0\n  [n%d]: /notes\n  \"Notes %d\n[breaking] change\"\n", i, i, i, i)
		}
		if lines := strings.Count(definitions.String(), "\n"); lines <= maxReferenceLines {
			t.Fatalf("%d lines are parsed whole, want them windowed", lines)
		}
		body := releases.String() + definitions.String() + tail
		if got, want := outline(body), fullParse(body); !slices.Equal(got, want) {
			t.Errorf("tail %q: %d headings, want %d; first %+v, want %+v", tail, len(got), len(want), got[0], want[0])
		}
	}
}

func TestLargeMarkupMatchesFullParse(t *testing.T) {
	const long = 9 << 10
	defined := func(definitions string) string { return "## [hello][z]\n\n" + definitions + "[z]: /z\n===\n" }
	for name, body := range map[string]string{
		"destination on its own line": defined("[b]:\n/" + strings.Repeat("a", long) + "\n"),
		"title over many lines":       defined("[b]: /b\n\"" + strings.Repeat("word\n", maxReferenceLines-10) + "\"\n"),
		"unclosed titles":             "## [hello][z]\n\n" + strings.Repeat("[a]: /a\n(\n", maxReferenceLines/2-1) + "[z]: /z\n",
		"title like a definition":     defined(strings.Repeat("[a]: /a\n", maxReferenceLines-10) + "[b]: /b\n\"Notes\n[breaking]: change\"\n"),
		"long link in a heading":      "# [Title](/" + strings.Repeat("x", long) + ")\n",
		"inline image in a heading":   "# ![logo](data:image/png;base64," + strings.Repeat("A", 150<<10) + ") Project\n",
		"deep quotes":                 strings.Repeat("> ", maxOpenBlocks-1) + "# Title\n",
		"deep lists":                  strings.Repeat("- ", maxOpenBlocks/2-1) + "# Title\n",
	} {
		if got, want := outline(body), fullParse(body); len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("%s: %d headings, want %d", name, len(got), len(want))
		}
	}
}

func TestSectionByLongLinkText(t *testing.T) {
	body := "# [Title](/" + strings.Repeat("x", 9<<10) + ")\n\ntext\n"
	if got, ok := Section(body, "title"); !ok || got != body {
		t.Errorf("Section = %d bytes, %v; want the whole body", len(got), ok)
	}
}

func TestHeadingsMatchFullParse(t *testing.T) {
	tokens := []string{
		"# ", "## ", "a", "b", " ", "  ", "\n", "\n", "\n\n", "\n\n\n", " \n", "===\n", "---\n", "- ", "> ", "1. ", "*", "**", "_", "`", "``",
		"[a]", "[a]: b\n", "[a](b)", "[", "]", "(", ")", "![", "<b>", "<http://x.y>", "\\", "\\\n", "\t", "\f", "\v", "\r\n", "    ",
		"```\n", "&amp;", "!", "é", "|", "<!--", "-->", " #\n", "\x00", "\"", ":",
	}
	rng := rand.New(rand.NewPCG(3, 4))
	for range 20_000 {
		var b strings.Builder
		for range 3 + rng.IntN(28) {
			b.WriteString(tokens[rng.IntN(len(tokens))])
		}
		body := b.String()
		want := fullParse(body)
		got := outline(body)
		if !slices.Equal(got, want) {
			t.Fatalf("headings = %+v\nwant %+v\nfor %q", got, want, body)
		}
	}
}
