package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestParseMemoryJoinArgsAcceptsFlagsAfterHost(t *testing.T) {
	opts, err := parseMemoryJoinArgs([]string{"mark://example.com", "--bind", "/project", "--insecure"}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if opts.host != "mark://example.com" || opts.bind != "/project" || !opts.insecure {
		t.Fatalf("unexpected options: %+v", opts)
	}
}

func TestParseMemoryJoinArgsReadsTokenFromStdin(t *testing.T) {
	opts, err := parseMemoryJoinArgs([]string{"--token-stdin", "mark://example.com"}, strings.NewReader("secret\n"))
	if err != nil {
		t.Fatal(err)
	}
	if opts.token != "secret" {
		t.Fatalf("token = %q, want secret", opts.token)
	}
}

func TestAdoptionDefersProjectBinding(t *testing.T) {
	opts, err := parseMemoryJoinArgs([]string{"mark://team", "--token-stdin", "--adopt", "team"}, strings.NewReader("test"))
	if err != nil || opts.adopt != "team" || opts.bind != "" || opts.token != "test" {
		t.Fatalf("adoption options: %v", err)
	}
	for _, flags := range [][]string{{"--adopt", "team", "--bind", "/repo"}, {"--adopt="}, {"--adopt"}} {
		if _, err := parseMemoryJoinArgs(append([]string{"mark://team"}, flags...), strings.NewReader("")); err == nil {
			t.Errorf("accepted %q", flags)
		}
	}
}

func TestParseMemoryJoinArgsRejectsTwoTokenSources(t *testing.T) {
	_, err := parseMemoryJoinArgs([]string{"mark://example.com", "--token", "secret", "--token-stdin"}, strings.NewReader("other"))
	if err == nil {
		t.Fatal("parseMemoryJoinArgs accepted two token sources")
	}
}

func TestParseMemoryJoinArgsPreservesFlagPackageForms(t *testing.T) {
	opts, err := parseMemoryJoinArgs([]string{"-token=secret", "-bind", "/project", "--insecure=false", "--", "mark://example.com"}, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if opts.host != "mark://example.com" || opts.token != "secret" || opts.bind != "/project" || opts.insecure {
		t.Fatalf("unexpected options: %+v", opts)
	}
}

func TestParseMemoryJoinArgsBoundsTokenStdin(t *testing.T) {
	token := strings.Repeat("x", maxMemoryJoinTokenInput)
	opts, err := parseMemoryJoinArgs([]string{"--token-stdin", "mark://example.com"}, strings.NewReader(token))
	if err != nil {
		t.Fatal(err)
	}
	if opts.token != token {
		t.Fatalf("token length = %d, want %d", len(opts.token), len(token))
	}
	_, err = parseMemoryJoinArgs([]string{"--token-stdin", "mark://example.com"}, strings.NewReader(token+"x"))
	if err == nil {
		t.Fatal("parseMemoryJoinArgs accepted token input over the limit")
	}
}

func TestParseMemoryJoinArgsRejectsEmptyTokenFlag(t *testing.T) {
	for _, args := range [][]string{
		{"--token=", "mark://example.com"},
		{"--token", "", "mark://example.com"},
	} {
		if _, err := parseMemoryJoinArgs(args, strings.NewReader("")); err == nil {
			t.Fatalf("parseMemoryJoinArgs(%q) accepted an empty token", args)
		}
	}
}

func TestRegistryPromoteTargetReportsCanonicalPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stdout, err := os.CreateTemp(t.TempDir(), "stdout-")
	if err != nil {
		t.Fatal(err)
	}
	originalStdout := os.Stdout
	os.Stdout = stdout
	registryPromoteTarget([]string{"add", "acme", "/shared//nested/", "Nested"})
	os.Stdout = originalStdout
	if err := stdout.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(stdout.Name())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(body), "OK: registered promote target acme /shared/nested\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestSplitMcpHarnessLeavesChildArgsAlone(t *testing.T) {
	h, rest, err := splitMcpHarness([]string{"--harness", "cursor", "add", "srv", "/bin/x", "--harness", "child"})
	if err != nil || h != "cursor" {
		t.Fatalf("harness = %q, err = %v", h, err)
	}
	if strings.Join(rest, " ") != "add srv /bin/x --harness child" {
		t.Fatalf("child args altered: %v", rest)
	}
	h, rest, err = splitMcpHarness([]string{"add", "srv", "/bin/x", "--harness=cursor"})
	if err != nil || h != "" || strings.Join(rest, " ") != "add srv /bin/x --harness=cursor" {
		t.Fatalf("trailing flag must stay a child arg: %q %v %v", h, rest, err)
	}
	if _, _, err := splitMcpHarness([]string{"--harness"}); err == nil {
		t.Fatal("dangling --harness should error")
	}
}

func TestSetEnvReplacesInheritedValue(t *testing.T) {
	env := setEnv([]string{"HOME=/h", "DEMARKUS_MCP_SOUL_PROMPTS=on", "PATH=/bin"}, "DEMARKUS_MCP_SOUL_PROMPTS", "off")
	if len(env) != 3 || env[2] != "DEMARKUS_MCP_SOUL_PROMPTS=off" || env[0] != "HOME=/h" || env[1] != "PATH=/bin" {
		t.Fatalf("env = %v", env)
	}
	for _, entry := range env[:2] {
		if strings.HasPrefix(entry, "DEMARKUS_MCP_SOUL_PROMPTS=") {
			t.Fatalf("inherited value survived: %v", env)
		}
	}
}

// The provider rides the environment the same way: an inherited one is some
// other server's, and only a host-tools start names this binary.
func TestMcpServeEnvScopesTheToolProvider(t *testing.T) {
	inherited := []string{"PATH=/bin", toolProviderEnv + "=/other/plugin"}
	for provider, want := range map[string][]string{"": nil, "/me/plugin": {toolProviderEnv + "=/me/plugin"}} {
		var got []string
		for _, entry := range mcpServeEnv(inherited, "", provider) {
			if strings.HasPrefix(entry, toolProviderEnv+"=") {
				got = append(got, entry)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("provider %q: entries = %v, want %v", provider, got, want)
		}
	}
}

func TestMcpServeEnvHidesRetiredToolsOfOlderBinaries(t *testing.T) {
	var got []string
	for _, entry := range mcpServeEnv([]string{"DEMARKUS_MCP_PROFILE=full"}, "", "") {
		if strings.HasPrefix(entry, "DEMARKUS_MCP_PROFILE=") {
			got = append(got, entry)
		}
	}
	if !slices.Equal(got, []string{"DEMARKUS_MCP_PROFILE=lean"}) {
		t.Fatalf("profile entries = %v, want one lean", got)
	}
}

func TestMcpServeEnvScopesAuthToTheCatalogToken(t *testing.T) {
	inherited := []string{"PATH=/bin", "DEMARKUS_AUTH=users-other-token", "DEMARKUS_MCP_SOUL_PROMPTS=on"}
	tests := []struct {
		name     string
		token    string
		wantAuth []string
	}{
		{"catalog token replaces the inherited one", "catalog-token", []string{"DEMARKUS_AUTH=catalog-token"}},
		{"no catalog token leaves none", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var auth, prompts []string
			for _, entry := range mcpServeEnv(inherited, tt.token, "") {
				switch {
				case strings.HasPrefix(entry, "DEMARKUS_AUTH="):
					auth = append(auth, entry)
				case strings.HasPrefix(entry, "DEMARKUS_MCP_SOUL_PROMPTS="):
					prompts = append(prompts, entry)
				}
			}
			if !slices.Equal(auth, tt.wantAuth) {
				t.Errorf("DEMARKUS_AUTH entries = %v, want %v", auth, tt.wantAuth)
			}
			if !slices.Equal(prompts, []string{"DEMARKUS_MCP_SOUL_PROMPTS=off"}) {
				t.Errorf("soul prompt entries = %v, want one off", prompts)
			}
		})
	}
}
