package knowledge

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/latebit-io/demarkus/protocol/memtest"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestReaderReusesDiscoveryAndReleasesDocuments(t *testing.T) {
	var discovers, reads atomic.Int32
	var throttle throttleOnce
	const target = "mark://team/guide.md"
	body := strings.Repeat("## Chapter\n\nHandbook content.\n\n", 10000)
	gateway := tlsSystem(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			ID     any
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch call.Method {
		case "server/discover":
			if discovers.Load() == 0 && throttle.reject(w) {
				return
			}
			discovers.Add(1)
			result = map[string]any{"supportedVersions": []string{mcp.ProtocolVersion20260728}, "capabilities": map[string]any{"resources": map[string]any{}}}
		case "resources/read":
			reads.Add(1)
			result = map[string]any{"contents": []any{map[string]any{"uri": target, "text": body}}}
		default:
			t.Errorf("unexpected call %s", call.Method)
		}
		respond(t, w, map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	}))
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", gateway.origin)
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "session-a")
	reader := gateway.NewReader()
	defer func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	}()
	read := func() {
		got, err := reader.Read(t.Context(), Request{Action: "fetch", Target: target})
		if err != nil || got != body {
			t.Fatalf("read %d bytes: %v", len(got), err)
		}
	}
	read()
	throttle.check(t, "server/discover")
	growth := memtest.Retained(func() {
		for range 20 {
			read()
		}
	})
	runtime.KeepAlive(reader)
	if growth > 3<<20 {
		t.Errorf("session retained %d bytes", growth)
	}
	if discovers.Load() != 1 || reads.Load() != 21 {
		t.Fatalf("discoveries %d reads %d", discovers.Load(), reads.Load())
	}
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "session-b")
	read()
	if discovers.Load() != 2 {
		t.Fatal("kept session after changing credentials")
	}
}
