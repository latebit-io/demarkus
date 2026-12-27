package audit

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/neardup"
	"github.com/latebit-io/demarkus/protocol/neardup/neardtest"
)

func TestInventoryFollowsCursorsIntoSubdirectories(t *testing.T) {
	docs := map[string]fakeDoc{}
	for _, p := range []string{"/index.md", "/a.md", "/b.md", "/c.md", "/proj/index.md", "/proj/x.md", "/proj/deep/y.md"} {
		docs[p] = tagged("# T\n\nSummary.\n")
	}
	f := newFake(docs)
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Documents != len(docs) {
		t.Fatalf("inventory found %d of %d documents", r.Documents, len(docs))
	}
	if f.listCalls < 5 {
		t.Fatalf("page size 2 must need several list calls, got %d", f.listCalls)
	}
}

func TestRunRejectsUntrustworthyInventories(t *testing.T) {
	if _, err := Run(context.Background(), newFake(map[string]fakeDoc{}), Options{Scope: "bad slug"}); err == nil {
		t.Fatal("invalid scope must be rejected")
	}
	if _, err := Run(context.Background(), newFake(map[string]fakeDoc{}), Options{Scope: "/"}); err == nil {
		t.Fatal("missing scope must fail the audit")
	}
	f := newFake(map[string]fakeDoc{"/index.md": tagged("# T\n")})
	f.listStatus["/"] = protocol.StatusUnauthorized
	if _, err := Run(context.Background(), f, Options{Scope: "/"}); err == nil {
		t.Fatal("unauthorized list must fail the audit")
	}
	stuck := newFake(map[string]fakeDoc{"/index.md": tagged("# T\n"), "/a.md": tagged("# A\n"), "/b.md": tagged("# B\n")})
	stuck.stuck = true
	if _, err := Run(context.Background(), stuck, Options{Scope: "/"}); err == nil {
		t.Fatal("a cursor that does not advance must fail the audit")
	}
	unauth := newFake(map[string]fakeDoc{"/index.md": {Body: "# T\n", Status: protocol.StatusUnauthorized}})
	if _, err := Run(context.Background(), unauth, Options{Scope: "/"}); err == nil {
		t.Fatal("unauthorized fetch must fail the audit")
	}
}

func TestRunEnforcesDocumentBound(t *testing.T) {
	docs := map[string]fakeDoc{}
	for i := 0; i <= MaxDocuments; i++ {
		docs[fmt.Sprintf("/d%05d.md", i)] = tagged("# T\n")
	}
	f := newFake(docs)
	f.pageSize = 1000
	if _, err := Run(context.Background(), f, Options{Scope: "/"}); err == nil || !strings.Contains(err.Error(), "documents") {
		t.Fatalf("document bound must fail the audit, got %v", err)
	}
}

func TestLinkChecks(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md":         tagged("# Hub\n\n- [a](/a.md)\n- [gone](/gone.md)\n- [old](/old.md)\n- [journal](/journal/)\n- [other](mark://other.example/x.md)\n"),
		"/old.md":           {Status: protocol.StatusArchived},
		"/a.md":             tagged("# A\n\nSummary.\n\n[b](b.md) [outside](/outside.md) [flaky](/flaky.md)\n"),
		"/b.md":             tagged("# B\n\nSummary.\n"),
		"/lonely.md":        tagged("# L\n\nSummary.\n"),
		"/journal/1.md":     tagged("# J1\n"),
		"/journal/2.md":     tagged("# J2\n"),
		"/outside.md":       tagged("# O\n"),
		"/proj/index.md":    tagged("# P\n\n- [n](nested/x.md)\n"),
		"/proj/nested/x.md": tagged("# X\n\nSummary.\n"),
	})
	f.missing["/flaky.md"] = protocol.StatusServerError
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckBrokenLinks); len(got) != 2 || !strings.Contains(got[0], "/index.md: -> /gone.md") || !strings.Contains(got[1], "/index.md: -> /old.md (fetch: archived)") {
		t.Fatalf("broken links: missing and archived targets: %v", got)
	}
	if got := findings(r, CheckStaleIndex); len(got) != 2 {
		t.Fatalf("a hub's missing or archived link is a stale index entry: %v", got)
	}
	if got := findings(r, CheckUnresolved); len(got) != 1 || !strings.Contains(got[0], "/flaky.md (fetch: server-error)") {
		t.Fatalf("a non not-found failure is unresolved: %v", got)
	}
	if got := findings(r, CheckOrphans); len(got) != 2 || !strings.Contains(got[0], "/lonely.md") || !strings.Contains(got[1], "/proj/index.md") {
		t.Fatalf("orphans must exclude the root hub, linked documents and directory-linked journal entries: %v", got)
	}
	for _, f := range r.Findings {
		if f.Path == "/old.md" {
			t.Fatalf("an archived document is out of scope for every check: %+v", f)
		}
	}
	if got := findings(r, CheckMissingHub); len(got) != 1 || !strings.HasPrefix(got[0], "/journal/:") {
		t.Fatalf("missing hub: %v", got)
	}
}

