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

func TestHookMatchersNameTheStoreWrites(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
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
		"plugins/claude-code/hooks/run.sh",
		"plugins/opencode-memory/src/runtime.ts",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		var found [][]string
		for line := range strings.SplitSeq(string(raw), "\n") {
			if strings.Contains(line, "cursor memory activity") {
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

func TestPiProxyKnowsEveryTool(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "plugins", "pi-memory", "src", "plugin.ts"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`STORE_TOOL = /\(\?:\^\|_\)\(mark_\(\?:([a-z_|]+)\)\)\$/`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("no STORE_TOOL pattern")
	}
	got := strings.Split(m[1], "|")
	slices.Sort(got)
	want := make([]string, 0, len(toolvocab.Known))
	for tool := range toolvocab.Known {
		want = append(want, strings.TrimPrefix(tool, toolvocab.Prefix))
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("STORE_TOOL names %v, want %v", got, want)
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
		if strings.HasSuffix(h.Command, "/run.sh cursor memory recall-first") {
			matcher = regexp.MustCompile(h.Matcher)
		}
	}
	if matcher == nil {
		t.Fatal("no beforeMCPExecution entry runs recall-first")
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

func TestWriteHooksMatchOnlyWholeToolNames(t *testing.T) {
	for _, plugin := range []string{"claude-code", "claude-code-knowledge", "cursor-memory", "cursor-knowledge"} {
		file, event := ".claude-plugin/plugin.json", "PreToolUse"
		prefixes := []string{"mcp__demarkus-memory__"}
		if strings.HasPrefix(plugin, "cursor") {
			file, event = "hooks/hooks.json", "beforeMCPExecution"
			prefixes = append(prefixes, "", "MCP:", "team_")
		}
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "plugins", plugin, file))
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			Hooks map[string][]struct{ Matcher string } `json:"hooks"`
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		var re *regexp.Regexp
		for _, hook := range manifest.Hooks[event] {
			if strings.Contains(hook.Matcher, "archive") {
				re = regexp.MustCompile(hook.Matcher)
			}
		}
		if re == nil {
			t.Fatalf("%s: no write matcher", plugin)
		}
		for _, prefix := range prefixes {
			for tool := range mcpfmt.StoreWriteTools {
				if !re.MatchString(prefix+tool) || re.MatchString(prefix+"book"+tool) || re.MatchString(prefix+tool+"_preview") {
					t.Errorf("%s: %q mismatches %q or a near miss", plugin, re, prefix+tool)
				}
			}
		}
	}
}
