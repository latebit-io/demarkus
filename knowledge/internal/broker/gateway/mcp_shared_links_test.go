package gateway

import (
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/knowledge/internal/broker/brokertest"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/server/knowledgeserver/knowledgetest"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestTwoClientsShareAMemoryWorldsLinks(t *testing.T) {
	t.Parallel()
	cfg := brokertest.NewMemoryConfig()
	worlds := make([]knowledgetest.World, 0, len(cfg.Worlds))
	for i := range cfg.Worlds {
		cfg.Worlds[i].Local = true
		cfg.Worlds[i].WriteScope = core.WriteScope{Paths: []string{"/**"}}
		worlds = append(worlds, knowledgetest.World{Name: cfg.Worlds[i].Name, Authority: cfg.Worlds[i].Authority(), Gated: true})
	}
	server := knowledgetest.Open(t, &knowledgetest.Buckets{}, worlds...)
	writer := serveWatches(t, cfg, server, MemoryProfile(), nil).gateway
	reader := serveWatches(t, cfg, server, MemoryProfile(), nil).gateway
	base := "mark://" + cfg.Worlds[0].Name

	call := func(handle mcpserver.ToolHandlerFunc, tool string, args map[string]any) string {
		t.Helper()
		res, err := handle(withAliceClaims(t.Context()), callToolReq(tool, args))
		if err != nil || res.IsError {
			t.Fatalf("%s %v: %v %+v", tool, args["url"], err, res)
		}
		return toolResultText(t, res)
	}
	publish := func(path, body string, meta map[string]any) {
		t.Helper()
		meta["tags"], meta["importance"], meta["type"] = "adr", "0.8", "Decision"
		if got := call(writer.handleMarkPublish, "mark_publish", map[string]any{"url": base + path, "body": body, "expected_version": 0, "metadata": meta}); !strings.HasPrefix(got, "status: created") {
			t.Fatalf("publish %s:\n%s", path, got)
		}
	}
	incoming := func(path string) string {
		t.Helper()
		_, section, _ := strings.Cut(call(reader.handleMarkExplore, "mark_explore", map[string]any{"url": base + path, "direction": "incoming"}), "\nincoming: ")
		if !strings.HasPrefix(section, "listed by this document's store; ") {
			t.Fatalf("%s: not the server's list:\n%s", path, section)
		}
		return section
	}

	publish("/adr/0001-terms.md", "# Terms\n\nFree with two hours of notice.\n", map[string]any{})
	if got := incoming("/adr/0001-terms.md"); strings.Contains(got, "0002") {
		t.Fatalf("before the second document:\n%s", got)
	}
	publish("/adr/0002-from-2027.md", "# From 2027\n\nEarlier bookings keep [the terms](/adr/0001-terms.md).\n", map[string]any{"rel-amends": "/adr/0001-terms.md"})
	got := incoming("/adr/0001-terms.md")
	for _, want := range []string{base + "/adr/0002-from-2027.md", "incoming [amends]", `"the terms"`} {
		if !strings.Contains(got, want) {
			t.Errorf("a client that never read the second document misses %q:\n%s", want, got)
		}
	}
	line := "linked-from: " + base + "/adr/0002-from-2027.md (amends)\n"
	if got := call(reader.handleMarkFetch, "mark_fetch", map[string]any{"url": base + "/adr/0001-terms.md"}); !strings.Contains(got, line) {
		t.Errorf("the fetch does not say what amends the document:\n%s", got)
	}
	for _, url := range []string{base + "/", ""} {
		args := map[string]any{"query": "terms", "budget": 1500}
		if url != "" {
			args["url"] = url
		}
		if got := call(reader.handleMarkLookup, "mark_lookup", args); !strings.Contains(got, ">>> linked-from: ") || !strings.Contains(got, "/adr/0002-from-2027.md (amends)\n") {
			t.Errorf("lookup %q does not say what amends the document it prints:\n%s", url, got)
		}
	}
	call(writer.handleMarkAppend, "mark_append", map[string]any{"url": base + "/adr/0001-terms.md", "body": "\nSee [2027](/adr/0002-from-2027.md).\n"})
	if got := incoming("/adr/0002-from-2027.md"); !strings.Contains(got, base+"/adr/0001-terms.md") {
		t.Errorf("a link added by an append is missing:\n%s", got)
	}
	call(writer.handleMarkArchive, "mark_archive", map[string]any{"url": base + "/adr/0002-from-2027.md"})
	if got := incoming("/adr/0001-terms.md"); strings.Contains(got, "0002-from-2027") {
		t.Errorf("an archived document is still listed:\n%s", got)
	}
}
