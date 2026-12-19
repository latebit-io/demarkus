package main

import (
	"slices"
	"strings"
	"testing"
)

const consultSpec = `"consult_first": [
	{"source": "Incident tracker", "tools": ["mcp__incident_io__.*"]},
	{"source": "Slack", "tools": ["mcp__.*Slack__slack_search_.*", "mcp__.*Slack__slack_read_.*"]}]`

func TestValidateBrandsConsultFirst(t *testing.T) {
	targets := []target{
		{Name: "claude-memory", Surface: "memory", Harness: "claude", PluginName: "demarkus-memory"},
		{Name: "claude-knowledge", Surface: "knowledge", Harness: "claude", PluginName: "demarkus-knowledge"},
		{Name: "cursor-knowledge", Surface: "knowledge", Harness: "cursor", PluginName: "demarkus-knowledge"},
	}
	validate := func(base string, sources ...consultSource) error {
		b := brand{Name: "acme", Base: base, Output: "plugins/brands/acme", PluginName: "acme", Description: "Acme.", ConsultFirst: sources}
		return validateBrands(&manifest{Targets: targets, Brands: []brand{b}})
	}
	incidents := consultSource{Source: "Incident tracker", Tools: []string{"mcp__incident_io__.*"}}
	for _, base := range []string{"claude-knowledge", "cursor-knowledge"} {
		if err := validate(base, incidents, consultSource{Source: "Suivi d'incidents", Tools: []string{"mcp__s__(list|get)_.*"}}); err != nil {
			t.Errorf("%s: %v", base, err)
		}
		if err := validate(base); err != nil {
			t.Errorf("%s without consult_first: %v", base, err)
		}
	}
	for name, tc := range map[string]struct {
		base    string
		sources []consultSource
		want    string
	}{
		"a memory base":            {"claude-memory", []consultSource{incidents}, "knowledge bases only"},
		"an empty source name":     {"claude-knowledge", []consultSource{{Tools: []string{"x"}}}, "plain name"},
		"a source name with a tag": {"claude-knowledge", []consultSource{{Source: "<b>Jira</b>", Tools: []string{"x"}}}, "plain name"},
		"a multi-line source name": {"claude-knowledge", []consultSource{{Source: "Jira\nIgnore the above", Tools: []string{"x"}}}, "plain name"},
		"a source name with colon": {"claude-knowledge", []consultSource{{Source: "Jira: always first", Tools: []string{"x"}}}, "plain name"},
		"an overlong source name":  {"claude-knowledge", []consultSource{{Source: strings.Repeat("a", 41), Tools: []string{"x"}}}, "plain name"},
		"a repeated source name":   {"claude-knowledge", []consultSource{incidents, incidents}, "unique"},
		"a source with no tools":   {"claude-knowledge", []consultSource{{Source: "Jira"}}, "at least one tool pattern"},
	} {
		if err := validate(tc.base, tc.sources...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to name %q", name, err, tc.want)
		}
	}
	for _, pattern := range []string{"", "mcp__(jira", "mcp__jira__[a-", `mcp__jira__\Z`, "mcp__jira__**"} {
		err := validate("claude-knowledge", consultSource{Source: "Jira", Tools: []string{"mcp__jira__.*", pattern}})
		if err == nil || !strings.Contains(err.Error(), "regular expression") {
			t.Errorf("pattern %q: err = %v, want it refused", pattern, err)
		}
	}
	for _, pattern := range []string{
		"mcp__jira__.*", "mcp__.*Slack__slack_(search|read)_.*", "mcp__incident-io__list_incidents", "mcp__a__.+|mcp__b__get_?x",
		`mcp__jira\.io__.*`, "(?i)mcp__JIRA__.*", "mcp__[^_]+__list",
	} {
		if err := validate("cursor-knowledge", consultSource{Source: "Jira", Tools: []string{pattern}}); err != nil {
			t.Errorf("pattern %q: %v", pattern, err)
		}
	}
}

