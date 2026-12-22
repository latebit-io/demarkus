// Package quicserve owns QUIC listener, connection, and stream lifecycles.
package quicserve

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/quic-go/quic-go"
)

// ErrServerClosed is returned by Serve after Shutdown or Close stops the server.
var ErrServerClosed = errors.New("quicserve: server closed")

// Stream is a bidirectional QUIC stream.
type Stream interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

// Aborter is a stream that can reset instead of ending.
type Aborter interface{ Abort() }

// ConnState is what stream handlers share per connection, reached through
// the stream context.
type ConnState struct {
	// Watches counts the connection's open WATCH streams.
	Watches atomic.Int32
}

type connStateKey struct{}

// WithConnState attaches a fresh ConnState to ctx; Serve does it per
// connection, tests do it in its place.
func WithConnState(ctx context.Context) context.Context {
	return context.WithValue(ctx, connStateKey{}, &ConnState{})
}

// ConnStateFromContext returns the connection's state, or nil when the
// stream is not served under a connection.
func ConnStateFromContext(ctx context.Context) *ConnState {
	state, _ := ctx.Value(connStateKey{}).(*ConnState)
	return state
}

// Endpoint handles streams for one accepted connection.
type Endpoint interface {
	ServeStream(context.Context, net.Addr, Stream)
}

// Retirer is an Endpoint replaceable under its connections.
type Retirer interface {
	// Retired reports whether the endpoint has stopped serving.
	Retired() bool
	// SameServer reports whether other serves the same logical server.
	SameServer(other Endpoint) bool
}

// Selector chooses a connection's endpoint, again once it retires.
type Selector func(*quic.Conn) (Endpoint, error)

// Config configures a QUIC server listener.
type Config struct {
	Address    string
	TLSConfig  *tls.Config
	QUICConfig *quic.Config
	Logger     *slog.Logger
}

// Server owns a QUIC listener and all connections accepted from it.
type Server struct {
	listener connectionListener
	logger   *slog.Logger

	acceptCtx    context.Context
	cancelAccept context.CancelFunc

	mu           sync.Mutex
	connections  map[*trackedConnection]struct{}
	serveStarted bool
	serveRunning bool
	stopping     bool
	closeErrors  []error
	drained      chan struct{}
	drainOnce    sync.Once
	serveDone    chan struct{}

	unroutedGrace time.Duration
	closeLinger   time.Duration
	unroutedLimit time.Duration

	stopOnce sync.Once
	stopDone chan struct{}
	stopErr  error

	closeOnce sync.Once
	closeErr  error
}

// Listen opens a QUIC listener.
func Listen(config Config) (*Server, error) {
	if config.Address == "" {
		return nil, errors.New("quicserve: address is empty")
	}
	if config.TLSConfig == nil {
		return nil, errors.New("quicserve: TLS config is nil")
	}
	if config.Logger == nil {
		return nil, errors.New("quicserve: logger is nil")
	}

	listener, err := quic.ListenAddr(config.Address, config.TLSConfig, config.QUICConfig)
	if err != nil {
		return nil, fmt.Errorf("quicserve: listen on %s: %w", config.Address, err)
	}
	return newServer(&quicListener{Listener: listener}, config.Logger), nil
}

func newServer(listener connectionListener, logger *slog.Logger) *Server {
	acceptCtx, cancelAccept := context.WithCancel(context.Background())
	return &Server{
		listener:      listener,
		logger:        logger,
		acceptCtx:     acceptCtx,
		cancelAccept:  cancelAccept,
		connections:   make(map[*trackedConnection]struct{}),
		drained:       make(chan struct{}),
		serveDone:     make(chan struct{}),
		unroutedGrace: unroutedGrace,
		closeLinger:   closeLinger,
		unroutedLimit: unroutedLimit,
		stopDone:      make(chan struct{}),
	}
}

// Addr returns the listener's network address.
func (s *Server) Addr() net.Addr {
	return s.listener.Addr()
}

// Serve accepts connections until the context ends or the server is stopped.
func (s *Server) Serve(ctx context.Context, selector Selector) error {
	if selector == nil {
		return errors.New("quicserve: selector is nil")
	}
	if err := s.startServing(); err != nil {
		return err
	}
	defer s.finishServing()

	for {
		connection, err := s.listener.Accept(ctx)
		if err != nil {
			if s.isStopping() {
				return errors.Join(ErrServerClosed, s.stopError())
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return errors.Join(ctxErr, s.stop())
			}
			acceptErr := fmt.Errorf("quicserve: accept connection: %w", err)
			return errors.Join(acceptErr, s.stop())
		}

		handlerCtx, cancelHandler := context.WithCancel(WithConnState(context.WithoutCancel(ctx)))
		// A peer that is gone ends its streams' work with it, not at their deadlines.
		context.AfterFunc(connection.Context(), cancelHandler)
		tracked := &trackedConnection{
			connection: connection,
			server:     s,
			selector:   selector,
			handlerCtx: handlerCtx,
			cancel:     cancelHandler,
		}
		if !s.track(tracked) {
			tracked.close()
			continue
		}
		go s.serveConnection(tracked)
	}
}

