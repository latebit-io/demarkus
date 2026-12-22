// Package fetch provides shared Mark Protocol client logic for CLI and TUI clients.
package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/quic-go/quic-go"
)

// Result holds a response and metadata about how it was served.
type Result struct {
	Response     protocol.Response
	FromCache    bool
	BinaryNotice bool
}

// Binary identifies non-UTF-8 bytes or a transport's replacement notice.
func (r Result) Binary() bool {
	return r.BinaryNotice || !utf8.ValidString(r.Response.Body)
}

// Endpoint separates a logical Mark authority from its network route.
// DialAddress opens the socket; ServerName drives TLS SNI and verification.
type Endpoint struct {
	DialAddress string
	ServerName  string
	Insecure    bool
}

// ResponseCache holds cacheable reads, keyed by host, path and verb. A miss is
// a nil entry with no error. The client caches only tokenless reads without
// options, since neither a token nor an option is part of the key.
type ResponseCache interface {
	Get(host, path, verb string) (*CachedResponse, error)
	Put(host, path, verb string, resp protocol.Response) error
}

// CachedResponse is a stored response and when it was stored.
type CachedResponse struct {
	Response protocol.Response
	CachedAt time.Time
}

// Options configures client behavior.
type Options struct {
	Cache          ResponseCache // nil disables caching
	Insecure       bool
	DialTimeout    time.Duration
	RequestTimeout time.Duration
	// Endpoints optionally overrides transport routing by normalized logical
	// authority (host:port). URLs, caches, tokens, and connection pooling remain
	// keyed by that authority.
	Endpoints map[string]Endpoint
	// KeepAlivePeriod is the QUIC PING cadence on idle pooled connections, so a
	// NAT or server idle timer never drops one between requests. Default 25s,
	// under common NAT timeouts; negative disables.
	KeepAlivePeriod time.Duration
	// IdleTimeout closes a pooled connection no request or watch has used for
	// this long, so a host reached once (a crawl follows links anywhere) does
	// not stay connected for the client's life. Default 5m; negative disables.
	IdleTimeout time.Duration
	// MaxIdleConns caps the idle connections kept; past it the one unused
	// longest is closed. Default 16; negative lifts the cap.
	MaxIdleConns int
	// Logf reports what no caller can act on: a failed close, an unreadable
	// cache entry. Nil is log.Printf.
	Logf func(format string, args ...any)
}

func (o *Options) applyDefaults() {
	if o.DialTimeout == 0 {
		o.DialTimeout = 10 * time.Second
	}
	if o.RequestTimeout == 0 {
		o.RequestTimeout = 10 * time.Second
	}
	if o.KeepAlivePeriod == 0 {
		o.KeepAlivePeriod = 25 * time.Second
	}
	if o.IdleTimeout == 0 {
		o.IdleTimeout = 5 * time.Minute
	}
	if o.MaxIdleConns == 0 {
		o.MaxIdleConns = 16
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
}

// Client manages QUIC connections and performs Mark Protocol operations.
type Client struct {
	opts     Options
	tlsConf  *tls.Config
	quicConf *quic.Config
	mu       sync.Mutex
	conns    map[string]*quic.Conn
	// inflight counts requests per connection; draining holds evicted
	// connections until their last request releases them.
	inflight map[*quic.Conn]int
	draining map[*quic.Conn]bool
	// parked holds the pooled connections nothing is using, each with the
	// timer that closes it; a connection in use is in none.
	parked map[*quic.Conn]parkedConn
}

// parkedConn is one idle pooled connection: its pool key, when it went idle
// and the timer that expires it (nil when idle close is off).
type parkedConn struct {
	host  string
	since time.Time
	timer *time.Timer
}

// NewClient creates a new client with the given options.
func NewClient(opts Options) *Client {
	opts.applyDefaults()
	opts.Endpoints = maps.Clone(opts.Endpoints)
	qc := &quic.Config{}
	// Negative KeepAlivePeriod disables; positive applies.
	if opts.KeepAlivePeriod > 0 {
		qc.KeepAlivePeriod = opts.KeepAlivePeriod
	}
	return &Client{
		opts: opts,
		tlsConf: &tls.Config{
			InsecureSkipVerify: opts.Insecure,
			NextProtos:         []string{protocol.ALPN},
		},
		quicConf: qc,
		conns:    make(map[string]*quic.Conn),
		inflight: make(map[*quic.Conn]int),
		draining: make(map[*quic.Conn]bool),
		parked:   make(map[*quic.Conn]parkedConn),
	}
}

// Close closes all pooled connections.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for conn := range c.parked {
		c.unparkLocked(conn)
	}
	for host, conn := range c.conns {
		c.closeConn(conn)
		delete(c.conns, host)
	}
	for conn := range c.draining {
		c.closeConn(conn)
		delete(c.draining, conn)
	}
}

