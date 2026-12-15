package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// Note is hook text: Text to model, Notice to user.
type Note struct {
	Text   string `json:"text"`
	Notice string `json:"notice,omitempty"`
}

// Deferred is a Note held for the next model call.
type Deferred Note

// Antigravity's MCP proxy tool and its argument names.
const (
	callMcpTool    = "call_mcp_tool"
	mcpServerArg   = "ServerName"
	mcpToolArg     = "ToolName"
	mcpArgumentArg = "Arguments"
	eagerMcpPrefix = "mcp_"
)

// Antigravity's shell tool and its command argument.
const (
	RunCommand     = "run_command"
	CommandLineArg = "CommandLine"
)

// ToolCall is one Antigravity tool call, in payloads and transcripts.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args Args   `json:"args"`
}

// Call is one Antigravity tool call, unwrapped.
type Call struct {
	Tool  string // qualified tool name
	Input Args   // the tool's arguments
	Key   string // call argument holding Input; "" means all
	Eager bool   // named mcp_<server>_<tool>, not proxied
}

// AntigravityCall unwraps a call; errors on undecodable Arguments.
func AntigravityCall(name string, args map[string]any) (Call, error) {
	if name == callMcpTool {
		server, _ := args[mcpServerArg].(string)
		inner, _ := args[mcpToolArg].(string)
		c := Call{Tool: name, Key: mcpArgumentArg}
		if server != "" && inner != "" {
			c.Tool = toolname.Qualify(inner, server)
		}
		var in Args
		raw, err := json.Marshal(args[mcpArgumentArg])
		if err == nil {
			err = json.Unmarshal(raw, &in)
		}
		if err != nil {
			return c, fmt.Errorf("%s %s: %w", c.Tool, mcpArgumentArg, err)
		}
		c.Input = in
		return c, nil
	}
	if rest, ok := strings.CutPrefix(name, eagerMcpPrefix); ok && rest != "" {
		return Call{Tool: rest, Input: args, Eager: true}, nil
	}
	return Call{Tool: name, Input: args}, nil
}

func eagerNames(rest string) []string {
	var names []string
	for i := 1; i < len(rest)-1; i++ {
		if rest[i] == '_' {
			names = append(names, "mcp__"+rest[:i]+"__"+rest[i+1:])
		}
	}
	return names
}

// antigravityHook is the slice of an Antigravity hook payload read.
type antigravityHook struct {
	ConversationID     string    `json:"conversationId"`
	RootConversationID string    `json:"rootConversationId"`
	WorkspacePaths     []string  `json:"workspacePaths"`
	TranscriptPath     string    `json:"transcriptPath"`
	Cwd                string    `json:"cwd"`
	LastUserInput      string    `json:"lastUserInput"`
	InvocationNum      int       `json:"invocationNum"`
	ContinuationActive bool      `json:"continuationActive"`
	TerminationReason  string    `json:"terminationReason"`
	ToolCall           *ToolCall `json:"toolCall"`
}

// antigravityPayload maps camelCase fields; prompt only on turn start.
func antigravityPayload(raw []byte) ([]byte, error) {
	var p antigravityHook
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	out := map[string]any{
		"conversation_id":  p.ConversationID,
		"session_id":       p.ConversationID,
		"workspace_roots":  p.WorkspacePaths,
		"transcript_path":  p.TranscriptPath,
		"cwd":              p.Cwd,
		"stop_hook_active": p.ContinuationActive,
		"aborted":          p.TerminationReason != "" && p.TerminationReason != "NO_TOOL_CALL",
	}
	if p.InvocationNum == 0 {
		out["prompt"] = p.LastUserInput
	}
	if p.RootConversationID != "" {
		out["root_conversation_id"] = p.RootConversationID
	}
	if p.LastUserInput != "" {
		sum := sha256.Sum256([]byte(p.LastUserInput))
		out["turn_id"] = "u" + hex.EncodeToString(sum[:8])
	}
	if c := p.ToolCall; c != nil {
		call, err := AntigravityCall(c.Name, c.Args)
		if err != nil {
			return nil, err
		}
		out["tool_name"], out["tool_input"], out["tool_input_key"] = call.Tool, call.Input, call.Key
		out["tool_use_id"] = c.ID
		if call.Eager {
			out["tool_names"] = eagerNames(call.Tool)
		}
	}
	return json.Marshal(out)
}

// Inject is a hook output adding notes as system messages.
func Inject(notes []Note) any {
	steps := make([]any, 0, len(notes))
	for _, n := range notes {
		msg := map[string]any{"systemMessage": n.Text}
		if n.Notice != "" {
			msg["metadata"] = map[string]any{"user_markdown": n.Notice}
		}
		steps = append(steps, map[string]any{"systemMessage": msg})
	}
	if len(steps) == 0 {
		return map[string]any{}
	}
	return map[string]any{"injectSteps": steps}
}

func antigravityGuidance(text, status string) any {
	return Inject([]Note{{Text: text, Notice: status}})
}

func antigravityNudge(event, text string) any {
	if event == "session-end" {
		return map[string]any{"decision": "continue", "reason": text}
	}
	return Deferred{Text: text} // promote, consent: after a call
}

// antigravityGate: pre denies, asks or passes; post defers warns.
func antigravityGate(phase string, v Verdict) (any, bool) {
	if phase == GatePost {
		if v.Decision != "warn" {
			return nil, false
		}
		d := Deferred{Text: "⚠️ " + v.Reason}
		if v.Notice != "" {
			d.Notice = "⚠️ " + v.Notice
		}
		return d, true
	}
	switch v.Decision {
	case "block":
		return map[string]any{"decision": "deny", "reason": v.Reason}, true
	case "ask":
		out := map[string]any{"decision": "force_ask", "reason": v.Reason}
		if v.Updated != nil {
			out["overwrite"] = v.Updated
			if v.InputKey != "" {
				out["overwrite"] = map[string]any{v.InputKey: v.Updated}
			}
		}
		return out, true
	default:
		return map[string]any{}, true
	}
}
