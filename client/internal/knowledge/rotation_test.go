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
	"testing/synctest"
	"time"

	"github.com/latebit-io/demarkus/client/internal/filelock"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"golang.org/x/oauth2"
)

func expiredSession(s System) session {
	return session{Issuer: s.origin, LoginID: "login", Token: &oauth2.Token{AccessToken: "expired", RefreshToken: "old", Expiry: time.Now().Add(-time.Minute)}}
}

func TestRotationMarkerGuardsRefreshBody(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	synctest.Test(t, func(t *testing.T) {
		system := System{origin: "https://broker.example"}
		saved := expiredSession(system)
		if err := system.withStore(t.Context(), func(store *tokens.Store) error { return system.save(t.Context(), store, saved) }); err != nil {
			t.Fatal(err)
		}
		path, err := sessionPath()
		if err != nil {
			t.Fatal(err)
		}
		pending := func() bool {
			store, err := tokens.Load(path)
			if err != nil {
				t.Error(err)
				return false
			}
			return !system.saved(store).RotatingAt.IsZero()
		}
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if pending() {
				t.Error("rotation marked before the transport needed the grant")
			}
			read := make(chan error, 1)
			err := filelock.With(path, func() error {
				go func() { read <- readGrant(req) }()
				synctest.Wait()
				select {
				case err := <-read:
					t.Fatalf("grant read before recovery record could be saved: %v", err)
				default:
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			if err := <-read; err != nil {
				return nil, err
			}
			if !pending() {
				t.Error("missing in-flight rotation marker")
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"fresh","refresh_token":"replacement","expires_in":3600}`))}, nil
		})
		if token, err := system.bearer(t.Context(), saved.LoginID); err != nil || token != "fresh" || pending() {
			t.Fatalf("rotation result: %q %v", token, err)
		}
	})
}

func TestRefreshRecovery(t *testing.T) {
	for _, tc := range []struct {
		name        string
		age         time.Duration
		firstStatus int
		wantCalls   int32
		wantErr     string
	}{
		{"lost response", 0, 200, 2, ""},
		{"rejected", 0, 400, 1, "invalid_grant"},
		{"restart", 10 * time.Second, 0, 1, ""},
		{"late restart", rotationGrace + time.Second, 0, 0, "knowledge login"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
			var calls atomic.Int32
			system := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.PostFormValue("refresh_token") != "old" || r.PostFormValue("grant_type") != "refresh_token" {
					t.Error("wrong refresh grant")
				}
				if calls.Add(1) == 1 {
					switch tc.firstStatus {
					case http.StatusOK:
						w.Header().Set("Content-Length", "300")
						respond(t, w, map[string]string{"access_token": "incomplete"})
						return
					case http.StatusBadRequest:
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						respond(t, w, map[string]string{"error": "invalid_grant"})
						return
					}
				}
				respond(t, w, map[string]any{"access_token": "new", "refresh_token": "sibling", "expires_in": 3600})
			}))
			saved := expiredSession(system)
			if tc.age != 0 {
				saved.RotatingAt = time.Now().Add(-tc.age)
			}
			if err := system.withStore(t.Context(), func(store *tokens.Store) error { return system.save(t.Context(), store, saved) }); err != nil {
				t.Fatal(err)
			}
			got, err := system.bearer(t.Context(), saved.LoginID)
			if calls.Load() != tc.wantCalls {
				t.Errorf("%d exchanges, want %d", calls.Load(), tc.wantCalls)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || got != "" {
					t.Fatalf("expected %q, got %q %v", tc.wantErr, got, err)
				}
			} else if got != "new" || err != nil {
				t.Fatalf("recovery: %q %v", got, err)
			}
			if err := system.withStore(t.Context(), func(store *tokens.Store) error {
				current := system.saved(store)
				if current.LoginID != saved.LoginID || !current.RotatingAt.Equal(saved.RotatingAt) && !current.RotatingAt.IsZero() {
					t.Errorf("unexpected rotation state %q %v", current.LoginID, current.RotatingAt)
				}
				if tc.wantErr == "" && (current.Token.RefreshToken != "sibling" || !current.RotatingAt.IsZero()) {
					t.Error("replacement was not committed")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func readGrant(req *http.Request) error {
	_, err := io.Copy(io.Discard, req.Body)
	return errors.Join(err, req.Body.Close())
}

func TestRotationStorageFailureBlocksGrant(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	for _, recovering := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			system := System{origin: "https://broker.example"}
			saved := expiredSession(system)
			if recovering {
				saved.RotatingAt = time.Now().Add(-10 * time.Second)
			}
			if err := system.withStore(t.Context(), func(store *tokens.Store) error { return system.save(t.Context(), store, saved) }); err != nil {
				t.Fatal(err)
			}
			path, err := sessionPath()
			if err != nil {
				t.Fatal(err)
			}
			old := http.DefaultTransport
			defer func() { http.DefaultTransport = old }()
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return nil, filelock.With(path, func() error {
					data, err := io.ReadAll(req.Body)
					if len(data) != 0 || err == nil {
						t.Error("grant escaped while recovery record was unwritable")
					}
					return errors.Join(err, req.Body.Close())
				})
			})
			_, err = system.bearer(t.Context(), saved.LoginID)
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "prepare Knowledge refresh") {
				t.Fatalf("recovering %t storage error: %v", recovering, err)
			}
		})
	}
}

func TestRecoveryWaitsForWritableStorageBeforeReplaying(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	system := System{origin: "https://broker.example"}
	saved := expiredSession(system)
	if err := system.withStore(t.Context(), func(store *tokens.Store) error { return system.save(t.Context(), store, saved) }); err != nil {
		t.Fatal(err)
	}
	path, err := sessionPath()
	if err != nil {
		t.Fatal(err)
	}
	lock := path + ".lock"
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	calls := 0
	writable := false
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if err := readGrant(req); err != nil {
			return nil, err
		}
		if calls == 1 {
			if err := os.Rename(lock, lock+".original"); err != nil {
				return nil, err
			}
			if err := os.Mkdir(lock, 0o700); err != nil {
				return nil, err
			}
		}
		if !writable {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"fresh","refresh_token":"replacement","expires_in":3600}`))}, nil
	})
	for range 4 {
		if _, err := system.bearer(t.Context(), saved.LoginID); err == nil || !strings.Contains(err.Error(), "prepare Knowledge refresh") || calls != 1 {
			t.Errorf("replayed while storage was unavailable: %d requests, %v", calls, err)
		}
	}
	if err := os.Rename(lock, lock+".blocked"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(lock+".original", lock); err != nil {
		t.Fatal(err)
	}
	writable = true
	if token, err := system.bearer(t.Context(), saved.LoginID); err != nil || token != "fresh" || calls != 2 {
		t.Fatalf("recovery after storage returned: %d requests, %q %v", calls, token, err)
	}
}

func TestInterruptedExchangeRecordsOnlyStartedGrants(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	for _, sent := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			system := System{origin: "https://broker.example"}
			saved := expiredSession(system)
			if err := system.withStore(t.Context(), func(store *tokens.Store) error { return system.save(t.Context(), store, saved) }); err != nil {
				t.Fatal(err)
			}
			old := http.DefaultTransport
			defer func() { http.DefaultTransport = old }()
			started := time.Now()
			var calls int
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if sent {
					if err := readGrant(req); err != nil {
						return nil, err
					}
				} else if err := req.Body.Close(); err != nil {
					return nil, err
				}
				time.Sleep(time.Second)
				return nil, io.ErrUnexpectedEOF
			})
			if _, err := system.bearer(t.Context(), saved.LoginID); err == nil {
				t.Fatal("interrupted refresh succeeded")
			}
			if sent && calls != 2 || !sent && calls != 1 {
				t.Fatalf("sent %t, attempts %d", sent, calls)
			}
			time.Sleep(rotationGrace)
			if _, err := system.bearer(t.Context(), saved.LoginID); err == nil || calls != 2 {
				t.Fatalf("sent %t, attempts after grace %d: %v", sent, calls, err)
			}
			if err := system.withStore(t.Context(), func(store *tokens.Store) error {
				current := system.saved(store)
				if current.RotatingAt.IsZero() == sent || (sent && !current.RotatingAt.Equal(started)) || current.Token.RefreshToken != "old" {
					t.Errorf("sent %t, marker %v", sent, current.RotatingAt)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRotationCommitRetriesWithoutAnotherExchange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	synctest.Test(t, func(t *testing.T) {
		system := System{origin: "https://broker.example"}
		saved := expiredSession(system)
		if err := system.withStore(t.Context(), func(store *tokens.Store) error { return system.save(t.Context(), store, saved) }); err != nil {
			t.Fatal(err)
		}
		path, err := sessionPath()
		if err != nil {
			t.Fatal(err)
		}
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		calls := 0
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if err := readGrant(r); err != nil {
				return nil, err
			}
			if err := os.Rename(path, path+".original"); err != nil {
				return nil, err
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"fresh","refresh_token":"replacement","expires_in":3600}`))}, nil
		})
		done := make(chan error, 1)
		go func() { _, err := system.bearer(t.Context(), saved.LoginID); done <- err }()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("did not retry save: %v", err)
		default:
		}
		if err := os.Rename(path, path+".blocked"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".original", path); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatalf("refresh requests %d", calls)
		}
		if err := system.withStore(t.Context(), func(store *tokens.Store) error {
			current := system.saved(store)
			if current.Token.RefreshToken != "replacement" || current.Token.AccessToken != "fresh" || !current.RotatingAt.IsZero() {
				t.Error("wrong replacement")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRotationCommitDeadline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		if commitTimeout+exchangeTimeout >= rotationGrace {
			t.Fatal("rotation exceeds broker grace")
		}
		system := System{origin: "https://broker.example"}
		seedSession(t, system, &oauth2.Token{AccessToken: "old"})
		path, err := sessionPath()
		if err != nil {
			t.Fatal(err)
		}
		err = system.withStore(t.Context(), func(store *tokens.Store) error {
			return filelock.With(path, func() error {
				start := time.Now()
				err := system.commitRotation(t.Context(), store, session{Token: &oauth2.Token{AccessToken: "new"}})
				if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != commitTimeout {
					t.Errorf("commit took %v: %v", time.Since(start), err)
				}
				return nil
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := system.withStore(t.Context(), func(store *tokens.Store) error {
			if system.saved(store).Token.AccessToken != "old" {
				t.Error("late commit overwrote the saved session")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}
