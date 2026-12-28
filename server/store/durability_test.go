package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol/storefmt"
)

func TestWriteSyncsFileAndDirectories(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	var files, dirs []string
	vFile := newVersionFilePath(filepath.Join(root, "notes", "versions"), "a.md", 1)
	syncFile = func(f *os.File) error {
		if _, err := os.Lstat(vFile); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("version visible before it was synced: %v", err)
		}
		files = append(files, filepath.Dir(f.Name()))
		return f.Sync()
	}
	syncDir = func(dir string) error { dirs = append(dirs, dir); return syncDirectory(dir) }
	t.Cleanup(func() { syncFile = (*os.File).Sync; syncDir = syncDirectory })

	if _, err := s.Write("/notes/a.md", []byte("# A\n"), nil); err != nil {
		t.Fatalf("write: %v", err)
	}

	if !slices.Contains(files, filepath.Dir(vFile)) {
		t.Errorf("version file not synced; synced %v", files)
	}
	// The version entry and the current pointer live in different directories.
	for _, want := range []string{filepath.Dir(vFile), filepath.Join(root, "notes")} {
		if !slices.Contains(dirs, want) {
			t.Errorf("directory %s not synced; synced %v", want, dirs)
		}
	}
}

func TestWriteFailedFileSyncLeavesNoVersion(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	syncFile = func(*os.File) error { return errors.New("disk gone") }
	t.Cleanup(func() { syncFile = (*os.File).Sync })

	if _, err := s.Write("/a.md", []byte("# A\n"), nil); err == nil {
		t.Fatal("write: want the sync error")
	}
	vFile := newVersionFilePath(filepath.Join(root, "versions"), "a.md", 1)
	if _, err := os.Lstat(vFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unsynced version file left behind: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("current pointer moved despite failed sync: %v", err)
	}
}

// A swap that never happened must not leave an orphan version: the next
// write would hit it with O_EXCL and the document would stay unwritable.
func TestWriteFailedSwapLeavesDocumentWritable(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	// The versions tree stays writable; a read-only root refuses the temp
	// link, so the swap fails after the version file exists.
	if err := os.Mkdir(filepath.Join(root, "versions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(root, 0o755); err != nil {
			t.Errorf("restore %s: %v", root, err)
		}
	})
	if _, err := s.Write("/a.md", []byte("# A\n"), nil); err == nil || !strings.Contains(err.Error(), "symlink current file") {
		t.Fatalf("write = %v, want the swap error", err)
	}
	vFile := newVersionFilePath(filepath.Join(root, "versions"), "a.md", 1)
	if _, err := os.Lstat(vFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("orphan version file left behind: %v", err)
	}

	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	doc, err := s.Write("/a.md", []byte("# A\n"), nil)
	if err != nil {
		t.Fatalf("write after the obstacle is gone: %v", err)
	}
	if doc.Version != 1 {
		t.Errorf("version = %d, want 1", doc.Version)
	}
}

// Once the pointer moved, a failed directory sync must keep the version file.
func TestWriteFailedSyncAfterSwapKeepsVersion(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	// Only the sync after the pointer moved fails; root is also synced
	// earlier, when the versions directory is created under it.
	syncDir = func(dir string) error {
		if _, err := os.Lstat(filepath.Join(root, "a.md")); dir == root && err == nil {
			return errors.New("disk gone")
		}
		return syncDirectory(dir)
	}
	t.Cleanup(func() { syncDir = syncDirectory })

	doc, err := s.Write("/a.md", []byte("# A\n"), nil)
	if !errors.Is(err, storefmt.ErrCommittedNotSynced) || doc == nil || doc.Version != 1 {
		t.Fatalf("write = %+v, %v; want the document with ErrCommittedNotSynced", doc, err)
	}
	if _, err := s.Get("/a.md", 0); err != nil {
		t.Errorf("current pointer dangles after a late sync failure: %v", err)
	}
}

// Every directory a first write creates is an entry in its parent; an
// unsynced parent can lose the version tree while the pointer survives.
func TestWriteSyncsParentsOfCreatedDirectories(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	var dirs []string
	syncDir = func(dir string) error { dirs = append(dirs, dir); return syncDirectory(dir) }
	t.Cleanup(func() { syncDir = syncDirectory })

	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, want := range []string{
		root,                                // owns notes
		filepath.Join(root, "notes"),        // owns sub
		filepath.Join(root, "notes", "sub"), // owns versions and the pointer
		filepath.Join(root, "notes", "sub", "versions"), // owns the a.md version dir
	} {
		if !slices.Contains(dirs, want) {
			t.Errorf("directory %s not synced; synced %v", want, dirs)
		}
	}

	// A later write creates nothing, so it syncs nothing above the document.
	dirs = nil
	if _, err := s.Write("/notes/sub/a.md", []byte("# A2\n"), nil); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if slices.Contains(dirs, root) || slices.Contains(dirs, filepath.Join(root, "notes")) {
		t.Errorf("steady state write synced ancestors: %v", dirs)
	}
}

// A failed parent sync must not be forgotten: the retry has to sync every
// directory the first attempt created, not find them present and skip.
func TestWriteRetryRedoesFailedDirectorySyncs(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	failing := true
	var dirs []string
	syncDir = func(dir string) error {
		if failing && dir == filepath.Join(root, "notes") {
			return errors.New("disk gone")
		}
		dirs = append(dirs, dir)
		return syncDirectory(dir)
	}
	t.Cleanup(func() { syncDir = syncDirectory })

	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err == nil {
		t.Fatal("write: want the sync error")
	}

	failing = false
	dirs = nil
	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for _, want := range []string{
		root,
		filepath.Join(root, "notes"),
		filepath.Join(root, "notes", "sub"),
		filepath.Join(root, "notes", "sub", "versions"),
	} {
		if !slices.Contains(dirs, want) {
			t.Errorf("retry did not sync %s; synced %v", want, dirs)
		}
	}
}

