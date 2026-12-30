package landing

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/client/docwrite"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/contentcheck"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/neardup"
)

var approvalKeys = []string{contentcheck.OverrideKey, neardup.OverrideKey}

// Kept describes what an update inherited.
type Kept struct {
	Version          int
	Keys             []string
	DroppedTags      []string
	DroppedApprovals []string
	StaleTitle       string
}

// Note is empty when there is nothing to say.
func (k *Kept) Note() string {
	var parts []string
	if len(k.Keys) > 0 {
		parts = append(parts, fmt.Sprintf("metadata kept from v%d: %s", k.Version, strings.Join(k.Keys, ", ")))
	}
	if len(k.DroppedTags) > 0 {
		parts = append(parts, fmt.Sprintf("tags of v%d dropped: %s", k.Version, strings.Join(k.DroppedTags, ", ")))
	}
	if len(k.DroppedApprovals) > 0 {
		parts = append(parts, "never kept: "+strings.Join(k.DroppedApprovals, ", "))
	}
	if k.StaleTitle != "" {
		parts = append(parts, fmt.Sprintf("the heading changed, the kept title is still %q", k.StaleTitle))
	}
	return strings.Join(parts, "; ")
}

// Unread is an update never sent: its base was unreadable.
type Unread struct {
	Version int
	Err     error
}

func (e *Unread) Error() string {
	return fmt.Sprintf("nothing published: metadata of v%d not read: %v", e.Version, e.Err)
}

func (e *Unread) Unwrap() error { return e.Err }

// Complete lays sent over base's metadata; empty values remove keys.
func Complete(base *docwrite.Head, body string, sent map[string]string) (map[string]string, Kept) {
	meta := docwrite.Carried(base.Metadata)
	kept := Kept{Version: base.Version}
	for _, key := range approvalKeys {
		if meta[key] != "" && sent[key] == "" {
			kept.DroppedApprovals = append(kept.DroppedApprovals, key)
		}
		delete(meta, key)
	}
	maps.Copy(meta, sent)
	maps.DeleteFunc(meta, func(_, value string) bool { return value == "" })
	for key := range meta {
		if _, given := sent[key]; !given {
			kept.Keys = append(kept.Keys, key)
		}
	}
	slices.Sort(kept.Keys)
	tags := protocol.SplitTags(meta["tags"])
	for _, tag := range protocol.SplitTags(base.Metadata["tags"]) {
		if !slices.Contains(tags, tag) {
			kept.DroppedTags = append(kept.DroppedTags, tag)
		}
	}
	if slices.Contains(kept.Keys, "title") {
		heading := links.ExtractTitle(body)
		if heading != "" && heading != meta["title"] && heading != links.ExtractTitle(base.Body) {
			kept.StaleTitle = meta["title"]
		}
	}
	return meta, kept
}

func keepMetadata(ctx context.Context, doc *docwrite.Doc, w *docwrite.Write) (Kept, error) {
	restoresOnly := w.Body == ""
	if restoresOnly {
		return Kept{}, nil
	}
	base := docwrite.Head{Version: w.ExpectedVersion}
	if w.ExpectedVersion > 0 {
		replaced, err := doc.FetchVersion(ctx, w.ExpectedVersion)
		if err != nil {
			return Kept{}, &Unread{Version: w.ExpectedVersion, Err: err}
		}
		switch replaced.Response.Status {
		case protocol.StatusOK:
			base.Body, base.Metadata = replaced.Response.Body, replaced.Response.Metadata
			w.FetchedBase = &base
		case protocol.StatusNotFound:
		case protocol.StatusUnauthorized, protocol.StatusNotPermitted:
			return Kept{}, &Unread{Version: w.ExpectedVersion, Err: errors.New("an update needs read access: " + replaced.Response.Refusal())}
		default:
			return Kept{}, &Unread{Version: w.ExpectedVersion, Err: errors.New(replaced.Response.Refusal())}
		}
	}
	meta, kept := Complete(&base, w.Body, w.Metadata)
	w.Metadata = meta
	return kept, nil
}
