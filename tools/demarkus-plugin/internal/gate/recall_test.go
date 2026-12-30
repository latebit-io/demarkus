package gate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent/consenttest"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

const soulLookup = "mcp__soul__mark_lookup"

type recallProbe struct {
	calls int
	root  string
	err   error
}

var recallStub *recallProbe

func (p *recallProbe) target(*Input) (store, root string, err error) {
	p.calls++
	return "soul", p.root, p.err
}

func recallHome(t *testing.T) *recallProbe {
	t.Helper()
	gateHome(t)
	t.Setenv("DEMARKUS_RECALL_FIRST", "")
	recallStub = &recallProbe{root: "/demarkus/"}
	return recallStub
}

func recall(in *Input) (Decision, error) { return recallFirst(in, recallStub.target) }

func sessionCall(tool string) *Input { return &Input{ToolName: tool, SessionID: "session-1"} }

func mustRecall(t *testing.T, in *Input) Decision {
	t.Helper()
	d, err := recall(in)
	if err != nil {
		t.Fatalf("RecallFirst(%s): %v", in.ToolName, err)
	}
	return d
}

func TestRecallFirstRefusesTheFirstCall(t *testing.T) {
	recallHome(t)
	d := mustRecall(t, sessionCall("Bash"))
	if d.Decision != "block" {
		t.Fatalf("first call with no soul read = %q, want block", d.Decision)
	}
	for _, want := range []string{"Recall first", "mark_lookup `/demarkus/` and `/` in store `soul`", "retry"} {
		if !strings.Contains(d.Reason, want) {
			t.Errorf("reason %q lacks %q", d.Reason, want)
		}
	}
	for _, tool := range []string{"Bash", "Read", "mcp__jira__search"} {
		if d := mustRecall(t, sessionCall(tool)); d.Decision != "allow" {
			t.Fatalf("%s after the refusal = %q, want allow", tool, d.Decision)
		}
	}
	if d := mustRecall(t, &Input{ToolName: "Bash", SessionID: "session-2"}); d.Decision != "block" {
		t.Fatalf("another session's first call = %q, want block", d.Decision)
	}
}

func TestRecallFirstAtTheStoreRootNamesOneScope(t *testing.T) {
	recallHome(t).root = "/"
	if d, want := mustRecall(t, sessionCall("Bash")), "mark_lookup `/` in store `soul`"; !strings.Contains(d.Reason, want) {
		t.Errorf("reason %q lacks %q", d.Reason, want)
	}
}

func TestRecallFirstAllowsAfterASoulRead(t *testing.T) {
	for _, tool := range []string{soulLookup, "mcp__soul__mark_fetch", "mcp__demarkus-memory__mark_lookup", "mcp__plugin_demarkus-memory_demarkus-memory__mark_explore"} {
		t.Run(tool, func(t *testing.T) {
			p := recallHome(t)
			if d := mustRecall(t, sessionCall(tool)); d.Decision != "allow" {
				t.Fatalf("soul read = %q, want allow", d.Decision)
			}
			if d := mustRecall(t, sessionCall("Bash")); d.Decision != "allow" {
				t.Fatalf("call after a soul read = %q (%s), want allow", d.Decision, d.Reason)
			}
			if p.calls != 0 {
				t.Fatalf("a recalled session probed its project %d times", p.calls)
			}
		})
	}
}

func TestRecallFirstCallsThatDoNotSettle(t *testing.T) {
	for _, tool := range []string{
		"ToolSearch", "Skill",
		"mcp__knowledge__mark_lookup", "mcp__soul__mark_publish", "mcp__soul__mark_list", "MCP:mark_lookup",
	} {
		t.Run(tool, func(t *testing.T) {
			recallHome(t)
			if d := mustRecall(t, sessionCall(tool)); d.Decision != "allow" {
				t.Fatalf("%s = %q, want allow", tool, d.Decision)
			}
			if d := mustRecall(t, sessionCall("Bash")); d.Decision != "block" {
				t.Fatalf("first work call after %s = %q, want block", tool, d.Decision)
			}
		})
	}
}

