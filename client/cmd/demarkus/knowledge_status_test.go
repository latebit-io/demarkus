package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestKnowledgeReadExitCodes(t *testing.T) {
	if scenario := os.Getenv("DEMARKUS_TEST_READ"); scenario != "" {
		runKnowledgeRead(t, scenario)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scenario    string
		code        int
		out, stderr string
	}{
		{"bookmark-readd", 0, "", "Bookmarked: [Home]"},
		{"graph-uppercase", 0, "[ok] Home", ""},
		{"graph-unreachable", 1, "", "gateway offline"},
		{"graph-refused", 1, "", "world unavailable"},
		{"graph-json-refused", 1, `"complete":false`, "world unavailable"},
		{"graph-json-direct-cancelled", 1, `"complete":false`, "cannot read graph root"},
		{"graph-missing", 1, "", "not-found"},
		{"graph-child", 0, "outcome: partial", ""},
		{"info-refused", 1, "world unavailable", "server-error"},
		{"info-created", 1, "[created]", "created"},
		{"info-not-modified", 1, "[not-modified]", "not-modified"},
		{"info-missing", 1, "", "No agent manifest found"},
		{"info-json-missing", 1, `"status":"not-found"`, "not-found"},
		{"info-ok", 0, "# Home", ""},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestKnowledgeReadExitCodes$")
			cmd.Env = append(os.Environ(), "DEMARKUS_TEST_READ="+tc.scenario, "HOME="+t.TempDir())
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			err := cmd.Run()
			if err != nil {
				if _, ok := errors.AsType[*exec.ExitError](err); !ok {
					t.Fatal(err)
				}
			}
			if strings.Contains(tc.scenario, "-json-") && !json.Valid(out.Bytes()) {
				t.Fatalf("invalid structured error: %q", out.String())
			}
			if cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(out.String(), tc.out) || !strings.Contains(stderr.String(), tc.stderr) ||
				strings.Contains(out.String()+stderr.String(), "\x1b") {
				t.Fatalf("exit %d, stdout %q, stderr %q", cmd.ProcessState.ExitCode(), out.String(), stderr.String())
			}
		})
	}
}

func runKnowledgeRead(t *testing.T, scenario string) {
	t.Helper()
	if scenario == "graph-json-direct-cancelled" {
		t.Setenv(knowledge.SystemEnv, "")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		graphMain(ctx, []string{"-json", "-insecure", "mark://127.0.0.1:1/"})
		return
	}
	duringTitle := make(chan *bookmarks.Store, 1)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			ID     any
			Method string
			Params struct{ Arguments struct{ URL string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch call.Method {
		case "server/discover":
			result = map[string]any{"supportedVersions": []string{mcp.ProtocolVersion20260728}, "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/call":
			target := call.Params.Arguments.URL
			if target != "mark://team/" && target != "mark://team/child.md" && target != "mark://team"+protocol.WellKnownManifestPath {
				t.Errorf("unexpected target %q", target)
			}
			text := "status: ok\nversion: 3\n\n# Home"
			switch scenario {
			case "bookmark-readd":
				if store, ok := <-duringTitle; ok {
					if err := store.Remove(target); err != nil {
						t.Error(err)
					}
				}
			case "graph-unreachable":
				http.Error(w, "gateway offline\x1b[2J", http.StatusBadGateway)
				return
			case "graph-child":
				if target == "mark://team/" {
					text += "\n\n[Child](child.md)"
					break
				}
				fallthrough
			case "info-refused", "graph-refused", "graph-json-refused":
				text = "status: server-error\n\nworld unavailable"
			case "info-missing", "info-json-missing", "graph-missing":
				text = "status: not-found\n\nmissing"
			case "info-created", "info-not-modified":
				text = "status: " + strings.TrimPrefix(scenario, "info-") + "\n"
			}
			result = mcp.NewToolResultText(text)
		default:
			t.Errorf("unexpected method %s", call.Method)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result}); err != nil {
			t.Error(err)
		}
	}))
	defer ts.Close()
	old := http.DefaultTransport
	http.DefaultTransport = ts.Client().Transport
	defer func() { http.DefaultTransport = old }()
	t.Setenv("DEMARKUS_KNOWLEDGE_URL", ts.URL)
	t.Setenv("DEMARKUS_KNOWLEDGE_TOKEN", "test")
	if scenario == "bookmark-readd" {
		flags := flag.NewFlagSet("bookmark", flag.ContinueOnError)
		broker := knowledgeFlag(flags)
		if err := flags.Parse([]string{"-knowledge", ts.URL}); err != nil {
			t.Fatal(err)
		}
		profile, err := broker.profile()
		if err != nil {
			t.Fatal(err)
		}
		if err := profile.close(); err != nil {
			t.Fatal(err)
		}
		path := profile.files.Bookmarks
		store, err := bookmarks.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		const raw = "mark://team/"
		if err := store.Add(raw, "old title"); err != nil {
			t.Fatal(err)
		}
		duringTitle <- store
		close(duringTitle)
		bookmarkMain(t.Context(), []string{"add", "-knowledge", ts.URL, raw})
		current, err := bookmarks.Load(path)
		if err != nil || !current.Has(raw) {
			t.Fatalf("bookmark missing: %v", err)
		}
		return
	}
	if strings.HasPrefix(scenario, "info-") {
		args := []string{"-knowledge", ts.URL, "mark://team/"}
		if scenario == "info-json-missing" {
			args = append([]string{"-json"}, args...)
		}
		infoMain(t.Context(), args)
		return
	}
	root := "mark://team/"
	if scenario == "graph-uppercase" {
		root = "MARK://TEAM/"
	}
	args := []string{"-knowledge", ts.URL, "-depth", "1", root}
	if scenario == "graph-json-refused" {
		args = append([]string{"-json"}, args...)
	}
	graphMain(t.Context(), args)
}

func TestKnowledgeShellNeverSendsOKFToADirectHost(t *testing.T) {
	if command := os.Getenv("DEMARKUS_TEST_OKF"); command != "" {
		t.Setenv(knowledge.SystemEnv, "https://gateway.example")
		args := []string{command, "mark://127.0.0.1:1/", "missing"}
		if command == "import" {
			args[1], args[2] = args[2], args[1]
		}
		okfMain(t.Context(), args)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"export", "import"} {
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestKnowledgeShellNeverSendsOKFToADirectHost$")
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), "DEMARKUS_TEST_OKF="+command, "HOME="+cmd.Dir)
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "okf "+command+" is direct-only") {
			t.Fatalf("%s: %s (%v)", command, output, err)
		}
	}
}