// closeConn closes best effort: the peer may already be gone, and no caller can act on it.
func (c *Client) closeConn(conn *quic.Conn) {
	if err := conn.CloseWithError(0, ""); err != nil {
		c.opts.Logf("[WARN] close connection to %s: %v", conn.RemoteAddr(), err)
	}
}

// parkLocked records conn as idle, arms its expiry and returns the
// connections over the idle cap for the caller to close. Callers hold c.mu.
func (c *Client) parkLocked(host string, conn *quic.Conn) (over []*quic.Conn) {
	p := parkedConn{host: host, since: time.Now()}
	if c.opts.IdleTimeout > 0 {
		p.timer = time.AfterFunc(c.opts.IdleTimeout, func() { c.expire(conn) })
	}
	c.parked[conn] = p
	for c.opts.MaxIdleConns > 0 && len(c.parked) > c.opts.MaxIdleConns {
		var oldest *quic.Conn
		for candidate, at := range c.parked {
			if oldest == nil || at.since.Before(c.parked[oldest].since) {
				oldest = candidate
			}
		}
		c.dropParkedLocked(oldest)
		over = append(over, oldest)
	}
	return over
}

// unparkLocked takes conn out of the idle set, for a user or for good.
func (c *Client) unparkLocked(conn *quic.Conn) {
	if p, ok := c.parked[conn]; ok {
		if p.timer != nil {
			p.timer.Stop()
		}
		delete(c.parked, conn)
	}
}

// dropParkedLocked removes an idle conn from the pool; the caller closes it.
func (c *Client) dropParkedLocked(conn *quic.Conn) {
	host := c.parked[conn].host
	c.unparkLocked(conn)
	if c.conns[host] == conn {
		delete(c.conns, host)
	}
}

// expire closes conn if it is still idle: a user that took it meanwhile
// unparked it first, and the timer then finds nothing.
func (c *Client) expire(conn *quic.Conn) {
	c.mu.Lock()
	_, idle := c.parked[conn]
	if idle {
		c.dropParkedLocked(conn)
	}
	c.mu.Unlock()
	if idle {
		c.closeConn(conn)
	}
}

// ErrListCompletenessUnknown means a LIST response predates machine-readable
// pagination metadata. Callers cannot infer completeness from its body.
var ErrListCompletenessUnknown = errors.New("LIST response completeness is unknown")

// ListPageMetadata is the machine-readable state of one successful LIST page.
type ListPageMetadata struct {
	Entries    int
	Complete   bool
	NextCursor string
}

// ParseListPageMetadata validates a successful LIST response's pagination state.
func ParseListPageMetadata(resp protocol.Response) (ListPageMetadata, error) {
	if resp.Status != protocol.StatusOK {
		return ListPageMetadata{}, fmt.Errorf("LIST returned status %q", resp.Status)
	}
	entries, err := strconv.Atoi(resp.Metadata["entries"])
	if err != nil || entries < 0 || entries > protocol.MaxListPageSize {
		return ListPageMetadata{}, errors.New("LIST response has invalid entries metadata")
	}
	if len(resp.Body) > protocol.MaxBodyLength {
		return ListPageMetadata{}, errors.New("LIST response body exceeds limit")
	}
	rawComplete, ok := resp.Metadata["complete"]
	if !ok {
		return ListPageMetadata{}, ErrListCompletenessUnknown
	}
	complete, err := strconv.ParseBool(rawComplete)
	if err != nil || (rawComplete != "true" && rawComplete != "false") {
		return ListPageMetadata{}, errors.New("LIST response has invalid complete metadata")
	}
	next := resp.Metadata["next-cursor"]
	if complete && next != "" {
		return ListPageMetadata{}, errors.New("complete LIST response contains next-cursor")
	}
	if !complete && next == "" {
		return ListPageMetadata{}, errors.New("incomplete LIST response is missing next-cursor")
	}
	if !complete && entries == 0 {
		return ListPageMetadata{}, errors.New("incomplete LIST response made no progress")
	}
	return ListPageMetadata{Entries: entries, Complete: complete, NextCursor: next}, nil
}

