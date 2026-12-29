package handler

import (
	"context"
	"testing"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/server/internal/auth"
)

func TestPrunePermission(t *testing.T) { forEachBackend(t, testPrunePermission) }

func testPrunePermission(t *testing.T, newBackend backendFactory) {
	const anywhere = "/**"
	ts := auth.NewTokenStore(map[string]auth.Token{
		protocol.HashToken("writer"): {Label: "writer", Paths: []string{anywhere}, Operations: []string{"publish"}},
		protocol.HashToken("pruner"): {Label: "pruner", Paths: []string{anywhere}, Operations: []string{"publish", protocol.OpPrune}},
		protocol.HashToken("prune"):  {Label: "prune", Paths: []string{anywhere}, Operations: []string{protocol.OpPrune}},
	})
	withGrant := func(prune bool) context.Context {
		return protocol.WithGrant(context.Background(), protocol.Grant{Label: "alice", Paths: []string{anywhere}, Prune: prune})
	}
	request := func(verb, token, retention string) string {
		head := verb + " /doc.md\n---\nexpected-version: 3\n"
		if token != "" {
			head += "auth: " + token + "\n"
		}
		if retention != "" {
			head += "retention: " + retention + "\n"
		}
		return head + "---\n# Four\n"
	}
	tests := []struct {
		name      string
		ctx       context.Context
		token     string
		retention string
		want      string
		versions  int
	}{
		{"publish token updates a retained document", context.Background(), "writer", "", protocol.StatusCreated, 4},
		{"publish token may not prune", context.Background(), "writer", "1", protocol.StatusNotPermitted, 3},
		{"refused even when nothing would go", context.Background(), "writer", "100", protocol.StatusNotPermitted, 3},
		{"prune token prunes", context.Background(), "pruner", "1", protocol.StatusCreated, 1},
		{"prune does not imply publish", context.Background(), "prune", "1", protocol.StatusNotPermitted, 3},
		{"plain grant updates", withGrant(false), "", "", protocol.StatusCreated, 4},
		{"plain grant may not prune", withGrant(false), "", "1", protocol.StatusNotPermitted, 3},
		{"a token cannot widen a grant", withGrant(false), "pruner", "1", protocol.StatusNotPermitted, 3},
		{"prune grant prunes", withGrant(true), "", "1", protocol.StatusCreated, 1},
	}
	for _, verb := range []string{protocol.VerbPublish, protocol.VerbAppend} {
		for _, tt := range tests {
			t.Run(verb+"/"+tt.name, func(t *testing.T) {
				b := newBackend(t)
				mustWrite(t, b, "/doc.md", []byte("# One"), nil)
				mustWrite(t, b, "/doc.md", []byte("# Two"), nil)
				mustWrite(t, b, "/doc.md", []byte("# Three"), map[string]string{"retention": "50"})
				resp := sendAs(tt.ctx, t, newHandler(b, ts), request(verb, tt.token, tt.retention))
				if resp.Status != tt.want {
					t.Fatalf("status = %q, want %q (body %q)", resp.Status, tt.want, resp.Body)
				}
				versions, err := direct(b).Versions("/doc.md")
				if err != nil {
					t.Fatalf("Versions: %v", err)
				}
				if len(versions) != tt.versions {
					t.Errorf("versions = %d, want %d", len(versions), tt.versions)
				}
			})
		}
	}
}
