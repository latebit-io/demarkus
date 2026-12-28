package bucketstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/server/blob"
	"github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/changefeed"
)

// slotsAt publishes to sequence 16 one slot at a time, written age ago,
// through checkpointedLog.
func slotsAt(t *testing.T, age time.Duration, kept int64) (*clockedStore, *Store) {
	t.Helper()
	objects := newClockedStore(t)
	objects.writtenAgo(age)
	writer := manualSite(objects).open(t, 64)
	checkpointedLog(t, writer, kept)
	return objects, writer
}

// checkpointedLog publishes to sequence 16, checkpointing at 10, 12, 14 and
// 16: the newest three keep 12 onwards, and the log keeps the newest kept
// changes besides.
func checkpointedLog(t *testing.T, writer *Store, kept int64) {
	t.Helper()
	writer.backlogChanges = kept
	for _, sequence := range []int64{10, 12, 14, 16} {
		publishSeq(t, writer, sequence)
		mustSucceed(t, writer.checkpoint(context.Background()))
	}
}

func TestSlotsGoAfterTheRetention(t *testing.T) {
	tests := []struct {
		name string
		age  time.Duration
		kept int64
		gone int64 // slots 2 through gone are collected
	}{
		{name: "past the retention", age: slotRetention + time.Hour, gone: 12},
		{name: "within the retention", age: slotRetention - time.Hour, gone: 1},
		{name: "a backlog past the checkpoints", age: slotRetention + time.Hour, kept: 6, gone: 10},
		{name: "a backlog longer than the log", age: slotRetention + time.Hour, kept: backlogChanges, gone: 1},
		{name: "a backlog within its age", age: backlogMaxAge - time.Hour, kept: backlogChanges, gone: 1},
		{name: "a backlog past its age", age: backlogMaxAge + time.Hour, kept: backlogChanges, gone: 12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects, _ := slotsAt(t, tt.age, tt.kept)
			for first := int64(2); first <= 16; first++ {
				if kept := exists(t, objects, slotKey(first)); kept == (first <= tt.gone) {
					t.Errorf("slot %d kept = %v, want slots through %d collected", first, kept, tt.gone)
				}
			}
		})
	}
}

func TestBacklogDropsOnlyItsAgedSlots(t *testing.T) {
	objects := newClockedStore(t)
	objects.writtenAgo(backlogMaxAge + time.Hour)
	writer := manualSite(objects).open(t, 2)
	publishSeq(t, writer, 6)
	objects.writtenAgo(slotRetention + time.Hour)
	checkpointedLog(t, writer, backlogChanges)
	for first := int64(2); first <= 16; first++ {
		if kept := exists(t, objects, slotKey(first)); kept != (first > 6) {
			t.Errorf("slot %d kept = %v, want only slots through 6 collected", first, kept)
		}
	}
	backlogReplays(t, behindCheckpoint(t, objects, 16), 6, 16)
}

type slowFailedDelete struct {
	blob.Store
	key string
}

func (s slowFailedDelete) Delete(ctx context.Context, key string, generation blob.Generation) error {
	if key == s.key {
		time.Sleep(20 * time.Millisecond)
		return blob.ErrUnavailable
	}
	return s.Store.Delete(ctx, key, generation)
}

func TestFailedBacklogDropLeavesNoGap(t *testing.T) {
	objects := newClockedStore(t)
	objects.writtenAgo(backlogMaxAge + time.Hour)
	checkpointedLog(t, manualSite(slowFailedDelete{objects, slotKey(6)}).open(t, 2), backlogChanges)
	for first := int64(2); first <= 16; first++ {
		if kept := exists(t, objects, slotKey(first)); kept != (first >= 6) {
			t.Errorf("slot %d kept = %v, want slots 2 through 5 collected", first, kept)
		}
	}
	backlogReplays(t, behindCheckpoint(t, objects, 16), 5, 16)
}

func TestFailedDropBelowTheBacklogKeepsTheBacklog(t *testing.T) {
	objects := newClockedStore(t)
	objects.writtenAgo(backlogMaxAge + time.Hour)
	checkpointedLog(t, manualSite(slowFailedDelete{objects, slotKey(6)}).open(t, 2), 16-6)
	for first := int64(6); first <= 16; first++ {
		if !exists(t, objects, slotKey(first)) {
			t.Errorf("slot %d was collected past the failed delete of slot 6", first)
		}
	}
}

