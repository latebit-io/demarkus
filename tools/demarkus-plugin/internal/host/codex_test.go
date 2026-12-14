package host

import (
	"testing"
)

func TestCodexSkillsPreservePaths(t *testing.T) {
	text := "Try /soul-default, /soul-join or `/knowledge-join`. Keep /soul-status.md, /promote/guide and https://example.org/soul-init. Then /soul-journal."
	want := "Try $demarkus-memory:soul-default, $demarkus-memory:soul-join or `$demarkus-knowledge:knowledge-join`. Keep /soul-status.md, /promote/guide and https://example.org/soul-init. Then $demarkus-memory:soul-journal."
	if got := codexSkills(text); got != want || codexSkills(got) != want {
		t.Fatalf("translated guidance: %s", got)
	}
}

func TestCodexRollout(t *testing.T) {
	for _, tc := range []struct {
		line, command string
		failed        bool
	}{
		{`{"type":"event_msg","payload":{"type":"item_started","item":{"type":"CommandExecution","command":["pwd"]}}}`, "", false},
		{`{"type":"response_item","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["pwd"]}}}`, "", false},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/zsh","-lc","go test ./..."]}}}`, "go test ./...", false},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["git","status"]}}}`, "git status", false},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["rg","-c","curl"]}}}`, "rg -c curl", false},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/zsh","-lc","rg -c curl"]}}}`, "rg -c curl", false},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"ImageGeneration","result":"image data"}}}`, "", false},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","result":{"isError":true}}}}`, "", true},
		{`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","result":{"error":{"message":"failed"}}}}}`, "", true},
	} {
		item, err := CodexRecord([]byte(tc.line))
		if err != nil || item.ShellCommand() != tc.command || item.Result.Failed() != tc.failed {
			t.Errorf("item %s: %+v, %v", tc.line, item, err)
		}
	}
}

func TestCodexRejectsMalformedMCPResult(t *testing.T) {
	line := `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","result":"bad"}}}`
	if _, err := CodexRecord([]byte(line)); err == nil {
		t.Fatal("accepted a string for an MCP result")
	}
}
