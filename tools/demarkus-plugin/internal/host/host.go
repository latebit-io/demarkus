// Package host names the harnesses the plugin serves and what differs between
// them at the output edge: hook payload shapes, the project directory
// variable, the MCP config file. The tool name grammar is toolname's.
package host

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/latebit-io/demarkus/protocol/toolvocab"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// Args is tool arguments: an object or JSON text.
type Args map[string]any

// First is the first non-empty string value among keys.
func (a Args) First(keys ...string) string {
	for _, k := range keys {
		if v, ok := a[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// UnmarshalJSON decodes an object, or a string holding one.
func (a *Args) UnmarshalJSON(raw []byte) error {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		if strings.TrimSpace(text) == "" {
			*a = nil
			return nil
		}
		raw = []byte(text)
	}
	return json.Unmarshal(raw, (*map[string]any)(a))
}

// gate phases of the two Claude Code gate hooks; Cursor has one pre-call hook.
const (
	GatePre  = "pre"
	GatePost = "post"
)

// Host is one harness's contract with the plugin binary. A nil shape means
// the harness has no such channel and reads the native JSON instead.
type Host struct {
	Name string
	// projectDirEnv is the variable the harness exports for its hooks; ""
	// when the adapter passes --project-dir.
	projectDirEnv string
	// NudgeOnce: Stop fires at every turn end and the nudge blocks a turn, so
	// the session-end nudge fires once per session.
	NudgeOnce bool
	// mcpConfig is the MCP config file under home; "" when the harness
	// registers servers itself (claude mcp add; opencode.json on load).
	mcpConfig string
	// httpAuthMarker: pi-mcp-adapter needs an explicit auth key on a remote
	// server entry; Cursor discovers OAuth from the endpoint.
	httpAuthMarker bool
	// noStatus: the harness shows the user no status line at session start.
	noStatus bool
	// Defers: post-call notes wait for the next model call.
	Defers bool
	// payload rewrites a hook payload to the snake_case fields.
	payload  func(raw []byte) ([]byte, error)
	nudge    func(event, text string) any
	guidance func(text, status string) any
	gate     func(phase string, v Verdict) (any, bool)
}

// The harnesses. Claude Code and Cursor run bash hooks and read a per-hook
// payload shape; pi and OpenCode adapters read the native JSON.
var (
	Claude = Host{
		Name: "claude", projectDirEnv: "CLAUDE_PROJECT_DIR", NudgeOnce: true,
		nudge:    claudeNudge,
		guidance: claudeGuidance,
		gate:     claudeGate,
	}
	Cursor = Host{
		Name: "cursor", projectDirEnv: "CURSOR_PROJECT_DIR",
		mcpConfig: filepath.Join(".cursor", "mcp.json"),
		nudge:     cursorNudge,
		// sessionStart has no user-visible field: user_message is accepted, not shown.
		noStatus: true,
		guidance: func(text, _ string) any { return map[string]any{"additional_context": text} },
		gate:     cursorGate,
	}
	OpenCode = Host{Name: "opencode"}
	Pi       = Host{Name: "pi", mcpConfig: filepath.Join(".config", "mcp", "mcp.json"), httpAuthMarker: true}
	// Antigravity: post-call text waits for the next model call.
	Antigravity = Host{
		Name: "antigravity", NudgeOnce: true, Defers: true,
		payload:  antigravityPayload,
		nudge:    antigravityNudge,
		guidance: antigravityGuidance,
		gate:     antigravityGate,
	}
)

// hookFormats are the nudge and guidance --format values naming a payload
// shape; gateFormats the gate's, where Claude's phase is part of the name.
var (
	hookFormats = map[string]Host{"claude": Claude, "cursor": Cursor, "antigravity": Antigravity}
	gateFormats = map[string]struct {
		host  Host
		phase string
	}{
		"claude-pre":       {Claude, GatePre},
		"claude-post":      {Claude, GatePost},
		"cursor":           {Cursor, ""},
		"antigravity-pre":  {Antigravity, GatePre},
		"antigravity-post": {Antigravity, GatePost},
		"codex-pre":        {Codex, GatePre},
	}
)

// ForHook resolves a nudge or guidance --format value; ok is false for json,
// the native shape.
func ForHook(format string) (Host, bool) {
	h, ok := hookFormats[format]
	return h, ok
}

// ForGate resolves a gate --format value to the host and phase answering.
func ForGate(format string) (h Host, phase string, ok bool) {
	g, ok := gateFormats[format]
	return g.host, g.phase, ok
}

// ForMcp resolves the --harness value of `registry mcp`: "" and "pi" edit
// the file pi-mcp-adapter reads and the pi plugins register from, "cursor"
// Cursor's.
func ForMcp(name string) (Host, error) {
	switch name {
	case "", "pi":
		return Pi, nil
	case "cursor":
		return Cursor, nil
	}
	return Host{}, errors.New("unknown MCP harness '" + name + "' (use pi or cursor)")
}

// ProjectDir is the project directory a harness exported for its hooks, or "".
func ProjectDir() string {
	for _, h := range []Host{Cursor, Claude} {
		if v := os.Getenv(h.projectDirEnv); v != "" {
			return v
		}
	}
	return ""
}

// McpConfigPath is the MCP config file the mcp commands edit for h.
func (h Host) McpConfigPath() (string, error) {
	if h.mcpConfig == "" {
		return "", errors.New("host " + h.Name + " registers MCP servers itself")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, h.mcpConfig), nil
}

// HTTPEntry is h's config shape for a remote MCP server.
func (h Host) HTTPEntry(url string) map[string]any {
	if h.httpAuthMarker {
		return map[string]any{"url": url, "auth": "oauth"}
	}
	return map[string]any{"url": url}
}

// HasPayload reports a host whose payload needs Payload.
func (h Host) HasPayload() bool { return h.payload != nil }

// Payload maps raw to snake_case hook fields.
func (h Host) Payload(raw []byte) ([]byte, error) {
	if h.payload == nil {
		return raw, nil
	}
	return h.payload(raw)
}

// Nudge wraps a nudge for the hook that raised event.
func (h Host) Nudge(event, text string) any { return h.nudge(event, text) }

// Guidance wraps the session-start context and, where the host shows one,
// the user's status line.
func (h Host) Guidance(text, status string) any { return h.guidance(text, status) }

// ShowsStatus reports whether the user sees the status line at session start.
func (h Host) ShowsStatus() bool { return !h.noStatus }

// Verdict is a gate decision as a host hook words it.
type Verdict struct {
	Decision, Reason string
	// Notice is the part of a warn's Reason to show the user; "" for none.
	Notice string
	// Updated, when set, replaces the tool input on a host that can.
	Updated map[string]any
	// InputKey: call argument holding Updated; "" means all arguments.
	InputKey string
}

// Gate wraps a gate decision for phase; emit is false when this hook says
// nothing.
func (h Host) Gate(phase string, v Verdict) (out any, emit bool) { return h.gate(phase, v) }

// hookOutput is Claude Code's envelope for hook output fields.
func hookOutput(event string, fields map[string]any) map[string]any {
	fields["hookEventName"] = event
	return map[string]any{"hookSpecificOutput": fields}
}

func claudeGuidance(text, status string) any {
	out := hookOutput("SessionStart", map[string]any{"additionalContext": text})
	if status != "" {
		out["systemMessage"] = status
	}
	return out
}

func claudeNudge(event, text string) any {
	switch event {
	case "session-end":
		return map[string]any{"decision": "block", "reason": text}
	case "promote", "consent":
		return hookOutput("PostToolUse", map[string]any{"additionalContext": text})
	default: // recall
		return hookOutput("UserPromptSubmit", map[string]any{"additionalContext": text})
	}
}

func cursorNudge(event, text string) any {
	switch event {
	case "session-end":
		return map[string]any{"followup_message": text}
	default: // promote (recall has no injection channel on Cursor)
		return map[string]any{"permission": "allow", "agent_message": text}
	}
}

// claudeGate: block and ask are enforced before the call; warn is deferred to
// PostToolUse. An ask may rewrite the input (the taint stamp): the user
// approves the call as stamped, never an allow that skips the prompt.
func claudeGate(phase string, v Verdict) (any, bool) {
	switch phase {
	case GatePre:
		fields := map[string]any{"permissionDecisionReason": v.Reason}
		switch v.Decision {
		case "block":
			fields["permissionDecision"] = "deny"
		case "ask":
			fields["permissionDecision"] = "ask"
			if v.Updated != nil {
				fields["updatedInput"] = v.Updated
			}
		default:
			return nil, false // allow/warn → no Pre output
		}
		return hookOutput("PreToolUse", fields), true
	default:
		if v.Decision != "warn" {
			return nil, false // block/ask already handled Pre; allow → nothing
		}
		// additionalContext reaches only the model; systemMessage shows the user.
		out := hookOutput("PostToolUse", map[string]any{"additionalContext": "⚠️ " + v.Reason})
		if v.Notice != "" {
			out["systemMessage"] = "⚠️ " + v.Notice
		}
		return out, true
	}
}

// cursorGate: one pre-call hook carries every verdict; warn is advice on an allow.
func cursorGate(_ string, v Verdict) (any, bool) {
	reason := v.Reason
	switch v.Decision {
	case "block":
		return map[string]any{"permission": "deny", "user_message": reason, "agent_message": reason}, true
	case "ask":
		return map[string]any{"permission": "ask", "user_message": reason, "agent_message": reason}, true
	case "warn":
		return map[string]any{"permission": "allow", "agent_message": "⚠️ " + reason}, true
	default:
		return map[string]any{"permission": "allow"}, true
	}
}

// NormalizeCall unwraps pi-mcp-adapter's "mcp" proxy; others pass unchanged.
func NormalizeCall(tool string, input map[string]any) (name string, args map[string]any) {
	if input == nil {
		input = map[string]any{}
	}
	name, _ = input["tool"].(string)
	if tool != "mcp" || name == "" {
		return tool, input
	}
	if server, _ := input["server"].(string); server != "" {
		if known, _, ok := toolvocab.Suffix(name); ok {
			name = known
		}
		name = toolname.Qualify(name, server)
	}
	switch raw := input["args"].(type) {
	case string:
		var parsed map[string]any
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			return name, parsed
		}
		return name, map[string]any{}
	case map[string]any:
		return name, raw
	default:
		return name, map[string]any{}
	}
}
