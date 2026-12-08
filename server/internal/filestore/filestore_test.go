package filestore

import (
	"bytes"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/catalog"
	protocolstore "github.com/latebit-io/demarkus/server/store"
)

func TestReadViewPinsFileAndCatalogState(t *testing.T) {
	ctx := t.Context()
	raw := protocolstore.New(t.TempDir())
	store := New(raw, catalog.New())
	firstBody := []byte("# First\n")
	secondBody := []byte("# Second\n")
	if _, err := store.Publish(ctx, backend.WriteRequest{Path: "/docs/doc.md", Content: firstBody, Metadata: map[string]string{"tags": "first"}}); err != nil {
		t.Fatalf("write v1: %v", err)
	}

	view, err := store.OpenReadView(ctx)
	if err != nil {
		t.Fatalf("open view: %v", err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := store.Publish(ctx, backend.WriteRequest{Path: "/docs/doc.md", ExpectedVersion: 1, Content: secondBody, Metadata: map[string]string{"tags": "second"}})
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("write completed while view was open: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	assertFileView(t, view, firstBody, "first")
	if err := view.Close(); err != nil {
		t.Fatalf("close view: %v", err)
	}
	if err := view.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("write v2: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("write remained blocked after view close")
	}

	fresh, err := store.OpenReadView(ctx)
	if err != nil {
		t.Fatalf("open fresh view: %v", err)
	}
	t.Cleanup(func() {
		if err := fresh.Close(); err != nil {
			t.Errorf("close fresh view: %v", err)
		}
	})
	assertFileView(t, fresh, secondBody, "second")
}

func assertFileView(t *testing.T, view backend.ReadView, body []byte, tag string) {
	t.Helper()
	ctx := t.Context()
	document, err := view.Get(ctx, "/docs/doc.md", 0)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !bytes.Equal(document.Content, body) {
		t.Errorf("body = %q, want %q", document.Content, body)
	}
	matches, err := view.Lookup(ctx, tag, catalog.Options{})
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if results := matches.Rows; len(results) != 1 || results[0].Path != "/docs/doc.md" {
		t.Errorf("lookup results = %+v", results)
	}
}
