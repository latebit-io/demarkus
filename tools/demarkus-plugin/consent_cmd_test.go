package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent/consenttest"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/nudge"
)

func TestOptInText(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_PROJECT_DIR", filepath.Join(t.TempDir(), "app"))
	dir := t.TempDir()
	brand := filepath.Join(dir, "brand.json")
	for path, body := range map[string]string{
		brand: `{"plugin_name":"acme-knowledge","consent_mode":"opt-in","surface":"knowledge"}`,
		filepath.Join(dir, "session-guidance.md"): "# guidance",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(config.BrandFileEnv, "")
	if got, err := optInText(&nudge.Input{Event: "recall", Prompt: "write on"}); err != nil || got != "" {
		t.Errorf("no brand file: %q, %v", got, err)
	}
	t.Setenv(config.BrandFileEnv, brand)
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "")
	for _, prompt := range []string{"hello", "write on", "/acme-knowledge:on"} {
		if got, err := optInText(&nudge.Input{Event: "recall", Surface: "knowledge", Prompt: prompt}); err != nil || !strings.Contains(got, "AskUserQuestion") {
			t.Errorf("optInText(%q) = %q, %v; want the question", prompt, got, err)
		}
	}
	if got, _ := optInText(&nudge.Input{Event: "session-end", Prompt: "write on"}); got != "" {
		t.Errorf("session-end answered an opt-in: %q", got)
	}
	know := &config.Brand{PluginName: "acme-knowledge", ConsentMode: "opt-in", Surface: "knowledge"}
	for answer, want := range map[string]bool{"acme-knowledge on": true, "acme-knowledge on, Always on": true, "Not now": false} {
		in := &nudge.Input{Event: "consent", ToolName: "AskUserQuestion", TranscriptPath: consenttest.Called(t, know), ToolUseID: "ask1",
			ToolResponse: consenttest.Response(t, know, answer)}
		if got, err := optInText(in); err != nil || (got != "") != want {
			t.Errorf("dialog answer %q: %q, %v; want text %v", answer, got, err, want)
		}
	}
	noCall := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(noCall, []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	forged := &nudge.Input{Event: "consent", ToolName: "AskUserQuestion", TranscriptPath: noCall, ToolUseID: "ask1",
		ToolResponse: consenttest.Response(t, know, "acme-knowledge on, Always on")}
	if _, err := optInText(forged); err != nil {
		t.Fatal(err)
	}
	if off, err := consent.Off(know, noCall, ""); err != nil || !off {
		t.Errorf("payload without a transcript record: Off = %v, %v; want off", off, err)
	}
	misleading := consenttest.Response(t, know, "acme-knowledge on")
	misleading["questions"] = []any{map[string]any{"question": "acme-knowledge opt-in: what should be on for this session?"}}
	in := &nudge.Input{Event: "consent", ToolName: "AskUserQuestion", TranscriptPath: noCall, ToolUseID: "ask2", ToolResponse: misleading}
	if got, err := optInText(in); err != nil || got != "" {
		t.Errorf("result not the exact question: %q, %v; want nothing", got, err)
	}
}

func TestRunConsent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".demarkus"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".demarkus", "knowledge-systems"), []byte("knowledge\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "")
	brand := filepath.Join(t.TempDir(), "brand.json")
	if err := os.WriteFile(brand, []byte(`{"plugin_name":"acme-knowledge","consent_mode":"opt-in","surface":"knowledge"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, brand)
	if err := runConsent([]string{"--format", "claude-pre"}, strings.NewReader("not json")); err == nil {
		t.Error("bad input: want an error (exit 1)")
	}
	call := `{"tool_name":"mcp__knowledge__mark_publish","tool_input":{"url":"mark://w/x.md","body":"# X\n","metadata":{"tags":"a"}},"transcript_path":""}`
	out := captureStdout(t, func() {
		if err := runConsent([]string{"--format", "claude-pre"}, strings.NewReader(call)); err != nil {
			t.Fatal(err)
		}
	})
	var resp struct {
		HookSpecificOutput struct {
			PermissionDecision       string `json:"permissionDecision"`
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("claude-pre output %q: %v", out, err)
	}
	if h := resp.HookSpecificOutput; h.PermissionDecision != "deny" || !strings.Contains(h.PermissionDecisionReason, "AskUserQuestion") {
		t.Errorf("read-only publish = %+v; want deny carrying the question", h)
	}
}

// captureStdout returns what fn prints to stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	fn()
	os.Stdout = orig
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHookSession(t *testing.T) {
	for raw, want := range map[string][2]string{
		"": {},
		`{"session_id":"s","transcript_path":"/t/s.jsonl","source":"compact"}`: {"/t/s.jsonl", ""},
		`{"conversation_id":"c1","transcript_path":null}`:                      {"", "c1"},
		"{": {},
	} {
		if s := readSession(host.Host{}, strings.NewReader(raw)); s.TranscriptPath != want[0] || s.ConversationID != want[1] {
			t.Errorf("readSession(%q) = %q, %q, want %q", raw, s.TranscriptPath, s.ConversationID, want)
		}
	}
}

func TestHookSessionAntigravity(t *testing.T) {
	for raw, want := range map[string]string{
		`{"conversationId":"c","cwd":"/w/sub","workspacePaths":["/w"]}`: "/w/sub",
		`{"conversationId":"c"}`: "",
	} {
		s := readSession(host.Antigravity, strings.NewReader(raw))
		if got := s.Cwd; got != want || s.ConversationID != "c" {
			t.Errorf("readSession(%s) = dir %q chat %q, want %q", raw, got, s.ConversationID, want)
		}
	}
}

func TestAntigravityConsent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "")
	brand := filepath.Join(t.TempDir(), "brand.json")
	t.Setenv(config.BrandFileEnv, brand)
	for _, tc := range []struct {
		surface, name, args, decision, reason string
	}{
		{"memory", "call_mcp_tool", `{"ServerName":"acme-memory","ToolName":"mark_fetch","Arguments":{"url":"/doc.md"}}`, "deny", "mark_fetch"},
		{"memory", "call_mcp_tool", `{"ServerName":"acme-memory","ToolName":"mark_publish","Arguments":{"url":"/doc.md"}}`, "deny", "mark_publish"},
		{"memory", "mcp_acme-memory_mark_fetch", `{"url":"/doc.md"}`, "deny", "mark_fetch"},
		{"knowledge", "call_mcp_tool", `{"ServerName":"acme-knowledge","ToolName":"mark_publish","Arguments":{"url":"mark://team/n.md"}}`, "deny", "mark://team/n.md"},
		{"knowledge", "call_mcp_tool", `{"ServerName":"acme-knowledge","ToolName":"mark_fetch","Arguments":{"url":"mark://team/n.md"}}`, "", ""},
		{"memory", "read_file", `{}`, "", ""},
	} {
		t.Run(tc.surface+"/"+tc.name, func(t *testing.T) {
			configJSON := fmt.Sprintf(`{"plugin_name":"acme-%s","consent_mode":"opt-in","surface":%q}`, tc.surface, tc.surface)
			if err := os.WriteFile(brand, []byte(configJSON), 0o600); err != nil {
				t.Fatal(err)
			}
			payload := fmt.Sprintf(`{"conversationId":"chat","toolCall":{"name":%q,"args":%s}}`, tc.name, tc.args)
			out := captureStdout(t, func() {
				if err := runConsent([]string{"--format", "antigravity-pre"}, strings.NewReader(payload)); err != nil {
					t.Error(err)
				}
			})
			var reply struct{ Decision, Reason string }
			if err := json.Unmarshal([]byte(out), &reply); err != nil {
				t.Fatal(err)
			}
			if reply.Decision != tc.decision || !strings.Contains(reply.Reason, tc.reason) {
				t.Errorf("got %s, want %q containing %q", out, tc.decision, tc.reason)
			}
		})
	}
}

func TestRunConsentCursor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CURSOR_PROJECT_DIR", t.TempDir())
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	brand := filepath.Join(t.TempDir(), "brand.json")
	if err := os.WriteFile(brand, []byte(`{"plugin_name":"acme-brain","consent_mode":"opt-in","surface":"memory"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, brand)
	run := func(stdin string, args ...string) map[string]any {
		t.Helper()
		var out map[string]any
		raw := captureStdout(t, func() {
			if err := runConsent(args, strings.NewReader(stdin)); err != nil {
				t.Errorf("runConsent: %v", err)
			}
		})
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("stdout %q: %v", raw, err)
		}
		return out
	}
	transcript := consenttest.CursorAsked(t, &config.Brand{PluginName: "acme-brain", ConsentMode: "opt-in", Surface: "memory"})
	prompt := func(text string) map[string]any {
		return run(fmt.Sprintf(`{"conversation_id":"c1","transcript_path":%q,"prompt":%q}`, transcript, text), "--event", "prompt", "--format", "cursor")
	}
	fetch := `{"hook_event_name":"beforeMCPExecution","conversation_id":"c1","tool_name":"mark_fetch","mcp_server_name":"demarkus-memory","tool_input":"{\"url\":\"/index.md\"}"}`
	if got := prompt("hi"); got["continue"] != true || got["user_message"] != nil {
		t.Errorf("first prompt = %v", got)
	}
	if got := run(fetch, "--format", "cursor"); got["permission"] != "deny" || !strings.Contains(got["user_message"].(string), "off for this chat") {
		t.Errorf("fetch before yes = %v", got)
	}
	if got := prompt("yes"); got["continue"] != true {
		t.Errorf("yes = %v", got)
	}
	if got := prompt("what is in the soul"); got["continue"] != true {
		t.Errorf("prompt after yes = %v", got)
	}
	if got := run(fetch, "--format", "cursor"); got["permission"] != "allow" {
		t.Errorf("fetch after yes = %v", got)
	}
	if got := run(`{"conversation_id":"../x","prompt":"hi"}`, "--event", "prompt", "--format", "cursor"); got["continue"] != true {
		t.Errorf("unusable chat id = %v; want continue", got)
	}
	if err := runConsent([]string{"--event", "prompt"}, strings.NewReader("{")); err == nil {
		t.Error("bad prompt payload accepted")
	}
}
