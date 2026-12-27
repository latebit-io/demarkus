// Package doctor audits a demarkus store for catalog hygiene: broken links,
// orphans, missing hubs, untagged and untyped documents, hub and document
// shape, ADR gaps and references. It reads every document in scope once and
// derives every check from that pass, so the report is exact within its
// bounds. It never writes.
package audit

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/links"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
	"github.com/latebit-io/demarkus/protocol/publishpolicy"
)

// Bounds keep one audit affordable on a large store; each bound hit is
// reported under Coverage, never silently truncated.
const (
	MaxListCalls      = 1000
	MaxDocuments      = 10000
	MaxBodyBytes      = 64 << 20
	MaxLinkConfirms   = 50
	MaxPinConfirms    = 50 // pin targets the inventory lacks, read by path
	MaxVersionFetches = 100
	MaxVersionsPerDoc = 10
	// MaxShownPerCheck caps one section of the Markdown report; the JSON
	// report is complete. A whole-store run otherwise outgrows an MCP result.
	MaxShownPerCheck = 20
	MaxAuditDuration = 10 * time.Minute
	// maxUnconfirmedShown caps the pairs listed in the coverage note; the count stays exact.
	maxUnconfirmedShown = 10
	adrNumberWidth      = 4
)

var (
	// Group 2 is a range tail ("to 0027", "-0027"): a span, not a citation.
	adrReferenceRe = regexp.MustCompile(`(?i)\bADR[ -]?#?(\d{3,4})\b(\s*(?:-|–|to|through)\s*(?:ADR[ -]?#?)?\d{3,4}\b)?`)
	adrFileRe      = regexp.MustCompile(`^(\d{4})-.*\.md$`)
)

// Store is the read surface an audit needs. Every method returns the wire
// response so callers see status text, not a translated error.
type Store interface {
	// Authority is how the surface names the store ("host:port", or a world
	// name behind a broker), so a mark:// link to it is internal; "" for none.
	Authority() string
	List(ctx context.Context, dir string, includeArchived bool, cursor string) (protocol.Response, error)
	Fetch(ctx context.Context, docPath string) (protocol.Response, error)
	Versions(ctx context.Context, docPath string) (protocol.Response, error)
}

// Options select the audit scope and optional checks.
type Options struct {
	Scope     string        // "/" or a directory path of slugs, "/<slug>/"
	Deep      bool          // metadata lost across versions
	Promotion bool          // documents worth lifting to a shared knowledge system
	Timeout   time.Duration // whole audit; 0 is MaxAuditDuration
	// Floor is the policy the store's own policy is merged over (the floor
	// world's, behind a knowledge broker); nil means none.
	Floor *publishpolicy.Policy
	// Skip names documents the audit leaves out: the caller's own output.
	Skip []string
	// Elsewhere reads another store's document; nil skips links there.
	Elsewhere func(ctx context.Context, url string) (protocol.Response, error)
}

