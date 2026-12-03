package fetch

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
)

// pipeFeed serves each dialed stream from a script over net.Pipe, the shape
// of an in-process watch. Every stream but the last hangs up after its script.
type pipeFeed struct {
	t        *testing.T
	mu       sync.Mutex
	sinces   []string
	scripts  [][]protocol.WatchBlock
	released chan error // why each stream the client released ended
}

func (f *pipeFeed) dial(_ context.Context, req protocol.Request) (WatchStream, error) {
	f.mu.Lock()
	n := len(f.sinces)
	f.sinces = append(f.sinces, req.Metadata["since"])
	f.mu.Unlock()
	if n >= len(f.scripts) {
		return nil, errors.New("no more streams scripted")
	}
	client, server := net.Pipe()
	go func() {
		for _, block := range f.scripts[n] {
			if _, err := block.WriteTo(server); err != nil {
				return
			}
		}
		if n < len(f.scripts)-1 {
			if err := server.Close(); err != nil {
				f.t.Errorf("hang up: %v", err)
			}
		}
		// Hold the stream open until the client end closes it.
		if _, err := io.Copy(io.Discard, server); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			f.t.Errorf("drain: %v", err)
		}
	}()
	return releaseProbe{Conn: client, t: f.t, released: f.released}, nil
}

// releaseProbe is a conn stream that reports why each stream was released.
type releaseProbe struct {
	net.Conn
	t        *testing.T
	released chan<- error
}

func (s releaseProbe) Abort() {
	if err := s.Close(); err != nil {
		s.t.Errorf("close pipe: %v", err)
	}
}

func (s releaseProbe) Release(err error) {
	s.Abort()
	s.released <- err
}

func (f *pipeFeed) since(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sinces[i]
}

