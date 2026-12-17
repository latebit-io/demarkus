package knowledge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/internal/tokens"
	"golang.org/x/oauth2"
)

func seedSession(t *testing.T, s System, token *oauth2.Token) {
	t.Helper()
	if err := s.withStore(t.Context(), func(store *tokens.Store) error {
		return s.save(store, session{Issuer: s.origin, Token: token})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRotationSurvivesCancellationAndIsolatesWaiters(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	issued := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var calls atomic.Int32
	gateway := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) != 1 || r.PostFormValue("refresh_token") != "old" {
			t.Error("reused a spent refresh token")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		close(issued)
		<-release
		respond(t, w, map[string]any{"access_token": "fresh", "refresh_token": "replacement", "expires_in": 3600})
	}))
	defer unblock()
	other := System{origin: "https://other.example"}
	seedSession(t, gateway, &oauth2.Token{AccessToken: "expired", RefreshToken: "old", Expiry: time.Now().Add(-time.Minute)})
	seedSession(t, other, &oauth2.Token{AccessToken: "other"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := gateway.bearer(ctx); done <- err }()
	select {
	case <-issued:
	case err := <-done:
		t.Fatalf("refresh exited early: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("refresh never started")
	}
	cancel()
	waiter, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	waited := make(chan error, 1)
	go func() { _, err := gateway.bearer(waiter); waited <- err }()
	select {
	case err := <-waited:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked read: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter ignored deadline")
	}
	if err := gateway.Logout(waiter); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled logout: %v", err)
	}
	independent, finish := context.WithTimeout(t.Context(), time.Second)
	defer finish()
	if got, err := other.bearer(independent); err != nil || got != "other" {
		t.Fatalf("unrelated origin: %q %v", got, err)
	}
	unblock()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("page result %v", err)
	}
	if got, err := gateway.bearer(t.Context()); err != nil || got != "fresh" || calls.Load() != 1 {
		t.Fatalf("subsequent read %q %v calls %d", got, err, calls.Load())
	}
	if err := gateway.withStore(t.Context(), func(store *tokens.Store) error {
		if !strings.Contains(store.Get(gateway.origin), "replacement") {
			return errors.New("replacement refresh token not persisted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceCodeExpiry(t *testing.T) {
	mux := http.NewServeMux()
	gateway := tlsSystem(t, mux)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, map[string]any{"resource": gateway.origin + "/mcp", "authorization_servers": []string{gateway.origin}})
	})
	mux.HandleFunc("POST /device/authorize", func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, map[string]any{"device_code": "private", "user_code": "public", "verification_uri": gateway.origin + "/device", "expires_in": 2, "interval": 1})
	})
	var polled atomic.Bool
	mux.HandleFunc("POST /device/token", func(w http.ResponseWriter, _ *http.Request) {
		polled.Store(true)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		respond(t, w, map[string]string{"error": "authorization_pending"})
	})
	err := gateway.Login(t.Context(), io.Discard)
	if !polled.Load() || err == nil || !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), "knowledge login") {
		t.Fatalf("expiry: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := deviceError(ctx, context.DeadlineExceeded, time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled login: %v", err)
	}
}

func TestCancelDeviceAuthorization(t *testing.T) {
	mux := http.NewServeMux()
	gateway := tlsSystem(t, mux)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, map[string]any{"resource": gateway.origin + "/mcp", "authorization_servers": []string{gateway.origin}})
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	mux.HandleFunc("POST /device/authorize", func(_ http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		cancel()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	result := make(chan error, 1)
	go func() { result <- gateway.Login(ctx, io.Discard) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("authorization: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("authorization ignored cancellation")
	}
}
