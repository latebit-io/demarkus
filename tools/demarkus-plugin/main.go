package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/gate"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/guidance"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/hosttools"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/nudge"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/pending"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/provision/release"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/update"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	release.PluginVersion = version
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}
	switch os.Args[1] {
	case "hook":
		if err := cmdHook(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "[demarkus-plugin] hook:", err)
			os.Exit(2)
		}
	case "activity":
		if err := cmdActivity(os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "[demarkus-plugin] activity:", err)
			os.Exit(1)
		}
	case "codex":
		if err := cmdCodex(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "[demarkus-plugin] codex:", err)
			os.Exit(1)
		}
	case "gate":
		cmdGate()
	case "consent":
		cmdConsent()
	case "nudge":
		cmdNudge()
	case "journal-write":
		cmdJournalWrite()
	case "guidance":
		cmdGuidance()
	case "update-check":
		cmdUpdateCheck()
	case "registry":
		cmdRegistry(os.Args[2:])
	case "mcp-serve", "launch":
		cmdMcpServe(os.Args[1], os.Args[2:])
	case "mcp":
		cmdMcp(os.Args[2:])
	case "provision":
		cmdProvision(os.Args[2:])
	case "doctor":
		cmdDoctor(os.Args[2:])
	case "version", "-version", "--version":
		fmt.Println(version)
	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, "usage: demarkus-plugin <command>\n\n")
	fmt.Fprintf(os.Stderr, "Commands:\n")
	fmt.Fprintln(os.Stderr, "  hook      Handle a host's Memory or Knowledge event")
	fmt.Fprintln(os.Stderr, "  activity  Update session signals from completed calls")
	fmt.Fprintln(os.Stderr, "  launch    Provision and serve local memory over MCP")
	fmt.Fprintf(os.Stderr, "  codex     Handle a Codex hook or verify an MCP endpoint\n")
	fmt.Fprintf(os.Stderr, "  gate      Decide whether a mark_publish/mark_append should proceed (reads JSON on stdin)\n")
	fmt.Fprintf(os.Stderr, "  consent   Refuse a consent brand's call the session has not opted into (reads JSON on stdin)\n")
	fmt.Fprintf(os.Stderr, "  nudge     Decide a recall/promote/session-end nudge (reads JSON on stdin)\n")
	fmt.Fprintf(os.Stderr, "  journal-write  Exit 0 if the tool hook payload on stdin is a journal write, 1 if not, 2 on error\n")
	fmt.Fprintf(os.Stderr, "  guidance  Emit the session-start context for a surface (memory|knowledge)\n")
	fmt.Fprintf(os.Stderr, "  update-check  Report whether a newer release of the calling plugin exists\n")
	fmt.Fprintf(os.Stderr, "  doctor    Audit a store for catalog hygiene and print the report (read-only)\n")
	fmt.Fprintf(os.Stderr, "  registry  Manage joined stores, bindings and promote targets; `registry project` prints a project's slug, store and binding state\n")
	fmt.Fprintf(os.Stderr, "  mcp       Tool provider for demarkus-mcp: `mcp tools` lists the host tools, `mcp call <tool>` runs one (JSON arguments on stdin)\n")
	fmt.Fprintf(os.Stderr, "  version   Print version and exit\n")
}

var sentinelSafeRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// readHook reads a hook payload in h's snake_case fields.
func readHook(h host.Host, r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read input: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, nil
	}
	if raw, err = h.Payload(raw); err != nil {
		return nil, fmt.Errorf("parse input: %w", err)
	}
	return raw, nil
}

// readNudgeInput decodes the payload; empty input is zero.
func readNudgeInput(h host.Host, r io.Reader) (nudge.Input, error) {
	var in nudge.Input
	raw, err := readHook(h, r)
	if err != nil || raw == nil {
		return in, err
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, fmt.Errorf("parse input: %w", err)
	}
	return in, nil
}

// cmdNudge prints stdin's nudge in --format's shape; fails silent.
func cmdNudge() {
	fs := flag.NewFlagSet("nudge", flag.ExitOnError)
	format := fs.String("format", "json", "output format: json | claude | cursor | antigravity")
	event := fs.String("event", "", "override event: recall | promote | session-end | consent")
	surface := fs.String("surface", "", "override surface: memory | knowledge")
	changed := fs.Bool("changed-files", false, "session-end: the session changed files")
	journalWrite := fs.Bool("journal-write", false, "session-end: a journal entry was written")
	memoryWrite := fs.Bool("memory-write", false, "session-end: any memory write happened (adapters older than --journal-write)")
	fs.Bool(consentBrandFlag, false, consentBrandUsage)
	if err := fs.Parse(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: "+err.Error())
		return
	}

	h, hosted := host.ForHook(*format)
	in, err := readNudgeInput(h, os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: "+err.Error())
		return
	}
	// Flag overrides let bash adapters pipe a raw Claude payload (for prompt /
	// tool_input) while setting the event/surface/booleans without building JSON.
	// Only applied when explicitly passed, so a pi JSON payload's values win otherwise.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["event"] {
		in.Event = *event
	}
	if set["surface"] {
		in.Surface = *surface
	}
	if set["changed-files"] {
		in.ChangedFiles = *changed
	}
	if set["journal-write"] {
		in.JournalWrite = *journalWrite
	}
	if set["memory-write"] {
		in.MemoryWrite = *memoryWrite
	}

	printJSON(nudgeResponse(h, hosted, &in))
}

