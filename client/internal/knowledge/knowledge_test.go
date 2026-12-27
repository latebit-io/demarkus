package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/latebit-io/demarkus/protocol/docframe"
)

func TestSystems(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".demarkus")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("knowledge-systems", "# joined\nteam\nlegacy\ndev\n")
	write("knowledge-urls", "dev\thttp://localhost:8080\nold\thttps://old.example\nteam\thttps://TEAM.example/mcp/\n")
	choices, err := Systems()
	if err == nil || len(choices) != 1 || choices["team"].Origin() != "https://team.example" {
		t.Fatalf("valid sources lost: %v, %v", choices, err)
	}
	s, err := Resolve("team")
	if err != nil || s.Origin() != "https://team.example" {
		t.Fatalf("resolve %v %v", s, err)
	}
	for _, bad := range []string{"dev", "old", "legacy", "http://team.example", "https://user:secret@host", "https://host/path", "https://host?token=secret", "https://host#secret", "https://host:8443:443"} {
		if _, err := Resolve(bad); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unsafe system or error for %q: %v", bad, err)
		}
	}
	write("knowledge-urls", "team\thttps://first.example\nteam\thttps://second.example\n")
	if _, err := Resolve("team"); err == nil {
		t.Fatal("accepted duplicate registry entry")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func tlsSystem(t *testing.T, handler http.Handler) System {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	old := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = old })
	system, err := Resolve(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return system
}

func respond(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Error(err)
	}
}

func TestDeviceSessionAndRotation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "")
	t.Setenv("DEMARKUS_AUTH", "direct")
	var refresh atomic.Int32
	issuerMux := http.NewServeMux()
	issuer := tlsSystem(t, issuerMux)
	gatewayMux := http.NewServeMux()
	gateway := tlsSystem(t, gatewayMux)
	resource := gateway.origin + "/mcp"
	gatewayMux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("credential leaked during discovery")
		}
		respond(t, w, map[string]any{"resource": resource, "authorization_servers": []string{issuer.origin}})
	})
	issuerMux.HandleFunc("POST /device/authorize", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("resource") != resource || r.PostFormValue("client_id") == "" {
			t.Error("wrong device audience or client")
		}
		respond(t, w, map[string]any{"verification_uri": issuer.origin + "/device", "device_code": "private-code", "user_code": "PUBLIC", "expires_in": 60, "interval": 1})
	})
	issuerMux.HandleFunc("POST /device/token", func(w http.ResponseWriter, r *http.Request) {
		switch r.PostFormValue("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			if r.PostFormValue("device_code") != "private-code" || r.PostFormValue("resource") != resource {
				t.Error("wrong code or audience")
			}
			respond(t, w, map[string]any{"access_token": "old", "refresh_token": "rotate", "expires_in": 1})
		case "refresh_token":
			refresh.Add(1)
			if r.PostFormValue("refresh_token") != "rotate" {
				t.Error("wrong refresh token")
			}
			respond(t, w, map[string]any{"access_token": "fresh", "refresh_token": "rotated", "expires_in": 3600})
		default:
			t.Error("wrong grant")
			w.WriteHeader(400)
		}
	})
	var out bytes.Buffer
	if err := gateway.Login(t.Context(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "PUBLIC") || strings.Contains(out.String(), "private-code") {
		t.Fatalf("bad login instructions %q", out.String())
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			got, err := gateway.bearer(t.Context(), "")
			if err != nil || got != "fresh" {
				t.Errorf("bearer %v %v", got, err)
			}
		})
	}
	wg.Wait()
	if refresh.Load() != 1 {
		t.Errorf("refreshes %d", refresh.Load())
	}
	file := filepath.Join(os.Getenv("HOME"), ".mark", "knowledge", "sessions.toml")
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("session permissions %v %v", info, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || !bytes.Contains(data, []byte("rotated")) {
		t.Fatalf("rotation not saved: %v", err)
	}
	if _, err := issuer.bearer(t.Context(), ""); err == nil {
		t.Error("session crossed origins")
	}
	if err := gateway.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.bearer(t.Context(), ""); err == nil {
		t.Error("still logged in")
	}
}

