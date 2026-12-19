package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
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
		{"cursor unreadable write denied", "cursor", `{`, `{"agent_message":"Demarkus could not read the write.`},
		{"json unreadable write blocked", "json", `{`, `{"decision":"block"`},
		{"claude unreadable write denied", "claude-pre", `{`, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny"`},
		{"claude unreadable post stays silent", "claude-post", `{`, ""},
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

func agyLive(prompt string) string {
	return `{"conversationId":"a1","rootConversationId":"a1","lastUserInput":"` + prompt + `","toolCall":{"name":"call_mcp_tool",` +
		`"args":{"ServerName":"incident-io","ToolName":"list_incidents","Arguments":{}}}}`
}

func TestFirstCheckWaitsForDelayedInput(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "knowledge\n", "plugin-knowledge.consult-first": "Jira: mcp__jira__.*\n"})
	t.Setenv("DEMARKUS_CONSULT_FIRST", "")
	t.Setenv(config.BrandFileEnv, "")
	r := delayedHook(t, `{"session_id":"s1","prompt_id":"p1","tool_name":"mcp__jira__search","tool_input":{}}`)
	got := captureStdout(t, func() {
		runGate([]string{"--consult-first", "--format", "claude-pre"}, r)
	})
	if !strings.Contains(got, `"permissionDecision":"deny"`) || !strings.Contains(got, "Jira") {
		t.Fatalf("delayed first check: %q", got)
	}
}

func TestRunGateConsultFirst(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "knowledge\n"})
	t.Setenv("DEMARKUS_CONSULT_FIRST", "")
	brand := filepath.Join(home, "brand.json")
	if err := os.WriteFile(brand, []byte(`{"consult_first":[{"source":"Incident tracker","tools":["mcp__incident_io__.*","mcp__incident-io__.*"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.BrandFileEnv, brand)

	const (
		claudeLive   = `{"session_id":"s1","prompt_id":"p1","tool_name":"mcp__incident_io__list_incidents","tool_input":{}}`
		claudeRead   = `{"session_id":"s1","prompt_id":"p2","tool_name":"mcp__knowledge__mark_lookup_all","tool_input":{"query":"incidents"}}`
		claudeLater  = `{"session_id":"s1","prompt_id":"p2","tool_name":"mcp__incident_io__list_incidents","tool_input":{}}`
		cursorLive   = `{"conversation_id":"c1","generation_id":"g1","tool_name":"list_incidents","mcp_server_name":"incident-io","tool_input":"{}"}`
		claudeNoTurn = `{"session_id":"s9","tool_name":"mcp__incident_io__list_incidents","tool_input":{}}`
		claudeDeny   = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Incident tracker: check the knowledge system first`
		cursorDeny   = `{"agent_message":"Incident tracker: check the knowledge system first`
	)
	for _, tc := range []struct {
		name, format, stdin, want string
	}{
		{"claude first call is denied", "claude-pre", claudeLive, claudeDeny},
		{"claude second call passes silently", "claude-pre", claudeLive, ""},
		{"claude knowledge read passes silently", "claude-pre", claudeRead, ""},
		{"claude call after the read passes silently", "claude-pre", claudeLater, ""},
		{"claude call with no turn id passes silently", "claude-pre", claudeNoTurn, ""},
		{"claude bad input passes silently", "claude-pre", `{`, ""},
		{"cursor first call is denied", "cursor", cursorLive, cursorDeny},
		{"cursor second call passes silently", "cursor", cursorLive, ""},
		{"cursor bad input prints nothing", "cursor", `{`, ""},
		{"json first call is blocked", "json", strings.Replace(claudeLive, `"s1"`, `"s2"`, 1), `{"decision":"block","reason":"Incident tracker: check the knowledge system first`},
		{"json second call is allowed", "json", strings.Replace(claudeLive, `"s1"`, `"s2"`, 1), `{"decision":"allow"}`},
		{"json bad input is allowed", "json", `{`, `{"decision":"allow"}`},
		{"antigravity first call is denied", "antigravity-pre", agyLive("what broke"), `{"decision":"deny","reason":"Incident tracker: check the knowledge system first`},
		{"antigravity second call passes silently", "antigravity-pre", agyLive("what broke"), ""},
		{"antigravity next prompt is denied", "antigravity-pre", agyLive("and last week"), `{"decision":"deny"`},
		{"antigravity eager call is denied", "antigravity-pre", `{"conversationId":"a2","lastUserInput":"x","toolCall":{"name":"mcp_incident_io_list_incidents","args":{}}}`, `{"decision":"deny","reason":"Incident tracker:`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.TrimSpace(captureStdout(t, func() {
				runGate([]string{"--consult-first", "--format", tc.format}, strings.NewReader(tc.stdin))
			}))
			if !strings.HasPrefix(got, tc.want) || (tc.want == "" && got != "") {
				t.Errorf("stdout = %q, want prefix %q", got, tc.want)
			}
		})
	}
}

