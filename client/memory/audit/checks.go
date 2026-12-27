package audit

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/memory/gate"
	"github.com/latebit-io/demarkus/client/memory/hub"
	"github.com/latebit-io/demarkus/client/memory/promote"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
	"github.com/latebit-io/demarkus/protocol/neardup"
	"github.com/latebit-io/demarkus/protocol/stylerules"
)

// Check names in report order.
const (
	CheckBrokenLinks   = "Broken links"
	CheckUnresolved    = "Unresolved links"
	CheckOrphans       = "Orphans"
	CheckStaleIndex    = "Stale index entries"
	CheckMissingHub    = "Missing hub"
	CheckUntitled      = "Untitled"
	CheckADRSequence   = "ADR sequence"
	CheckUntagged      = "Untagged"
	CheckUntyped       = "Untyped"
	CheckPolicy        = "Policy compliance"
	CheckPolicyFloor   = "Policy floor"
	CheckDuplicates    = "Duplicate content"
	CheckHubShape      = "Hub shape"
	CheckOversized     = "Oversized"
	CheckDocumentShape = "Document shape"
	CheckStyle         = "Style"
	CheckFrontmatter   = "In-body frontmatter"
	CheckContent       = "Secrets and personal data"
	CheckHiddenText    = "Hidden text"
	CheckInjection     = "Text that steers an agent"
	CheckTainted       = "Written after untrusted input"
	CheckClassifier    = "Flagged by the classifier"
	CheckStyleGuide    = "Style guide stale"
	CheckReferences    = "Dangling and unlinked references"
	CheckDrift         = "Source drift"
	CheckLostMetadata  = "Metadata lost across versions"
	CheckPromotion     = "Promotion candidates"
	CheckTokenDrift    = "Token drift"
)

// CheckOrder is the report section order, most actionable first.
var CheckOrder = []string{
	CheckBrokenLinks, CheckUnresolved, CheckOrphans, CheckStaleIndex, CheckMissingHub, CheckUntitled,
	CheckADRSequence, CheckUntagged, CheckUntyped, CheckPolicy, CheckPolicyFloor, CheckDuplicates, CheckHubShape, CheckOversized,
	CheckDocumentShape, CheckStyle, CheckFrontmatter, CheckContent, CheckHiddenText, CheckInjection, CheckTainted, CheckClassifier, CheckStyleGuide, CheckReferences, CheckDrift, CheckLostMetadata, CheckPromotion, CheckTokenDrift,
}

// checkLinks: a target absent from the live inventory is broken when a fetch
// says not-found or archived, fine when it serves (outside the scope), any
// other status is unresolved, and targets past the budget go to Coverage.
func (a *audit) checkLinks(ctx context.Context) {
	confirmed := map[string]string{}
	var unconfirmed []string
	for _, p := range a.order {
		for _, target := range a.docs[p].links {
			if _, ok := a.docs[target]; ok {
				continue
			}
			if protocol.IsGeneratedGraphPath(target) {
				a.graphLink(a.docs[p], target)
				continue
			}
			status, known := confirmed[target]
			if !known {
				if len(confirmed) >= MaxLinkConfirms {
					unconfirmed = append(unconfirmed, p+" -> "+target)
					continue
				}
				status = a.confirm(ctx, target)
				confirmed[target] = status
			}
			switch {
			case live(status):
			case status == protocol.StatusArchived && !elsewhere(target):
				a.leads.unlink = append(a.leads.unlink, unlinkLead{path: p, target: target, check: CheckBrokenLinks, what: "archived documents", findings: a.brokenLink(p, target, status, "drop the link")})
			case status == protocol.StatusNotFound, status == protocol.StatusArchived:
				a.brokenLink(p, target, status, "fix the link or restore the target")
			default:
				a.add(CheckUnresolved, p, "-> "+target+" (fetch: "+status+")", "check access or the server, then re-run")
			}
		}
	}
	if len(unconfirmed) > 0 {
		shown := unconfirmed[:min(len(unconfirmed), maxUnconfirmedShown)]
		a.note("link confirmation budget of %d fetches spent; %d links unconfirmed, first %d: %s", MaxLinkConfirms, len(unconfirmed), len(shown), strings.Join(shown, ", "))
	}
}

