package fetch

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/qlogwriter"
)

type acquired struct {
	conn *quic.Conn
	err  error
}

func acquireAsync(ctx context.Context, c *Client, host string) <-chan acquired {
	got := make(chan acquired, 1)
	go func() {
		conn, err := c.acquire(ctx, host)
		got <- acquired{conn, err}
	}()
	return got
}

func waitForWaiters(t *testing.T, c *Client, host string, want int) (d *sharedDial) {
	t.Helper()
	waitFor(t, "callers to share the dial", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		running := c.dials[host]
		if len(running) == 0 {
			return false
		}
		d = running[len(running)-1]
		return d.waiters == want
	})
	return d
}

func canceled(c *Client, d *sharedDial) *atomic.Bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var called atomic.Bool
	cancel := d.cancel
	d.cancel = func() {
		called.Store(true)
		cancel()
	}
	return &called
}

func result(t *testing.T, got <-chan acquired) acquired {
	t.Helper()
	select {
	case a := <-got:
		return a
	case <-time.After(5 * time.Second):
		t.Fatal("acquire never returned")
		return acquired{}
	}
}

func heldServer(t *testing.T) (srv *testServer, handshake chan string) {
	t.Helper()
	handshake = make(chan string)
	closed := make(chan struct{})
	t.Cleanup(func() { close(closed) })
	srv = serveStreams(t, handshake, func(_ *quic.Conn, stream *quic.Stream) {
		if _, err := protocol.ParseRequest(stream); err != nil {
			return
		}
		if _, err := (protocol.Response{Status: protocol.StatusOK}).WriteTo(stream); err != nil {
			t.Errorf("answer: %v", err)
		}
		if err := stream.Close(); err != nil {
			t.Errorf("close stream: %v", err)
		}
	})
	t.Cleanup(func() {
		go func() {
			for {
				select {
				case <-handshake:
				case <-closed:
					return
				}
			}
		}()
	})
	return srv, handshake
}

func silentServer(t *testing.T) (addr string) {
	t.Helper()
	sock, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sock.Close(); err != nil {
			t.Errorf("close silent server: %v", err)
		}
	})
	return sock.LocalAddr().String()
}

func countDials(c *Client) *atomic.Int32 {
	var dials atomic.Int32
	c.quicConf.Tracer = func(context.Context, bool, quic.ConnectionID) qlogwriter.Trace {
		dials.Add(1)
		return nil
	}
	return &dials
}

func losingFirst(t *testing.T, target string) (addr string) {
	t.Helper()
	to, err := net.ResolveUDPAddr("udp", target)
	if err != nil {
		t.Fatal(err)
	}
	front, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	backs := make(map[string]*net.UDPConn)
	wg.Go(func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := front.ReadFrom(buf)
			if err != nil {
				break
			}
			back, known := backs[from.String()]
			if !known {
				if len(backs) > 0 {
					if back, err = net.DialUDP("udp", nil, to); err != nil {
						t.Errorf("relay: %v", err)
						break
					}
					wg.Go(func() { relayBack(front, back, from) })
				}
				backs[from.String()] = back
			}
			if back != nil {
				if _, err := back.Write(buf[:n]); err != nil {
					t.Logf("relay lost a packet: %v", err)
				}
			}
		}
		for _, back := range backs {
			if back != nil {
				if err := back.Close(); err != nil {
					t.Errorf("close relay: %v", err)
				}
			}
		}
	})
	t.Cleanup(func() {
		if err := front.Close(); err != nil {
			t.Errorf("close relay: %v", err)
		}
		wg.Wait()
	})
	return front.LocalAddr().String()
}

func relayBack(front net.PacketConn, back *net.UDPConn, to net.Addr) {
	buf := make([]byte, 4096)
	for {
		n, err := back.Read(buf)
		if err != nil {
			return
		}
		if _, err := front.WriteTo(buf[:n], to); err != nil {
			return
		}
	}
}