func TestRecallFirstNothingToRecall(t *testing.T) {
	p := recallHome(t)
	p.root = ""
	for range 3 {
		if d := mustRecall(t, sessionCall("Bash")); d.Decision != "allow" {
			t.Fatalf("call in a project with no notes = %q, want allow", d.Decision)
		}
	}
	if p.calls != 1 {
		t.Fatalf("the project was probed %d times in one session, want 1", p.calls)
	}
}

func TestRecallFirstProbeErrorAllowsOnce(t *testing.T) {
	p := recallHome(t)
	p.err = errors.New("no project directory")
	if d, err := recall(sessionCall("Bash")); d.Decision != "allow" || err == nil {
		t.Fatalf("failed probe = %q, %v; want allow and an error", d.Decision, err)
	}
	if d := mustRecall(t, sessionCall("Bash")); d.Decision != "allow" || p.calls != 1 {
		t.Fatalf("call after a failed probe = %q with %d probes, want allow and 1", d.Decision, p.calls)
	}
}

func TestRecallFirstOffSwitch(t *testing.T) {
	t.Run("env", func(t *testing.T) {
		p := recallHome(t)
		t.Setenv("DEMARKUS_RECALL_FIRST", "off")
		if d := mustRecall(t, sessionCall("Bash")); d.Decision != "allow" || p.calls != 0 {
			t.Fatalf("env off = %q with %d probes, want allow and 0", d.Decision, p.calls)
		}
	})
	t.Run("file", func(t *testing.T) {
		p := recallHome(t)
		if err := config.SetKnob("plugin-memory.recall-first", "off"); err != nil {
			t.Fatal(err)
		}
		if d := mustRecall(t, sessionCall("Bash")); d.Decision != "allow" || p.calls != 0 {
			t.Fatalf("file off = %q with %d probes, want allow and 0", d.Decision, p.calls)
		}
	})
}

func TestRecallFirstAllowsOnErrors(t *testing.T) {
	for name, in := range map[string]*Input{
		"no session id":        {ToolName: "Bash"},
		"an unsafe session id": {ToolName: "Bash", SessionID: "../x"},
	} {
		t.Run(name, func(t *testing.T) {
			p := recallHome(t)
			if d, err := recall(in); d.Decision != "allow" || err == nil || p.calls != 0 {
				t.Fatalf("%s = %q, %v with %d probes; want allow, an error and 0", name, d.Decision, err, p.calls)
			}
		})
	}
	t.Run("an unwritable record", func(t *testing.T) {
		p := recallHome(t)
		home, err := config.Home()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "firstcall"), []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		if d, err := recall(sessionCall("Bash")); d.Decision != "allow" || err == nil || p.calls != 0 {
			t.Fatalf("unwritable record = %q, %v with %d probes; want allow, an error and 0", d.Decision, err, p.calls)
		}
	})
}

func TestRecallFirstConsentBrandOff(t *testing.T) {
	p := recallHome(t)
	consentBrand(t, "acme-brain", "memory")
	in := &Input{ToolName: "Bash", SessionID: "session-1", TranscriptPath: filepath.Join(t.TempDir(), "none.jsonl")}
	for range 2 {
		if d := mustRecall(t, in); d.Decision != "allow" || p.calls != 0 {
			t.Fatalf("call with memory off = %q with %d probes, want allow and 0", d.Decision, p.calls)
		}
	}
}

