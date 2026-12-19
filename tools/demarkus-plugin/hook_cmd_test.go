package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/pending"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
)

func TestHookSupportWithoutProfile(t *testing.T) {
	t.Setenv("PLUGIN_ROOT", "")
	if err := cmdHook([]string{"supported"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdHook([]string{"unsupported"}); err == nil {
		t.Fatal("unknown probe succeeded")
	}
}

func openHookPipe(t *testing.T, payload string) *os.File {
	t.Helper()
	r, _ := hookStream(t, payload)
	return r
}

func hookStream(t *testing.T, payload string) (reader, writer *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	closeWriter := func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	}
	stop := time.AfterFunc(22*time.Second, closeWriter)
	t.Cleanup(func() {
		if stop.Stop() {
			closeWriter()
		}
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := w.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	return r, w
}

func delayedHook(t *testing.T, payload string) *os.File {
	t.Helper()
	last := len(payload) - 1
	r, w := hookStream(t, payload[:last])
	var wg sync.WaitGroup
	wg.Go(func() {
		time.Sleep(hookInputBudget + 200*time.Millisecond)
		if _, err := w.WriteString(payload[last:]); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(wg.Wait)
	return r
}

func TestDelayedGateInput(t *testing.T) {
	registrytest.SetupHome(t)
	t.Setenv(config.BrandFileEnv, "")
	pre := delayedHook(t, `{"tool_name":"mcp__demarkus-memory__mark_publish","tool_input":{"url":"/notes.md","body":"# Notes","metadata":{"tags":"test"}}}`)
	if out, err := gateResponse("claude-pre", nil, pre, false); err != nil || out != nil {
		t.Errorf("unexpected denial: %v %v", out, err)
	}
	post := delayedHook(t, agyCall(t, "slow-post", "p1", "mark_publish", map[string]any{"url": "/notes.md", "body": "# Notes\n\nplain"}))
	if out, err := gateResponse("antigravity-post", nil, post, false); err != nil || out != nil {
		t.Errorf("could not queue warning: %v %v", out, err)
	}
	if notes, err := pending.Drain("slow-post"); err != nil || len(notes) != 1 {
		t.Fatalf("queued warnings: %v %v", notes, err)
	}
	h := hook{Host: host.Antigravity, surface: "memory", event: "gate-pre"}
	input := delayedHook(t, agyCall(t, "slow-read", "r1", "mark_fetch", map[string]any{"url": "/notes.md"}))
	if out, err := h.handle(input); err != nil || out != nil {
		t.Errorf("unexpected read denial: %v %v", out, err)
	}
}

func TestDelayedInvocationDeliversPendingWarning(t *testing.T) {
	registrytest.SetupHome(t)
	t.Setenv(config.BrandFileEnv, "")
	if err := pending.Push("slow", host.Note{Text: "queued warning"}); err != nil {
		t.Fatal(err)
	}
	r := delayedHook(t, `{"conversationId":"slow","invocationNum":2}`)
	h := hook{Host: host.Antigravity, surface: "memory", event: "recall"}
	got := captureStdout(t, func() {
		if err := h.run(r); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(got, "queued warning") {
		t.Fatalf("missing warning: %s", got)
	}
	if notes, err := pending.Drain("slow"); err != nil || len(notes) != 0 {
		t.Fatal("warning left for next invocation", notes, err)
	}
}

func TestHookReadDeadline(t *testing.T) {
	for name, read := range map[string]func(io.Reader) error{
		"activity":       cmdActivity,
		"consent prompt": consentPrompt,
		"nudge": func(r io.Reader) error {
			_, err := readNudgeInput(host.Claude, r)
			return err
		},
		"codex": func(r io.Reader) error {
			_, err := codexHook("memory", "Stop", r)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := read(openHookPipe(t, `{"calls":[`)); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("partial input: %v", err)
			}
		})
	}
}

func TestEmptyHookInput(t *testing.T) {
	if raw, err := readHook(host.Claude, strings.NewReader(" \n"), hookInputBudget); raw != nil || err != nil {
		t.Fatal(string(raw), err)
	}
	if err := consentPrompt(strings.NewReader("")); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestCodexInputWindows(t *testing.T) {
	for event, seconds := range map[string]time.Duration{
		"PreToolUse": 16, "PostToolUse": 20, "Stop": 15, "UserPromptSubmit": 10,
	} {
		if got := codexInputBudget(event); got != seconds*time.Second {
			t.Errorf("%s: %s, want %ds", event, got, seconds)
		}
	}
}

func TestIncompleteLegacyWrite(t *testing.T) {
	for format, want := range map[string]string{
		"claude-pre":      `"permissionDecision":"deny"`,
		"cursor":          `"permission":"deny"`,
		"antigravity-pre": `"decision":"deny"`,
		"codex-pre":       `"permissionDecision":"deny"`,
		"json":            `"decision":"block"`,
	} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			const partial = `{"tool_name":"mark_append","tool_input":`
			for _, input := range []io.Reader{strings.NewReader(partial), openHookPipe(t, partial)} {
				start := time.Now()
				out, err := gateResponse(format, nil, input, false)
				if err != nil {
					t.Fatal(err)
				}
				if _, open := input.(*os.File); open && format == "cursor" && time.Since(start) < toolInputBudget {
					t.Error("Cursor denied the write before its input deadline")
				}
				raw, err := json.Marshal(out)
				if err != nil || !strings.Contains(string(raw), want) {
					t.Fatalf("%s: %v, want %s", raw, err, want)
				}
			}
		})
	}
}

func TestHookInputWithoutEOF(t *testing.T) {
	for _, payload := range []string{"", "{", `{"conversation_id":"one"}`} {
		t.Run(payload, func(t *testing.T) {
			got, err := hookPayload(openHookPipe(t, payload), 50*time.Millisecond)
			if !json.Valid([]byte(payload)) {
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal(err)
				}
			} else if err != nil || string(got) != payload {
				t.Fatal(string(got), err)
			}
		})
	}
}

func TestHookFailures(t *testing.T) {
	registrytest.SetupHome(t)
	t.Setenv(config.BrandFileEnv, "")
	for _, tc := range []struct {
		name        string
		hook        hook
		input, want string
	}{
		{"session unknown", hook{Host: host.Claude, event: "recall-first"}, `{"tool_name":"Bash","tool_input":{}}`, ""},
		{"malformed reply", hook{Host: host.Cursor, event: "consent-prompt"}, "{", `{"continue":true}`},
		{"null", hook{Host: host.Antigravity, event: "gate-pre"}, "null", `{"decision":"deny"`},
		{"unnamed", hook{Host: host.Antigravity, event: "gate-pre"}, `{"toolCall":{}}`, `{"decision":"deny"`},
		{"unnamed proxy", hook{Host: host.Antigravity, event: "gate-pre"}, `{"toolCall":{"name":"call_mcp_tool"}}`, `{"decision":"deny"`},
		{"invalid read", hook{Host: host.Antigravity, event: "gate-pre"}, `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"other","ToolName":"list","Arguments":"{"}}}`, "{}"},
		{"invalid write", hook{Host: host.Antigravity, event: "gate-pre"}, `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"soul","ToolName":"mark_publish","Arguments":"{"}}}`, `{"decision":"deny"`},
		{"unrelated", hook{Host: host.Antigravity, event: "gate-pre"}, `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"example","ToolName":"list","Arguments":{"body":"mark_publish"}}}}`, "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := strings.TrimSpace(captureStdout(t, func() {
				if err := tc.hook.run(strings.NewReader(tc.input)); err != nil {
					t.Fatal(err)
				}
			}))
			if !strings.HasPrefix(out, tc.want) || tc.want == "" && out != "" {
				t.Fatalf("%q, want prefix %q", out, tc.want)
			}
		})
	}
}

