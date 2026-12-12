package pending

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

func TestPushDrain(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, text := range []string{"one", "two"} {
		if err := Push("c1", host.Note{Text: text, Notice: "n-" + text}); err != nil {
			t.Fatal(err)
		}
	}
	if err := Push("c2", host.Note{Text: "other"}); err != nil {
		t.Fatal(err)
	}
	notes, err := Drain("c1")
	if err != nil || len(notes) != 2 || notes[0].Text != "one" || notes[1].Notice != "n-two" {
		t.Fatalf("Drain(c1) = %+v, %v", notes, err)
	}
	if notes, err := Drain("c1"); err != nil || len(notes) != 0 {
		t.Errorf("second Drain(c1) = %+v, %v", notes, err)
	}
	if notes, err := Drain("c2"); err != nil || len(notes) != 1 || notes[0].Text != "other" {
		t.Errorf("Drain(c2) = %+v, %v", notes, err)
	}
}

func TestBadConversation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, id := range []string{"", "../x", "a/b", "a b"} {
		if err := Push(id, host.Note{Text: "t"}); err == nil {
			t.Errorf("Push(%q) accepted", id)
		}
		if _, err := Drain(id); err == nil {
			t.Errorf("Drain(%q) accepted", id)
		}
	}
}

// Undrained notes are swept by a later push.
func TestStaleNotesEvicted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := Push("old", host.Note{Text: "stale"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".demarkus", notesDir)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	past := time.Now().Add(-2 * ttl)
	if err := os.Chtimes(filepath.Join(dir, entries[0].Name()), past, past); err != nil {
		t.Fatal(err)
	}
	if err := Push("new", host.Note{Text: "fresh"}); err != nil {
		t.Fatal(err)
	}
	if notes, err := Drain("old"); err != nil || len(notes) != 0 {
		t.Errorf("stale note survived: %+v, %v", notes, err)
	}
}

// One id never drains another id it prefixes.
func TestDrainExactConversation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := Push("a-b", host.Note{Text: "theirs"}); err != nil {
		t.Fatal(err)
	}
	if notes, err := Drain("a"); err != nil || len(notes) != 0 {
		t.Errorf("Drain(a) took a-b's notes: %+v, %v", notes, err)
	}
	if notes, err := Drain("a-b"); err != nil || len(notes) != 1 {
		t.Errorf("Drain(a-b) = %+v, %v", notes, err)
	}
	entries, err := os.ReadDir(filepath.Join(home, ".demarkus", notesDir))
	if err != nil || len(entries) != 0 {
		t.Errorf("queue not empty after drain: %v, %v", entries, err)
	}
}

// Drain discards notes older than the ttl.
func TestDrainDropsExpired(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir, err := notes("c")
	if err != nil {
		t.Fatal(err)
	}
	if err := Push("c", host.Note{Text: "stale"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("queued: %v, %v", entries, err)
	}
	past := time.Now().Add(-2 * ttl)
	if err := os.Chtimes(filepath.Join(dir, entries[0].Name()), past, past); err != nil {
		t.Fatal(err)
	}
	if notes, err := Drain("c"); err != nil || len(notes) != 0 {
		t.Errorf("expired note delivered: %+v, %v", notes, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("expired note kept: %v, %v", entries, err)
	}
}
