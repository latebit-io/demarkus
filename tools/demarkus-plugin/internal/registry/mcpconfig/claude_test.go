package mcpconfig

import (
	"os"
	"path/filepath"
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