func nudgeResponse(h host.Host, hosted bool, in *nudge.Input) any {
	out := evalNudge(h, hosted, in)
	if h.Defers && in.Event == "recall" {
		return injectPending(in.ConversationID, out.Nudge)
	}
	if out.Nudge == "" {
		return nil
	}
	if !hosted {
		return out
	}
	return hookResponse(in.ConversationID, h.Nudge(in.Event, out.Nudge))
}

// evalNudge is in's nudge; empty Nudge for none, errors logged.
func evalNudge(h host.Host, hosted bool, in *nudge.Input) nudge.Output {
	if text, err := optInText(in); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: opt-in: "+err.Error())
	} else if text != "" {
		return nudge.Output{Nudge: text}
	}
	// A once-per-session nudge is a sentinel keyed on session_id in the temp dir.
	var sentinel string
	if hosted && h.NudgeOnce && in.Event == "session-end" && in.SessionID != "" {
		sentinel = filepath.Join(os.TempDir(), "demarkus-memory-nudge-"+sentinelSafeRe.ReplaceAllString(in.SessionID, "_"))
		if _, err := os.Stat(sentinel); err == nil {
			return nudge.Output{}
		}
	}
	out, err := nudge.Evaluate(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: evaluate: "+err.Error())
		return nudge.Output{}
	}
	if out.Nudge == "" {
		return out // nothing to surface
	}
	if sentinel != "" {
		// O_EXCL: concurrent Stops race to one nudge; a pre-existing path or
		// symlink in the shared temp dir is refused, not truncated.
		f, err := os.OpenFile(sentinel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if os.IsExist(err) {
				return nudge.Output{}
			}
			fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: sentinel: "+err.Error())
		} else if err := f.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "[demarkus-plugin] nudge: sentinel close: "+err.Error())
		}
	}
	return out
}

func hookResponse(conversation string, out any) any {
	d, ok := out.(host.Deferred)
	if !ok {
		return out
	}
	if err := pending.Push(conversation, host.Note(d)); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] note dropped:", err)
	}
	return nil
}

// injectPending prints deferred notes plus text as one injection.
func injectPending(conversation, text string) any {
	notes, err := pending.Drain(conversation)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] pending notes: "+err.Error())
	}
	if text != "" {
		notes = append(notes, host.Note{Text: text})
	}
	return host.Inject(notes)
}

// cmdJournalWrite answers by exit status so shell adapters need no JSON
// parsing: 0 a journal write, 1 not, 2 unreadable payload.
func cmdJournalWrite() {
	in, err := readNudgeInput(host.Host{}, os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] journal-write: "+err.Error())
		os.Exit(2)
	}
	if !nudge.JournalWriteCall(&in) {
		os.Exit(1)
	}
}

// cmdUpdateCheck reports whether a newer release of the calling plugin exists:
// {"message":...}, no output otherwise. The adapter supplies its own release
// identity (only it knows its channel); fails silent on any error.
func cmdUpdateCheck() {
	fs := flag.NewFlagSet("update-check", flag.ExitOnError)
	plugin := fs.String("plugin", "", "calling plugin's package name")
	installed := fs.String("installed", "", "version the plugin is running")
	manifestURL := fs.String("manifest-url", "", "URL of the published JSON manifest carrying {\"version\":...}")
	updateCommand := fs.String("update-command", "", "what the user runs to update this plugin")
	if err := fs.Parse(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] update-check: "+err.Error())
		return
	}

	out, err := update.Evaluate(update.Input{
		Plugin:        *plugin,
		Installed:     *installed,
		ManifestURL:   *manifestURL,
		UpdateCommand: *updateCommand,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] update-check: "+err.Error())
		return
	}
	if out.Message == "" {
		return
	}
	printJSON(out)
}

// consentBrandFlag marks a hook called by a consent brand.
const (
	consentBrandFlag  = "consent-brand"
	consentBrandUsage = "the calling hook's brand requires consent"
)