func TestSupervisedCommandTimeout(t *testing.T) {
	if writeBudget+killGrace >= 20*time.Second || 2*(setupBudget+killGrace) >= 650*time.Second {
		t.Fatal("child budgets exceed hook or startup timeout")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 30 & wait")
	cmd.Stdout = io.Discard
	at := time.Now()
	if err := supervise(ctx, cmd); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if time.Since(at) > killGrace+2*time.Second {
		t.Fatal("failed to stop child group")
	}
	if cmd.ProcessState == nil || cmd.ProcessState.Success() {
		t.Fatal("process not reaped")
	}
}

func TestSupervisionPreservesExitStatus(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "sh", "-c", "exit 7")
	var exit *exec.ExitError
	if err := supervise(t.Context(), cmd); !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatal(err)
	}
}

func TestStrictWriteRequiresNameAndArguments(t *testing.T) {
	for _, tc := range []struct{ format, input string }{
		{"cursor", "null"},
		{"claude-pre", "{}"},
		{"claude-pre", `{"tool_name":"mcp__demarkus-memory__mark_publish"}`},
		{"json", `{"tool":"mark_fetch","input":{}}`},
		{"antigravity-pre", `{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"soul","ToolName":"mark_append"}}}`},
	} {
		if _, err := gateResponse(tc.format, nil, strings.NewReader(tc.input), true); err == nil {
			t.Errorf("%s accepted %s", tc.format, tc.input)
		}
	}
	h := hook{Host: host.Antigravity, event: "gate-pre"}
	if _, err := h.handle(strings.NewReader(`{"toolCall":{"name":"call_mcp_tool","args":{"ToolName":"mark_append","Arguments":{"url":"/"}}}}`)); err == nil {
		t.Fatal("accepted write without server")
	}
}

func TestStrictCursorPrefixedWrite(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"plugin-memory.conf": "MODE=default\n"})
	payload := `{"tool_name":"MCP:mark_append","mcp_server_name":"demarkus-memory","tool_input":{"url":"/n.md","body":"hi"}}`
	decision, err := gateResponse("cursor", nil, strings.NewReader(payload), true)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := decision.(map[string]any); !ok || v["permission"] != "allow" {
		t.Fatal(decision)
	}
}