// graphLink: a link to generated graph data is never confirmed. On a hub it
// is a stale entry: hubs name documents, and an earlier audit asked for it.
func (a *audit) graphLink(d *document, target string) {
	if !a.isHub(d.path, d.body) {
		return
	}
	found := a.add(CheckStaleIndex, d.path, "-> "+target+" (hub links generated graph data)", "drop the bullet")
	a.leads.unlink = append(a.leads.unlink, unlinkLead{path: d.path, target: target, check: CheckStaleIndex, what: "generated graph data", findings: []int{found}})
}

func elsewhere(target string) bool { return !strings.HasPrefix(target, "/") }

func (a *audit) confirm(ctx context.Context, target string) string {
	read := a.store.Fetch
	if elsewhere(target) {
		read = a.opts.Elsewhere
	}
	resp, err := read(ctx, target)
	if err != nil {
		a.note("confirm %s failed: %v", target, err)
		return "error"
	}
	return resp.Status
}

// brokenLink: a hub's broken link is also a stale index entry; the
// findings' indices are returned.
func (a *audit) brokenLink(p, target, status, fix string) []int {
	found := []int{a.add(CheckBrokenLinks, p, "-> "+target+" (fetch: "+status+")", fix)}
	if a.isHub(p, a.docs[p].body) {
		word := "missing"
		if status == protocol.StatusArchived {
			word = "archived"
		}
		found = append(found, a.add(CheckStaleIndex, p, "-> "+target+" (hub links a "+word+" document)", fix))
	}
	return found
}

// checkOrphans: a live document nothing in scope links to, the hub
// excepted. A link to a directory reaches every document directly in it, so
// a hub that links /journal/ covers each dated entry.
func (a *audit) checkOrphans() {
	inbound, reachedDirs := map[string]bool{}, map[string]bool{}
	for _, p := range a.order {
		for _, t := range a.docs[p].links {
			inbound[t] = true
		}
		for _, dir := range a.docs[p].dirLinks {
			reachedDirs[dir] = true
		}
	}
	scopeHub := hub.Paths(a.opts.Scope)[0]
	for _, p := range a.order {
		d := a.docs[p]
		if p == scopeHub || !live(d.status) || inbound[p] || reachedDirs[path.Dir(p)+"/"] {
			continue
		}
		a.leads.orphans = append(a.leads.orphans, lead{p, a.fixBy(a.add(CheckOrphans, p, "no inbound link from any document in scope", "or link it from its hub"), FixArchive)})
	}
}

// checkHubs: a project (each top-level directory at the root, else the
// scope) holding documents a hub should name and no hub at hub.Paths.
func (a *audit) checkHubs(ctx context.Context) {
	counts := map[string]int{}
	for _, p := range a.order {
		if !hub.Linkable(p) {
			continue
		}
		project := a.opts.Scope
		if project == "/" {
			head, _, nested := strings.Cut(strings.TrimPrefix(p, "/"), "/")
			if !nested {
				continue
			}
			project = "/" + head + "/"
		}
		counts[project]++
	}
	for _, dir := range slices.Sorted(maps.Keys(counts)) {
		switch {
		case a.hasHub(ctx, dir):
		case a.layout.JournalDir(dir):
			a.add(CheckMissingHub, dir, fmt.Sprintf("%d documents that are not dated entries; a journal needs only its directory link", counts[dir]), "rename them to <date>.md or move them out")
		default:
			a.leads.hubs = append(a.leads.hubs, lead{dir, a.add(CheckMissingHub, dir, fmt.Sprintf("%d documents and no %s", counts[dir], strings.Join(hub.Paths(dir), " or ")), "publish a hub linking each document once")})
		}
	}
}

// hasHub: the inventory holds a hub of dir, or one outside the scope (the
// scope's own <dir>.md) answers a fetch; a failed fetch is a coverage gap.
func (a *audit) hasHub(ctx context.Context, dir string) bool {
	for _, p := range hub.Paths(dir) {
		if _, ok := a.docs[p]; ok {
			return true
		}
		if strings.HasPrefix(p, a.opts.Scope) {
			continue
		}
		switch status := a.confirm(ctx, p); status {
		case protocol.StatusNotFound, protocol.StatusArchived:
			continue
		case protocol.StatusOK:
		default:
			a.note("hub check of %s skipped: %s returned %s", dir, p, status)
		}
		return true
	}
	return false
}

func (a *audit) checkTitles() {
	for _, p := range a.order {
		if d := a.docs[p]; live(d.status) && title(d) == "" {
			a.add(CheckUntitled, p, "no H1 and no title metadata", "add a # H1")
		}
	}
}