// LOOKUP match modes. A server without body match answers from the
// catalog; AnsweredFromCatalog detects that.
const (
	MatchCatalog = protocol.MatchCatalog
	MatchBody    = protocol.MatchBody
	MatchSimilar = protocol.MatchSimilar
)

// cachedRead serves a read through the response cache when it may: only a
// request without metadata, since a token would persist private content
// to disk and an option is not part of the cache key.
func (c *Client) cachedRead(ctx context.Context, host string, encoded protocol.Request) (Result, error) {
	path, verb := encoded.Path, encoded.Verb
	useCache := c.opts.Cache != nil && len(encoded.Metadata) == 0
	return c.doWithRetryContext(ctx, host, func(conn *quic.Conn) (Result, error) {
		req := encoded

		var cached *CachedResponse
		if useCache {
			// An unreadable cache entry is a miss: the request goes out unconditional.
			var cacheErr error
			if cached, cacheErr = c.opts.Cache.Get(host, path, verb); cacheErr != nil {
				c.opts.Logf("[WARN] cache read %s %s%s: %v", verb, host, path, cacheErr)
			}
			if cached != nil {
				// Each attempt adds its validators to its own copy.
				req.Metadata = maps.Clone(encoded.Metadata)
				if etag := cached.Response.Metadata["etag"]; etag != "" {
					req.Metadata["if-none-match"] = etag
				} else if mod := cached.Response.Metadata["modified"]; mod != "" {
					req.Metadata["if-modified-since"] = mod
				}
			}
		}

		result, err := c.requestOnConnContext(ctx, conn, req)
		if err != nil {
			return Result{}, err
		}

		if result.Response.Status == protocol.StatusNotModified && cached != nil && cached.Response.Status == protocol.StatusOK {
			return Result{Response: cached.Response, FromCache: true}, nil
		}

		if useCache && result.Response.Status == protocol.StatusOK {
			if err := c.opts.Cache.Put(host, path, verb, result.Response); err != nil {
				c.opts.Logf("[WARN] cache write: %v", err)
			}
		}

		return result, nil
	})
}

// requestOnConnContext opens a stream, sends a request, and reads the response.
func (c *Client) requestOnConnContext(ctx context.Context, conn *quic.Conn, req protocol.Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, c.opts.RequestTimeout)
	defer cancel()

	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("open stream: %w", err)
	}
	stopCancel := context.AfterFunc(ctx, func() {
		stream.CancelRead(0)
		stream.CancelWrite(0)
	})
	defer stopCancel()
	if err := sendRequest(ctx, stream, req); err != nil {
		return Result{}, err
	}

	resp, err := protocol.ParseResponse(responseReader(ctx, stream))
	if err != nil {
		stream.CancelRead(0)
		if ctx.Err() != nil {
			return Result{}, &sentError{cause: ctx.Err()}
		}
		return Result{}, &sentError{cause: fmt.Errorf("read response: %w", err)}
	}
	if resp.Status == "" {
		return Result{}, &sentError{cause: errNoStatus}
	}

	return Result{Response: resp}, nil
}

// sendRequest writes req and closes the send side. From the first written
// byte on, the server may have acted on the request, so a failure after it
// is a sentError.
func sendRequest(ctx context.Context, stream *quic.Stream, req protocol.Request) error {
	if n, err := req.WriteTo(stream); err != nil {
		stream.CancelWrite(0)
		stream.CancelRead(0)
		if ctx.Err() != nil {
			err = ctx.Err()
		} else {
			err = fmt.Errorf("send request: %w", err)
		}
		// The request goes out in one write; zero accepted bytes means nothing was sent.
		if n == 0 {
			return err
		}
		return &sentError{cause: err}
	}
	if err := stream.Close(); err != nil {
		stream.CancelRead(0)
		if ctx.Err() != nil {
			return &sentError{cause: ctx.Err()}
		}
		return &sentError{cause: fmt.Errorf("close request stream: %w", err)}
	}
	return nil
}

var errNoStatus = errors.New("server closed the request without a status")

// sentError wraps a failure that happened after request bytes left the client.
type sentError struct{ cause error }

