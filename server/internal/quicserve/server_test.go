package quicserve

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	servertls "github.com/latebit-io/demarkus/server/internal/tls"
	"github.com/quic-go/quic-go"
)

func TestSelectorPinnedToConnection(t *testing.T) {
	t.Run("selector runs once and handles every stream", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)

		var selectorCalls atomic.Int32
		served := make(chan Stream, 2)
		endpoint := endpointFunc(func(_ context.Context, _ net.Addr, stream Stream) {
			served <- stream
		})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			selectorCalls.Add(1)
			return endpoint, nil
		})

		first := newFakeStream()
		second := newFakeStream()
		connection.accept(first)
		connection.accept(second)
		got := map[Stream]bool{
			waitForStream(t, served): true,
			waitForStream(t, served): true,
		}
		if !got[first] || !got[second] {
			t.Fatalf("served streams = %v, want both accepted streams", got)
		}

		if selectorCalls.Load() != 1 {
			t.Fatalf("selector calls = %d, want 1", selectorCalls.Load())
		}
		shutdownServer(t, server, serveResult)
	})
}

func TestSelectorFailure(t *testing.T) {
	t.Run("failed selection closes connection", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)

		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			return nil, errors.New("no endpoint")
		})
		connection.waitClosed(t)
		if connection.closeCalls.Load() != 1 {
			t.Fatalf("close calls = %d, want 1", connection.closeCalls.Load())
		}
		shutdownServer(t, server, serveResult)
	})
}

func TestServeListenerFailure(t *testing.T) {
	t.Run("unexpected listener error is returned", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		acceptErr := errors.New("listener failed")
		listener.fail(acceptErr)

		err := <-runServe(server, func(*quic.Conn) (Endpoint, error) {
			return endpointFunc(func(context.Context, net.Addr, Stream) {}), nil
		})
		if !errors.Is(err, acceptErr) {
			t.Fatalf("Serve error = %v, want %v", err, acceptErr)
		}
		if errors.Is(err, ErrServerClosed) {
			t.Fatalf("Serve error = %v, unexpectedly ErrServerClosed", err)
		}
	})
}

func TestShutdown(t *testing.T) {
	t.Run("graceful shutdown drains active handler", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)
		started := make(chan struct{})
		release := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			return endpointFunc(func(context.Context, net.Addr, Stream) {
				close(started)
				<-release
			}), nil
		})
		connection.accept(newFakeStream())
		waitClosed(t, started, "handler start")

		shutdownResult := make(chan error, 1)
		go func() { shutdownResult <- server.Shutdown(context.Background()) }()
		assertNotClosed(t, shutdownResult, "Shutdown returned before handler drained")
		close(release)
		if err := waitError(t, shutdownResult, "Shutdown"); err != nil {
			t.Fatalf("Shutdown error: %v", err)
		}
		connection.waitClosed(t)
		assertServerClosed(t, serveResult)
	})

	t.Run("idle connection closes during shutdown", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)
		selected := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			close(selected)
			return endpointFunc(func(context.Context, net.Addr, Stream) {}), nil
		})
		waitClosed(t, selected, "selection")

		if err := server.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown error: %v", err)
		}
		connection.waitClosed(t)
		assertServerClosed(t, serveResult)
	})

	t.Run("deadline force closes active connection", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)
		started := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			return endpointFunc(func(_ context.Context, _ net.Addr, stream Stream) {
				close(started)
				buffer := make([]byte, 1)
				_, _ = stream.Read(buffer)
			}), nil
		})
		stream := newFakeStream()
		connection.accept(stream)
		waitClosed(t, started, "handler start")

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		err := server.Shutdown(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown error = %v, want deadline exceeded", err)
		}
		connection.waitClosed(t)
		waitClosed(t, server.drained, "server drain")
		assertServerClosed(t, serveResult)
	})

	t.Run("close errors are joined", func(t *testing.T) {
		listener := newFakeListener()
		listener.closeErr = errors.New("listener close")
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		connection.closeErr = errors.New("connection close")
		listener.accept(connection)
		selected := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			close(selected)
			return endpointFunc(func(context.Context, net.Addr, Stream) {}), nil
		})
		waitClosed(t, selected, "selection")

		err := server.Shutdown(context.Background())
		if !errors.Is(err, listener.closeErr) || !errors.Is(err, connection.closeErr) {
			t.Fatalf("Shutdown error = %v, want joined close errors", err)
		}
		assertServerClosed(t, serveResult)
	})
}