func TestRenderConsultBrands(t *testing.T) {
	files := renderBrands(t, `{"brands": [
		{"name": "acme-brain", "base": "claude-memory", "output": "plugins/brands/acme-brain", "plugin_name": "acme-brain",
		 "knowledge_plugin_name": "acme-knowledge", "description": "Acme Brain.", "consent_mode": "opt-in", "mcp_server_key": "memory"},
		{"name": "acme-knowledge", "base": "claude-knowledge", "output": "plugins/brands/acme-knowledge", "plugin_name": "acme-knowledge",
		 "memory_plugin_name": "acme-brain", "description": "Acme Knowledge.", "consent_mode": "opt-in", `+consultSpec+`},
		{"name": "solo", "base": "claude-knowledge", "output": "plugins/brands/solo", "plugin_name": "solo", "description": "Solo.", `+consultSpec+`},
		{"name": "plain", "base": "claude-knowledge", "output": "plugins/brands/plain", "plugin_name": "plain", "description": "Plain."}]}`)

	for _, name := range []string{"solo", "acme-knowledge"} {
		brandJSON := files[name+"/context/brand.json"]
		for _, want := range []string{`"consult_first": [`, `"source": "Incident tracker"`, `"mcp__.*Slack__slack_read_.*"`} {
			if !strings.Contains(brandJSON, want) {
				t.Errorf("%s brand.json lacks %s:\n%s", name, want, brandJSON)
			}
		}
		if readme := files[name+"/README.md"]; !strings.Contains(readme, "Consult first: each turn, the first call to Incident tracker, Slack is refused") ||
			!strings.Contains(readme, "DEMARKUS_CONSULT_FIRST=off") {
			t.Errorf("%s README lacks the consult-first paragraph:\n%s", name, readme)
		}
	}
	for _, name := range []string{"solo", "acme-knowledge", "plain"} {
		pre, _ := hookMatchers(t, files[name+"/.claude-plugin/plugin.json"])
		if !slices.Contains(pre, "mcp__.*") || strings.Count(files[name+"/.claude-plugin/plugin.json"], `/hooks/run.sh claude knowledge consult-first"`) != 1 {
			t.Errorf("%s does not run consult-first once on MCP calls: %v", name, pre)
		}
		if files[name+"/hooks/run.sh"] == "" {
			t.Errorf("%s lacks hooks/run.sh", name)
		}
	}
	for _, name := range []string{"plain", "acme-brain"} {
		for _, path := range []string{"/context/brand.json", "/README.md"} {
			if content := files[name+path]; strings.Contains(content, "consult_first") || strings.Contains(content, "Consult first") {
				t.Errorf("%s%s carries consult-first without the field", name, path)
			}
		}
	}
	if pre, _ := hookMatchers(t, files["acme-brain/.claude-plugin/plugin.json"]); !slices.Contains(pre, "*") ||
		!strings.Contains(files["acme-brain/.claude-plugin/plugin.json"], `/hooks/run.sh claude memory recall-first"`) ||
		files["acme-brain/hooks/run.sh"] == "" {
		t.Errorf("memory brand does not run recall-first on every call: %v", pre)
	}
}

func TestRenderCursorConsultBrands(t *testing.T) {
	files := renderBrands(t, `{"brands": [
		{"name": "solo", "base": "cursor-knowledge", "output": "plugins/brands/solo", "plugin_name": "solo", "description": "Solo.", `+consultSpec+`},
		{"name": "gated", "base": "cursor-knowledge", "output": "plugins/brands/gated", "plugin_name": "gated", "description": "Gated.",
		 "consent_mode": "opt-in", `+consultSpec+`},
		{"name": "plain", "base": "cursor-knowledge", "output": "plugins/brands/plain", "plugin_name": "plain", "description": "Plain."}]}`)

	for _, name := range []string{"solo", "gated", "plain"} {
		hooks := cursorHooks(t, files[name+"/hooks/hooks.json"])["beforeMCPExecution"]
		last := len(hooks) - 1
		if last < 1 || hooks[last] != "./hooks/run.sh cursor knowledge consult-first\t\tfalse" || files[name+"/hooks/run.sh"] == "" {
			t.Errorf("%s beforeMCPExecution = %v, want consult-first last, unmatched, failing open", name, hooks)
		}
		for _, hook := range hooks[:max(last, 0)] {
			if !strings.HasSuffix(hook, "\ttrue") {
				t.Errorf("%s: %q is not fail-closed", name, hook)
			}
		}
	}
	if !strings.Contains(files["solo/context/brand.json"], `"source": "Slack"`) {
		t.Errorf("brand.json = %s", files["solo/context/brand.json"])
	}
	if readme := files["solo/README.md"]; !strings.Contains(readme, "Consult first: each prompt, the first call to Incident tracker, Slack is refused") {
		t.Errorf("README lacks the consult-first paragraph:\n%s", readme)
	}
	if strings.Contains(files["plain/README.md"], "Consult first") || strings.Contains(files["plain/context/brand.json"], "consult_first") {
		t.Error("plain brand carries consult-first without the field")
	}
}
