package knowledge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
)

type retryTransport struct {
	base    http.RoundTripper
	retryAt *atomic.Pointer[time.Time]
}

func (t *retryTransport) wait(ctx context.Context) error {
	if err := fetch.ResponseBudgetError(ctx); err != nil {
		return err
	}
	until := t.retryAt.Load()
	if until == nil || !time.Now().Before(*until) {
		return ctx.Err()
	}
	if deadline, ok := ctx.Deadline(); ok && !deadline.After(*until) {
		return fmt.Errorf("HTTP 429 Too Many Requests, retry after %s", until.UTC().Format(http.TimeFormat))
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(*until)):
		return nil
	}
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for {
		if err := t.wait(req.Context()); err != nil {
			if req.Body != nil {
				err = errors.Join(err, req.Body.Close())
			}
			return nil, err
		}
		resp, err := t.base.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		resp.Body = fetch.BudgetResponseBody(req.Context(), resp.Body)
		if resp.StatusCode != http.StatusTooManyRequests || req.Method != http.MethodPost || req.GetBody == nil {
			return resp, nil
		}
		delay, ok := retryDelay(resp.Header.Get("Retry-After"))
		if !ok {
			return resp, nil
		}
		until := time.Now().Add(delay)
		t.retryAt.Store(&until)
		_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if err := errors.Join(readErr, resp.Body.Close()); err != nil {
			return nil, err
		}
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		req = req.Clone(req.Context())
		req.Body = body
	}
}

func retryDelay(value string) (time.Duration, bool) {
	var delay time.Duration
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		delay = time.Duration(seconds) * time.Second
	} else {
		when, err := http.ParseTime(value)
		if err != nil {
			return 0, false
		}
		delay = time.Until(when)
	}
	return min(time.Minute, max(time.Second, delay)), true
}
