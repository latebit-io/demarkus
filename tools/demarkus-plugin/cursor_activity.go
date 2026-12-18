package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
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
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(call.Conversation))
	path := filepath.Join(home, "cursor-activity", fmt.Sprintf("%x", key))
	if config.SafeID(call.Conversation) {
		path = filepath.Join(os.TempDir(), "demarkus-memory-cursor-"+call.Conversation)
	}
	lock := filepath.Join(home, "cursor-locks", fmt.Sprintf("%x", key[0]%32))
	var out any
	err = statefile.WithLock(lock, func() error {
		var updateErr error
		out, updateErr = call.update(path)
		return updateErr
	})
	return out, err
}

func (c *cursorEvent) update(path string) (out any, err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if c.Event != "afterFileEdit" && c.Event != "afterMCPExecution" {
			return nil, nil
		}
		if !config.SafeID(c.Conversation) {
			if err := config.Sweep(filepath.Dir(path), time.Now().Add(-7*24*time.Hour)); err != nil && !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(os.Stderr, "[demarkus-plugin] pruning Cursor sessions:", err)
			}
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
	if current.Mode().Perm()&0o022 != 0 {
		if err := root.Chmod(".", 0o700); err != nil {
			return nil, err
		}
	}
	present, err := cursorFlags(root)
	if err != nil {
		return nil, err
	}
	if c.Event == "sessionEnd" {
		if err := errors.Join(clearFlag(root, cursorChanged), clearFlag(root, cursorJournal), clearFlag(root, cursorNudged)); err != nil {
			return nil, err
		}
		return nil, os.Remove(path)
	}
	now := time.Now()
	if err := root.Chtimes(".", now, now); err != nil {
		return nil, err
	}
	switch c.Event {
	case "afterFileEdit":
		return nil, errors.Join(setFlag(root, cursorChanged), clearFlag(root, cursorJournal))
	case "afterMCPExecution":
		return nil, setFlag(root, cursorJournal)
	case "stop":
		return c.stop(root, present)
	}
	return nil, nil
}

func cursorOwner(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

func cursorFlags(root *os.Root) (map[string]bool, error) {
	present := make(map[string]bool)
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

func (c *cursorEvent) stop(root *os.Root, present map[string]bool) (any, error) {
	if c.Status != "completed" {
		return nil, nil
	}
	if present[cursorNudged] || present[cursorJournal] || !present[cursorChanged] {
		return nil, nil
	}
	in := nudge.Input{Event: "session-end", Surface: "memory", ConversationID: c.Conversation, Cwd: c.Cwd, ChangedFiles: true}
	out := nudgeResponse(host.Cursor, true, &in)
	if out == nil {
		return nil, nil
	}
	return out, setFlag(root, cursorNudged)
}
