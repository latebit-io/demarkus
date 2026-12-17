package knowledge

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptrace"
	"sync/atomic"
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
	recovering := !saved.RotatingAt.IsZero()
	if !recovering {
		saved.RotatingAt = time.Now()
		if err := s.save(ctx, store, saved); err != nil {
			return nil, fmt.Errorf("prepare Knowledge refresh: %w", err)
		}
	}
	remaining := time.Until(saved.RotatingAt.Add(rotationGrace))
	if remaining <= commitTimeout || remaining > rotationGrace {
		return nil, fmt.Errorf("refresh recovery window expired, run demarkus knowledge login %s", s.origin)
	}
	refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), min(exchangeTimeout, remaining-commitTimeout))
	defer cancel()
	next, uncertain, err := issuer.exchange(refresh, saved.Token)
	if err != nil {
		if !recovering && !uncertain {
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

func (s System) exchange(ctx context.Context, old *oauth2.Token) (*oauth2.Token, bool, error) {
	hc := httpClient()
	hc.Timeout = exchangeTimeout / 2
	ctx = context.WithValue(ctx, oauth2.HTTPClient, hc)
	var sent atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { sent.Store(true) },
	})
	source := s.oauth().TokenSource(ctx, old)
	next, err := source.Token()
	if err == nil {
		return next, false, nil
	}
	if reply, ok := errors.AsType[*oauth2.RetrieveError](err); !sent.Load() || (ok && reply.Response.StatusCode < 500) {
		return nil, false, authError(ctx, err)
	}
	first := authError(ctx, err)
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
