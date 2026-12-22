// Package toolname reads the tool names harnesses report for MCP calls and
// routes a call to the store it targets. The grammar is the harnesses'; the
// catalog it routes against is config's.
package toolname

import (
	"strings"

	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/toolvocab"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// Parsed is the server and verb of an MCP tool name.
type Parsed struct {
	Server string // "" when un-prefixed (pi prefix "none")
	Verb   string // publish, append, fetch, ...
}

// StoreWrite reports a tool that changes a document store.
func (p Parsed) StoreWrite() bool { return toolvocab.StoreWrite[toolvocab.Prefix+p.Verb] }

// Consult reports a tool that reads a document store.
func (p Parsed) Consult() bool { return toolvocab.Consult[toolvocab.Prefix+p.Verb] }

// Exact reports whether an mcp__ name's tool part is mark_<verb>.
func (p Parsed) Exact(tool string) bool {
	return !strings.HasPrefix(tool, "mcp__") || strings.HasSuffix(tool, "__"+toolvocab.Prefix+p.Verb)
}

const cursorMCP = "MCP:"

// Mark reports a mark_ tool name, known verb or not.
func Mark(tool string) bool {
	if _, name, qualified := strings.CutLast(tool, "__"); qualified {
		tool = name
	}
	return strings.HasPrefix(strings.TrimPrefix(tool, cursorMCP), toolvocab.Prefix)
}

// Parse reads mcp__<server>__mark_<verb> (Claude Code) and <server>_mark_<verb>
// or mark_<verb> (pi-mcp-adapter). The tool is the longest known name the
// string ends in, so a server named with "mark_" cannot shift the verb.
func Parse(tool string) (Parsed, bool) {
	name, server, ok := toolvocab.Suffix(tool)
	if !ok {
		return Parsed{}, false
	}
	server = strings.TrimPrefix(server, "mcp__")
	if bare, double := strings.CutSuffix(server, "__"); double {
		server = bare
	} else {
		server = strings.TrimSuffix(server, "_")
	}
	return Parsed{Server: server, Verb: strings.TrimPrefix(name, toolvocab.Prefix)}, true
}

// Host tools listing or reading MCP resources.
const (
	ListResources = "ListMcpResourcesTool"
	ReadResources = "ReadMcpResourceTool"
)

// Server is the MCP server reached; "" means all.
func Server(tool string, args map[string]any) (server string, ok bool) {
	if tool == ListResources || tool == ReadResources {
		server, _ = args["server"].(string)
		return strings.ReplaceAll(server, ":", "_"), true
	}
	if rest, ok := strings.CutPrefix(tool, "mcp__"); ok {
		// The server ends at the last "__" before the verb.
		server, verb, ok := strings.CutLast(rest, "__"+toolvocab.Prefix)
		if ok && !strings.Contains(verb, "__") {
			return server, true
		}
		server, _, _ = strings.Cut(rest, "__")
		return server, false
	}
	pt, ok := Parse(tool)
	return pt.Server, ok
}

// Qualify prefixes a bare tool name with its MCP server.
func Qualify(tool, server string) string {
	if server == "" || tool == "" {
		return tool
	}
	tool = strings.TrimPrefix(tool, cursorMCP)
	if pt, ok := Parse(tool); strings.HasPrefix(tool, "mcp__") || (ok && pt.Server == server) {
		return tool
	}
	return "mcp__" + server + "__" + tool
}

// journalDir is the layout's journal directory as a path segment ("/journal/").
var journalDir = "/" + layout.Default().Journal

// IsJournalWrite reports a write that records a journal entry: the today route
// (marktools.RouteToday) or a path under the journal directory. The pi and
// OpenCode adapters mirror it.
func IsJournalWrite(tool, url, route string) bool {
	pt, ok := Parse(tool)
	if !ok || (pt.Verb != "publish" && pt.Verb != "append") {
		return false
	}
	return route == "today" || strings.Contains(url, journalDir)
}

func serverIsLocalMemory(server string) (bool, error) {
	if server == "" {
		return true, nil // un-prefixed: assume the local memory
	}
	return config.ResolvesToLocalMemory(server)
}

// MemoryTargetID is the canonical id of the memory a tool writes to (for the
// binding compare), or "" when it targets a knowledge system or another server.
func MemoryTargetID(tool string) (string, error) {
	pt, ok := Parse(tool)
	if !ok {
		return "", nil
	}
	return MemoryServerID(pt.Server)
}

// MemoryServerID is the memory id a server routes to.
func MemoryServerID(server string) (string, error) {
	local, err := serverIsLocalMemory(server)
	if err != nil {
		return "", err
	}
	if local {
		return config.LocalMemoryID, nil
	}
	return registered(server, config.ListRemoteMemories, config.ListKnowledgeSystems)
}

// KnowledgeScope is the registered knowledge-system slug a tool targets, or
// "". The local memory is never a knowledge target.
func KnowledgeScope(tool string) (string, error) {
	pt, ok := Parse(tool)
	if !ok {
		return "", nil
	}
	return KnowledgeSystem(pt.Server)
}

// KnowledgeSystem is the registered knowledge-system slug server names, or "".
func KnowledgeSystem(server string) (string, error) {
	local, err := serverIsLocalMemory(server)
	if err != nil || local {
		return "", err
	}
	return registered(server, config.ListKnowledgeSystems, config.ListRemoteMemories)
}

func registered(server string, own, other func() ([]string, error)) (string, error) {
	slugs, err := own()
	if err != nil {
		return "", err
	}
	slug := Named(slugs, server)
	if slug == "" || config.SameName(slug, server) {
		return slug, nil
	}
	others, err := other()
	if err != nil {
		return "", err
	}
	if config.SameName(Named(others, server), server) {
		return "", nil
	}
	return slug, nil
}

// Named is the slug server names, exact first, or "".
func Named(slugs []string, server string) string {
	for _, same := range []func(slug, server string) bool{config.SameName, respelled} {
		for _, slug := range slugs {
			if same(slug, server) {
				return slug
			}
		}
	}
	return ""
}

var namespaceEscape = strings.NewReplacer("-", "__", "_", "__", ".", "_2e_")

func respelled(slug, server string) bool {
	if encoded, ok := strings.CutPrefix(server, "_mcpns_"); ok {
		return config.SameName(namespaceEscape.Replace(slug), encoded)
	}
	for _, dot := range []string{"_", "_2e_"} {
		name := strings.ReplaceAll(slug, ".", dot)
		if config.SameName(name, server) || config.SameName(strings.TrimRight(name, "-_"), server) {
			return true
		}
	}
	return false
}

// TargetsMemory reports a tool that targets a memory this plugin routes: the
// local managed memory or a registered remote one.
func TargetsMemory(tool string) (bool, error) {
	id, err := MemoryTargetID(tool)
	return id != "", err
}
