// Package mcpwatch follows a WATCH subscription over the MCP binding (SPEC
// §6.8.1) on an existing mcp-go client: a subscriptions/listen stream that
// renews with fresh bearers and resumes from its cursor, read as a fetch.Watch.
package mcpwatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
)

// The binding's _meta keys and URI form are the wire contract in protocol;
// these names stay for the gateway that reads them here.
const (
	MetaSince        = protocol.WatchMetaSince
	MetaCoalesce     = protocol.WatchMetaCoalesce
	MetaBacklog      = protocol.WatchMetaBacklog
	MetaSubscription = protocol.WatchMetaSubscription
	MetaCursor       = protocol.WatchMetaCursor
	MetaPath         = protocol.WatchMetaPath
	MetaVersion      = protocol.WatchMetaVersion
	MetaOp           = protocol.WatchMetaOp
	MetaHash         = protocol.WatchMetaHash
	MetaAgent        = protocol.WatchMetaAgent
	MetaUser         = protocol.WatchMetaUser
	MetaAt           = protocol.WatchMetaAt
	MetaResync       = protocol.WatchMetaResync
	MetaStatus       = protocol.WatchMetaStatus
)

// SubscriptionURI is protocol.WatchSubscriptionURI.
func SubscriptionURI(world, path string) string { return protocol.WatchSubscriptionURI(world, path) }

const (
	handshakeTimeout = 10 * time.Second
	// renewBefore is how long before its bearer lapses a stream is replaced;
	// a shorter-lived bearer renews at half its life.
	renewBefore = time.Minute
	// endedPause and closingPause are the least to wait before reopening.
	endedPause   = 100 * time.Millisecond
	closingPause = 500 * time.Millisecond
)

// Listener routes one mcp-go client's subscription notifications to the
// streams open on it. Make one per client, once: mcp-go keeps every
// notification handler for the client's life.
type Listener struct {
	client  *mcpclient.Client
	ids     atomic.Uint64
	mu      sync.Mutex
	streams map[string]*stream // by listen request id, while open
}

// NewListener routes c's notifications. c must be started and initialized.
func NewListener(c *mcpclient.Client) *Listener {
	l := &Listener{client: c, streams: map[string]*stream{}}
	c.OnNotification(l.dispatch)
	return l
}

func (l *Listener) dispatch(n mcp.JSONRPCNotification) {
	id, _ := n.Params.Meta[mcp.MetaKeySubscriptionID].(string)
	l.mu.Lock()
	s := l.streams[id]
	l.mu.Unlock()
	if s == nil {
		return
	}
	switch n.Method {
	case mcp.MethodNotificationSubscriptionsAcknowledged:
		s.acknowledge(n)
	case string(mcp.MethodNotificationResourceUpdated):
		s.watch.receive(s, n)
	}
}

// Session is what one stream opens on: a client's listener, and when the
// bearer it sends lapses. Zero Expires renews only once the server ends it.
type Session struct {
	Listener *Listener
	Expires  time.Time
}

// Source yields the session for every open and renewal. A renewal asks again
// until a session expires later than the stream's. An open's error ends the
// watch; the caller reopens from Cursor once a session is available again.
type Source func(ctx context.Context) (Session, error)

// Request is one subscription: URI is mark://<world><path>, a trailing "/"
// watching the subtree. Since, Coalesce, Queue and Backlog are as in
// fetch.WatchRequest; a backlog also asks for the acknowledgement's cursor.
type Request struct {
	URI      string
	Since    protocol.Cursor
	Coalesce bool
	Queue    int
	Backlog  int
}

// Watch is one subscription that outlives its streams. Its queue, cursors
// and pace are fetch.Feed's, the same a QUIC watch runs on: Next, Cursor,
// Err, Close.
type Watch struct {
	*fetch.Feed
	source   Source
	uri      string
	coalesce bool
	backlog  int
}

// Open subscribes and returns once the server has acknowledged, or with its
// refusal as a *fetch.StatusError. Notices arrive through Next until ctx
// ends or the subscription ends for good.
func Open(ctx context.Context, source Source, r Request) (*Watch, error) {
	target, err := links.ParseMark(r.URI)
	if err != nil {
		return nil, fmt.Errorf("subscribe %q: %w", r.URI, err)
	}
	feed, err := fetch.NewFeed(r.Since, r.Queue)
	if err != nil {
		return nil, fmt.Errorf("subscribe %q: %w", r.URI, err)
	}
	w := &Watch{Feed: feed, source: source, uri: SubscriptionURI(target.Hostname(), target.Path), coalesce: r.Coalesce, backlog: r.Backlog}
	// Every stream, the first included, lives as long as the watch.
	runCtx, cancel := context.WithCancel(ctx)
	s, err := w.open(runCtx)
	if err != nil {
		cancel()
		return nil, err
	}
	w.Start(cancel)
	go w.run(runCtx, s)
	return w, nil
}

