package join

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/project/projecttest"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/catalog"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/knowledge"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

func TestAdoptionPreservesConnectionsUntilBinding(t *testing.T) {
	for name, slug := range map[string]string{"team": "team-soul", "TEAM": "team-soul", "old": "team"} {
		t.Run(name, func(t *testing.T) {
			home := registrytest.SetupHome(t)
			if _, err := Memory("prior.example", "", false, home); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, ".demarkus", "project-souls")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			const host = "mark://api.team.example:7000"
			result, err := Adopt(host, "original", true, name)
			if err != nil {
				t.Fatal(err)
			}
			if result.Slug != slug || result.Host != host || !result.Insecure {
				t.Fatalf("adoption result: %+v", result)
			}
			if _, err := Adopt(host, "", true, name); err == nil {
				t.Fatal("overwrote an existing store")
			}
			if token, err := os.ReadFile(result.TokenFile); err != nil || string(token) != "original" {
				t.Fatalf("credentials changed: %v", err)
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
				t.Fatalf("binding changed: %q, %v", after, err)
			}
		})
	}
}

func TestAdoptionResumesAfterSavingCredentials(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{"soul-team-soul.token": "original", "project-souls": "/proj\tprior\n"})
	path := filepath.Join(home, ".demarkus", "soul-team-soul.token")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Adopt("team.example", "original", false, "team")
	if err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(result.TokenFile); err != nil || !os.SameFile(before, after) {
		t.Fatalf("replaced saved credential: %v", err)
	}
	if row, ok, err := catalog.RemoteRow(result.Slug); err != nil || !ok || row.TokenFile != path {
		t.Fatalf("catalog row: %+v, %v", row, err)
	}
	if rows, err := config.ProjectBindings(); err != nil || len(rows) != 1 || rows[0].Store != "prior" {
		t.Fatalf("bindings: %+v, %v", rows, err)
	}
}

func TestAdoptionRejectsUnsafeCredentialRecovery(t *testing.T) {
	for _, test := range []string{"no-token", "symlink", "shared", "readable"} {
		t.Run(test, func(t *testing.T) {
			home := registrytest.SetupHome(t)
			path := filepath.Join(home, ".demarkus", "soul-team-soul.token")
			token := "original"
			if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
				t.Fatal(err)
			}
			switch test {
			case "no-token":
				token = ""
			case "symlink":
				if err := os.Rename(path, path+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+".original", path); err != nil {
					t.Fatal(err)
				}
			case "shared":
				registrytest.RegisterRow(t, config.MemoryRow{Slug: "other", Host: "mark://other.example", TokenFile: path})
			case "readable":
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Adopt("team.example", token, false, "team"); err == nil || !strings.Contains(err.Error(), "credentials") {
				t.Fatalf("credential conflict: %v", err)
			}
			if body, err := os.ReadFile(path); err != nil || string(body) != "original" {
				t.Fatalf("previous credential lost: %v", err)
			}
			if _, ok, err := catalog.RemoteRow("team-soul"); err != nil || ok {
				t.Fatalf("unexpected catalog change: %v, %v", ok, err)
			}
		})
	}
}

func TestAdoptionRejectsCredentialAliases(t *testing.T) {
	for _, kind := range []string{"spelling", "symlink", "hardlink", "absent", "dangling", "directory"} {
		t.Run(kind, func(t *testing.T) {
			home := registrytest.SetupHome(t)
			dir := filepath.Join(home, ".demarkus")
			const filename = "soul-team-soul.token"
			path := filepath.Join(dir, filename)
			other := filepath.Join(dir, "other.token")
			absent := kind == "absent" || kind == "dangling" || kind == "directory"
			if !absent {
				if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "spelling", "absent":
				other = dir + "/./" + filename
			case "symlink", "dangling":
				if err := os.Symlink(filename, other); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(path, other); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Symlink(dir, other); err != nil {
					t.Fatal(err)
				}
				other = filepath.Join(other, filename)
			}
			registrytest.RegisterRow(t, config.MemoryRow{Slug: "other", Host: "mark://other.example", TokenFile: other})
			if _, err := Adopt("team.example", "original", false, "team"); err == nil || !strings.Contains(err.Error(), "credentials") {
				t.Fatalf("expected credential conflict, got %v", err)
			}
			if absent {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("created a shared credential: %v", err)
				}
			}
		})
	}
}

