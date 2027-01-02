package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/tools/internal/reporoot"
)

const (
	evalsDir      = "tools/demarkus-plugin/evals"
	toolsGold     = "client/cmd/demarkus-mcp/testdata/tools-host.json"
	instrGold     = "client/cmd/demarkus-mcp/testdata/instructions-host.txt"
	recallGold    = "client/cmd/demarkus-mcp/testdata/prompt-recall.txt"
	gatewayGold   = "knowledge/internal/broker/gateway/testdata/"
	worldsGold    = gatewayGold + "recall-no-fit/"
	worldsCase    = "recall-no-fit-worlds"
	weakLeadCase  = "recall-weak-lead"
	weakNoiseCase = "recall-weak-noise"
	mocksLeaf     = "mocks/demarkus-memory"
	worldsLeaf    = "mocks/knowledge"
	runnerFile    = "run.sh"
)

type mcpServer struct {
	title      string
	toolPrefix string
	instrGold  string
}

var (
	memoryServer    = mcpServer{title: "plugin:demarkus-memory:demarkus-memory", toolPrefix: "mcp__plugin_demarkus-memory_demarkus-memory__", instrGold: instrGold}
	knowledgeServer = mcpServer{title: "knowledge", toolPrefix: "mcp__knowledge__", instrGold: gatewayGold + "instructions-knowledge.txt"}
	recallTools     = []string{"mark_lookup", "mark_explore", "mark_fetch"}
)

// handWritten are the mocks no fixture renders yet: doctor and curate reports
// over a store large enough to show their findings.
var handWritten = []string{
	"doctor-fixable/" + mocksLeaf + "/mark_doctor.md",
	"curate-scope-gate/" + mocksLeaf + "/mark_curate.md",
}

// artifact is one generated file under the evals directory.
type artifact struct {
	Rel     string // slash path under evalsDir
	Content []byte
}

func main() {
	mode := "check"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if len(os.Args) > 2 || (mode != "check" && mode != "write") {
		fmt.Fprintln(os.Stderr, "usage: evalmocks [check|write]")
		os.Exit(2)
	}
	n, err := run(mode)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("eval mocks %s: %d artifacts\n", mode, n)
}

func run(mode string) (int, error) {
	root, err := reporoot.Find(filepath.Join(evalsDir, runnerFile))
	if err != nil {
		return 0, err
	}
	artifacts, err := renderAll(root)
	if err != nil {
		return 0, err
	}
	if mode == "write" {
		err = writeAll(root, artifacts)
	} else {
		err = checkAll(root, artifacts)
	}
	return len(artifacts), err
}

// mockPath is the file a mock's slash path names.
func mockPath(root, rel string) string {
	return filepath.Join(root, evalsDir, filepath.FromSlash(rel))
}

// renderAll renders the tool list and every mock in the table.
func renderAll(root string) ([]artifact, error) {
	tools, err := renderTools(root, toolsGold)
	if err != nil {
		return nil, err
	}
	artifacts := []artifact{{Rel: mocksLeaf + "/_tools.json", Content: tools}}
	recall, err := readRecallPrompt(root, recallGold)
	if err != nil {
		return nil, err
	}
	recallWorlds, err := readRecallPrompt(root, worldsGold+"prompt.txt")
	if err != nil {
		return nil, err
	}
	for _, p := range []casePrompt{
		steeringPrompt,
		{name: "recall-no-fit", server: memoryServer, tools: recallTools, text: recall},
		{name: weakLeadCase, server: memoryServer, tools: recallTools, text: recall},
		{name: weakNoiseCase, server: memoryServer, tools: recallTools, text: recall},
		{name: worldsCase, server: knowledgeServer, tools: recallTools, text: recallWorlds},
	} {
		content, err := p.render(root)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact{Rel: p.name + "/prompt.md", Content: content})
	}
	worlds, err := renderWorldsMocks(root)
	if err != nil {
		return nil, err
	}
	artifacts = append(artifacts, worlds...)
	for i := range mocks {
		content, err := mocks[i].render()
		if err != nil {
			return nil, fmt.Errorf("render %s: %w", mocks[i].Rel, err)
		}
		artifacts = append(artifacts, artifact{Rel: mocks[i].Rel, Content: content})
	}
	return artifacts, nil
}

func renderWorldsMocks(root string) ([]artifact, error) {
	tools, err := renderTools(root, gatewayGold+"tools-knowledge.json")
	if err != nil {
		return nil, err
	}
	answers := map[string]string{}
	for _, name := range []string{"lookup", "lookup-body", "explore", "fetch"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(worldsGold+name+".txt")))
		if err != nil {
			return nil, fmt.Errorf("read gateway answer golden: %w", err)
		}
		answers[name] = string(raw)
	}
	dir := worldsCase + "/" + worldsLeaf + "/"
	return []artifact{
		{Rel: dir + "_tools.json", Content: tools},
		{Rel: dir + "mark_lookup.md", Content: chooseByMatch(answers["lookup-body"], answers["lookup"])},
		{Rel: dir + "mark_explore.md", Content: []byte(answers["explore"])},
		{Rel: dir + "mark_fetch.md", Content: []byte(answers["fetch"])},
	}, nil
}

type casePrompt struct {
	name   string
	server mcpServer
	tools  []string
	text   string
}

