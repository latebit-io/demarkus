package mcpconfig

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/knowledge"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

func cursorHelper(t *testing.T) (bin, path string) {
	t.Helper()
	home := registrytest.SetupHome(t)
	bin = filepath.Join(home, ".demarkus", "bin", "demarkus-plugin")
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ \"$*\" = 'hook supported' ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, filepath.Join(home, ".cursor", "mcp.json")
}

func TestCursorAgentRequiresMemoryLauncher(t *testing.T) {
	bin, path := cursorHelper(t)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CursorMemory(); err == nil || !strings.Contains(err.Error(), "update") {
		t.Fatalf("legacy helper: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("configured an unavailable launcher: %v", err)
	}
}

func cursorBroker(t *testing.T) string {
	t.Helper()
	t.Setenv("DEMARKUS_KNOWLEDGE_JOIN_ALLOW_HTTP", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/.well-known/oauth-protected-resource" {
			t.Errorf("unexpected broker request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestCursorAgentSetup(t *testing.T) {
	bin, path := cursorHelper(t)
	if err := AddHTTP(host.Cursor, "other", "https://other.example/mcp"); err != nil {
		t.Fatal(err)
	}
	url := cursorBroker(t)
	for _, repeat := range []bool{false, true} {
		if repeat {
			registrytest.FailWritesTo(t, "mcp.json")
		}
		if err := CursorMemory(); err != nil {
			t.Fatal(err)
		}
		name, err := CursorKnowledge(url + "/")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := knowledge.URL(name); err != nil || got != url {
			t.Fatalf("registered %q: %q, %v", name, got, err)
		}
		m, err := loadMcp(path)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"other":              host.Cursor.HTTPEntry("https://other.example/mcp"),
			config.LocalMemoryID: map[string]any{"command": bin, "args": []any{"launch"}},
			name:                 host.Cursor.HTTPEntry(url + "/mcp"),
		}
		if !reflect.DeepEqual(m.servers(), want) {
			t.Fatalf("Cursor entries = %v, want %v", m.servers(), want)
		}
	}
}

func TestCursorAgentKeepsConflictingEntries(t *testing.T) {
	for _, name := range []string{"demarkus-memory", "Demarkus_Memory", "127"} {
		t.Run(name, func(t *testing.T) {
			_, path := cursorHelper(t)
			if err := Add(host.Cursor, name, "custom", nil); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if name == "127" {
				_, err = CursorKnowledge(cursorBroker(t))
			} else {
				err = CursorMemory()
			}
			if err == nil || !strings.Contains(err.Error(), "configured differently") {
				t.Fatalf("conflict error = %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("conflicting entry changed: %s, %v", after, err)
			}
			if names, err := config.Records("knowledge-systems"); err != nil || len(names) != 0 {
				t.Fatalf("unexpected knowledge registration: %v, %v", names, err)
			}
		})
	}
}

func TestCursorAgentRollsBackFailedBrokerSetup(t *testing.T) {
	for _, file := range []string{"mcp.json", "knowledge-systems", "knowledge-urls"} {
		t.Run(file, func(t *testing.T) {
			_, path := cursorHelper(t)
			registrytest.FailWritesTo(t, file)
			if _, err := CursorKnowledge(cursorBroker(t)); err == nil {
				t.Fatal("expected write failure")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("Cursor config after failed join: %v", err)
			}
			for _, name := range []string{"knowledge-systems", "knowledge-urls"} {
				if rows, err := config.Records(name); err != nil || len(rows) != 0 {
					t.Errorf("%s after failed join: %v, %v", name, rows, err)
				}
			}
		})
	}
}

func TestCursorAgentKeepsConcurrentConfigEdit(t *testing.T) {
	_, path := cursorHelper(t)
	if err := Add(host.Cursor, "original", "first", nil); err != nil {
		t.Fatal(err)
	}
	const edited = `{"mcpServers":{"other":{"command":"second"}}}`
	original := statefile.Writer
	t.Cleanup(func() { statefile.Writer = original })
	statefile.Writer = func(target string, data []byte, mode os.FileMode, check func() error) error {
		if target != path {
			return original(target, data, mode, check)
		}
		return original(target, data, mode, func() error {
			if err := statefile.WriteFile(path, []byte(edited), mode); err != nil {
				t.Fatal(err)
			}
			return check()
		})
	}
	if _, err := CursorKnowledge(cursorBroker(t)); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("expected a config conflict, got %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != edited {
		t.Errorf("lost editor changes: %s, %v", data, err)
	}
	if temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".mcp.json.*.tmp")); err != nil || len(temps) != 0 {
		t.Errorf("staged files after conflict: %v, %v", temps, err)
	}
	for _, name := range []string{"knowledge-systems", "knowledge-urls"} {
		if rows, err := config.Records(name); err != nil || len(rows) != 0 {
			t.Errorf("%s after conflict: %v, %v", name, rows, err)
		}
	}
}

func TestCursorAgentPreservesConfigData(t *testing.T) {
	_, path := cursorHelper(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const existing = `{"mcpServers":{"other":{"id":9007199254740993}}}`
	if err := os.WriteFile(path, []byte(existing+"{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CursorMemory(); err == nil {
		t.Fatal("accepted trailing data")
	}
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CursorMemory(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), "9007199254740993") {
		t.Fatalf("modified another server: %s, %v", got, err)
	}
}

func TestCursorAgentKeepsDanglingSymlink(t *testing.T) {
	_, path := cursorHelper(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing.json", path); err != nil {
		t.Fatal(err)
	}
	if err := CursorMemory(); err == nil {
		t.Fatal("accepted dangling symlink")
	}
	if got, err := os.Readlink(path); err != nil || got != "missing.json" {
		t.Fatalf("symlink now points to %q, %v", got, err)
	}
}
