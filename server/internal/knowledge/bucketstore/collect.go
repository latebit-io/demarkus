package bucketstore

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/latebit-io/demarkus/protocol/storefmt"
	"github.com/latebit-io/demarkus/server/blob"
)

// dropPlan is the checkpoints to drop, at their listed generations, the
// root and shard keys the kept ones use, and the oldest kept's sequence.
type dropPlan struct {
	dropFence
	dropped    []sequenced
	kept       map[string]bool
	oldestKept int64
}

// dropFence is when a drop started and the grace it honors.
type dropFence struct {
	started time.Time
	grace   time.Duration
}

// expired reports something written at modified as past the grace.
func (fence dropFence) expired(modified time.Time) bool {
	return fence.started.Sub(modified) >= fence.grace
}

// planDrop lists the checkpoints and reads the kept ones' roots.
func (store *Store) planDrop(ctx context.Context) (dropPlan, error) {
	plan := dropPlan{started: store.now(), grace: store.checkpointGrace, kept: make(map[string]bool)}
	var listed []sequenced
	for page, err := range sequencedPages(ctx, store.objects, checkpointPrefix, 0) {
		if err != nil {
			return dropPlan{}, err
		}
		listed = append(listed, page...)
	}
	var kept []int64
	for index := range listed {
		if index < len(listed)-checkpointsKept && plan.expired(listed[index+1].Modified) {
			plan.dropped = append(plan.dropped, listed[index])
			continue
		}
		if len(kept) == 0 {
			plan.oldestKept = listed[index].sequence
		}
		kept = append(kept, listed[index].sequence)
	}
	if len(plan.dropped) == 0 {
		return plan, nil
	}
	// Racing compactors may write sequences out of order, so every kept root
	// is read, not only those after the dropped ones.
	for _, sequence := range kept {
		root, err := store.checkpointRoot(ctx, sequence)
		if err != nil {
			return dropPlan{}, err
		}
		plan.kept[root.Key] = true
		for _, shard := range root.layout.Shards {
			plan.kept[shard.Key] = true
		}
	}
	return plan, nil
}

// checkpointRoot reads the root of the checkpoint at sequence.
func (store *Store) checkpointRoot(ctx context.Context, sequence int64) (rootRead, error) {
	checkpoint, err := readCheckpoint(ctx, store.objects, store.worldID, sequence)
	if err != nil {
		return rootRead{}, err
	}
	return loadRoot(ctx, store.objects, checkpoint)
}

