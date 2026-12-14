package nudge

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/facts"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// Signals are the session-end facts an adapter supplies or the transcript
// scan derives.
type Signals struct {
	ChangedFiles bool `json:"changedFiles"`
	// JournalWrite: a journal entry was written after the last project edit,
	// so the journal covers the session's work so far.
	JournalWrite bool `json:"journalWrite"`
	// MemoryWrite: any memory write, from adapters older than journalWrite,
	// which share ~/.demarkus/bin; remove once every plugin pins a binary with it.
	MemoryWrite bool `json:"memoryWrite"`
	// PendingBackground: a background agent or command has not reported back,
	// so this Stop is a pause mid-task, not the session's end.
	PendingBackground bool `json:"pendingBackground"`
}

// Scan is what a transcript yields: the signals plus the last outcome of each
// recognized check (main transcript only; subagent order is unknown).
type Scan struct {
	Signals
	Checks map[facts.Check]facts.Outcome
	// LastEdit: the last project file edited in the main transcript; its repo
	// is where the work is, even when the session started elsewhere.
	LastEdit string
}

var (
	notifiedIDRe        = regexp.MustCompile(`<tool-use-id>([^<]+)</tool-use-id>`)
	taskNotificationTag = []byte("<task-notification>")
	toolBlockMarkers    = [][]byte{[]byte(`"tool_use"`), []byte(`"tool_result"`), []byte(`"tool_calls"`), []byte(`"exit_code"`)}
)

// transcriptLine is the slice of a Claude Code JSONL record the scan reads.
// toolUseResult is harness metadata beside the message; isAsync marks an Agent
// launch, backgroundTaskId a backgrounded Bash command.
type transcriptLine struct {
	Type       string `json:"type"`
	Content    string `json:"content"` // queue-operation: the queued prompt
	Attachment struct {
		Type   string `json:"type"`
		Prompt string `json:"prompt"`
	} `json:"attachment"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	ToolUseResult struct {
		IsAsync          bool   `json:"isAsync"`
		BackgroundTaskID string `json:"backgroundTaskId"`
	} `json:"toolUseResult"`
	// ToolCalls are an Antigravity model step's calls.
	ToolCalls []host.ToolCall `json:"tool_calls"`
	// ExitCode is an Antigravity command result's exit status.
	ExitCode *int `json:"exit_code"`
}

// agyEdits are Antigravity's file-changing tools.
var agyEdits = map[string]bool{
	"write_file": true, "edit_file": true, "delete_file": true, "apply_patch": true,
	"notebook_edit": true, "write_to_file": true, "replace_file_content": true,
	"multi_replace_file_content": true,
}

type contentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`          // tool_use
	Name      string          `json:"name"`        // tool_use
	ToolUseID string          `json:"tool_use_id"` // tool_result
	IsError   bool            `json:"is_error"`    // tool_result
	ExitCode  exitCodeContent `json:"content"`     // tool_result: content starts with "Exit code"
	Input     struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Command      string `json:"command"`
		URL          string `json:"url"`
		Route        string `json:"route"`
	} `json:"input"`
}

// ScanTranscript derives session-end signals from a Claude or Antigravity transcript.
func ScanTranscript(path string) (Scan, error) {
	sig, err := scanFile(path)
	if err != nil {
		return Scan{}, err
	}
	subs, err := filepath.Glob(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "*.jsonl"))
	if err != nil {
		return Scan{}, err
	}
	for _, sub := range subs {
		ss, err := scanFile(sub)
		if os.IsNotExist(err) {
			continue // rotated away between Glob and Open; supplementary, not fatal
		}
		if err != nil {
			return Scan{}, err
		}
		sig.ChangedFiles = sig.ChangedFiles || ss.ChangedFiles
		sig.JournalWrite = sig.JournalWrite || ss.JournalWrite
	}
	return sig, nil
}

func scanFile(path string) (Scan, error) {
	f, err := os.Open(path)
	if err != nil {
		return Scan{}, err
	}
	defer f.Close() //nolint:errcheck // read-only handle
	return scanTranscript(f)
}

type scanner struct {
	sig     Scan
	pending map[string]bool          // background tool_use ids without a task-notification yet
	checks  map[string]facts.Command // Bash tool_use ids running a recognized check, awaiting a result
	agyRuns []facts.Command          // latest Antigravity step's commands, awaiting results in order
}

func scanTranscript(r io.Reader) (Scan, error) {
	s := scanner{
		sig:     Scan{Checks: map[facts.Check]facts.Outcome{}},
		pending: map[string]bool{},
		checks:  map[string]facts.Command{},
	}
	// ReadBytes, not bufio.Scanner: tool results make single lines well past
	// any fixed token cap.
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			s.line(line)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return s.sig, err
		}
	}
	s.sig.PendingBackground = len(s.pending) > 0
	return s.sig, nil
}

