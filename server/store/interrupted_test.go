package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
)

func writeDoc(t *testing.T, s *Store, path string, bodies ...string) {
	t.Helper()
	for _, body := range bodies {
		if _, err := s.Write(path, []byte(body), nil); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
}

func pointAt(t *testing.T, s *Store, path string, version int) {
	t.Helper()
	loc, err := s.locate(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(loc.current); err != nil {
		t.Fatal(err)
	}
	if version == 0 {
		return
	}
	if err := os.Symlink(newVersionSymlinkTarget(loc.base, version), loc.current); err != nil {
		t.Fatal(err)
	}
}

func rewriteVersion(t *testing.T, s *Store, path string, version int, change func([]byte) []byte) {
	t.Helper()
	data := readVersionFile(t, s, path, version)
	file, err := s.VersionFilePath(path, version)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, change(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFinishInterrupted(t *testing.T) {
	const path = "/notes/a.md"
	tests := []struct {
		name     string
		setup    func(t *testing.T, s *Store)
		finished int
		damaged  bool
		current  string
	}{
		{"update", func(t *testing.T, s *Store) {
			writeDoc(t, s, path, "# One\n", "# Two\n")
			pointAt(t, s, path, 1)
		}, 2, false, "# Two\n"},
		{"create", func(t *testing.T, s *Store) {
			writeDoc(t, s, path, "# One\n")
			pointAt(t, s, path, 0)
		}, 1, false, "# One\n"},
		{"oldest version pruned", func(t *testing.T, s *Store) {
			writeDoc(t, s, path, "# One\n", "# Two\n")
			pointAt(t, s, path, 1)
			file, err := s.VersionFilePath(path, 1)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}, 2, false, "# Two\n"},
		{"nothing interrupted", func(t *testing.T, s *Store) { writeDoc(t, s, path, "# One\n", "# Two\n") }, 0, false, "# Two\n"},
		{"no document", func(*testing.T, *Store) {}, 0, false, ""},
		{"pointer moved by hand", func(t *testing.T, s *Store) {
			writeDoc(t, s, path, "# One\n", "# Two\n", "# Three\n")
			pointAt(t, s, path, 1)
		}, 0, false, "# One\n"},
		{"pointer removed by hand", func(t *testing.T, s *Store) {
			writeDoc(t, s, path, "# One\n", "# Two\n", "# Three\n")
			pointAt(t, s, path, 0)
		}, 0, false, ""},
		{"version of another history", func(t *testing.T, s *Store) {
			writeDoc(t, s, path, "# One\n", "# Two\n")
			pointAt(t, s, path, 1)
			rewriteVersion(t, s, path, 1, func(data []byte) []byte { return append(data, "changed\n"...) })
		}, 0, true, "# One\nchanged\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New(t.TempDir())
			tt.setup(t, s)
			doc, err := s.FinishInterrupted(path)
			if errors.Is(err, storefmt.ErrIntegrity) != tt.damaged || err != nil && !tt.damaged {
				t.Fatalf("FinishInterrupted error = %v, want damaged %v", err, tt.damaged)
			}
			if doc == nil != (tt.finished == 0) || doc != nil && doc.Version != tt.finished {
				t.Fatalf("finished = %+v, want version %d", doc, tt.finished)
			}
			current, err := s.ReadCurrent(path)
			if tt.current == "" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("current = %+v, %v; want none", current, err)
				}
				return
			}
			if err != nil || string(current.Content) != tt.current {
				t.Fatalf("current = %+v, %v; want %q", current, err, tt.current)
			}
			if tt.finished > 0 && !s.Indexed(path) {
				t.Error("finished document is not indexed")
			}
		})
	}
}

func TestFinishInterruptedSetsAnAbandonedDamagedVersionAside(t *testing.T) {
	damage := map[string]func(t *testing.T, s *Store, version int){
		"empty": func(t *testing.T, s *Store, version int) {
			rewriteVersion(t, s, "/a.md", version, func([]byte) []byte { return nil })
		},
		"oversized": func(t *testing.T, s *Store, version int) {
			rewriteVersion(t, s, "/a.md", version, func(data []byte) []byte {
				return append(data, make([]byte, protocol.MaxBodyLength+storefmt.MaxStoreFrontmatter)...)
			})
		},
	}
	for name, damageVersion := range damage {
		for _, versions := range [][]string{{"# One\n"}, {"# One\n", "# Two\n"}} {
			s := New(t.TempDir())
			writeDoc(t, s, "/a.md", versions...)
			damaged := len(versions)
			pointAt(t, s, "/a.md", damaged-1)
			damageVersion(t, s, damaged)
			file, err := s.VersionFilePath("/a.md", damaged)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := s.FinishInterrupted("/a.md"); !errors.Is(err, storefmt.ErrIntegrity) || errors.Is(err, ErrSetAside) {
				t.Fatalf("%s, fresh: %v, want ErrIntegrity alone", name, err)
			}
			if _, err := os.Stat(file); err != nil {
				t.Fatalf("%s: a version still being written was moved: %v", name, err)
			}

			old := time.Now().Add(-2 * abandonedAfter)
			if err := os.Chtimes(file, old, old); err != nil {
				t.Fatal(err)
			}
			if _, err := s.FinishInterrupted("/a.md"); !errors.Is(err, ErrSetAside) {
				t.Fatalf("%s, abandoned: %v, want ErrSetAside", name, err)
			}
			if kept, err := filepath.Glob(filepath.Join(filepath.Dir(file), ".damaged-v*")); err != nil || len(kept) != 1 {
				t.Errorf("%s: kept %v, %v; want the damaged file", name, kept, err)
			}
			doc, err := s.WriteVersion("/a.md", damaged-1, []byte("# Again\n"), nil)
			if err != nil || doc.Version != damaged {
				t.Fatalf("%s: write = %+v, %v; want version %d", name, doc, err, damaged)
			}
			if err := s.VerifyChain("/a.md"); err != nil {
				t.Errorf("%s: chain: %v", name, err)
			}
		}
	}
}

func TestFinishInterruptedIgnoresAnotherSpelling(t *testing.T) {
	s := New(t.TempDir())
	writeDoc(t, s, "/a.md", "# One\n")
	pointAt(t, s, "/a.md", 0)
	if doc, err := s.FinishInterrupted("/A.md"); doc != nil || err != nil {
		t.Errorf("other spelling = %+v, %v; want nothing done", doc, err)
	}
	if doc, err := s.FinishInterrupted("/a.md"); err != nil || doc == nil || doc.Version != 1 {
		t.Errorf("own spelling = %+v, %v; want version 1", doc, err)
	}
}

func TestFinishInterruptedLeavesAFlatFile(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	writeDoc(t, s, "/a.md", "# One\n")
	pointAt(t, s, "/a.md", 0)
	flat := filepath.Join(root, "a.md")
	if err := os.WriteFile(flat, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if doc, err := s.FinishInterrupted("/a.md"); doc != nil || err != nil {
		t.Fatalf("FinishInterrupted = %+v, %v; want nothing done", doc, err)
	}
	if data, err := os.ReadFile(flat); err != nil || string(data) != "mine\n" {
		t.Errorf("flat file = %q, %v", data, err)
	}
}

func TestFinishInterruptedSyncsTheVersionBeforeThePointer(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	writeDoc(t, s, "/a.md", "# One\n", "# Two\n")
	pointAt(t, s, "/a.md", 1)

	pointer := func() string {
		target, err := os.Readlink(filepath.Join(root, "a.md"))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Base(target)
	}
	var synced []string
	syncFile = func(f *os.File) error {
		synced = append(synced, filepath.Base(f.Name())+" at "+pointer())
		return f.Sync()
	}
	t.Cleanup(func() { syncFile = (*os.File).Sync })

	if _, err := s.FinishInterrupted("/a.md"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(synced, []string{"v2 at v1"}) || pointer() != "v2" {
		t.Errorf("synced %v, pointer %s; want v2 synced while v1 was current", synced, pointer())
	}
}

func TestBuildIndexFinishesInterruptedWritesOnRequest(t *testing.T) {
	for _, finish := range []bool{true, false} {
		s := New(t.TempDir())
		writeDoc(t, s, "/a.md", "# One\n", "# Two\n")
		writeDoc(t, s, "/b.md", "# Other\n")
		writeDoc(t, s, "/damaged.md", "# One\n", "# Two\n")
		pointAt(t, s, "/a.md", 1)
		pointAt(t, s, "/damaged.md", 1)
		rewriteVersion(t, s, "/damaged.md", 2, func([]byte) []byte { return nil })

		bodies, finished, damaged := map[string]string{}, map[string]int{}, map[string]error{}
		var interrupted func(string, int, error)
		if finish {
			interrupted = func(path string, version int, err error) {
				if err != nil {
					damaged[path] = err
					return
				}
				finished[path] = version
			}
		}
		observe := func(d storefmt.CurrentDoc) { bodies[d.Path] = string(d.Body) }
		if err := s.BuildIndexObserved(observe, interrupted); err != nil {
			t.Errorf("BuildIndexObserved = %v", err)
		}

		want := map[string]string{"/a.md": "# One\n", "/b.md": "# Other\n", "/damaged.md": "# One\n"}
		if finish {
			want["/a.md"] = "# Two\n"
			if len(finished) != 1 || finished["/a.md"] != 2 {
				t.Errorf("finished = %v, want /a.md at 2", finished)
			}
			if len(damaged) != 1 || !errors.Is(damaged["/damaged.md"], storefmt.ErrIntegrity) {
				t.Errorf("damaged = %v, want /damaged.md", damaged)
			}
		}
		for path, body := range want {
			if bodies[path] != body {
				t.Errorf("finish %v: indexed %s = %q, want %q", finish, path, bodies[path], body)
			}
		}
	}
}

func TestFinishInterruptedKeepsAnArchivedDocumentOutOfTheIndex(t *testing.T) {
	s := New(t.TempDir())
	writeDoc(t, s, "/a.md", "# One\n", "# Two\n")
	if _, _, err := s.ArchiveChecked(&storefmt.ArchiveSpec{Path: "/a.md", Archived: true}); err != nil {
		t.Fatal(err)
	}
	pointAt(t, s, "/a.md", 1)
	if doc, err := s.FinishInterrupted("/a.md"); err != nil || doc == nil || !doc.Archived {
		t.Fatalf("FinishInterrupted = %+v, %v; want the archived document", doc, err)
	}
	if s.Indexed("/a.md") {
		t.Error("archived document is indexed")
	}
}

func TestFailedWalkLeavesTheIndexAlone(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	writeDoc(t, s, "/a.md", "# One\n", "# Two\n")
	pointAt(t, s, "/a.md", 1)
	if err := s.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(root, "z", "versions", "old.md.v1")
	if err := errors.Join(os.MkdirAll(filepath.Dir(legacy), 0o750), os.WriteFile(legacy, []byte("# Old\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	before, finished := s.Fingerprint(), 0
	err := s.BuildIndexObserved(nil, func(string, int, error) { finished++ })
	if !errors.Is(err, ErrLegacyLayout) || finished != 1 {
		t.Fatalf("walk = %v, %d finished; want a failure after one recovery", err, finished)
	}
	if s.Fingerprint() != before {
		t.Error("a failed walk changed the live index")
	}
}