func TestConcurrentCallersShareOneDial(t *testing.T) {
	srv, handshake := heldServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	const callers = 8
	waiting := make([]<-chan acquired, callers)
	for i := range waiting {
		waiting[i] = acquireAsync(t.Context(), c, srv.Addr)
	}
	waitForWaiters(t, c, srv.Addr, callers)
	<-handshake

	var shared *quic.Conn
	for _, got := range waiting {
		a := result(t, got)
		if a.err != nil {
			t.Fatalf("acquire: %v", a.err)
		}
		if shared == nil {
			shared = a.conn
		}
		if a.conn != shared {
			t.Fatal("callers hold different connections")
		}
	}
	for held := callers; held > 0; held-- {
		if _, parked, inflight := c.pooled(); parked != 0 || inflight != 1 {
			t.Fatalf("with %d users: %d parked, %d in flight", held, parked, inflight)
		}
		c.release(srv.Addr, shared)
	}
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("after release: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
	waitFor(t, "the server to accept", func() bool { return srv.Conns.Load() > 0 })
	if got := srv.Conns.Load(); got != 1 {
		t.Errorf("server accepted %d connections, want 1", got)
	}
}

func TestConcurrentFetchesShareOneConnection(t *testing.T) {
	srv, handshake := heldServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	const callers = 5
	failed := make(chan error, callers)
	for range callers {
		go func() {
			_, err := c.Fetch(t.Context(), FetchRequest{Host: srv.Addr, Path: "/a.md"})
			failed <- err
		}()
	}
	waitForWaiters(t, c, srv.Addr, callers)
	<-handshake
	for range callers {
		if err := <-failed; err != nil {
			t.Errorf("fetch: %v", err)
		}
	}
	if got := srv.Conns.Load(); got != 1 {
		t.Errorf("server accepted %d connections, want 1", got)
	}
}

func TestAStuckDialHoldsNobodyBack(t *testing.T) {
	addr := losingFirst(t, okServer(t))
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	start := time.Now()
	first := acquireAsync(t.Context(), c, addr)
	stuck := canceled(c, waitForWaiters(t, c, addr, 1))
	second := acquireAsync(t.Context(), c, addr)
	a, b := result(t, first), result(t, second)
	if a.err != nil || b.err != nil {
		t.Fatalf("first %v, second %v", a.err, b.err)
	}
	if a.conn != b.conn {
		t.Error("the stuck caller did not take the connection that opened")
	}
	if !stuck.Load() {
		t.Error("the stuck dial was left running")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("callers waited %v behind a stuck dial", took)
	}
	c.release(addr, a.conn)
	if _, parked, inflight := c.pooled(); parked != 0 || inflight != 1 {
		t.Errorf("one user left: %d parked, %d in flight", parked, inflight)
	}
	c.release(addr, b.conn)
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("after release: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestALoneOverdueCallerKeepsTheOlderDialRunning(t *testing.T) {
	srv, handshake := heldServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	ctx, cancel := context.WithCancel(t.Context())
	first := acquireAsync(ctx, c, srv.Addr)
	older := waitForWaiters(t, c, srv.Addr, 1)
	stopped := canceled(c, older)
	second := acquireAsync(t.Context(), c, srv.Addr)
	waitForWaiters(t, c, srv.Addr, 2)
	cancel()
	if a := result(t, first); !errors.Is(a.err, context.Canceled) {
		t.Fatalf("canceled caller got %v", a.err)
	}
	waitFor(t, "the remaining caller to start a second dial", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.dials[srv.Addr]) == 2
	})
	if stopped.Load() {
		t.Error("the older dial was canceled while its host was still wanted")
	}
	<-handshake
	a := result(t, second)
	if a.err != nil {
		t.Fatalf("remaining caller: %v", a.err)
	}
	c.release(srv.Addr, a.conn)
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("after release: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestAFailureStopsDialsNobodyWaitsFor(t *testing.T) {
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)
	unwaited := &sharedDial{done: make(chan struct{}), cancel: func() {}}
	failing := &sharedDial{done: make(chan struct{}), cancel: func() {}, waiters: 1}
	stopped := canceled(c, unwaited)
	c.dials["world"] = []*sharedDial{unwaited, failing}
	c.finishDial("world", failing, nil, errors.New("refused"))
	if !stopped.Load() || len(c.dials) != 0 {
		t.Errorf("unwaited dial stopped: %v, %d hosts still dialing", stopped.Load(), len(c.dials))
	}
}

