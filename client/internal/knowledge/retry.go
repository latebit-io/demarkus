package knowledge

import (
	"net/http"
	"strconv"
	"time"
)

type retryTransport struct{ base http.RoundTripper }

func (t retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for {
		resp, err := t.base.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusTooManyRequests || req.Method != http.MethodPost || req.GetBody == nil {
			return resp, nil
		}
		delay, ok := retryDelay(resp.Header.Get("Retry-After"))
		if !ok {
			return resp, nil
		}
		if deadline, ok := req.Context().Deadline(); ok && time.Until(deadline) <= delay {
			return resp, nil
		}
		if err := resp.Body.Close(); err != nil {
			return nil, err
		}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(delay):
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
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return max(time.Second, time.Duration(seconds)*time.Second), true
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	return max(time.Second, time.Until(when)), true
}