// optInText is a consent brand's opt-in context or question.
func optInText(in *nudge.Input) (string, error) {
	brandFile := os.Getenv(config.BrandFileEnv)
	if brandFile == "" {
		return "", nil
	}
	guidanceFile := filepath.Join(filepath.Dir(brandFile), "session-guidance.md")
	switch in.Event {
	case "recall":
		return guidance.OnPrompt(in.Surface, guidanceFile, in.TranscriptPath)
	case "consent":
		return guidance.OnAnswer(guidanceFile, in.TranscriptPath, in.ToolUseID, in.ToolResponse)
	}
	return "", nil
}

// hookSession is the payload's session fields and project directory.
type hookSession struct {
	TranscriptPath string `json:"transcript_path"`
	ConversationID string `json:"conversation_id"`
	Cwd            string `json:"cwd"`
}

// readSession decodes h's hook payload; errors are logged.
func readSession(h host.Host, r io.Reader) hookSession {
	var s hookSession
	raw, err := hookPayload(r, 2*time.Second)
	if errors.Is(err, io.EOF) {
		return s
	}
	if err == nil {
		raw, err = h.Payload(raw)
	}
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: hook payload: "+err.Error())
	}
	return s
}

// cmdGuidance emits the session-start context for a surface. --format json
// (default) → {"context":...,"status":...}; claude → SessionStart additionalContext
// plus systemMessage; cursor → sessionStart additional_context. Nothing to say → no output.
func cmdGuidance() {
	fs := flag.NewFlagSet("guidance", flag.ExitOnError)
	surface := fs.String("surface", "memory", "memory | knowledge")
	guidanceFile := fs.String("guidance-file", "", "path to the plugin's static guidance markdown")
	projectDir := fs.String("project-dir", "", "project directory for the slug and binding header (default: harness environment)")
	format := fs.String("format", "json", "output format: json | claude | cursor | antigravity")
	consentBrand := fs.Bool(consentBrandFlag, false, consentBrandUsage+"; reads the hook payload on stdin")
	if err := fs.Parse(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: "+err.Error())
		return
	}

	h, hooked := host.ForHook(*format)
	in := guidance.Input{Surface: *surface, GuidanceFile: *guidanceFile, ProjectDir: *projectDir}
	if *consentBrand || h.HasPayload() {
		applySession(&in, h, os.Stdin)
	}
	out, err := guidanceResponse(h, hooked, &in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance:", err)
	}
	printJSON(out)
}

func applySession(in *guidance.Input, h host.Host, r io.Reader) {
	session := readSession(h, r)
	if in.ProjectDir == "" && h.HasPayload() {
		in.ProjectDir = session.Cwd
	}
	in.TranscriptPath = session.TranscriptPath
	in.Chat = session.ConversationID
}

func guidanceResponse(h host.Host, hooked bool, in *guidance.Input) (any, error) {
	in.NoStatus = hooked && !h.ShowsStatus()
	out, err := guidance.Evaluate(*in)
	if err != nil || out.Context == "" && out.Status == "" {
		return nil, err
	}
	if hooked {
		return h.Guidance(out.Context, out.Status), nil
	}
	return out, nil
}

// cmdGate prints stdin's gate decision; see runGate on errors.
func cmdGate() {
	runGate(os.Args[2:], os.Stdin)
}

// runGate prints the decision; on errors, only json prints allow.
func runGate(args []string, stdin io.Reader) {
	fs := flag.NewFlagSet("gate", flag.ExitOnError)
	format := fs.String("format", "json", "output format: json {decision,reason} | claude-pre (deny/ask) | claude-post (warn) | cursor (permission; warn = allow + agent_message) | antigravity-pre (decision) | antigravity-post (deferred warn) | codex-pre (deny)")
	consultFirst := fs.Bool("consult-first", false, "refuse a listed live source before a knowledge read; a host format prints refusals only")
	recallFirst := fs.Bool("recall-first", false, "refuse a session's first call before a soul read; a host format prints refusals only")
	strict := fs.Bool("strict", false, "exit 2 if a write cannot be checked")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] gate:", err)
		return
	}
	var check gateCheck
	if *consultFirst {
		check = gate.ConsultFirst
	}
	if *recallFirst {
		check = gate.RecallFirst
	}
	out, err := gateResponse(*format, check, stdin, *strict)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] gate:", err)
		if *strict || errors.Is(err, errGateFormat) {
			os.Exit(2)
		}
		if *format == "json" {
			printJSON(gate.Decision{Decision: "allow"})
		}
		return
	}
	printJSON(out)
}

type gateCheck func(*gate.Input) (gate.Decision, error)

var errGateFormat = errors.New("unknown gate format")

