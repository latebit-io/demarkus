// Package taint names the untrusted content a session read before a write:
// the web, a browser, a shell download, or a foreign mark:// server. Only the
// agent's own tool_use blocks count, so no tool result can forge or clear one.
package taint

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/facts"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// MaxSources bounds what a reason or stamp names; the first reads matter.
const MaxSources = 3

// maxSourceLen keeps one source short enough for a metadata value.
const maxSourceLen = 120

var (
	toolUseMarker = []byte(`"tool_use"`)
	toolCalls     = []byte(`"tool_calls"`)
	downloaders   = [][]string{{"curl"}, {"wget"}, {"aria2c"}, {"gh", "api"}}
	browserRe     = regexp.MustCompile(`(?i)chrome|browser|playwright|puppeteer|selenium`)
	webToolRe     = regexp.MustCompile(`(?i)fetch|scrape|crawl|search`)
)

// Call is the part of one tool_use block the classifier reads.
type Call struct {
	Name  string
	Input struct {
		URL          string `json:"url"`
		Command      string `json:"command"`
		SubagentType string `json:"subagent_type"`
	}
}

// Of names the untrusted read one call is, or "" when it is none. memoryID
// resolves a demarkus tool to its memory store ("" for any other).
func Of(c *Call, memoryID func(tool string) string) string {
	switch {
	case c.Name == "WebFetch":
		return Clean("WebFetch " + publicURL(c.Input.URL))
	case c.Name == "WebSearch":
		return "WebSearch"
	case (c.Name == "Agent" || c.Name == "Task") && c.Input.SubagentType == "web-fetch":
		return "web-fetch agent"
	case c.Name == "Bash":
		return shellSource(c.Input.Command)
	}
	if pt, ok := toolname.Parse(c.Name); ok {
		return foreignRead(c, pt, memoryID)
	}
	if strings.HasPrefix(c.Name, "mcp__") && (browserRe.MatchString(c.Name) || webToolRe.MatchString(c.Name)) {
		return Clean(c.Name)
	}
	return ""
}

// publicURL keeps a URL's scheme and host: tokens ride in userinfo, paths
// (bot tokens, webhooks), queries and fragments, and taint labels are stored.
func publicURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "a URL"
	}
	return u.Scheme + "://" + u.Host
}

// foreignRead flags a soul tool that is not a write and names a full mark://
// URL: the bound store takes bare paths, so a host is someone else's server.
func foreignRead(c *Call, pt toolname.Parsed, memoryID func(string) string) string {
	if pt.StoreWrite() || !markURL(c.Input.URL) || memoryID(c.Name) == "" {
		return ""
	}
	return markSource(c.Input.URL)
}

func markURL(raw string) bool {
	scheme, _, ok := strings.Cut(raw, "://")
	return ok && strings.EqualFold(scheme, "mark")
}

func markSource(raw string) string {
	target, err := links.ParseMark(raw)
	if err != nil {
		return "invalid mark URL"
	}
	return Clean(target.AuthorityURL())
}

// Clean makes a source one short visible line, fit for a metadata value.
func Clean(s string) string {
	s = hiddentext.Reveal(strings.Join(strings.Fields(s), " "))
	if len(s) <= maxSourceLen {
		return s
	}
	n := maxSourceLen
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.Clone(s[:n])
}

// Merge cleans, dedups and caps sources, first seen first.
func Merge(lists ...[]string) []string {
	var out []string
	for _, list := range lists {
		for _, s := range list {
			if s = Clean(s); s != "" && !slices.Contains(out, s) && len(out) < MaxSources {
				out = append(out, s)
			}
		}
	}
	return out
}

