package gate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent/consenttest"
)

// consentBrand points the gate at an opt-in brand of surface.
func consentBrand(t *testing.T, plugin, surface string) config.Brand {
	t.Helper()
	path := filepath.Join(t.TempDir(), "brand.json")
	body := `{"plugin_name":"` + plugin + `","consent_mode":"opt-in","surface":"` + surface + `","mcp_server_key":"memory"}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, path)
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	return config.Brand{PluginName: plugin, ConsentMode: "opt-in", Surface: surface}
}

// typedTranscript is a transcript whose user typed prompt.
func typedTranscript(t *testing.T, prompt string) string {
	t.Helper()
	line := `{"type":"user","isSidechain":false,"turnOrigin":"human","message":{"role":"user","content":"` + prompt + `"}}` + "\n"
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var consentPublish = map[string]any{"url": "/x.md", "body": "# X\n", "metadata": map[string]any{"tags": "a"}}

func TestConsentMemory(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n", "knowledge-systems": "knowledge\n"})
	b := consentBrand(t, "acme-brain", "memory")
	off := typedTranscript(t, "memory on")
	on := consenttest.Answered(t, &b, "acme-brain on")

	for _, verb := range []string{"fetch", "lookup", "publish", "append"} {
		d := Consent(&Input{ToolName: "mcp__demarkus-memory__mark_" + verb, ToolInput: consentPublish, TranscriptPath: off})
		if d.Decision != "block" || !strings.Contains(d.Reason, "acme-brain memory is off") || !strings.Contains(d.Reason, "Ask the user now: call AskUserQuestion") {
			t.Errorf("memory off, %s = %q (%s); want block carrying the question", verb, d.Decision, d.Reason)
		}
		if d := Consent(&Input{ToolName: "mcp__demarkus-memory__mark_" + verb, ToolInput: consentPublish, TranscriptPath: on}); d.Decision == "block" {
			t.Errorf("memory on, %s blocked: %s", verb, d.Reason)
		}
	}
	declined := consenttest.Answered(t, &b, "Not now")
	if d := Consent(&Input{ToolName: "mcp__demarkus-memory__mark_fetch", TranscriptPath: declined}); d.Decision != "block" ||
		!strings.Contains(d.Reason, "already asked this session") || strings.Contains(d.Reason, "AskUserQuestion") {
		t.Errorf("after Not now = %q (%s); want block without the question", d.Decision, d.Reason)
	}
	// A memory brand leaves knowledge writes to its sibling.
	if d := Consent(&Input{ToolName: "mcp__knowledge__mark_publish", ToolInput: consentPublish, TranscriptPath: off}); d.Decision == "block" {
		t.Errorf("memory brand gated a knowledge write: %s", d.Reason)
	}
	// A joined memory whose slug holds "__" is gated too.
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n", "souls": "archive__team\tmark://a.example:6309\tfalse\t-\n"})
	if d := Consent(&Input{ToolName: "mcp__archive__team__mark_fetch", ToolInput: consentPublish, TranscriptPath: off}); d.Decision != "block" || strings.Contains(d.Reason, "not a known store") {
		t.Errorf("memory off, archive__team fetch = %q (%s); want block as a memory", d.Decision, d.Reason)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "on")
	if d := Consent(&Input{ToolName: "mcp__demarkus-memory__mark_fetch", ToolInput: consentPublish, TranscriptPath: off}); d.Decision == "block" {
		t.Errorf("knob on, fetch blocked: %s", d.Reason)
	}
}

func TestConsentKnowledge(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n", "knowledge-systems": "knowledge\n"})
	b := consentBrand(t, "acme-knowledge", "knowledge")
	off := typedTranscript(t, "write on")
	publish := map[string]any{"url": "mark://w/x.md", "body": "# X\n", "metadata": map[string]any{"tags": "a"}}

	d := Consent(&Input{ToolName: "mcp__knowledge__mark_publish", ToolInput: publish, TranscriptPath: off})
	if d.Decision != "block" || !strings.Contains(d.Reason, "acme-knowledge is read-only") || !strings.Contains(d.Reason, "mark://w/x.md") ||
		!strings.Contains(d.Reason, "Ask the user now: call AskUserQuestion") || !strings.Contains(d.Reason, "Off now. Publish") {
		t.Errorf("read-only publish = %q (%s); want block", d.Decision, d.Reason)
	}
	for name, in := range map[string]*Input{
		"fetch":           {ToolName: "mcp__knowledge__mark_fetch", ToolInput: map[string]any{"url": "mark://w/x.md"}},
		"promote dry run": {ToolName: "mcp__knowledge__mark_promote", ToolInput: map[string]any{"phase": "dry_run"}},
		"curate report":   {ToolName: "mcp__knowledge__mark_curate", ToolInput: map[string]any{"url": "mark://w/x.md"}},
		"memory write":    {ToolName: "mcp__demarkus-memory__mark_publish", ToolInput: consentPublish},
	} {
		in.TranscriptPath = off
		if d := Consent(in); d.Decision == "block" {
			t.Errorf("read-only %s blocked: %s", name, d.Reason)
		}
	}
	declined := consenttest.Answered(t, &b, "Not now")
	if d := Consent(&Input{ToolName: "mcp__knowledge__mark_publish", ToolInput: publish, TranscriptPath: declined}); d.Decision != "block" ||
		!strings.Contains(d.Reason, "already asked this session") || strings.Contains(d.Reason, "AskUserQuestion") {
		t.Errorf("publish after Not now = %q (%s); want block without the question", d.Decision, d.Reason)
	}
	on := consenttest.Answered(t, &b, "acme-knowledge on")
	if d := Consent(&Input{ToolName: "mcp__knowledge__mark_append", ToolInput: map[string]any{"url": "mark://w/x.md", "body": "x"}, TranscriptPath: on}); d.Decision == "block" {
		t.Errorf("writes on, append blocked: %s", d.Reason)
	}
	if d := Consent(&Input{ToolName: "mcp__knowledge__mark_append", ToolInput: map[string]any{"url": "mark://w/x.md", "body": "x"}, TranscriptPath: t.TempDir()}); d.Decision != "block" || !strings.Contains(d.Reason, "consent unchecked") {
		t.Errorf("unreadable transcript = %q (%s); want block", d.Decision, d.Reason)
	}
}

// Every shape that reaches a memory store waits for consent.
func TestConsentMemoryShapes(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n", "knowledge-systems": "knowledge\n", "souls": "team\tmark://team.example:6309\t0\t-\n"})
	consentBrand(t, "acme-brain", "memory")
	off := typedTranscript(t, "hello")
	for name, in := range map[string]*Input{
		"own server, alias unrecorded": {ToolName: "mcp__plugin_acme-brain_memory__mark_fetch", ToolInput: map[string]any{"url": "/x.md"}},
		"remote soul":                  {ToolName: "mcp__team__mark_lookup", ToolInput: map[string]any{"query": "x"}},
		"unknown verb":                 {ToolName: "mcp__demarkus-memory__mark_search", ToolInput: map[string]any{}},
		"read resource":                {ToolName: "ReadMcpResourceTool", ToolInput: map[string]any{"server": "plugin:acme-brain:demarkus-memory", "uri": "mark://localhost:6309/index.md"}},
		"read own resource":            {ToolName: "ReadMcpResourceTool", ToolInput: map[string]any{"server": "plugin:acme-brain:memory", "uri": "mark://localhost:6309/index.md"}},
		"list every resource":          {ToolName: "ListMcpResourcesTool", ToolInput: map[string]any{}},
		"unregistered soul":            {ToolName: "mcp__teamsoul__mark_fetch", ToolInput: map[string]any{"url": "/x.md"}},
		"unregistered resource":        {ToolName: "ReadMcpResourceTool", ToolInput: map[string]any{"server": "teamsoul", "uri": "mark://x/index.md"}},
	} {
		in.TranscriptPath = off
		if d := Consent(in); d.Decision != "block" {
			t.Errorf("%s: %q (%s); want block", name, d.Decision, d.Reason)
		}
	}
	for name, in := range map[string]*Input{
		"knowledge resource": {ToolName: "ReadMcpResourceTool", ToolInput: map[string]any{"server": "knowledge", "uri": "mark://w/x.md"}},
		"other tool":         {ToolName: "Bash", ToolInput: map[string]any{"command": "ls"}},
		"other mcp tool":     {ToolName: "mcp__github__search", ToolInput: map[string]any{}},
	} {
		in.TranscriptPath = off
		if d := Consent(in); d.Decision == "block" {
			t.Errorf("%s blocked: %s", name, d.Reason)
		}
	}
}

// Consent blocks when brand.json cannot say what to check.
func TestConsentUnchecked(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n"})
	path := filepath.Join(t.TempDir(), "brand.json")
	fetch := &Input{ToolName: "mcp__demarkus-memory__mark_fetch", ToolInput: map[string]any{"url": "/x.md"}}
	for _, body := range []string{"{", `{"plugin_name":"acme-brain"}`, `{"plugin_name":"acme-brain","consent_mode":"opt-in"}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(config.BrandFileEnv, path)
		if d := Consent(fetch); d.Decision != "block" || !strings.Contains(d.Reason, "consent unchecked") {
			t.Errorf("brand %s: %q (%s); want block", body, d.Decision, d.Reason)
		}
	}
}

