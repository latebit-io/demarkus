package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/neardup"
	"github.com/latebit-io/demarkus/protocol/neardup/neardtest"
	storagebackend "github.com/latebit-io/demarkus/server/internal/backend"
)

func TestAnalyzeDraft(t *testing.T) {
	slots := semaphore.NewWeighted(1)
	draft, err := analyzeDraft(t.Context(), slots, neardtest.LessonDoc)
	if err != nil {
		t.Fatalf("analyzeDraft: %v", err)
	}
	if want := neardup.AnalyzeWhole(neardtest.LessonDoc); draft.Sig != want.Sig || draft.Sig == 0 {
		t.Fatalf("signature = %d, want %d", draft.Sig, want.Sig)
	}
	if !slots.TryAcquire(1) {
		t.Fatal("a finished analysis kept its slot")
	}
	if _, err := analyzeDraft(t.Context(), slots, neardtest.LessonDoc); !errors.Is(err, storagebackend.ErrBodyMatchUnavailable) {
		t.Fatalf("with every slot taken = %v, want ErrBodyMatchUnavailable", err)
	}
}

func TestHandleLookupDeclinesOversizeDraft(t *testing.T) {
	h := lookupHandler(t, fileBackend(t))
	body := strings.Repeat("# a\n", maxDraftBytes/4+1)
	resp := sendLookup(t, h, lookupReq("/", "match: similar")+body)
	if resp.Status != protocol.StatusOK || resp.Metadata["match"] != protocol.MatchCatalog || resp.Metadata["matches"] != "0" {
		t.Fatalf("response = %q %v, want ok, match catalog, no matches", resp.Status, resp.Metadata)
	}
}

type viewClock struct {
	DocumentStore
	opened []time.Time
}

func (s *viewClock) OpenReadView(ctx context.Context) (storagebackend.ReadView, error) {
	s.opened = append(s.opened, time.Now())
	return s.DocumentStore.OpenReadView(ctx)
}

func TestLookupOpensNoViewBeforeItIsReady(t *testing.T) {
	store := &viewClock{DocumentStore: fileBackend(t).Store}
	h := mustNew(Config{Store: store, Logger: discardLogger})
	if resp := sendLookup(t, h, lookupReq("/", "query: a")); resp.Status != protocol.StatusBadRequest {
		t.Fatalf("short query = %q, want bad-request", resp.Status)
	}
	if n := len(store.opened); n != 0 {
		t.Fatalf("refused lookup opened %d views, want none", n)
	}

	if err := h.draftAnalyses.Acquire(t.Context(), draftSlots); err != nil {
		t.Fatalf("hold the draft slots: %v", err)
	}
	defer h.draftAnalyses.Release(draftSlots)
	start := time.Now()
	resp := sendLookup(t, h, lookupReq("/", "match: similar")+neardtest.LessonDoc)
	if resp.Metadata["match"] != protocol.MatchCatalog {
		t.Errorf("match = %q, want catalog", resp.Metadata["match"])
	}
	if len(store.opened) != 1 || store.opened[0].Sub(start) < draftWait {
		t.Errorf("views opened at %v, want one after the draft's %v wait", store.opened, draftWait)
	}
}

func TestDraftSlotsAreTheWorldsOwn(t *testing.T) {
	busy, idle := lookupHandler(t, fileBackend(t)), lookupHandler(t, fileBackend(t))
	if err := busy.draftAnalyses.Acquire(t.Context(), draftSlots); err != nil {
		t.Fatalf("hold the draft slots: %v", err)
	}
	defer busy.draftAnalyses.Release(draftSlots)
	request := lookupReq("/", "match: similar") + neardtest.LessonDoc
	if got := sendLookup(t, busy, request).Metadata["match"]; got != protocol.MatchCatalog {
		t.Errorf("busy world answered match %q, want catalog", got)
	}
	if got := sendLookup(t, idle, request).Metadata["match"]; got != protocol.MatchSimilar {
		t.Errorf("idle world answered match %q beside a busy one, want similar", got)
	}
}

func TestUnfinishedRequestsLogOnce(t *testing.T) {
	var logs bytes.Buffer
	h := mustNew(Config{Store: fileBackend(t).Store, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	send := func(body io.Reader) {
		t.Helper()
		stream := &mockStream{Reader: body}
		h.HandleStream(t.Context(), stream)
		if resp, err := protocol.ParseResponse(&stream.output); err != nil || resp.Status != protocol.StatusServerError {
			t.Fatalf("response = %q, %v; want server-error", resp.Status, err)
		}
	}
	for range 5 {
		send(iotest.ErrReader(fmt.Errorf("%w: stalled", ErrUnread)))
	}
	if got := strings.Count(logs.String(), "\n"); got != 1 {
		t.Fatalf("logged %d lines, want 1:\n%s", got, logs.String())
	}
	send(strings.NewReader("PUBLISH /a.md\n" + strings.Repeat("a", 2*int(protocol.MaxBodyLength))))
	if !strings.Contains(logs.String(), "exceeds limit") {
		t.Errorf("oversize request hidden behind unfinished ones:\n%s", logs.String())
	}
}
