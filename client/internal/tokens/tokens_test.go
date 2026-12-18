package tokens

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
)

func TestLoad_NewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")

	s, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(s.Hosts()) != 0 {
		t.Errorf("expected empty store, got %d entries", len(s.Hosts()))
	}
}

func TestLoad_ExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	data := `["localhost:6309"]
token = "abc123"

["example.com:6309"]
token = "def456"
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := s.Get("localhost:6309"); got != "abc123" {
		t.Errorf("localhost token: got %q, want %q", got, "abc123")
	}
	if got := s.Get("example.com:6309"); got != "def456" {
		t.Errorf("example token: got %q, want %q", got, "def456")
	}
}

func TestLoad_InvalidTOML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	if err := os.WriteFile(path, []byte("not valid {{{"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for invalid TOML")
	}
}

func TestGet_NotFound(t *testing.T) {
	dir := t.TempDir()
	s, _ := Load(filepath.Join(dir, "tokens.toml"))

	if got := s.Get("unknown:6309"); got != "" {
		t.Errorf("expected empty string, got %q", got)
	}
}

func TestSetAndGet(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	s, _ := Load(path)

	if err := s.Set("localhost:6309", "my-token"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	if got := s.Get("localhost:6309"); got != "my-token" {
		t.Errorf("Get after Set: got %q, want %q", got, "my-token")
	}

	// Verify persisted to disk.
	s2, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := s2.Get("localhost:6309"); got != "my-token" {
		t.Errorf("Get after reload: got %q, want %q", got, "my-token")
	}
}

func TestSetOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	s, _ := Load(path)

	_ = s.Set("localhost:6309", "old-token")
	_ = s.Set("localhost:6309", "new-token")

	if got := s.Get("localhost:6309"); got != "new-token" {
		t.Errorf("Get after overwrite: got %q, want %q", got, "new-token")
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	s, _ := Load(path)

	_ = s.Set("localhost:6309", "my-token")
	if err := s.Remove("localhost:6309"); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if got := s.Get("localhost:6309"); got != "" {
		t.Errorf("Get after Remove: got %q, want empty", got)
	}

	// Verify persisted.
	s2, _ := Load(path)
	if got := s2.Get("localhost:6309"); got != "" {
		t.Errorf("Get after reload: got %q, want empty", got)
	}
}

func TestHosts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	s, _ := Load(path)

	_ = s.Set("b.com:6309", "tok1")
	_ = s.Set("a.com:6309", "tok2")

	hosts := s.Hosts()
	if len(hosts) != 2 {
		t.Fatalf("hosts count: got %d, want 2", len(hosts))
	}
	if hosts[0] != "a.com:6309" {
		t.Errorf("first host: got %q, want %q", hosts[0], "a.com:6309")
	}
	if hosts[1] != "b.com:6309" {
		t.Errorf("second host: got %q, want %q", hosts[1], "b.com:6309")
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := s.Set("localhost:6309", "stored-token"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	const origin = "localhost:6309"
	if err := s.Set("other.example:6309", "other-stored"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	tests := []struct {
		name   string
		cred   Credential
		host   string
		envVal string
		store  *Store
		want   string
	}{
		{"explicit wins", Credential{Explicit: "flag-token", Origin: origin}, origin, "", s, "flag-token"},
		{"env wins over store", Credential{Origin: origin}, origin, "env-token", s, "env-token"},
		{"store fallback", Credential{Origin: origin}, origin, "", s, "stored-token"},
		{"nil store", Credential{Origin: origin}, origin, "", nil, ""},
		{"unknown host", Credential{Origin: origin}, "unknown:6309", "", s, ""},
		{"explicit wins even with env", Credential{Explicit: "flag-token", Origin: origin}, origin, "env-token", s, "flag-token"},
		{"explicit never reaches a foreign host", Credential{Explicit: "flag-token", Origin: origin}, "evil.example:6309", "", s, ""},
		{"env never reaches a foreign host", Credential{Origin: origin}, "evil.example:6309", "env-token", s, ""},
		{"foreign host still gets its stored token", Credential{Explicit: "flag-token", Origin: origin}, "other.example:6309", "env-token", s, "other-stored"},
		{"no origin scopes flag and env to no host", Credential{Explicit: "flag-token"}, origin, "env-token", s, "stored-token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DEMARKUS_AUTH", tt.envVal)
			got := Resolve(tt.cred, tt.host, tt.store)
			if got != tt.want {
				t.Errorf("Resolve() = %q, want %q", got, tt.want)
			}
			// The resolver the client hands to crawls must follow the same rule.
			var resolver fetch.TokenResolver = Resolver{Credential: tt.cred, Store: tt.store}
			if got := resolver.Token(tt.host); got != tt.want {
				t.Errorf("Resolver.Token() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := LoadDefault()
	if s == nil {
		t.Fatal("LoadDefault returned nil")
	}
	if got := s.Get("nonexistent:6309"); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestGet_NilStore(t *testing.T) {
	var s *Store
	if got := s.Get("localhost:6309"); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestSave_CreatesDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deep", "tokens.toml")
	s, _ := Load(path)

	if err := s.Set("localhost:6309", "tok"); err != nil {
		t.Fatalf("Set with nested dir: %v", err)
	}

	// Verify file exists with restrictive permissions.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("file permissions: got %o, want 600", info.Mode().Perm())
	}
}

func TestLoadDefaultReportsBrokenFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".mark"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".mark", "tokens.toml"), []byte("not [valid"), 0o600); err != nil {
		t.Fatal(err)
	}

	var logged []string
	warnf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { warnf = log.Printf })

	if s := LoadDefault(); s == nil || s.Get("any:6309") != "" {
		t.Fatalf("want an empty store, got %v", s)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "tokens.toml") {
		t.Errorf("logged = %q, want one line naming the file", logged)
	}
}

// A reader racing a save must never see a truncated, empty file.
func TestSaveNeverExposesEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.toml")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("keep:6309", "tok"); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		for i := range 200 {
			if err := s.Set("churn:6309", fmt.Sprint(i)); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
		r, err := Load(path)
		if err != nil {
			t.Fatalf("load during save: %v", err)
		}
		if r.Get("keep:6309") != "tok" {
			t.Fatal("reader saw a store without the kept token")
		}
	}
}

func TestLoadDefaultReadsTokensDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".mark", "tokens.d")
	// Mimic a kubelet projected volume: ..data holds the files, names are symlinks.
	data := filepath.Join(dir, "..2026_09_24")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "team-a:6309"), []byte("raw-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "empty:6309"), []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..2026_09_24", filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"team-a:6309", "empty:6309"} {
		if err := os.Symlink(filepath.Join("..data", name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".mark", "tokens.toml"), []byte("[\"team-b:6309\"]\ntoken = \"toml-b\"\n[\"team-a:6309\"]\ntoken = \"toml-a\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var logged []string
	warnf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { warnf = log.Printf })

	s := LoadDefault()
	if got := s.Get("team-a:6309"); got != "toml-a" {
		t.Errorf("tokens.toml should win: got %q", got)
	}
	if got := s.Get("team-b:6309"); got != "toml-b" {
		t.Errorf("team-b: got %q", got)
	}
	if got := s.Get("empty:6309"); got != "" {
		t.Errorf("empty file should not register: got %q", got)
	}
	if got := s.Hosts(); strings.Join(got, ",") != "team-a:6309,team-b:6309" {
		t.Errorf("Hosts: got %v", got)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "empty token") {
		t.Errorf("expected one empty-token warning, got %v", logged)
	}

	// Remove the toml override: the tokens.d value surfaces and Set never persists it.
	if err := os.Remove(filepath.Join(home, ".mark", "tokens.toml")); err != nil {
		t.Fatal(err)
	}
	s = LoadDefault()
	if got := s.Get("team-a:6309"); got != "raw-a" {
		t.Errorf("tokens.d fallback: got %q", got)
	}
	if err := s.Set("team-c:6309", "c"); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(home, ".mark", "tokens.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "raw-a") {
		t.Errorf("tokens.d entry leaked into tokens.toml: %s", saved)
	}
}

func TestLoadReadsSiblingTokensDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.toml")
	if err := os.MkdirAll(DirPath(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(DirPath(path), "team-a:6309"), []byte("raw-a"), 0o600); err != nil {
		t.Fatal(err)
	}
	// No tokens.toml at all: `demarkus token list` must still see tokens.d hosts.
	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := s.Hosts(); len(got) != 1 || got[0] != "team-a:6309" {
		t.Errorf("Hosts: got %v", got)
	}
	if got := s.Get("team-a:6309"); got != "raw-a" {
		t.Errorf("Get: got %q", got)
	}
}

func TestLoadDefaultKeepsDirWhenFileBroken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".mark", "tokens.d")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "team-a:6309"), []byte("raw-a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".mark", "tokens.toml"), []byte("not [valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	warnf = func(string, ...any) {}
	t.Cleanup(func() { warnf = log.Printf })

	if got := LoadDefault().Get("team-a:6309"); got != "raw-a" {
		t.Errorf("broken tokens.toml dropped tokens.d entry: got %q", got)
	}
}

func TestDirPathEmpty(t *testing.T) {
	if got := DirPath(""); got != "" {
		t.Errorf("DirPath(\"\") = %q, want empty", got)
	}
	if got := loadDir(""); len(got) != 0 {
		t.Errorf("loadDir(\"\") = %v, want empty", got)
	}
}

func TestLoadDirMissingIsSilent(t *testing.T) {
	var logged []string
	warnf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { warnf = log.Printf })
	if got := loadDir(filepath.Join(t.TempDir(), "nope")); len(got) != 0 {
		t.Errorf("expected empty map, got %v", got)
	}
	if len(logged) != 0 {
		t.Errorf("missing dir must not warn: %v", logged)
	}
}

// Two stores loaded from one file are two processes: a write from one must
// not drop what the other wrote since, and a failed write changes neither.
func TestSetKeepsWhatAnotherProcessWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.toml")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Set("a:6309", "token-a"); err != nil {
		t.Fatal(err)
	}
	if err := second.Set("b:6309", "token-b"); err != nil {
		t.Fatal(err)
	}
	if got := second.Get("a:6309"); got != "token-a" {
		t.Errorf("the second writer holds %q for a:6309, want what the first wrote", got)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Get("a:6309") != "token-a" || reloaded.Get("b:6309") != "token-b" {
		t.Errorf("file holds %v, want both tokens", reloaded.Hosts())
	}
	if err := os.WriteFile(path, []byte("not = [toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := second.Set("c:6309", "token-c"); err == nil || second.Get("c:6309") != "" {
		t.Errorf("a write over an unreadable file: err %v, store holds %q", err, second.Get("c:6309"))
	}
}

func TestReadSoulFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "team's token")
	if err := os.WriteFile(path, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if token, err := ReadFile(path); err != nil || token != "secret" {
		t.Fatalf("reading a valid file: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "relative", dir, link, filepath.Join(dir, "missing")} {
		if _, err := ReadFile(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	for _, content := range []string{"", "  ", "line\nline", "line\rline", strings.Repeat("a", 1<<16+1)} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFile(path); err == nil {
			t.Error("accepted invalid file")
		}
	}
}