// The write gate leaves consent to the consent hook.
func TestEvaluateIgnoresConsent(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n"})
	consentBrand(t, "acme-brain", "memory")
	if d := mustEval(t, &Input{ToolName: "mcp__demarkus-memory__mark_fetch", ToolInput: map[string]any{"url": "/x.md"}}); d.Decision != "allow" {
		t.Errorf("gate fetch = %q (%s); want allow", d.Decision, d.Reason)
	}
}

// An unregistered server counts as a store.
func TestConsentUnknownServer(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n"})
	consentBrand(t, "acme-knowledge", "knowledge")
	path := filepath.Join(t.TempDir(), "brand.json")
	body := `{"plugin_name":"acme-knowledge","consent_mode":"opt-in","surface":"knowledge","consent_plugins":{"knowledge":"acme-knowledge","memory":"acme-brain"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, path)
	off := typedTranscript(t, "hello")
	d := Consent(&Input{ToolName: "mcp__acme-broker__mark_publish", ToolInput: consentPublish, TranscriptPath: off})
	if d.Decision != "block" || !strings.Contains(d.Reason, "not a known store") {
		t.Errorf("unregistered knowledge write = %q (%s); want block", d.Decision, d.Reason)
	}
	for name, tool := range map[string]string{
		"sibling memory":        "mcp__plugin_acme-brain_memory__mark_publish",
		"local memory":          "mcp__demarkus-memory__mark_publish",
		"unregistered, a fetch": "mcp__acme-broker__mark_fetch",
	} {
		in := &Input{ToolName: tool, ToolInput: consentPublish, TranscriptPath: off}
		if strings.HasSuffix(tool, "fetch") {
			in.ToolInput = map[string]any{"url": "/x.md"}
		}
		if d := Consent(in); d.Decision == "block" {
			t.Errorf("%s blocked: %s", name, d.Reason)
		}
	}
}

func TestConsentCursorChat(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n", "knowledge-systems": "knowledge\n"})
	b := consentBrand(t, "acme-brain", "memory")
	t.Setenv("CURSOR_PROJECT_DIR", t.TempDir())
	const chat = "8a07d1d8-0996-42cc-aa91-1e688e8c58fa"
	call := func(server, tool string) Decision {
		return Consent(&Input{ToolName: tool, McpServerName: server, ToolInput: consentPublish, ConversationID: chat, GenerationID: "g1"})
	}
	for _, server := range []string{"demarkus-memory", "plugin-acme-brain-memory"} {
		d := call(server, "mark_fetch")
		if d.Decision != "block" || !strings.Contains(d.Reason, "acme-brain memory is off for this chat") || !strings.Contains(d.Reason, "Ask the user exactly this, alone in your message, then stop and wait: acme-brain opt-in:") {
			t.Errorf("%s before opt-in = %q (%s); want block with the question, all this turn", server, d.Decision, d.Reason)
		}
	}
	later := Consent(&Input{ToolName: "mark_fetch", McpServerName: "demarkus-memory", ConversationID: chat, GenerationID: "g2"})
	if later.Decision != "block" || !strings.Contains(later.Reason, "already asked in this chat") || strings.Contains(later.Reason, "acme-brain opt-in:") {
		t.Errorf("a later turn's refusal = %q (%s); want block, no re-ask", later.Decision, later.Reason)
	}
	if err := consent.Prompt(&b, &consent.ChatPrompt{Chat: chat, Transcript: consenttest.CursorAsked(t, &b), Text: "yes"}); err != nil {
		t.Fatalf("yes: %v", err)
	}
	for _, tool := range []string{"mark_fetch", "mark_publish"} {
		if d := call("demarkus-memory", tool); d.Decision == "block" {
			t.Errorf("%s after yes blocked: %s", tool, d.Reason)
		}
	}
	if d := Consent(&Input{ToolName: "mark_fetch", McpServerName: "demarkus-memory", ConversationID: "../x"}); d.Decision != "block" || !strings.Contains(d.Reason, "consent unchecked") {
		t.Errorf("bad chat id = %q (%s); want unchecked block", d.Decision, d.Reason)
	}
}

func TestConsentCursorUnsavedAlways(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n", "knowledge-systems": "knowledge\n"})
	b := consentBrand(t, "acme-brain", "memory")
	t.Setenv("CURSOR_PROJECT_DIR", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	const chat = "8a07d1d8-0996-42cc-aa91-1e688e8c58fb"
	if err := consent.Prompt(&b, &consent.ChatPrompt{Chat: chat, Transcript: consenttest.CursorAsked(t, &b), Text: "always"}); !errors.Is(err, consent.ErrChatOnly) {
		t.Fatalf("always without a project: %v; want ErrChatOnly", err)
	}
	call := func() Decision {
		return Consent(&Input{ToolName: "mark_fetch", McpServerName: "demarkus-memory", ConversationID: chat, GenerationID: "g1"})
	}
	t.Run("unwritable record", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes every directory")
		}
		dir := filepath.Join(os.Getenv("HOME"), ".demarkus", "consent", "chats", chat)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		d := call()
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if d.Decision != "block" || !strings.Contains(d.Reason, "could not be cleared") || strings.Contains(d.Reason, "once") || strings.Contains(d.Reason, "retry") {
			t.Errorf("unwritable record = %q (%s); want a block without once or retry", d.Decision, d.Reason)
		}
	})
	if d := call(); d.Decision != "block" || !strings.Contains(d.Reason, "acme-brain refused mcp__demarkus-memory__mark_fetch once: the user's always was not saved") || !strings.Contains(d.Reason, "then retry the call") {
		t.Errorf("first call = %q (%s); want a one-time block with the notice", d.Decision, d.Reason)
	}
	if d := call(); d.Decision != "allow" {
		t.Errorf("second call = %q (%s); want allow", d.Decision, d.Reason)
	}
}
