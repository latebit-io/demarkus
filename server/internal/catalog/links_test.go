package catalog

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
	"github.com/latebit-io/demarkus/protocol/memtest"
)

func linking(t *testing.T, filter string, docs map[string]string, meta map[string]map[string]string) []Result {
	t.Helper()
	c := New()
	for path, body := range docs {
		c.Put(path, meta[path], []byte(body), time.Unix(0, 0))
	}
	return mustLookup(t, c, "*", Options{Filter: filtering(t, filter)})
}

func filtering(t *testing.T, filter string) []Predicate {
	t.Helper()
	preds, err := ParseFilter(filter)
	if err != nil {
		t.Fatalf("ParseFilter(%q): %v", filter, err)
	}
	return preds
}

func sortedPaths(rows []Result) []string {
	return slices.Sorted(slices.Values(paths(rows)))
}

func TestLinksToFindsEveryWayToWriteALink(t *testing.T) {
	docs := map[string]string{
		"/adr/0001.md":  "# One\n\n[self](0001.md)\n",
		"/absolute.md":  "# A\n\n[one](/adr/0001.md#context)\n",
		"/adr/0002.md":  "# B\n\n[one](0001.md)\n",
		"/plans/a.md":   "# C\n\n[one](../adr/0001.md)\n",
		"/reference.md": "# D\n\nsee [one][1]\n\n[1]: /adr/0001.md\n",
		"/url.md":       "# E\n\n[one](mark://Soul.example:6309/adr/0001.md)\n",
		"/typed.md":     "# F\n",
		"/pinned.md":    "# G\n",
		"/code.md":      "# H\n\n`[one](/adr/0001.md)`\n",
		"/other.md":     "# I\n\n[two](/adr/0002.md) [far](mark://elsewhere/adr/0001.md)\n",
		"/plans/b.md":   "# J\n\n[near](0001.md)\n",
	}
	meta := map[string]map[string]string{
		"/typed.md":  {"rel-amends": "/adr/0009.md, /adr/0001.md#context"},
		"/pinned.md": {"rel-based-on": "/adr/0001.md/v3"},
		"/other.md":  {"related": "/adr/0001.md"},
	}
	byPath := []string{"/absolute.md", "/adr/0001.md", "/adr/0002.md", "/pinned.md", "/plans/a.md", "/reference.md", "/typed.md"}
	if got := sortedPaths(linking(t, "links-to=/adr/0001.md", docs, meta)); !slices.Equal(got, byPath) {
		t.Errorf("by path = %v, want %v", got, byPath)
	}
	both := append(slices.Clone(byPath), "/url.md")
	if got := sortedPaths(linking(t, "links-to=/adr/0001.md,links-to=mark://soul.example/adr/0001.md", docs, meta)); !slices.Equal(got, both) {
		t.Errorf("by path or URL = %v, want %v", got, both)
	}
	if got := sortedPaths(linking(t, "links-to=/adr/0001.md,rel-based-on=/adr/0001.md/v3", docs, meta)); !slices.Equal(got, []string{"/pinned.md"}) {
		t.Errorf("with another filter = %v, want /pinned.md alone", got)
	}
}

func TestLinksToReportsTheLinks(t *testing.T) {
	const filter = "links-to=/a%2Cb.md,links-to=mark://soul.example/a%2Cb.md"
	rows := linking(t, filter, map[string]string{
		"/x.md": "# X\n\n[](/a,b.md)\n\n## Notes\n\n[first](/a,b.md) [again](a,b.md)\n\n## Later\n\n[url](mark://soul.example/a,b.md) [no](/c.md)\n",
	}, map[string]map[string]string{"/x.md": {"rel-supersedes": "/a%2Cb.md", "rel-amends": "/c.md"}})
	want := []protocol.DocLink{{Count: 4, Anchor: "notes", Label: "first"}, {Rel: "supersedes", Count: 1}}
	if len(rows) != 1 || !slices.Equal(rows[0].Links(filtering(t, filter)), want) {
		t.Errorf("rows = %+v, want the links %+v", rows, want)
	}
}

func TestLinksToRefusesWhatNamesNoDocument(t *testing.T) {
	for _, filter := range []string{"links-to=https://example.com/a", "links-to=#context", "links-to=", "links-to=adr/0001.md", "links-to=a.md?x=://y", strings.Repeat("links-to=/a.md,", 9) + "tag=x"} {
		if _, err := ParseFilter(filter); err == nil {
			t.Errorf("ParseFilter(%q) accepted", filter)
		}
	}
}

func TestLinkIndexDropsWhatNoAnswerNeeds(t *testing.T) {
	long := strings.Repeat("x", 900<<10)
	c := New()
	growth := memtest.Retained(func() {
		for i, body := range []string{"[a](/a.md?q=" + long + ")\n", "[a](/a.md#" + long + ")\n", "[a](b.md?q=" + long + ")\n", "[a](https://example.com/" + long + ")\n"} {
			c.Put(fmt.Sprintf("/d%d.md", i), nil, []byte(body), time.Unix(0, 0))
		}
	})
	runtime.KeepAlive(c)
	if growth > 512<<10 {
		t.Errorf("four links retained %d bytes", growth)
	}
	rows := linking(t, "links-to=/a.md", map[string]string{"/x.md": "# " + long + "\n\n[a](/a.md)\n"}, nil)
	if want := []protocol.DocLink{{Count: 1, Label: "a"}}; len(rows) != 1 || !slices.Equal(rows[0].Links(filtering(t, "links-to=/a.md")), want) {
		t.Errorf("%d rows, want one link without its overlong anchor", len(rows))
	}
}

