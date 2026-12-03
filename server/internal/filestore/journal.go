package filestore

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/server/internal/changefeed"
	protocolstore "github.com/latebit-io/demarkus/server/store"
)

// journalName is the change journal beside the documents: a dotfile, so
// listings hide it and no document can take its name (documents end in .md).
const journalName = ".changes"

// treeKey carries the store fingerprint on the header and on every appended
// block, so a reopen can tell whether the tree changed behind the journal.
const treeKey = "tree"

// retryAfter spaces rewrite attempts while the file is lost, so a failing
// disk does not add a rewrite to every commit.
const retryAfter = time.Second

// journal is a file store's change sequence in the WATCH block codec: an
// epoch header, then one event block per commit, rewritten from the hub's
// ring (the only copy in memory) when torn and every ring of appends.
type journal struct {
	path   string
	epoch  string
	ring   int
	logger *slog.Logger

	// file is nil while the journal is lost (a torn append) until a rewrite
	// brings it back, and after close.
	file     *os.File
	retryAt  time.Time
	appended int
	// tail is what open read, until the hub takes it over; retained is the
	// hub's ring from then on.
	tail     []changefeed.Event
	retained func() []changefeed.Event
}

// openJournal restores the journal at dir. Missing, unreadable, recorded
// against another fingerprint than the tree's, or with no fingerprint to
// check, it starts a new epoch: a resumed watcher then resyncs.
func openJournal(dir, fingerprint string, ring int, logger *slog.Logger) (*journal, error) {
	j := &journal{path: filepath.Join(dir, journalName), ring: ring, logger: logger}
	var reason string
	clean := false
	if fingerprint == "" {
		reason = "document index not built"
	} else {
		var recorded string
		var err error
		recorded, clean, err = j.read()
		switch {
		case errors.Is(err, os.ErrNotExist):
			reason = "no change journal"
		case err != nil:
			reason = "change journal unreadable: " + err.Error()
		case recorded != fingerprint:
			reason = "content changed behind the change journal"
		}
	}
	if reason != "" {
		j.epoch, j.tail = changefeed.NewEpoch(), nil
		logger.Info("change journal starts a new epoch", "reason", reason, "epoch", j.epoch)
	}
	// A clean file past a ring keeps its extra appends and compacts on the
	// same schedule, so a restart does not rewrite it.
	if extra := len(j.tail) - ring; extra > 0 {
		j.appended = extra
		j.tail = j.tail[extra:]
	}
	var err error
	if reason != "" || !clean {
		err = j.rewrite(fingerprint, j.tail)
	} else {
		err = j.openForAppend()
	}
	if err != nil {
		return nil, err
	}
	return j, nil
}

// append records one commit and the fingerprint after it; the store never
// calls it after close. A failure is logged, never surfaced: the commit
// stands, and the next open's fingerprint check turns the gap into a resync.
func (j *journal) append(ev changefeed.Event, fingerprint string) {
	if j.file != nil {
		block := ev.Block(j.epoch)
		block.Metadata[treeKey] = fingerprint
		if _, err := block.WriteTo(j.file); err != nil {
			j.lose("change journal append failed", err)
		} else {
			j.appended++
			if j.appended <= j.ring {
				return
			}
		}
	}
	// Lost, or a ring of appends since the last rewrite: the whole ring,
	// pending event included, goes down under the current fingerprint.
	if time.Now().Before(j.retryAt) {
		return
	}
	events := append(j.retained(), ev)
	if extra := len(events) - j.ring; extra > 0 {
		events = events[extra:]
	}
	if err := j.rewrite(fingerprint, events); err != nil {
		j.lose("change journal rewrite failed", err)
	}
}

// forget makes the next open start a new epoch unless a commit follows: a
// sequence was skipped for a change no event names, and a restart that kept
// the epoch would hand that sequence to the next commit.
func (j *journal) forget() {
	if err := j.rewrite("", nil); err != nil {
		j.lose("change journal not reset after an outside write", err)
	}
}

