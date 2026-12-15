package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/protocol/toolvocab"
)

// Every host's write hook names exactly the tools the gate holds: a verb
// added to mcpfmt.StoreWriteTools without its matcher would skip the gate.
func TestHookMatchersNameTheStoreWrites(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..") // this package's repo root
	want := make([]string, 0, len(mcpfmt.StoreWriteTools))
	for tool := range mcpfmt.StoreWriteTools {
		want = append(want, strings.TrimPrefix(tool, "mark_"))
	}
	slices.Sort(want)
	verbs := regexp.MustCompile(`mark_\((?:\?:)?([a-z_|]+)\)|mark_publish(?:\|mark_[a-z_]+)+`)
	for _, file := range []string{
		"plugins/claude-code/.claude-plugin/plugin.json",
		"plugins/claude-code-knowledge/.claude-plugin/plugin.json",
		"plugins/cursor-memory/hooks/hooks.json",
		"plugins/cursor-knowledge/hooks/hooks.json",
		"plugins/antigravity-memory/hooks.json",
		"plugins/codex-memory/hooks/hooks.json",
		"plugins/antigravity-knowledge/hooks.json",
		"plugins/codex-knowledge/hooks/hooks.json",
		"plugins/antigravity-memory/hooks/gate-pre.sh",
		"plugins/antigravity-knowledge/hooks/gate-pre.sh",
		"plugins/opencode-memory/src/taint.ts",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		var found [][]string
		for line := range strings.SplitSeq(string(raw), "\n") {
			// Cursor's after-hook tracks journal activity, not the gate.
			if strings.Contains(line, "mark-activity") {
				continue
			}
			found = append(found, verbs.FindAllStringSubmatch(line, -1)...)
		}
		if len(found) == 0 {
			t.Errorf("%s: no write matcher", file)
		}
		for _, m := range found {
			list := m[1]
			if list == "" {
				list = strings.ReplaceAll(m[0], "mark_", "")
			}
			got := strings.Split(list, "|")
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s: matcher %q names %v, want %v", file, m[0], got, want)
			}
		}
	}
}

func TestCursorRecallMatcherCoversEverySoulRead(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "plugins", "cursor-memory", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks struct {
			Before []struct{ Command, Matcher string } `json:"beforeMCPExecution"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var matcher *regexp.Regexp
	for _, h := range doc.Hooks.Before {
		if strings.HasSuffix(h.Command, "/recall.sh") {
			matcher = regexp.MustCompile(h.Matcher)
		}
	}
	if matcher == nil {
		t.Fatal("no beforeMCPExecution entry runs recall.sh")
	}
	for tool := range toolvocab.Consult {
		if !matcher.MatchString("MCP:" + tool) {
			t.Errorf("recall matcher %q misses the soul read %s", matcher, tool)
		}
	}
	for tool := range mcpfmt.StoreWriteTools {
		if matcher.MatchString("MCP:" + tool) {
			t.Errorf("recall matcher %q runs on the write %s", matcher, tool)
		}
	}
}