func TestClose(t *testing.T) {
	t.Run("close is immediate and idempotent", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)
		selected := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			close(selected)
			return endpointFunc(func(context.Context, net.Addr, Stream) {}), nil
		})
		waitClosed(t, selected, "selection")

		if err := server.Close(); err != nil {
			t.Fatalf("first Close error: %v", err)
		}
		if err := server.Close(); err != nil {
			t.Fatalf("second Close error: %v", err)
		}
		connection.waitClosed(t)
		if listener.closeCalls.Load() != 1 {
			t.Fatalf("listener close calls = %d, want 1", listener.closeCalls.Load())
		}
		if connection.closeCalls.Load() != 1 {
			t.Fatalf("connection close calls = %d, want 1", connection.closeCalls.Load())
		}
		waitClosed(t, server.drained, "server drain")
		assertServerClosed(t, serveResult)
	})

	t.Run("close errors are joined", func(t *testing.T) {
		listener := newFakeListener()
		listener.closeErr = errors.New("listener close")
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		connection.closeErr = errors.New("connection close")
		listener.accept(connection)
		selected := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			close(selected)
			return endpointFunc(func(context.Context, net.Addr, Stream) {}), nil
		})
		waitClosed(t, selected, "selection")

		err := server.Close()
		if !errors.Is(err, listener.closeErr) || !errors.Is(err, connection.closeErr) {
			t.Fatalf("Close error = %v, want joined close errors", err)
		}
		assertServerClosed(t, serveResult)
	})
}

func TestServerGoroutinesExit(t *testing.T) {
	t.Run("force close releases stream and connection loops", func(t *testing.T) {
		listener := newFakeListener()
		server := newServer(listener, discardLogger())
		connection := newFakeConnection()
		listener.accept(connection)
		started := make(chan struct{})
		serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
			return endpointFunc(func(_ context.Context, _ net.Addr, stream Stream) {
				close(started)
				buffer := make([]byte, 1)
				_, _ = stream.Read(buffer)
			}), nil
		})
		connection.accept(newFakeStream())
		waitClosed(t, started, "handler start")

		if err := server.Close(); err != nil {
			t.Fatalf("Close error: %v", err)
		}
		assertServerClosed(t, serveResult)
		waitClosed(t, server.drained, "server drain")
	})
}

type endpointFunc func(context.Context, net.Addr, Stream)

func (f endpointFunc) ServeStream(ctx context.Context, addr net.Addr, stream Stream) {
	f(ctx, addr, stream)
}

type acceptResult struct {
	connection acceptedConnection
	err        error
}

type fakeListener struct {
	results    chan acceptResult
	closed     chan struct{}
	closeOnce  sync.Once
	closeCalls atomic.Int32
	closeErr   error
}

func newFakeListener() *fakeListener {
	return &fakeListener{
		results: make(chan acceptResult, 8),
		closed:  make(chan struct{}),
	}
}

