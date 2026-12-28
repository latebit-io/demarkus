package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol/storefmt"
)

func TestLockedStoreRefusesOutsideWriters(t *testing.T) {
	lockWait = 20 * time.Millisecond
	t.Cleanup(func() { lockWait = 5 * time.Second })
	root := t.TempDir()
	holder, other := New(root), New(root)
	writeDoc(t, holder, "/a.md", "# One\n", "# Two\n")
	pointAt(t, holder, "/a.md", 1)

	release, err := holder.lock()
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func() (*storefmt.Document, error){
		"write":   func() (*storefmt.Document, error) { return other.Write("/a.md", []byte("# Three\n"), nil) },
		"publish": func() (*storefmt.Document, error) { return other.WriteVersion("/a.md", 2, []byte("# Three\n"), nil) },
		"finish":  func() (*storefmt.Document, error) { return other.FinishInterrupted("/a.md") },
	} {
		if doc, err := change(); doc != nil || !errors.Is(err, ErrLocked) {
			t.Errorf("%s = %+v, %v; want ErrLocked", name, doc, err)
		}
	}
	release()
	if doc, err := other.FinishInterrupted("/a.md"); err != nil || doc == nil || doc.Version != 2 {
		t.Errorf("after release = %+v, %v; want version 2", doc, err)
	}
}

func TestFirstWriteLocksAMissingRoot(t *testing.T) {
	lockWait = 20 * time.Millisecond
	t.Cleanup(func() { lockWait = 5 * time.Second })
	root := filepath.Join(t.TempDir(), "new")
	release, err := New(root).lock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if doc, err := New(root).Write("/a.md", []byte("# One\n"), nil); doc != nil || !errors.Is(err, ErrLocked) {
		t.Errorf("second writer = %+v, %v; want ErrLocked", doc, err)
	}
}

func TestWritersRefuseAStoreTheyCannotLock(t *testing.T) {
	s := New(t.TempDir())
	writeDoc(t, s, "/a.md", "# One\n", "# Two\n")
	pointAt(t, s, "/a.md", 1)
	t.Cleanup(func() { tryLock = syscall.Flock })
	for _, code := range []syscall.Errno{syscall.ENOTSUP, syscall.ENOSYS, syscall.ENOLCK, syscall.EBADF} {
		tryLock = func(int, int) error { return code }
		if doc, err := s.Write("/a.md", []byte("# Three\n"), nil); doc != nil || !errors.Is(err, code) {
			t.Errorf("write = %+v, %v; want %v", doc, err, code)
		}
		if doc, err := s.FinishInterrupted("/a.md"); doc != nil || !errors.Is(err, code) {
			t.Errorf("finish = %+v, %v; want %v", doc, err, code)
		}
	}
	if doc, err := s.ReadCurrent("/a.md"); err != nil || doc.Version != 1 {
		t.Errorf("current = %+v, %v; want version 1 untouched", doc, err)
	}
}

func TestOutsideWritersLeaveTheNewestVersionCurrent(t *testing.T) {
	const writers, rounds = 4, 15
	root := t.TempDir()
	writeDoc(t, New(root), "/a.md", "# Start\n")
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			s := New(root)
			for r := range rounds {
				if _, err := s.FinishInterrupted("/a.md"); err != nil {
					t.Errorf("finish: %v", err)
				}
				if _, err := s.Write("/a.md", fmt.Appendf(nil, "# %d %d\n", w, r), nil); err != nil {
					t.Errorf("write: %v", err)
				}
			}
		})
	}
	wg.Wait()
	target, err := os.Readlink(filepath.Join(root, "a.md"))
	if want := fmt.Sprintf("v%d", writers*rounds+1); err != nil || filepath.Base(target) != want {
		t.Errorf("current = %s, %v; want %s", target, err, want)
	}
	if err := New(root).VerifyChain("/a.md"); err != nil {
		t.Errorf("chain: %v", err)
	}
}
