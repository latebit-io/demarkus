package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

const consultBrandJSON = `{"plugin_name":"acme-knowledge","consult_first":[
	{"source":"Incident tracker","tools":["mcp__incident_io__.*"]},
	{"source":"Slack","tools":["mcp__.*Slack__slack_search_.*","mcp__.*Slack__slack_read_.*"]}]}`

const (
	incidentTool    = "mcp__incident_io__list_incidents"
	knowledgeLookup = "mcp__knowledge__mark_lookup_all"
)

func gateHome(t *testing.T) {
	t.Helper()
	setupHome(t, map[string]string{"knowledge-systems": "knowledge\n", "souls": "soul\tmark://soul.example\t0\t-\n"})
	t.Setenv(config.BrandFileEnv, "")
}

func consultBrand(t *testing.T, body string) {
	t.Helper()
	gateHome(t)
	path := filepath.Join(t.TempDir(), "brand.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, path)
	t.Setenv("DEMARKUS_CONSULT_FIRST", "")
}

func claudeCall(tool, prompt string) *Input {
	return &Input{ToolName: tool, SessionID: "session-1", PromptID: prompt}
}

func mustConsult(t *testing.T, in *Input) Decision {
	t.Helper()
	d, err := ConsultFirst(in)
	if err != nil {
		t.Fatalf("ConsultFirst(%s): %v", in.ToolName, err)
	}
	return d
}

func TestConsultFirstRefusesBeforeARead(t *testing.T) {
	consultBrand(t, consultBrandJSON)
	d := mustConsult(t, claudeCall(incidentTool, "p1"))
	if d.Decision != "block" {
		t.Fatalf("first call with no read = %q, want block", d.Decision)
	}
	for _, want := range []string{"Incident tracker", "knowledge system first", "mark_lookup on this subject"} {
		if !strings.Contains(d.Reason, want) {
			t.Errorf("reason %q lacks %q", d.Reason, want)
		}
	}
	if d := mustConsult(t, claudeCall(incidentTool, "p1")); d.Decision != "allow" {
		t.Fatalf("second call of the turn = %q (%s), want allow", d.Decision, d.Reason)
	}
}

func TestConsultFirstAllowsAfterARead(t *testing.T) {
	consultBrand(t, consultBrandJSON)
	if d := mustConsult(t, claudeCall(knowledgeLookup, "p1")); d.Decision != "allow" {
		t.Fatalf("knowledge read = %q, want allow", d.Decision)
	}
	if d := mustConsult(t, claudeCall(incidentTool, "p1")); d.Decision != "allow" {
		t.Fatalf("call after a read in the turn = %q (%s), want allow", d.Decision, d.Reason)
	}
	if d := mustConsult(t, claudeCall(incidentTool, "p2")); d.Decision != "block" {
		t.Fatalf("call with a read only in an earlier turn = %q, want block", d.Decision)
	}
}

func TestConsultFirstReads(t *testing.T) {
	for tool, covers := range map[string]bool{
		"mcp__knowledge__mark_lookup":          true,
		"mcp__knowledge__mark_fetch":           true,
		"mcp__knowledge__mark_explore":         true,
		"mcp__knowledge__mark_discover":        true,
		"mcp__claude_ai_Acme__mark_lookup_all": true,
		"mcp__kb___mark_lookup":                true,
		"mcp__team__notes__mark_fetch":         true,
		"mcp__uspto__trade_mark_lookup":        false,
		"mcp__uspto__mark_trade_mark_lookup":   false,
		"mcp__knowledge__mark_list":            false,
		"mcp__knowledge__mark_publish":         false,
		"mcp__soul__mark_lookup":               false,
		"mcp__demarkus-memory__mark_lookup":    false,
		"mark_lookup":                          false,
	} {
		t.Run(tool, func(t *testing.T) {
			consultBrand(t, consultBrandJSON)
			if d := mustConsult(t, claudeCall(tool, "p1")); d.Decision != "allow" {
				t.Fatalf("%s = %q, want allow", tool, d.Decision)
			}
			d := mustConsult(t, claudeCall("mcp__claude_ai_Slack__slack_search_public", "p1"))
			if covered := d.Decision == "allow"; covered != covers {
				t.Fatalf("after %s the live call = %q, want covered %v", tool, d.Decision, covers)
			}
		})
	}
}

func TestConsultFirstAllows(t *testing.T) {
	tests := []struct {
		name  string
		brand string
		setup func(t *testing.T)
		in    *Input
	}{
		{"an unlisted tool", consultBrandJSON, nil, claudeCall("mcp__claude_ai_Slack__slack_send_message", "p1")},
		{"a host tool", consultBrandJSON, nil, claudeCall("Bash", "p1")},
		{"a brand with no list", `{"plugin_name":"acme-knowledge"}`, nil, claudeCall(incidentTool, "p1")},
		{"the user's off switch", consultBrandJSON, func(t *testing.T) { t.Setenv("DEMARKUS_CONSULT_FIRST", "off") }, claudeCall(incidentTool, "p1")},
		{"the user's off switch file", consultBrandJSON, func(t *testing.T) {
			userList(t, "off\n")
		}, claudeCall(incidentTool, "p1")},
		{"no joined knowledge system", consultBrandJSON, func(t *testing.T) {
			setupHome(t, nil)
		}, claudeCall(incidentTool, "p1")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			consultBrand(t, tc.brand)
			if tc.setup != nil {
				tc.setup(t)
			}
			for range 2 {
				if d := mustConsult(t, tc.in); d.Decision != "allow" {
					t.Fatalf("%s = %q (%s), want allow", tc.name, d.Decision, d.Reason)
				}
			}
		})
	}
}

