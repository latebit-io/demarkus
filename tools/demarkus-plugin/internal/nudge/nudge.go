// Package nudge is the shared soft-nudge logic for every demarkus plugin: the
// recall reminder, the ADR promote nudge, and the session-end journal nudge.
// All non-blocking — each returns reminder text or nothing; the adapter decides
// how to surface it (Claude additionalContext / Stop-block, pi sendMessage /
// notify).
package nudge

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	soulpromote "github.com/latebit-io/demarkus/client/memory/promote"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/facts"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// Input is the union of fields the three nudge events need; an adapter fills the
// ones relevant to its event.
type Input struct {
	Event   string         `json:"event"`   // recall | promote | session-end
	Surface string         `json:"surface"` // memory | knowledge (recall only)
	Prompt  string         `json:"prompt"`
	Tool    string         `json:"tool"`
	Input   map[string]any `json:"input"`
	// session-end signals: supplied by the adapter (pi, Cursor) or derived from
	// TranscriptPath (Claude); the two sources are OR-merged.
	Signals
	// Claude hook payload fields (used when Tool/Input are absent) so an adapter
	// can pipe the raw Claude payload verbatim. UserPromptSubmit carries `prompt`
	// (already mapped above); PostToolUse carries tool_name/tool_input.
	ToolName  string    `json:"tool_name"`
	ToolInput host.Args `json:"tool_input"`
	// ToolResponse is Claude's PostToolUse result, read for dialog answers.
	ToolResponse Response `json:"tool_response"`
	// ToolUseID names the answered call; may be empty.
	ToolUseID string `json:"tool_use_id"`
	// Cursor reports the MCP server apart from the tool name.
	McpServerName string `json:"mcp_server_name"`
	// ConversationID is Cursor's chat, the consent key there.
	ConversationID string `json:"conversation_id"`
	// Claude Stop payload, piped raw by the Stop adapter.
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	StopHookActive bool   `json:"stop_hook_active"`
	// Aborted: the turn ended without finishing; no nudge.
	Aborted bool `json:"aborted"`
	// Cwd locates the repo for the session facts; "" falls back to the host's
	// project dir, then the process cwd.
	Cwd string `json:"cwd"`
}

// Response is a tool result object; other JSON decodes nil.
type Response map[string]any

// UnmarshalJSON decodes an object; arrays, strings and null leave nil.
func (r *Response) UnmarshalJSON(raw []byte) error {
	if len(raw) == 0 || raw[0] != '{' {
		*r = nil
		return nil
	}
	return json.Unmarshal(raw, (*map[string]any)(r))
}

// Output carries the nudge text, empty when nothing should be surfaced.
type Output struct {
	Nudge string `json:"nudge,omitempty"`
}

// Recall-intent patterns. Multi-word and specific so ordinary questions don't
// trip them. The knowledge variant adds org/team/standard phrasings.
var memoryRecallRe = regexp.MustCompile(`\bdid we\b|\bhave we\b|\bhad we\b|\bwhat did we\b|\bwhy did we\b|\bhow did we\b|\bwhat( is| was|s)? our\b|\bdo we (have|know)\b|\bwe (decided|agreed|chose|discussed|already)\b|\blast time\b|\bpreviously\b|\brecall\b|\bis there (a |an |any )?(adr|decision|note|record)\b`)
var knowledgeRecallRe = regexp.MustCompile(memoryRecallRe.String() + `|\bwhat does the (org|team|company)\b|\b(our|team|org|company|agreed|approved) (standard|convention)s?\b`)

var adrRe = regexp.MustCompile(`/adr/.*\.md$`)

const memoryRecallNudge = "This reads like a recall question. Before answering from this conversation alone, check demarkus first: mark_lookup the project and the whole store for the subject (and mark_fetch the project /index.md), then answer from what's recorded; or say plainly if nothing is there."

const knowledgeRecallNudge = "This reads like a recall question. If it concerns shared or organizational knowledge, check the joined demarkus knowledge system first: mark_lookup the system for the subject (and fetch the relevant world's index.md / the root hub), then answer from what's recorded; or say plainly if nothing is there."

const (
	journalNudgeHead     = "This session has file changes no demarkus journal entry covers."
	journalNudgeFactsUse = "These facts are for you: use them to say where the work stopped, do not paste the list."
	journalNudgeAsk      = "If something here is worth remembering (a decision, a gotcha, a non-obvious why), capture it with /soul-journal (or mark_append with route today on /<project>/). If it's all routine, ignore this."
)

// gitTimeout bounds each facts git read; two reads stay inside the Stop hook's 10s.
const gitTimeout = 3 * time.Second

// normalizeTool accepts the Claude/Cursor hook shape (tool_name/tool_input)
// and qualifies the tool with its MCP server.
func (in *Input) normalizeTool() {
	if in.Tool == "" && in.ToolName != "" {
		in.Tool = in.ToolName
		in.Input = in.ToolInput
	}
	in.Tool = toolname.Qualify(in.Tool, in.McpServerName)
}