func (l *fakeListener) Accept(ctx context.Context) (acceptedConnection, error) {
	select {
	case result := <-l.results:
		return result.connection, result.err
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *fakeListener) Addr() net.Addr {
	return fakeAddr("listener")
}

func (l *fakeListener) Close() error {
	l.closeOnce.Do(func() {
		l.closeCalls.Add(1)
		close(l.closed)
	})
	return l.closeErr
}

func (l *fakeListener) accept(connection acceptedConnection) {
	l.results <- acceptResult{connection: connection}
}

func (l *fakeListener) fail(err error) {
	l.results <- acceptResult{err: err}
}

type fakeConnection struct {
	streams    chan acceptStreamResult
	closed     chan struct{}
	closeOnce  sync.Once
	closeCalls atomic.Int32
	closeErr   error
	mu         sync.Mutex
	accepted   []*fakeStream
	ctx        context.Context
	end        context.CancelFunc
}

type acceptStreamResult struct {
	stream acceptedStream
	err    error
}

func newFakeConnection() *fakeConnection {
	ctx, end := context.WithCancel(context.Background())
	return &fakeConnection{
		streams: make(chan acceptStreamResult, 8),
		closed:  make(chan struct{}),
		ctx:     ctx,
		end:     end,
	}
}

func (c *fakeConnection) Context() context.Context { return c.ctx }

// drop is the peer going away: the connection's context ends and no further
// stream arrives, with no close from the server.
func (c *fakeConnection) drop() {
	c.end()
	c.streams <- acceptStreamResult{err: net.ErrClosed}
}

func (c *fakeConnection) QUICConn() *quic.Conn {
	return nil
}

func (c *fakeConnection) AcceptStream(ctx context.Context) (acceptedStream, error) {
	select {
	case result := <-c.streams:
		return result.stream, result.err
	case <-c.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *fakeConnection) RemoteAddr() net.Addr {
	return fakeAddr("remote")
}

func (c *fakeConnection) CloseWithError(quic.ApplicationErrorCode, string) error {
	c.closeOnce.Do(func() {
		c.closeCalls.Add(1)
		c.end()
		close(c.closed)
		c.mu.Lock()
		streams := append([]*fakeStream(nil), c.accepted...)
		c.mu.Unlock()
		for _, stream := range streams {
			// fakeStream.Close only closes its done channel.
			_ = stream.Close()
		}
	})
	return c.closeErr
}

func (c *fakeConnection) accept(stream *fakeStream) {
	c.mu.Lock()
	c.accepted = append(c.accepted, stream)
	c.mu.Unlock()
	c.streams <- acceptStreamResult{stream: stream}
}

func (c *fakeConnection) waitClosed(t *testing.T) {
	t.Helper()
	waitClosed(t, c.closed, "connection close")
}

type fakeStream struct {
	closed, expired       chan struct{}
	closeOnce, expireOnce sync.Once
}

func newFakeStream() *fakeStream {
	return &fakeStream{closed: make(chan struct{}), expired: make(chan struct{})}
}

func (s *fakeStream) Read([]byte) (int, error) {
	select {
	case <-s.closed:
		return 0, io.ErrClosedPipe
	case <-s.expired:
		return 0, os.ErrDeadlineExceeded
	}
}

func (s *fakeStream) CancelRead(quic.StreamErrorCode) {}

func (s *fakeStream) Write(p []byte) (int, error) {
	select {
	case <-s.closed:
		return 0, io.ErrClosedPipe
	default:
		return len(p), nil
	}
}

func (s *fakeStream) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })
	return nil
}

func (s *fakeStream) SetReadDeadline(time.Time) error {
	s.expireOnce.Do(func() { close(s.expired) })
	return nil
}

func (s *fakeStream) SetWriteDeadline(time.Time) error {
	return nil
}

type fakeAddr string

func (a fakeAddr) Network() string { return "fake" }
func (a fakeAddr) String() string  { return string(a) }

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func runServe(server *Server, selector Selector) <-chan error {
	result := make(chan error, 1)
	go func() { result <- server.Serve(context.Background(), selector) }()
	return result
}

func shutdownServer(t *testing.T, server *Server, serveResult <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown error: %v", err)
	}
	assertServerClosed(t, serveResult)
}

func assertServerClosed(t *testing.T, result <-chan error) {
	t.Helper()
	err := waitError(t, result, "Serve")
	if !errors.Is(err, ErrServerClosed) {
		t.Fatalf("Serve error = %v, want ErrServerClosed", err)
	}
}

func waitForStream(t *testing.T, served <-chan Stream) Stream {
	t.Helper()
	select {
	case got := <-served:
		return got
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stream")
		return nil
	}
}

func waitClosed(t *testing.T, channel <-chan struct{}, operation string) {
	t.Helper()
	select {
	case <-channel:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", operation)
	}
}

func waitError(t *testing.T, channel <-chan error, operation string) error {
	t.Helper()
	select {
	case err := <-channel:
		return err
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", operation)
		return nil
	}
}

func assertNotClosed(t *testing.T, channel <-chan error, message string) {
	t.Helper()
	select {
	case err := <-channel:
		t.Fatalf("%s: %v", message, err)
	case <-time.After(20 * time.Millisecond):
	}
}

// A stream handler's context ends when its peer's connection does, while the
// handler is still running: its store work and waits stop with the peer.
func TestHandlerContextEndsWithTheConnection(t *testing.T) {
	listener := newFakeListener()
	server := newServer(listener, discardLogger())
	connection := newFakeConnection()
	listener.accept(connection)

	ended := make(chan error, 1)
	started := make(chan struct{})
	endpoint := endpointFunc(func(ctx context.Context, _ net.Addr, _ Stream) {
		close(started)
		select {
		case <-ctx.Done():
			ended <- nil
		case <-time.After(5 * time.Second):
			ended <- errors.New("handler context outlived its connection")
		}
	})
	serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) { return endpoint, nil })
	connection.accept(newFakeStream())
	<-started
	connection.drop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
	shutdownServer(t, server, serveResult)
}

type retiringEndpoint struct {
	endpointFunc
	retired atomic.Bool
	world   string
}

func (e *retiringEndpoint) Retired() bool { return e.retired.Load() }

