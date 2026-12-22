package toolname

import (
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/registrytest"
)

func TestParse(t *testing.T) {
	cases := []struct {
		tool, server, verb string
		parsed             bool
	}{
		{"demarkus_memory_mark_publish", "demarkus_memory", "publish", true},
		{"mcp__demarkus-memory__mark_append", "demarkus-memory", "append", true},
		{"mark_fetch", "", "fetch", true},
		{"knowledge_mark_publish", "knowledge", "publish", true},
		{"mcp__corp__mark_graph_publish", "corp", "graph_publish", true},
		{"read_file", "", "", false},
		// A server name holding "mark_" once shifted the verb and slipped every gate.
		{"mcp__bookmark__mark_publish", "bookmark", "publish", true},
		{"mcp__mark_soul__mark_publish", "mark_soul", "publish", true},
		{"mark_soul_mark_append", "mark_soul", "append", true},
		{"benchmark_notes_mark_publish", "benchmark_notes", "publish", true},
		{"mcp__benchmark-notes__mark_publish", "benchmark-notes", "publish", true},
		{"bookmark_publish", "", "", false},
		{"mcp__team___mark_publish", "team_", "publish", true},
		{"mcp__team____mark_publish", "team__", "publish", true},
	}
	for _, c := range cases {
		pt, ok := Parse(c.tool)
		if ok != c.parsed || pt.Server != c.server || pt.Verb != c.verb {
			t.Errorf("Parse(%q) = {%q,%q} %v, want {%q,%q} %v", c.tool, pt.Server, pt.Verb, ok, c.server, c.verb, c.parsed)
		}
	}
}

func TestQualify(t *testing.T) {
	for _, c := range []struct{ tool, server, want string }{
		{"mark_publish", "soul", "mcp__soul__mark_publish"},
		{"mcp__soul__mark_publish", "other", "mcp__soul__mark_publish"},
		{"mark_publish", "", "mark_publish"},
		{"", "soul", ""},
		{"MCP:mark_lookup", "soul", "mcp__soul__mark_lookup"},
		{"MCP:list_incidents", "incident-io", "mcp__incident-io__list_incidents"},
		{"MCP:mark_lookup", "", "MCP:mark_lookup"},
		{"trade_mark_lookup", "uspto", "mcp__uspto__trade_mark_lookup"},
		{"MCP:trade_mark_lookup", "uspto", "mcp__uspto__trade_mark_lookup"},
		{"soul_mark_publish", "soul", "soul_mark_publish"},
		{"mcp__incident-io__list_incidents", "other", "mcp__incident-io__list_incidents"},
	} {
		if got := Qualify(c.tool, c.server); got != c.want {
			t.Errorf("Qualify(%q, %q) = %q, want %q", c.tool, c.server, got, c.want)
		}
	}
}

// A joined store whose slug holds "mark" routes like any other.
func TestRoutingSurvivesMarkInTheServerName(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"souls": "bookmark\tmark://b.example\t0\t-\n", "knowledge-systems": "benchmark-notes\n"})
	if id, err := MemoryTargetID("mcp__bookmark__mark_publish"); err != nil || id != "bookmark" {
		t.Errorf("memory target = %q, %v, want bookmark", id, err)
	}
	if slug, err := KnowledgeScope("benchmark_notes_mark_publish"); err != nil || slug != "benchmark-notes" {
		t.Errorf("knowledge scope = %q, %v, want benchmark-notes", slug, err)
	}
}

func TestRoutingSurvivesDotsInTheSlug(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"souls": "me.v2\tmark://b.example\t0\t-\n", "knowledge-systems": "org_kb\norg.kb\na-b_c.d\n"})
	for _, tool := range []string{
		"mcp__me.v2__mark_publish", "me_v2_mark_publish", "mcp__me_v2__mark_publish",
		"me_2e_v2_mark_publish", "mcp__me_2e_v2_mark_publish", "mcp___mcpns_me_2e_v2__mark_publish",
	} {
		if id, err := MemoryTargetID(tool); err != nil || id != "me.v2" {
			t.Errorf("MemoryTargetID(%q) = %q, %v, want me.v2", tool, id, err)
		}
	}
	for tool, want := range map[string]string{
		"mcp__org_kb__mark_publish":                "org_kb",
		"mcp___mcpns_org_2e_kb__mark_publish":      "org.kb",
		"mcp___mcpns_a__b__c_2e_d__mark_publish":   "a-b_c.d",
		"mcp__orgkb__mark_publish":                 "",
		"mcp___mcpns_org_2e_kb_2e_x__mark_publish": "",
	} {
		if slug, err := KnowledgeScope(tool); err != nil || slug != want {
			t.Errorf("KnowledgeScope(%q) = %q, %v, want %q", tool, slug, err, want)
		}
	}
}

func TestExactNameBeatsRespelledAcrossRegistries(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"souls": "team.kb\tmark://b.example\t0\t-\n", "knowledge-systems": "team_kb\n"})
	for _, c := range []struct{ tool, memory, knowledge string }{
		{"mcp__team_kb__mark_publish", "", "team_kb"},
		{"mcp__team.kb__mark_publish", "team.kb", ""},
		{"team_2e_kb_mark_publish", "team.kb", ""},
	} {
		memory, err := MemoryTargetID(c.tool)
		if err != nil {
			t.Fatal(err)
		}
		knowledge, err := KnowledgeScope(c.tool)
		if err != nil {
			t.Fatal(err)
		}
		if memory != c.memory || knowledge != c.knowledge {
			t.Errorf("%s routes to memory %q, knowledge %q, want %q, %q", c.tool, memory, knowledge, c.memory, c.knowledge)
		}
	}
}