// When the rollback cannot remove a directory, the failed syncs stay owed:
// a retry finds the tree present and would otherwise skip them.
func TestWriteRetrySettlesSyncsOwedAfterFailedRollback(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	failing := true
	var dirs []string
	syncDir = func(dir string) error {
		if failing && dir == filepath.Join(root, "notes") {
			// A stray file keeps the rollback from removing the new tree.
			stray := filepath.Join(root, "notes", "sub", "versions", "stray")
			if err := os.WriteFile(stray, nil, 0o600); err != nil {
				t.Fatalf("plant stray file: %v", err)
			}
			return errors.New("disk gone")
		}
		dirs = append(dirs, dir)
		return syncDirectory(dir)
	}
	t.Cleanup(func() { syncDir = syncDirectory })

	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err == nil {
		t.Fatal("write: want the sync error")
	}
	if _, err := os.Stat(filepath.Join(root, "notes", "sub", "versions")); err != nil {
		t.Fatalf("test setup: the tree should have survived the rollback: %v", err)
	}

	failing = false
	dirs = nil
	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for _, want := range []string{root, filepath.Join(root, "notes"), filepath.Join(root, "notes", "sub")} {
		if !slices.Contains(dirs, want) {
			t.Errorf("retry did not settle the owed sync of %s; synced %v", want, dirs)
		}
	}
}

// A partial rollback can remove a directory whose sync is owed. The missing
// directory has nothing left to sync and must not block every later write.
func TestWriteSettlesDebtForDirectoryRemovedByRollback(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	failing := true
	syncDir = func(dir string) error {
		if failing && dir == root {
			// The stray file keeps notes; the rollback still removes sub.
			if err := os.WriteFile(filepath.Join(root, "notes", "stray"), nil, 0o600); err != nil {
				t.Fatalf("plant stray file: %v", err)
			}
			return errors.New("disk gone")
		}
		return syncDirectory(dir)
	}
	t.Cleanup(func() { syncDir = syncDirectory })

	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err == nil {
		t.Fatal("write: want the sync error")
	}
	if _, err := os.Stat(filepath.Join(root, "notes", "sub")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("test setup: sub should be gone after the partial rollback: %v", err)
	}

	failing = false
	if _, err := s.Write("/other.md", []byte("# O\n"), nil); err != nil {
		t.Fatalf("unrelated write blocked by stale debt: %v", err)
	}
	if _, err := s.Write("/notes/sub/a.md", []byte("# A\n"), nil); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

// The version's mtime is read before the pointer moves: a failure there must
// leave nothing visible, never a current document the index never saw.
func TestWriteFailedStatLeavesNothingVisible(t *testing.T) {
	root := t.TempDir()
	s := New(root)

	statFile = func(*os.File) (os.FileInfo, error) { return nil, errors.New("disk gone") }
	t.Cleanup(func() { statFile = (*os.File).Stat })

	if doc, err := s.Write("/a.md", []byte("# A\n"), nil); err == nil || storefmt.Committed(err) {
		t.Fatalf("write = %+v, %v; want an uncommitted stat error", doc, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("current pointer moved despite failed stat: %v", err)
	}
	vFile := newVersionFilePath(filepath.Join(root, "versions"), "a.md", 1)
	if _, err := os.Lstat(vFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("version file left behind by a failed stat: %v", err)
	}
	statFile = (*os.File).Stat
	if doc, err := s.Write("/a.md", []byte("# A\n"), nil); err != nil || doc.Version != 1 {
		t.Errorf("write after the stat failure = %+v, %v; want version 1", doc, err)
	}
}

func TestCreateVersionFile(t *testing.T) {
	for _, linked := range []bool{true, false} {
		if !linked {
			linkFile = func(string, string) error { return errors.ErrUnsupported }
			t.Cleanup(func() { linkFile = os.Link })
		}
		file := filepath.Join(t.TempDir(), "v1")
		if _, err := createVersionFile(file, []byte("one"), 1); err != nil {
			t.Fatalf("linked %v: %v", linked, err)
		}
		if _, err := createVersionFile(file, []byte("two"), 1); !errors.Is(err, storefmt.ErrVersionExists) {
			t.Errorf("linked %v: second create = %v, want ErrVersionExists", linked, err)
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "one" {
			t.Errorf("linked %v: version = %q, %v", linked, data, err)
		}
		if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 1 {
			t.Errorf("linked %v: left %v, %v; want only the version", linked, entries, err)
		}
	}
}

func TestCreateVersionFileWithoutLinksIsEmptyUntilWhole(t *testing.T) {
	file := filepath.Join(t.TempDir(), "v1")
	linkFile = func(string, string) error { return errors.ErrUnsupported }
	fail := errors.New("disk gone")
	renameFile = func(from, to string) error {
		if data, err := os.ReadFile(to); err != nil || len(data) != 0 {
			t.Errorf("reserved version = %q, %v; want it empty", data, err)
		}
		if fail != nil {
			return fail
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { linkFile, renameFile = os.Link, os.Rename })

	if _, err := createVersionFile(file, []byte("one"), 1); !errors.Is(err, fail) {
		t.Fatalf("create = %v, want the rename error", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 0 {
		t.Fatalf("left %v, %v; want nothing", entries, err)
	}
	fail = nil
	if _, err := createVersionFile(file, []byte("one"), 1); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "one" {
		t.Errorf("version = %q, %v", data, err)
	}
}