// Signals from a stream's notifications to the loop following it, beside
// the terminal statuses.
const (
	signalOverflow  = "overflow"
	signalMalformed = "malformed"
)

// stream is one subscriptions/listen request.
type stream struct {
	watch   *Watch
	cancel  context.CancelFunc
	acked   chan struct{}
	ackOnce sync.Once
	granted bool // set before acked closes
	ended   chan struct{}
	endErr  error // set before ended closes
	signal  chan string
	// dead stops a stream's later notices once it overflowed, ended or was
	// replaced: what it dropped must come from the next stream, in order.
	dead    atomic.Bool
	expires time.Time // the session's; set before the stream is followed
}

func (s *stream) acknowledge(n mcp.JSONRPCNotification) {
	s.ackOnce.Do(func() {
		var granted mcp.SubscriptionFilter
		if raw, err := json.Marshal(n.Params.AdditionalFields["notifications"]); err == nil && json.Unmarshal(raw, &granted) == nil {
			s.granted = slices.Contains(granted.ResourceSubscriptions, s.watch.uri)
		}
		close(s.acked)
	})
}

// raise hands the loop a signal without blocking the transport's reader;
// the first one wins.
func (s *stream) raise(signal string) {
	select {
	case s.signal <- signal:
	default:
	}
}

// stop ends the stream; its later notices are dropped.
func (s *stream) stop() {
	s.dead.Store(true)
	s.cancel()
}

// overflow stops taking from s over a full queue; the loop reopens from the
// stream cursor once there is room, so nothing is lost.
func (s *stream) overflow() {
	s.dead.Store(true)
	s.raise(signalOverflow)
}

// receive runs on the transport's reader: it offers the feed an event or a
// resync without blocking. A notice that reads as no event but names a
// cursor is passed as a resync; one that names none ends the stream.
func (w *Watch) receive(s *stream, n mcp.JSONRPCNotification) {
	meta := n.Params.Meta
	if meta[MetaSubscription] != w.uri || s.dead.Load() {
		return
	}
	cursor, err := protocol.ParseCursor(text(meta, MetaCursor))
	if err != nil {
		s.raise(signalMalformed)
		return
	}
	switch status := text(meta, MetaStatus); status {
	case "":
	case protocol.StatusOK:
		// The acknowledgement a backlog asked for: where a quiet stream resumes.
		w.Acknowledge(cursor)
		return
	default:
		s.raise(status)
		return
	}
	notice, err := noticeOf(meta, cursor)
	var taken bool
	switch {
	case err != nil:
		taken = w.Unread(cursor)
	case notice.Resync:
		taken = w.Resync(cursor)
	default:
		taken = w.Event(&notice.Event)
	}
	if !taken {
		s.overflow()
	}
}

// noticeOf decodes through the QUIC binding's event block, so both bindings
// validate an event alike.
func noticeOf(meta map[string]any, cursor protocol.Cursor) (fetch.Notice, error) {
	if resync, _ := meta[MetaResync].(bool); resync {
		return fetch.Notice{Resync: true, Event: protocol.WatchEvent{Cursor: cursor}}, nil
	}
	version, ok := meta[MetaVersion].(float64)
	if !ok || version != float64(int(version)) {
		return fetch.Notice{}, errors.New("event version is not an integer")
	}
	event, err := protocol.WatchBlock{Metadata: map[string]string{
		"cursor": cursor.String(), "path": text(meta, MetaPath), "version": strconv.Itoa(int(version)),
		"op": text(meta, MetaOp), "hash": text(meta, MetaHash), protocol.MetaAgent: text(meta, MetaAgent), protocol.MetaUser: text(meta, MetaUser),
		"at": text(meta, MetaAt),
	}}.Event()
	if err != nil {
		return fetch.Notice{}, err
	}
	return fetch.Notice{Event: event}, nil
}

func text(meta map[string]any, key string) string {
	value, _ := meta[key].(string)
	return value
}

// errUnplaced is a notification that names no cursor to continue from.
var errUnplaced = fmt.Errorf("%w: a notification names no cursor", protocol.ErrMalformedWatchBlock)

