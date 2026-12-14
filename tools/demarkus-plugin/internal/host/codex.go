package host

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

// Codex shares the hook envelope and blocks unsupported prompts.
var Codex = Host{
	Name: "codex", NudgeOnce: true,
	nudge:    func(event, text string) any { return claudeNudge(event, codexSkills(text)) },
	guidance: func(text, status string) any { return claudeGuidance(codexSkills(text), codexSkills(status)) },
	gate: func(phase string, v Verdict) (any, bool) {
		if v.Decision == "ask" {
			v.Decision = "block"
			v.Reason = "Codex cannot prompt for this gate. Write blocked. " + v.Reason
		}
		v.Reason, v.Notice = codexSkills(v.Reason), codexSkills(v.Notice)
		return claudeGate(phase, v)
	},
}

var codexCommand = regexp.MustCompile(`/(knowledge-join|soul-(init|join|default|journal|status)|promote)\b`)

func skillEnd(tail string) bool {
	if tail == "" || strings.ContainsRune(" \t\n\r`),;", rune(tail[0])) {
		return true
	}
	return tail[0] == '.' && (len(tail) == 1 || strings.ContainsRune(" \t\r\n", rune(tail[1])))
}

func codexSkills(text string) string {
	var b strings.Builder
	last := 0
	for _, pos := range codexCommand.FindAllStringIndex(text, -1) {
		start, end := pos[0], pos[1]
		if start > 0 && !strings.ContainsRune(" \t\n\r`(", rune(text[start-1])) {
			continue
		}
		if !skillEnd(text[end:]) {
			continue
		}
		name := text[start+1 : end]
		b.WriteString(text[last:start])
		if name == "knowledge-join" {
			b.WriteString("$demarkus-knowledge:")
		} else {
			b.WriteString("$demarkus-memory:")
		}
		b.WriteString(name)
		last = end
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// CodexItem carries completed tool metadata without output bodies.
type CodexItem struct {
	Type      string                     `json:"type"`
	Kind      string                     `json:"kind"`
	Status    string                     `json:"status"`
	Command   []string                   `json:"command"`
	ExitCode  *int                       `json:"exit_code"`
	Changes   map[string]json.RawMessage `json:"changes"`
	Server    string                     `json:"server"`
	Tool      string                     `json:"tool"`
	Arguments Args                       `json:"arguments"`
	Result    CodexResult                `json:"-"`
}

// CodexResult holds MCP error fields.
type CodexResult struct {
	IsError bool            `json:"isError"`
	Error   json.RawMessage `json:"error"`
}

// Failed reports a tool error.
func (r CodexResult) Failed() bool {
	return r.IsError || len(r.Error) != 0 && string(r.Error) != "null"
}

// CodexRecord reads only completed events from a rollout.
func CodexRecord(line []byte) (CodexItem, error) {
	var event struct {
		Type    string `json:"type"`
		Payload struct {
			Type string          `json:"type"`
			Item json.RawMessage `json:"item"`
		} `json:"payload"`
	}
	if !bytes.Contains(line, []byte(`"item_completed"`)) {
		return CodexItem{}, nil
	}
	if err := json.Unmarshal(line, &event); err != nil {
		return CodexItem{}, err
	}
	if event.Type != "event_msg" || event.Payload.Type != "item_completed" {
		return CodexItem{}, nil
	}
	var item CodexItem
	if err := json.Unmarshal(event.Payload.Item, &item); err != nil {
		return CodexItem{}, err
	}
	if item.Type == "McpToolCall" {
		var call struct {
			Result CodexResult `json:"result"`
		}
		if err := json.Unmarshal(event.Payload.Item, &call); err != nil {
			return CodexItem{}, err
		}
		item.Result = call.Result
	}
	return item, nil
}

// ShellCommand unwraps a shell's argument vector.
func (item *CodexItem) ShellCommand() string {
	cmd := item.Command
	if len(cmd) == 3 && (cmd[1] == "-lc" || cmd[1] == "-c") {
		switch filepath.Base(cmd[0]) {
		case "sh", "bash", "zsh", "dash", "ksh", "ash":
			return cmd[2]
		}
	}
	return strings.Join(cmd, " ")
}
