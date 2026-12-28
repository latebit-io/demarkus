package filestore_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/latebit-io/demarkus/protocol/storefmt"
	"github.com/latebit-io/demarkus/server/internal/backend/backendtest"
	"github.com/latebit-io/demarkus/server/internal/catalog"
	"github.com/latebit-io/demarkus/server/internal/filestore"
	protocolstore "github.com/latebit-io/demarkus/server/store"
)

func interruptedRoot(t *testing.T, bodies ...string) string {
	t.Helper()
	root := t.TempDir()
	documents := protocolstore.New(root)
	for _, body := range bodies {
		if _, err := documents.Write("/a.md", []byte(body), nil); err != nil {
			t.Fatal(err)
		}
	}
	pointer := filepath.Join(root, "a.md")
	if err := os.Remove(pointer); err != nil {
		t.Fatal(err)
	}
	if len(bodies) > 1 {
		if err := os.Symlink("versions/a.md/v1", pointer); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestOpenDirFinishesAnInterruptedUpdate(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		root := interruptedRoot(t, "# One\n", "# Two\n")
		store := openDir(t, root, filestore.Options{ReadOnly: readOnly})
		doc, err := store.ReadCurrent(t.Context(), "/a.md")
		if err != nil {
			t.Fatal(err)
		}
		want := "# Two\n"
		if readOnly {
			want = "# One\n"
		}
		if string(doc.Content) != want {
			t.Errorf("read-only %v: current = %q, want %q", readOnly, doc.Content, want)
		}
	}
}

func TestPublishOverAnInterruptedCreate(t *testing.T) {
	store := openDir(t, interruptedRoot(t, "# Lost\n"), filestore.Options{ChangeRing: 8})
	direct := backendtest.Direct{Store: store}
	head := store.Changes().Head().Seq

	doc, err := direct.WriteVersion("/a.md", 0, []byte("# Again\n"), nil)
	if !errors.Is(err, storefmt.ErrConflict) || doc == nil || doc.Version != 1 {
		t.Fatalf("create = %+v, %v; want a conflict with version 1", doc, err)
	}
	if current, err := direct.Get("/a.md", 0); err != nil || current.Version != 1 || string(current.Content) != "# Lost\n" {
		t.Fatalf("after the conflict = %+v, %v; want the interrupted version", current, err)
	}
	if rows, err := direct.Lookup("lost", catalog.Options{}); err != nil || len(rows) != 1 {
		t.Errorf("lookup = %+v, %v; want the finished document", rows, err)
	}
	if got := store.Changes().Head().Seq; got != head+1 {
		t.Errorf("change head = %d, want %d: watchers hear of the finished write", got, head+1)
	}
	if doc, err := direct.WriteVersion("/a.md", 1, []byte("# Again\n"), nil); err != nil || doc.Version != 2 {
		t.Errorf("publish on version 1 = %+v, %v; want version 2", doc, err)
	}
}

func TestArchiveOverAnInterruptedCreate(t *testing.T) {
	store := openDir(t, interruptedRoot(t, "# Lost\n"), filestore.Options{})
	for _, archived := range []bool{true, false} {
		result, err := backendtest.Direct{Store: store}.Archive("/a.md", archived)
		if err != nil || !result.Changed {
			t.Fatalf("archived %v = %+v, %v; want a change", archived, result, err)
		}
	}
	if doc, err := store.ReadCurrent(t.Context(), "/a.md"); err != nil || string(doc.Content) != "# Lost\n" {
		t.Errorf("restored = %+v, %v; want the finished document", doc, err)
	}
}