// adrIndex maps each adr directory to its numbered records.
func (a *audit) adrIndex() map[string]map[int][]string {
	byDir := map[string]map[int][]string{}
	for _, p := range a.order {
		dir := path.Dir(p)
		m := adrFileRe.FindStringSubmatch(path.Base(p))
		if !layout.IsADRDir(dir) || m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil { // unreachable: the regex guarantees four digits
			a.note("adr %s: unparsable number %q", p, m[1])
			continue
		}
		if byDir[dir] == nil {
			byDir[dir] = map[int][]string{}
		}
		byDir[dir][n] = append(byDir[dir][n], p)
	}
	return byDir
}

// checkADRSequence: per adr directory, duplicate or gapped NNNN prefixes.
func (a *audit) checkADRSequence() {
	byDir := a.adrIndex()
	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		nums := byDir[dir]
		highest := 0
		for n, paths := range nums {
			highest = max(highest, n)
			if len(paths) > 1 {
				slices.Sort(paths)
				a.add(CheckADRSequence, dir+"/", fmt.Sprintf("%0*d used by %s", adrNumberWidth, n, strings.Join(paths, ", ")), "renumber one of them")
			}
		}
		var gaps []string
		for n := 1; n <= highest; n++ {
			if _, ok := nums[n]; !ok {
				gaps = append(gaps, fmt.Sprintf("%0*d", adrNumberWidth, n))
			}
		}
		if len(gaps) > 0 {
			a.add(CheckADRSequence, dir+"/", "missing "+strings.Join(gaps, ", "), "restore the record or note the retired number in the hub")
		}
	}
}

// checkMetadata: tags and OKF type, navigation leaves exempt from type.
func (a *audit) checkMetadata() {
	for _, p := range a.order {
		d := a.docs[p]
		if !live(d.status) {
			continue
		}
		if strings.TrimSpace(d.meta["tags"]) == "" {
			a.add(CheckUntagged, p, "no tags; findable only by title or path", "re-publish with metadata.tags")
		}
		if gate.NavExempt(p) {
			continue
		}
		if t := d.meta["type"]; t == "" || t == "Document" {
			detail := "type missing"
			if t != "" {
				detail = "type=Document (generic default)"
			}
			i := a.add(CheckUntyped, p, detail, "re-publish with metadata.type (Reference, Decision, Architecture, Plan, Journal, Guide)")
			if a.layout.JournalEntry(p) {
				a.leads.journalType = append(a.leads.journalType, lead{p, i})
			}
		}
	}
}

func (a *audit) checkDuplicates(ctx context.Context) {
	byHash := map[string][]string{}
	for _, p := range a.order {
		if d := a.docs[p]; live(d.status) && d.meta["content-hash"] != "" {
			byHash[d.meta["content-hash"]] = append(byHash[d.meta["content-hash"]], p)
		}
	}
	for _, h := range slices.Sorted(maps.Keys(byHash)) {
		paths := byHash[h]
		if len(paths) < 2 {
			continue
		}
		slices.Sort(paths)
		a.add(CheckDuplicates, paths[0], "identical body at "+strings.Join(paths[1:], ", "), "keep one and link the rest")
	}
	a.checkNearDuplicates(ctx)
}

// checkNearDuplicates files the near tier: reworded copies as one finding
// per cluster, documents a longer one holds; the first of identical copies
// stands in. The scan is quadratic and stops at the audit timeout, noted.
func (a *audit) checkNearDuplicates(ctx context.Context) {
	docs := a.nearDocs()
	others := func(own string) func(yield func(neardup.Target) bool) {
		return func(yield func(neardup.Target) bool) {
			for i, q := range a.order {
				if i%256 == 0 && ctx.Err() != nil {
					return
				}
				if doc := docs[q]; q != own && doc != nil && !yield(doc.Target(q)) {
					return
				}
			}
		}
	}
	cluster := newClusters()
	// edges keeps every near-duplicate pair's score, so a member joined
	// through another is reported with an edge it has, never a score
	// against a document it may not match.
	edges := map[string]map[string]float64{}
	var held []Finding // a document's own findings, in order
	scanned := 0
	for _, p := range a.order {
		doc, ok := docs[p]
		if !ok {
			continue
		}
		if ctx.Err() != nil {
			a.note("near-duplicate scan stopped at the audit timeout after %d of %d documents; the rest were not compared", scanned, len(docs))
			break
		}
		scanned++
		reason := a.overridden(p)
		for _, h := range neardup.Scan(doc.Whole, others(p)) {
			whole := h.Verdict == neardup.VerdictNearDuplicate && h.Anchor == ""
			switch {
			// The override is a decision on the document: its hits are on
			// record with the reason, and it glues no cluster together.
			case reason != "":
				held = append(held, Finding{Path: p, Detail: withOverride(h.String(), reason)})
			case whole && a.overridden(h.Path) != "":
			case whole:
				cluster.join(p, h.Path)
				for a, b := range map[string]string{p: h.Path, h.Path: p} {
					if edges[a] == nil {
						edges[a] = map[string]float64{}
					}
					edges[a][b] = max(edges[a][b], h.Score)
				}
			default:
				held = append(held, Finding{Path: p, Detail: h.String(), Fix: "append to or link the existing document"})
			}
		}
	}
	for _, members := range cluster.groups() {
		a.fileCluster(members, edges)
	}
	for _, f := range held {
		a.add(CheckDuplicates, f.Path, f.Detail, f.Fix)
	}
}