func TestAdoptionRejectsInvalidCredentials(t *testing.T) {
	home := registrytest.SetupHome(t)
	for _, input := range []struct{ host, token string }{
		{"team.example", " "},
		{"mark://team.example#token=%20", ""},
		{"team.example", "PRIVATE\x00"},
		{"mark://team.example#token=PRIVATE%00", ""},
	} {
		if _, err := Adopt(input.host, input.token, false, "team"); err == nil || !strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("expected token error, got %v", err)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, ".demarkus", "soul-team-soul.token")); !os.IsNotExist(err) {
		t.Fatalf("unexpected credential write: %v", err)
	}
	if rows, err := config.RemoteMemoryRows(); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected catalog change: %v, %v", rows, err)
	}
}

func TestAdoptionKeepsUnclaimedCredentials(t *testing.T) {
	home := registrytest.SetupHomeWith(t, map[string]string{"soul-team-soul.token": "preserve"})
	if _, err := Adopt("team.example", "new", false, "team"); err == nil {
		t.Fatal("accepted an occupied credential path")
	}
	data, err := os.ReadFile(filepath.Join(home, ".demarkus", "soul-team-soul.token"))
	if err != nil || string(data) != "preserve" {
		t.Fatalf("credentials changed: %v", err)
	}
	if rows, err := config.RemoteMemoryRows(); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected catalog change: %v, %v", rows, err)
	}
}

func TestAdoptionCannotReactivateStaleBindings(t *testing.T) {
	for _, slug := range []string{"team-soul", "TEAM_SOUL"} {
		t.Run(slug, func(t *testing.T) {
			bindings := "/current\tprior\n/other\t" + slug + "\n"
			registrytest.SetupHomeWith(t, map[string]string{"project-souls": bindings})
			if _, err := Adopt("team.example", "", false, "team"); err == nil || !strings.Contains(err.Error(), "binding") {
				t.Fatalf("expected stale binding conflict, got %v", err)
			}
			if rows, err := config.RemoteMemoryRows(); err != nil || len(rows) != 0 {
				t.Fatalf("unexpected catalog change: %v, %v", rows, err)
			}
		})
	}
}

func TestMemoryJoinAndCollision(t *testing.T) {
	home := registrytest.SetupHome(t)
	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Memory("soul.demarkus.io", "tok", true, repo)
	if err != nil {
		t.Fatal(err)
	}
	if res.Slug != "soul" {
		t.Fatalf("slug: want soul, got %s", res.Slug)
	}
	// token written 0600
	info, err := os.Stat(res.TokenFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token file perms: %v %v", err, info)
	}
	// binding recorded
	if b, _ := catalog.IsMemory("soul"); !b {
		t.Error("soul should be a catalog memory")
	}
	// collision: a different host under the same slug is rejected
	if _, err := Memory("soul.other.net", "t2", false, ""); err == nil {
		t.Error("expected slug collision error for a different host")
	}
	// re-join same host is fine (idempotent upsert)
	if _, err := Memory("soul.demarkus.io", "tok2", true, ""); err != nil {
		t.Errorf("re-join same host should succeed: %v", err)
	}
	// reserved slug rejected
	if _, err := Memory("demarkus-memory.example.com", "", false, ""); err == nil {
		t.Error("expected reserved-slug rejection")
	}
	// the branded MCP server name is reserved too
	if _, _, err := catalog.SetLocalAlias("brain"); err != nil {
		t.Fatal(err)
	}
	if _, err := Memory("brain.example.com", "", false, ""); err == nil {
		t.Error("expected alias-slug rejection")
	}
	if err := knowledge.Register("brain", ""); err == nil {
		t.Error("expected alias-slug rejection on knowledge register")
	}
	// a slug the routing predicate would read as "<plugin>_<alias>" is reserved too
	if _, _, err := catalog.SetLocalAlias("memory"); err != nil {
		t.Fatal(err)
	}
	if _, err := Memory("acme-memory.example.com", "", false, ""); err == nil {
		t.Error("expected plugin-prefixed alias rejection on join")
	}
	if err := knowledge.Register("acme-memory", ""); err == nil {
		t.Error("expected plugin-prefixed alias rejection on knowledge register")
	}
}

func TestMemoryJoinRollsBackBindingFailure(t *testing.T) {
	home := registrytest.SetupHome(t)
	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	registrytest.FailWritesTo(t, "project-souls")

	if _, err := Memory("soul.demarkus.io", "secret", false, repo); err == nil {
		t.Fatal("Memory succeeded despite binding failure")
	}
	for _, name := range []string{"souls", "project-souls", "soul-soul.token"} {
		path := filepath.Join(home, ".demarkus", name)
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("partial state remains at %s: %v", path, err)
		}
	}
}

