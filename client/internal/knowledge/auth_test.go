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
		return s.save(t.Context(), store, session{Issuer: s.origin, Token: token})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOverlappingSignInsWaitWithoutBlockingReads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	mux := http.NewServeMux()
	gateway := tlsSystem(t, mux)
	seedSession(t, gateway, &oauth2.Token{AccessToken: "prior"})
	var starts atomic.Int32
	issued, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		starts.Add(1)
		respond(t, w, map[string]any{"resource": gateway.origin + "/mcp", "authorization_servers": []string{gateway.origin}})
	})
	mux.HandleFunc("POST /device/authorize", func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, map[string]any{"device_code": "private", "user_code": "public", "verification_uri": gateway.origin + "/device", "expires_in": 300, "interval": 1})
	})
	mux.HandleFunc("POST /device/token", func(w http.ResponseWriter, _ *http.Request) {
		close(issued)
		<-release
		respond(t, w, map[string]any{"access_token": "fresh", "refresh_token": "replacement", "expires_in": 3600})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- gateway.Login(ctx, io.Discard) }()
	select {
	case <-issued:
	case err := <-done:
		t.Fatalf("first sign-in ended before token issuance: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	read, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if token, err := gateway.bearer(read, ""); err != nil || token != "prior" {
		t.Errorf("read during sign-in: %q %v", token, err)
	}
	wait, finish := context.WithTimeout(ctx, 100*time.Millisecond)
	defer finish()
	if err := gateway.Login(wait, io.Discard); !errors.Is(err, context.DeadlineExceeded) || starts.Load() != 1 {
		t.Errorf("overlapping sign-ins started %d flows: %v", starts.Load(), err)
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if token, err := gateway.bearer(ctx, ""); err != nil || token != "fresh" {
		t.Fatalf("saved session: %q %v", token, err)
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
	go func() { _, err := gateway.bearer(ctx, ""); done <- err }()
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
	go func() { _, err := gateway.bearer(waiter, ""); waited <- err }()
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
	if got, err := other.bearer(independent, ""); err != nil || got != "other" {
		t.Fatalf("unrelated origin: %q %v", got, err)
	}
	unblock()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("page result %v", err)
	}
	if got, err := gateway.bearer(t.Context(), ""); err != nil || got != "fresh" || calls.Load() != 1 {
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

func TestDefaultPortSharesSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	for _, host := range []string{"broker.example", "[2001:db8::1]"} {
		origin := "https://" + host
		system, err := Resolve(origin)
		if err != nil {
			t.Fatal(err)
		}
		explicit, err := Resolve(origin + ":443/mcp")
		if err != nil || explicit != system || explicit.Origin() != origin {
			t.Fatalf("default port: %v %v", explicit, err)
		}
		other, err := Resolve(origin + ":8443")
		if err != nil || other.Origin() != origin+":8443" {
			t.Fatalf("nondefault port: %v %v", other, err)
		}
		seedSession(t, system, &oauth2.Token{AccessToken: "shared"})
		if got, err := explicit.bearer(t.Context(), ""); err != nil || got != "shared" {
			t.Fatalf("explicit port: %q %v", got, err)
		}
		if _, err := other.bearer(t.Context(), ""); err == nil {
			t.Fatal("credential crossed ports")
		}
		if err := explicit.Logout(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := system.bearer(t.Context(), ""); err == nil {
			t.Fatal("implicit port retained session")
		}
	}
}

func TestDefaultPortPreservesEndpointBinding(t *testing.T) {
	system, err := Resolve("https://broker.example")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", "https://BROKER.example:443/mcp")
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "bound")
	if got, err := system.bearer(t.Context(), ""); err != nil || got != "bound" {
		t.Fatalf("explicit port environment: %q %v", got, err)
	}
	for _, path := range []string{"/device", "/mcp"} {
		if !system.matchesEndpoint("https://broker.example:443"+path, path) {
			t.Errorf("default port mismatch for %s", path)
		}
		for _, raw := range []string{"https://broker.example:8443", "https://other.example", "https://broker.example/mcp", "https://user@broker.example", "http://broker.example"} {
			if system.matchesEndpoint(raw+path, path) {
				t.Errorf("accepted %s%s", raw, path)
			}
		}
	}
}

func TestDeviceCodeExpiry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	mux := http.NewServeMux()
	gateway := tlsSystem(t, mux)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, map[string]any{"resource": gateway.origin + "/mcp", "authorization_servers": []string{gateway.origin}})
	})
	mux.HandleFunc("POST /device/authorize", func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, map[string]any{"device_code": "private", "user_code": "public", "verification_uri": gateway.origin + "/device", "expires_in": 300, "interval": 1})
	})
	var polled atomic.Bool
	mux.HandleFunc("POST /device/token", func(w http.ResponseWriter, _ *http.Request) {
		polled.Store(true)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		respond(t, w, map[string]string{"error": "expired_token"})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := gateway.Login(ctx, io.Discard)
	if !polled.Load() || err == nil || !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), "knowledge login") {
		t.Fatalf("expiry: %v", err)
	}
}

func TestDeviceCodeDeadline(t *testing.T) {
	err := deviceError(t.Context(), context.DeadlineExceeded, time.Unix(1, 0))
	if err == nil || !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), "knowledge login") {
		t.Fatalf("device deadline: %v", err)
	}
	err = deviceError(t.Context(), context.DeadlineExceeded, time.Now().Add(time.Hour))
	if err == nil || strings.Contains(err.Error(), "expired") {
		t.Fatalf("connection timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := deviceError(ctx, context.DeadlineExceeded, time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled login: %v", err)
	}
}

func TestCancelDeviceAuthorization(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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
