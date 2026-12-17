package knowledge

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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
	for _, value := range []string{"", "-5", "invalid", "12345678901234567890"} {
		if _, ok := retryDelay(value); ok {
			t.Errorf("accepted %q", value)
		}
	}
}
