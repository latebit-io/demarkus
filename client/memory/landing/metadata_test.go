package landing_test

import (
	"maps"
	"testing"

	"github.com/latebit-io/demarkus/client/docwrite"
	"github.com/latebit-io/demarkus/client/memory/landing"
)

func complete(base, sent map[string]string) (map[string]string, landing.Kept) {
	return landing.Complete(&docwrite.Head{Version: 7, Body: "# Doc\n", Metadata: base}, "# Doc\n", sent)
}

func TestCompleteNeverKeepsWhatBelongsToOneWrite(t *testing.T) {
	base := map[string]string{
		"version": "7", "current-version": "9", "etag": "e", "content-hash": "h", "modified": "m",
		"agent": "a", "user": "u@example.com", "classifier": "injection: x", "retention": "3",
		"content-check-override": "reviewed", "near-duplicate-override": "kept on purpose",
		"tags": "plan", "source-trust": "tainted", "source-trust-from": "curl",
	}
	meta, kept := complete(base, map[string]string{"agent": "b"})
	want := map[string]string{"agent": "b", "tags": "plan", "source-trust": "tainted", "source-trust-from": "curl"}
	if !maps.Equal(meta, want) {
		t.Errorf("meta = %v, want %v", meta, want)
	}
	if got := kept.Note(); got != "metadata kept from v7: source-trust, source-trust-from, tags; never kept: content-check-override, near-duplicate-override" {
		t.Errorf("note = %q", got)
	}
	meta, kept = complete(base, map[string]string{"source-trust": "", "source-trust-from": "", "content-check-override": "reviewed again", "near-duplicate-override": "still wanted", "retention": "2"})
	want = map[string]string{"tags": "plan", "content-check-override": "reviewed again", "near-duplicate-override": "still wanted", "retention": "2"}
	if !maps.Equal(meta, want) || kept.Note() != "metadata kept from v7: tags" {
		t.Errorf("sent over kept = %v (%s), want %v", meta, kept.Note(), want)
	}
}

func TestCompleteNeverSaysItKeptABlank(t *testing.T) {
	meta, kept := complete(map[string]string{"title": "", "importance": "", "type": "Note"}, map[string]string{"tags": "a"})
	if want := map[string]string{"tags": "a", "type": "Note"}; !maps.Equal(meta, want) || kept.Note() != "metadata kept from v7: type" {
		t.Errorf("meta = %v, note = %q, want %v", meta, kept.Note(), want)
	}
}

func TestCompleteLeavesTheCallersMaps(t *testing.T) {
	base, sent := map[string]string{"tags": "a", "title": "T"}, map[string]string{"title": ""}
	complete(base, sent)
	if len(base) != 2 || len(sent) != 1 {
		t.Errorf("base = %v, sent = %v", base, sent)
	}
}

func TestCompleteNamesATitleTheNewHeadingLeftBehind(t *testing.T) {
	for name, tt := range map[string]struct {
		was, now, title string
		sent            map[string]string
		stale           string
	}{
		"renamed":                    {"# Old\n", "# New\n", "Old", nil, "Old"},
		"renamed with its title":     {"# Old\n", "# New\n", "Old", map[string]string{"title": "New"}, ""},
		"title removed":              {"# Old\n", "# New\n", "Old", map[string]string{"title": ""}, ""},
		"title always its own":       {"# Doc\n", "# Doc\n\nMore.\n", "Short name", nil, ""},
		"heading caught up with it":  {"# Old\n", "# New\n", "New", nil, ""},
		"no heading in the new text": {"# Old\n", "text\n", "Old", nil, ""},
	} {
		_, kept := landing.Complete(&docwrite.Head{Version: 1, Body: tt.was, Metadata: map[string]string{"title": tt.title}}, tt.now, tt.sent)
		if kept.StaleTitle != tt.stale {
			t.Errorf("%s: stale title = %q, want %q", name, kept.StaleTitle, tt.stale)
		}
	}
}