func (s *Server) startServing() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return ErrServerClosed
	}
	if s.serveStarted {
		return errors.New("quicserve: Serve called more than once")
	}
	s.serveStarted = true
	s.serveRunning = true
	return nil
}

func (s *Server) finishServing() {
	s.mu.Lock()
	s.serveRunning = false
	s.maybeCloseDrained()
	s.mu.Unlock()
	close(s.serveDone)
}

func (s *Server) serveConnection(tracked *trackedConnection) {
	defer s.untrack(tracked)

	endpoint, err := tracked.selector(tracked.connection.QUICConn())
	if err != nil {
		s.logger.Warn("quicserve: selecting endpoint failed", "remote", tracked.connection.RemoteAddr(), "error", err)
		tracked.close()
		return
	}
	if endpoint == nil {
		s.logger.Warn("quicserve: selector returned nil endpoint", "remote", tracked.connection.RemoteAddr())
		tracked.close()
		return
	}

	acceptCtx, stopAccepting := context.WithCancel(s.acceptCtx)
	defer stopAccepting()
	for {
		stream, err := tracked.connection.AcceptStream(acceptCtx)
		if err != nil {
			if acceptCtx.Err() == nil {
				s.logger.Debug("quicserve: accepting stream ended", "remote", tracked.connection.RemoteAddr(), "error", err)
			}
			break
		}

		serving, routed := s.route(tracked, endpoint)
		endpoint = serving
		if routed {
			tracked.answers.begin()
		} else {
			tracked.refusals.begin()
			if tracked.leaving.CompareAndSwap(false, true) {
				go s.leave(acceptCtx, tracked, serving, stopAccepting)
			}
		}
		tracked.streams.Go(func() {
			serving.ServeStream(tracked.handlerCtx, tracked.connection.RemoteAddr(), stream)
			if routed {
				tracked.answers.end()
				s.release(acceptCtx, stream)
				return
			}
			s.release(acceptCtx, stream)
			tracked.refusals.end()
		})
	}

	tracked.streams.Wait()
	tracked.close()
}

const (
	unroutedGrace = 5 * time.Second
	closeLinger   = time.Second
	unroutedLimit = 15 * time.Second
	unreadTimeout = 10 * time.Second
	unreadLimit   = protocol.MaxBodyLength + 2*protocol.MaxRequestFrontmatterLength
)

type activity struct {
	mu    sync.Mutex
	open  int
	ended time.Time
}

func (a *activity) begin() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.open++
}

func (a *activity) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.open--
	a.ended = time.Now()
}

func (a *activity) quiet(period time.Duration) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open == 0 && time.Since(a.ended) >= period
}

func (s *Server) leave(ctx context.Context, tracked *trackedConnection, retired Endpoint, stop func()) {
	defer tracked.leaving.Store(false)
	started, wait := time.Now(), s.unroutedGrace
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if _, routed := s.route(tracked, retired); routed {
			return
		}
		refusalsDone := tracked.refusals.quiet(s.closeLinger) || time.Since(started) >= s.unroutedLimit
		if refusalsDone && tracked.answers.quiet(s.closeLinger) {
			stop()
			return
		}
		wait = s.closeLinger
	}
}

func (s *Server) release(ctx context.Context, stream acceptedStream) {
	cancel := func() { stream.CancelRead(0) }
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	if err := stream.SetReadDeadline(time.Now().Add(unreadTimeout)); err != nil {
		s.logger.Debug("quicserve: setting unread request deadline", "error", err)
		return
	}
	if _, err := io.CopyN(io.Discard, stream, unreadLimit); err != nil && !errors.Is(err, io.EOF) {
		s.logger.Debug("quicserve: discarding unread request", "error", err)
	}
}

func (s *Server) route(tracked *trackedConnection, endpoint Endpoint) (Endpoint, bool) {
	retirer, ok := endpoint.(Retirer)
	if !ok || !retirer.Retired() {
		return endpoint, true
	}
	next, err := tracked.selector(tracked.connection.QUICConn())
	if err != nil {
		s.logger.Debug("quicserve: retired endpoint has no replacement", "remote", tracked.connection.RemoteAddr(), "error", err)
		return endpoint, false
	}
	if next == nil || !retirer.SameServer(next) {
		return endpoint, false
	}
	return next, true
}

func (s *Server) track(connection *trackedConnection) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return false
	}
	s.connections[connection] = struct{}{}
	return true
}