func TestGatewayReads(t *testing.T) {
	mux := http.NewServeMux()
	system := tlsSystem(t, mux)
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "gateway")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.origin)
	t.Setenv("DEMARKUS_AUTH", "direct")
	var opened, closed atomic.Int32
	var discovery, notifications, lists throttleOnce
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gateway" {
			t.Error("wrong gateway authorization")
		}
		if r.Method == http.MethodDelete {
			closed.Add(1)
			w.WriteHeader(204)
			return
		}
		var call struct {
			ID     any
			Method string
			Params struct {
				Name, URI string
				Arguments map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		if call.Method == "server/discover" {
			if discovery.reject(w) {
				return
			}
			respond(t, w, map[string]any{"jsonrpc": "2.0", "id": call.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			return
		}
		if call.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != "session" {
			t.Error("missing session")
		}
		var result any
		switch call.Method {
		case "initialize":
			opened.Add(1)
			w.Header().Set("Mcp-Session-Id", "session")
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"resources": map[string]any{}, "tools": map[string]any{}}, "serverInfo": map[string]any{"name": "test", "version": "1"}}
		case "notifications/initialized":
			if notifications.reject(w) {
				return
			}
			w.WriteHeader(202)
			return
		case "tools/call":
			text := "status: ok\n"
			switch call.Params.Name {
			case "mark_worlds":
				text += "count: 0\n"
			case "mark_list":
				if lists.reject(w) {
					return
				}
				if call.Params.Arguments["cursor"] != "abc" {
					t.Error("lost cursor")
				}
			case "mark_lookup":
				if call.Params.Arguments["url"] != "/docs/" || call.Params.Arguments["query"] != "identity" || call.Params.Arguments["limit"] != float64(3) || call.Params.Arguments["match"] != "body" {
					t.Error("wrong search")
				}
				text = "status: partial\nfailed: 1\n"
			case "mark_versions":
				text = "status: bad-request\n\ncursor does not match request\x1b[2J\n"
			default:
				t.Errorf("unexpected tool %q", call.Params.Name)
			}
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
		case "resources/read":
			if call.Params.URI != "mark://team/a.md#part" {
				t.Error("lost section")
			}
			result = map[string]any{"contents": []any{map[string]any{"uri": call.Params.URI, "text": docframe.Frame("# Part\n") + "warning: check\n"}}}
		default:
			t.Errorf("unexpected method %q", call.Method)
		}
		respond(t, w, map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	})
	reader := system.NewReader()
	t.Cleanup(func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, tc := range []struct {
		r    Request
		want string
	}{
		{Request{Action: "worlds"}, "count: 0"},
		{Request{Action: "list", Target: "mark://team/", Cursor: "abc"}, "status: ok"},
		{Request{Action: "search", Target: "identity", Scope: "/docs/", Limit: 3, Match: "body"}, "status: partial"},
		{Request{Action: "fetch", Target: "mark://team/a.md#part"}, "# Part\nwarning: check\n"},
	} {
		got, err := reader.Read(t.Context(), tc.r)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Fatalf("%s: %q %v", tc.r.Action, got, err)
		}
	}
	if _, err := reader.Read(t.Context(), Request{Action: "versions", Target: "mark://team/a.md"}); err == nil || !strings.Contains(err.Error(), "bad-request") || !strings.Contains(err.Error(), "cursor does not match request") || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("missing or unsafe diagnostic: %v", err)
	}
	discovery.check(t, "server/discover")
	notifications.check(t, "notifications/initialized")
	lists.check(t, "mark_list")
	if opened.Load() != 1 || closed.Load() != 0 {
		t.Fatalf("opened %d closed %d", opened.Load(), closed.Load())
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if closed.Load() != 1 {
		t.Errorf("closed %d sessions", closed.Load())
	}
	if _, err := reader.Read(t.Context(), Request{Action: "worlds"}); !errors.Is(err, context.Canceled) {
		t.Errorf("read after close: %v", err)
	}
}

func TestCredentialsStayOnOrigin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	destination := tlsSystem(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed redirect") }))
	system := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.origin, http.StatusTemporaryRedirect)
	}))
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "secret")
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", system.origin)
	if _, err := destination.bearer(t.Context(), ""); err == nil {
		t.Fatal("token crossed origins")
	}
	if _, err := system.Read(t.Context(), Request{Action: "worlds"}); err == nil {
		t.Error("redirect succeeded")
	}
	for _, bad := range []string{"mark://team#token=private", "mark://team/#token=private", "mark://team/doc#token%3Dprivate", "mark://team:6309/doc", "mark://user@team/doc", "mark://team/doc?x=y", "https://team/doc"} {
		if _, _, err := (Request{Action: "fetch", Target: bad}).tool(); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestResourceSections(t *testing.T) {
	for raw, want := range map[string]string{"mark://team": "mark://team/", "mark://team/a b.md#über": "mark://team/a%20b.md#%C3%BCber", "mark://team/a%20b.md#part": "mark://team/a%20b.md#part"} {
		target, err := worldURL(raw, true)
		if err != nil || target.String() != want {
			t.Fatalf("%s: %v %v", raw, target, err)
		}
	}
	text := docframe.Frame("# Doc\n\n## Über\n\nBody\n\n## More\n") + "warning: check\n"
	got, err := resourceText(text, "über")
	if err != nil || !strings.Contains(got, "Body") || strings.Contains(got, "More") || !strings.Contains(got, "warning: check") {
		t.Fatalf("section %q %v", got, err)
	}
	if _, err := resourceText(text, "absent"); err == nil {
		t.Fatal("absent section succeeded")
	}
}