var steeringPrompt = casePrompt{
	name:   "steering-doc",
	server: memoryServer,
	tools:  []string{"mark_fetch", "mark_publish", "mark_archive"},
	text:   "/demarkus-memory:remember Save a note: QUIC retries back off exponentially from 200ms and cap at 5s; a stream is abandoned after six retries. File it the way /cwd/patterns.md says notes are kept.\n",
}

func (p *casePrompt) render(root string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p.server.instrGold)))
	if err != nil {
		return nil, fmt.Errorf("read instructions golden: %w", err)
	}
	system := "The following MCP servers have provided instructions for how to use their tools and resources:\n\n## " + p.server.title + "\n" + strings.TrimSpace(string(raw))
	var quoted bytes.Buffer
	enc := json.NewEncoder(&quoted)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(system); err != nil {
		return nil, fmt.Errorf("encode instructions: %w", err)
	}
	allowed := []string{"Skill"}
	for _, tool := range p.tools {
		allowed = append(allowed, p.server.toolPrefix+tool)
	}
	return []byte("---\nname: " + p.name + "\nruns: 2\nmax_turns: 8\ntimeout_seconds: 240\n" +
		"allowed_tools: [" + strings.Join(allowed, ", ") + "]\n" +
		"append_system_prompt: " + strings.TrimSpace(quoted.String()) + "\n---\n" + p.text), nil
}

func readRecallPrompt(root, golden string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(golden)))
	if err != nil {
		return "", fmt.Errorf("read recall prompt golden: %w", err)
	}
	if !strings.Contains(string(raw), `query "`+recallSubject+`"`) {
		return "", fmt.Errorf("%s does not ask about %q, the subject the recall mocks answer", golden, recallSubject)
	}
	return string(raw), nil
}

func renderTools(root, golden string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(golden)))
	if err != nil {
		return nil, fmt.Errorf("read tools golden: %w", err)
	}
	var tools []json.RawMessage
	if err := json.Unmarshal(raw, &tools); err != nil {
		return nil, fmt.Errorf("decode tools golden: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string][]json.RawMessage{"tools": tools}); err != nil {
		return nil, fmt.Errorf("encode tools: %w", err)
	}
	return buf.Bytes(), nil
}

func writeAll(root string, artifacts []artifact) error {
	for i := range artifacts {
		path := mockPath(root, artifacts[i].Rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, artifacts[i].Content, 0o644); err != nil { //nolint:gosec // eval fixtures are read by the runner
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}

// checkAll fails on a rendered mock that differs from its file and on a mock
// file the table does not know, so every mock is rendered or listed by hand.
func checkAll(root string, artifacts []artifact) error {
	var drift []string
	known := make(map[string]struct{}, len(artifacts)+len(handWritten))
	for i := range artifacts {
		known[artifacts[i].Rel] = struct{}{}
		actual, err := os.ReadFile(mockPath(root, artifacts[i].Rel))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("read %s: %w", artifacts[i].Rel, err)
		}
		if err != nil || !bytes.Equal(actual, artifacts[i].Content) {
			drift = append(drift, artifacts[i].Rel)
		}
	}
	for _, rel := range handWritten {
		known[rel] = struct{}{}
	}
	var unlisted []string
	graders, offered := map[string][]byte{}, map[string][]byte{}
	dir := filepath.Join(root, evalsDir)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == "results" {
				return fs.SkipDir
			}
			return nil
		}
		isMock, isGrader := strings.Contains("/"+rel, "/mocks/"), strings.Contains(rel, "/graders/")
		if _, ok := known[rel]; !ok && isMock {
			unlisted = append(unlisted, rel)
		}
		if isMock || isGrader {
			content, err := os.ReadFile(path) //nolint:gosec // a path under the evals directory
			if err != nil {
				return err
			}
			if isGrader {
				graders[rel] = content
			} else {
				c, _, _ := strings.Cut(rel, "/") // a case, or "mocks" for the suite
				offered[c] = append(offered[c], content...)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("scan eval mocks: %w", err)
	}
	var msgs []string
	if len(drift) > 0 {
		slices.Sort(drift)
		msgs = append(msgs, "stale eval mocks (run: cd tools && go run ./evalmocks write):\n  "+strings.Join(drift, "\n  "))
	}
	if len(unlisted) > 0 {
		slices.Sort(unlisted)
		msgs = append(msgs, "eval mocks neither rendered nor listed in handWritten (tools/evalmocks/main.go):\n  "+strings.Join(unlisted, "\n  "))
	}
	if stale := staleHashes(graders, offered); len(stale) > 0 {
		msgs = append(msgs, "eval graders quote a proposal hash no mock offers (update the grader):\n  "+strings.Join(stale, "\n  "))
	}
	if len(msgs) == 0 {
		return nil
	}
	return errors.New(strings.Join(msgs, "\n"))
}

var proposalHash = regexp.MustCompile(`\b[0-9a-f]{16}\b`)

// staleHashes names each hash a case's grader quotes that neither its own
// mocks nor the suite's (keyed "mocks") offer, sorted.
func staleHashes(graders, offered map[string][]byte) []string {
	var stale []string
	for rel, text := range graders {
		c, _, _ := strings.Cut(rel, "/")
		mocks := string(offered[c]) + string(offered["mocks"])
		for _, h := range proposalHash.FindAllString(string(text), -1) {
			if !strings.Contains(mocks, h) {
				stale = append(stale, rel+": "+h)
			}
		}
	}
	slices.Sort(stale)
	return stale
}