func (e *sentError) Error() string   { return e.cause.Error() }
func (e *sentError) Unwrap() error   { return e.cause }
func (e *sentError) Is(t error) bool { return t == protocol.ErrOutcomeUnknown }

// doWriteContext is doWithRetryContext for non idempotent verbs: dial and
// open stream failures retry, anything after the request was sent does not.
func (c *Client) doWriteContext(ctx context.Context, host string, fn func(conn *quic.Conn) (Result, error)) (Result, error) {
	return c.retry(ctx, host, false, fn)
}

// doWithRetryContext retries transient failures up to maxRetries times with
// a fixed delay.
func (c *Client) doWithRetryContext(ctx context.Context, host string, fn func(conn *quic.Conn) (Result, error)) (Result, error) {
	return c.retry(ctx, host, true, fn)
}

// Transient failures are retried this often, this far apart.
const (
	maxRetries = 5
	retryDelay = 100 * time.Millisecond
)

func (c *Client) retry(ctx context.Context, host string, resend bool, fn func(conn *quic.Conn) (Result, error)) (Result, error) {
	var lastErr error
	blank := false
	for attempt := range maxRetries {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		// A failed dial stored nothing; whatever is pooled belongs to someone else.
		conn, err := c.acquire(ctx, host)
		if err != nil {
			if attempt < maxRetries-1 && isConnectionError(err) {
				if err := waitForRetry(ctx, retryDelay); err != nil {
					return Result{}, err
				}
				continue
			}
			return Result{}, err
		}

		result, err := fn(conn)
		unknown := !resend && errors.Is(err, protocol.ErrOutcomeUnknown)
		c.dispose(host, conn, err)
		if err == nil {
			return result, nil
		}
		// Checked before caller cancellation, which would otherwise read as a
		// definite failure and invite a resend of a write that may have landed.
		if unknown {
			return Result{}, err
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}

		if errors.Is(err, errNoStatus) {
			if blank {
				return Result{}, err
			}
			blank = true
		}

		lastErr = err
		if attempt < maxRetries-1 && isRetryable(err) {
			if err := waitForRetry(ctx, retryDelay); err != nil {
				return Result{}, err
			}
			continue
		}

		return Result{}, err
	}

	return Result{}, lastErr
}