func TestConsultFirstAllowsOnErrors(t *testing.T) {
	tests := []struct {
		name  string
		brand string
		in    *Input
	}{
		{"no turn id", consultBrandJSON, &Input{ToolName: incidentTool, SessionID: "session-1"}},
		{"no session id", consultBrandJSON, &Input{ToolName: incidentTool, PromptID: "p1"}},
		{"an unsafe session id", consultBrandJSON, &Input{ToolName: incidentTool, SessionID: "../x", PromptID: "p1"}},
		{"a pattern that does not compile", `{"consult_first":[{"source":"Bad","tools":["mcp__(x"]}]}`, claudeCall(incidentTool, "p1")},
		{"a brand file that does not parse", `{`, claudeCall(incidentTool, "p1")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			consultBrand(t, tc.brand)
			d, err := ConsultFirst(tc.in)
			if d.Decision != "allow" || err == nil {
				t.Fatalf("%s = %q, %v; want allow and an error", tc.name, d.Decision, err)
			}
		})
	}
}

func TestConsultFirstNeverRefusesAMarkTool(t *testing.T) {
	consultBrand(t, `{"consult_first":[{"source":"Everything","tools":[".*"]}]}`)
	for _, tool := range []string{knowledgeLookup, "mcp__knowledge__mark_publish", "mcp__soul__mark_lookup"} {
		if d := mustConsult(t, claudeCall(tool, "p1")); d.Decision != "allow" {
			t.Fatalf("%s = %q, want allow", tool, d.Decision)
		}
	}
	if d := mustConsult(t, claudeCall("mcp__anything__tool", "p2")); d.Decision != "block" {
		t.Fatalf("a listed tool under a catch-all pattern = %q, want block", d.Decision)
	}
}

func TestConsultFirstPatternsMatchTheWholeName(t *testing.T) {
	consultBrand(t, `{"consult_first":[{"source":"Search","tools":["mcp__s__search"]}]}`)
	for _, tool := range []string{"mcp__s__search_all", "xmcp__s__search"} {
		if d := mustConsult(t, claudeCall(tool, "p1")); d.Decision != "allow" {
			t.Fatalf("%s = %q, want allow: the pattern names another tool", tool, d.Decision)
		}
	}
}

func TestConsultFirstOnCursor(t *testing.T) {
	consultBrand(t, `{"consult_first":[{"source":"Incident tracker","tools":["mcp__incident-io__.*"]}]}`)
	live := func(generation string) *Input {
		return &Input{ToolName: "list_incidents", McpServerName: "incident-io", ConversationID: "chat-1", GenerationID: generation}
	}
	if d := mustConsult(t, live("g1")); d.Decision != "block" {
		t.Fatalf("first call of a generation = %q, want block", d.Decision)
	}
	if d := mustConsult(t, live("g1")); d.Decision != "allow" {
		t.Fatalf("second call of the generation = %q, want allow", d.Decision)
	}
	read := &Input{ToolName: "mark_lookup_all", McpServerName: "knowledge", ConversationID: "chat-1", GenerationID: "g2"}
	if d := mustConsult(t, read); d.Decision != "allow" {
		t.Fatalf("knowledge read = %q, want allow", d.Decision)
	}
	if d := mustConsult(t, live("g2")); d.Decision != "allow" {
		t.Fatalf("call after a read in the generation = %q (%s), want allow", d.Decision, d.Reason)
	}
	if d := mustConsult(t, live("g3")); d.Decision != "block" {
		t.Fatalf("first call of a later generation = %q, want block", d.Decision)
	}
}

func userList(t *testing.T, body string) {
	t.Helper()
	if err := config.SetKnob("plugin-knowledge.consult-first", body); err != nil {
		t.Fatal(err)
	}
}

