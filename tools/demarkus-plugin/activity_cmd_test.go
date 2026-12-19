package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
)

func TestSessionActivity(t *testing.T) {
	registrytest.SetupHome(t)
	var state sessionActivity
	check := func(c observedCall, edited, journal bool) {
		t.Helper()
		if err := state.observe(c); err != nil {
			t.Fatal(err)
		}
		if state.ChangedFiles != edited || state.JournalWrite != journal {
			t.Fatalf("%v => %+v", c, state)
		}
	}
	check(observedCall{Tool: "mark_fetch", URL: "/journal/x.md"}, false, false)
	check(observedCall{Tool: "edit"}, true, false)
	check(observedCall{Tool: "demarkus_memory_mark_publish", URL: "/adr/x.md"}, true, false)
	check(observedCall{Tool: "mcp__memory__mark_append", Route: "today"}, true, true)
	check(observedCall{Tool: "read"}, true, true)
	for _, tool := range []string{"patch", "multiedit", "write", "Edit", "NotebookEdit", "editor_Write"} {
		check(observedCall{Tool: tool}, true, false)
		check(observedCall{Tool: "mark_publish", URL: "/project/journal/file.md"}, true, true)
	}
}

func TestActivityBatch(t *testing.T) {
	registrytest.SetupHome(t)
	raw := `{"changedFiles":true,"journalWrite":true,"taint":["first"],"calls":[
        {"tool":"patch"},
        {"tool":"webfetch","url":"https://user:secret@x.example/private?token=value#secret"},
        {"tool":"webfetch","url":"https://x.example/ignored"},
        {"tool":"shell","command":"env LANG=C sudo bash -lc 'wget https://x.example/token'"},
        {"tool":"websearch"}
    ]}`
	out := captureStdout(t, func() {
		if err := cmdActivity(strings.NewReader(raw)); err != nil {
			t.Fatal(err)
		}
	})
	var s sessionActivity
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatal(err)
	}
	want := []string{"first", "webfetch https://x.example", "shell download: wget"}
	if !s.ChangedFiles || s.JournalWrite || !slices.Equal(s.Taint, want) {
		t.Fatal(out)
	}
}

func TestNativeStampOnlyReturnsLabels(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"plugin-memory.conf": "MODE=default\n"})
	t.Setenv("DEMARKUS_TAINT_STRICTNESS", "ask")
	for _, verb := range []string{"publish", "append", "graph_publish", "fetch"} {
		raw := fmt.Sprintf(`{"tool":"mark_%s","input":{"url":"/notes.md","body":"unreturned","metadata":{"tags":"private-tag"}},"taint":["websearch"]}`, verb)
		out := captureStdout(t, func() { runGate(nil, strings.NewReader(raw)) })
		if strings.Contains(out, "unreturned") || strings.Contains(out, "private-tag") {
			t.Fatal(out)
		}
		if (verb == "publish") != strings.Contains(out, `"stamp":{"source-trust":"tainted","source-trust-from":"websearch"}`) {
			t.Fatal(verb, out)
		}
	}
}

func TestCursorSessionLifecycle(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	home := registrytest.SetupHomeWith(t, map[string]string{"plugin-memory.conf": "MODE=default\n"})
	t.Setenv(config.BrandFileEnv, "")
	send := func(id, event, extra string) any {
		t.Helper()
		raw := fmt.Sprintf(`{"conversation_id":%q,"hook_event_name":%q%s}`, id, event, extra)
		out, err := cursorActivity(strings.NewReader(raw))
		if err != nil {
			t.Error(err)
		}
		return out
	}
	id := "../abc/🦉"
	done := `,"status":"completed"`
	send(id, "afterFileEdit", "")
	dir := filepath.Join(home, ".demarkus", "cursor-activity")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	earlier := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, entries[0].Name()), earlier, earlier); err != nil {
		t.Fatal(err)
	}
	send("different/chat", "afterFileEdit", "")
	send("different/chat", "sessionEnd", "")
	if _, err := os.Stat(filepath.Join(dir, entries[0].Name(), "changed")); err != nil {
		t.Fatalf("idle conversation lost its edit: %v", err)
	}
	send(id, "afterMCPExecution", `,"tool_name":"mark_append","tool_input":"{\"route\":\"today\"}"`)
	if send(id, "stop", done) != nil {
		t.Fatal("journal ignored")
	}
	send(id, "afterFileEdit", "")
	send(id, "afterMCPExecution", `,"tool_name":"mark_fetch","tool_input":{"route":"today"}`)
	if send(id, "stop", `,"status":"aborted"`) != nil || send("___abc__", "stop", done) != nil {
		t.Fatal("wrong conversation")
	}
	var got atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if send(id, "stop", done) != nil {
				got.Add(1)
			}
		})
	}
	wg.Wait()
	if got.Load() != 1 {
		t.Fatalf("%d reminders", got.Load())
	}
	send(id, "sessionEnd", "")
	for _, path := range []string{dir, filepath.Join(home, ".demarkus", "cursor-locks")} {
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != 0 {
			t.Fatal(path, entries, err)
		}
	}
}

