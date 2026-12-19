package mcpconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

func TestSaveMcpPreservesModeAndSymlink(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "dotfiles", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(realPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(realPath, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	link := filepath.Join(dir, "mcp.json")
	if err := os.Symlink(realPath, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	m, err := loadMcp(link)
	if err != nil {
		t.Fatal(err)
	}
	m.servers()["x"] = map[string]any{"command": "y"}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}

	linkInfo, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat link: %v", err)
	}
	if linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Error("symlinked config was replaced by a regular file")
	}
	realInfo, err := os.Stat(realPath)
	if err != nil {
		t.Fatalf("stat target: %v", err)
	}
	if got := realInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %o, want the original 0600", got)
	}
	data, err := os.ReadFile(realPath)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if !bytes.Contains(data, []byte(`"x"`)) {
		t.Errorf("target was not rewritten: %q", data)
	}
}

func TestSaveMcpNewFileDefaultsTo0644(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	m, err := loadMcp(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("mode = %o, want 0644 for a new config", got)
	}
}

func TestSaveMcpRejectsChangedTarget(t *testing.T) {
	for _, initial := range []string{"absent", "regular", "symlink"} {
		t.Run(initial, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "mcp.json")
			first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
			for _, file := range []string{first, second} {
				if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch initial {
			case "regular":
				if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(first, path); err != nil {
					t.Fatal(err)
				}
			}
			m, err := loadMcp(path)
			if err != nil {
				t.Fatal(err)
			}
			if initial != "absent" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(second, path); err != nil {
				t.Fatal(err)
			}
			if err := m.save(); err == nil {
				t.Error("accepted a different config target")
			}
			if target, err := os.Readlink(path); err != nil || target != second {
				t.Fatalf("config link: %q, %v", target, err)
			}
			for _, file := range []string{first, second} {
				if data, err := os.ReadFile(file); err != nil || string(data) != "{}" {
					t.Errorf("changed %s: %s, %v", file, data, err)
				}
			}
		})
	}
}

func TestMcpAddRemoveList(t *testing.T) {
	registrytest.SetupHome(t)
	if err := Add(host.Pi, "foo", "bash", []string{"/x.sh"}); err != nil {
		t.Fatal(err)
	}
	if err := AddHTTP(host.Pi, "kb", "https://b/mcp"); err != nil {
		t.Fatal(err)
	}
	names, _ := List(host.Pi)
	if len(names) != 2 {
		t.Fatalf("want 2 servers, got %v", names)
	}
	existed, _ := Remove(host.Pi, "foo")
	if !existed {
		t.Error("foo should have existed")
	}
	existed, _ = Remove(host.Pi, "nope")
	if existed {
		t.Error("nope should not exist")
	}
}

func TestMcpRejectsArrayConfig(t *testing.T) {
	home := registrytest.SetupHome(t)
	cfgDir := filepath.Join(home, ".config", "mcp")
	_ = os.MkdirAll(cfgDir, 0o755)
	cfg := filepath.Join(cfgDir, "mcp.json")
	_ = os.WriteFile(cfg, []byte("[]"), 0o644)
	// A malformed (array) config must error, NOT be silently reset + written back.
	if err := Add(host.Pi, "foo", "bash", nil); err == nil {
		t.Fatal("array-shaped config should error, not silently reset")
	}
	if b, _ := os.ReadFile(cfg); strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("malformed config must be left untouched, got %q", string(b))
	}
}

func TestMcpCursorHarnessPathAndShape(t *testing.T) {
	home := registrytest.SetupHome(t)
	if err := Add(host.Cursor, "mem", "/bin/x", []string{"mcp-serve"}); err != nil {
		t.Fatal(err)
	}
	if err := AddHTTP(host.Cursor, "kb", "https://b/mcp"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, ".cursor", "mcp.json"))
	if err != nil {
		t.Fatalf("cursor config not written: %v", err)
	}
	if strings.Contains(string(b), "\"auth\"") {
		t.Fatalf("cursor HTTP entry must not carry an auth key: %s", b)
	}
	if !strings.Contains(string(b), "\"url\": \"https://b/mcp\"") {
		t.Fatalf("cursor HTTP entry missing url: %s", b)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "mcp", "mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("pi config must be untouched under the cursor harness: %v", err)
	}
}