func TestSlotReachingIntoTheBacklogStays(t *testing.T) {
	objects := newClockedStore(t)
	objects.writtenAgo(slotRetention + time.Hour)
	staged := &blobCreates{Store: objects, created: make(chan struct{}, 32)}
	holds := newSlotHolds(t, staged, 2)
	site := manualSite(holds)
	site.noHedge = true
	writer := site.open(t, 2)
	write := func(path string) <-chan writeOutcome {
		return publishAsync(context.Background(), writer, backend.WriteRequest{Path: path, Content: []byte("# n\n")})
	}
	outcomes := fillPipeline(t, holds, staged, write)
	for queued := 1; queued <= 4; queued++ {
		outcomes = append(outcomes, write(fmt.Sprintf("/queued-%d.md", queued)))
		waitQueued(t, writer, queued)
	}
	holds.holds[2].open()
	for _, outcome := range outcomes {
		mustSucceed(t, (<-outcome).err)
	}
	if exists(t, objects, slotKey(6)) || !exists(t, objects, slotKey(5)) {
		t.Fatal("want one slot holding changes 5 through 8")
	}
	checkpointedLog(t, writer, 16-6)
	for _, first := range []int64{2, 3, 4, 5, 9, 16} {
		if kept := exists(t, objects, slotKey(first)); kept != (first >= 5) {
			t.Errorf("slot %d kept = %v, want slots 2 through 4 collected", first, kept)
		}
	}
}

// A cursor whose next change was collected resyncs; one just after resumes
// from the slots that remain.
func TestResumePastTheRetentionResyncs(t *testing.T) {
	_, writer := slotsAt(t, slotRetention+time.Hour, 0)
	if _, err := resumeAt(t, writer, 11); !errors.Is(err, changefeed.ErrResync) {
		t.Fatalf("resume before the retained slots: %v, want ErrResync", err)
	}
	if _, err := resumeAt(t, writer, 12); err != nil {
		t.Fatalf("resume at the oldest retained slot: %v", err)
	}
}

// A replica unconfirmed for half the retention reloads from the newest
// checkpoint before trusting a missing slot as the tip, or it would commit
// into a collected slot's name; its section index resyncs across the reload.
func TestStaleReplicaReloadsBeforeTrustingAMissingSlot(t *testing.T) {
	objects := newClockedStore(t)
	objects.writtenAgo(slotRetention + time.Hour)
	stale := manualSite(objects).open(t, 0)
	assertRows(t, stale, "haystack")
	writer := manualSite(objects).open(t, 0)
	write(t, writer, "/needle.md", "# Needle\n\nhaystack\n", nil)
	checkpointedLog(t, writer, 0)
	if exists(t, objects, slotKey(2)) {
		t.Fatal("slot 2 was not collected; the test needs it gone")
	}
	unconfirmed(stale)

	if _, err := stale.Get("/log/016.md", 0); err != nil {
		t.Fatalf("read on the stale replica: %v", err)
	}
	doc, err := stale.Publish(context.Background(), backend.WriteRequest{Path: "/after.md", ExpectedVersion: -1, Content: []byte("# after\n")})
	if err != nil {
		t.Fatalf("publish on the stale replica: %v", err)
	}
	if got := stale.servedSequence(); got != 17 || doc.Version != 1 {
		t.Fatalf("stale replica committed at sequence %d, want 17 after the log", got)
	}
	assertRows(t, stale, "haystack", "/needle.md#needle")
}

// A watch open on a replica that reloads past collected slots is told to
// resync, never handed the next event as if nothing came between.
func TestStaleReloadResyncsOpenWatches(t *testing.T) {
	objects := newClockedStore(t)
	objects.writtenAgo(slotRetention + time.Hour)
	stale := manualSite(objects).open(t, changefeed.DefaultRingSize)
	sub, err := stale.Changes().Subscribe(t.Context(), "/", protocol.Cursor{})
	mustSucceed(t, err)
	checkpointedLog(t, manualSite(objects).open(t, 0), 0)
	unconfirmed(stale)

	_, err = stale.Publish(context.Background(), backend.WriteRequest{Path: "/after.md", ExpectedVersion: -1, Content: []byte("# after\n")})
	mustSucceed(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if ev, err := sub.Next(ctx); !errors.Is(err, changefeed.ErrResync) {
		t.Fatalf("open watch after the reload: %+v, %v; want ErrResync for the collected changes", ev, err)
	}
}

// unconfirmed marks store's snapshot as unconfirmed for longer than staleAfter.
func unconfirmed(store *Store) {
	current := store.served.Load()
	store.served.Store(&served{snap: current.snap, confirmed: time.Now().Add(-staleAfter - time.Minute)})
}