func TestRunGateRecallFirstWithNothingToRecall(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DEMARKUS_RECALL_FIRST", "")
	t.Setenv(config.BrandFileEnv, "")
	cwd := t.TempDir()
	for format, want := range map[string]string{"claude-pre": "", "cursor": "", "antigravity-pre": "", "json": `{"decision":"allow"}`} {
		t.Run(format, func(t *testing.T) {
			stdin := `{"session_id":"s-` + format + `","tool_name":"Bash","tool_input":{},"cwd":"` + cwd + `"}`
			if format == "antigravity-pre" {
				stdin = `{"conversationId":"c1","cwd":"` + cwd + `","toolCall":{"name":"run_command","args":{"CommandLine":"ls"}}}`
			}
			for range 2 {
				got := strings.TrimSpace(captureStdout(t, func() {
					runGate([]string{"--recall-first", "--format", format}, strings.NewReader(stdin))
				}))
				if got != want {
					t.Fatalf("stdout = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestCodexFirstCallChecks(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "knowledge\n", "plugin-knowledge.consult-first": "Jira: mcp__jira__.*\n"})
	t.Setenv("DEMARKUS_CONSULT_FIRST", "")
	t.Setenv(config.BrandFileEnv, "")
	const live = `{"hook_event_name":"PreToolUse","session_id":"s1","turn_id":"t1","tool_name":"mcp__jira__search","tool_input":{}}`
	run := func(key, stdin string) string {
		return strings.TrimSpace(captureStdout(t, func() {
			runGate([]string{codexFirstChecks[key], "--format", "codex-pre"}, strings.NewReader(stdin))
		}))
	}
	deny := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Jira: check the knowledge system first`
	if got := run("knowledge ConsultFirst", live); !strings.HasPrefix(got, deny) {
		t.Fatalf("first call of a turn = %q, want a deny", got)
	}
	if got := run("knowledge ConsultFirst", live); got != "" {
		t.Fatalf("second call of the turn = %q, want silence", got)
	}
	if got := run("memory RecallFirst", `{"hook_event_name":"PreToolUse","session_id":"s1","turn_id":"t1","tool_name":"Bash","tool_input":{"command":"ls"},"cwd":"`+t.TempDir()+`"}`); got != "" {
		t.Fatalf("a project with nothing to recall = %q, want silence", got)
	}
}

func TestCodexSupportedMatchesTheHooks(t *testing.T) {
	registrytest.SetupHome(t)
	command := regexp.MustCompile(`codex\.sh\\" (\w+) (\w+)`)
	for _, surface := range []string{"memory", "knowledge"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "codex-"+surface, "hooks", "hooks.json"))
		if err != nil {
			t.Fatal(err)
		}
		calls := command.FindAllStringSubmatch(string(raw), -1)
		if len(calls) == 0 {
			t.Fatalf("codex-%s: no codex.sh hook commands", surface)
		}
		for _, c := range calls {
			if err := codexSupported(c[1:]); err != nil {
				t.Errorf("codex-%s: %v", surface, err)
			}
			if _, check := codexFirstChecks[c[1]+" "+c[2]]; check {
				continue
			}
			_, err := codexHook(c[1], c[2], strings.NewReader(`{"hook_event_name":"`+c[2]+`"}`))
			if errors.Is(err, errUnknownCodexEvent) {
				t.Errorf("codex-%s: %s is supported but not handled", surface, c[2])
			}
		}
	}
	for _, call := range [][]string{{"memory", "Nope"}, {"memory", "ConsultFirst"}, {"other", "PreToolUse"}, {"endpoint"}} {
		if codexSupported(call) == nil {
			t.Errorf("codex supported %v = nil, want an error", call)
		}
	}
	if codexSupported(nil) != nil || codexSupported([]string{"endpoint", "memory", "soul"}) != nil {
		t.Error("bare and endpoint support checks must pass")
	}
}