// run follows streams until the watch ends: it renews ahead of a lapsing
// bearer or at once on unauthorized, and reopens after a cut, a closing
// drain or an overflow from the stream cursor, or with a resync if none.
func (w *Watch) run(ctx context.Context, s *stream) {
	var pace fetch.Pace
	before := w.Queued()
	for {
		next, end, err := w.follow(ctx, s)
		if err != nil {
			w.Finish(err)
			return
		}
		if next != nil {
			s = next
			continue
		}
		queued := w.Queued() > before
		if end.unplaced && !queued {
			if err := pace.Unreadable(errUnplaced); err != nil {
				w.Finish(err)
				return
			}
		}
		if !sleep(ctx, pace.AfterStream(queued, end.pause)) {
			w.Finish(ctx.Err())
			return
		}
		// A reopen from no cursor starts at the head: what landed in the gap
		// is never sent, so the consumer is owed a resync.
		if w.StreamCursor().IsZero() {
			w.Owe()
		}
		before = w.Queued()
		if s, err = w.reopen(ctx, &pace); err != nil {
			w.Finish(err)
			return
		}
		// A quiet stream pays here; one that already delivered paid first.
		if !w.Pay() {
			s.overflow()
		}
	}
}

// ending is how a stream that was not renewed ended: the least pause before
// reopening, and whether it ended on a notification that named no cursor.
type ending struct {
	pause    time.Duration
	unplaced bool
}

// follow waits on s until it ends. A renewal returns the stream that replaced
// it; otherwise how it ended, or the error that ends the watch.
func (w *Watch) follow(ctx context.Context, s *stream) (next *stream, end ending, err error) {
	renew := renewal(s.expires)
	for {
		select {
		case <-ctx.Done():
			s.stop()
			return nil, ending{}, ctx.Err()
		case <-s.ended:
			s.stop()
			return nil, ending{pause: endedPause}, nil
		case signal := <-s.signal:
			s.stop()
			end, err := w.signalled(ctx, signal)
			return nil, end, err
		case <-renew:
			// Only a bearer that outlives s's: a listen on the same one would
			// be cut with it.
			session, err := w.source(ctx)
			if err == nil && session.Expires.After(s.expires) {
				var successor *stream
				if successor, err = w.listen(ctx, session); err == nil {
					s.stop()
					return successor, ending{}, nil
				}
				if !retryable(err) {
					s.stop()
					return nil, ending{}, err
				}
			}
			// No successor yet: keep s and ask again while one could open before
			// it lapses. A source still failing ends the watch at the reopen.
			renew = renewal(s.expires)
		}
	}
}

// signalled is how a stream that raised signal ended.
func (w *Watch) signalled(ctx context.Context, signal string) (ending, error) {
	switch signal {
	case protocol.StatusUnauthorized:
		return ending{}, nil // the bearer lapsed: reopen at once from a fresh session
	case protocol.StatusClosing:
		return ending{pause: closingPause}, nil
	case signalMalformed:
		return ending{pause: endedPause, unplaced: true}, nil
	case signalOverflow:
		return ending{}, w.WaitRoom(ctx)
	default:
		return ending{}, &fetch.StatusError{Status: signal}
	}
}

// reopen opens a stream, retrying retry-later refusals and transport errors.
func (w *Watch) reopen(ctx context.Context, pace *fetch.Pace) (*stream, error) {
	for {
		s, err := w.open(ctx)
		if err == nil {
			pace.Opened()
			return s, nil
		}
		// Close cancelled the open under it: a clean end, as fetch.Watch has it.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !retryable(err) {
			return nil, err
		}
		if !sleep(ctx, pace.AfterFailedOpen()) {
			return nil, ctx.Err()
		}
	}
}

// Errors that end a watch at an open, whatever the retry policy.
var (
	errSource     = errors.New("listen source")
	errNotModern  = errors.New("resource subscriptions need MCP " + mcp.ProtocolVersion20260728)
	errNotOffered = errors.New("server offers no subscription to this URI")
)

// retryable is a retry-later refusal (SPEC §7) or a transport failure.
func retryable(err error) bool {
	return fetch.RetryLater(err) && !errors.Is(err, errSource) && !errors.Is(err, errNotModern) && !errors.Is(err, errNotOffered) && !errors.Is(err, context.Canceled)
}

// open asks the source for a session and subscribes on it.
func (w *Watch) open(ctx context.Context) (*stream, error) {
	session, err := w.source(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errSource, err)
	}
	return w.listen(ctx, session)
}

// listen subscribes on session from the stream cursor, returning once the
// server acknowledged.
func (w *Watch) listen(ctx context.Context, session Session) (*stream, error) {
	l := session.Listener
	version := l.client.ProtocolVersion()
	if !mcp.IsModernProtocol(version) {
		return nil, fmt.Errorf("%w: the client negotiated %q", errNotModern, version)
	}
	s, err := l.start(ctx, w, version)
	if err != nil {
		return nil, err
	}
	timer := time.NewTimer(handshakeTimeout)
	defer timer.Stop()
	select {
	case <-s.acked:
		if !s.granted {
			s.stop()
			return nil, fmt.Errorf("subscribe %s: %w", w.uri, errNotOffered)
		}
	case <-s.ended:
		if s.endErr == nil {
			return nil, fmt.Errorf("subscribe %s: the stream ended before its acknowledgement", w.uri)
		}
		return nil, s.endErr
	case <-timer.C:
		s.stop()
		return nil, fmt.Errorf("subscribe %s: no acknowledgement within %v", w.uri, handshakeTimeout)
	case <-ctx.Done():
		s.stop()
		return nil, ctx.Err()
	}
	s.expires = session.Expires
	return s, nil
}