func (s *Server) untrack(connection *trackedConnection) {
	s.mu.Lock()
	delete(s.connections, connection)
	s.maybeCloseDrained()
	s.mu.Unlock()
}

func (s *Server) maybeCloseDrained() {
	if s.stopping && !s.serveRunning && len(s.connections) == 0 {
		s.drainOnce.Do(func() { close(s.drained) })
	}
}

func (s *Server) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

func (s *Server) stop() error {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopping = true
		s.maybeCloseDrained()
		s.mu.Unlock()

		s.cancelAccept()
		s.stopErr = s.listener.Close()
		close(s.stopDone)
	})
	<-s.stopDone
	return s.stopErr
}

func (s *Server) stopError() error {
	<-s.stopDone
	return s.stopErr
}

// ShutdownAfter runs drain, which must end every long-lived stream, then
// Shutdown under timeout, logging the outcome: a drain that waits on open
// watches would never end.
func (s *Server) ShutdownAfter(drain func(), timeout time.Duration) {
	drain()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		s.logger.Warn("quicserve: shutdown incomplete", "error", err)
		return
	}
	s.logger.Info("quicserve: all connections drained")
}

// Shutdown stops acceptance and waits for accepted stream handlers to drain.
func (s *Server) Shutdown(ctx context.Context) error {
	stopErr := s.stop()
	select {
	case <-s.drained:
		return errors.Join(stopErr, s.connectionCloseError())
	case <-ctx.Done():
		s.forceClose()
		return errors.Join(stopErr, s.connectionCloseError(), ctx.Err())
	}
}

// Close immediately closes the listener and every accepted connection.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		stopErr := s.stop()
		s.waitForServe()
		s.forceClose()
		s.closeErr = errors.Join(stopErr, s.connectionCloseError())
	})
	return s.closeErr
}

func (s *Server) waitForServe() {
	s.mu.Lock()
	serveStarted := s.serveStarted
	s.mu.Unlock()
	if serveStarted {
		<-s.serveDone
	}
}

func (s *Server) forceClose() {
	s.mu.Lock()
	connections := make([]*trackedConnection, 0, len(s.connections))
	for connection := range s.connections {
		connections = append(connections, connection)
	}
	s.mu.Unlock()

	for _, connection := range connections {
		connection.close()
	}
}

func (s *Server) recordCloseError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.closeErrors = append(s.closeErrors, err)
	s.mu.Unlock()
}

func (s *Server) connectionCloseError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(s.closeErrors...)
}

type connectionListener interface {
	Accept(context.Context) (acceptedConnection, error)
	Addr() net.Addr
	Close() error
}

type acceptedConnection interface {
	QUICConn() *quic.Conn
	// Context ends when the connection does, whichever side closed it.
	Context() context.Context
	AcceptStream(context.Context) (acceptedStream, error)
	RemoteAddr() net.Addr
	CloseWithError(quic.ApplicationErrorCode, string) error
}

type acceptedStream interface {
	Stream
	CancelRead(quic.StreamErrorCode)
}

var _ Aborter = (*quicStream)(nil)

type quicListener struct {
	*quic.Listener
}

func (l *quicListener) Accept(ctx context.Context) (acceptedConnection, error) {
	connection, err := l.Listener.Accept(ctx)
	if err != nil {
		return nil, err
	}
	return &quicConnection{Conn: connection}, nil
}

type quicConnection struct {
	*quic.Conn
}

func (c *quicConnection) QUICConn() *quic.Conn {
	return c.Conn
}

func (c *quicConnection) AcceptStream(ctx context.Context) (acceptedStream, error) {
	stream, err := c.Conn.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return &quicStream{Stream: stream}, nil
}

type quicStream struct {
	*quic.Stream
	cut atomic.Bool
}

func (s *quicStream) Write(p []byte) (int, error) {
	n, err := s.Stream.Write(p)
	if err != nil {
		s.cut.Store(true)
	}
	return n, err
}

// Abort makes Close reset the stream, for an unknown outcome.
func (s *quicStream) Abort() { s.cut.Store(true) }

func (s *quicStream) Close() error {
	if s.cut.Load() {
		s.CancelWrite(0)
		return nil
	}
	return s.Stream.Close()
}

type trackedConnection struct {
	connection acceptedConnection
	server     *Server
	selector   Selector
	handlerCtx context.Context
	cancel     context.CancelFunc
	streams    sync.WaitGroup
	closeOnce  sync.Once
	answers    activity
	refusals   activity
	leaving    atomic.Bool
}

func (c *trackedConnection) close() {
	c.closeOnce.Do(func() {
		c.cancel()
		c.server.recordCloseError(c.connection.CloseWithError(0, "server closed"))
	})
}