func TestCursorWaitsForConcurrentEdit(t *testing.T) {
	home := registrytest.SetupHome(t)
	c := cursorEvent{Conversation: "busy", Event: "afterFileEdit"}
	dir := filepath.Join(home, ".demarkus", "cursor-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	guard, err := os.OpenFile(filepath.Join(dir, c.key()), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(guard.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(errors.Join(err, guard.Close()))
	}
	path := filepath.Join(t.TempDir(), "chat")
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := c.update(path)
		done <- err
	}()
	<-started
	select {
	case updateErr := <-done:
		t.Fatalf("update completed while locked: %v", errors.Join(updateErr, guard.Close()))
	case <-time.After(400 * time.Millisecond):
	}
	if err := errors.Join(guard.Close(), <-done); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, cursorChanged)); err != nil {
		t.Fatal(err)
	}
}

func TestCursorStopSurvivesGuardCleanupFailure(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{"plugin-memory.conf": "MODE=default\n"})
	t.Setenv(config.BrandFileEnv, "")
	t.Setenv("TMPDIR", t.TempDir())
	c := cursorEvent{Event: "afterFileEdit", Conversation: "cleanup", Status: "completed"}
	path := filepath.Join(os.TempDir(), "chat")
	if _, err := c.update(path); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".demarkus", "cursor-locks")
	lock := filepath.Join(dir, c.key())
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	c.Event = "stop"
	reminder, err := c.update(path)
	if restoreErr := os.Chmod(dir, 0o700); restoreErr != nil {
		t.Fatal(restoreErr)
	}
	if reminder == nil || err != nil && !errors.Is(err, os.ErrPermission) {
		t.Fatalf("lost reminder: %v, %v", reminder, err)
	}
	if _, statErr := os.Stat(lock); statErr == nil && err == nil {
		t.Error("cleanup failure hidden")
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal(statErr)
	}
	if again, err := c.update(path); again != nil || err != nil {
		t.Fatal("duplicate reminder", again, err)
	}
}

func TestCursorEditsDuringStop(t *testing.T) {
	for _, event := range []string{"afterMCPExecution", "sessionEnd"} {
		t.Run(event, func(t *testing.T) { cursorDuringStop(t, event) })
	}
}

func cursorDuringStop(t *testing.T, event string) {
	t.Helper()
	home := registrytest.SetupHomeWith(t, map[string]string{"plugin-memory.conf": "MODE=default\n"})
	t.Setenv(config.BrandFileEnv, "")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	git := "#!/bin/sh\n: > \"$HOME/waiting\"\nwhile [ ! -f \"$HOME/ready\" ]; do sleep 0.02; done\n"
	if err := os.WriteFile(filepath.Join(home, "git"), []byte(git), 0o700); err != nil {
		t.Fatal(err)
	}
	send := func(id, event string) any {
		t.Helper()
		raw := fmt.Sprintf(`{"conversation_id":%q,"hook_event_name":%q,"status":"completed","tool_name":"mark_append","tool_input":{"route":"today"}}`, id, event)
		out, err := cursorActivity(strings.NewReader(raw))
		if err != nil {
			t.Error(err)
		}
		return out
	}
	send("chat0", "afterFileEdit")
	stop := make(chan any, 1)
	go func() { stop <- send("chat0", "stop") }()
	until := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(home, "waiting")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) || time.Now().After(until) {
			t.Errorf("Git did not start: %v", err)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	send("chat25", "afterFileEdit")
	send("chat0", event)
	if err := os.WriteFile(filepath.Join(home, "ready"), nil, 0o600); err != nil {
		t.Error(err)
	}
	if <-stop != nil {
		t.Errorf("stop ignored concurrent %s", event)
	}
	if send("chat25", "stop") == nil {
		t.Error("other conversation lost its edit")
	}
}

func TestCursorShellHandoff(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"plugin-memory.conf": "MODE=default\n"})
	t.Setenv(config.BrandFileEnv, "")
	t.Setenv("TMPDIR", t.TempDir())
	dir := filepath.Join(os.TempDir(), "demarkus-memory-cursor-old")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mark := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	send := func(event string) any {
		t.Helper()
		payload := fmt.Sprintf(`{"conversation_id":"old","hook_event_name":%q,"status":"completed","tool_name":"mark_append","tool_input":{"route":"today"}}`, event)
		out, err := cursorActivity(strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	mark("changed")
	mark("journal-write")
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	inherited, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := inherited.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := syscall.Flock(int(inherited.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0o755, 0o775} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		if send("stop") != nil {
			t.Fatal("old journal ignored")
		}
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("unsafe marker directory after handoff from %o: %v", mode, err)
		}
	}
	send("afterFileEdit")
	if _, err := os.Stat(filepath.Join(dir, "journal-write")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale journal", err)
	}
	if send("stop") == nil {
		t.Fatal("edit lost")
	}
	if _, err := os.Stat(filepath.Join(dir, "nudged")); err != nil {
		t.Fatal(err)
	}
	send("sessionEnd")
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("sentinels retained", err)
	}
	send("afterFileEdit")
	send("afterMCPExecution")
	for _, name := range []string{"changed", "journal-write"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	mark("nudged")
	send("afterFileEdit")
	if send("stop") != nil {
		t.Fatal("old reminder repeated")
	}
	send("sessionEnd")
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := cursorActivity(strings.NewReader(`{"conversation_id":"old","hook_event_name":"afterFileEdit"}`)); err == nil {
		t.Fatal("followed symlink")
	}
	other := filepath.Join(os.TempDir(), "demarkus-memory-cursor-alias")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(other, "changed")); err != nil {
		t.Fatal(err)
	}
	if _, err := cursorActivity(strings.NewReader(`{"conversation_id":"alias","hook_event_name":"afterFileEdit"}`)); err == nil {
		t.Fatal("accepted symlink marker")
	}
}
