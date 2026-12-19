package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/lockdir"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/nudge"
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

const (
	cursorChanged = "changed"
	cursorJournal = "journal-write"
	cursorNudged  = "nudged"
)

func cursorActivity(stdin io.Reader) (any, error) {
	var call cursorEvent
	if err := decodeHook(host.Cursor, stdin, &call); err != nil {
		return nil, err
	}
	if call.Conversation == "" {
		return nil, nil
	}
	if call.Event == "afterMCPExecution" && !nudge.JournalWriteCall(&nudge.Input{
		ToolName: call.Tool, ToolInput: call.Input, McpServerName: call.Server,
	}) {
		return nil, nil
	}
	if config.SafeID(call.Conversation) {
		return call.update(filepath.Join(os.TempDir(), "demarkus-memory-cursor-"+call.Conversation))
	}
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	return call.update(filepath.Join(home, "cursor-activity", call.key()))
}

func (c *cursorEvent) key() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(c.Conversation)))
}

func (c *cursorEvent) update(path string) (out any, err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if c.Event != "afterFileEdit" && c.Event != "afterMCPExecution" {
			return nil, nil
		}
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !cursorOwner(info) {
		return nil, errors.New("unsafe Cursor activity directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		return nil, errors.Join(err, errors.New("changed Cursor activity directory"))
	}
	if current.Mode().Perm()&0o077 != 0 {
		if err := root.Chmod(".", 0o700); err != nil {
			return nil, err
		}
	}
	return c.record(root, info)
}

func (c *cursorEvent) record(root *os.Root, info os.FileInfo) (out any, err error) {
	var reminder any
	if c.Event == "stop" {
		reminder, err = c.reminder(root)
		if err != nil || reminder == nil {
			return nil, err
		}
	}
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	err = lockdir.WithPrivateGuard(filepath.Join(home, "cursor-locks", c.key()), invocationInputBudget, func() error {
		linked, err := os.Lstat(root.Name())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !os.SameFile(info, linked) {
			return errors.Join(err, errors.New("changed Cursor activity directory"))
		}
		flags, err := cursorFlags(root)
		if err != nil {
			return err
		}
		switch c.Event {
		case "afterFileEdit":
			return errors.Join(setFlag(root, cursorChanged), clearFlag(root, cursorJournal))
		case "afterMCPExecution":
			return setFlag(root, cursorJournal)
		case "sessionEnd":
			if err := errors.Join(clearFlag(root, cursorChanged), clearFlag(root, cursorJournal), clearFlag(root, cursorNudged)); err != nil {
				return err
			}
			return os.Remove(root.Name())
		case "stop":
			if flags.pending() {
				if err := setFlag(root, cursorNudged); err != nil {
					return err
				}
				out = reminder
			}
		}
		return nil
	})
	return out, err
}

func cursorOwner(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

type cursorMarkers map[string]bool

func (flags cursorMarkers) pending() bool {
	return flags[cursorChanged] && !flags[cursorJournal] && !flags[cursorNudged]
}

func cursorFlags(root *os.Root) (cursorMarkers, error) {
	present := make(cursorMarkers)
	for _, name := range []string{cursorChanged, cursorJournal, cursorNudged} {
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !cursorOwner(info) || !info.Mode().IsRegular() || info.Size() != 0 {
			return nil, fmt.Errorf("invalid Cursor activity marker %q", name)
		}
		present[name] = true
	}
	return present, nil
}

func setFlag(root *os.Root, name string) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

func clearFlag(root *os.Root, name string) error {
	err := root.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (c *cursorEvent) reminder(root *os.Root) (any, error) {
	if c.Status != "completed" {
		return nil, nil
	}
	flags, err := cursorFlags(root)
	if err != nil || !flags.pending() {
		return nil, err
	}
	in := nudge.Input{Event: "session-end", Surface: "memory", ConversationID: c.Conversation, Cwd: c.Cwd, ChangedFiles: true}
	return nudgeResponse(host.Cursor, true, &in), nil
}