// nearDocs is the analysed body of every live document the near tier
// judges: the first undecided one of identical copies stands in, while an
// overridden document always speaks for itself.
func (a *audit) nearDocs() map[string]*neardup.Doc {
	docs := make(map[string]*neardup.Doc)
	seenHash := map[string]bool{}
	for _, p := range a.order {
		d := a.docs[p]
		if !live(d.status) || a.layout.RepeatsByDesign(p) {
			continue
		}
		if hash := d.meta["content-hash"]; hash != "" && a.overridden(p) == "" {
			if seenHash[hash] {
				continue
			}
			seenHash[hash] = true
		}
		if doc := neardup.Analyze(d.body); doc.Whole.Sig != 0 {
			docs[p] = &doc
		}
	}
	return docs
}

// fileCluster reports one cluster at its first member, the rest with the
// edge each has: to the first, else to the strongest partner.
func (a *audit) fileCluster(members []string, edges map[string]map[string]float64) {
	first := members[0]
	parts := make([]string, 0, len(members)-1)
	for _, m := range members[1:] {
		if score, direct := edges[m][first]; direct {
			parts = append(parts, fmt.Sprintf("%s (%.2f shared)", m, score))
			continue
		}
		partner := strongest(edges[m])
		parts = append(parts, fmt.Sprintf("%s (%.2f shared with %s)", m, edges[m][partner], partner))
	}
	a.add(CheckDuplicates, first, "near-duplicate of "+strings.Join(parts, ", "), "keep one, append to or link the rest")
}

// overridden is the reason a document was kept beside its near-duplicate.
func (a *audit) overridden(p string) string {
	return strings.TrimSpace(a.docs[p].meta[neardup.OverrideKey])
}

// withOverride is a finding's wording once a recorded reason settles it.
func withOverride(detail, reason string) string {
	return detail + " (override: " + reason + ")"
}

// strongest is the partner with the highest score, the first path on a tie.
func strongest(scores map[string]float64) string {
	best := ""
	for partner, score := range scores {
		if best == "" || score > scores[best] || score == scores[best] && partner < best {
			best = partner
		}
	}
	return best
}

// clusters is union-find over paths, for one finding per reworded group.
type clusters struct{ parent map[string]string }

func newClusters() *clusters { return &clusters{parent: map[string]string{}} }

func (c *clusters) find(p string) string {
	if _, ok := c.parent[p]; !ok {
		c.parent[p] = p
	}
	for c.parent[p] != p {
		c.parent[p] = c.parent[c.parent[p]]
		p = c.parent[p]
	}
	return p
}

func (c *clusters) join(a, b string) {
	ra, rb := c.find(a), c.find(b)
	if ra != rb {
		c.parent[max(ra, rb)] = min(ra, rb)
	}
}

// groups lists each cluster of two or more, members sorted, by first member.
func (c *clusters) groups() [][]string {
	byRoot := map[string][]string{}
	for p := range c.parent {
		byRoot[c.find(p)] = append(byRoot[c.find(p)], p)
	}
	var out [][]string
	for _, members := range byRoot {
		if len(members) < 2 {
			continue
		}
		slices.Sort(members)
		out = append(out, members)
	}
	slices.SortFunc(out, func(x, y []string) int { return strings.Compare(x[0], y[0]) })
	return out
}

