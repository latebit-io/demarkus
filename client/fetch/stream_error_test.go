package fetch

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/quic-go/quic-go"
)

// answerOK writes an ok response and closes the stream.
func answerOK(stream *quic.Stream) {
	_, _ = protocol.Response{Status: protocol.StatusOK, Body: "# OK\n"}.WriteTo(stream)
	_ = stream.Close()
}

// A reset stream is one request's failure: the client retries on a new stream
// over the same pooled connection instead of redialing.
func TestStreamResetKeepsPooledConnection(t *testing.T) {
	var requests atomic.Int32
	srv := serveStreams(t, nil, func(_ *quic.Conn, stream *quic.Stream) {
		if _, err := protocol.ParseRequest(stream); err != nil {
			return
		}
		if requests.Add(1) == 1 {
			stream.CancelWrite(1)
			return
		}
		answerOK(stream)
	})
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	result, err := c.Fetch(t.Context(), FetchRequest{Host: srv.Addr, Path: "/a.md"})
	if err != nil {
		t.Fatalf("fetch after a stream reset: %v", err)
	}
	if result.Response.Status != protocol.StatusOK {
		t.Fatalf("status = %q, want ok", result.Response.Status)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("server saw %d requests, want the reset one retried once", got)
	}
	if got := srv.Conns.Load(); got != 1 {
		t.Fatalf("server accepted %d connections, want the reset stream to keep the one", got)
	}
}

// A connection closed by the server is evicted: the retry dials a fresh one.
func TestConnectionCloseEvictsPooledConnection(t *testing.T) {
	var requests atomic.Int32
	srv := serveStreams(t, nil, func(conn *quic.Conn, stream *quic.Stream) {
		if _, err := protocol.ParseRequest(stream); err != nil {
			return
		}
		if requests.Add(1) == 1 {
			_ = conn.CloseWithError(0, "restarting")
			return
		}
		answerOK(stream)
	})
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	result, err := c.Fetch(t.Context(), FetchRequest{Host: srv.Addr, Path: "/a.md"})
	if err != nil {
		t.Fatalf("fetch after a connection close: %v", err)
	}
	if result.Response.Status != protocol.StatusOK {
		t.Fatalf("status = %q, want ok", result.Response.Status)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("server saw %d requests, want the lost one retried once", got)
	}
	if got := srv.Conns.Load(); got != 2 {
		t.Fatalf("server accepted %d connections, want the closed one replaced", got)
	}
}

func blankFirstConnection(t *testing.T) (srv *testServer, requests *atomic.Int32) {
	t.Helper()
	requests = new(atomic.Int32)
	var retired atomic.Pointer[quic.Conn]
	srv = serveStreams(t, nil, func(conn *quic.Conn, stream *quic.Stream) {
		if _, err := protocol.ParseRequest(stream); err != nil {
			return
		}
		requests.Add(1)
		if retired.CompareAndSwap(nil, conn) || retired.Load() == conn {
			_ = stream.Close() // close error: the client's result shows it
			return
		}
		answerOK(stream)
	})
	return srv, requests
}

func TestBlankResponseEvictsPooledConnection(t *testing.T) {
	srv, requests := blankFirstConnection(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)

	for range 2 {
		result, err := c.Fetch(t.Context(), FetchRequest{Host: srv.Addr, Path: "/a.md"})
		if err != nil || result.Response.Status != protocol.StatusOK {
			t.Fatalf("fetch = %+v, %v, want ok", result, err)
		}
	}
	if got := requests.Load(); got != 3 {
		t.Errorf("server saw %d requests, want one retry", got)
	}
	if got := srv.Conns.Load(); got != 2 {
		t.Errorf("server accepted %d connections, want 2", got)
	}
}

func TestBlankResponseLeavesAWriteUnknown(t *testing.T) {
	for i := range writeVerbs(nil, "") {
		srv, requests := blankFirstConnection(t)
		c := NewClient(Options{Insecure: true})
		t.Cleanup(c.Close)
		verb := writeVerbs(c, srv.Addr)[i]
		if err := verb.call(t.Context()); !errors.Is(err, protocol.ErrOutcomeUnknown) {
			t.Errorf("%s: error = %v, want ErrOutcomeUnknown", verb.name, err)
		}
		if got := requests.Load(); got != 1 {
			t.Errorf("%s: server saw %d copies, want 1", verb.name, got)
		}
		if err := verb.call(t.Context()); err != nil {
			t.Errorf("%s on a new connection: %v", verb.name, err)
		}
	}
}

func TestBlankWatchAcknowledgementEvictsPooledConnection(t *testing.T) {
	srv, _ := blankFirstConnection(t)
	c := NewClient(Options{Insecure: true})
	t.Cleanup(c.Close)
	if _, err := c.Watch(t.Context(), WatchRequest{Host: srv.Addr, Path: "/"}); err == nil {
		t.Fatal("watch without a cursor in its acknowledgement was accepted")
	}
	if got := srv.Conns.Load(); got != 2 {
		t.Fatalf("server accepted %d connections, want the watch to redial once", got)
	}
}

func TestResponseWithoutAStatusIsRetriedOnce(t *testing.T) {
	for name, answer := range map[string]string{"blank": "", "no status": "---\netag: e\n---\n# No status\n"} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			srv := serveStreams(t, nil, func(_ *quic.Conn, stream *quic.Stream) {
				if _, err := protocol.ParseRequest(stream); err != nil {
					return
				}
				requests.Add(1)
				_, _ = stream.Write([]byte(answer)) // write error: the client's result shows it
				_ = stream.Close()                  // close error: the client's result shows it
			})
			c := NewClient(Options{Insecure: true})
			t.Cleanup(c.Close)
			if _, err := c.Fetch(t.Context(), FetchRequest{Host: srv.Addr, Path: "/a.md"}); !errors.Is(err, errNoStatus) {
				t.Fatalf("error = %v, want errNoStatus", err)
			}
			if got := requests.Load(); got != 2 {
				t.Fatalf("server saw %d requests, want 2", got)
			}
		})
	}
}

func TestCutResponseIsRetriedNotCached(t *testing.T) {
	const whole = "# Whole document\n"
	var requests, conditional atomic.Int32
	srv := serveStreams(t, nil, func(_ *quic.Conn, stream *quic.Stream) {
		req, err := protocol.ParseRequest(stream)
		if err != nil {
			return
		}
		if req.Metadata["if-none-match"] != "" {
			conditional.Add(1)
		}
		body := whole
		if requests.Add(1) == 1 {
			body = "# Who"
		}
		// write error: the client's result shows it
		_, _ = protocol.Response{Status: protocol.StatusOK, Metadata: map[string]string{"etag": "whole"}, Body: body}.WriteTo(stream)
		if body != whole {
			time.Sleep(50 * time.Millisecond)
			stream.CancelWrite(0)
			return
		}
		_ = stream.Close() // close error: the client's result shows it
	})
	c := NewClient(Options{Insecure: true, Cache: &memoryCache{}})
	t.Cleanup(c.Close)
	got, err := c.Fetch(t.Context(), FetchRequest{Host: srv.Addr, Path: "/a.md"})
	if err != nil || got.Response.Body != whole {
		t.Fatalf("fetch = %+v, %v, want the whole document", got, err)
	}
	if requests.Load() != 2 || conditional.Load() != 0 {
		t.Fatalf("requests = %d, conditional = %d, want 2 and 0", requests.Load(), conditional.Load())
	}
}