// Finding is one report line: the document, what is wrong, and the fix.
// FixKind marks a fix one of the surface's commands settles for Path; Fix is
// then what to add to it, never a command. Fixable: the report's Plan settles it.
type Finding struct {
	Check  string `json:"check"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
	// Owner is who a drift finding goes to; "" for every other check.
	Owner   string `json:"owner,omitempty"`
	Fix     string `json:"fix,omitempty"`
	FixKind string `json:"fix_kind,omitempty"`
	Fixable bool   `json:"fixable,omitempty"`
}

// Report is the audit result. Coverage lists every bound hit and every call
// that failed, so an empty findings list is only "all clean" when Coverage
// is empty too.
type Report struct {
	Scope     string    `json:"scope"`
	Documents int       `json:"documents"`
	Findings  []Finding `json:"findings"`
	Coverage  []string  `json:"coverage"`
	Deep      bool      `json:"deep"`
	// Promoted counts the documents the promotion check excluded as already
	// promoted and OldestCandidate is the earliest modified stamp among the
	// rest; both read on the summary line only when that check ran.
	Promotion       bool      `json:"promotion"`
	Promoted        int       `json:"promoted,omitempty"`
	OldestCandidate string    `json:"oldest_candidate,omitempty"`
	Freshness       Freshness `json:"freshness"`
	// Plan is what apply would write; a surface shows it, never the JSON.
	Plan *Plan `json:"-"`
	// Commands is how the showing surface names its commands; zero names none.
	Commands Commands `json:"-"`
}

// document is one inventory entry after its fetch.
type document struct {
	path     string
	status   string
	body     string
	meta     map[string]string
	headings []mdoutline.Heading
	links    []string // document targets, mark:// ones in other stores
	dirLinks []string // internal directory targets, with trailing slash
}

type audit struct {
	opts            Options
	store           Store
	resolve         links.Resolver
	docs            map[string]*document
	order           []string
	dirs            map[string]bool
	findings        []Finding
	coverage        []string
	promoted        int    // documents the promotion check excluded as already promoted
	oldestCandidate string // earliest modified stamp of an unpromoted candidate
	fresh           Freshness
	layout          layout.Layout
	// policy is the floor merged under the store's own, for strictness and
	// allowed lists; own is the store's, which Effective exempts per path.
	// policyKnown is false when the store's could not be read.
	policy      publishpolicy.Policy
	own         publishpolicy.Policy
	policyKnown bool
	leads       leads // findings a fix may settle, for the plan
	// metaOnly keeps each document's status and metadata and drops its body.
	metaOnly bool
}

// IsSlug reports whether s can be a store path segment; the layout owns the rule.
func IsSlug(s string) bool { return layout.IsSegment(s) }

// ValidScope checks the audit root: "/" or a directory path whose every
// segment is a path-safe slug, returned with its trailing slash.
func ValidScope(scope string) (string, error) {
	if scope == "" || scope == "/" {
		return "/", nil
	}
	clean := strings.Trim(scope, "/")
	for seg := range strings.SplitSeq(clean, "/") {
		if !IsSlug(seg) {
			return "", fmt.Errorf("scope %q is not a slug path", scope)
		}
	}
	return "/" + clean + "/", nil
}

// Run performs the audit. An error means the audit cannot be trusted
// (inventory failed, store unreachable, unauthorized); no partial report is
// returned with it.
func Run(ctx context.Context, store Store, opts Options) (*Report, error) {
	a, err := newAudit(store, opts)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, a.opts.Timeout)
	defer cancel()
	if a.layout, err = layout.Read(ctx, store.Fetch); err != nil {
		return nil, err
	}
	a.readPolicy(ctx)
	if err := a.inventory(ctx); err != nil {
		return nil, err
	}
	if err := a.fetchAll(ctx); err != nil {
		return nil, err
	}
	a.checkLinks(ctx)
	a.checkOrphans()
	a.checkHubs(ctx)
	a.checkTitles()
	a.checkADRSequence()
	a.checkMetadata()
	a.checkPolicy()
	a.checkDuplicates(ctx)
	a.checkShape()
	a.checkContent()
	a.checkHiddenText()
	a.checkTainted()
	a.checkClassifier()
	a.checkStyleGuide(ctx)
	a.checkReferences()
	a.checkDrift(ctx)
	if opts.Deep {
		a.checkLostMetadata(ctx)
	}
	if opts.Promotion {
		a.checkPromotion()
	}
	plan := a.plan()
	return &Report{Scope: a.opts.Scope, Documents: len(a.order), Deep: opts.Deep, Promotion: opts.Promotion, Promoted: a.promoted, OldestCandidate: a.oldestCandidate, Freshness: a.fresh, Findings: a.findings, Coverage: a.coverage, Plan: plan}, nil
}

// newAudit checks the scope and settles the timeout the caller bounds the
// run by.
func newAudit(store Store, opts Options) (*audit, error) {
	scope, err := ValidScope(opts.Scope)
	if err != nil {
		return nil, err
	}
	opts.Scope = scope
	if opts.Timeout <= 0 {
		opts.Timeout = MaxAuditDuration
	}
	return &audit{opts: opts, store: store, resolve: links.ResolverFor(store.Authority()), docs: map[string]*document{}, dirs: map[string]bool{}}, nil
}

func (a *audit) note(format string, args ...any) {
	a.coverage = append(a.coverage, fmt.Sprintf(format, args...))
}

// add files a finding and returns its index, which a lead records.
func (a *audit) add(check, docPath, detail, fix string) int {
	a.findings = append(a.findings, Finding{Check: check, Path: docPath, Detail: detail, Fix: fix})
	return len(a.findings) - 1
}

// fixBy marks finding i as settled by the surface's command of that kind.
func (a *audit) fixBy(i int, kind string) int {
	a.findings[i].FixKind = kind
	return i
}

// fetchAll reads every inventory document once, within the body budget.
func (a *audit) fetchAll(ctx context.Context) error {
	var bytes int64
	for i, p := range a.order {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fetch pass stopped after %d of %d documents: %w", i, len(a.order), err)
		}
		if bytes >= MaxBodyBytes {
			a.note("body budget of %d MB reached after %d of %d documents; the rest were not read", MaxBodyBytes>>20, i, len(a.order))
			a.order = a.order[:i]
			break
		}
		d := a.docs[p]
		resp, err := a.store.Fetch(ctx, p)
		if err != nil {
			d.status = "error"
			a.note("fetch %s failed: %v", p, err)
			continue
		}
		d.status, d.meta = resp.Status, resp.Metadata
		if resp.Status == protocol.StatusUnauthorized {
			return fmt.Errorf("fetch %s returned unauthorized", p)
		}
		if !live(resp.Status) {
			a.note("fetch %s returned %s", p, resp.Status)
			continue
		}
		bytes += int64(len(resp.Body))
		if a.metaOnly {
			continue
		}
		d.body = resp.Body
		d.headings = mdoutline.Headings(resp.Body)
		a.classifyLinks(d)
	}
	return nil
}

// classifyLinks splits a body's links into documents and directories.
func (a *audit) classifyLinks(d *document) {
	seen := map[string]bool{}
	for _, dest := range links.Extract(d.body) {
		target := a.resolve.Path(d.path, dest)
		if target == "" && a.opts.Elsewhere != nil {
			if other, err := links.ParseMark(dest); err == nil {
				target = other.NodeURL()
			}
		}
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		if dir := dirKey(target); a.dirs[dir] {
			d.dirLinks = append(d.dirLinks, dir)
		} else {
			d.links = append(d.links, target)
		}
	}
	d.links = sortedUnique(d.links)
}

// title is the metadata title, else the first H1.
func title(d *document) string {
	if t := d.meta["title"]; t != "" {
		return t
	}
	for _, h := range d.headings {
		if h.Level == 1 {
			return h.Text
		}
	}
	return ""
}

func live(status string) bool { return status == protocol.StatusOK }