func (e *retiringEndpoint) SameServer(other Endpoint) bool {
	next, ok := other.(*retiringEndpoint)
	return ok && next.world == e.world
}

type fakeRoute struct {
	atomic.Pointer[retiringEndpoint]
}

func (r *fakeRoute) selectEndpoint(*quic.Conn) (Endpoint, error) {
	if endpoint := r.Load(); endpoint != nil {
		return endpoint, nil
	}
	return nil, errors.New("no endpoint")
}

func TestRetiredEndpointHandsLaterStreamsToItsReplacement(t *testing.T) {
	listener := newFakeListener()
	server := newServer(listener, discardLogger())
	connection := newFakeConnection()
	listener.accept(connection)

	oldServed, newServed, release := make(chan Stream, 2), make(chan Stream, 2), make(chan struct{})
	first := &retiringEndpoint{endpointFunc: func(_ context.Context, _ net.Addr, stream Stream) {
		oldServed <- stream
		<-release
	}}
	second := &retiringEndpoint{endpointFunc: func(_ context.Context, _ net.Addr, stream Stream) { newServed <- stream }}
	var route fakeRoute
	route.Store(first)
	serveResult := runServe(server, route.selectEndpoint)
	next := func(served <-chan Stream) {
		t.Helper()
		stream := newFakeStream()
		connection.accept(stream)
		if got := waitForStream(t, served); got != stream {
			t.Fatalf("served %v, want %v", got, stream)
		}
	}

	next(oldServed)
	first.retired.Store(true)
	route.Store(nil)
	next(oldServed)
	route.Store(second)
	next(newServed)
	next(newServed)
	select {
	case <-connection.closed:
		t.Fatal("connection closed")
	default:
	}
	close(release)
	shutdownServer(t, server, serveResult)
}

func TestUnroutedConnectionClosesOnceItsStreamsFinish(t *testing.T) {
	for name, tt := range map[string]struct {
		routed *retiringEndpoint
		stays  bool
	}{
		"removed":          {},
		"another world":    {routed: &retiringEndpoint{world: "b"}},
		"replaced in time": {routed: &retiringEndpoint{world: "a"}, stays: true},
	} {
		t.Run(name, func(t *testing.T) {
			listener := newFakeListener()
			server := newServer(listener, discardLogger())
			server.unroutedGrace, server.closeLinger = 50*time.Millisecond, 20*time.Millisecond
			connection := newFakeConnection()
			listener.accept(connection)
			slow, served, release := newFakeStream(), make(chan Stream, 8), make(chan struct{})
			endpoint := &retiringEndpoint{world: "a", endpointFunc: func(_ context.Context, _ net.Addr, stream Stream) {
				served <- stream
				if stream == slow {
					<-release
				}
			}}
			var route fakeRoute
			route.Store(endpoint)
			serveResult := runServe(server, route.selectEndpoint)
			connection.accept(slow)
			waitForStream(t, served)
			endpoint.retired.Store(true)
			route.Store(nil)
			connection.accept(newFakeStream())
			waitForStream(t, served)
			if tt.routed != nil {
				tt.routed.endpointFunc = func(_ context.Context, _ net.Addr, stream Stream) { t.Errorf("unexpected stream %v", stream) }
				if tt.stays {
					tt.routed.endpointFunc = func(_ context.Context, _ net.Addr, stream Stream) { served <- stream }
				}
				route.Store(tt.routed)
			}

			time.Sleep(150 * time.Millisecond)
			connection.accept(newFakeStream())
			waitForStream(t, served)
			select {
			case <-connection.closed:
				t.Fatal("connection closed under a stream still being served")
			default:
			}
			close(release)
			if tt.stays {
				select {
				case <-connection.closed:
					t.Fatal("connection closed although its world is routed")
				case <-time.After(150 * time.Millisecond):
				}
			} else {
				connection.waitClosed(t)
			}
			shutdownServer(t, server, serveResult)
		})
	}
}

