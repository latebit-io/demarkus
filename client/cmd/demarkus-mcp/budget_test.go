package main

import (
	"testing"

	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/mark3labs/mcp-go/mcp"
)

// Wire bytes of tools/list; raise only with a measured offset.
const schemaBudgetBytes = 11250

const exampleHost = "mark://example.com:6309"

func toolSchemas(host string) []mcp.Tool {
	h := &handler{client: &stubClient{}}
	entries := h.tools(host)
	tools := make([]mcp.Tool, 0, len(entries))
	for i := range entries {
		tools = append(tools, entries[i].Tool)
	}
	return tools
}

func TestToolSchemaBudget(t *testing.T) {
	if err := mcpfmt.CheckSchemaBudget(toolSchemas(exampleHost), schemaBudgetBytes); err != nil {
		t.Error(err)
	}
}
