package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// agyCall is an Antigravity payload for a proxied call.
func agyCall(t *testing.T, conversation, id, tool string, args map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"conversationId": conversation, "cwd": t.TempDir(), "hookEventName": "PreToolUse",
		"toolCall": map[string]any{"id": id, "name": "call_mcp_tool", "args": map[string]any{
			"ServerName": "demarkus-memory_demarkus-memory", "ToolName": tool, "Arguments": args,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A post-call warn reaches the next model call once.
func TestAntigravityGateDefersWarn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CURSOR_PROJECT_DIR", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	publish := agyCall(t, "conv-1", "call-1", "mark_publish", map[string]any{"url": "/notes.md", "body": "# Notes\n\nplain"})

	pre := strings.TrimSpace(captureStdout(t, func() {
		runGate([]string{"--format", "antigravity-pre"}, strings.NewReader(publish))
	}))
	if pre != `{}` {
		t.Fatalf("pre = %q, want no decision", pre)
	}
	post := strings.TrimSpace(captureStdout(t, func() {
		runGate([]string{"--format", "antigravity-post"}, strings.NewReader(publish))
	}))
	if post != "" {
		t.Fatalf("post printed %q; the warn should wait", post)
	}
	next := captureStdout(t, func() { printJSON(injectPending("conv-1", "")) })
	var out struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if err := json.Unmarshal([]byte(next), &out); err != nil {
		t.Fatalf("next model call got %q: %v", next, err)
	}
	if len(out.InjectSteps) != 1 || !strings.HasPrefix(out.InjectSteps[0].SystemMessage.SystemMessage, "⚠️ ") {
		t.Errorf("next model call got %s, want one warn", next)
	}
	if again := captureStdout(t, func() { printJSON(injectPending("conv-1", "")) }); again != "{}\n" {
		t.Errorf("drained twice: %q", again)
	}
	if other := captureStdout(t, func() { printJSON(injectPending("conv-2", "recall?")) }); !strings.Contains(other, `"systemMessage":"recall?"`) || strings.Contains(other, "⚠️") {
		t.Errorf("another conversation got %q", other)
	}
}

func TestAntigravityGateBlocks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CURSOR_PROJECT_DIR", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	secret := agyCall(t, "conv-3", "call-3", "mark_append", map[string]any{
		"url": "/p/notes.md", "body": "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----",
	})
	for _, tc := range []struct{ name, stdin, want string }{
		{"secret denied", secret, `{"decision":"deny","reason":"demarkus append to /p/notes.md carries a secret`},
		{"unreadable write denied", `{`, `{"decision":"deny"`},
		{"other tools pass", `{"conversationId":"c","toolCall":{"id":"x","name":"edit_file","args":{"Path":"/p"}}}`, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.TrimSpace(captureStdout(t, func() {
				runGate([]string{"--format", "antigravity-pre"}, strings.NewReader(tc.stdin))
			}))
			if !strings.HasPrefix(got, tc.want) || (tc.want == "" && got != "") {
				t.Errorf("stdout = %q, want prefix %q", got, tc.want)
			}
		})
	}
}