func TestLinksToCountsARelationOnce(t *testing.T) {
	const filter = "links-to=/a.md,links-to=mark://soul.example/a.md"
	rows := linking(t, filter, map[string]string{"/x.md": "# X\n"}, map[string]map[string]string{
		"/x.md": {"rel-based-on": "/a.md/v1, /a.md/v2", "rel-amends": "/a.md/v1, mark://soul.example/a.md"},
	})
	want := []protocol.DocLink{{Rel: "based-on", Count: 1}, {Rel: "amends", Count: 1}}
	if len(rows) != 1 || !slices.Equal(rows[0].Links(filtering(t, filter)), want) {
		t.Errorf("rows = %+v, want %+v", rows, want)
	}
}

func TestLinksToSkipsAKeyNoPublishCanWrite(t *testing.T) {
	rows := linking(t, "relates-to=/a.md", map[string]string{"/x.md": "# X\n", "/y.md": "# Y\n"}, map[string]map[string]string{
		"/x.md": {"rel-See_Also": "/a.md"}, "/y.md": {"rel-amends": "/a.md"},
	})
	if len(rows) != 1 || rows[0].Path != "/y.md" {
		t.Errorf("rows = %+v, want /y.md alone", rows)
	}
}

func TestLinksToIgnoresARelationToItself(t *testing.T) {
	for _, key := range []string{"rel-based-on", "rel-amends"} {
		if rows := linking(t, "links-to=/a%20b.md", map[string]string{"/a b.md": "# X\n"}, map[string]map[string]string{"/a b.md": {key: "/a%20b.md/v1"}}); len(rows) != 0 {
			t.Errorf("%s: a document relates to itself: %+v", key, rows)
		}
	}
}

func TestLinkIndexKeepsNoSpareRoom(t *testing.T) {
	const documents, perDocument = 500, 20
	held := make([][]bodyLink, documents)
	growth := memtest.Retained(func() {
		for d := range held {
			var b strings.Builder
			for i := range perDocument {
				fmt.Fprintf(&b, "- [Note %d](/n/%d-%d.md)\n", i, d, i)
			}
			held[d] = indexLinks(mdoutline.Parse(b.String()))
		}
	})
	runtime.KeepAlive(held)
	if per := growth / documents; per > 2900 {
		t.Errorf("%d links keep %d bytes, want at most 2900", perDocument, per)
	}
}

func TestLinkIndexRetainsOnlyTheLiveLinks(t *testing.T) {
	body := func(n int) []byte {
		var b strings.Builder
		b.WriteString("# Hub\n\n")
		for i := range 2000 {
			fmt.Fprintf(&b, "- [Decision %d of cycle %d](/adr/%d-%d.md): %s\n", i, n, n, i, strings.Repeat("why ", 20))
		}
		return []byte(b.String())
	}
	c := New()
	put := func(n int) { c.Put("/index.md", nil, body(n), time.Unix(0, 0)) }
	put(0)
	growth := memtest.Retained(func() {
		for n := range 20 {
			put(n + 1)
		}
	})
	runtime.KeepAlive(c)
	if size := int64(len(body(0))); growth > size {
		t.Errorf("20 rewrites retained %d bytes, want under one %d-byte body", growth, size)
	}
}

func TestRelationsRetainOnlyTheLiveOnes(t *testing.T) {
	const documents = 300
	c := New()
	put := func(cycle int) {
		for d := range documents {
			c.Put(fmt.Sprintf("/n/%d.md", d), map[string]string{
				"rel-based-on": fmt.Sprintf("/adr/%d-%d.md/v3, ../specs/%d-%d.md", cycle, d, cycle, d),
				"rel-related":  fmt.Sprintf("/plans/%d-%d.md, mark://soul.example/%d-%d.md", cycle, d, cycle, d),
			}, []byte("# Note\n\n[plan](/plans/a.md)\n"), time.Unix(0, 0))
		}
		for _, filter := range []string{"relates-to=/adr/%d-7.md", "links-to=/plans/%d-7.md"} {
			preds := filtering(t, fmt.Sprintf(filter, cycle))
			if rows := mustLookup(t, c, "*", Options{Filter: preds}); len(rows) != 1 || len(rows[0].Links(preds)) != 1 {
				t.Fatalf("cycle %d: %d rows, want the one relating document", cycle, len(rows))
			}
		}
	}
	empty := memtest.Retained(func() {
		put(0)
		growth := memtest.Retained(func() {
			for cycle := range 40 {
				put(cycle + 1)
			}
		})
		if growth > 64<<10 {
			t.Errorf("40 rewrites of %d documents retained %d bytes", documents, growth)
		}
		for d := range documents {
			c.Remove(fmt.Sprintf("/n/%d.md", d))
		}
	})
	runtime.KeepAlive(c)
	if empty > 64<<10 {
		t.Errorf("an emptied catalog retains %d bytes", empty)
	}
}

func BenchmarkLinksTo(b *testing.B) {
	c := New()
	for i := range 10_000 {
		body := fmt.Sprintf("# D\n\n[hub](/index.md) [near](n-%d.md) [up](../x/n-%d.md) [abs](/x/n-%d.md)\n", i+1, i+2, i+3)
		c.Put(fmt.Sprintf("/x/n-%d.md", i), nil, []byte(body), time.Unix(0, 0))
	}
	opts := Options{Filter: []Predicate{LinksTo("/x/n-500.md", "mark://soul.example/x/n-500.md")}, Max: 1000}
	b.ReportAllocs()
	for b.Loop() {
		if found, err := c.Lookup("*", opts); err != nil || len(found.Rows) != 3 {
			b.Fatalf("%d rows, %v", len(found.Rows), err)
		}
	}
}