// lose drops the file handle after a failure and logs once per outage;
// later appends retry the rewrite on a backoff.
func (j *journal) lose(what string, err error) {
	if j.file != nil {
		j.logger.Error(what+"; watchers resync at the next restart unless the journal recovers", "error", err)
		if closeErr := j.file.Close(); closeErr != nil {
			j.logger.Debug("closing lost change journal", "error", closeErr)
		}
		j.file = nil
	}
	j.retryAt = time.Now().Add(retryAfter)
}

func (j *journal) close() error {
	if j.file == nil {
		return nil
	}
	err := errors.Join(j.file.Sync(), j.file.Close())
	j.file = nil
	return err
}

// rewrite replaces the file with the header and events, then reopens it for
// appends. The old handle stays usable until the new file is in place, so a
// failed compaction costs nothing.
func (j *journal) rewrite(fingerprint string, events []changefeed.Event) error {
	if _, err := protocolstore.WriteFileAtomic(j.path, 0o600, func(w io.Writer) error {
		buffered := bufio.NewWriter(w)
		header := protocol.WatchControl(protocol.StatusOK, protocol.Cursor{Epoch: j.epoch})
		header.Metadata[treeKey] = fingerprint
		if _, err := header.WriteTo(buffered); err != nil {
			return err
		}
		for _, ev := range events {
			if _, err := ev.Block(j.epoch).WriteTo(buffered); err != nil {
				return err
			}
		}
		return buffered.Flush()
	}); err != nil {
		return fmt.Errorf("rewrite change journal: %w", err)
	}
	if j.file != nil {
		if err := j.file.Close(); err != nil {
			j.logger.Debug("closing replaced change journal", "error", err)
		}
		j.file = nil
	}
	if err := j.openForAppend(); err != nil {
		return err
	}
	j.appended = 0
	if !j.retryAt.IsZero() {
		j.retryAt = time.Time{}
		j.logger.Info("change journal recovered", "epoch", j.epoch)
	}
	return nil
}

func (j *journal) openForAppend() error {
	file, err := os.OpenFile(j.path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open change journal: %w", err)
	}
	j.file = file
	return nil
}

// read fills epoch and tail from the header and the contiguous event blocks
// after it, and returns the fingerprint last recorded. A block the codec
// refuses or a sequence out of order ends the readable prefix (clean false).
func (j *journal) read() (recorded string, clean bool, err error) {
	f, err := os.Open(j.path)
	if err != nil {
		return "", false, err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	reader := protocol.NewWatchReader(f)
	header, err := reader.Next()
	if err != nil {
		return "", false, fmt.Errorf("change journal header: %w", err)
	}
	cursor, err := header.Cursor()
	if header.Status != protocol.StatusOK || err != nil {
		return "", false, fmt.Errorf("change journal header: status %q: %w", header.Status, err)
	}
	j.epoch, recorded = cursor.Epoch, header.Metadata[treeKey]
	for {
		block, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return recorded, true, nil
		}
		if err == nil {
			err = j.add(block)
		}
		if err != nil {
			j.logger.Warn("change journal torn; keeping the readable prefix", "entries", len(j.tail), "error", err)
			return recorded, false, nil
		}
		if tree, ok := block.Metadata[treeKey]; ok {
			recorded = tree
		}
	}
}

// add appends one event block to the tail, refusing another epoch or a gap.
func (j *journal) add(block protocol.WatchBlock) error {
	wire, err := block.Event()
	if err != nil {
		return err
	}
	if wire.Cursor.Epoch != j.epoch {
		return fmt.Errorf("epoch %q in a journal of %q", wire.Cursor.Epoch, j.epoch)
	}
	if n := len(j.tail); n > 0 && wire.Cursor.Seq != j.tail[n-1].Seq+1 {
		return fmt.Errorf("sequence %d after %d", wire.Cursor.Seq, j.tail[n-1].Seq)
	}
	j.tail = append(j.tail, changefeed.EventOf(&wire))
	return nil
}