// Evaluate dispatches on the event and returns the nudge text (or empty).
func Evaluate(in *Input) (Output, error) {
	in.normalizeTool()
	switch in.Event {
	case "recall":
		return recall(in)
	case "promote":
		return promote(in)
	case "session-end":
		return sessionEnd(in)
	default:
		return Output{}, nil
	}
}

func recall(in *Input) (Output, error) {
	if in.Prompt == "" {
		return Output{}, nil
	}
	lc := strings.ToLower(in.Prompt)
	if in.Surface == "knowledge" {
		present, err := config.KnowledgePresent()
		if err != nil {
			return Output{}, err
		}
		if present && knowledgeRecallRe.MatchString(lc) {
			return Output{Nudge: knowledgeRecallNudge}, nil
		}
		return Output{}, nil
	}
	// default: the local memory
	present, err := config.LocalMemoryPresent()
	if err != nil {
		return Output{}, err
	}
	if !present || !memoryRecallRe.MatchString(lc) || memoryOff(in) {
		return Output{}, nil
	}
	return Output{Nudge: memoryRecallNudge}, nil
}

// memoryOff reports a consent brand's memory still off this session.
func memoryOff(in *Input) bool {
	b, err := config.HookBrand()
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: brand: "+err.Error())
		return true
	}
	if b.Surface != consent.Memory {
		return false
	}
	off, err := consent.Off(&b, in.TranscriptPath, in.ConversationID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: consent: "+err.Error())
	}
	return off
}

func promote(in *Input) (Output, error) {
	tool, args := host.NormalizeCall(in.Tool, in.Input)
	pt, ok := toolname.Parse(tool)
	if !ok || pt.Verb != "publish" {
		return Output{}, nil
	}
	present, err := config.PromoteDestinationPresent()
	if err != nil {
		return Output{}, err
	}
	if !present {
		return Output{}, nil
	}
	local, err := toolname.TargetsMemory(tool)
	if err != nil {
		return Output{}, err
	}
	if !local {
		return Output{}, nil
	}
	url, _ := args["url"].(string)
	if !adrRe.MatchString(url) {
		return Output{}, nil
	}
	body, _ := args["body"].(string)
	if soulpromote.Marked(body) {
		return Output{}, nil // already back-stamped: no re-nudge
	}
	return Output{Nudge: "New ADR published to demarkus (" + url + "). ADRs are high-signal, shared-team knowledge: if this decision is durable and useful beyond you, /promote " + url + " to lift it into the knowledge system (curate → gate → publish). If it is personal or provisional, leave it here; most personal content correctly stays put."}, nil
}

func sessionEnd(in *Input) (Output, error) {
	if in.StopHookActive || in.Aborted {
		return Output{}, nil // blocked once this turn, or turn aborted
	}
	present, err := config.LocalMemoryPresent()
	if err != nil || !present {
		return Output{}, err
	}
	var session facts.Session
	var lastEdit string
	if in.TranscriptPath != "" {
		sig, err := ScanTranscript(in.TranscriptPath)
		if err != nil {
			return Output{}, err
		}
		in.ChangedFiles = in.ChangedFiles || sig.ChangedFiles
		in.JournalWrite = in.JournalWrite || sig.JournalWrite
		in.PendingBackground = in.PendingBackground || sig.PendingBackground
		session.Checks = sig.Checks
		lastEdit = sig.LastEdit
	}
	if !in.ChangedFiles || in.JournalWrite || in.MemoryWrite || in.PendingBackground || memoryOff(in) {
		return Output{}, nil
	}
	if g, err := readSessionGit(cmp.Or(in.Cwd, host.ProjectDir()), lastEdit); err != nil {
		// The facts are an aid; the nudge goes out without the git ones.
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: session facts: "+err.Error())
	} else {
		session.Git = &g
	}
	return Output{Nudge: journalNudgeText(facts.Render("Where it stopped:", session))}, nil
}

// readSessionGit reads the repo of the last edit, else the session's cwd: a
// worktree or second repo is where the work is. Each attempt gets its own
// timeout so a hung first read cannot starve the fallback.
func readSessionGit(cwd, lastEdit string) (facts.Git, error) {
	if lastEdit != "" {
		if !filepath.IsAbs(lastEdit) {
			lastEdit = filepath.Join(cwd, lastEdit)
		}
		g, err := readGit(filepath.Dir(lastEdit))
		if err == nil {
			return g, nil
		}
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: session facts: last edit's repo: "+err.Error()+"; using cwd")
	}
	return readGit(cwd)
}

func readGit(dir string) (facts.Git, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	return facts.ReadGit(ctx, dir)
}

func journalNudgeText(factsBlock string) string {
	if factsBlock == "" {
		return journalNudgeHead + " " + journalNudgeAsk
	}
	return journalNudgeHead + "\n" + factsBlock + journalNudgeFactsUse + " " + journalNudgeAsk
}