func TestADialFinishingAsItsCallerMovesOnCountsOnce(t *testing.T) {
	srv, handshake := heldServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	first := acquireAsync(t.Context(), c, srv.Addr)
	waitForWaiters(t, c, srv.Addr, 1)
	second := acquireAsync(t.Context(), c, srv.Addr)
	waitForWaiters(t, c, srv.Addr, 2)
	c.mu.Lock()
	<-handshake
	time.Sleep(shareWait + 50*time.Millisecond)
	c.mu.Unlock()
	a, b := result(t, first), result(t, second)
	if a.err != nil || b.err != nil || a.conn != b.conn {
		t.Fatalf("first %v, second %v, shared %v", a.err, b.err, a.conn == b.conn)
	}
	c.release(srv.Addr, a.conn)
	c.release(srv.Addr, b.conn)
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("after release: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestOnlyAYoungDialIsJoined(t *testing.T) {
	addr := silentServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)
	join := func() *sharedDial {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.joinDialLocked(t.Context(), addr)
	}

	first := join()
	first.started = time.Now().Add(-shareWait)
	second := join()
	if second == first {
		t.Fatal("joined a dial past the share window")
	}
	if third := join(); third != second || second.waiters != 2 {
		t.Error("the newest dial is not the one shared")
	}
}

func TestACallerNeverFailsOnAnOlderDialAlone(t *testing.T) {
	addr := silentServer(t)
	const dialTimeout = 200 * time.Millisecond
	c := NewClient(Options{Insecure: true, DialTimeout: dialTimeout})
	dials := countDials(c)
	t.Cleanup(c.Close)

	first := acquireAsync(t.Context(), c, addr)
	waitForWaiters(t, c, addr, 1)
	time.Sleep(dialTimeout / 2)
	arrived := time.Now()
	if _, err := c.acquire(t.Context(), addr); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("late caller got %v", err)
	}
	if took := time.Since(arrived); took < dialTimeout {
		t.Errorf("late caller gave up after %v of a %v dial timeout", took, dialTimeout)
	}
	if a := result(t, first); !errors.Is(a.err, context.DeadlineExceeded) {
		t.Errorf("first caller got %v", a.err)
	}
	if got := dials.Load(); got != 2 {
		t.Errorf("%d dials, want 2", got)
	}
}

func TestCloseFailsPendingAndLaterCalls(t *testing.T) {
	addr := silentServer(t)
	c := NewClient(Options{Insecure: true})
	pending := acquireAsync(t.Context(), c, addr)
	d := waitForWaiters(t, c, addr, 1)
	c.Close()
	if a := result(t, pending); !errors.Is(a.err, errClientClosed) || isRetryable(a.err) {
		t.Errorf("pending caller got %v", a.err)
	}
	if _, err := c.Fetch(t.Context(), FetchRequest{Host: addr, Path: "/a.md"}); !errors.Is(err, errClientClosed) {
		t.Errorf("fetch after close: %v", err)
	}
	conn, err := c.dial(t.Context(), okServer(t))
	if err != nil {
		t.Fatal(err)
	}
	c.finishDial(addr, d, conn, nil)
	if conn.Context().Err() == nil {
		t.Error("a dial that finished after Close left its connection open")
	}
	if conns, parked, inflight := c.pooled(); conns+parked+inflight != 0 {
		t.Errorf("closed client holds %d connections, %d parked, %d in flight", conns, parked, inflight)
	}
	c.Close()
}