// renewal fires when a stream whose bearer lapses at expires is to be
// replaced, and never when renewTime names no time.
func renewal(expires time.Time) <-chan time.Time {
	at := renewTime(expires, time.Now())
	if at.IsZero() {
		return nil
	}
	return time.After(time.Until(at))
}

// renewTime is when a stream whose bearer lapses at expires is replaced: zero
// when unknown or too close.
func renewTime(expires, now time.Time) time.Time {
	if expires.IsZero() {
		return time.Time{}
	}
	life := expires.Sub(now)
	if life <= 2*time.Second {
		return time.Time{}
	}
	return expires.Add(-min(renewBefore, life/2))
}

// start sends the listen request; the stream ends when it returns.
func (l *Listener) start(ctx context.Context, w *Watch, version string) (*stream, error) {
	meta := map[string]any{
		mcp.MetaKeyProtocolVersion:    version,
		mcp.MetaKeyClientCapabilities: l.client.GetClientCapabilities(),
	}
	if since := w.StreamCursor(); !since.IsZero() {
		meta[MetaSince] = map[string]string{w.uri: since.String()}
	} else if w.backlog > 0 {
		meta[MetaBacklog] = map[string]int{w.uri: w.backlog}
	}
	if w.coalesce {
		meta[MetaCoalesce] = "path"
	}
	params := map[string]any{"_meta": meta, "notifications": map[string]any{"resourceSubscriptions": []string{w.uri}}}
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encode listen: %w", err)
	}
	header := http.Header{}
	for name, value := range mcp.StandardHeaders(version, mcp.MethodSubscriptionsListen, encoded) {
		header.Set(name, value)
	}
	id := fmt.Sprintf("mcpwatch-%d", l.ids.Add(1))
	streamCtx, cancel := context.WithCancel(ctx)
	s := &stream{watch: w, cancel: cancel, acked: make(chan struct{}), ended: make(chan struct{}), signal: make(chan string, 1)}
	l.mu.Lock()
	l.streams[id] = s
	l.mu.Unlock()
	go func() {
		defer close(s.ended)
		// A refused or failed request must not stay a child of the watch's
		// context, or every retry would grow it.
		defer cancel()
		defer func() {
			l.mu.Lock()
			delete(l.streams, id)
			l.mu.Unlock()
		}()
		resp, err := l.client.GetTransport().SendRequest(streamCtx, transport.JSONRPCRequest{
			JSONRPC: mcp.JSONRPC_VERSION, ID: mcp.NewRequestId(id), Method: string(mcp.MethodSubscriptionsListen), Params: params, Header: header,
		})
		s.endErr = endError(resp, err)
	}()
	return s, nil
}

// endError is why a listen request returned: a refusal as a StatusError, a
// transport failure as is, nil for a stream the server closed cleanly.
func endError(resp *transport.JSONRPCResponse, err error) error {
	var denied *transport.AuthorizationRequiredError
	var deniedOAuth *transport.OAuthAuthorizationRequiredError
	switch {
	case errors.As(err, &denied), errors.As(err, &deniedOAuth):
		return &fetch.StatusError{Status: protocol.StatusUnauthorized, Message: err.Error()}
	case err != nil:
		return fmt.Errorf("listen: %w", err)
	case resp != nil && resp.Error != nil:
		return refusal(resp.Error.Message, resp.Error.Data)
	}
	return nil
}

// refusal reads the §7 status of a refused listen: the error's data when the
// gateway names it there under MetaStatus, else the word it puts first in
// its message; a message without one is the server's bad request.
func refusal(message string, data any) *fetch.StatusError {
	if fields, ok := data.(map[string]any); ok {
		if status := text(fields, MetaStatus); slices.Contains(refusalStatuses, status) {
			return &fetch.StatusError{Status: status, Message: message}
		}
	}
	status, rest, ok := strings.Cut(message, ":")
	if ok && slices.Contains(refusalStatuses, status) {
		return &fetch.StatusError{Status: status, Message: strings.TrimSpace(rest)}
	}
	return &fetch.StatusError{Status: protocol.StatusBadRequest, Message: message}
}

var refusalStatuses = []string{
	protocol.StatusBadRequest, protocol.StatusNotFound, protocol.StatusUnauthorized,
	protocol.StatusNotPermitted, protocol.StatusRateLimited, protocol.StatusServerError,
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
