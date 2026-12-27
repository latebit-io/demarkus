package gateway

import (
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestMCPURLFormStatedOnceInInstructions(t *testing.T) {
	// The broker addresses worlds by name. The URL form rides the server
	// instructions once; every URL argument still shows a mark:// example so
	// the model picks the right shape without a per-tool description suffix.
	for _, instructions := range []string{knowledgeInstructions, memoryInstructions} {
		if !strings.Contains(instructions, "mark://{worldName}/{path}") {
			t.Fatalf("instructions must state the URL form: %q", instructions[:80])
		}
	}
	for _, tool := range mcpTools() {
		if strings.Contains(tool.Description, "URLs: mark://") {
			t.Errorf("tool %q repeats the URL hint in its description", tool.Name)
		}
		for name, prop := range tool.InputSchema.Properties {
			desc, _ := prop.(map[string]any)["description"].(string)
			if strings.Contains(name, "url") && !strings.Contains(desc, "mark://") {
				t.Errorf("tool %q argument %q lacks a mark:// example: %q", tool.Name, name, desc)
			}
		}
	}
}

// Wire bytes of tools/list; raise only with a measured offset.
const (
	knowledgeSchemaBudgetBytes = 11870
	memorySchemaBudgetBytes    = 11630
)

func TestGatewayToolSchemaBudget(t *testing.T) {
	for name, tc := range map[string]struct {
		tools  []mcp.Tool
		budget int
	}{
		"knowledge": {KnowledgeProfile().Tools, knowledgeSchemaBudgetBytes},
		"memory":    {MemoryProfile().Tools, memorySchemaBudgetBytes},
	} {
		if err := mcpfmt.CheckSchemaBudget(tc.tools, tc.budget); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
