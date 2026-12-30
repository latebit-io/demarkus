package links

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAnchoredLinksAttributesSections(t *testing.T) {
	body := "# Title\n\n[intro link](a.md)\n\n## Notes\n\n[first](b.md)\n\n## Notes\n\n[second](c.md)\n\n### Deep\n\n[third](d.md)\n"
	got := AnchoredLinks(body)
	want := []AnchoredLink{
		{Dest: "a.md", Label: "intro link", Anchor: "title"},
		{Dest: "b.md", Label: "first", Anchor: "notes"},
		{Dest: "c.md", Label: "second", Anchor: "notes-1"},
		{Dest: "d.md", Label: "third", Anchor: "deep"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AnchoredLinks = %+v, want %+v", got, want)
	}
}

func TestAnchoredLinksAboveFirstHeading(t *testing.T) {
	body := "[early](a.md)\n\n# Title\n\n[late](b.md)\n"
	got := AnchoredLinks(body)
	want := []AnchoredLink{
		{Dest: "a.md", Label: "early", Anchor: ""},
		{Dest: "b.md", Label: "late", Anchor: "title"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AnchoredLinks = %+v, want %+v", got, want)
	}
}

func TestAnchoredLinksEmptyLabel(t *testing.T) {
	body := "# Title\n\n[](a.md)\n\n## Notes\n\n[](b.md)\n"
	got := AnchoredLinks(body)
	want := []AnchoredLink{
		{Dest: "a.md", Label: "", Anchor: "title"},
		{Dest: "b.md", Label: "", Anchor: "notes"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AnchoredLinks = %+v, want %+v", got, want)
	}
}

func TestAnchoredLinksInsideInlineFormatting(t *testing.T) {
	body := "# Title\n\n*see* **[bold](a.md)** and _[italic](b.md)_\n"
	got := AnchoredLinks(body)
	want := []AnchoredLink{
		{Dest: "a.md", Label: "bold", Anchor: "title"},
		{Dest: "b.md", Label: "italic", Anchor: "title"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AnchoredLinks = %+v, want %+v", got, want)
	}
}

func TestAnchoredLinksMatchesExtract(t *testing.T) {
	body := "# Title\n\n[a](a.md) and [a again](a.md#frag)\n\n## Section\n\n[b](b.md) [fragment only](#local)\n"
	anchored := AnchoredLinks(body)
	dests := make([]string, len(anchored))
	for i, l := range anchored {
		dests[i] = l.Dest
	}
	if want := Extract(body); !reflect.DeepEqual(dests, want) {
		t.Fatalf("dests = %v, want %v", dests, want)
	}
}

func TestAnchoredLinksReadsEscapedDestinations(t *testing.T) {
	body := `[a](/t/a\_b.md) [b](/r&amp;d.md) [c](/a\#b.md) [d][1]` + "\n\n" + `[1]: /x\*y.md#z` + "\n"
	want := []AnchoredLink{
		{Dest: "/t/a_b.md", Label: "a"},
		{Dest: "/r&d.md", Label: "b"},
		{Dest: "/a", Fragment: "b.md", Label: "c"},
		{Dest: "/x*y.md", Fragment: "z", Label: "d"},
	}
	if got := AnchoredLinks(body); !reflect.DeepEqual(got, want) {
		t.Errorf("AnchoredLinks = %+v, want %+v", got, want)
	}
}

func TestAnchoredLinksMatchesAFullParse(t *testing.T) {
	parts := []string{"[", "]", "(", ")", "a", " ", "\n", "\n\n", "# h\n", "## [x](y)\n", "> ", "- ", "1. ", "`", "**", "_", "[a](b.md)", "[a](/c.md#d)", "[![k](l)](m)", "[r][s]", "[s]: /t.md\n", "<", ">", "```\n", "    ", "===\n", "|", "[](z)"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 20_000 {
		var b strings.Builder
		for range 1 + random.IntN(24) {
			b.WriteString(parts[random.IntN(len(parts))])
		}
		infos, found := ExtractWithPositions(b.String()), AnchoredLinks(b.String())
		want, got := make([]string, len(infos)), make([]string, len(found))
		for i, l := range infos {
			want[i] = l.Dest + "#" + l.Fragment + " " + l.Text
		}
		for i, l := range found {
			got[i] = l.Dest + "#" + l.Fragment + " " + l.Label
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("AnchoredLinks(%q) = %q, want %q", b.String(), got, want)
		}
	}
}

func TestAnchoredLinksCutsLongBlocksBetweenLinks(t *testing.T) {
	const repeats = 1200
	for name, tt := range map[string]struct {
		unit  string
		links int
	}{
		"table rows":              {"| [a](/a.md) | `x_y` | [b][r] |\n", 2},
		"one line":                {"[a](/a.md) and [b][r], ", 2},
		"no spaces":               {"[a](/a.md)[b](/b.md)", 2},
		"wrapped labels":          {"see [a long\nlabel](/a.md) there ", 1},
		"parentheses":             {"[a (or b)](/a(1).md) ", 1},
		"links in code":           {"`[a](/a.md) [b](/b.md)` [c](/c.md) ", 1},
		"escaped brackets":        {"\\[ [a](/a.md) \\` ", 1},
		"unclosed paren":          {"( [a (or\nb) label](/a.md) ", 1},
		"links in tags":           {"<a title=\"see [a](/a.md) there\">x</a> [c](/c.md) ", 1},
		"links in comments":       {"<!-- a -> [a](/a.md) there --> [c](/c.md) ", 1},
		"tag after tag-like text": {"3 < 5 or <a title=\"see [a](/a.md) there\">x</a> [c](/c.md) ", 1},
		"tag-like text":           {"<5ms or <n, see [old -> new](/a.md) ", 1},
		"parenthesis in title":    {"[a](/a.md \"sad :( face\") ", 1},
		"parenthesis in target":   {"[a](</my docs/a (1.md>) *b* ", 1},
		"padded table":            {"| `x` |" + strings.Repeat(" ", 60) + "| [a](/a.md) |\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for pad := range 8 {
				body := strings.Repeat("w", 7*pad+1) + " " + strings.Repeat(tt.unit, repeats) + "\n\n[r]: /r.md\n"
				if got := len(AnchoredLinks(body)); got != tt.links*repeats {
					t.Errorf("pad %d: %d links, want %d", pad, got, tt.links*repeats)
				}
			}
		})
	}
}

func TestAnchoredLinksReadsUnitsPastTheCutLength(t *testing.T) {
	dense, padding := strings.Repeat("*a ", 3000), strings.Repeat("*word* ", 200)
	for name, tt := range map[string]struct {
		body string
		want []string
	}{
		"dense label":             {"[" + dense + "](/a.md#old)", []string{"/a.md#old"}},
		"dense label, code":       {"[" + dense + "`](/b.md)`](/a.md#old)", []string{"/a.md#old"}},
		"dense reference label":   {"[" + dense + "][r]\n\n[r]: /r.md", []string{"/r.md#"}},
		"dense image":             {"![" + dense + "](/a.png) [b](/b.md)", []string{"/b.md#"}},
		"dense code span":         {"`" + dense + "[x](/x.md)` [b](/b.md)", []string{"/b.md#"}},
		"code span at the cut":    {padding + "`" + dense + "[x](/x.md)` [b](/b.md)", []string{"/b.md#"}},
		"unclosed ticks":          {"```` " + padding + padding + "`[x](/x.md)` [b](/b.md)", []string{"/b.md#"}},
		"dense label, inner link": {"[" + dense + "[in](/in.md) `[x](/x.md)`](/a.md)", []string{"/in.md#"}},
	} {
		t.Run(name, func(t *testing.T) {
			found := AnchoredLinks(tt.body)
			got := make([]string, 0, len(found))
			for _, link := range found {
				got = append(got, link.Dest+"#"+link.Fragment)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("links %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAnchoredLinksReadsTargetsLiterally(t *testing.T) {
	const repeats = 600
	rest := strings.Repeat("`[x](/x.md)` some *words* [d](/d.md) ", repeats) + "\n\n[`r]: /r.md\n"
	for head, links := range map[string]int{
		"[a](/b`c)": 1, "![a](/b`c)": 0, "[a](<b`c>)": 1, "[a](/b (it`s))": 1, "[a](\"`\")": 1, "[`a`](/b`c)": 1, "[a][`r]": 1,
	} {
		found := AnchoredLinks(head + " " + rest)
		if len(found) != links+repeats {
			t.Errorf("%s: %d links, want %d", head, len(found), links+repeats)
			continue
		}
		for _, link := range found[links:] {
			if link.Dest != "/d.md" {
				t.Errorf("%s: link to %s, want /d.md", head, link.Dest)
				break
			}
		}
	}
}

func TestAnchoredLinksStaysLinearOnHostileMarkdown(t *testing.T) {
	const size = 1 << 18
	extract := func(body string) time.Duration {
		start := time.Now()
		AnchoredLinks(body)
		return time.Since(start)
	}
	for name, unit := range map[string]string{
		"open links": "[a](", "open images": "![](", "nested quotes": "> [", "emphasis": "*a_ ]", "nested lists": "1. ]",
		"brackets": "[", "closed brackets": "[]", "reversed links": "](", "code spans": "]`a``b```", "tags": "]<a ", "comments": "]<!--",
		"titles": "[a](b \"", "definitions": "[a]: b\n", "short lines": "[a](\n",
		"dense labels": "[" + strings.Repeat("*a ", 700) + "](b)", "nested labels": "[*a* [b](c) ", "closers": "[a](b)](c)) ",
	} {
		t.Run(name, func(t *testing.T) {
			quarter, whole := extract(strings.Repeat(unit, size/4/len(unit))), extract(strings.Repeat(unit, size/len(unit)))
			if whole > time.Second && whole > 8*quarter {
				t.Errorf("%d bytes took %v, a quarter of them %v", size, whole, quarter)
			}
			t.Logf("%v", whole)
		})
	}
}