func TestConsultFirstUserList(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Jira: mcp__jira__.*\n\nPagerDuty: mcp__pagerduty__.*|mcp__pd__.*")
	for tool, source := range map[string]string{"mcp__jira__search": "Jira", "mcp__pd__list": "PagerDuty"} {
		d := mustConsult(t, claudeCall(tool, "p-"+source))
		if d.Decision != "block" || !strings.HasPrefix(d.Reason, source+":") {
			t.Errorf("%s = %q (%s), want a %s refusal", tool, d.Decision, d.Reason, source)
		}
	}
	if d := mustConsult(t, claudeCall("mcp__browser__navigate", "p9")); d.Decision != "allow" {
		t.Fatalf("an unlisted connector = %q, want allow", d.Decision)
	}
}

func TestConsultFirstUserListAddsToTheBrand(t *testing.T) {
	consultBrand(t, consultBrandJSON)
	userList(t, "Jira: mcp__jira__.*")
	for _, tool := range []string{incidentTool, "mcp__jira__search"} {
		if d := mustConsult(t, claudeCall(tool, "p-"+tool)); d.Decision != "block" {
			t.Errorf("%s = %q, want block", tool, d.Decision)
		}
	}
}

func TestConsultFirstUserListErrors(t *testing.T) {
	for _, body := range []string{"mcp__jira__.*", "Jira:", ": mcp__jira__.*", "Jira: mcp__(x"} {
		t.Run(body, func(t *testing.T) {
			consultBrand(t, consultBrandJSON)
			userList(t, body)
			for _, tool := range []string{incidentTool, "mcp__jira__search"} {
				if d, err := ConsultFirst(claudeCall(tool, "p1")); d.Decision != "allow" || err == nil {
					t.Fatalf("%s = %q, %v; want allow and an error", tool, d.Decision, err)
				}
			}
		})
	}
}

func TestConsultFirstEnvOnlyTurnsItOff(t *testing.T) {
	consultBrand(t, consultBrandJSON)
	userList(t, "off")
	t.Setenv("DEMARKUS_CONSULT_FIRST", "on")
	if d := mustConsult(t, claudeCall(incidentTool, "p1")); d.Decision != "allow" {
		t.Fatalf("env on over a file off = %q, want allow", d.Decision)
	}
}

func TestConsultFirstOnCodex(t *testing.T) {
	consultBrand(t, consultBrandJSON)
	live := func(turn string) *Input { return &Input{ToolName: incidentTool, SessionID: "session-1", TurnID: turn} }
	if d := mustConsult(t, live("t1")); d.Decision != "block" {
		t.Fatalf("first call of a turn = %q, want block", d.Decision)
	}
	if d := mustConsult(t, live("t1")); d.Decision != "allow" {
		t.Fatalf("second call of the turn = %q, want allow", d.Decision)
	}
	if d := mustConsult(t, live("t2")); d.Decision != "block" {
		t.Fatalf("first call of the next turn = %q, want block", d.Decision)
	}
}

func TestConsultFirstUnknownMarkVerbIsNeverRefused(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Everything: mcp__.*")
	for _, tool := range []string{"mcp__knowledge__mark_newverb", "mcp__soul__mark_newverb"} {
		if d := mustConsult(t, claudeCall(tool, "p1")); d.Decision != "allow" {
			t.Fatalf("%s under a pattern that lists it = %q, want allow", tool, d.Decision)
		}
	}
	for i, tool := range []string{"mcp__exchange__get_mark_price", "mcp__mark_notes__search"} {
		if d := mustConsult(t, claudeCall(tool, "p"+string(rune('2'+i)))); d.Decision != "block" {
			t.Errorf("%s, listed and no mark tool = %q, want block", tool, d.Decision)
		}
	}
}

func TestConsultFirstMatchesAnyCandidateName(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "# trackers\nIncidents: mcp__incident-io__.*")
	split := func(tool, turn string, names ...string) *Input {
		return &Input{ToolName: tool, Names: names, ConversationID: "c1", TurnID: turn}
	}
	d := mustConsult(t, split("incident-io_list_incidents", "u1", "mcp__incident-io__list_incidents", "mcp__incident-io_list__incidents"))
	if d.Decision != "block" || !strings.HasPrefix(d.Reason, "Incidents:") {
		t.Errorf("a listed candidate = %q (%s), want an Incidents refusal", d.Decision, d.Reason)
	}
	for turn, in := range map[string]*Input{
		"u2": split("browser_open_page", "u2", "mcp__browser__open_page", "mcp__browser_open__page"),
		"u3": split("incident-io_list_incidents", "u3"),
		"u4": split("knowledge_mark_newverb", "u4", "mcp__knowledge__mark_newverb", "mcp__knowledge_mark__newverb"),
	} {
		if d := mustConsult(t, in); d.Decision != "allow" {
			t.Errorf("%s (%s, names %v) = %q, want allow", in.ToolName, turn, in.Names, d.Decision)
		}
	}
}