func TestCutResponseIsResetNotEnded(t *testing.T) {
	tlsConfig, err := servertls.GenerateDevConfig()
	if err != nil {
		t.Fatal(err)
	}
	server, err := Listen(Config{Address: "127.0.0.1:0", TLSConfig: tlsConfig, Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	full := bytes.Repeat([]byte("x"), 2<<20)
	answered := make(chan struct{}, 2)
	serveResult := runServe(server, func(*quic.Conn) (Endpoint, error) {
		return endpointFunc(func(_ context.Context, _ net.Addr, stream Stream) {
			request, err := io.ReadAll(stream)
			if err != nil {
				t.Errorf("read request: %v", err)
			}
			if string(request) == "unknown" {
				stream.(interface{ Abort() }).Abort()
				if err := stream.Close(); err != nil {
					t.Errorf("close: %v", err)
				}
				return
			}
			if string(request) == "slow" {
				if err := stream.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
					t.Errorf("set deadline: %v", err)
				}
			}
			if _, err := stream.Write(full); (err != nil) != (string(request) == "slow") {
				t.Errorf("%s: write error = %v", request, err)
			}
			if err := stream.Close(); err != nil {
				t.Errorf("close: %v", err)
			}
			answered <- struct{}{}
		}), nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	conn, err := quic.DialAddr(ctx, server.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: tlsConfig.NextProtos}, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := func(kind string) *quic.Stream {
		t.Helper()
		stream, err := conn.OpenStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte(kind)); err != nil {
			t.Fatal(err)
		}
		if err := stream.Close(); err != nil {
			t.Fatal(err)
		}
		return stream
	}

	cut := request("slow")
	waitClosed(t, answered, "the slow answer")
	body, err := io.ReadAll(cut)
	if _, reset := errors.AsType[*quic.StreamError](err); !reset {
		t.Errorf("cut response: read %d of %d bytes, error %v; want a stream reset", len(body), len(full), err)
	}
	body, err = io.ReadAll(request("unknown"))
	if _, reset := errors.AsType[*quic.StreamError](err); !reset || len(body) != 0 {
		t.Errorf("aborted response: read %d bytes, error %v; want a stream reset", len(body), err)
	}
	if body, err := io.ReadAll(request("whole")); err != nil || !bytes.Equal(body, full) {
		t.Errorf("whole response: read %d of %d bytes, error %v", len(body), len(full), err)
	}
	if err := conn.CloseWithError(0, ""); err != nil {
		t.Errorf("close connection: %v", err)
	}
	shutdownServer(t, server, serveResult)
}

func TestActivityIsQuietOnlyAfterItsPeriod(t *testing.T) {
	var a activity
	a.begin()
	if a.quiet(0) {
		t.Error("quiet with a stream open")
	}
	a.end()
	if !a.quiet(0) || a.quiet(time.Hour) {
		t.Errorf("after the end: quiet(0) = %v, quiet(1h) = %v, want true and false", a.quiet(0), a.quiet(time.Hour))
	}
}

type uploadingStream struct {
	*fakeStream
	finished, canceled chan struct{}
	cancelOnce         sync.Once
}

func (s *uploadingStream) Read([]byte) (int, error) {
	select {
	case <-s.finished:
		return 0, io.EOF
	case <-s.canceled:
		return 0, io.ErrClosedPipe
	}
}

func (s *uploadingStream) CancelRead(quic.StreamErrorCode) {
	s.cancelOnce.Do(func() { close(s.canceled) })
}

func TestUnroutedConnectionWaitsForItsRefusals(t *testing.T) {
	listener := newFakeListener()
	server := newServer(listener, discardLogger())
	server.unroutedGrace, server.closeLinger, server.unroutedLimit = 20*time.Millisecond, 20*time.Millisecond, 400*time.Millisecond
	slow := &uploadingStream{fakeStream: newFakeStream(), finished: make(chan struct{}), canceled: make(chan struct{})}
	served := make(chan Stream, 2)
	endpoint := &retiringEndpoint{endpointFunc: func(_ context.Context, _ net.Addr, stream Stream) {
		select {
		case served <- stream:
		default:
		}
	}}
	var route fakeRoute
	route.Store(endpoint)
	serveResult := runServe(server, route.selectEndpoint)
	quiet, busy := newFakeConnection(), newFakeConnection()
	listener.accept(quiet)
	listener.accept(busy)
	quiet.accept(newFakeStream())
	busy.accept(newFakeStream())
	waitForStream(t, served)
	waitForStream(t, served)
	endpoint.retired.Store(true)
	route.Store(nil)

	quiet.streams <- acceptStreamResult{stream: slow}
	waitForStream(t, served)
	select {
	case <-slow.canceled:
		t.Error("refused upload cut off")
	case <-quiet.closed:
		t.Error("connection closed under a refused upload")
	case <-time.After(150 * time.Millisecond):
	}
	close(slow.finished)
	quiet.waitClosed(t)

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		select {
		case <-busy.closed:
			shutdownServer(t, server, serveResult)
			return
		case busy.streams <- acceptStreamResult{stream: newFakeStream()}:
		}
		if time.Now().After(deadline) {
			t.Fatal("a busy client kept its unrouted connection")
		}
	}
}
