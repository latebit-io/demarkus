package nudge

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent/consenttest"
)

// Memory nudges stay silent until the user opts in.
func TestMemoryNudgesWaitForConsent(t *testing.T) {
	setupHome(t, map[string]string{"plugin-memory.conf": "SOUL_DIR=/x\nPORT=6310\nMODE=default\n"})
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	brand := filepath.Join(t.TempDir(), "brand.json")
	if err := os.WriteFile(brand, []byte(`{"plugin_name":"acme-brain","consent_mode":"opt-in","surface":"memory"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, brand)
	transcript := func(prompt string) string {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		line := `{"type":"user","isSidechain":false,"turnOrigin":"human","message":{"role":"user","content":"` + prompt + `"}}` + "\n"
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	off := transcript("memory on")
	on := consenttest.Answered(t, &config.Brand{PluginName: "acme-brain", ConsentMode: "opt-in", Surface: "memory"}, "acme-brain on")
	recall := func(path string) *Input {
		return &Input{Event: "recall", Surface: "memory", Prompt: "did we decide on the cache format?", TranscriptPath: path}
	}
	end := func(path string) *Input {
		return &Input{Event: "session-end", ChangedFiles: true, TranscriptPath: path}
	}
	if eval(t, recall(off)) != "" || eval(t, end(off)) != "" {
		t.Error("memory off: a memory nudge fired")
	}
	if eval(t, recall(on)) == "" || eval(t, end(on)) == "" {
		t.Error("memory on: memory nudges silent")
	}
}
