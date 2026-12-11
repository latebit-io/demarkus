package consent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

var (
	memoryBrand    = config.Brand{PluginName: "acme-brain", ConsentMode: OptIn, Surface: Memory}
	knowledgeBrand = config.Brand{PluginName: "acme-knowledge", ConsentMode: OptIn, Surface: Knowledge}
	familyBrand    = config.Brand{PluginName: "acme-knowledge", ConsentMode: OptIn, Surface: Knowledge,
		ConsentPlugins: map[string]string{Memory: "acme-brain", Knowledge: "acme-knowledge"}}
)

// isolate empties ~/.demarkus and the consent env knobs.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("CURSOR_PROJECT_DIR", "")
	return home
}

// record writes a transcript line as Claude Code does.
func record(t *testing.T, fields map[string]any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// typed is a string-content user turn from origin.
func typed(t *testing.T, origin, content string) string {
	return record(t, map[string]any{"type": "user", "isSidechain": false, "turnOrigin": origin,
		"message": map[string]any{"role": "user", "content": content}})
}

// given reports b's store on for transcript.
func given(b *config.Brand, transcript string) (bool, error) {
	v, err := Read(b, transcript)
	if err != nil {
		return false, err
	}
	return v.On(b.Surface)
}

func transcript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Typed text never counts: only a dialog answer does.
func TestGivenIgnoresTyped(t *testing.T) {
	isolate(t)
	command := "<command-message>acme-brain:on</command-message>\n<command-name>/acme-brain:on</command-name>"
	for name, line := range map[string]string{
		"typed phrase":  typed(t, "human", "memory on"),
		"typed command": typed(t, "human", command),
		"queued prompt": record(t, map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "queued_command", "origin": map[string]any{"kind": "human"}, "commandMode": "prompt", "prompt": "memory on"}}),
	} {
		if got, err := given(&memoryBrand, transcript(t, line)); err != nil || got {
			t.Errorf("%s: given = %v, %v; want false", name, got, err)
		}
	}
}

func TestGivenSubagentsIgnored(t *testing.T) {
	isolate(t)
	path := transcript(t, typed(t, "human", "hello"))
	subs := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	if err := os.MkdirAll(subs, 0o700); err != nil {
		t.Fatal(err)
	}
	answered := askLine(t, "a1", exact()) + answerLine(t, "a1", "user_temporary", exact(), map[string]any{question: "acme-brain on"})
	if err := os.WriteFile(filepath.Join(subs, "agent-a.jsonl"), []byte(answered), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := given(&memoryBrand, path); err != nil || got {
		t.Errorf("subagent answer: given = %v, %v; want false", got, err)
	}
}

func TestGivenKnob(t *testing.T) {
	home := isolate(t)
	if got, err := given(&memoryBrand, ""); err != nil || got {
		t.Fatalf("no knob, no transcript: given = %v, %v; want false", got, err)
	}
	if got, err := given(&memoryBrand, filepath.Join(t.TempDir(), "absent.jsonl")); err != nil || got {
		t.Errorf("missing transcript: given = %v, %v; want false, no error", got, err)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "on")
	if got, err := given(&memoryBrand, ""); err != nil || !got {
		t.Errorf("env knob: given = %v, %v; want true", got, err)
	}
	if got, err := given(&knowledgeBrand, ""); err != nil || got {
		t.Errorf("memory knob turned knowledge on: %v, %v", got, err)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	dir := filepath.Join(home, ".demarkus")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-knowledge.consent"), []byte("on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := given(&knowledgeBrand, ""); err != nil || !got {
		t.Errorf("file knob: given = %v, %v; want true", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin-knowledge.consent"), []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := given(&knowledgeBrand, ""); err != nil || got {
		t.Errorf("file knob off: given = %v, %v; want false", got, err)
	}
}

func TestGivenUnreadable(t *testing.T) {
	isolate(t)
	if _, err := given(&memoryBrand, t.TempDir()); err == nil {
		t.Error("a directory as transcript: want an error")
	}
}

func TestFamilyServer(t *testing.T) {
	b := familyBrand
	for server, want := range map[string]bool{
		"plugin_acme-brain_memory":           true,
		"plugin_acme-brain_demarkus-memory":  true,
		"plugin_acme-brain-x_memory":         false,
		"plugin_acme_memory":                 false,
		"acme-brain":                         false,
		"plugin_acme-knowledge_acme-brain_x": false,
	} {
		if got := FamilyServer(&b, Memory, server); got != want {
			t.Errorf("FamilyServer(%q) = %v, want %v", server, got, want)
		}
	}
	if FamilyServer(&memoryBrand, Knowledge, "plugin_acme-knowledge_x") {
		t.Error("no sibling: matched")
	}
}

func TestOff(t *testing.T) {
	isolate(t)
	plain := memoryBrand
	plain.ConsentMode = ""
	if off, err := Off(&plain, "", ""); err != nil || off {
		t.Errorf("no consent mode: Off = %v, %v; want false", off, err)
	}
	if off, err := Off(&memoryBrand, "", ""); err != nil || !off {
		t.Errorf("not asked: Off = %v, %v; want true", off, err)
	}
	path := transcript(t, askLine(t, "a1", exact()), answerLine(t, "a1", "user_temporary", exact(), map[string]any{question: "acme-brain on"}))
	if off, err := Off(&memoryBrand, path, ""); err != nil || off {
		t.Errorf("dialog opt-in: Off = %v, %v; want false", off, err)
	}
}
