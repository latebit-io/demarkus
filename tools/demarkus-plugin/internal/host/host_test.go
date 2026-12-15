package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestHookShapes pins every payload the bash hooks parse.
func TestShowsStatus(t *testing.T) {
	if !Claude.ShowsStatus() || Cursor.ShowsStatus() {
		t.Errorf("claude %v cursor %v, want true and false", Claude.ShowsStatus(), Cursor.ShowsStatus())
	}
}

func TestHookShapes(t *testing.T) {
	tests := []struct {
		name string
		got  any
		want string
	}{
		{"claude session-end nudge", Claude.Nudge("session-end", "n"), `{"decision":"block","reason":"n"}`},
		{"claude promote nudge", Claude.Nudge("promote", "n"), `{"hookSpecificOutput":{"additionalContext":"n","hookEventName":"PostToolUse"}}`},
		{"claude recall nudge", Claude.Nudge("recall", "n"), `{"hookSpecificOutput":{"additionalContext":"n","hookEventName":"UserPromptSubmit"}}`},
		{"cursor session-end nudge", Cursor.Nudge("session-end", "n"), `{"followup_message":"n"}`},
		{"cursor promote nudge", Cursor.Nudge("promote", "n"), `{"agent_message":"n","permission":"allow"}`},
		{"claude guidance", Claude.Guidance("g", ""), `{"hookSpecificOutput":{"additionalContext":"g","hookEventName":"SessionStart"}}`},
		{"claude guidance with status", Claude.Guidance("g", "demarkus: soul s"), `{"hookSpecificOutput":{"additionalContext":"g","hookEventName":"SessionStart"},"systemMessage":"demarkus: soul s"}`},
		{"cursor guidance", Cursor.Guidance("g", "demarkus: soul s"), `{"additional_context":"g"}`},
		{"antigravity session-end nudge", Antigravity.Nudge("session-end", "n"), `{"decision":"continue","reason":"n"}`},
		{"antigravity promote nudge defers", Antigravity.Nudge("promote", "n"), `{"text":"n"}`},
		{"antigravity guidance", Antigravity.Guidance("g", ""), `{"injectSteps":[{"systemMessage":{"systemMessage":"g"}}]}`},
		{"antigravity guidance with status", Antigravity.Guidance("g", "demarkus: soul s"), `{"injectSteps":[{"systemMessage":{"metadata":{"user_markdown":"demarkus: soul s"},"systemMessage":"g"}}]}`},
		{"antigravity no notes", Inject(nil), `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := encode(t, tt.got); got != tt.want {
				t.Errorf("got %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestGateShapes(t *testing.T) {
	tests := []struct {
		name     string
		format   string
		decision string
		notice   string // the part of the reason the user is shown
		want     string // "" means the hook says nothing
	}{
		{"claude pre block", "claude-pre", "block", "", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r"}}`},
		{"claude pre ask", "claude-pre", "ask", "", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"r"}}`},
		{"claude pre warn", "claude-pre", "warn", "", ""},
		{"claude pre allow", "claude-pre", "allow", "", ""},
		{"claude post warn", "claude-post", "warn", "n", `{"hookSpecificOutput":{"additionalContext":"⚠️ r","hookEventName":"PostToolUse"},"systemMessage":"⚠️ n"}`},
		{"claude post warn already shown", "claude-post", "warn", "", `{"hookSpecificOutput":{"additionalContext":"⚠️ r","hookEventName":"PostToolUse"}}`},
		{"claude post block", "claude-post", "block", "", ""},
		{"claude post allow", "claude-post", "allow", "", ""},
		{"cursor block", "cursor", "block", "", `{"agent_message":"r","permission":"deny","user_message":"r"}`},
		{"cursor ask", "cursor", "ask", "", `{"agent_message":"r","permission":"ask","user_message":"r"}`},
		{"cursor warn", "cursor", "warn", "", `{"agent_message":"⚠️ r","permission":"allow"}`},
		{"cursor allow", "cursor", "allow", "", `{"permission":"allow"}`},
		{"antigravity pre block", "antigravity-pre", "block", "", `{"decision":"deny","reason":"r"}`},
		{"antigravity pre ask", "antigravity-pre", "ask", "", `{"decision":"force_ask","reason":"r"}`},
		{"antigravity pre warn", "antigravity-pre", "warn", "", `{}`},
		{"antigravity pre allow", "antigravity-pre", "allow", "", `{}`},
		{"antigravity post warn defers", "antigravity-post", "warn", "n", `{"text":"⚠️ r","notice":"⚠️ n"}`},
		{"antigravity post warn already shown", "antigravity-post", "warn", "", `{"text":"⚠️ r"}`},
		{"antigravity post block", "antigravity-post", "block", "", ""},
		{"antigravity post allow", "antigravity-post", "allow", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, phase, ok := ForGate(tt.format)
			if !ok {
				t.Fatalf("ForGate(%q) not ok", tt.format)
			}
			out, emit := h.Gate(phase, Verdict{Decision: tt.decision, Reason: "r", Notice: tt.notice})
			if emit != (tt.want != "") {
				t.Fatalf("emit = %v, want %v", emit, tt.want != "")
			}
			if emit {
				if got := encode(t, out); got != tt.want {
					t.Errorf("got %s\nwant %s", got, tt.want)
				}
			}
		})
	}
}

// An ask carries a rewritten input to Claude, which shows the call as
// stamped; a deny never does, and Cursor cannot rewrite at all.
func TestGateUpdatedInput(t *testing.T) {
	updated := map[string]any{"url": "/x.md", "metadata": map[string]any{"source-trust": "tainted"}}
	h, phase, _ := ForGate("claude-pre")
	out, _ := h.Gate(phase, Verdict{Decision: "ask", Reason: "r", Updated: updated})
	if got := encode(t, out); got != `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"r","updatedInput":{"metadata":{"source-trust":"tainted"},"url":"/x.md"}}}` {
		t.Errorf("claude ask = %s", got)
	}
	out, _ = h.Gate(phase, Verdict{Decision: "block", Reason: "r", Updated: updated})
	if got := encode(t, out); strings.Contains(got, "updatedInput") {
		t.Errorf("claude block rewrote the input: %s", got)
	}
	a, aphase, _ := ForGate("antigravity-pre")
	out, _ = a.Gate(aphase, Verdict{Decision: "ask", Reason: "r", Updated: updated, InputKey: "Arguments"})
	if got := encode(t, out); got != `{"decision":"force_ask","overwrite":{"Arguments":{"metadata":{"source-trust":"tainted"},"url":"/x.md"}},"reason":"r"}` {
		t.Errorf("antigravity proxied ask = %s", got)
	}
	out, _ = a.Gate(aphase, Verdict{Decision: "ask", Reason: "r", Updated: updated})
	if got := encode(t, out); got != `{"decision":"force_ask","overwrite":{"metadata":{"source-trust":"tainted"},"url":"/x.md"},"reason":"r"}` {
		t.Errorf("antigravity direct ask = %s", got)
	}
	out, _ = a.Gate(aphase, Verdict{Decision: "block", Reason: "r", Updated: updated, InputKey: "Arguments"})
	if got := encode(t, out); strings.Contains(got, "overwrite") {
		t.Errorf("antigravity block rewrote the input: %s", got)
	}
	c, cphase, _ := ForGate("cursor")
	out, _ = c.Gate(cphase, Verdict{Decision: "ask", Reason: "r", Updated: updated})
	if got := encode(t, out); strings.Contains(got, "tainted") {
		t.Errorf("cursor carried a rewrite: %s", got)
	}
}

// TestFormats pins the format vocabularies: json and unknown values are the
// native shape, and gate names are not hook names.
func TestFormats(t *testing.T) {
	for _, f := range []string{"json", "", "claude-pre", "vim"} {
		if _, ok := ForHook(f); ok {
			t.Errorf("ForHook(%q) resolved a host", f)
		}
	}
	for _, f := range []string{"json", "", "claude", "vim"} {
		if _, _, ok := ForGate(f); ok {
			t.Errorf("ForGate(%q) resolved a host", f)
		}
	}
	if h, ok := ForHook("claude"); !ok || h.Name != "claude" || !h.NudgeOnce {
		t.Errorf("ForHook(claude) = %+v, %v", h, ok)
	}
	if h, ok := ForHook("cursor"); !ok || h.Name != "cursor" || h.NudgeOnce {
		t.Errorf("ForHook(cursor) = %+v, %v", h, ok)
	}
	if h, ok := ForHook("antigravity"); !ok || h.Name != "antigravity" || !h.NudgeOnce || !h.Defers || !h.ShowsStatus() {
		t.Errorf("ForHook(antigravity) = %+v, %v", h, ok)
	}
}

func TestForMcp(t *testing.T) {
	for name, want := range map[string]string{"": "pi", "pi": "pi", "cursor": "cursor"} {
		h, err := ForMcp(name)
		if err != nil || h.Name != want {
			t.Errorf("ForMcp(%q) = %s, %v; want %s", name, h.Name, err, want)
		}
	}
	if _, err := ForMcp("vim"); err == nil || err.Error() != "unknown MCP harness 'vim' (use pi or cursor)" {
		t.Errorf("ForMcp(vim) err = %v", err)
	}
	if _, err := Claude.McpConfigPath(); err == nil {
		t.Error("Claude has no MCP config file to edit")
	}
	if e := Pi.HTTPEntry("u"); e["auth"] != "oauth" {
		t.Errorf("pi entry = %v, want the auth marker", e)
	}
	if e := Cursor.HTTPEntry("u"); len(e) != 1 || e["url"] != "u" {
		t.Errorf("cursor entry = %v, want url only", e)
	}
	if _, err := Antigravity.McpConfigPath(); err == nil {
		t.Error("Antigravity registers MCP servers itself (agy mcp add)")
	}
}

func TestProjectDir(t *testing.T) {
	t.Setenv("CURSOR_PROJECT_DIR", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	if got := ProjectDir(); got != "" {
		t.Errorf("ProjectDir() = %q with nothing exported", got)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "/c")
	t.Setenv("CURSOR_PROJECT_DIR", "/k")
	if got := ProjectDir(); got != "/k" {
		t.Errorf("ProjectDir() = %q, want Cursor's first", got)
	}
}

func TestArgs(t *testing.T) {
	for _, tc := range []struct {
		name, raw, url string
		ok             bool
	}{
		{"object", `{"url":"/a.md"}`, "/a.md", true},
		{"JSON text", `"{\"url\":\"/a.md\"}"`, "/a.md", true},
		{"null", `null`, "", true},
		{"empty text", `""`, "", true},
		{"text not an object", `"oops"`, "", false},
		{"array", `[1]`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var in struct {
				A Args `json:"a"`
			}
			err := json.Unmarshal([]byte(`{"a":`+tc.raw+`}`), &in)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok %v", err, tc.ok)
			}
			if got, _ := in.A["url"].(string); got != tc.url {
				t.Errorf("url = %q, want %q", got, tc.url)
			}
		})
	}
}

// TestAntigravityCall pins the unwrapping of Antigravity's MCP calls.
func TestAntigravityCall(t *testing.T) {
	tests := []struct {
		name      string
		args      map[string]any
		tool, key string
		url       string
	}{
		{"call_mcp_tool", map[string]any{"ServerName": "soul", "ToolName": "mark_publish", "Arguments": map[string]any{"url": "/a.md"}}, "mcp__soul__mark_publish", "Arguments", "/a.md"},
		{"call_mcp_tool", map[string]any{"ServerName": "soul", "ToolName": "mark_publish", "Arguments": `{"url":"/b.md"}`}, "mcp__soul__mark_publish", "Arguments", "/b.md"},
		{"call_mcp_tool", map[string]any{"ToolName": "mark_publish"}, "call_mcp_tool", "Arguments", ""},
		{"mcp_soul_mark_append", map[string]any{"url": "/c.md"}, "soul_mark_append", "", "/c.md"},
		{"write_file", map[string]any{"Path": "/p"}, "write_file", "", ""},
	}
	for _, tt := range tests {
		c, err := AntigravityCall(tt.name, tt.args)
		url, _ := c.Input["url"].(string)
		if err != nil || c.Tool != tt.tool || c.Key != tt.key || url != tt.url {
			t.Errorf("AntigravityCall(%s, %v) = %+v, %v; want %q, url %q, %q", tt.name, tt.args, c, err, tt.tool, tt.url, tt.key)
		}
	}
}

// Undecodable Arguments are an error, never an empty input.
func TestAntigravityCallBadArguments(t *testing.T) {
	for _, bad := range []any{"{not json", 42.0} {
		args := map[string]any{"ServerName": "soul", "ToolName": "mark_publish", "Arguments": bad}
		if _, err := AntigravityCall("call_mcp_tool", args); err == nil {
			t.Errorf("Arguments %v: want an error", bad)
		}
		raw := `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"soul","ToolName":"mark_publish","Arguments":` + mustJSON(t, bad) + `}}}`
		if _, err := Antigravity.Payload([]byte(raw)); err == nil {
			t.Errorf("payload with Arguments %v: want an error", bad)
		}
	}
}

// mustJSON encodes v or fails the test.
func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestAntigravityPayload(t *testing.T) {
	if _, err := Antigravity.Payload([]byte("{")); err == nil {
		t.Error("bad JSON: want an error")
	}
	raw, err := Cursor.Payload([]byte(`{"x":1}`))
	if err != nil || string(raw) != `{"x":1}` || Cursor.HasPayload() || !Antigravity.HasPayload() {
		t.Errorf("cursor payload = %s, %v; want unchanged", raw, err)
	}
	raw, err = Antigravity.Payload([]byte(`{"conversationId":"c","workspacePaths":["/w"],"toolCall":{"id":"i","name":"edit_file","args":{"Path":"/p"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"conversation_id":"c"`, `"workspace_roots":["/w"]`, `"tool_name":"edit_file"`, `"tool_use_id":"i"`, `"tool_input":{"Path":"/p"}`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("payload %s lacks %s", raw, want)
		}
	}
}

func TestAntigravityPayloadTurnAndRoot(t *testing.T) {
	turn := func(raw string) (turn, root any) {
		t.Helper()
		m := payloadMap(t, raw)
		return m["turn_id"], m["root_conversation_id"]
	}
	first, root := turn(`{"conversationId":"sub","rootConversationId":"main","lastUserInput":"what broke"}`)
	again, _ := turn(`{"conversationId":"sub","rootConversationId":"main","lastUserInput":"what broke"}`)
	next, _ := turn(`{"conversationId":"sub","rootConversationId":"main","lastUserInput":"and last week"}`)
	if first == nil || first != again || first == next || root != "main" {
		t.Fatalf("turn ids %v, %v, %v with root %v; want one id per prompt and the root", first, again, next, root)
	}
	if none, noRoot := turn(`{"conversationId":"c1"}`); none != nil || noRoot != nil {
		t.Fatalf("payload without a prompt or root gave turn %v, root %v", none, noRoot)
	}
}

func payloadMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	out, err := Antigravity.Payload([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAntigravityPayloadNamesEagerCalls(t *testing.T) {
	for name, want := range map[string][]any{
		"mcp_incident-io_list_incidents": {"mcp__incident-io__list_incidents", "mcp__incident-io_list__incidents"},
		"mcp_single":                     nil,
		"run_command":                    nil,
	} {
		m := payloadMap(t, `{"conversationId":"c1","toolCall":{"name":"`+name+`","args":{}}}`)
		got, _ := m["tool_names"].([]any)
		if !slices.Equal(got, want) {
			t.Errorf("%s: tool_names = %v, want %v", name, got, want)
		}
	}
}
