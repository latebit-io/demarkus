// Package filestore gives the file store (server/store) atomic handler snapshots.
package filestore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
	"github.com/latebit-io/demarkus/server/internal/backend"
	"github.com/latebit-io/demarkus/server/internal/catalog"
	"github.com/latebit-io/demarkus/server/internal/changefeed"
	protocolstore "github.com/latebit-io/demarkus/server/store"
)

// ErrClosed means a write reached the store after Close.
var ErrClosed = fmt.Errorf("filestore: %w", backend.ErrClosed)

// ErrReadOnly means the store was opened read-only and takes no write.
var ErrReadOnly = fmt.Errorf("filestore: %w", backend.ErrReadOnly)

// ErrDocumentQuota rejects a create beyond Options.MaxDocuments; existing
// documents keep taking updates, appends and archives.
var ErrDocumentQuota = fmt.Errorf("document %w", backend.ErrQuota)

// Store keeps file data, hash state, and catalog state behind one lock.
type Store struct {
	mu        ctxRWMutex
	documents *protocolstore.Store
	catalog   *catalog.Catalog
	closed    bool
	readOnly  bool
	// maxDocuments caps distinct paths; zero is unlimited. unindexed counts
	// the entries the open walk skipped, held against the cap: a document the
	// index cannot see still exists on disk.
	maxDocuments, unindexed int

	// WATCH state, fixed at Open: the hub and the journal that makes its
	// sequence durable. The hub's head is the last sequence assigned.
	changes *changefeed.Hub
	journal *journal
	// stopOutside ends the outside-write poll and waits for it; nil without WATCH.
	stopOutside func()

	// generation is the outside-writer marker the index and catalog were
	// built under; a read that finds another rebuilds both first.
	generation atomic.Pointer[protocolstore.Generation]
	logger     *slog.Logger
	now        func() time.Time // dates archive events; a test's clock
}

var _ backend.Store = (*Store)(nil)

// Options configures a file store.
type Options struct {
	// ChangeRing enables WATCH with a hub of this many events; zero leaves
	// WATCH off.
	ChangeRing int
	// ReadOnly refuses every write with backend.ErrReadOnly and opens no
	// change journal, so nothing under the root is written.
	ReadOnly bool
	// MaxDocuments caps distinct document paths; zero is unlimited.
	MaxDocuments int
	// Logger receives change journal notices; nil uses slog.Default.
	Logger *slog.Logger
	// outsidePoll overrides how often a store with waiting watchers checks
	// for an outside writer; tests shorten it.
	outsidePoll time.Duration
}

// New wraps one file store and its derived catalog, without WATCH.
func New(documents *protocolstore.Store, lookup *catalog.Catalog) *Store {
	s := &Store{mu: newCtxRWMutex(), documents: documents, catalog: lookup, logger: slog.Default(), now: time.Now}
	s.generation.Store(new(protocolstore.Generation))
	return s
}

// Open is New plus WATCH (backend.ChangeSource): the change journal beside
// the documents is restored against the document index's fingerprint, so build
// the index first or every open starts a new epoch.
func Open(documents *protocolstore.Store, lookup *catalog.Catalog, opts Options) (*Store, error) {
	s := New(documents, lookup)
	s.readOnly, s.maxDocuments = opts.ReadOnly, opts.MaxDocuments
	if opts.Logger != nil {
		s.logger = opts.Logger
	}
	if opts.ChangeRing <= 0 || opts.ReadOnly {
		return s, nil
	}
	logger := s.logger
	journal, err := openJournal(documents.Root(), documents.Fingerprint(), opts.ChangeRing, logger)
	if err != nil {
		return nil, err
	}
	hub := changefeed.New(journal.epoch, opts.ChangeRing)
	for _, ev := range journal.tail {
		hub.PublishAt(ev)
	}
	restored := len(journal.tail)
	journal.tail, journal.retained = nil, hub.Retained
	s.changes, s.journal = hub, journal
	logger.Info("change journal restored", "epoch", hub.Epoch(), "events", restored, "head", hub.Head().Seq)
	s.watchOutside(cmp.Or(opts.outsidePoll, outsidePoll))
	return s, nil
}

// Changes is the hub Open created, or nil when WATCH is off.
func (s *Store) Changes() *changefeed.Hub { return s.changes }

// Close ends every watch, releases the change journal and refuses later
// writes; the documents need no close. It waits for open views.
func (s *Store) Close() error {
	// Before the lock: the poll may be waiting on it to rebuild.
	if s.stopOutside != nil {
		s.stopOutside()
	}
	if err := s.mu.Lock(context.Background()); err != nil {
		return fmt.Errorf("filestore: close: %w", err)
	}
	defer s.mu.Unlock()
	s.closed = true
	if s.changes == nil {
		return nil
	}
	s.changes.Close()
	return s.journal.close()
}