func TestLinksToOtherStoresAreConfirmed(t *testing.T) {
	docs := map[string]fakeDoc{
		"/index.md": tagged("# Hub\n\n- [live](mark://other/live.md#part)\n- [gone](mark://other/gone.md)\n- [old](mark://other/old.md)\n- [dark](mark://dark/x.md)\n- [web](https://example.com/)\n"),
		"/a.md":     tagged("# A\n\nSummary.\n\n[gone](mark://other/gone.md)\n"),
	}
	reads := map[string]int{}
	elsewhere := func(_ context.Context, url string) (protocol.Response, error) {
		reads[url]++
		switch url {
		case "mark://other/live.md":
			return protocol.Response{Status: protocol.StatusOK}, nil
		case "mark://other/old.md":
			return protocol.Response{Status: protocol.StatusArchived}, nil
		case "mark://dark/x.md":
			return protocol.Response{}, errors.New("unknown world")
		}
		return protocol.Response{Status: protocol.StatusNotFound}, nil
	}
	r, err := Run(t.Context(), newFake(docs), Options{Scope: "/", Elsewhere: elsewhere})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(findings(r, CheckBrokenLinks), "\n"); strings.Count(got, "mark://other/gone.md (fetch: not-found)") != 2 || !strings.Contains(got, "mark://other/old.md (fetch: archived)") || strings.Contains(got, "live.md") {
		t.Errorf("broken links:\n%s", got)
	}
	if got := findings(r, CheckUnresolved); len(got) != 1 || !strings.Contains(got[0], "mark://dark/x.md (fetch: error)") {
		t.Errorf("unresolved = %v", got)
	}
	if len(reads) != 4 || reads["mark://other/gone.md"] != 1 {
		t.Errorf("reads = %v, want each target once", reads)
	}
	for _, f := range r.Findings {
		if f.Check == CheckBrokenLinks && f.Fixable {
			t.Errorf("a link to another store was planned as a fix: %+v", f)
		}
	}
	r, err = Run(t.Context(), newFake(docs), Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := append(findings(r, CheckBrokenLinks), findings(r, CheckUnresolved)...); len(got) != 0 {
		t.Errorf("without a reader, links to other stores are not judged: %v", got)
	}
}

// A directory's hub may be its index.md or the document named after it; a
// directory of dated journal entries needs none. Under a project scope the
// scope's <dir>.md lies outside the inventory and is fetched.
func TestMissingHubFollowsTheHubRule(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md":              tagged("# Hub\n\n- [Debt](/debt.md)\n- [Journal](/journal/)\n"),
		"/debt.md":               tagged("# Debt\n\n- [x](/debt/x.md)\n"),
		"/debt/x.md":             tagged("# X\n"),
		"/journal/2026-10-01.md": tagged("# J\n"),
		"/plans/a.md":            tagged("# A\n"),
		"/p.md":                  tagged("# P\n\n- [y](/p/y.md)\n"),
		"/p/y.md":                tagged("# Y\n"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckMissingHub); len(got) != 1 || got[0] != "/plans/: 1 documents and no /plans/index.md or /plans.md" {
		t.Fatalf("missing hub = %v", got)
	}
	for scope, want := range map[string]int{"/p/": 0, "/plans/": 1} {
		r, err := Run(context.Background(), f, Options{Scope: scope})
		if err != nil {
			t.Fatal(err)
		}
		if got := findings(r, CheckMissingHub); len(got) != want || len(r.Coverage) != 0 {
			t.Errorf("scope %s: missing hub = %v, coverage %v", scope, got, r.Coverage)
		}
	}
	f.missing["/p.md"] = protocol.StatusServerError
	delete(f.docs, "/p.md")
	r, err = Run(context.Background(), f, Options{Scope: "/p/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckMissingHub); len(got) != 0 || !slices.ContainsFunc(r.Coverage, func(c string) bool { return strings.Contains(c, "hub check of /p/ skipped") }) {
		t.Errorf("an unreadable hub is a coverage gap: %v, %v", got, r.Coverage)
	}
}

func TestLinkConfirmationBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Hub\n\n")
	for i := range MaxLinkConfirms + 3 {
		fmt.Fprintf(&b, "- [m](/missing-%d.md)\n", i)
	}
	f := newFake(map[string]fakeDoc{"/index.md": tagged(b.String())})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckBrokenLinks); len(got) != MaxLinkConfirms {
		t.Fatalf("confirmed %d links, want %d", len(got), MaxLinkConfirms)
	}
	if len(r.Coverage) != 1 || !strings.Contains(r.Coverage[0], "3 links unconfirmed") {
		t.Fatalf("links past the budget are a coverage gap, not findings: %v", r.Coverage)
	}
}