func TestRecallFirstOnCursor(t *testing.T) {
	recallHome(t)
	shell := &Input{ToolName: "Shell", ConversationID: "chat-1", GenerationID: "g1"}
	if d := mustRecall(t, shell); d.Decision != "block" {
		t.Fatalf("first call of a chat = %q, want block", d.Decision)
	}
	if d := mustRecall(t, &Input{ToolName: "Read", ConversationID: "chat-1", GenerationID: "g2"}); d.Decision != "allow" {
		t.Fatalf("a later prompt in the chat = %q, want allow", d.Decision)
	}
	read := &Input{ToolName: "mark_lookup", McpServerName: "soul", ConversationID: "chat-2"}
	if d := mustRecall(t, read); d.Decision != "allow" {
		t.Fatalf("soul read = %q, want allow", d.Decision)
	}
	if d := mustRecall(t, &Input{ToolName: "Shell", ConversationID: "chat-2"}); d.Decision != "allow" {
		t.Fatalf("call after a soul read in the chat = %q, want allow", d.Decision)
	}
	prefixed := &Input{ToolName: "MCP:mark_lookup", McpServerName: "soul", ConversationID: "chat-3"}
	if d := mustRecall(t, prefixed); d.Decision != "allow" {
		t.Fatalf("prefixed soul read = %q, want allow", d.Decision)
	}
	if d := mustRecall(t, &Input{ToolName: "Shell", ConversationID: "chat-3"}); d.Decision != "allow" {
		t.Fatalf("call after a prefixed soul read = %q, want allow", d.Decision)
	}
	if d := mustRecall(t, &Input{ToolName: "MCP:mark_lookup", ConversationID: "chat-4"}); d.Decision != "allow" {
		t.Fatalf("prefixed read with no server = %q, want allow", d.Decision)
	}
	if d := mustRecall(t, &Input{ToolName: "Shell", ConversationID: "chat-4"}); d.Decision != "block" {
		t.Fatalf("call after a read with no server = %q, want block: its store is unknown", d.Decision)
	}
}

func TestRecallFirstSharesTheRootConversation(t *testing.T) {
	recallHome(t)
	if d := mustRecall(t, &Input{ToolName: "run_command", ConversationID: "main", RootID: "main"}); d.Decision != "block" {
		t.Fatalf("first call of a conversation = %q, want block", d.Decision)
	}
	if d := mustRecall(t, &Input{ToolName: "run_command", ConversationID: "sub-1", RootID: "main"}); d.Decision != "allow" {
		t.Fatalf("a subagent's first call = %q, want allow: its root was refused already", d.Decision)
	}
}

func TestRecallFirstSoulReadWhileMemoryIsOffDoesNotSettle(t *testing.T) {
	p := recallHome(t)
	b := consentBrand(t, "acme-brain", "memory")
	off := typedTranscript(t, "hello")
	read := &Input{ToolName: "mcp__soul__mark_lookup", SessionID: "session-1", TranscriptPath: off}
	if d := mustRecall(t, read); d.Decision != "allow" {
		t.Fatalf("soul read with memory off = %q, want allow", d.Decision)
	}
	on := consenttest.Answered(t, &b, "acme-brain on")
	if d := mustRecall(t, &Input{ToolName: "Bash", SessionID: "session-1", TranscriptPath: on}); d.Decision != "block" || p.calls != 1 {
		t.Fatalf("first call after opting in = %q with %d probes, want block and 1: the refused read settled nothing", d.Decision, p.calls)
	}
}

func TestRecallFirstUnknownMarkVerbIsNeverRefused(t *testing.T) {
	recallHome(t)
	eager := sessionCall("soul_mark_newverb")
	eager.Names = []string{"mcp__soul__mark_newverb", "mcp__soul_mark__newverb"}
	for _, in := range []*Input{sessionCall("mcp__soul__mark_newverb"), sessionCall("mcp__archive__team__mark_newverb"), sessionCall("mark_newverb"), eager} {
		if d := mustRecall(t, in); d.Decision != "allow" {
			t.Fatalf("%s as the first call = %q, want allow", in.ToolName, d.Decision)
		}
	}
	if d := mustRecall(t, sessionCall("Bash")); d.Decision != "block" {
		t.Fatalf("first other call = %q, want block: an unknown mark verb spent the refusal", d.Decision)
	}
}

