package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/latebit-io/demarkus/server/store"
)

func interruptedStore(t *testing.T) (root string, s *store.Store) {
	t.Helper()
	root = t.TempDir()
	s = store.New(root)
	for _, body := range []string{"# One\n", "# Two\n"} {
		if _, err := s.Write("/a.md", []byte(body), nil); err != nil {
			t.Fatal(err)
		}
	}
	pointer := filepath.Join(root, "a.md")
	if err := errors.Join(os.Remove(pointer), os.Symlink("versions/a.md/v1", pointer)); err != nil {
		t.Fatal(err)
	}
	return root, s
}

func TestPublishOverAnInterruptedPublish(t *testing.T) {
	block := func(t *testing.T, root string) {
		if err := os.MkdirAll(filepath.Join(root, ".generation", "blocked"), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	damage := func(t *testing.T, root string) {
		if err := os.Truncate(filepath.Join(root, "versions", "a.md", "v2"), 0); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name     string
		setup    func(t *testing.T, root string)
		body     string
		exit     int
		notified bool
		version  int
	}{
		{"same content", nil, "# Two\n", 0, true, 2},
		{"new content", nil, "# Three\n", 0, true, 3},
		{"server not notified", block, "# Two\n", exitNotSynced, false, 2},
		{"still being written", damage, "# Three\n", 1, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, s := interruptedStore(t)
			if tt.setup != nil {
				tt.setup(t, root)
			}
			before, err := s.Generation()
			if err != nil {
				t.Fatal(err)
			}
			if exit := publish(s, "/a.md", []byte(tt.body)); exit != tt.exit {
				t.Errorf("exit = %d, want %d", exit, tt.exit)
			}
			if after, err := s.Generation(); err != nil || after.Equal(before) == tt.notified {
				t.Errorf("marker moved %v, %v; want %v", !after.Equal(before), err, tt.notified)
			}
			if doc, err := s.ReadCurrent("/a.md"); err != nil || doc.Version != tt.version {
				t.Errorf("current = %+v, %v; want version %d", doc, err, tt.version)
			}
		})
	}
}