func TestNewWatchOverAConnReopensFromItsCursor(t *testing.T) {
	at := func(seq uint64) protocol.Cursor { return protocol.Cursor{Epoch: "e1", Seq: seq} }
	event := func(seq uint64, path string) protocol.WatchBlock {
		return (&protocol.WatchEvent{Cursor: at(seq), Path: path, Version: 1, Op: protocol.OpPublish}).Block()
	}
	f := &pipeFeed{t: t, released: make(chan error, 2), scripts: [][]protocol.WatchBlock{
		{protocol.WatchControl(protocol.StatusOK, at(1)), event(2, "/a.md")},
		{protocol.WatchControl(protocol.StatusOK, at(2)), event(3, "/b.md")},
	}}
	w, err := NewWatch(context.Background(), f.dial, WatchRequest{Path: "/"}, 2*time.Second)
	if err != nil {
		t.Fatalf("NewWatch: %v", err)
	}
	expectEvent(t, w, "/a.md")
	expectEvent(t, w, "/b.md")
	if got, want := f.since(1), at(2).String(); got != want {
		t.Errorf("reopen since = %q, want %q", got, want)
	}
	if got := w.Cursor(); got != at(3) {
		t.Errorf("cursor = %v, want %v", got, at(3))
	}
	w.Close()
	// The cut stream is released with its read error, so a dead connection
	// could be evicted; the one Close ended is released clean.
	for i, cut := range []bool{true, false} {
		select {
		case got := <-f.released:
			if (got != nil) != cut {
				t.Errorf("stream %d released with %v, want an error %v", i, got, cut)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("stream %d was not released", i)
		}
	}
}

// closeAtTop is a stream whose second SetReadDeadline, the loop top after
// the first event, waits until Close's abort has landed.
type closeAtTop struct {
	releaseProbe
	calls   int
	aborted chan struct{}
}

func (s *closeAtTop) SetReadDeadline(t time.Time) error {
	s.calls++
	if s.calls == 2 {
		<-s.aborted
	}
	return s.Conn.SetReadDeadline(t)
}

// Release's Abort is releaseProbe's, so aborted closes once.
func (s *closeAtTop) Abort() {
	s.releaseProbe.Abort()
	close(s.aborted)
}

// A Close that lands between two reads must release the stream clean: the
// deadline the loop sets next fails on the aborted stream, which is not a cut.
func TestWatchCloseBetweenReadsReleasesClean(t *testing.T) {
	at := protocol.Cursor{Epoch: "e1", Seq: 1}
	f := &pipeFeed{t: t, released: make(chan error, 1), scripts: [][]protocol.WatchBlock{{
		protocol.WatchControl(protocol.StatusOK, at),
		(&protocol.WatchEvent{Cursor: protocol.Cursor{Epoch: "e1", Seq: 2}, Path: "/a.md", Version: 1, Op: protocol.OpPublish}).Block(),
	}}}
	s := &closeAtTop{aborted: make(chan struct{})}
	dial := func(ctx context.Context, req protocol.Request) (WatchStream, error) {
		stream, err := f.dial(ctx, req)
		if err != nil {
			return nil, err
		}
		s.releaseProbe = stream.(releaseProbe)
		return s, nil
	}
	w, err := NewWatch(context.Background(), dial, WatchRequest{Path: "/"}, 2*time.Second)
	if err != nil {
		t.Fatalf("NewWatch: %v", err)
	}
	expectEvent(t, w, "/a.md")
	w.Close()
	if got := <-f.released; got != nil {
		t.Errorf("stream released with %v after Close, want clean", got)
	}
}

// ackThenClose serves one watch over net.Pipe that ends right after its
// acknowledgement.
func ackThenClose(dials *atomic.Int32) func(context.Context, protocol.Request) (net.Conn, error) {
	return func(context.Context, protocol.Request) (net.Conn, error) {
		dials.Add(1)
		client, server := net.Pipe()
		go func() {
			if _, err := protocol.WatchControl(protocol.StatusOK, protocol.Cursor{Epoch: "e", Seq: 1}).WriteTo(server); err != nil {
				return
			}
			server.Close() //nolint:errcheck,gosec // ends the stream either way
		}()
		return client, nil
	}
}

// The handshake timeout reaches a dial that waits on its context.
func TestConnDialerOpenEndsWithTheHandshake(t *testing.T) {
	stuck := ConnDialer(func(ctx context.Context, _ protocol.Request) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	opened := make(chan error, 1)
	go func() {
		_, err := NewWatch(t.Context(), stuck, WatchRequest{Path: "/"}, 50*time.Millisecond)
		opened <- err
	}()
	select {
	case err := <-opened:
		if err == nil {
			t.Fatal("a stuck dial opened a watch")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the open outlived its handshake timeout")
	}
}

// A server that ends every stream right after its acknowledgement gets
// reopens backing off, never a tight loop.
func TestWatchBacksOffStreamsThatEndEmpty(t *testing.T) {
	var dials atomic.Int32
	w, err := NewWatch(t.Context(), ConnDialer(ackThenClose(&dials)), WatchRequest{Path: "/"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	time.Sleep(400 * time.Millisecond)
	if n := dials.Load(); n < 2 || n > 4 {
		t.Fatalf("dialed %d times in 400 ms, want a reopen backing off from 100 ms", n)
	}
}

// A block that reads as no event but names a cursor is passed, not resent
// for ever: the consumer gets a resync there and the stream goes on.
func TestWatchPassesAMalformedEventThatNamesACursor(t *testing.T) {
	at := func(seq uint64) protocol.Cursor { return protocol.Cursor{Epoch: "e1", Seq: seq} }
	bad := protocol.WatchBlock{Metadata: map[string]string{"cursor": at(2).String(), "path": "no-slash.md", "version": "1", "op": protocol.OpPublish}}
	f := &pipeFeed{t: t, released: make(chan error, 1), scripts: [][]protocol.WatchBlock{{
		protocol.WatchControl(protocol.StatusOK, at(1)), bad,
		(&protocol.WatchEvent{Cursor: at(3), Path: "/b.md", Version: 1, Op: protocol.OpPublish}).Block(),
	}}}
	w, err := NewWatch(context.Background(), f.dial, WatchRequest{Path: "/"}, 2*time.Second)
	if err != nil {
		t.Fatalf("NewWatch: %v", err)
	}
	defer w.Close()
	if n := nextNotice(t, w); !n.Resync || n.Event.Cursor != at(2) {
		t.Fatalf("notice = %+v, want a resync at %v", n, at(2))
	}
	expectEvent(t, w, "/b.md")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sinces) != 1 {
		t.Errorf("subscribes = %v, want the one stream to carry on", f.sinces)
	}
}

// A block that names no cursor cannot be passed: the watch reopens at a
// growing pause and ends with the cause once the same block keeps coming.
func TestWatchEndsOnABlockItCannotPass(t *testing.T) {
	ack := protocol.WatchControl(protocol.StatusOK, protocol.Cursor{Epoch: "e1", Seq: 1})
	bad := protocol.WatchBlock{Metadata: map[string]string{"cursor": "nowhere", "path": "/a.md", "version": "1", "op": protocol.OpPublish}}
	f := &pipeFeed{t: t, released: make(chan error, 2*maxUnreadable)}
	for range 2 * maxUnreadable {
		f.scripts = append(f.scripts, []protocol.WatchBlock{ack, bad})
	}
	start := time.Now()
	w, err := NewWatch(context.Background(), f.dial, WatchRequest{Path: "/"}, 2*time.Second)
	if err != nil {
		t.Fatalf("NewWatch: %v", err)
	}
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := w.Next(ctx); !errors.Is(err, protocol.ErrMalformedWatchBlock) {
		t.Fatalf("Next = %v, want the malformed block to end the watch", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sinces) != maxUnreadable {
		t.Errorf("%d streams opened, want %d before giving up", len(f.sinces), maxUnreadable)
	}
	// Pauses of 100, 200, 400 and 800 ms lie between the five streams.
	if took := time.Since(start); took < time.Second {
		t.Errorf("gave up after %v: the reopens were not paced", took)
	}
}