func TestRecallFirstSplitMarkNameOnAnotherServer(t *testing.T) {
	recallHome(t)
	in := sessionCall("exchange_get_mark_price")
	in.Names = []string{"mcp__exchange__get_mark_price", "mcp__exchange_get__mark_price", "mcp__exchange_get_mark__price"}
	if d := mustRecall(t, in); d.Decision != "block" {
		t.Fatalf("first call with a mark_ split on no joined store = %q, want block", d.Decision)
	}
}

func TestRecallFirstMarkInANameIsNotAMarkTool(t *testing.T) {
	for i, tool := range []string{"mcp__exchange__get_mark_price", "mcp__mark_notes__search", "soul_mark_newverb", "bookmark_page"} {
		recallHome(t)
		in := &Input{ToolName: tool, SessionID: "session-" + string(rune('a'+i))}
		if d := mustRecall(t, in); d.Decision != "block" {
			t.Errorf("%s as the first call = %q, want block", tool, d.Decision)
		}
	}
}

func TestRecallTarget(t *testing.T) {
	home := setupHome(t, map[string]string{"souls": "soul\tmark://soul.example\t0\t-\nother\tmark://other.example\t0\t-\n"})
	first, second := filepath.Join(home, "first"), filepath.Join(home, "second")
	rows := first + "\tsoul\n" + second + "\tother\n"
	if err := os.WriteFile(filepath.Join(home, ".demarkus", "project-souls"), []byte(rows), 0o644); err != nil {
		t.Fatal(err)
	}
	_, root, err := recallTarget(&Input{WorkspaceRoots: []string{first, second}})
	if root != "" || err == nil || !strings.Contains(err.Error(), "several roots") {
		t.Fatalf("roots bound to different stores = %q, %v; want no root and the ambiguity", root, err)
	}
	if _, root, err := recallTarget(&Input{Cwd: filepath.Join(home, "unbound")}); root != "" || err != nil {
		t.Fatalf("unbound project with no local soul = %q, %v; want no root, no error", root, err)
	}
}

func eagerCall(t *testing.T, name string) *Input {
	t.Helper()
	raw, err := host.Antigravity.Payload([]byte(`{"conversationId":"c-` + name + `","lastUserInput":"q","toolCall":{"name":"mcp_` + name + `","args":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var in Input
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	return &in
}

func TestRecallFirstEagerMarkNamesOnDemarkusServers(t *testing.T) {
	recallHome(t)
	dm := filepath.Join(os.Getenv("HOME"), ".demarkus")
	for name, body := range map[string]string{
		"souls":           "soul\tmark://soul.example\t0\t-\nteam__notes\tmark://team.example\t0\t-\n",
		"promote-targets": "shared /promoted\n",
	} {
		if err := os.WriteFile(filepath.Join(dm, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{
		"demarkus-memory_demarkus-memory_mark_newverb",
		"soul_mark_newverb",
		"team__notes_mark_publish",
		"knowledge_mark_newverb",
		"shared_mark_publish",
	} {
		if d := mustRecall(t, eagerCall(t, name)); d.Decision != "allow" {
			t.Errorf("first call %s = %q, want allow", name, d.Decision)
		}
	}
	if d := mustRecall(t, eagerCall(t, "exchange_get_mark_price")); d.Decision != "block" {
		t.Errorf("first call on a server no store names = %q, want block", d.Decision)
	}
}

func TestRecallFirstStoreLookupErrorAllows(t *testing.T) {
	p := recallHome(t)
	souls := filepath.Join(os.Getenv("HOME"), ".demarkus", "souls")
	if err := os.Remove(souls); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(souls, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := recall(eagerCall(t, "exchange_get_mark_price"))
	if d.Decision != "allow" || err == nil || p.calls != 0 {
		t.Fatalf("unreadable store list = %q, %v with %d probes; want allow, an error and 0", d.Decision, err, p.calls)
	}
}