func TestMemoryJoinRestoresExistingStateOnBindingFailure(t *testing.T) {
	home := registrytest.SetupHome(t)
	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Memory("soul.demarkus.io", "old-token", false, repo); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		filepath.Join(home, ".demarkus", "souls"),
		filepath.Join(home, ".demarkus", "project-souls"),
		filepath.Join(home, ".demarkus", "soul-soul.token"),
	}
	before := make(map[string]string, len(paths))
	beforeMode := make(map[string]os.FileMode, len(paths))
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = string(body)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		beforeMode[path] = info.Mode().Perm()
	}

	registrytest.FailWritesTo(t, "project-souls")
	if _, err := Memory("soul.demarkus.io", "new-token", true, repo); err == nil {
		t.Fatal("Memory succeeded despite binding failure")
	}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != before[path] {
			t.Errorf("state changed at %s: got %q, want %q", path, body, before[path])
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != beforeMode[path] {
			t.Errorf("mode changed at %s: got %o, want %o", path, info.Mode().Perm(), beforeMode[path])
		}
	}
}

func TestMemoryJoinWithoutTokenRemovesManagedToken(t *testing.T) {
	home := registrytest.SetupHome(t)
	if _, err := Memory("soul.demarkus.io", "old-token", false, ""); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(home, ".demarkus", "soul-soul.token")
	if _, err := Memory("soul.demarkus.io", "", false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tokenPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed token remains after tokenless rejoin: %v", err)
	}
	row, ok, err := catalog.RemoteRow("soul")
	if err != nil || !ok || row.TokenFile != "-" {
		t.Fatalf("tokenless row = %+v, ok=%v, err=%v", row, ok, err)
	}
}