// dispose hands conn back after a call that ended with err: a stream
// failure keeps the connection unless it died meanwhile.
func (c *Client) dispose(host string, conn *quic.Conn, err error) {
	if err != nil && (isConnectionError(err) || conn.Context().Err() != nil) {
		c.evict(host, conn)
	}
	c.release(host, conn)
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	select {
	case <-time.After(delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) getConnContext(ctx context.Context, host string) (*quic.Conn, error) {
	c.mu.Lock()
	conn, ok := c.conns[host]
	c.mu.Unlock()

	if ok {
		if conn.Context().Err() == nil {
			return conn, nil
		}
		c.evict(host, conn)
	}

	ctx, cancel := context.WithTimeout(ctx, c.opts.DialTimeout)
	defer cancel()

	endpoint := Endpoint{DialAddress: host}
	if configured, ok := c.opts.Endpoints[host]; ok {
		endpoint = configured
		if endpoint.DialAddress == "" {
			endpoint.DialAddress = host
		}
	}

	// Clone TLS config and set ServerName for routing and certificate validation.
	tlsConf := c.tlsConf.Clone()
	tlsConf.InsecureSkipVerify = tlsConf.InsecureSkipVerify || endpoint.Insecure
	tlsConf.ServerName = endpoint.ServerName
	if tlsConf.ServerName == "" {
		tlsConf.ServerName = AuthorityHostname(host)
	}
	conn, err := quic.DialAddr(ctx, endpoint.DialAddress, tlsConf, c.quicConf)
	if err != nil {
		if endpoint.DialAddress != host {
			return nil, fmt.Errorf("dial %s via %s: %w", host, endpoint.DialAddress, err)
		}
		return nil, fmt.Errorf("dial %s: %w", host, err)
	}

	c.mu.Lock()
	if existing, ok := c.conns[host]; ok && existing.Context().Err() == nil {
		// Another goroutine dialed and stored a connection while we were dialing.
		// Use theirs; close ours.
		c.mu.Unlock()
		c.closeConn(conn)
		return existing, nil
	}
	c.conns[host] = conn
	c.mu.Unlock()

	return conn, nil
}

// AuthorityHostname is the TLS server name for a mark authority: its host,
// the whole string when it carries no port. Anything that must agree with
// the SNI this client presents derives it here.
func AuthorityHostname(authority string) string {
	if host, _, err := net.SplitHostPort(authority); err == nil {
		return host
	}
	return authority
}

// acquire returns the pooled connection for host, dialing if needed, and counts
// the caller as a user until release.
func (c *Client) acquire(ctx context.Context, host string) (*quic.Conn, error) {
	for {
		conn, err := c.getConnContext(ctx, host)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		// Still pooled and not retiring: an idle evict closes without marking draining.
		if c.conns[host] == conn && !c.draining[conn] {
			c.inflight[conn]++
			c.unparkLocked(conn)
			c.mu.Unlock()
			return conn, nil
		}
		// Evicted between lookup and here; look again.
		c.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

// release ends one use of conn: evicted and now idle it is closed, still
// pooled and now idle it is parked until its next user or its expiry.
func (c *Client) release(host string, conn *quic.Conn) {
	c.mu.Lock()
	c.inflight[conn]--
	idle := c.inflight[conn] <= 0
	if idle {
		delete(c.inflight, conn)
	}
	closing := idle && c.draining[conn]
	if closing {
		delete(c.draining, conn)
	}
	var over []*quic.Conn
	if idle && !closing && c.conns[host] == conn {
		over = c.parkLocked(host, conn)
	}
	c.mu.Unlock()
	if closing {
		c.closeConn(conn)
	}
	for _, old := range over {
		c.closeConn(old)
	}
}

// evict retires conn: no new users, closed after its last release. The pool
// entry goes only if it still is conn, so a replacement is never dropped.
func (c *Client) evict(host string, conn *quic.Conn) {
	c.mu.Lock()
	if c.conns[host] == conn {
		delete(c.conns, host)
	}
	c.unparkLocked(conn)
	idle := c.inflight[conn] <= 0
	if !idle {
		c.draining[conn] = true
	}
	c.mu.Unlock()
	if idle {
		c.closeConn(conn)
	}
}

// isRetryable reports an error worth another attempt, on a fresh connection
// or a fresh stream.
func isRetryable(err error) bool {
	return isConnectionError(err) || isStreamError(err)
}

// isConnectionError reports a failure of the whole connection: a failed dial,
// a close by either side, an idle or handshake timeout, or a request that
// timed out before its stream was open. The pooled connection is evicted.
func isConnectionError(err error) bool {
	if err == nil || errors.Is(err, ErrResponseBudget) || isStreamError(err) {
		return false
	}
	if isTimeoutError(err) || isTemporaryError(err) || isConnectionClosed(err) || errors.Is(err, errNoStatus) {
		return true
	}
	errStr := err.Error()
	switch {
	case errStr == "EOF":
		return true
	case strings.Contains(errStr, "connection refused"):
		return true
	case strings.Contains(errStr, "connection reset"):
		return true
	}
	return false
}

// isStreamError reports a failure confined to one stream: the peer reset it,
// or the request timed out after it went out. The request is retried on a new
// stream and the connection stays pooled.
func isStreamError(err error) bool {
	if _, reset := errors.AsType[*quic.StreamError](err); reset {
		return true
	}
	_, sent := errors.AsType[*sentError](err)
	return sent && !isConnectionClosed(err) && isTimeoutError(err)
}

// isConnectionClosed reports a QUIC error that ends the connection itself.
func isConnectionClosed(err error) bool {
	var (
		app       *quic.ApplicationError
		transport *quic.TransportError
		idle      *quic.IdleTimeoutError
		handshake *quic.HandshakeTimeoutError
		reset     *quic.StatelessResetError
		version   *quic.VersionNegotiationError
	)
	return errors.As(err, &app) || errors.As(err, &transport) || errors.As(err, &idle) ||
		errors.As(err, &handshake) || errors.As(err, &reset) || errors.As(err, &version)
}

// isTimeoutError must use errors.As: every error here is wrapped, and a bare
// assertion would miss a timed out OpenStreamSync, leave the dead pooled
// connection in place and wedge every later request to that host.
func isTimeoutError(err error) bool {
	var te interface{ Timeout() bool }
	return errors.As(err, &te) && te.Timeout()
}

func isTemporaryError(err error) bool {
	var te interface{ Temporary() bool }
	return errors.As(err, &te) && te.Temporary()
}