func TestWatchEndsWhenItsClientCloses(t *testing.T) {
	f, srv, c := startFeed(t)
	w, err := c.Watch(t.Context(), WatchRequest{Host: srv.Addr, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	waitSubscribes(t, f, 1)
	c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := w.Next(ctx); !errors.Is(err, errClientClosed) {
		t.Errorf("watch ended with %v", err)
	}
}

func TestFirstCallerLeavingKeepsTheDialForOthers(t *testing.T) {
	srv, handshake := heldServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	left := errors.New("caller left")
	ctx, cancel := context.WithCancelCause(t.Context())
	first := acquireAsync(ctx, c, srv.Addr)
	waitForWaiters(t, c, srv.Addr, 1)
	second := acquireAsync(t.Context(), c, srv.Addr)
	waitForWaiters(t, c, srv.Addr, 2)

	cancel(left)
	if a := result(t, first); !errors.Is(a.err, left) {
		t.Fatalf("canceled caller got %v", a.err)
	}
	<-handshake
	a := result(t, second)
	if a.err != nil {
		t.Fatalf("remaining caller: %v", a.err)
	}
	c.release(srv.Addr, a.conn)
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("after release: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestLastCallerLeavingStopsTheDial(t *testing.T) {
	addr := silentServer(t)
	c := NewClient(Options{Insecure: true, DialTimeout: time.Minute})
	t.Cleanup(c.Close)

	ctx, cancel := context.WithCancel(t.Context())
	waiting := []<-chan acquired{acquireAsync(ctx, c, addr), acquireAsync(ctx, c, addr)}
	abandoned := waitForWaiters(t, c, addr, 2)
	stopped := canceled(c, abandoned)
	cancel()
	for _, got := range waiting {
		if a := result(t, got); !errors.Is(a.err, context.Canceled) {
			t.Fatalf("canceled caller got %v", a.err)
		}
	}
	c.mu.Lock()
	if len(c.dials) != 0 {
		t.Errorf("%d dials left behind", len(c.dials))
	}
	c.mu.Unlock()
	if !stopped.Load() {
		t.Error("the dial outlived its callers")
	}

	again, stop := context.WithCancel(t.Context())
	retried := acquireAsync(again, c, addr)
	if waitForWaiters(t, c, addr, 1) == abandoned {
		t.Error("a new caller joined the abandoned dial")
	}
	stop()
	if a := result(t, retried); !errors.Is(a.err, context.Canceled) {
		t.Errorf("new caller got %v", a.err)
	}
	brief, expire := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer expire()
	if _, err := c.acquire(brief, addr); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("caller deadline: %v", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.dials) != 0 {
		t.Errorf("%d dials left behind", len(c.dials))
	}
}

func TestCallersShareAFailedDial(t *testing.T) {
	addr := silentServer(t)
	c := NewClient(Options{
		Insecure:    true,
		DialTimeout: 600 * time.Millisecond,
		Endpoints:   map[string]Endpoint{"world:6309": {DialAddress: addr}},
	})
	dials := countDials(c)
	t.Cleanup(c.Close)

	waiting := make([]<-chan acquired, 6)
	for i := range waiting {
		waiting[i] = acquireAsync(t.Context(), c, "world:6309")
	}
	for _, got := range waiting {
		a := result(t, got)
		if !errors.Is(a.err, context.DeadlineExceeded) || !isConnectionError(a.err) ||
			!strings.HasPrefix(a.err.Error(), "dial world:6309 via "+addr+": ") {
			t.Errorf("shared failure reads %v", a.err)
		}
	}
	if got := dials.Load(); got > 2 {
		t.Errorf("%d dials for one shared failure", got)
	}
}

func TestLeavingAFinishedDialGivesItsConnectionBack(t *testing.T) {
	addr := okServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	c.mu.Lock()
	d := c.joinDialLocked(t.Context(), addr)
	c.joinDialLocked(t.Context(), addr)
	c.mu.Unlock()
	<-d.done
	if d.err != nil {
		t.Fatal(d.err)
	}
	c.abandonDial(addr, d)
	if _, parked, inflight := c.pooled(); parked != 0 || inflight != 1 {
		t.Errorf("one user left: %d parked, %d in flight", parked, inflight)
	}
	c.abandonDial(addr, d)
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("no users left: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestAConnectionNobodyWaitsForIsClosed(t *testing.T) {
	addr := okServer(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	conn, err := c.dial(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	c.finishDial(addr, &sharedDial{}, conn, nil)
	if conn.Context().Err() == nil {
		t.Error("an abandoned dial left its connection open")
	}
	if conns, parked, inflight := c.pooled(); conns+parked+inflight != 0 {
		t.Errorf("abandoned dial pooled: %d, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestADeadPooledConnectionIsReplaced(t *testing.T) {
	addr := startTestServer(t, func(protocol.Request) protocol.Response {
		return protocol.Response{Status: protocol.StatusOK}
	})
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	dead, err := c.acquire(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	c.release(addr, dead)
	c.closeConn(dead)
	fresh, err := c.acquire(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	if fresh == dead {
		t.Error("a dead connection was handed out")
	}
	c.release(addr, fresh)
	if conns, parked, inflight := c.pooled(); conns != 1 || parked != 1 || inflight != 0 {
		t.Errorf("after replacing: %d pooled, %d parked, %d in flight", conns, parked, inflight)
	}
}

func TestAReusedConnectionIsNotIdle(t *testing.T) {
	addr := okServer(t)
	c := NewClient(Options{Insecure: true, IdleTimeout: 100 * time.Millisecond})
	t.Cleanup(c.Close)

	first, err := c.acquire(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	c.release(addr, first)
	again, err := c.acquire(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.release(addr, again)
	if _, parked, inflight := c.pooled(); again == first && (parked != 0 || inflight != 1) {
		t.Errorf("a reused connection: %d parked, %d in flight", parked, inflight)
	}
	select {
	case <-again.Context().Done():
		t.Error("a connection in use was closed as idle")
	case <-time.After(300 * time.Millisecond):
	}
}
