package mcpconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManualConnections(t *testing.T) {
	const managed = `Checking servers
soul: /bin/demarkus-plugin mcp-serve --memory soul - Connected
legacy: memory-remote-wrapper.sh demarkus-mcp -host mark://managed - Connected
example: echo demarkus-mcp -host mark://example - Connected
local: demarkus-mcp -token secret - Connected`
	if got := manualConnections(managed); got != "NONE" {
		t.Fatal(got)
	}
	list := managed + `
old: "/Program Files/bin/demarkus-mcp" -host mark://other:7000 -token PRIVATE -insecure - Connected
public: demarkus-mcp --host=mark://public/ - Connected
tokened: demarkus-mcp -token=SECRET -host=mark://test/#token=SECRET - Failed`
	if got := manualConnections(list); got != "MANUAL\nold\tmark://other:7000\t1\t1\npublic\tmark://public\t0\t0\ntokened\tmark://test\t0\t1" {
		t.Fatal(got)
	}
}

func TestManualRowsUseJoinableTargets(t *testing.T) {
	for line, want := range map[string]string{
		"--host mark://team - ⏸ Pending approval (run `claude` to approve)":          "MANUAL\ns\tmark://team\t0\t0",
		"--host mark://team - - Not checked (folder not trusted; run `claude` here)": "MANUAL\ns\tmark://team\t0\t0",
		`-host mark://$SITE.example -token $P`:                                       "NONE",
		`-host mark://public -token $P`:                                              "MANUAL\ns\tmark://public\t0\t1",
		`-cache-dir /a - b -host mark://team - Failed to connect`:                    "MANUAL\ns\tmark://team\t0\t0",
		`-cache-dir /Users/me/Library/Application Support/cache -host mark://team`:   "MANUAL\ns\tmark://team\t0\t0",
		`--tool-provider=/shared/My Tools/provider -host mark://team - Connected`:    "MANUAL\ns\tmark://team\t0\t0",
		`-cache-dir "/Users/me/Library/Application Support/cache" -host mark://team`: "MANUAL\ns\tmark://team\t0\t0",
		`-cache-dir '/a b' -host "mark://team" -token 'private value'`:               "MANUAL\ns\tmark://team\t0\t1",
		`-cache-dir=/a\ b -host mark://team -token=private\ value -insecure`:         "MANUAL\ns\tmark://team\t1\t1",
		`-host mark://team -cache-dir "/a b" -insecure`:                              "MANUAL\ns\tmark://team\t1\t0",
		`-cache-dir "/a b -host mark://team`:                                         "NONE",
		"-host mark://host -insecure -insecure=false":                                "MANUAL\ns\tmark://host\t0\t0",
		"-host=mark://host -insecure=1 -token=secret":                                "MANUAL\ns\tmark://host\t1\t1",
		"-host mark://foo\u202e.example":                                             "NONE",
		"-host mark://host -dial-address localhost:7000":                             "NONE",
		"-host mark://host -- -host mark://elsewhere -token secret":                  "MANUAL\ns\tmark://host\t0\t0",
		"-profile lean --no-cache -host mark://host -version":                        "NONE",
		"-token SECRET -host mark://user:secret@host":                                "NONE",
		"-host mark://host#token=secret":                                             "MANUAL\ns\tmark://host\t0\t1",
	} {
		if got := manualConnections("s: demarkus-mcp " + line); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestClaudeEntry(t *testing.T) {
	const bin = "/home/Foo Bar/.demarkus/bin/demarkus-plugin"
	const prefix = "team:\n  Scope: User config (all projects)\n  Status: ✔ Connected\n  Type: stdio\n  Command: "
	const managed = prefix + bin + "\n  Args: mcp-serve --memory team\n"
	const manual = prefix + "demarkus-mcp\n  Args: --host mark://team\n"
	for detail, want := range map[string]string{
		managed: "MANAGED\tuser",
		manual:  "DIRECT\tuser\tteam\tmark://team\t0\t0\tteam-soul",
		manual + "  Environment:\n    DEMARKUS_AUTH=PRIVATE\n":                              "DIRECT\tuser\tteam\tmark://team\t0\t1\tteam-soul",
		strings.NewReplacer("User", "Local", "mark://team", "mark://other").Replace(manual): "DIRECT\tlocal\tteam\tmark://other\t0\t0\tother",
		prefix + "/a b/demarkus-mcp\n  Args: -host mark://team -insecure -token PRIVATE":    "DIRECT\tuser\tteam\tmark://team\t1\t1\tteam-soul",
	} {
		if got, err := claudeEntry(detail, "team", bin); err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
	for _, detail := range []string{
		"PRIVATE",
		strings.Replace(managed, "User", "Unknown", 1),
		strings.Replace(managed, "team:", "different:", 1),
		strings.Replace(managed, bin, "/other/demarkus-plugin", 1),
		strings.Replace(managed, "--memory team", "--memory other", 1),
		strings.Replace(manual, "Connected", "Pending approval", 1),
		strings.Replace(manual, "User", "Project", 1),
		strings.Replace(manual, "User", "Local", 1),
		managed + "  Environment:\n    DEMARKUS_AUTH=PRIVATE\n",
	} {
		if got, err := claudeEntry(detail, "team", bin); err == nil || got != "" || strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("unverified entry: %q, %v", got, err)
		}
	}
}

func TestClaudeAdoptionChecksBothNames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	const claude = `#!/bin/sh
case "$*" in
  "mcp get -- team")
    printf '%s\n' 'team:' '  Scope: User config (all projects)' '  Status: Connected' '  Type: stdio' '  Command: demarkus-mcp' '  Args: -host mark://team -insecure' '  Environment:' '    DEMARKUS_AUTH=PRIVATE' ;;
  "mcp list")
    printf '%s\n' 'team: demarkus-mcp -host mark://team -insecure - Connected' "$OTHER_SERVER" ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(claude), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		other, host     string
		insecure, token bool
		want            bool
	}{
		{"other: echo", "mark://team", true, true, true},
		{"", "team", true, true, true},
		{"", "mark://team/", true, true, true},
		{"", "mark://team#token=PRIVATE", true, false, true},
		{"", "mark://team#token=%20", true, false, false},
		{"", "mark://team#token=PRIVATE%00", true, false, false},
		{"", "mark://other#token=PRIVATE", true, false, false},
		{"", "mark://team/other#token=PRIVATE", true, false, false},
		{"", "mark://team:bad#token=PRIVATE", true, true, false},
		{"team-soul: echo", "mark://team", true, true, false},
		{"TEAM_SOUL: https://example.com", "mark://team", true, true, false},
		{"", "mark://other", true, true, false},
		{"", "mark://team", false, true, false},
		{"", "mark://team", true, false, false},
	} {
		t.Setenv("OTHER_SERVER", test.other)
		err := CheckClaudeAdoption("team", test.host, test.insecure, test.token)
		if (err == nil) != test.want || err != nil && strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("check %+v: %v", test, err)
		}
	}
}

func TestClaudeExecutablePaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Tools - Here")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "demarkus-mcp")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	for command, want := range map[string]string{
		exe:                          "MANUAL\ns\tmark://team\t0\t1",
		"/bin/echo bin/demarkus-mcp": "NONE",
		"'/Users/Shared/Install Tools/bin/demarkus-mcp'": "MANUAL\ns\tmark://team\t0\t1",
		"'/bad quote/demarkus-mcp":                       "NONE",
		"/bin/sh /opt/demarkus-mcp":                      "NONE",
		"/bin/sh ./demarkus-mcp":                         "NONE",
		"echo /opt/demarkus-mcp":                         "NONE",
		"/usr/bin/env -i /opt/bin/demarkus-mcp":          "NONE",
	} {
		got := manualConnections("s: " + command + " -host mark://team -token PRIVATE - Connected")
		if got != want {
			t.Errorf("%q: got %q, want %q", command, got, want)
		}
	}
}