// hint numbers and publishes one commit under the caller's write lock,
// journal first. Callers check WATCH is on before building ev, whose hash
// reads the whole content.
func (s *Store) hint(ev changefeed.Event) {
	ev.Seq = s.changes.Head().Seq + 1
	s.journal.append(ev, s.documents.Fingerprint())
	s.changes.PublishAt(ev)
}

// call runs one store operation unless ctx is already done, and reports a
// missing file as the contract's not found. Local disk reads cannot be
// interrupted, so a context only stops a call before it starts.
func call[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	value, err := fn()
	return value, backend.FromNotExist(err)
}

// writeSpec carries the request into the file store. Its precondition runs
// under the write lock, reading the same state the write commits against.
func (s *Store) writeSpec(ctx context.Context, req *backend.WriteRequest) *storefmt.WriteSpec {
	spec := &storefmt.WriteSpec{Path: req.Path, ExpectedVersion: req.ExpectedVersion, Content: req.Content, Metadata: req.Metadata}
	if req.Precondition != nil {
		spec.Check = func(write storefmt.PreparedWrite) error {
			return req.Precondition(ctx, reader{store: s}, write)
		}
	}
	return spec
}

// Publish commits document and catalog state under one lock.
func (s *Store) Publish(ctx context.Context, req backend.WriteRequest) (*storefmt.Document, error) {
	return s.commit(ctx, &req, protocol.OpPublish, s.documents.WriteChecked)
}

// Append commits document and catalog state under one lock.
func (s *Store) Append(ctx context.Context, req backend.WriteRequest) (*storefmt.Document, error) {
	return s.commit(ctx, &req, protocol.OpAppend, s.documents.AppendChecked)
}

// commit runs one write under the lock; a version that landed, durable or
// not, reaches the catalog and the watchers before its error is returned.
func (s *Store) commit(ctx context.Context, req *backend.WriteRequest, op string, write func(*storefmt.WriteSpec) (*storefmt.Document, error)) (*storefmt.Document, error) {
	return call(ctx, func() (*storefmt.Document, error) {
		if err := s.mu.Lock(ctx); err != nil {
			return nil, err
		}
		defer s.mu.Unlock()
		if err := s.writable(); err != nil {
			return nil, err
		}
		if err := s.finishInterrupted(req.Path); err != nil {
			return nil, err
		}
		// A new path past the cap is refused, whatever the expected version
		// (an absent one writes unconditionally); an indexed path always lands.
		if held := s.documents.IndexSize() + s.unindexed; s.maxDocuments > 0 && !s.documents.Indexed(req.Path) && held >= s.maxDocuments {
			return nil, fmt.Errorf("%w: store holds %d documents (limit %d)", ErrDocumentQuota, held, s.maxDocuments)
		}
		document, err := write(s.writeSpec(ctx, req))
		if storefmt.Committed(err) {
			s.landed(req.Path, document, op)
		}
		return document, err
	})
}

func (s *Store) landed(path string, document *storefmt.Document, op string) {
	s.catalog.Put(path, document.Metadata, document.Content, document.Modified)
	if s.changes != nil {
		s.hint(changefeed.DocumentEvent(path, document, op))
	}
}

func (s *Store) finishInterrupted(path string) error {
	document, err := s.documents.FinishInterrupted(path)
	switch {
	case document != nil:
		logInterrupted(s.logger, path, document.Version, err)
		if !document.Archived {
			s.landed(path, document, protocol.OpPublish)
		}
		return nil
	case errors.Is(err, protocolstore.ErrSetAside):
		s.logger.Warn("interrupted write dropped", "path", path, "error", err)
		return nil
	}
	return err
}

// writable is the check every write runs first, under the lock.
func (s *Store) writable() error {
	switch {
	case s.closed:
		return ErrClosed
	case s.readOnly:
		return ErrReadOnly
	}
	return nil
}

// SetArchived commits archive and catalog state under one lock.
func (s *Store) SetArchived(ctx context.Context, req backend.ArchiveRequest) (backend.ArchiveResult, error) {
	return call(ctx, func() (backend.ArchiveResult, error) {
		if err := s.mu.Lock(ctx); err != nil {
			return backend.ArchiveResult{}, err
		}
		defer s.mu.Unlock()
		if err := s.writable(); err != nil {
			return backend.ArchiveResult{}, err
		}
		if err := s.finishInterrupted(req.Path); err != nil {
			return backend.ArchiveResult{}, err
		}
		spec := &storefmt.ArchiveSpec{Path: req.Path, Archived: req.Archived}
		if req.Precondition != nil {
			// Under the write lock, reading the state the change commits against.
			spec.Check = func(change storefmt.ArchiveChange) error {
				return req.Precondition(ctx, reader{store: s}, change)
			}
		}
		document, changed, err := s.documents.ArchiveChecked(spec)
		switch {
		case !changed:
		case req.Archived:
			s.catalog.Remove(req.Path)
		default:
			s.catalog.Put(req.Path, document.Metadata, document.Content, document.Modified)
		}
		if changed && s.changes != nil {
			s.hint(changefeed.ArchiveEvent(req.Path, document, req.Archived, s.now()))
		}
		return backend.ArchiveResult{Document: document, Changed: changed}, err
	})
}