func TestMemoryJoinWithoutTokenRemovesOrphanManagedToken(t *testing.T) {
	home := registrytest.SetupHome(t)
	tokenPath := filepath.Join(home, ".demarkus", "soul-soul.token")
	if err := os.MkdirAll(filepath.Dir(tokenPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenPath, []byte("orphan-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Memory("soul.demarkus.io", "", false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tokenPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan managed token remains after tokenless join: %v", err)
	}
}

func TestMemoryJoinWithoutTokenPreservesExternalTokenReference(t *testing.T) {
	home := registrytest.SetupHome(t)
	tokenPath := filepath.Join(home, "external.token")
	if err := os.WriteFile(tokenPath, []byte("external-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	registrytest.RegisterRow(t, config.MemoryRow{Slug: "soul", Host: "mark://soul.demarkus.io", TokenFile: tokenPath})
	if _, err := Memory("soul.demarkus.io", "", false, ""); err == nil || !strings.Contains(err.Error(), "externally managed token file") {
		t.Fatalf("tokenless rejoin error = %v", err)
	}
	row, ok, err := catalog.RemoteRow("soul")
	if err != nil || !ok || row.TokenFile != tokenPath {
		t.Fatalf("external token row = %+v, ok=%v, err=%v", row, ok, err)
	}
	body, err := os.ReadFile(tokenPath)
	if err != nil || string(body) != "external-token" {
		t.Fatalf("external token changed: body=%q err=%v", body, err)
	}
}

func TestMemoryJoinWithTokenReportsReplacedExternalTokenReference(t *testing.T) {
	home := registrytest.SetupHome(t)
	externalPath := filepath.Join(home, "external.token")
	if err := os.WriteFile(externalPath, []byte("external-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	registrytest.RegisterRow(t, config.MemoryRow{Slug: "soul", Host: "mark://soul.demarkus.io", TokenFile: externalPath})
	warning, joinErr := registrytest.CaptureStderr(t, func() error {
		_, err := Memory("soul.demarkus.io", "managed-token", false, "")
		return err
	})
	if joinErr != nil {
		t.Fatal(joinErr)
	}
	if !strings.Contains(warning, externalPath) || !strings.Contains(warning, "old external token file still exists") {
		t.Fatalf("warning = %q", warning)
	}
	if body, err := os.ReadFile(externalPath); err != nil || string(body) != "external-token" {
		t.Fatalf("external token changed: body=%q err=%v", body, err)
	}
}

func TestMemoryJoinDoesNotReportExternalTokenReplacementAfterRollback(t *testing.T) {
	home := registrytest.SetupHome(t)
	externalPath := filepath.Join(home, "external.token")
	if err := os.WriteFile(externalPath, []byte("external-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	registrytest.RegisterRow(t, config.MemoryRow{Slug: "soul", Host: "mark://soul.demarkus.io", TokenFile: externalPath})
	registrytest.FailWritesTo(t, "project-souls")
	warning, joinErr := registrytest.CaptureStderr(t, func() error {
		_, err := Memory("soul.demarkus.io", "managed-token", false, filepath.Join(home, "repo"))
		return err
	})
	if joinErr == nil {
		t.Fatal("Memory succeeded despite binding failure")
	}
	if warning != "" {
		t.Fatalf("warning after rollback = %q", warning)
	}
	row, ok, err := catalog.RemoteRow("soul")
	if err != nil || !ok || row.TokenFile != externalPath {
		t.Fatalf("external token row after rollback = %+v, ok=%v, err=%v", row, ok, err)
	}
}

func TestMemoryJoinRestoresDeletedTokenOnLaterFailure(t *testing.T) {
	home := registrytest.SetupHome(t)
	if _, err := Memory("soul.demarkus.io", "old-token", false, ""); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(home, ".demarkus", "soul-soul.token")
	registrytest.FailWritesTo(t, "project-souls")
	if _, err := Memory("soul.demarkus.io", "", false, filepath.Join(home, "repo")); err == nil {
		t.Fatal("Memory succeeded despite binding failure")
	}
	body, err := os.ReadFile(tokenPath)
	if err != nil || string(body) != "old-token" {
		t.Fatalf("token rollback: body=%q err=%v", body, err)
	}
	info, err := os.Stat(tokenPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token rollback mode: info=%v err=%v", info, err)
	}
}

func TestMemoryJoinURLWithFragment(t *testing.T) {
	home := registrytest.SetupHome(t)
	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Memory("mark://kb.example.com#token=fragtok", "", false, repo)
	if err != nil {
		t.Fatal(err)
	}
	if res.Slug != "kb" || res.Host != "mark://kb.example.com" {
		t.Fatalf("slug/host: got %s %s", res.Slug, res.Host)
	}
	b, err := os.ReadFile(res.TokenFile)
	if err != nil || string(b) != "fragtok" {
		t.Fatalf("token file: %v %q", err, b)
	}

	row, ok, err := catalog.RemoteRow("kb")
	if err != nil || !ok {
		t.Fatalf("RemoteRow: %v ok=%v", err, ok)
	}
	if row.Host != "mark://kb.example.com" || row.Insecure {
		t.Fatalf("row round trip: %+v", row)
	}

	// Conflicting explicit --token and fragment token is rejected.
	if _, err := Memory("mark://kb2.example.com#token=a", "b", false, ""); err == nil {
		t.Error("expected conflict error for --token + fragment token")
	}
	// Bad fragment key fails loudly.
	if _, err := Memory("mark://kb3.example.com#tokn=a", "", false, ""); err == nil {
		t.Error("expected error for unknown fragment key")
	}
	// Bracketed IPv6 would derive a garbage slug; the join-URL path rejects it.
	if _, err := Memory("mark://[2001:db8::1]:6309#token=a", "", false, ""); err == nil {
		t.Error("expected error for bracketed IPv6 join URL")
	}
	// Malformed hosts on the legacy (no-fragment) path fail loudly too.
	for _, bad := range []string{
		"mark://kb.example.com?x=1",
		"mark://user@kb.example.com",
		"mark://kb.example.com/docs",
	} {
		if _, err := Memory(bad, "t", false, ""); err == nil {
			t.Errorf("expected error for malformed host %q", bad)
		}
	}
}

func TestMemoryJoinBroker(t *testing.T) {
	t.Setenv("DEMARKUS_KNOWLEDGE_JOIN_ALLOW_HTTP", "1")
	registrytest.SetupHome(t)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/oauth-protected-resource" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	res, err := Memory(ts.URL, "", false, "")
	if err != nil {
		t.Fatalf("Memory(broker): %v", err)
	}
	if !res.Broker || res.McpURL != res.Host+"/mcp" {
		t.Errorf("broker result = %+v", res)
	}
	if res.TokenFile != "-" {
		t.Errorf("broker memory must not reference a token file, got %q", res.TokenFile)
	}
	// Catalog row lands in SOULS (destination gate + binding apply).
	row, ok, err := catalog.RemoteRow(res.Slug)
	if err != nil || !ok {
		t.Fatalf("catalog row missing after broker join: ok=%v err=%v", ok, err)
	}
	if row.Host != res.Host {
		t.Errorf("catalog host = %q, want %q", row.Host, res.Host)
	}

	// A token alongside an HTTPS broker URL is rejected: OAuth owns auth.
	if _, err := Memory(ts.URL, "sekret", false, ""); err == nil {
		t.Error("broker join accepted a token")
	}
}

func TestValidateBrokerEndpointRejectsUserinfo(t *testing.T) {
	t.Setenv("DEMARKUS_KNOWLEDGE_JOIN_ALLOW_HTTP", "1")
	registrytest.SetupHome(t)

	requests := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	withUser := strings.Replace(ts.URL, "http://", "http://user:password@", 1)
	if _, err := Memory(withUser, "", false, ""); err == nil || !strings.Contains(err.Error(), "userinfo") {
		t.Fatalf("userinfo URL err = %v, want userinfo rejection", err)
	}
	// The rejection must happen before any request: credentials in the
	// URL must never reach the wire as a Basic Authorization header.
	if requests != 0 {
		t.Fatalf("userinfo URL produced %d requests, want 0", requests)
	}
	// No catalog row may exist for the bogus "user" slug.
	if _, ok, err := catalog.RemoteRow("user"); err != nil || ok {
		t.Fatalf("catalog row after rejected join: ok=%v err=%v", ok, err)
	}
}

// A join from a linked worktree binds the main checkout, as /soul-default does.
func TestMemoryJoinFromAWorktreeBindsTheMainCheckout(t *testing.T) {
	home := registrytest.SetupHome(t)
	root := t.TempDir()
	main, wt := filepath.Join(root, "app"), filepath.Join(root, "app.feat")
	projecttest.Repo(t, main, projecttest.Origin("https://example.com/org/app.git"))
	projecttest.Worktree(t, filepath.Join(main, ".git"), wt)
	bindings := filepath.Join(home, ".demarkus", "project-souls")
	if err := os.WriteFile(bindings, []byte(wt+"\tgone\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Memory("soul.demarkus.io", "secret", false, wt); err != nil {
		t.Fatal(err)
	}
	rows, err := os.ReadFile(bindings)
	if err != nil {
		t.Fatal(err)
	}
	if want := main + "\tsoul\n"; string(rows) != want {
		t.Fatalf("project-souls = %q, want %q", rows, want)
	}
}

func TestMemoryAndKnowledgeNamesAreExclusive(t *testing.T) {
	t.Run("memory first", func(t *testing.T) {
		registrytest.SetupHome(t)
		if _, err := Memory("mcp.team-one.example.org", "", false, ""); err != nil {
			t.Fatal(err)
		}
		for _, slug := range []string{"team-one", "Team_One"} {
			if err := knowledge.Register(slug, "https://other.example.org"); err == nil || !strings.Contains(err.Error(), "remote soul") {
				t.Fatalf("register %q: %v", slug, err)
			}
			if url, err := knowledge.URL(slug); err != nil || url != "" {
				t.Fatalf("broker URL %q, %v", url, err)
			}
		}
		if systems, err := config.ListKnowledgeSystems(); err != nil || len(systems) != 0 {
			t.Fatalf("systems %v, %v", systems, err)
		}
	})
	t.Run("knowledge first", func(t *testing.T) {
		home := registrytest.SetupHome(t)
		if err := knowledge.Register("Team_One", "https://team-one.example.org"); err != nil {
			t.Fatal(err)
		}
		if _, err := Memory("team-one.example.net", "secret", false, home); err == nil || !strings.Contains(err.Error(), "knowledge system") {
			t.Fatalf("join: %v", err)
		}
		for _, name := range []string{"project-souls", "souls", "soul-team-one.token"} {
			if _, err := os.Stat(filepath.Join(home, ".demarkus", name)); !os.IsNotExist(err) {
				t.Fatalf("%s: expected absent, got %v", name, err)
			}
		}
	})
}

func TestConcurrentMemoryAndKnowledgeRegistration(t *testing.T) {
	registrytest.SetupHome(t)
	results := make(chan error, 2)
	go func() {
		_, err := Memory("team.example.org", "", false, "")
		results <- err
	}()
	go func() { results <- knowledge.Register("team", "https://team.example.net") }()
	if first, second := <-results, <-results; (first == nil) == (second == nil) {
		t.Fatalf("exactly one registration must succeed: %v, %v", first, second)
	}
}