// line reads tool_use blocks and harness metadata only, so tool output, pasted
// text, and the system-prompt snapshot cannot fake a signal.
func (s *scanner) line(line []byte) {
	if item, err := host.CodexRecord(line); err == nil && item.Type != "" {
		s.codex(&item)
		return
	}
	hasNotification := bytes.Contains(line, taskNotificationTag)
	if !hasNotification && !containsAny(line, toolBlockMarkers) {
		return // fast reject; the parse below stays authoritative
	}
	var tl transcriptLine
	if err := json.Unmarshal(line, &tl); err != nil {
		return // partial or foreign line: nothing to learn from it
	}
	if hasNotification {
		for _, m := range notifiedIDRe.FindAllStringSubmatch(notificationText(&tl), -1) {
			delete(s.pending, m[1])
		}
	}
	if len(tl.ToolCalls) > 0 {
		s.agyCalls(tl.ToolCalls)
		return
	}
	if tl.ExitCode != nil {
		s.agyResult(*tl.ExitCode)
		return
	}
	if len(tl.Message.Content) == 0 || tl.Message.Content[0] != '[' {
		return // string content carries no tool blocks
	}
	var blocks []contentBlock
	if err := json.Unmarshal(tl.Message.Content, &blocks); err != nil {
		return
	}
	background := tl.ToolUseResult.IsAsync || tl.ToolUseResult.BackgroundTaskID != ""
	for i := range blocks {
		b := &blocks[i]
		switch b.Type {
		case "tool_use":
			switch b.Name {
			case "Edit", "MultiEdit", "Write", "NotebookEdit":
				s.edit(b.Input.FilePath, b.Input.NotebookPath)
			case "Bash":
				if cmd := facts.Classify(b.Input.Command); len(cmd.Checks) > 0 {
					s.checks[b.ID] = cmd
				}
			}
			if toolname.IsJournalWrite(b.Name, b.Input.URL, b.Input.Route) {
				s.sig.JournalWrite = true
			}
		case "tool_result":
			if background {
				s.pending[b.ToolUseID] = true
			}
			s.checkResult(b, background)
		}
	}
}

func (s *scanner) codex(item *host.CodexItem) {
	switch item.Type {
	case "CommandExecution":
		if item.ExitCode != nil {
			s.record(facts.Classify(item.ShellCommand()), *item.ExitCode == 0)
		}
	case "FileChange":
		if item.Status == "completed" {
			for path := range item.Changes {
				s.edit(path)
			}
		}
	case "McpToolCall":
		name := toolname.Qualify(item.Tool, item.Server)
		if item.Status == "completed" && !item.Result.Failed() &&
			toolname.IsJournalWrite(name, item.Arguments.First("url"), item.Arguments.First("route")) {
			s.sig.JournalWrite = true
		}
	}
}

// edit records a project edit; scratch paths are skipped.
func (s *scanner) edit(paths ...string) {
	if slices.ContainsFunc(paths, isScratchPath) {
		return
	}
	s.sig.ChangedFiles = true
	s.sig.JournalWrite = false // an edit after the entry leaves it stale
	s.sig.LastEdit = cmp.Or(paths...)
}

// record sets each of cmd's checks to its outcome.
func (s *scanner) record(cmd facts.Command, exitOK bool) {
	outcome := cmd.Outcome(exitOK)
	for _, c := range cmd.Checks {
		s.sig.Checks[c] = outcome
	}
}

// agyCalls reads one Antigravity step's edits, commands and journal writes.
func (s *scanner) agyCalls(calls []host.ToolCall) {
	s.agyRuns = s.agyRuns[:0]
	for i := range calls {
		c := &calls[i]
		if c.Name == host.RunCommand {
			s.agyRuns = append(s.agyRuns, facts.Classify(c.Args.First(host.CommandLineArg)))
		}
		if agyEdits[c.Name] {
			s.edit(c.Args.First("Path", "TargetFile"))
		}
		call, err := host.AntigravityCall(c.Name, c.Args)
		if err != nil {
			continue // undecodable Arguments: not a journal write
		}
		if toolname.IsJournalWrite(call.Tool, call.Input.First("url"), call.Input.First("route")) {
			s.sig.JournalWrite = true
		}
	}
}

// agyResult records the next pending command's check outcome.
func (s *scanner) agyResult(code int) {
	if len(s.agyRuns) == 0 {
		return
	}
	s.record(s.agyRuns[0], code == 0)
	s.agyRuns = s.agyRuns[1:]
}

// exitCodeContent decodes a tool_result's content only to whether it starts
// with the harness's "Exit code" line, so result bodies are never copied.
type exitCodeContent bool

func (e *exitCodeContent) UnmarshalJSON(data []byte) error {
	*e = exitCodeContent(bytes.HasPrefix(data, []byte(`"Exit code `)))
	return nil
}

// checkResult records a recognized check's outcome. A failed exit is is_error
// plus the "Exit code" prefix; a rejected or timed-out call sets is_error
// without one. Background runs report later, unread here.
func (s *scanner) checkResult(b *contentBlock, background bool) {
	cmd, ok := s.checks[b.ToolUseID]
	if !ok {
		return
	}
	delete(s.checks, b.ToolUseID)
	if background {
		return
	}
	if b.IsError && !bool(b.ExitCode) {
		return
	}
	s.record(cmd, !b.IsError)
}

// notificationText: the harness-written prompt carrying a task-notification
// (queue entry, queued-command attachment, or string user turn). Tool results
// are arrays, so a notification quoted inside tool output never joins.
func notificationText(tl *transcriptLine) string {
	switch tl.Type {
	case "queue-operation":
		return tl.Content
	case "attachment":
		if tl.Attachment.Type == "queued_command" {
			return tl.Attachment.Prompt
		}
	case "user":
		var text string
		if len(tl.Message.Content) > 0 && tl.Message.Content[0] == '"' && json.Unmarshal(tl.Message.Content, &text) == nil {
			return text
		}
	}
	return ""
}

// isScratchPath: temp files and the harness scratchpad are not project work
// worth a journal entry. An unknown (empty) path counts as project work.
func isScratchPath(p string) bool {
	if p == "" {
		return false
	}
	p = filepath.Clean(p)
	for _, prefix := range []string{os.TempDir(), "/tmp", "/private/tmp"} {
		if strings.HasPrefix(p, filepath.Clean(prefix)+string(filepath.Separator)) {
			return true
		}
	}
	return strings.Contains(p, string(filepath.Separator)+"scratchpad"+string(filepath.Separator))
}

func containsAny(line []byte, needles [][]byte) bool {
	for _, n := range needles {
		if bytes.Contains(line, n) {
			return true
		}
	}
	return false
}