func gateResponse(format string, check gateCheck, stdin io.Reader, strict bool) (any, error) {
	h, phase, ok := host.ForGate(format)
	if !ok && format != "json" {
		return nil, fmt.Errorf("%w: %s", errGateFormat, format)
	}
	raw, err := readHook(h, stdin)
	if err != nil {
		return nil, err
	}
	var in gate.Input
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("parse input: %w", err)
	}
	if strict {
		tool, input := toolname.Qualify(in.ToolName, in.McpServerName), in.ToolInput
		if format == "json" {
			tool, input = in.Tool, in.Input
		}
		if pt, ok := toolname.Parse(tool); !ok || !pt.StoreWrite() || input == nil {
			return nil, errors.New("missing write tool or arguments")
		}
		in.Tool, in.Input = tool, input
	}
	first := check != nil
	if !first {
		in.Post = phase == host.GatePost
		check = gate.Evaluate
	}
	d, err := check(&in)
	if err != nil {
		return nil, err
	}
	if first && d.Decision != "block" && ok {
		return nil, nil
	}
	return decisionResponse(d, format, &in), nil
}

// cmdConsent answers a PreToolUse payload; bad input exits 1.
func cmdConsent() {
	if err := runConsent(os.Args[2:], os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] consent: "+err.Error())
		os.Exit(1)
	}
}

// runConsent prints stdin's consent decision; errors mean bad input.
func runConsent(args []string, stdin io.Reader) error {
	fs := flag.NewFlagSet("consent", flag.ContinueOnError)
	format := fs.String("format", "json", "output format: json {decision,reason} | claude-pre (deny) | cursor (permission)")
	event := fs.String("event", "tool", "tool: a tool call | prompt: a Cursor prompt (continue) | settle: save queued answers")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return consentEvent(*event, *format, stdin)
}

func consentEvent(event, format string, stdin io.Reader) error {
	switch event {
	case "prompt":
		return consentPrompt(stdin)
	case "settle":
		b, err := config.HookBrand()
		if err != nil {
			return err
		}
		if warn := consent.Settle(&b); warn != "" {
			printJSON(map[string]string{"systemMessage": warn})
		}
		return nil
	}
	var in gate.Input
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		return fmt.Errorf("parse input: %w", err)
	}
	printJSON(decisionResponse(gate.Consent(&in), format, &in))
	return nil
}

// consentPrompt records a Cursor prompt's reply; prompts always continue.
func consentPrompt(stdin io.Reader) error {
	var in consent.ChatPrompt
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		return fmt.Errorf("parse input: %w", err)
	}
	b, err := config.HookBrand()
	if err == nil {
		err = consent.Prompt(&b, &in)
	}
	switch {
	case errors.Is(err, consent.ErrChatOnly):
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] "+err.Error())
	case err != nil:
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] consent: reply not recorded: "+err.Error())
	}
	printJSON(map[string]any{"continue": true})
	return nil
}

func decisionResponse(d gate.Decision, format string, in *gate.Input) any {
	h, phase, ok := host.ForGate(format)
	if !ok {
		return nativeVerdict(d)
	}
	v := host.Verdict{Decision: d.Decision, Reason: d.Reason, Updated: d.UpdatedInput, InputKey: in.InputKey}
	if in.Post {
		if v.Notice, ok = gate.Report(d, in); !ok {
			return nil
		}
	}
	out, emit := h.Gate(phase, v)
	if !emit {
		return nil
	}
	return hookResponse(in.ConversationID, out)
}

func printJSON(v any) {
	if v == nil {
		return
	}
	out, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] gate: marshal: "+err.Error())
		return
	}
	fmt.Println(string(out))
}

// cmdMcp is the tool provider demarkus-mcp runs (client/mcpprovider): `mcp
// tools` prints the host tool schemas, `mcp call <name>` reads the JSON
// arguments on stdin and prints the result; a refusal is stderr and exit 1.
func cmdMcp(args []string) {
	switch {
	case len(args) == 1 && args[0] == "tools":
		out, err := json.Marshal(hosttools.Tools())
		if err != nil {
			fmt.Fprintln(os.Stderr, "mcp tools: marshal: "+err.Error())
			os.Exit(2)
		}
		fmt.Println(string(out))
	case len(args) == 2 && args[0] == "call":
		var in map[string]any
		if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
			fmt.Fprintln(os.Stderr, "mcp call: decode arguments: "+err.Error())
			os.Exit(2)
		}
		out, err := hosttools.Call(args[1], in)
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		fmt.Println(out)
	default:
		fmt.Fprintln(os.Stderr, "usage: demarkus-plugin mcp tools | mcp call <tool> (arguments as JSON on stdin)")
		os.Exit(2)
	}
}