func TestRoutingSurvivesATrailingSeparatorInTheSlug(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "team\nteam-\nops-\norg.kb_\n"})
	for tool, want := range map[string]string{
		"mcp__team__mark_publish":               "team",
		"mcp__team___mark_publish":              "team-",
		"mcp__team-__mark_publish":              "team-",
		"mcp__ops___mark_publish":               "ops-",
		"ops__mark_publish":                     "ops-",
		"mcp___mcpns_org_2e_kb____mark_publish": "org.kb_",
		"mcp__org.kb___mark_publish":            "org.kb_",
	} {
		if slug, err := KnowledgeScope(tool); err != nil || slug != want {
			t.Errorf("KnowledgeScope(%q) = %q, %v, want %q", tool, slug, err, want)
		}
	}
}

func TestSimilarServerNamesStayUnregistered(t *testing.T) {
	registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "corp-mcp\norg.kb\nteam\n"})
	for _, tool := range []string{
		"mcp__team-__mark_publish", "mcp__team___mark_publish",
		"mcp__corp__mark_publish", "corp_mark_publish", "mcp__orgkb__mark_publish", "mcp__org__mark_publish"} {
		if slug, err := KnowledgeScope(tool); err != nil || slug != "" {
			t.Errorf("KnowledgeScope(%q) = %q, %v, want none", tool, slug, err)
		}
	}
}

func TestLocalMemoryAliasResolvesBrandedServer(t *testing.T) {
	branded := "mcp__plugin_acme-brain_memory__mark_publish"
	registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "corp\n"})
	if id, err := MemoryTargetID(branded); err != nil || id != "" {
		t.Fatalf("no alias: id=%q err=%v", id, err)
	}
	registrytest.SetupHomeWith(t, map[string]string{"knowledge-systems": "corp\n", config.LocalMemoryAliasFile: "0123abcd memory\n"})
	for _, tool := range []string{branded, "mcp__memory__mark_append", "memory_mark_publish", "mcp__plugin_demarkus-memory_demarkus-memory__mark_publish"} {
		id, err := MemoryTargetID(tool)
		if err != nil || id != config.LocalMemoryID {
			t.Fatalf("%s: id=%q err=%v", tool, id, err)
		}
		scope, err := KnowledgeScope(tool)
		if err != nil || scope != "" {
			t.Fatalf("%s: knowledge scope=%q err=%v", tool, scope, err)
		}
		if local, err := TargetsMemory(tool); err != nil || !local {
			t.Fatalf("%s: TargetsMemory = %v, %v", tool, local, err)
		}
	}
	if scope, err := KnowledgeScope("mcp__corp__mark_publish"); err != nil || scope != "corp" {
		t.Fatalf("knowledge tool: scope=%q err=%v", scope, err)
	}
}

func TestIsJournalWrite(t *testing.T) {
	for _, c := range []struct {
		tool, url, route string
		want             bool
	}{
		{"mcp__soul__mark_append", "/p/", "today", true},
		{"mark_publish", "/p/journal/2026-01-01.md", "", true},
		{"mark_publish", "/p/roadmap.md", "", false},
		{"mark_fetch", "/p/journal/2026-01-01.md", "", false},
	} {
		if got := IsJournalWrite(c.tool, c.url, c.route); got != c.want {
			t.Errorf("IsJournalWrite(%q, %q, %q) = %v", c.tool, c.url, c.route, got)
		}
	}
}

func TestServer(t *testing.T) {
	for _, c := range []struct {
		tool   string
		args   map[string]any
		server string
		ok     bool
	}{
		{"mcp__plugin_acme_memory__mark_fetch", nil, "plugin_acme_memory", true},
		{"mcp__soul__mark_some_future_verb", nil, "soul", true},
		{"mcp__soul__other_tool", nil, "soul", false},
		{"mcp__archive__team__mark_fetch", nil, "archive__team", true},
		{"mcp__mark_soul__mark_publish", nil, "mark_soul", true},
		{"mcp__archive__team__other_tool", nil, "archive", false},
		{"mcp__x__mark_y__other", nil, "x", false},
		{"mcp__x__mark_y__mark_fetch", nil, "x__mark_y", true},
		{"soul_mark_publish", nil, "soul", true},
		{"Bash", nil, "", false},
		{ReadResources, map[string]any{"server": "plugin:acme:demarkus-memory"}, "plugin_acme_demarkus-memory", true},
		{ListResources, map[string]any{}, "", true},
	} {
		server, ok := Server(c.tool, c.args)
		if server != c.server || ok != c.ok {
			t.Errorf("Server(%q) = %q, %v; want %q, %v", c.tool, server, ok, c.server, c.ok)
		}
	}
}

func TestMark(t *testing.T) {
	for tool, want := range map[string]bool{
		"mark_lookup":                    true,
		"mark_newverb":                   true,
		"mcp__soul__mark_newverb":        true,
		"mcp__archive__team__mark_fetch": true,
		"MCP:mark_lookup":                true,
		"mcp__soul__MCP:mark_lookup":     true,
		"mcp__exchange__get_mark_price":  false,
		"mcp__mark_notes__search":        false,
		"soul_mark_newverb":              false,
		"MCP:list_incidents":             false,
		"bookmark_page":                  false,
		"Bash":                           false,
	} {
		if got := Mark(tool); got != want {
			t.Errorf("Mark(%q) = %v, want %v", tool, got, want)
		}
	}
}
