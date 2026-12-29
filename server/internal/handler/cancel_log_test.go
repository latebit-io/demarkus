package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
	storagebackend "github.com/latebit-io/demarkus/server/internal/backend"
)

type failingReadStore struct {
	DocumentStore
	err error
}

func (f failingReadStore) OpenReadView(ctx context.Context) (storagebackend.ReadView, error) {
	v, err := f.DocumentStore.OpenReadView(ctx)
	if err != nil {
		return nil, err
	}
	return failingReadView{ReadView: v, err: f.err}, nil
}

type failingReadView struct {
	storagebackend.ReadView
	err error
}

func (f failingReadView) Get(context.Context, string, int) (*storefmt.Document, error) {
	return nil, f.err
}

func (f failingReadView) ListEntries(context.Context, string, storefmt.ListOptions) ([]storefmt.DirEntry, error) {
	return nil, f.err
}

func TestCanceledReadLoggedAtDebug(t *testing.T) {
	b := fileBackend(t)

	for _, tc := range []struct {
		name      string
		req       string
		err       error
		wantLevel string
		wantMsg   string
	}{
		{
			name:      "fetch canceled",
			req:       "FETCH /a.md\n",
			err:       fmt.Errorf("blob unavailable: %w", context.Canceled),
			wantLevel: "level=DEBUG",
			wantMsg:   "request canceled",
		},
		{
			name:      "fetch real error",
			req:       "FETCH /a.md\n",
			err:       errors.New("disk read failed"),
			wantLevel: "level=ERROR",
			wantMsg:   "fetch failed",
		},
		{
			name:      "list canceled",
			req:       "LIST /\n",
			err:       fmt.Errorf("blob unavailable: %w", context.Canceled),
			wantLevel: "level=DEBUG",
			wantMsg:   "request canceled",
		},
		{
			name:      "list real error",
			req:       "LIST /\n",
			err:       errors.New("disk read failed"),
			wantLevel: "level=ERROR",
			wantMsg:   "list failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			h, err := New(Config{
				Store:  failingReadStore{DocumentStore: b.Store, err: tc.err},
				Logger: logger,
			})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			stream := newMockStream(tc.req)
			h.HandleStream(context.Background(), stream)

			resp, err := protocol.ParseResponse(&stream.output)
			if err != nil {
				t.Fatalf("parse response: %v", err)
			}
			if resp.Status != protocol.StatusServerError {
				t.Fatalf("status: got %q, want %q", resp.Status, protocol.StatusServerError)
			}
			logs := buf.String()
			if !strings.Contains(logs, tc.wantLevel) || !strings.Contains(logs, tc.wantMsg) {
				t.Fatalf("logs = %q, want %q and %q", logs, tc.wantLevel, tc.wantMsg)
			}
		})
	}
}
