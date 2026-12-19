package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestIdleSessionIsUnregisteredWithoutDelete(t *testing.T) {
	t.Setenv("DEMARKUS_MCP_PLAIN_SESSION_IDS", "")
	f := newGatewayFixture(t, mcpTestConfig(), &brokertest.FakeVerifier{Claims: brokertest.AliceClaims()}, KnowledgeProfile())
	g := f.gateway(&fakeDispatcher{})
	if err := g.transport.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	g.transport = g.newTransport(time.Second)
	ts := httptest.NewServer(g.Routes())
	t.Cleanup(ts.Close)

	initR := mcpRequest(t, ts.URL, "alice-token", "", initializeRequest(1))
	wire := initR.Headers[mcpSessionHeader]
	session := parseSession(wire).id
	if initR.HTTPStatus != http.StatusOK || session == "" {
		t.Fatalf("initialize: status %d, session %q", initR.HTTPStatus, session)
	}
	if err := g.mcpServer.DeleteSessionTools(session); err != nil {
		t.Fatalf("session not registered after initialize: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !errors.Is(g.mcpServer.DeleteSessionTools(session), mcpserver.ErrSessionNotFound) {
		if time.Now().After(deadline) {
			t.Fatal("idle session still registered after 5s; nothing swept it")
		}
		time.Sleep(50 * time.Millisecond)
	}
	listR := mcpRequest(t, ts.URL, "alice-token", wire, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}})
	if listR.HTTPStatus != http.StatusOK {
		t.Errorf("tools/list on the swept session: status %d, body %s", listR.HTTPStatus, listR.RawBody)
	}
	people := g.present.People()
	if len(people) != 1 || clientsOf(&people[0]) != "broker-mcp-test" {
		t.Errorf("lost agent after sweep: %+v", people)
	}
}
