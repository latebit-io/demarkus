package knowledge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/client/internal/filelock"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"golang.org/x/oauth2"
)

func TestEnvironmentTokenOnlyOverridesItsGateway(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	first := System{origin: "https://team.example"}
	second := System{origin: "https://team.example:8443"}
	seedSession(t, first, &oauth2.Token{AccessToken: "saved-first"})
	seedSession(t, second, &oauth2.Token{AccessToken: "saved-second"})
	reader := second.NewReader()
	defer func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	}()
	id, err := reader.LoginID()
	if err != nil || id == "" {
		t.Fatalf("saved login: %v", err)
	}
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "script")
	for _, port := range []string{"", "443", "0443"} {
		t.Setenv("DEMARKUS_KNOWLEDGE_URL", "https://TEAM.example:"+port+"/mcp")
		if got, err := first.bearer(t.Context(), ""); err != nil || got != "script" {
			t.Errorf("missing environment override on port %q: %v", port, err)
		}
	}
	if got, err := reader.LoginID(); err != nil || got != id {
		t.Errorf("unrelated token changed login: %v", err)
	}
	if got, err := second.bearer(t.Context(), id); err != nil || got != "saved-second" {
		t.Errorf("unrelated token blocked saved login: %v", err)
	}
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", "https://team.example:08443")
	if _, err := second.bearer(t.Context(), id); !errors.Is(err, ErrLoginChanged) {
		t.Errorf("expected login change after rebinding: %v", err)
	}
	for _, invalid := range []string{"", "http://team.example", "https://team.example/other", "https://team.example:0", "https://team.example:65536"} {
		t.Setenv("DEMARKUS_KNOWLEDGE_URL", invalid)
		if got, err := second.bearer(t.Context(), ""); err == nil || got != "" {
			t.Errorf("used credentials with invalid binding %q", invalid)
		}
	}
}

func TestSessionWriteCancellation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	var calls atomic.Int32
	issuer := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/token/revoke" || r.PostFormValue("token") != "unsaved" || r.Header.Get("Authorization") != "" {
			t.Error("expected only revocation of the unsaved token")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	gateway := System{origin: "https://gateway.example"}
	seedSession(t, gateway, &oauth2.Token{AccessToken: "prior"})
	path, err := sessionPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		run  func(context.Context) error
	}{
		{"prepare", func(ctx context.Context) error { return issuer.Login(ctx, io.Discard) }},
		{"logout", gateway.Logout},
		{"login", func(ctx context.Context) error {
			return gateway.saveLogin(ctx, issuer, &oauth2.Token{AccessToken: "new", RefreshToken: "unsaved"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := filelock.With(path, func() error {
				ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- tc.run(ctx) }()
				select {
				case err := <-done:
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("expected shared lock deadline, got %v", err)
					}
				case <-time.After(3 * time.Second):
					t.Error("session write blocked after cancellation")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if token, err := gateway.bearer(t.Context(), ""); err != nil || token != "prior" {
				t.Fatalf("prior login changed: %q %v", token, err)
			}
		})
	}
	if calls.Load() != 1 {
		t.Fatalf("issuer received %d requests, want one revocation", calls.Load())
	}
}

func TestSessionWritesMergeOrigins(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	first := System{origin: "https://one.example"}
	second := System{origin: "https://two.example"}
	err := first.withStore(t.Context(), func(stale *tokens.Store) error {
		if err := second.saveLogin(t.Context(), second, &oauth2.Token{AccessToken: "two"}); err != nil {
			return err
		}
		return first.save(t.Context(), stale, session{Issuer: first.origin, Token: &oauth2.Token{AccessToken: "one"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	for system, want := range map[System]string{first: "one", second: "two"} {
		if got, err := system.bearer(t.Context(), ""); got != want || err != nil {
			t.Errorf("merged session for %v: %q %v", system, got, err)
		}
	}
	if err := first.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := second.bearer(t.Context(), ""); got != "two" || err != nil {
		t.Errorf("logout affected second origin: %q %v", got, err)
	}
}

func TestLoginCheckPrecedesGrantAndReportsCleanupFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var calls atomic.Int32
	issuer := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/token/revoke" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		http.Error(w, "do not echo secret", http.StatusServiceUnavailable)
	}))
	seedSession(t, issuer, &oauth2.Token{AccessToken: "prior"})
	path, err := sessionPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := issuer.Login(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), "prepare Knowledge session") || calls.Load() != 0 {
		t.Fatalf("login with broken storage: %v, calls %d", err, calls.Load())
	}
	err = issuer.saveLogin(t.Context(), issuer, &oauth2.Token{AccessToken: "secret", RefreshToken: "secret"})
	if err == nil || !strings.Contains(err.Error(), "revoke unsaved") || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "secret") || calls.Load() != 1 {
		t.Fatalf("cleanup error: %v, calls %d", err, calls.Load())
	}
}

func TestReaderRejectsPriorLoginCursor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	gateway := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("sent a request under a changed login")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	reader := gateway.NewReader()
	defer func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	}()
	token := &oauth2.Token{AccessToken: "same-access-token"}
	if err := gateway.saveLogin(t.Context(), gateway, token); err != nil {
		t.Fatal(err)
	}
	login, err := reader.LoginID()
	if err != nil || login == "" {
		t.Fatalf("first login %q %v", login, err)
	}
	if err := gateway.saveLogin(t.Context(), gateway, token); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, err := reader.Read(t.Context(), Request{Action: "list", Target: "mark://team/", Cursor: "first-page", LoginID: login})
		if !errors.Is(err, ErrLoginChanged) {
			t.Fatalf("read under changed login: %v", err)
		}
		if err := gateway.Logout(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLegacySessionsHaveDistinctLogins(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	system := System{origin: "https://broker.example"}
	reader := system.NewReader()
	defer func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	}()
	seedSession(t, system, &oauth2.Token{AccessToken: "same", RefreshToken: "earlier"})
	login, err := reader.LoginID()
	if err != nil || login == "" || strings.Contains(login, "earlier") {
		t.Fatalf("legacy login: %q %v", login, err)
	}
	seedSession(t, system, &oauth2.Token{AccessToken: "same", RefreshToken: "later"})
	if _, err := system.bearer(t.Context(), login); !errors.Is(err, ErrLoginChanged) {
		t.Fatalf("legacy session switch: %v", err)
	}
}
