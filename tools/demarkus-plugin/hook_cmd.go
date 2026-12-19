package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/gate"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/guidance"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

type hook struct {
	host.Host
	surface string
	event   string
	root    string
}

func cmdHook(args []string) error {
	if len(args) == 1 && args[0] == "supported" {
		return nil
	}
	if len(args) == 2 && args[0] == "supported" && args[1] == "payload" {
		_, err := fmt.Fprintln(os.Stdout, "payload")
		return err
	}
	if len(args) == 1 && args[0] == "payload" {
		raw, err := hookPayload(os.Stdin, toolInputBudget)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(raw)
		return err
	}
	if len(args) != 3 || (args[1] != "memory" && args[1] != "knowledge") {
		return errors.New("expected hook <host> <memory|knowledge> <event>")
	}
	h, ok := host.ForHook(args[0])
	if !ok && args[0] != "codex" {
		return fmt.Errorf("unknown hook host %q", args[0])
	}
	root := os.Getenv("PLUGIN_ROOT")
	if root == "" {
		return errors.New("missing PLUGIN_ROOT")
	}
	if err := os.Setenv(config.BrandFileEnv, filepath.Join(root, "context", "brand.json")); err != nil {
		return err
	}
	if args[0] == "codex" {
		if args[1] == "memory" && args[2] == "SessionStart" {
			if err := prepareMemory(false); err != nil {
				return err
			}
		}
		return cmdCodex(args[1:])
	}
	call := hook{Host: h, surface: args[1], event: args[2], root: root}
	return call.run(os.Stdin)
}

var errUnsupportedHook = errors.New("unsupported hook")

func (h *hook) run(stdin io.Reader) error {
	out, err := h.handle(stdin)
	if err != nil {
		switch {
		case errors.Is(err, errUnsupportedHook):
			return err
		case h.event == "gate-pre", h.event == "consent-pre":
			if !h.Defers {
				return err
			}
			out = map[string]string{"decision": "deny", "reason": "Demarkus could not check this call. Retry or reinstall the helper."}
		case h.event == "consent-prompt":
			out = map[string]bool{"continue": true}
		}
		fmt.Fprintf(os.Stderr, "[demarkus-plugin] %s %s: %v\n", h.Name, h.event, err)
	}
	if out == nil && h.Defers {
		out = struct{}{}
	}
	printJSON(out)
	return nil
}

func (h *hook) preFormat() string {
	if h.Name == "cursor" {
		return h.Name
	}
	return h.Name + "-pre"
}

func (h *hook) handle(stdin io.Reader) (any, error) {
	switch h.event {
	case "session-start":
		return h.start(stdin)
	case "gate-pre", "consent-pre":
		return h.protect(stdin)
	case "gate-post":
		return gateResponse(h.Name+"-post", nil, stdin, false)
	case "recall-first":
		return gateResponse(h.preFormat(), gate.RecallFirst, stdin, false)
	case "consult-first":
		return gateResponse(h.preFormat(), gate.ConsultFirst, stdin, false)
	case "consent-prompt":
		return nil, consentEvent("prompt", h.preFormat(), stdin)
	case "consent-stop":
		return nil, consentEvent("settle", h.preFormat(), stdin)
	case "activity":
		if h.Name == "cursor" && h.surface == "memory" {
			return cursorActivity(stdin)
		}
	case "recall", "promote", "session-end", "consent":
		in, err := readNudgeInput(h.Host, stdin)
		if err != nil {
			return nil, err
		}
		in.Event = h.event
		in.Surface = h.surface
		return nudgeResponse(h.Host, true, &in), nil
	}
	return nil, fmt.Errorf("%w: %s %s", errUnsupportedHook, h.Name, h.event)
}

func (h *hook) start(stdin io.Reader) (any, error) {
	brand, err := config.HookBrand()
	if err != nil {
		return nil, err
	}
	in := guidance.Input{Surface: h.surface, GuidanceFile: filepath.Join(h.root, "context", "session-guidance.md")}
	if brand.ConsentMode == "opt-in" || h.HasPayload() {
		applySession(&in, h.Host, stdin)
	}
	if h.surface == "memory" {
		if err := prepareMemory(true); err != nil {
			return nil, err
		}
	}
	return guidanceResponse(h.Host, true, &in)
}

func (h *hook) protect(stdin io.Reader) (any, error) {
	budget := toolInputBudget
	if h.Name == "claude" && h.event == "gate-pre" {
		budget = writeBudget
	}
	if h.Name == "antigravity" && h.event == "gate-pre" {
		deadline := time.Now().Add(budget)
		raw, err := hookPayload(stdin, budget)
		if err != nil {
			return nil, err
		}
		var event struct {
			ToolCall host.ToolCall `json:"toolCall"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return nil, err
		}
		name := event.ToolCall.Name
		innerName := event.ToolCall.Args.First("ToolName")
		if strings.TrimSpace(name) == "" || (name == "call_mcp_tool" && strings.TrimSpace(innerName) == "") {
			return nil, errors.New("missing tool name")
		}
		call, err := host.AntigravityCall(name, event.ToolCall.Args)
		if name == "call_mcp_tool" && call.Tool == "call_mcp_tool" {
			if inner, ok := toolname.Parse(innerName); ok && inner.StoreWrite() {
				return nil, errors.New("no server for proxied write")
			}
		}
		pt, ok := toolname.Parse(call.Tool)
		if !ok || !pt.StoreWrite() {
			if err != nil {
				fmt.Fprintln(os.Stderr, "[demarkus-plugin] ignored non-write:", err)
			}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		stdin = bytes.NewReader(raw)
		budget = min(writeBudget, time.Until(deadline))
	}
	args := []string{"gate", "--strict", "--format", h.preFormat()}
	if h.event == "consent-pre" {
		args = []string{"consent", "--format", h.preFormat()}
	}
	var data bytes.Buffer
	if err := runHelper(args, budget, stdin, &data); err != nil {
		return nil, fmt.Errorf("%s failed, call blocked: %w", h.event, err)
	}
	reply := bytes.TrimSpace(data.Bytes())
	if len(reply) == 0 && h.Name == "claude" {
		return nil, nil
	}
	if !json.Valid(reply) {
		return nil, fmt.Errorf("%s returned an invalid verdict, call blocked", h.event)
	}
	return json.RawMessage(reply), nil
}
