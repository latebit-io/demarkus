package worldruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/latebit-io/demarkus/server/internal/handler"
	"github.com/latebit-io/demarkus/server/internal/quicserve"
	"github.com/latebit-io/demarkus/server/internal/ratelimit"
)

const smallRequest = 8 << 10

type uploadGate struct {
	world   *semaphore.Weighted
	perPeer int64
	mu      sync.Mutex
	peers   map[string]*uploadPeer
}

type uploadPeer struct {
	permits *semaphore.Weighted
	users   int
}

func newUploadGate(limit int) *uploadGate {
	world := max(2, limit)
	return &uploadGate{
		world:   semaphore.NewWeighted(int64(world)),
		perPeer: int64(max(1, world/4)),
		peers:   make(map[string]*uploadPeer),
	}
}

func (g *uploadGate) acquire(ctx context.Context, ip string) (release func(), err error) {
	peer := g.join(ip)
	if err := peer.permits.Acquire(ctx, 1); err != nil {
		g.leave(ip, peer)
		return nil, err
	}
	if err := g.world.Acquire(ctx, 1); err != nil {
		peer.permits.Release(1)
		g.leave(ip, peer)
		return nil, err
	}
	return func() {
		g.world.Release(1)
		peer.permits.Release(1)
		g.leave(ip, peer)
	}, nil
}

func (g *uploadGate) join(ip string) *uploadPeer {
	g.mu.Lock()
	defer g.mu.Unlock()
	peer, ok := g.peers[ip]
	if !ok {
		peer = &uploadPeer{permits: semaphore.NewWeighted(g.perPeer)}
		g.peers[ip] = peer
	}
	peer.users++
	return peer
}

func (g *uploadGate) leave(ip string, peer *uploadPeer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	peer.users--
	if peer.users > 0 {
		return
	}
	delete(g.peers, ip)
	if len(g.peers) == 0 {
		g.peers = make(map[string]*uploadPeer)
	}
}

type requestStream struct {
	quicserve.Stream
	answer   boundedWriter
	idle     bool
	deadline time.Time
	read     int
	arm      func() time.Time
	permit   func(deadline time.Time) (release func(), err error)
	release  func()
}

func (r *Runtime) incoming(ctx context.Context, remote net.Addr, stream quicserve.Stream, logger *slog.Logger) *requestStream {
	request := &requestStream{
		Stream: stream,
		answer: boundedWriter{stream: stream, budget: r.budget()},
		idle:   r.requestTimeout == 0,
		arm: func() time.Time {
			deadline := time.Now().Add(r.budget())
			if err := stream.SetReadDeadline(deadline); err != nil {
				logger.Debug("setting stream read deadline", "error", err)
			}
			return deadline
		},
		permit: func(deadline time.Time) (func(), error) {
			if r.uploads == nil {
				return func() {}, nil
			}
			waitCtx, cancel := context.WithDeadline(ctx, deadline)
			defer cancel()
			release, err := r.uploads.acquire(waitCtx, ratelimit.ClientKey(ratelimit.ExtractIP(remote)))
			if err != nil {
				r.logConcurrencyRefusal(remote, logger, err)
				return nil, fmt.Errorf("%w: %w", handler.ErrBusy, err)
			}
			return release, nil
		},
	}
	request.deadline = request.arm()
	return request
}

func (s *requestStream) Write(p []byte) (int, error) {
	s.done()
	return s.answer.Write(p)
}

func (s *requestStream) Read(p []byte) (int, error) {
	if s.idle {
		s.deadline = s.arm()
	}
	if s.release == nil {
		if s.read < smallRequest {
			p = p[:min(len(p), smallRequest-s.read)]
		} else {
			release, err := s.permit(s.deadline)
			if err != nil {
				return 0, err
			}
			s.release = release
			s.deadline = s.arm()
		}
	}
	n, err := s.Stream.Read(p)
	s.read += n
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %w", handler.ErrUnread, err)
	}
	return n, err
}

func (s *requestStream) done() {
	if s.release != nil {
		s.release()
		s.release = nil
	}
}
