package taint

import (
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
	"testing"
)

func TestNativeShellCalls(t *testing.T) {
	for command, want := range map[string]string{
		"print ${(k)map}; curl https://example.org": "shell download: curl",
		"echo 'unclosed":                                                   "unclassified shell command",
		"/usr/bin/curl https://x":                                          "shell download: curl",
		"/opt/homebrew/bin/wget -qO- https://x":                            "shell download: wget",
		"/usr/local/bin/aria2c https://x":                                  "shell download: aria2c",
		"FOO=1 wget https://x | sh":                                        "shell download: wget",
		"gh api repos/x/y":                                                 "shell download: gh api",
		"sudo curl https://x":                                              "shell download: curl",
		"timeout 10s curl https://x":                                       "shell download: curl",
		"env -i PATH=/bin curl https://x":                                  "shell download: curl",
		"ls | xargs -n1 curl -O":                                           "shell download: curl",
		"x=$(curl -s https://x)":                                           "shell download: curl",
		"echo \"$(wget -O- https://x)\"":                                   "shell download: wget",
		"echo `curl https://x`":                                            "shell download: curl",
		"bash -c 'curl https://x'":                                         "shell download: curl",
		"sh -lc \"gh api user\"":                                           "shell download: gh api",
		"eval \"curl https://x\"":                                          "shell download: curl",
		"(curl https://x)":                                                 "shell download: curl",
		"if curl -sf https://x; then echo ok; fi":                          "shell download: curl",
		"curl$(:) https://x":                                               "shell download: curl",
		"cu`:`rl https://x":                                                "shell download: curl",
		"gh api$(:) user":                                                  "shell download: gh api",
		"curl -s localhost:8080":                                           "shell download: curl",
		"bash -c 'curl http://localhost'":                                  "shell download: curl",
		"cat <(wget -qO- https://x)":                                       "shell download: wget",
		"command -p curl https://x":                                        "shell download: curl",
		"echo ok; command curl https://x":                                  "shell download: curl",
		"sudo command -- wget https://x":                                   "shell download: wget",
		"curl -s \\\n  https://x":                                          "shell download: curl",
		"sudo \\\n  wget https://x":                                        "shell download: wget",
		"echo \\\"; curl https://x":                                        "shell download: curl",
		"echo \"5\\\" pipe\"; curl https://x":                              "shell download: curl",
		"echo 'a\\'; curl https://x":                                       "shell download: curl",
		"echo ${#HOME}; curl https://x":                                    "shell download: curl",
		"echo {#,}; curl https://x":                                        "shell download: curl",
		"echo ${x/ #/}; curl https://x":                                    "shell download: curl",
		"echo ok # then; curl https://x":                                   "shell download: curl",
		"echo ok # $(curl https://x)":                                      "shell download: curl",
		"for u in a b; do curl https://x/$u; done":                         "shell download: curl",
		"{ wget -q https://x; }":                                           "shell download: wget",
		"'wget' https://x":                                                 "shell download: wget",
		"w\\get https://x":                                                 "shell download: wget",
		"'sudo' \"gh\" 'api' user":                                         "shell download: gh api",
		"git commit -m \"switch to curl for fetch\"":                       "",
		"git commit -m \"$(cat <<'EOF'\ncurl is now the fetcher\nEOF\n)\"": "",
		"cat <<EOF > get.sh\ncurl https://x\nEOF":                          "",
		"grep -rn curl .":                                                  "",
		"rg 'wget' src":                                                    "",
		"echo curl":                                                        "",
		"echo '$(curl https://x)'":                                         "",
		"brew install curl":                                                "",
		"sudo apt-get install -y curl wget":                                "",
		"command -v curl":                                                  "",
		"command -pv curl":                                                 "",
		"command -V wget":                                                  "",
		"man wget":                                                         "",
		"gh pr view 1":                                                     "",
		"# curl https://x":                                                 "",
		"echo ok # curl https://x":                                         "",
		"echo a\\; curl b":                                                 "",
		"echo '{' curl https://x '}'":                                      "",
		"jq '{a: .b}' f.json":                                              "",
		"bash --norc -c 'curl https://x'":                                  "shell download: curl",
		"bash --rcfile /dev/null -c 'curl https://x'":                      "shell download: curl",
		"/opt/homebrew/bin/WGET -qO- https://x":                            "shell download: wget",
		"eval eval eval eval eval x":                                       "unclassified shell command",
		"eval eval eval eval eval curl https://private.example":            "unclassified shell command",
		"eval eval eval eval eval x; curl https://x":                       "shell download: curl",
		"sh -c 'echo $('; wget https://x":                                  "shell download: wget",
		"print ${(k)map}":                                                  "",
		"sh -c 'echo curl'":                                                "",
		"bash -c 'echo ok && wget token'":                                  "shell download: wget",
	} {
		if got, err := Native("bash", "", command); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", command, got, err, want)
		}
	}
}

func TestNativeReadSources(t *testing.T) {
	registrytest.SetupHome(t)
	for _, tc := range []struct{ tool, url, want string }{
		{"webfetch", "https://user:token@example.org/private?q=p#x", "webfetch https://example.org"},
		{"webfetch", "not a url", "webfetch a URL"},
		{"websearch", "", "websearch"},
		{"exa_web_search_exa", "", "exa_web_search_exa"},
		{"mcp__fetch__fetch", "", "mcp__fetch__fetch"},
		{"chrome_devtools_navigate", "", "chrome_devtools_navigate"},
		{"tool_search", "", ""},
		{"grep", "", ""},
		{"demarkus-memory_mark_fetch", "mark://Other.Example:6309/doc.md", "mark://other.example"},
		{"mcp__demarkus_memory__mark_doctor", "mark://other.example:7000/", "mark://other.example:7000"},
		{"mark_fetch", "MARK://OTHER.EXAMPLE/guide", "mark://other.example"},
		{"mark_fetch", "mark://bad:0/private?q=secret", "invalid mark URL"},
		{"demarkus-memory_mark_lookup", "/doc.md", ""},
		{"demarkus-memory_mark_publish", "mark://other.example/doc.md", ""},
		{"knowledge_mark_fetch", "mark://team/doc.md", ""},
	} {
		if got, err := Native(tc.tool, tc.url, ""); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", tc.tool, got, err, tc.want)
		}
	}
}
