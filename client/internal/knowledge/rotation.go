package knowledge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/latebit-io/demarkus/client/internal/tokens"
	"golang.org/x/oauth2"
)

const (
	rotationGrace   = time.Minute
	exchangeTimeout = rotationGrace / 2
	commitTimeout   = rotationGrace / 6
)

func (s System) rotate(ctx context.Context, store *tokens.Store, saved session) (*oauth2.Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	issuer, err := parseOrigin(saved.Issuer)
	if err != nil {
		return nil, err
	}
	if saved.Token.RefreshToken == "" {
		return nil, fmt.Errorf("session expired, run demarkus knowledge login %s", s.origin)
	}
	if err := store.CheckWritable(ctx); err != nil {
		return nil, fmt.Errorf("prepare Knowledge refresh: %w", err)
	}
	recovering := !saved.RotatingAt.IsZero()
	remaining := rotationGrace
	if recovering {
		remaining = time.Until(saved.RotatingAt.Add(rotationGrace))
		if remaining <= commitTimeout || remaining > rotationGrace {
			return nil, fmt.Errorf("refresh recovery window expired, run demarkus knowledge login %s", s.origin)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), min(exchangeTimeout, remaining-commitTimeout))
	defer cancel()
	next, uncertain, err := issuer.exchange(refresh, saved.Token, func(write context.Context) error {
		if saved.RotatingAt.IsZero() {
			saved.RotatingAt = time.Now()
		}
		return s.save(write, store, saved)
	})
	if err != nil {
		if !recovering && !uncertain && !s.saved(store).RotatingAt.IsZero() {
			saved.RotatingAt = time.Time{}
			err = errors.Join(err, s.commitRotation(ctx, store, saved))
		}
		return nil, fmt.Errorf("%w, run demarkus knowledge login %s", err, s.origin)
	}
	saved.Token, saved.RotatingAt = next, time.Time{}
	if err := s.commitRotation(ctx, store, saved); err != nil {
		return nil, fmt.Errorf("save refreshed session: %w, run demarkus knowledge login %s", err, s.origin)
	}
	return next, nil
}

type refreshBody struct {
	io.ReadCloser
	begin func() error
}

func (b refreshBody) Read(p []byte) (int, error) {
	if err := b.begin(); err != nil {
		return 0, err
	}
	return b.ReadCloser.Read(p)
}

type refreshTransport struct {
	base    http.RoundTripper
	prepare func(context.Context) error
	once    sync.Once
	started bool
	err     error
}

func (t *refreshTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.GetBody = nil
	r.Body = refreshBody{req.Body, func() error {
		t.once.Do(func() {
			t.started = true
			t.err = t.prepare(req.Context())
		})
		return t.err
	}}
	defer t.once.Do(func() { t.err = context.Canceled })
	return t.base.RoundTrip(r)
}

func (s System) exchange(ctx context.Context, old *oauth2.Token, prepare func(context.Context) error) (*oauth2.Token, bool, error) {
	transport := &refreshTransport{base: http.DefaultTransport, prepare: prepare}
	hc := httpClient()
	hc.Transport = transport
	hc.Timeout = exchangeTimeout / 2
	ctx = context.WithValue(ctx, oauth2.HTTPClient, hc)
	source := s.oauth().TokenSource(ctx, old)
	next, err := source.Token()
	if transport.started && transport.err != nil {
		return nil, false, fmt.Errorf("prepare Knowledge refresh: %w", transport.err)
	}
	if err == nil {
		return next, false, nil
	}
	if reply, ok := errors.AsType[*oauth2.RetrieveError](err); !transport.started || (ok && reply.Response.StatusCode < 500) {
		return nil, false, authError(ctx, err)
	}
	first := authError(ctx, err)
	if err := prepare(ctx); err != nil {
		return nil, true, errors.Join(first, fmt.Errorf("prepare Knowledge refresh: %w", err))
	}
	next, err = source.Token()
	if err != nil {
		return nil, true, errors.Join(first, authError(ctx, err))
	}
	return next, false, nil
}

func (s System) commitRotation(ctx context.Context, store *tokens.Store, saved session) error {
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	for delay := 250 * time.Millisecond; ; delay = min(2*delay, 2*time.Second) {
		err := s.save(commit, store, saved)
		if err == nil {
			return nil
		}
		select {
		case <-commit.Done():
			return errors.Join(commit.Err(), err)
		case <-time.After(delay):
		}
	}
}
