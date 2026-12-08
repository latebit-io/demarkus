package writepolicy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/contentcheck"
	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/neardup"
	"github.com/latebit-io/demarkus/protocol/storefmt"
	"github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/catalog"
)

// ErrNearDuplicate reports a write refused because the world already holds
// its body in other words.
var ErrNearDuplicate = errors.New("near-duplicate check refused mutation")

// NearDuplicateError carries the hits so the handler can name them.
type NearDuplicateError struct {
	Hits []neardup.Hit
}

func (err *NearDuplicateError) Error() string {
	return fmt.Sprintf("near-duplicate check: %d document(s) already hold this", len(err.Hits))
}

func (err *NearDuplicateError) Unwrap() []error {
	return []error{ErrNearDuplicate, backend.ErrRejected}
}

// RejectionMessage names the documents and the way out: update or append to
// one of them, or republish with the override reason to keep both.
func (err *NearDuplicateError) RejectionMessage() string {
	parts := make([]string, len(err.Hits))
	for i, h := range err.Hits {
		parts[i] = h.String()
	}
	return "near-duplicate check refused this write: " + strings.Join(parts, ", ") + "\nFix: update or append to that document instead; to keep both, republish with metadata " + neardup.OverrideKey + " set to the reason.\n"
}

// nearVerdict is one judgment of a body against the world: the hits, the
// notes for the writer, and whether the index answered at all.
type nearVerdict struct {
	hits    []neardup.Hit
	notes   []string
	checked bool
}

// nearCatalog is the state a judgment reads: the section index and the
// world's template. A view and a commit's state are both one.
type nearCatalog interface {
	backend.CatalogReader
	documentGetter
}

// nearSubject is what a judgment reads of the write: the request's path,
// body and metadata, never the prepared merge of an append.
type nearSubject struct {
	path string
	body []byte
	meta map[string]string
}

func subjectOf(req backend.WriteRequest) nearSubject {
	return nearSubject{path: req.Path, body: req.Content, meta: req.Metadata}
}

// judgeNearDuplicate asks the index what the body repeats. An override
// lands with its reason noted; a cold index (ErrBodyMatchUnavailable) is a
// note and checked false; any other failure is the caller's to decide on.
func (e *Enforcer) judgeNearDuplicate(ctx context.Context, state nearCatalog, subject nearSubject) (nearVerdict, error) {
	own := storefmt.CanonicalPath(subject.path)
	// Generated graph data is not knowledge a document could already hold.
	if protocol.IsGeneratedGraphPath(own) {
		return nearVerdict{checked: true}, nil
	}
	if reason := strings.TrimSpace(subject.meta[neardup.OverrideKey]); reason != "" {
		return nearVerdict{notes: []string{"near-duplicate check overridden (" + reason + ")"}, checked: true}, nil
	}
	draft := neardup.AnalyzeWhole(string(subject.body))
	if draft.Sig == 0 {
		return nearVerdict{checked: true}, nil
	}
	// A refusal reads the index covering its snapshot, waited for within
	// the freshness bound; a warning may trail a commit and reads the newest.
	parent, err := splitSource(ctx, state, own, subject.meta)
	if err != nil {
		return nearVerdict{}, fmt.Errorf("near-duplicate check: %w", err)
	}
	stale := e.options.Content.NearDuplicate == contentcheck.Warn
	// The source is skipped, not judged and excused, so it never takes a
	// candidate slot from the documents that are judged.
	matches, err := state.Lookup(ctx, "", catalog.Options{Match: catalog.MatchSimilar, Draft: &draft, Stale: stale, Skip: func(p string) bool { return p == own || p == parent }})
	switch {
	case errors.Is(err, backend.ErrBodyMatchUnavailable):
		return nearVerdict{notes: []string{"near-duplicate check skipped: no section index covers this write yet"}}, nil
	case err != nil:
		return nearVerdict{}, fmt.Errorf("near-duplicate check: %w", err)
	}
	verdict := nearVerdict{checked: true}
	if parent != "" {
		verdict.notes = append(verdict.notes, "near-duplicate check: not judged against "+parent+", the document it was split from")
	}
	if len(matches.Rows) == 0 {
		return verdict, nil
	}
	// The template is read only with hits in hand: what repeats by design
	// is neither judged nor named.
	lay, err := currentLayout(ctx, state)
	if err != nil {
		return nearVerdict{}, fmt.Errorf("near-duplicate check: %w", err)
	}
	if lay.RepeatsByDesign(own) {
		return verdict, nil
	}
	for i := range matches.Rows {
		if !lay.RepeatsByDesign(matches.Rows[i].Path) {
			verdict.hits = append(verdict.hits, matches.Rows[i].Hit)
		}
	}
	return verdict, nil
}

// splitSource is the document a write's curated-from names, "" when there is
// none or the write may not claim one: only a new document, or one whose
// stored version names the same source, so no existing document acquires it.
func splitSource(ctx context.Context, reader documentGetter, own string, meta map[string]string) (string, error) {
	from := strings.TrimSpace(meta[neardup.CuratedFromKey])
	if from == "" {
		return "", nil
	}
	from = storefmt.CanonicalPath(from)
	stored, found, err := currentDocument(ctx, reader, own)
	if err != nil || (found && !stored.Archived && storefmt.CanonicalPath(stored.Metadata[neardup.CuratedFromKey]) != from) {
		return "", err
	}
	return from, nil
}

// beforeCommit reads one view before the commit, since the commit's state
// may lend no catalog and a view opened inside it is the deadlock Read warns
// about: the near-duplicate judgment when the check is on, then dependents.
func (e *Enforcer) beforeCommit(ctx context.Context, req backend.WriteRequest, sender backend.Sender) (verdict nearVerdict, notes []string, err error) {
	near := e.options.Content.NearDuplicate != contentcheck.Off
	view, err := e.OpenReadView(ctx)
	if err != nil {
		notes = []string{"dependents not checked: open view: " + err.Error()}
		if !near {
			return nearVerdict{}, notes, nil
		}
		verdict, err = e.tolerate(nearVerdict{}, fmt.Errorf("near-duplicate check: open view: %w", err))
		return verdict, notes, err
	}
	defer func() {
		if closeErr := view.Close(); closeErr != nil {
			notes = append(notes, "pre-commit read: close view: "+closeErr.Error())
		}
	}()
	if near {
		if verdict, err = e.tolerate(e.judgeNearDuplicate(ctx, view, subjectOf(req))); err != nil {
			return verdict, nil, err
		}
	}
	return verdict, dependents(ctx, view, req.Path, sender.Readable), nil
}

// settleNearDuplicate turns a judgment into the write's fate under the mode:
// refused on hits in block mode, noted in warn mode.
func (e *Enforcer) settleNearDuplicate(verdict nearVerdict) ([]string, error) {
	if len(verdict.hits) == 0 {
		return verdict.notes, nil
	}
	if e.options.Content.NearDuplicate == contentcheck.Warn {
		return append(verdict.notes, neardup.Note(verdict.hits)), nil
	}
	return nil, &NearDuplicateError{Hits: verdict.hits}
}

// currentLayout is the world's template through reader, the default when
// there is none or it is archived; a stored one parses, the gate refused the others.
func currentLayout(ctx context.Context, reader documentGetter) (layout.Layout, error) {
	document, found, err := currentDocument(ctx, reader, layout.DocumentPath)
	if err != nil || !found || document.Archived {
		return layout.Default(), err
	}
	return layout.Parse(string(document.Content))
}
