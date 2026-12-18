package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/nudge"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

type cursorEvent struct {
	Event        string    `json:"hook_event_name"`
	Status       string    `json:"status"`
	Conversation string    `json:"conversation_id"`
	Tool         string    `json:"tool_name"`
	Input        host.Args `json:"tool_input"`
	Server       string    `json:"mcp_server_name"`
	Cwd          string    `json:"cwd"`
}

type cursorState struct {
	Changed bool
	Journal bool
	Nudged  bool
}

func cursorActivity(stdin io.Reader) (any, error) {
	var call cursorEvent
	if err := json.NewDecoder(stdin).Decode(&call); err != nil {
		return nil, err
	}
	if call.Conversation == "" {
		return nil, nil
	}
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "cursor-activity")
	key := sha256.Sum256([]byte(call.Conversation))
	path := filepath.Join(dir, fmt.Sprintf("%x.json", key))
	lock := filepath.Join(home, "cursor-locks", fmt.Sprintf("%x", key[0]%32))
	var out any
	err = statefile.WithLock(lock, func() error {
		if call.Event == "sessionEnd" {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		var state cursorState
		raw, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if call.Event == "stop" {
				return nil
			}
			if err := config.Sweep(dir, time.Now().Add(-7*24*time.Hour)); err != nil && !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(os.Stderr, "[demarkus-plugin] pruning Cursor sessions:", err)
			}
		case err != nil:
			return err
		default:
			if err := json.Unmarshal(raw, &state); err != nil {
				return err
			}
		}
		before := state
		out = state.apply(&call)
		if before == state {
			if len(raw) == 0 {
				return nil
			}
			now := time.Now()
			return os.Chtimes(path, now, now)
		}
		raw, err = json.Marshal(state)
		if err != nil {
			return err
		}
		return statefile.WriteFile(path, raw, 0o600)
	})
	return out, err
}

func (s *cursorState) apply(call *cursorEvent) any {
	switch call.Event {
	case "afterFileEdit":
		s.Changed = true
		s.Journal = false
	case "afterMCPExecution":
		if nudge.JournalWriteCall(&nudge.Input{ToolName: call.Tool, ToolInput: call.Input, McpServerName: call.Server}) {
			s.Journal = true
		}
	case "stop":
		if s.Nudged || call.Status != "completed" {
			return nil
		}
		in := nudge.Input{Event: "session-end", Surface: "memory", ConversationID: call.Conversation, Cwd: call.Cwd, ChangedFiles: s.Changed, JournalWrite: s.Journal}
		out := nudgeResponse(host.Cursor, true, &in)
		s.Nudged = out != nil
		return out
	}
	return nil
}
