package handler

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/latebit-io/demarkus/protocol/neardup"
	storagebackend "github.com/latebit-io/demarkus/server/internal/backend"
)

const (
	maxDraftBytes = 128 << 10
	draftSlots    = 2
	draftWait     = 250 * time.Millisecond
)

var draftAnalyses = semaphore.NewWeighted(draftSlots)

func analyzeDraft(ctx context.Context, slots *semaphore.Weighted, body string) (*neardup.Text, error) {
	if len(body) > maxDraftBytes {
		return nil, fmt.Errorf("%w: draft exceeds %d bytes", storagebackend.ErrBodyMatchUnavailable, maxDraftBytes)
	}
	ctx, cancel := context.WithTimeout(ctx, draftWait)
	defer cancel()
	if err := slots.Acquire(ctx, 1); err != nil {
		return nil, fmt.Errorf("%w: draft analysis busy: %w", storagebackend.ErrBodyMatchUnavailable, err)
	}
	defer slots.Release(1)
	draft := neardup.AnalyzeWhole(body)
	return &draft, nil
}