// checkShape runs the gate once per body and files each finding under the
// check its rule id belongs to. A missing H1 is the Untitled check's.
func (a *audit) checkShape() {
	for _, p := range a.order {
		d := a.docs[p]
		if !live(d.status) {
			continue
		}
		for _, problem := range gate.AuditProblems(p, d.body, d.meta["description"]) {
			id, _, _ := strings.Cut(problem, ": ")
			switch id {
			case stylerules.H1:
			case stylerules.Frontmatter:
				a.leads.frontmatter = append(a.leads.frontmatter, lead{p, a.add(CheckFrontmatter, p, problem, "strip the block and re-publish with metadata out of band")})
			case stylerules.EmDash, stylerules.DuplicateHeading:
				a.fixBy(a.add(CheckStyle, p, problem, ""), FixCurate)
			case stylerules.HubSize, stylerules.HubBullet, stylerules.HubFanout:
				a.fixBy(a.add(CheckHubShape, p, problem, ""), FixCurate)
			case stylerules.Size:
				a.fixBy(a.add(CheckOversized, p, problem, "hub plus topic files"), FixCurate)
			case stylerules.DescriptionShort, stylerules.DescriptionRestatesTitle, stylerules.DescriptionPlaceholder, stylerules.DescriptionMismatch:
				a.add(CheckDocumentShape, p, problem, "re-publish with metadata.description equal to the H1 summary line")
			default:
				a.fixBy(a.add(CheckDocumentShape, p, problem, ""), FixCurate)
			}
		}
	}
}

// checkReferences: ADR mentions in prose that are not links. Resolved against
// the inventory and the citing body's own links, fenced code excluded.
func (a *audit) checkReferences() {
	byDir := a.adrIndex()
	for _, p := range a.order {
		d := a.docs[p]
		if !live(d.status) {
			continue
		}
		own := ""
		if m := adrFileRe.FindStringSubmatch(path.Base(p)); m != nil && layout.IsADRDir(path.Dir(p)) {
			own = m[1]
		}
		seen := map[string]bool{}
		for _, m := range adrMentions(d.body) {
			if m.num == own || seen[m.num] {
				continue
			}
			seen[m.num] = true
			ref := resolveADR(byDir, p, m.n)
			switch {
			case len(ref.records) == 0:
				a.add(CheckReferences, p, fmt.Sprintf("%q dangling: no adr/%s-*.md in scope", m.text, m.num), "restore the record or drop the reference")
			case slices.ContainsFunc(ref.records, func(r string) bool { return slices.Contains(d.links, r) }):
			case ref.foreign:
				a.add(CheckReferences, p, fmt.Sprintf("%q not in %s: %s is another series", m.text, ref.series, ref.records[0]), "link it if that record is meant")
			case len(ref.records) > 1:
				a.add(CheckReferences, p, fmt.Sprintf("%q ambiguous: %s share the number", m.text, strings.Join(ref.records, " and ")), "renumber one (ADR sequence), then link the record meant")
			default:
				i := a.add(CheckReferences, p, fmt.Sprintf("%q unlinked: %s exists but the body has no link to it", m.text, ref.records[0]), "[ADR "+m.num+"]("+ref.records[0]+")")
				a.leads.adr = append(a.leads.adr, adrLead{lead: lead{p, i}, num: m.num, record: ref.records[0]})
			}
		}
	}
}

// adrMention is one ADR citation outside code: its text, number (padded and
// as read) and offsets. A range ("ADR 0001 to 0027") cites neither end.
type adrMention struct {
	text, num  string
	n          int
	start, end int
}

// adrMentions are the body's ADR citations in order; the check and the fix
// read the same ones.
func adrMentions(body string) []adrMention {
	masked := stripCode(body)
	var out []adrMention
	for _, m := range adrReferenceRe.FindAllStringSubmatchIndex(masked, -1) {
		if m[4] >= 0 {
			continue
		}
		n, err := strconv.Atoi(masked[m[2]:m[3]])
		if err != nil {
			continue // unreachable: the regex matches digits only
		}
		out = append(out, adrMention{text: body[m[0]:m[1]], num: fmt.Sprintf("%0*d", adrNumberWidth, n), n: n, start: m[0], end: m[1]})
	}
	return out
}

// adrRef is what one ADR number names from a citing document.
type adrRef struct {
	records []string // sorted; more than one is a duplicated number
	series  string   // the nearest series walking up, with its slash; "" when none
	foreign bool     // records are in a series above it: another project's numbering
}