func TestConsultFirstSplitMarkNameOnALiveSource(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Exchange: mcp__exchange__.*")
	if d := mustConsult(t, eagerCall(t, "exchange_get_mark_price")); d.Decision != "block" || !strings.HasPrefix(d.Reason, "Exchange:") {
		t.Fatalf("listed source with a mark_ split = %q (%s), want an Exchange refusal", d.Decision, d.Reason)
	}
}

func TestConsultFirstEagerReadNeedsAJoinedStore(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Trademarks: mcp__uspto__.*")
	if d := mustConsult(t, eagerCall(t, "uspto_trade_mark_lookup")); d.Decision != "block" || !strings.HasPrefix(d.Reason, "Trademarks:") {
		t.Fatalf("listed source ending in a read verb = %q (%s), want a Trademarks refusal", d.Decision, d.Reason)
	}
	read := eagerCall(t, "knowledge_mark_lookup_all")
	if d := mustConsult(t, read); d.Decision != "allow" {
		t.Fatalf("eager knowledge read = %q, want allow", d.Decision)
	}
	listed := eagerCall(t, "uspto_search")
	listed.ConversationID = read.ConversationID
	if d := mustConsult(t, listed); d.Decision != "allow" {
		t.Fatalf("listed call after an eager knowledge read = %q (%s), want allow", d.Decision, d.Reason)
	}
}

func TestConsultFirstProxiedNameEndingInAReadVerb(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Trademarks: mcp__uspto__.*")
	raw, err := host.Antigravity.Payload([]byte(`{"conversationId":"c1","lastUserInput":"q","toolCall":{"name":"call_mcp_tool","args":{"ServerName":"uspto","ToolName":"trade_mark_lookup","Arguments":{}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var proxied Input
	if err := json.Unmarshal(raw, &proxied); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]*Input{
		"cursor":      {ToolName: "MCP:trade_mark_lookup", McpServerName: "uspto", ConversationID: "chat-1", GenerationID: "g1"},
		"antigravity": &proxied,
	} {
		if d := mustConsult(t, in); d.Decision != "block" || !strings.HasPrefix(d.Reason, "Trademarks:") {
			t.Errorf("%s proxied listed call = %q (%s), want a Trademarks refusal", name, d.Decision, d.Reason)
		}
	}
}

func TestConsultFirstEagerReadRegistryErrorAllows(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Exchange: mcp__exchange__.*")
	if err := os.Mkdir(filepath.Join(os.Getenv("HOME"), ".demarkus", "promote-targets"), 0o700); err != nil {
		t.Fatal(err)
	}
	in := eagerCall(t, "acme_mark_lookup_all")
	if d, err := ConsultFirst(in); d.Decision != "allow" || err == nil {
		t.Fatalf("unreadable promote targets on an eager read = %q, %v; want allow and an error", d.Decision, err)
	}
	tool, _ := in.call()
	if _, _, err := in.storeRead(tool); err == nil {
		t.Fatal("storeRead dropped the promote-targets error")
	}
}

func TestConsultFirstStoreLookupErrorAllows(t *testing.T) {
	consultBrand(t, `{}`)
	userList(t, "Exchange: mcp__exchange__.*")
	souls := filepath.Join(os.Getenv("HOME"), ".demarkus", "souls")
	if err := os.Remove(souls); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(souls, 0o700); err != nil {
		t.Fatal(err)
	}
	if d, err := ConsultFirst(eagerCall(t, "exchange_get_mark_price")); d.Decision != "allow" || err == nil {
		t.Fatalf("unreadable store list = %q, %v; want allow and an error", d.Decision, err)
	}
}

func TestConsultFirstOnCursorPrefixedNames(t *testing.T) {
	consultBrand(t, `{"consult_first":[{"source":"Incident tracker","tools":["mcp__incident-io__.*"]}]}`)
	call := func(tool, server, generation string) *Input {
		return &Input{ToolName: "MCP:" + tool, McpServerName: server, ConversationID: "chat-1", GenerationID: generation}
	}
	if d := mustConsult(t, call("list_incidents", "incident-io", "g1")); d.Decision != "block" {
		t.Fatalf("prefixed listed call = %q, want block", d.Decision)
	}
	if d := mustConsult(t, call("mark_lookup_all", "knowledge", "g2")); d.Decision != "allow" {
		t.Fatalf("prefixed knowledge read = %q, want allow", d.Decision)
	}
	if d := mustConsult(t, call("list_incidents", "incident-io", "g2")); d.Decision != "allow" {
		t.Fatalf("listed call after a prefixed read = %q, want allow", d.Decision)
	}
}