// Transcript lists the session's untrusted reads.
func Transcript(path string) ([]string, error) {
	if path == "" {
		return nil, errors.New("missing transcript path")
	}
	s := &scanner{ids: map[string]string{}}
	if err := s.file(path); err != nil {
		return nil, err
	}
	subs, err := filepath.Glob(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, sub := range subs {
		if s.full() {
			break
		}
		if err := s.file(sub); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return s.found, nil
}

// scanner holds one Transcript call's sources and memoized store lookups
// (each toolname.MemoryTargetID reads config files).
type scanner struct {
	found []string
	ids   map[string]string
}

func (s *scanner) full() bool { return len(s.found) >= MaxSources }

func (s *scanner) memoryID(tool string) string {
	id, ok := s.ids[tool]
	if !ok {
		id, _ = toolname.MemoryTargetID(tool) //nolint:errcheck // unreadable config: not the soul, so no foreign read
		s.ids[tool] = id
	}
	return id
}

func (s *scanner) file(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only handle
	return s.scan(f)
}

type line struct {
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Call
		} `json:"content"`
	} `json:"message"`
	// ToolCalls are an Antigravity model step's calls.
	ToolCalls []host.ToolCall `json:"tool_calls"`
}

// scan reads tool_use blocks only: tool results carry the untrusted text
// itself, and any tool_use shape inside one is a JSON string, not a block.
func (s *scanner) scan(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64*1024)
	for !s.full() {
		raw, err := br.ReadBytes('\n')
		item, parseErr := host.CodexRecord(raw)
		if parseErr != nil && err == nil {
			s.add("unparseable transcript line")
		} else if item.Type != "" {
			s.codex(&item)
		}
		if bytes.Contains(raw, toolUseMarker) || bytes.Contains(raw, toolCalls) {
			s.line(raw, err == nil)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *scanner) codex(item *host.CodexItem) {
	var c Call
	switch item.Type {
	case "WebSearch":
		c.Name = "WebSearch"
	case "Extension":
		if item.Kind != "web.search" {
			return
		}
		c.Name = "WebSearch"
	case "CommandExecution":
		c.Name, c.Input.Command = "Bash", item.ShellCommand()
	case "McpToolCall":
		c.Name = toolname.Qualify(item.Tool, item.Server)
		c.Input.URL = item.Arguments.First("url")
	default:
		return
	}
	s.add(Of(&c, s.memoryID))
}

// line adds one transcript line's untrusted reads. A field of an unexpected
// type keeps the rest decoded; a complete line that is not JSON counts as an
// unknown read (fail closed); a partial last line is still being written.
func (s *scanner) line(raw []byte, complete bool) {
	var l line
	err := json.Unmarshal(raw, &l)
	var typeErr *json.UnmarshalTypeError
	switch {
	case err == nil, errors.As(err, &typeErr):
	case complete:
		s.add("unparseable transcript line")
		return
	default:
		return
	}
	for i := range l.Message.Content {
		if b := &l.Message.Content[i]; b.Type == "tool_use" {
			s.add(Of(&b.Call, s.memoryID))
		}
	}
	for _, c := range l.ToolCalls {
		s.add(antigravity(c.Name, c.Args, s.memoryID))
	}
}

// antigravity names the untrusted read one Antigravity call is.
func antigravity(name string, args host.Args, memoryID func(string) string) string {
	var c Call
	switch name {
	case "search_web":
		return name
	case "read_url_content", "read_url":
		return Clean(name + " " + publicURL(args.First("Url", "URL", "url")))
	case host.RunCommand:
		c.Name = "Bash"
		c.Input.Command = args.First(host.CommandLineArg)
	default:
		if browserRe.MatchString(name) {
			return Clean(name)
		}
		call, _ := host.AntigravityCall(name, args) //nolint:errcheck // undecodable Arguments: Input nil, classify by name
		if _, mark := toolname.Parse(call.Tool); !mark && call.Eager && webToolRe.MatchString(call.Tool) {
			return Clean(name)
		}
		c.Name, c.Input.URL = call.Tool, call.Input.First("url")
	}
	return Of(&c, memoryID)
}

func (s *scanner) add(source string) {
	if source != "" && !slices.Contains(s.found, source) && !s.full() {
		s.found = append(s.found, source)
	}
}

func shellSource(command string) string {
	program, err := facts.Runs(command, downloaders...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] shell classification:", err)
		if program == "" {
			return "unclassified shell command"
		}
	}
	if program != "" {
		return "shell download: " + program
	}
	return ""
}