// resolveADR finds the number in the nearest adr directory walking up that
// has it. Only a record in the document's own (nearest) series is provable.
func resolveADR(byDir map[string]map[int][]string, from string, n int) adrRef {
	var ref adrRef
	for dir := path.Dir(from); ; dir = path.Dir(dir) {
		series := path.Join(dir, "adr")
		if nums, ok := byDir[series]; ok {
			if ref.series == "" {
				ref.series = series + "/"
			}
			if records := nums[n]; len(records) > 0 {
				ref.records = slices.Sorted(slices.Values(records))
				ref.foreign = ref.series != series+"/"
				return ref
			}
		}
		if dir == "/" || dir == "." {
			return ref
		}
	}
}

// checkLostMetadata (deep): an untagged document with history whose earlier
// version carried tags, reported as a repair candidate.
func (a *audit) checkLostMetadata(ctx context.Context) {
	fetches := 0
	spend := func(where string) bool {
		if fetches >= MaxVersionFetches {
			a.note("version budget of %d fetches spent at %s; later history unchecked", MaxVersionFetches, where)
			return false
		}
		fetches++
		return true
	}
	for _, p := range a.order {
		d := a.docs[p]
		if !live(d.status) || strings.TrimSpace(d.meta["tags"]) != "" {
			continue
		}
		current, err := strconv.Atoi(d.meta["version"])
		if err != nil {
			// A missing or unparsable version leaves nothing to walk; the
			// document is still reported as untagged by checkMetadata.
			continue
		}
		if current < 2 || !spend(p) {
			continue
		}
		vr, err := a.store.Versions(ctx, p)
		if err != nil || vr.Status != protocol.StatusOK {
			a.note("versions %s: %s", p, statusOrErr(vr.Status, err))
			continue
		}
		if vr.Metadata["chain-valid"] == "false" {
			a.add(CheckLostMetadata, p, "inconclusive: "+vr.Metadata["chain-error"], "")
			continue
		}
		found := false
		for v := current - 1; v >= 1 && current-v <= MaxVersionsPerDoc && spend(p); v-- {
			resp, err := a.store.Fetch(ctx, protocol.VersionPath(p, v))
			if err != nil || resp.Status != protocol.StatusOK {
				a.note("fetch %s: %s", protocol.VersionPath(p, v), statusOrErr(resp.Status, err))
				break
			}
			if strings.TrimSpace(resp.Metadata["tags"]) == "" {
				continue
			}
			found = true
			a.add(CheckLostMetadata, p, fmt.Sprintf("candidate: tagged at v%d (%s), none at v%d", v, describeMeta(resp.Metadata), current),
				fmt.Sprintf("force-fetch v%d, publish that body with its metadata map plus the v%d fields, expected_version %d, on_conflict fail; confirm with the user first", current, v, current))
			break
		}
		if !found {
			a.add(CheckLostMetadata, p, fmt.Sprintf("untagged through the last %d versions; never tagged", min(current-1, MaxVersionsPerDoc)), "curation, not repair")
		}
	}
}

// checkPromotion (on request): live documents an adr directory, a shared
// type or high importance marks as team knowledge; hubs and staging
// directories never qualify. The promoted ones (tag or marker) are counted.
func (a *audit) checkPromotion() {
	for _, p := range a.order {
		d := a.docs[p]
		if !live(d.status) || gate.NavExempt(p) {
			continue
		}
		why := a.layout.Qualifies(p, d.meta)
		if why == "" {
			continue
		}
		if promote.IsPromoted(d.meta, d.body) {
			a.promoted++
			continue
		}
		// The server stamps modified in UTC, so the strings order.
		if m := d.meta["modified"]; m != "" && (a.oldestCandidate == "" || m < a.oldestCandidate) {
			a.oldestCandidate = m
		}
		a.fixBy(a.add(CheckPromotion, p, why, ""), FixPromote)
	}
}

func describeMeta(m map[string]string) string {
	parts := []string{strconv.Itoa(len(protocol.SplitTags(m["tags"]))) + " tags"}
	for _, k := range []string{"importance", "type"} {
		if v := m[k]; v != "" {
			parts = append(parts, k+" "+v)
		}
	}
	return strings.Join(parts, ", ")
}

func statusOrErr(status string, err error) string {
	if err != nil {
		return err.Error()
	}
	return status
}

// stripCode blanks code (fences, indented blocks, spans) so ADR mentions in
// examples do not count.
func stripCode(body string) string {
	out := []byte(body)
	for _, seg := range mdoutline.CodeSegments(body) {
		for i := seg.Start; i < seg.Stop; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return string(out)
}

func sortedUnique(in []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(in)))
}
