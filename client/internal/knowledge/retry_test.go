package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type throttleOnce struct {
	mu       sync.Mutex
	attempts []time.Time
}

func (p *throttleOnce) reject(w http.ResponseWriter) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.attempts = append(p.attempts, time.Now())
	if len(p.attempts) != 1 {
		return false
	}
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusTooManyRequests)
	return true
}

func (p *throttleOnce) check(t *testing.T, name string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.attempts) != 2 {
		t.Errorf("%s made %d attempts, want 2", name, len(p.attempts))
	} else if delay := p.attempts[1].Sub(p.attempts[0]); delay < time.Second {
		t.Errorf("%s retried after %v, want at least one second", name, delay)
	}
}

func TestDiscoveryThrottlePreventsLegacyFallback(t *testing.T) {
	var attempts atomic.Int32
	system := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		var call struct{ Method string }
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil || call.Method != "server/discover" {
			t.Errorf("unexpected request during cooldown: %q %v", call.Method, err)
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "gateway")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.origin)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := system.Read(ctx, Request{Action: "worlds"})
	if err == nil || !strings.Contains(err.Error(), "429") || ctx.Err() != nil || attempts.Load() != 1 {
		t.Fatalf("discovery made %d attempts: %v (context %v)", attempts.Load(), err, ctx.Err())
	}
}

func TestDiscoveryAndLegacyShareDeadline(t *testing.T) {
	system := System{origin: "https://broker.example"}
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "gateway")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.origin)
	synctest.Test(t, func(t *testing.T) {
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		attempts := 0
		http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			attempts++
			if err := req.Body.Close(); err != nil {
				return nil, err
			}
			time.Sleep(5 * time.Second)
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {"26"}},
				Body:       http.NoBody,
			}, nil
		})
		started := time.Now()
		_, err := system.Read(t.Context(), Request{Action: "worlds"})
		if err == nil || !strings.Contains(err.Error(), "429") || attempts != 1 || time.Since(started) != 5*time.Second {
			t.Fatalf("%d requests in %v: %v", attempts, time.Since(started), err)
		}
	})
}

func TestReaderPreservesCooldownAcrossFailedConnections(t *testing.T) {
	system := System{origin: "https://broker.example"}
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "gateway")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.origin)
	synctest.Test(t, func(t *testing.T) {
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		var attempts []time.Time
		http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			attempts = append(attempts, time.Now())
			if err := req.Body.Close(); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {"4294967295"}},
				Body:       http.NoBody,
			}, nil
		})
		reader := system.NewReader()
		defer func() {
			if err := reader.Close(); err != nil {
				t.Error(err)
			}
		}()
		read := func() {
			t.Helper()
			_, err := reader.Read(t.Context(), Request{Action: "worlds"})
			if err == nil || !strings.Contains(err.Error(), "429") {
				t.Fatalf("expected throttle, got %v", err)
			}
		}
		read()
		read()
		if len(attempts) != 1 {
			t.Fatalf("%d requests before the cooldown expired", len(attempts))
		}
		time.Sleep(59 * time.Second)
		read()
		if len(attempts) != 2 || attempts[1].Sub(attempts[0]) != time.Minute {
			t.Fatalf("expected next request after one minute, got %v", attempts)
		}
	})
}

func TestThrottleWaitCancelled(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		started := make(chan struct{})
		var attempts atomic.Int32
		system := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusTooManyRequests)
			if attempts.Add(1) == 1 {
				close(started)
			}
		}))
		t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.origin)
		t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "token")
		reader := system.NewReader()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := reader.Read(ctx, Request{Action: "worlds"}); done <- err }()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("request did not start")
		}
		if shutdown {
			go func() {
				if err := reader.Close(); err != nil {
					t.Error(err)
				}
			}()
		} else {
			cancel()
		}
		select {
		case err := <-done:
			if err == nil || (!errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "context canceled")) {
				t.Errorf("cancellation returned %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("throttle wait ignored cancellation")
		}
		cancel()
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
		if attempts.Load() != 1 {
			t.Errorf("attempts %d", attempts.Load())
		}
	}
}

func TestRetryAfterFormats(t *testing.T) {
	if delay, ok := retryDelay("6"); !ok || delay != 6*time.Second {
		t.Errorf("seconds: %v %v", delay, ok)
	}
	date := time.Now().UTC().Add(10 * time.Second).Format(http.TimeFormat)
	if delay, ok := retryDelay(date); !ok || delay < 8*time.Second || delay > 10*time.Second {
		t.Errorf("date: %v %v", delay, ok)
	}
	for _, value := range []string{"60", "61", "4294967295", time.Now().UTC().Add(24 * time.Hour).Format(http.TimeFormat)} {
		if delay, ok := retryDelay(value); !ok || delay != time.Minute {
			t.Errorf("upper limit %q: %v %v", value, delay, ok)
		}
	}
	for _, value := range []string{"0", time.Now().UTC().Add(-time.Hour).Format(http.TimeFormat)} {
		if delay, ok := retryDelay(value); !ok || delay != time.Second {
			t.Errorf("lower limit %q: %v %v", value, delay, ok)
		}
	}
	for _, value := range []string{"", "-5", "invalid", "4294967296", "12345678901234567890"} {
		if _, ok := retryDelay(value); ok {
			t.Errorf("accepted %q", value)
		}
	}
}
