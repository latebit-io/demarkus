package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/gate"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/guidance"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/nudge"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/mcpconfig"
)

const codexWriteBudget = 16 * time.Second

func cmdCodex(args []string) error {
	if len(args) > 0 && args[0] == "supported" {
		return codexSupported(args[1:])
	}
	if len(args) >= 3 && len(args) <= 4 && args[0] == "endpoint" {
		var expected string
		if len(args) == 4 {
			expected = args[3]
		}
		status, err := mcpconfig.CodexEndpoint(args[1], args[2], expected)
		if err != nil {
			return err
		}
		_, err = fmt.Println(status)
		return err
	}
	if len(args) != 2 || (args[0] != "memory" && args[0] != "knowledge") {
		return errors.New("expected codex <memory|knowledge> <event> or codex endpoint <surface> <target> [address]")
	}
	if check, ok := codexFirstChecks[args[0]+" "+args[1]]; ok {
		runGate([]string{check, "--format", "codex-pre"}, os.Stdin)
		return nil
	}
	if args[1] == "PreToolUse" {
		timer := time.AfterFunc(codexWriteBudget, func() {
			fmt.Fprintln(os.Stderr, "[demarkus] write check timed out")
			os.Exit(2)
		})
		defer timer.Stop()
	}
	out, err := codexHook(args[0], args[1], os.Stdin)
	if err != nil || out == nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

var codexFirstChecks = map[string]string{
	"memory RecallFirst":     "--recall-first",
	"knowledge ConsultFirst": "--consult-first",
}

var errUnknownCodexEvent = errors.New("unknown Codex hook event")

var codexEvents = map[string]bool{"SessionStart": true, "UserPromptSubmit": true, "Stop": true, "PreToolUse": true, "PostToolUse": true}

func codexSupported(call []string) error {
	switch {
	case len(call) == 0:
		return nil
	case call[0] == "endpoint" && len(call) >= 3 && len(call) <= 4:
		return nil
	case len(call) == 2 && (call[0] == "memory" || call[0] == "knowledge") && codexEvents[call[1]]:
		return nil
	case len(call) == 2 && codexFirstChecks[call[0]+" "+call[1]] != "":
		return nil
	}
	return fmt.Errorf("unsupported Codex call %q", call)
}

func codexInputBudget(event string) time.Duration {
	switch event {
	case "PreToolUse":
		return codexWriteBudget
	case "PostToolUse":
		return toolInputBudget
	case "Stop":
		return 15 * time.Second
	default:
		return invocationInputBudget
	}
}

func codexHook(surface, event string, stdin io.Reader) (any, error) {
	var in struct {
		nudge.Input
		EventName string `json:"hook_event_name"`
		Source    string `json:"source"`
	}
	if err := decodeHookWithin(host.Codex, stdin, &in, codexInputBudget(event)); err != nil {
		return nil, err
	}
	if in.EventName != event {
		return nil, errors.New("unexpected Codex hook event")
	}
	in.Surface = surface
	switch event {
	case "SessionStart":
		root := os.Getenv("PLUGIN_ROOT")
		if root == "" || in.Cwd == "" {
			return nil, errors.New("missing plugin root or project directory")
		}
		if in.Source != "compact" {
			if err := mcpconfig.PinCodexEndpoints(in.SessionID); err != nil {
				fmt.Fprintln(os.Stderr, "[demarkus] remote writes unavailable:", err)
			}
		}
		out, err := guidance.Evaluate(guidance.Input{Surface: surface, ProjectDir: in.Cwd, GuidanceFile: filepath.Join(root, "context", "session-guidance.md")})
		if err != nil || out.Context == "" && out.Status == "" {
			return nil, err
		}
		return host.Codex.Guidance(out.Context, out.Status), nil
	case "UserPromptSubmit":
		in.Event = "recall"
	case "Stop":
		in.Event = "session-end"
	case "PreToolUse", "PostToolUse":
		return codexGate(&in.Input, event == "PostToolUse")
	default:
		return nil, errUnknownCodexEvent
	}
	out := evalNudge(host.Codex, true, &in.Input)
	if out.Nudge == "" {
		return nil, nil
	}
	return host.Codex.Nudge(in.Event, out.Nudge), nil
}

func codexGate(call *nudge.Input, post bool) (any, error) {
	if call.ToolName == "" || call.ToolInput == nil {
		return nil, errors.New("missing MCP name or arguments")
	}
	in := gate.Input{ToolName: call.ToolName, ToolInput: call.ToolInput, Cwd: call.Cwd, RequireTranscript: true,
		ToolUseID: call.ToolUseID, SessionID: call.SessionID, TranscriptPath: call.TranscriptPath, Post: post}
	if !post {
		in.VerifyDestination = func(server string, registered bool) error {
			if err := mcpconfig.VerifyCodexEndpoint(call.SessionID, server, registered); err != nil {
				return fmt.Errorf("cannot verify %q: %w. Check the endpoint and start a new Codex session", server, err)
			}
			return nil
		}
	}
	d, err := gate.Evaluate(&in)
	if err != nil {
		return nil, err
	}
	v := host.Verdict{Decision: d.Decision, Reason: d.Reason}
	if !post {
		out, _ := host.Codex.Gate(host.GatePre, v)
		return out, nil
	}

	notice, warn := gate.Report(d, &in)
	var note string
	if call.Surface == "memory" && call.ToolResponse["isError"] != true && call.ToolResponse["error"] == nil {
		call.Event = "promote"
		note = evalNudge(host.Codex, true, call).Nudge
	}
	if !warn {
		if note == "" {
			return nil, nil
		}
		return host.Codex.Nudge("promote", note), nil
	}
	v.Notice = notice
	if note != "" {
		v.Reason += "\n" + note
	}
	out, _ := host.Codex.Gate(host.GatePost, v)
	return out, nil
}