// ReadCurrent reads a current document without the store lock, pinned to
// the version the pointer named when read, so a concurrent commit changes
// nothing it returns; the floor policy is read this way inside a commit.
func (s *Store) ReadCurrent(ctx context.Context, path string) (*storefmt.Document, error) {
	return call(ctx, func() (*storefmt.Document, error) { return s.documents.ReadCurrent(path) })
}

// OpenReadView holds a read lock until the request closes the view. A tree
// another process wrote since the last look is indexed again first.
func (s *Store) OpenReadView(ctx context.Context) (backend.ReadView, error) {
	if err := s.reindexIfChanged(ctx); err != nil {
		return nil, err
	}
	if err := s.mu.RLock(ctx); err != nil {
		return nil, err
	}
	return &readView{reader: reader{store: s}}, nil
}

// reader reads the store under a lock its caller holds. It has no Close, so a
// precondition lent one under the write lock cannot release anything.
type reader struct{ store *Store }

func (r reader) Get(ctx context.Context, path string, version int) (*storefmt.Document, error) {
	return call(ctx, func() (*storefmt.Document, error) { return r.store.documents.Get(path, version) })
}

func (r reader) ListEntries(ctx context.Context, path string, opts storefmt.ListOptions) ([]storefmt.DirEntry, error) {
	return call(ctx, func() ([]storefmt.DirEntry, error) { return r.store.documents.ListEntries(path, opts) })
}

func (r reader) IsDir(ctx context.Context, path string) (bool, error) {
	return call(ctx, func() (bool, error) { return r.store.documents.IsDir(path) })
}

func (r reader) Versions(ctx context.Context, path string) ([]storefmt.VersionInfo, error) {
	return call(ctx, func() ([]storefmt.VersionInfo, error) { return r.store.documents.Versions(path) })
}

func (r reader) VerifyChain(ctx context.Context, path string) error {
	_, err := call(ctx, func() (struct{}, error) { return struct{}{}, r.store.documents.VerifyChain(path) })
	return err
}

func (r reader) Lookup(ctx context.Context, query string, opts catalog.Options) (catalog.Matches, error) {
	return call(ctx, func() (catalog.Matches, error) { return r.store.catalog.Lookup(query, opts) })
}

// readView owns the store's read lock until Close. gate lets Close wait for
// reads already admitted, so none runs after the lock is gone.
type readView struct {
	reader reader
	gate   sync.RWMutex
	closed bool
}

// admit runs one read while the view is open.
func admit[T any](view *readView, fn func(reader) (T, error)) (T, error) {
	view.gate.RLock()
	defer view.gate.RUnlock()
	if view.closed {
		var zero T
		return zero, backend.ErrViewClosed
	}
	return fn(view.reader)
}

func (view *readView) Get(ctx context.Context, path string, version int) (*storefmt.Document, error) {
	return admit(view, func(r reader) (*storefmt.Document, error) { return r.Get(ctx, path, version) })
}

func (view *readView) ListEntries(ctx context.Context, path string, opts storefmt.ListOptions) ([]storefmt.DirEntry, error) {
	return admit(view, func(r reader) ([]storefmt.DirEntry, error) { return r.ListEntries(ctx, path, opts) })
}

func (view *readView) IsDir(ctx context.Context, path string) (bool, error) {
	return admit(view, func(r reader) (bool, error) { return r.IsDir(ctx, path) })
}

func (view *readView) Versions(ctx context.Context, path string) ([]storefmt.VersionInfo, error) {
	return admit(view, func(r reader) ([]storefmt.VersionInfo, error) { return r.Versions(ctx, path) })
}

func (view *readView) VerifyChain(ctx context.Context, path string) error {
	_, err := admit(view, func(r reader) (struct{}, error) { return struct{}{}, r.VerifyChain(ctx, path) })
	return err
}

func (view *readView) Lookup(ctx context.Context, query string, opts catalog.Options) (catalog.Matches, error) {
	return admit(view, func(r reader) (catalog.Matches, error) { return r.Lookup(ctx, query, opts) })
}

// Close releases the read lock once, after the last admitted read returns.
func (view *readView) Close() error {
	view.gate.Lock()
	defer view.gate.Unlock()
	if !view.closed {
		view.closed = true
		view.reader.store.mu.RUnlock()
	}
	return nil
}