func TestMetadataTitleAndADRChecks(t *testing.T) {
	adr := func(n string) fakeDoc {
		return fakeDoc{Body: "# " + n + ". Title\n\nSummary.\n", Meta: map[string]string{"tags": "adr", "type": "Decision"}}
	}
	f := newFake(map[string]fakeDoc{
		"/index.md":                {Body: "# Hub\n\n- [x](/x.md)\n- [adr](/adr/)\n- [t](/typed.md)\n- [u](/untitled.md)\n- [d1](/dup1.md)\n- [d2](/dup2.md)\n- [g](/generic.md)\n", Meta: map[string]string{"tags": "index"}},
		"/x.md":                    {Body: "# X\n\nSummary.\n"},
		"/typed.md":                tagged("# T\n\nSummary.\n"),
		"/untitled.md":             {Body: "no heading here\n", Meta: map[string]string{"tags": "x", "type": "Guide"}},
		"/generic.md":              {Body: "# G\n\nSummary.\n", Meta: map[string]string{"tags": "x", "type": "Document"}},
		"/dup1.md":                 {Body: "# D\n\nSame.\n", Meta: map[string]string{"tags": "x", "type": "Guide", "content-hash": "sha256-aa"}},
		"/dup2.md":                 {Body: "# D\n\nSame.\n", Meta: map[string]string{"tags": "x", "type": "Guide", "content-hash": "sha256-aa"}},
		"/adr/0001-first.md":       adr("0001"),
		"/adr/0001-first-again.md": adr("0001"),
		"/adr/0003-third.md":       adr("0003"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckUntagged); len(got) != 1 || !strings.HasPrefix(got[0], "/x.md") {
		t.Fatalf("untagged: %v", got)
	}
	got := findings(r, CheckUntyped)
	if len(got) != 2 || !strings.HasPrefix(got[0], "/generic.md: type=Document") || !strings.HasPrefix(got[1], "/x.md: type missing") {
		t.Fatalf("untyped must flag missing and Document, never index.md: %v", got)
	}
	if got := findings(r, CheckUntitled); len(got) != 1 || !strings.HasPrefix(got[0], "/untitled.md") {
		t.Fatalf("untitled: %v", got)
	}
	if got := findings(r, CheckDuplicates); len(got) != 1 || !strings.Contains(got[0], "/dup1.md: identical body at /dup2.md") {
		t.Fatalf("duplicates: %v", got)
	}
	got = findings(r, CheckADRSequence)
	if len(got) != 2 || !strings.Contains(got[0], "0001 used by") || !strings.Contains(got[1], "missing 0002") {
		t.Fatalf("adr sequence: %v", got)
	}
}

func TestShapeStyleAndFrontmatterChecks(t *testing.T) {
	big := "# Big\n\nSummary.\n\n" + strings.Repeat("text line\n", 1000)
	f := newFake(map[string]fakeDoc{
		"/index.md": {Body: "# Hub\n\n- [big](/big.md)\n- [s](/shape.md)\n- [fm](/fm.md)\n", Meta: map[string]string{"tags": "index"}},
		"/big.md":   tagged(big),
		"/shape.md": tagged("# S\n## Now\n\nSummary later.\n\n## Done COMPLETED\n\nText \u2014 with dash.\n\n## Now\n"),
		"/fm.md":    tagged("---\nversion: 3\n---\n# FM\n\nSummary.\n"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckOversized); len(got) != 1 || !strings.HasPrefix(got[0], "/big.md") {
		t.Fatalf("oversized: %v", got)
	}
	got := findings(r, CheckDocumentShape)
	if len(got) != 2 || !strings.Contains(got[0], "no summary") || !strings.Contains(got[1], "carry status") {
		t.Fatalf("document shape: %v", got)
	}
	got = findings(r, CheckStyle)
	if len(got) != 2 || !strings.Contains(got[0], "1 em dash") || !strings.Contains(got[1], "duplicate headings") {
		t.Fatalf("style: %v", got)
	}
	if got := findings(r, CheckFrontmatter); len(got) != 1 || !strings.HasPrefix(got[0], "/fm.md") {
		t.Fatalf("frontmatter: %v", got)
	}
}

func TestReferenceChecks(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md":               {Body: "# Hub\n\n- [adr](/adr/)\n- [n](/notes.md)\n- [p](/proj/)\n", Meta: map[string]string{"tags": "index"}},
		"/adr/0001-one.md":        tagged("# 0001. One\n\nSummary.\n"),
		"/adr/0002-two.md":        tagged("# 0002. Two\n\nSupersedes ADR 0001 and mentions ADR 0002 itself.\n\n[link](/adr/0001-one.md)\n"),
		"/notes.md":               tagged("# Notes\n\nSee ADR-0001 and ADR 0009.\n\n```\nADR 0007 in a fence\n```\n"),
		"/proj/index.md":          {Body: "# P\n\n- [a](/proj/adr/)\n", Meta: map[string]string{"tags": "index"}},
		"/proj/adr/0001-local.md": tagged("# 0001. Local\n\nSummary.\n"),
		"/proj/thoughts.md":       tagged("# T\n\nADR 0001 here means the project's own; ADR 0002 is not in its series.\n"),
		// Ranges are spans, not citations; a duplicated number is provable
		// only when the body links one of its records.
		"/ranges.md":      tagged("# R\n\nADR 0001 to 0002, ADR 0001-0002, ADR 0001 – 0002 and ADR 0001 through ADR 0002.\n"),
		"/adr/0003-a.md":  tagged("# 0003. A\n\nSummary.\n"),
		"/adr/0003-b.md":  tagged("# 0003. B\n\nSummary.\n"),
		"/dup.md":         tagged("# D\n\nADR 0003 decided it.\n"),
		"/dup-linked.md":  tagged("# D\n\n[ADR 0003](/adr/0003-b.md) decided it.\n"),
		"/other/index.md": {Body: "# O\n\n- [x](/other/x.md)\n", Meta: map[string]string{"tags": "index"}},
		"/other/x.md":     tagged("# X\n\nA project without its own series cites the root's ADR 0002.\n"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	got := findings(r, CheckReferences)
	want := []string{
		"/dup.md: \"ADR 0003\" ambiguous: /adr/0003-a.md and /adr/0003-b.md share the number",
		"/notes.md: \"ADR-0001\" unlinked: /adr/0001-one.md exists",
		"/notes.md: \"ADR 0009\" dangling",
		"/other/x.md: \"ADR 0002\" unlinked: /adr/0002-two.md exists",
		"/proj/thoughts.md: \"ADR 0001\" unlinked: /proj/adr/0001-local.md exists",
		"/proj/thoughts.md: \"ADR 0002\" not in /proj/adr/: /adr/0002-two.md is another series",
	}
	if len(got) != len(want) {
		t.Fatalf("references: %v", got)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) {
			t.Fatalf("reference %d: got %q, want prefix %q", i, got[i], w)
		}
	}
}

func TestDeepLostMetadata(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md": {Body: "# Hub\n\n- [j](/j.md)\n- [n](/never.md)\n- [b](/broken.md)\n", Meta: map[string]string{"tags": "index"}},
		"/j.md": {Body: "# J\n\nSummary.\n", Meta: map[string]string{"type": "Journal"}, Versions: map[int]fakeDoc{
			1: {Meta: map[string]string{"tags": "journal,x", "importance": "0.6", "type": "Journal"}},
			2: {Meta: map[string]string{"type": "Journal"}},
		}},
		"/never.md":  {Body: "# N\n\nSummary.\n", Versions: map[int]fakeDoc{1: {Meta: map[string]string{}}}},
		"/broken.md": {Body: "# B\n\nSummary.\n", Meta: map[string]string{"chain-valid": "false"}, Versions: map[int]fakeDoc{1: {Meta: map[string]string{"tags": "x"}}}},
	})
	r, err := Run(context.Background(), f, Options{Scope: "/", Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	got := findings(r, CheckLostMetadata)
	if len(got) != 3 {
		t.Fatalf("lost metadata: %v", got)
	}
	if !strings.Contains(got[0], "/broken.md: inconclusive") || !strings.Contains(got[1], "/j.md: candidate: tagged at v1 (2 tags, importance 0.6, type Journal), none at v3") || !strings.Contains(got[2], "/never.md: untagged through") {
		t.Fatalf("lost metadata details: %v", got)
	}
}

func TestReportMarkdownAndClean(t *testing.T) {
	f := newFake(map[string]fakeDoc{"/index.md": {Body: "# Hub\n\n- [a](/a.md)\n", Meta: map[string]string{"tags": "index"}}, "/a.md": tagged("# A\n\nSummary.\n")})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 0 || len(r.Coverage) != 0 {
		t.Fatalf("expected a clean report, got %+v %v", r.Findings, r.Coverage)
	}
	md := r.Markdown()
	for _, want := range []string{"## / hygiene report  (2 docs)", "2 docs, 0 findings", "### Coverage\n- complete"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown lacks %q:\n%s", want, md)
		}
	}
	if _, err := r.JSON(); err != nil {
		t.Fatal(err)
	}
	scoped, err := Run(context.Background(), f, Options{Scope: "/nope/"})
	if err == nil || scoped != nil {
		t.Fatalf("a project scope that does not exist fails the audit, got %v", err)
	}
	drift := &Report{Scope: "/", Findings: []Finding{{Check: CheckTokenDrift, Path: "provision verify-auth", Detail: "token drift: x", Fix: "fix it"}}}
	if md := drift.Markdown(); !strings.Contains(md, "### Token drift (1)\n- provision verify-auth: token drift: x; fix: fix it") {
		t.Fatalf("token drift renders as a check section:\n%s", md)
	}
}

// Findings are reported in document order, which is breadth first: a
// directory's documents, then its subdirectories level by level. The shared
// walker is depth first, so the inventory has to restore this order.
func TestInventoryOrderIsBreadthFirst(t *testing.T) {
	docs := map[string]fakeDoc{}
	for _, p := range []string{
		"/z.md", "/a/one.md", "/a/deep/two.md", "/a/deep/er/three.md", "/b/four.md", "/b/sub/five.md",
	} {
		docs[p] = tagged("# T\n\nSummary.\n")
	}
	a := &audit{store: newFake(docs), opts: Options{Scope: "/"}, docs: map[string]*document{}, dirs: map[string]bool{}}
	if err := a.inventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "[/z.md /a/one.md /b/four.md /a/deep/two.md /b/sub/five.md /a/deep/er/three.md]"
	if got := fmt.Sprint(a.order); got != want {
		t.Errorf("order = %s\n want  %s", got, want)
	}
	for _, dir := range []string{"/", "/a/", "/a/deep/", "/a/deep/er/", "/b/", "/b/sub/"} {
		if !a.dirs[dir] {
			t.Errorf("directory %s missing from the inventory", dir)
		}
	}
}

func TestPromotionCandidates(t *testing.T) {
	body := "# T\n\nFor the team: what this settles.\n"
	stamped := "# T\n\npromoted-via: knowledge\npromoted: mark://w/t.md@v1\n\nFor the team: what this settles.\n"
	docs := map[string]fakeDoc{
		"/index.md":              {Body: "# Hub\n\n- [a](/adr/0001-a.md)\n", Meta: map[string]string{"tags": "hub", "importance": "0.9"}},
		"/adr/0001-a.md":         {Body: body, Meta: map[string]string{"tags": "adr", "type": "Decision", "importance": "0.8"}},
		"/adr/0002-b.md":         {Body: body, Meta: map[string]string{"tags": "adr,promoted", "type": "Decision"}},
		"/adr/0003-c.md":         {Body: stamped, Meta: map[string]string{"tags": "adr", "type": "Decision"}},
		"/adr/2026/0004-d.md":    {Body: body, Meta: map[string]string{"tags": "adr"}},
		"/journal/old.md":        {Body: body, Meta: map[string]string{"tags": "j,promoted", "type": "Decision"}},
		"/architecture.md":       {Body: body, Meta: map[string]string{"tags": "arch", "type": "Architecture", "modified": "2026-06-17T09:00:00Z"}},
		"/notes.md":              {Body: body, Meta: map[string]string{"tags": "n", "type": "Note", "importance": "0.9", "modified": "2026-03-02T10:00:00Z"}},
		"/journal/2026-01-01.md": {Body: body, Meta: map[string]string{"tags": "j", "type": "Decision", "importance": "1"}},
		"/plans/p.md":            {Body: body, Meta: map[string]string{"tags": "p", "type": "Plan", "importance": "0.5"}},
		"/nan.md":                {Body: body, Meta: map[string]string{"tags": "n", "type": "Note", "importance": "NaN"}}, // not a number is below the floor
	}
	r, err := Run(context.Background(), newFake(docs), Options{Scope: "/", Promotion: true})
	if err != nil {
		t.Fatal(err)
	}
	got := findings(r, CheckPromotion)
	want := []string{ // breadth first: root documents, then adr/
		"/architecture.md: type Architecture",
		"/notes.md: type Note, importance 0.9",
		"/adr/0001-a.md: decision record, type Decision, importance 0.8",
		"/adr/2026/0004-d.md: decision record",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("candidates = %q\nwant %q", got, want)
	}
	if r.Promoted != 2 { // the promoted journal entry was never a candidate
		t.Errorf("promoted excluded = %d, want 2", r.Promoted)
	}
	if md := r.Markdown(); !strings.Contains(md, "### Promotion candidates (4)\n") || !strings.Contains(md, ", 2 already promoted, oldest candidate modified 2026-03-02\n") {
		t.Errorf("markdown lacks the section, the excluded count or the oldest candidate:\n%s", md)
	}

	off, err := Run(context.Background(), newFake(docs), Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings(off, CheckPromotion)) != 0 || strings.Contains(off.Markdown(), "already promoted") {
		t.Error("promotion check ran without being asked")
	}
}

func TestPromotionFollowsTheTemplateLayout(t *testing.T) {
	docs := map[string]fakeDoc{
		"/.well-known/demarkus/template.md": {Body: "# T\n\n```text\nstaging: drafts\npromote_types: Spec\npromote_floor: 0.95\n```\n", Meta: map[string]string{"tags": "template"}},
		"/index.md":                         {Body: "# Hub\n", Meta: map[string]string{"tags": "hub"}},
		"/journal/x.md":                     {Body: "# J\n\nA journal day the custom layout does not stage.\n", Meta: map[string]string{"tags": "j", "type": "Spec"}},
		"/drafts/y.md":                      {Body: "# D\n\nStaged under the custom layout.\n", Meta: map[string]string{"tags": "d", "type": "Spec"}},
		"/notes/z.md":                       {Body: "# N\n\nImportant but typed outside the list.\n", Meta: map[string]string{"tags": "n", "type": "Decision", "importance": "0.9"}},
	}
	r, err := Run(context.Background(), newFake(docs), Options{Scope: "/", Promotion: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckPromotion); fmt.Sprint(got) != "[/journal/x.md: type Spec]" {
		t.Errorf("candidates = %q, want only the Spec outside the custom staging", got)
	}
}

func TestValidScopeAcceptsNestedSlugPaths(t *testing.T) {
	for in, want := range map[string]string{"": "/", "/": "/", "/proj/": "/proj/", "proj": "/proj/", "/projects/demarkus": "/projects/demarkus/"} {
		if got, err := ValidScope(in); err != nil || got != want {
			t.Errorf("ValidScope(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"bad slug", "/a/../b/", "/Upper/", "/a//b/"} {
		if _, err := ValidScope(bad); err == nil {
			t.Errorf("ValidScope(%q) accepted", bad)
		}
	}
}

func TestReportMarkdownCapsEachCheck(t *testing.T) {
	r := &Report{Scope: "/", Documents: 1}
	for i := range MaxShownPerCheck + 5 {
		r.Findings = append(r.Findings, Finding{Check: CheckStyle, Path: fmt.Sprintf("/d%d.md", i), Detail: "x"})
	}
	r.Findings = append(r.Findings, Finding{Check: CheckOrphans, Path: "/o.md", Detail: "y"})
	md := r.Markdown()
	for _, want := range []string{
		fmt.Sprintf("### %s (%d)\n", CheckStyle, MaxShownPerCheck+5),
		fmt.Sprintf("- /d%d.md: x\n- and 5 more\n", MaxShownPerCheck-1),
		fmt.Sprintf("### Coverage\n- 5 findings not shown (%d per check); run on a subdirectory for the rest\n- complete", MaxShownPerCheck),
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, fmt.Sprintf("/d%d.md", MaxShownPerCheck)) || !strings.Contains(md, "- /o.md: y\n") {
		t.Fatalf("cap applied per check:\n%s", md)
	}
}

// A world's hubs link absolutely to their own store: with the authority known
// those links are inbound (a directory link names every document in it) and
// a dangling one is broken; without it every absolute link is external.
func TestAbsoluteLinksToTheOwnStoreAreInternal(t *testing.T) {
	docs := map[string]fakeDoc{
		"/index.md":              tagged("# Hub\n\n- [genres](mark://music/genres/index.md)\n"),
		"/genres/index.md":       tagged("# Genres\n\n- [A](mark://music/genres/by-letter/a.md)\n- [records](mark://music/genres/)\n- [gone](mark://music/genres/gone.md)\n- [peer](mark://other/genres/x.md)\n"),
		"/genres/by-letter/a.md": tagged("# A\n\nSummary.\n"),
		"/genres/ululumama.md":   tagged("# Ululumama\n\nSummary.\n"),
	}
	f := newFake(docs)
	f.host = "music"
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckOrphans); len(got) != 0 {
		t.Fatalf("absolute links to the own store are inbound: %v", got)
	}
	if got := findings(r, CheckBrokenLinks); len(got) != 1 || !strings.Contains(got[0], "/genres/index.md: -> /genres/gone.md") {
		t.Fatalf("a dangling absolute link is broken: %v", got)
	}
	r, err = Run(context.Background(), newFake(docs), Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := findings(r, CheckOrphans); len(got) != 3 {
		t.Fatalf("without the authority every absolute link is external: %v", got)
	}
}

func TestDuplicatesNearTier(t *testing.T) {
	typed := func(body string) fakeDoc {
		return fakeDoc{Body: body, Meta: map[string]string{"tags": "store", "type": "Guide"}}
	}
	f := newFake(map[string]fakeDoc{
		"/index.md": {Body: "# Hub\n\n- [a](/a.md)\n- [b](/b.md)\n- [c](/c.md)\n- [d](/d.md)\n- [hub](/patterns.md)\n- [t](/tenants.md)\n- [j](/journal/)\n", Meta: map[string]string{"tags": "index"}},
		"/a.md":     typed(neardtest.LessonDoc),
		"/b.md":     typed(neardtest.RewordedDoc),
		"/c.md":     typed("# Sizing again\n\n" + neardtest.Reworded + "\n\nOne more line of text here.\n"),
		// Joins through /b.md or /c.md: too far from /a.md to be its candidate.
		"/d.md":                  typed("# Sizing once more\n\n" + neardtest.Reworded + "\n\nThe replica index rebuilds lazily on the first body search, so an idle world keeps no section index resident and\n"),
		"/patterns.md":           typed(neardtest.HubDoc),
		"/tenants.md":            typed(neardtest.OtherDoc),
		"/journal/2026-10-21.md": typed("# 2026-10-21\n\n" + neardtest.Reworded + "\n"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	got := findings(r, CheckDuplicates)
	var cluster, contained []string
	for _, g := range got {
		switch {
		case strings.Contains(g, "near-duplicate of"):
			cluster = append(cluster, g)
		case strings.Contains(g, "contained in"):
			contained = append(contained, g)
		default:
			t.Errorf("unexpected finding %q", g)
		}
		if strings.Contains(g, "/journal/") {
			t.Errorf("journal entry in a near-duplicate finding: %q", g)
		}
	}
	if len(cluster) != 1 || !strings.HasPrefix(cluster[0], "/a.md: near-duplicate of /b.md (0.") || !strings.Contains(cluster[0], ", /c.md (0.") {
		t.Errorf("cluster = %v, want one finding at /a.md naming /b.md and /c.md", cluster)
	}
	// A member that joined through another is scored with that edge, never
	// against the first member it may not match.
	if len(cluster) != 1 || !strings.Contains(cluster[0], ", /d.md (0.86 shared with /b.md)") {
		t.Errorf("cluster = %v, want /d.md scored with the member it joined through", cluster)
	}
	for _, want := range []string{"/a.md: contained in /patterns.md#shards (", "/tenants.md: contained in /patterns.md#tenants ("} {
		if !slices.ContainsFunc(contained, func(c string) bool { return strings.HasPrefix(c, want) }) {
			t.Errorf("contained = %v, want a finding %q", contained, want)
		}
	}
	for _, c := range contained {
		if !strings.Contains(c, "/patterns.md#") {
			t.Errorf("contained finding not against a section of the hub: %q", c)
		}
	}
}

// A near-duplicate kept with the override is a decision on the document:
// its hits are filed at it with the reason and no remedy, and it glues no
// cluster together; the undecided members cluster on their own edges.
func TestDuplicatesNearTierOverride(t *testing.T) {
	typed := func(body string) fakeDoc {
		return fakeDoc{Body: body, Meta: map[string]string{"tags": "store", "type": "Guide"}}
	}
	kept := func(body, reason string) fakeDoc {
		d := typed(body)
		d.Meta[neardup.OverrideKey] = reason
		return d
	}
	f := newFake(map[string]fakeDoc{
		"/index.md":    {Body: "# Hub\n\n- [a](/a.md)\n- [b](/b.md)\n- [c](/c.md)\n- [t](/tenants.md)\n- [hub](/patterns.md)\n", Meta: map[string]string{"tags": "index"}},
		"/a.md":        typed(neardtest.LessonDoc),
		"/b.md":        kept(neardtest.RewordedDoc, " quoted on purpose "),
		"/c.md":        typed("# Sizing again\n\n" + neardtest.Reworded + "\n\nOne more line of text here.\n"),
		"/tenants.md":  kept(neardtest.OtherDoc, "the hub quotes it"),
		"/patterns.md": typed(neardtest.HubDoc),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Finding{
		"/a.md: near-duplicate of":    {Detail: "near-duplicate of /c.md (0.", Fix: "keep one, append to or link the rest"},
		"/b.md: near-duplicate of /a": {Detail: "near-duplicate of /a.md (0.76 shared) (override: quoted on purpose)"},
		"/b.md: near-duplicate of /c": {Detail: "near-duplicate of /c.md (0.", Fix: ""},
		"/tenants.md: contained in":   {Detail: "contained in /patterns.md#tenants (1.00) (override: the hub quotes it)"},
	}
	for name, w := range want {
		path, prefix, _ := strings.Cut(name, ": ")
		g := duplicateFinding(r, path, prefix)
		if !strings.HasPrefix(g.Detail, w.Detail) || g.Fix != w.Fix {
			t.Errorf("%s = %+v, want detail %q fix %q", name, g, w.Detail, w.Fix)
		}
	}
	if g := duplicateFinding(r, "/b.md", "near-duplicate of /c"); !strings.HasSuffix(g.Detail, " (override: quoted on purpose)") {
		t.Errorf("the overridden document's second hit = %+v, want the reason", g)
	}
	for _, g := range r.Findings {
		if g.Check == CheckDuplicates && strings.Contains(g.Detail, "/b.md") {
			t.Errorf("a decided document glued a cluster: %+v", g)
		}
	}

	// An overridden copy does not stand in for an identical undecided one:
	// the lesson's undecided twin still clusters with the rewording.
	f = newFake(map[string]fakeDoc{
		"/index.md": {Body: "# Hub\n\n- [a](/a.md)\n- [b](/b.md)\n- [c](/c.md)\n", Meta: map[string]string{"tags": "index"}},
		"/a.md":     kept(neardtest.LessonDoc, "quoted on purpose"),
		"/b.md":     typed(neardtest.LessonDoc),
		"/c.md":     typed(neardtest.RewordedDoc),
	})
	if r, err = Run(context.Background(), f, Options{Scope: "/"}); err != nil {
		t.Fatal(err)
	}
	if g := duplicateFinding(r, "/b.md", "near-duplicate of"); g.Detail != "near-duplicate of /c.md (0.76 shared)" || g.Fix == "" {
		t.Errorf("twin of an overridden copy = %+v, want it clustered with /c.md", g)
	}
}

// duplicateFinding is the duplicate finding at path whose detail starts
// with prefix; zero when there is none.
func duplicateFinding(r *Report, path, prefix string) Finding {
	for _, g := range r.Findings {
		if g.Check == CheckDuplicates && g.Path == path && strings.HasPrefix(g.Detail, prefix) {
			return g
		}
	}
	return Finding{}
}

// Generated graph data is no document to audit: not inventoried, not read,
// and a link to it is not confirmed. Prose may mention it.
func TestGeneratedGraphDataIsNotAudited(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md":                    tagged("# Hub\n\n- [notes](/notes.md)\n"),
		"/notes.md":                    tagged("# Notes\n\nSummary. See [the graph](/graph.md) and [its snapshot](/graph/manifest.md).\n"),
		"/graph.md":                    {Body: "# Document Graph\n\n[gone](/gone.md)\n"},
		"/graph/shards/a/nodes-000.md": {Body: "# Graph Snapshot Shard\n"},
	})
	f.missing["/graph/manifest.md"] = protocol.StatusServerError
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 0 {
		t.Errorf("findings = %+v, want none", r.Findings)
	}
}

// A hub is a hub by the one rule: the document named after a directory
// files a stale entry for its broken link as an index.md does.
func TestDirNamedHubFilesAStaleIndexEntry(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md":     tagged("# Root\n\n- [plans](/plans.md)\n"),
		"/plans.md":     tagged("# Plans\n\nEvery plan, one link each.\n\n- [a](/plans/a.md)\n- [gone](/plans/gone.md)\n"),
		"/plans/a.md":   tagged("# A\n\nSummary.\n"),
		"/notes.md":     tagged("# Notes\n\nProse with a [dead link](/plans/gone.md).\n"),
		"/notes/n.md":   tagged("# N\n\nSummary.\n"),
		"/other.md":     tagged("# Other\n\nProse with a [dead link](/plans/gone.md) and [n](/notes/n.md), [notes](/notes.md).\n"),
		"/other-dir.md": tagged("# D\n\nSummary [o](/other.md).\n"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	got := findings(r, CheckStaleIndex)
	if len(got) != 2 || !strings.Contains(got[0], "/notes.md: -> /plans/gone.md") || !strings.Contains(got[1], "/plans.md: -> /plans/gone.md") {
		t.Fatalf("stale index entries = %v, want the two documents named after a directory and not /other.md", got)
	}
}

// A finding names the kind of fix; only the surface showing it names a command.
func TestFindingsCarryAFixKindAndNoCommand(t *testing.T) {
	f := newFake(map[string]fakeDoc{
		"/index.md":  tagged("# Hub\n\nEvery document, one link each.\n\n- [a](/a.md)\n"),
		"/a.md":      tagged("# A\n\nWhat A settles for readers.\n\n## Done 2026-10-12\n\nx\n"),
		"/lonely.md": tagged("# Lonely\n\nWhat lonely settles for readers.\n"),
	})
	r, err := Run(context.Background(), f, Options{Scope: "/"})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, fd := range r.Findings {
		if strings.Contains(fd.Fix, "/soul-") || strings.Contains(fd.Fix, "mark_") || strings.Contains(fd.Fix, "/promote") {
			t.Errorf("finding names a surface command: %+v", fd)
		}
		kinds[fd.Check] = fd.FixKind
	}
	if kinds[CheckOrphans] != FixArchive || kinds[CheckDocumentShape] != FixCurate {
		t.Fatalf("fix kinds = %v", kinds)
	}
	if md := r.Markdown(); !strings.Contains(md, "- /lonely.md: no inbound link from any document in scope; fix: archive /lonely.md (or link it from its hub)\n") || strings.Contains(md, "soul") {
		t.Errorf("a report without a surface names the action alone:\n%s", md)
	}
	r.Commands = Commands{Curate: func(p string) string { return "/x-curate " + p }, Batch: func(p string) string { return "x_curate " + p }}
	if md := r.Markdown(); !strings.Contains(md, "fix: /x-curate /a.md\n") || !strings.Contains(md, "fixable: x_curate / proposes") {
		t.Errorf("the surface's commands are not cited:\n%s", md)
	}
}