// applyDrop deletes each dropped checkpoint's own shards, then its root, then
// the checkpoint, so a drop cut short is found and finished by the next.
// Segments are swept by the checkpoint that supersedes them.
func (store *Store) applyDrop(ctx context.Context, plan dropPlan) error {
	var failures []error
	for _, checkpoint := range plan.dropped {
		if err := store.drop(ctx, plan, checkpoint); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (store *Store) drop(ctx context.Context, plan dropPlan, checkpoint sequenced) error {
	root, err := store.checkpointRoot(ctx, checkpoint.sequence)
	switch {
	case err == nil:
		var shards []string
		for _, shard := range root.layout.Shards {
			if !plan.kept[shard.Key] {
				shards = append(shards, shard.Key)
			}
		}
		err = runParallel(ctx, store.shardWorkers, shards, func(ctx context.Context, key string) error {
			return store.deleteUnused(ctx, key, plan.dropFence)
		})
		if err == nil && !plan.kept[root.Key] {
			err = store.deleteUnused(ctx, root.Key, plan.dropFence)
		}
		if err != nil {
			return fmt.Errorf("drop %q: %w", checkpoint.Key, err)
		}
	case !errors.Is(err, blob.ErrNotFound):
		return fmt.Errorf("drop %q: %w", checkpoint.Key, err)
	}
	// A missing root was deleted by a drop cut short, after its shards.
	return deleteAt(ctx, store.objects, checkpoint.Attributes)
}

func (store *Store) dropSlots(ctx context.Context, plan dropPlan) error {
	retention := dropFence{started: plan.started, grace: slotRetention}
	backlog := dropFence{started: plan.started, grace: backlogMaxAge}
	beforeBacklog := store.servedSequence() - store.backlogChanges
	var previous *sequenced // a slot ends where the next one starts
	for page, err := range sequencedPages(ctx, store.objects, logPrefix, 0) {
		if err != nil {
			return err
		}
		var expired, expiredBacklog []blob.Attributes
		done := false
		for index := range page {
			slot := &page[index]
			if previous != nil {
				last := slot.sequence - 1
				inBacklog := last > beforeBacklog
				if last > plan.oldestKept || !retention.expired(previous.Modified) || inBacklog && !backlog.expired(previous.Modified) {
					done = true
					break
				}
				if inBacklog {
					expiredBacklog = append(expiredBacklog, previous.Attributes)
				} else {
					expired = append(expired, previous.Attributes)
				}
			}
			previous = slot
		}
		if err := store.deleteListed(ctx, store.shardWorkers, expired); err != nil {
			return err
		}
		if err := store.deleteListed(ctx, 1, expiredBacklog); err != nil || done {
			return err
		}
	}
	return nil
}

func (store *Store) deleteListed(ctx context.Context, workers int, listed []blob.Attributes) error {
	return runParallel(ctx, workers, listed, func(ctx context.Context, attributes blob.Attributes) error {
		return deleteAt(ctx, store.objects, attributes)
	})
}

// deleteUnused deletes a shard or root no kept checkpoint uses, unless it was
// written or reused within the grace before the drop's start.
func (store *Store) deleteUnused(ctx context.Context, key string, fence dropFence) error {
	attributes, err := store.objects.Head(ctx, key)
	if errors.Is(err, blob.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("head %q: %w", key, err)
	}
	if !fence.expired(attributes.Modified) {
		return nil
	}
	return deleteAt(ctx, store.objects, attributes)
}

// deleteAt deletes an object at the generation read; one rewritten or gone
// since is left as it is.
func deleteAt(ctx context.Context, objects blob.Store, attributes blob.Attributes) error {
	err := objects.Delete(ctx, attributes.Key, attributes.Generation)
	if err != nil && !errors.Is(err, blob.ErrNotFound) && !errors.Is(err, blob.ErrPrecondition) {
		return fmt.Errorf("delete %q: %w", attributes.Key, err)
	}
	return nil
}

// notCollected is the warning a collection failure logs.
const notCollected = "pruned blobs not collected; a later checkpoint retries"

// collectBlobs deletes pruned blobs no kept checkpoint names once their
// manifest is slotRetention old, past replicas probing the tip, in sequence
// order up to the first not yet due. Failures log; a later step retries.
func (store *Store) collectBlobs(ctx context.Context, plan dropPlan) {
	fence := dropFence{started: plan.started, grace: slotRetention}
	limit, handled := store.compaction.collectLimit(), 0
	for page, err := range attributePages(ctx, store.objects, prunedPrefix, "") {
		if err != nil {
			store.logger.Warn(notCollected, "world", store.worldID, "error", err)
			return
		}
		for _, listed := range page {
			sequence, hash, ok := prunedOfKey(listed.Key)
			switch {
			case !ok:
				store.logger.Warn("not a prune manifest name; left as it is", "world", store.worldID, "key", listed.Key)
				continue
			case sequence > plan.oldestKept || handled >= limit || !fence.expired(listed.Modified):
				return
			}
			read, err := store.collectManifest(ctx, listed, sequence, hash)
			handled += read
			if err != nil {
				store.logger.Warn(notCollected, "world", store.worldID, "manifest", listed.Key, "error", err)
			}
		}
	}
}

// collectManifest collects one manifest part's blobs, then deletes the part at
// its listed generation; it reports the blob reads it made, found or not.
func (store *Store) collectManifest(ctx context.Context, listed blob.Attributes, sequence int64, hash string) (int, error) {
	manifest, err := getImmutable(ctx, store.objects, keyedRef{objectRef{Key: listed.Key, Hash: hash}, listed.Key}, func(manifest *prunedObject) error {
		return validatePruned(manifest, store.worldID, sequence)
	})
	if errors.Is(err, blob.ErrNotFound) {
		return 0, nil // a racing collector finished it
	}
	if err != nil {
		return 0, err
	}
	var read atomic.Int64
	err = runParallel(ctx, store.shardWorkers, manifest.Entries, func(ctx context.Context, entry prunedEntry) error {
		read.Add(1)
		return store.collectBlob(ctx, entry)
	})
	if err == nil {
		err = deleteAt(ctx, store.objects, listed)
	}
	return int(read.Load()), err
}

// collectBlob deletes a pruned version's blob at the generation read when its
// stored header names that path and version. A legacy blob names no path and
// may serve another document, so it stays, as does one naming another version.
func (store *Store) collectBlob(ctx context.Context, entry prunedEntry) error {
	object, err := getVerified(ctx, store.objects, keyedRef{entry.Blob, blobKey(entry.Blob.Hash)})
	var header storefmt.StoredVersionHeader
	if err == nil {
		if header, err = storefmt.InspectStoredVersion(object.Data); err != nil {
			err = fmt.Errorf("%w: %v", blob.ErrIntegrity, err)
		}
	}
	switch {
	case errors.Is(err, blob.ErrNotFound):
		return nil
	case errors.Is(err, blob.ErrIntegrity):
		store.logger.Warn("pruned blob does not verify; left as it is", "world", store.worldID, "key", entry.Blob.Key, "error", err)
		return nil
	case err != nil:
		return err
	case header.Path == "":
		return nil
	}
	if err := header.CheckNames(entry.Path, entry.Version); err != nil {
		store.logger.Warn("pruned blob names another version; left as it is", "world", store.worldID, "key", entry.Blob.Key,
			"path", entry.Path, "version", entry.Version, "error", err)
		return nil
	}
	return deleteAt(ctx, store.objects, object.Attributes)
}
