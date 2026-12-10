package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRunGate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CURSOR_PROJECT_DIR", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	args, err := json.Marshal(map[string]string{"url": "/p/notes.md", "body": "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----"})
	if err != nil {
		t.Fatal(err)
	}
	call, err := json.Marshal(map[string]any{"hook_event_name": "beforeMCPExecution", "tool_name": "mark_append",
		"mcp_server_name": "demarkus-memory", "workspace_roots": []string{"/tmp"}, "tool_input": string(args)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, format, stdin, want string
	}{
		{"cursor text tool_input is read", "cursor", string(call), `{"agent_message":"demarkus append to /p/notes.md carries a secret`},
		{"cursor bad input allows", "cursor", `{`, `{"permission":"allow"}`},
		{"json bad input allows", "json", `{`, `{"decision":"allow"}`},
		{"claude-pre bad input is silent", "claude-pre", `{`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.TrimSpace(captureStdout(t, func() {
				runGate([]string{"--format", tc.format}, strings.NewReader(tc.stdin))
			}))
			if !strings.HasPrefix(got, tc.want) || (tc.want == "" && got != "") {
				t.Errorf("stdout = %q, want prefix %q", got, tc.want)
			}
		})
	}
}
