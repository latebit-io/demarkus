package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValidateBrandsConsentMode(t *testing.T) {
	targets := []target{
		{Name: "claude-memory", Surface: "memory", Harness: "claude", PluginName: "demarkus-memory"},
		{Name: "claude-knowledge", Surface: "knowledge", Harness: "claude", PluginName: "demarkus-knowledge"},
		{Name: "cursor-memory", Surface: "memory", Harness: "cursor", PluginName: "demarkus-memory"},
	}
	one := func(base, mode string) error {
		b := brand{Name: "acme", Base: base, Output: "plugins/brands/acme", PluginName: "acme", Description: "Acme.", ConsentMode: mode}
		return validateBrands(&manifest{Targets: targets, Brands: []brand{b}})
	}
	for mode, ok := range map[string]bool{"": true, "opt-in": true, "OPT-IN": false, "on": false} {
		if err := one("claude-memory", mode); ok != (err == nil) {
			t.Errorf("consent_mode %q: err = %v, want ok %v", mode, err, ok)
		}
	}
	if err := one("cursor-memory", "opt-in"); err != nil {
		t.Errorf("cursor opt-in: err = %v", err)
	}
	pair := func(memory, knowledge string) []brand {
		return []brand{
			{Name: "brain", Base: "claude-memory", Output: "plugins/brands/brain", PluginName: "acme-brain", Description: "A.", KnowledgePluginName: "acme-knowledge", ConsentMode: memory},
			{Name: "know", Base: "claude-knowledge", Output: "plugins/brands/know", PluginName: "acme-knowledge", Description: "A.", MemoryPluginName: "acme-brain", ConsentMode: knowledge},
		}
	}
	if err := validateBrands(&manifest{Targets: targets, Brands: pair("opt-in", "opt-in")}); err != nil {
		t.Errorf("siblings both opt-in: %v", err)
	}
	if err := validateBrands(&manifest{Targets: targets, Brands: pair("opt-in", "")}); err == nil || !strings.Contains(err.Error(), "consent_mode") {
		t.Errorf("siblings differing: err = %v", err)
	}
	if err := validateBrands(&manifest{Targets: targets, Brands: pair("opt-in", "opt-in")[:1]}); err == nil || !strings.Contains(err.Error(), "needs sibling") {
		t.Errorf("opt-in sibling outside the file: err = %v", err)
	}
	oneWay := pair("opt-in", "opt-in")
	oneWay[1].MemoryPluginName = ""
	if err := validateBrands(&manifest{Targets: targets, Brands: oneWay}); err == nil || !strings.Contains(err.Error(), "name it back") {
		t.Errorf("one-way opt-in siblings: err = %v", err)
	}
	if got := consentFamily(&oneWay[1], &targets[1]); !maps.Equal(got, map[string]string{"knowledge": "acme-knowledge"}) {
		t.Errorf("unpaired knowledge family = %v", got)
	}
	if got := consentFamily(&pair("", "")[0], &targets[0]); !maps.Equal(got, map[string]string{"memory": "acme-brain", "knowledge": "acme-knowledge"}) {
		t.Errorf("paired memory family = %v", got)
	}
}

// renderBrands renders spec's brands: brand-relative path to content.
func renderBrands(t *testing.T, spec string) map[string]string {
	t.Helper()
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "brands.json")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	prefix := filepath.Join(root, "plugins", "brands") + string(filepath.Separator)
	for i := range artifacts {
		if rel, ok := strings.CutPrefix(artifacts[i].Path, prefix); ok {
			out[filepath.ToSlash(rel)] = string(artifacts[i].Content)
		}
	}
	return out
}

// hookMatchers lists a plugin.json's PreToolUse and PostToolUse matchers.
func hookMatchers(t *testing.T, raw string) (pre, post []string) {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	for _, h := range doc.Hooks["PreToolUse"] {
		pre = append(pre, h.Matcher)
	}
	for _, h := range doc.Hooks["PostToolUse"] {
		post = append(post, h.Matcher)
	}
	return pre, post
}

// stopCommands is a manifest's Stop hook commands, in order.
func stopCommands(t *testing.T, raw string) []string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range doc.Hooks["Stop"] {
		for _, h := range e.Hooks {
			out = append(out, h.Command[strings.LastIndex(h.Command, "/")+1:])
		}
	}
	return out
}

func TestRenderConsentBrands(t *testing.T) {
	files := renderBrands(t, `{"brands": [
		{"name": "acme-brain", "base": "claude-memory", "output": "plugins/brands/acme-brain", "plugin_name": "acme-brain",
		 "knowledge_plugin_name": "acme-knowledge", "description": "Acme Brain.", "consent_mode": "opt-in", "mcp_server_key": "memory"},
		{"name": "acme-knowledge", "base": "claude-knowledge", "output": "plugins/brands/acme-knowledge", "plugin_name": "acme-knowledge",
		 "memory_plugin_name": "acme-brain", "description": "Acme Knowledge.", "consent_mode": "opt-in"},
		{"name": "plain", "base": "claude-memory", "output": "plugins/brands/plain", "plugin_name": "plain", "description": "Plain."}]}`)

	for name := range files {
		if strings.HasSuffix(name, "/commands/on.md") {
			t.Errorf("%s: no opt-in command; the dialog is the only way", name)
		}
	}
	if got := files["acme-brain/context/brand.json"]; !strings.Contains(got, `"consent_mode": "opt-in"`) || !strings.Contains(got, `"surface": "memory"`) || !strings.Contains(got, `"mcp_server_key": "memory"`) || !strings.Contains(got, `"consent_plugins": {`) {
		t.Errorf("memory brand.json = %s", got)
	}
	if got := files["acme-knowledge/context/brand.json"]; !strings.Contains(got, `"surface": "knowledge"`) || strings.Contains(got, "mcp_server_key") {
		t.Errorf("knowledge brand.json = %s", got)
	}
	if got := files["plain/context/brand.json"]; strings.Contains(got, "consent_mode") || strings.Contains(got, "surface") {
		t.Errorf("plain brand.json = %s", got)
	}

	plainPre, plainPost := hookMatchers(t, files["plain/.claude-plugin/plugin.json"])
	if !slices.Equal(plainPre[1:], []string{"*"}) || strings.Contains(files["plain/.claude-plugin/plugin.json"], "run.sh claude memory consent-pre") {
		t.Fatalf("plain brand hooks changed: %v", plainPre)
	}
	write := plainPre[0]
	for name, want := range map[string][]string{"acme-brain": {readMatcher, write, "*"}, "acme-knowledge": {write, write, "mcp__.*"}} {
		surface := map[string]string{"acme-brain": "memory", "acme-knowledge": "knowledge"}[name]
		manifest := files[name+"/.claude-plugin/plugin.json"]
		pre, post := hookMatchers(t, manifest)
		if !slices.Equal(pre, want) || !strings.Contains(manifest, `/hooks/run.sh claude `+surface+` consent-pre"`) {
			t.Errorf("%s PreToolUse matchers = %v, want %v, run.sh consent-pre first", name, pre, want)
		}
		if len(post) == 0 || post[0] != "AskUserQuestion" || !strings.Contains(manifest, `/hooks/run.sh claude `+surface+` consent"`) {
			t.Errorf("%s PostToolUse matchers = %v, want AskUserQuestion first", name, post)
		}
		if name == "acme-brain" && !slices.Equal(post[1:], plainPost) {
			t.Errorf("%s PostToolUse matchers = %v, want the base's %v after it", name, post, plainPost)
		}
		want := append([]string{"run.sh claude " + surface + " consent-stop"}, stopCommands(t, files["plain/.claude-plugin/plugin.json"])...)
		if name == "acme-knowledge" {
			want = want[:1]
		}
		if got := stopCommands(t, manifest); !slices.Equal(got, want) {
			t.Errorf("%s Stop hooks = %v, want %v", name, got, want)
		}
	}
	if got := stopCommands(t, files["plain/.claude-plugin/plugin.json"]); slices.Contains(got, "run.sh claude memory consent-stop") {
		t.Errorf("plain brand Stop hooks = %v, want no consent", got)
	}

	if readme := files["acme-brain/README.md"]; !strings.Contains(readme, "question\ndialog") || !strings.Contains(readme, "DEMARKUS_MEMORY_CONSENT=on") {
		t.Errorf("memory README lacks the opt-in:\n%s", readme)
	}
	if readme := files["acme-knowledge/README.md"]; !strings.Contains(readme, "question\ndialog") || !strings.Contains(readme, "plugin-knowledge.consent") {
		t.Errorf("knowledge README lacks the opt-in:\n%s", readme)
	}
	if strings.Contains(files["plain/README.md"], "Opt-in:") {
		t.Error("plain README names an opt-in")
	}
}

func TestAddConsentHookNeedsTheGate(t *testing.T) {
	for name, raw := range map[string]string{
		"not JSON":         `{"hooks": `,
		"no PreToolUse":    `{"hooks": {"PostToolUse": [{"matcher": "x"}]}}`,
		"empty PreToolUse": `{"hooks": {"PreToolUse": []}}`,
		"no PostToolUse":   `{"hooks": {"PreToolUse": [{"matcher": "x"}]}}`,
	} {
		if _, err := addConsentHook([]byte(raw), "memory"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// cursorHooks lists hooks.json's commands by event, in order.
func cursorHooks(t *testing.T, raw string) map[string][]string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Command    string `json:"command"`
			Matcher    string `json:"matcher"`
			FailClosed bool   `json:"failClosed"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for event, hs := range doc.Hooks {
		for _, h := range hs {
			out[event] = append(out[event], fmt.Sprintf("%s\t%s\t%v", h.Command, h.Matcher, h.FailClosed))
		}
	}
	return out
}

func TestRenderCursorConsentBrands(t *testing.T) {
	files := renderBrands(t, `{"brands": [
		{"name": "acme-brain", "base": "cursor-memory", "output": "plugins/brands/acme-brain", "plugin_name": "acme-brain",
		 "knowledge_plugin_name": "acme-knowledge", "description": "Acme Brain.", "consent_mode": "opt-in"},
		{"name": "acme-knowledge", "base": "cursor-knowledge", "output": "plugins/brands/acme-knowledge", "plugin_name": "acme-knowledge",
		 "memory_plugin_name": "acme-brain", "description": "Acme Knowledge.", "consent_mode": "opt-in"},
		{"name": "plain", "base": "cursor-memory", "output": "plugins/brands/plain", "plugin_name": "plain", "description": "Plain."}]}`)

	plain := cursorHooks(t, files["plain/hooks/hooks.json"])
	if len(plain["beforeSubmitPrompt"]) != 0 || strings.Contains(files["plain/hooks/hooks.json"], "consent") {
		t.Fatalf("plain brand hooks changed: %v", plain)
	}
	gate := plain["beforeMCPExecution"][0]
	writes := strings.Split(gate, "\t")[1]
	for name, matcher := range map[string]string{"acme-brain": cursorReadMatcher, "acme-knowledge": writes} {
		hooks := cursorHooks(t, files[name+"/hooks/hooks.json"])
		surface := map[string]string{"acme-brain": "memory", "acme-knowledge": "knowledge"}[name]
		if want := "./hooks/run.sh cursor " + surface + " consent-pre\t" + matcher + "\ttrue"; len(hooks["beforeMCPExecution"]) < 2 || hooks["beforeMCPExecution"][0] != want {
			t.Errorf("%s beforeMCPExecution = %v, want %q first", name, hooks["beforeMCPExecution"], want)
		}
		if want := []string{"./hooks/run.sh cursor " + surface + " consent-prompt\t\tfalse"}; !slices.Equal(hooks["beforeSubmitPrompt"], want) {
			t.Errorf("%s beforeSubmitPrompt = %v, want %v", name, hooks["beforeSubmitPrompt"], want)
		}
		if got := files[name+"/context/brand.json"]; !strings.Contains(got, `"consent_mode": "opt-in"`) || !strings.Contains(got, `"consent_plugins": {`) {
			t.Errorf("%s brand.json = %s", name, got)
		}
		if strings.Contains(files[name+"/.cursor-plugin/plugin.json"], "consent") {
			t.Errorf("%s plugin.json carries consent hooks", name)
		}
		if files[name+"/hooks/run.sh"] == "" {
			t.Errorf("%s lacks hooks/run.sh", name)
		}
	}
	const recallRead = "./hooks/run.sh cursor memory recall-first\tmark_lookup|mark_fetch|mark_explore|mark_discover\tfalse"
	for _, name := range []string{"plain", "acme-brain"} {
		hooks := cursorHooks(t, files[name+"/hooks/hooks.json"])
		before := hooks["beforeMCPExecution"]
		if len(before) == 0 || before[len(before)-1] != recallRead || files[name+"/hooks/run.sh"] == "" {
			t.Errorf("%s beforeMCPExecution = %v, want %q last", name, before, recallRead)
		}
		if want := []string{"./hooks/run.sh cursor memory recall-first\t\tfalse"}; !slices.Equal(hooks["preToolUse"], want) {
			t.Errorf("%s preToolUse = %v, want %v", name, hooks["preToolUse"], want)
		}
	}
	if readme := files["acme-brain/README.md"]; !strings.Contains(readme, "replies yes (this chat)") || !strings.Contains(readme, "DEMARKUS_MEMORY_CONSENT=on") {
		t.Errorf("memory README lacks the chat opt-in:\n%s", readme)
	}
}

func TestAddCursorConsentHooksNeedsTheGate(t *testing.T) {
	path := filepath.Join("b", cursorHooksFile)
	for name, raw := range map[string]string{
		"not JSON":       `{"hooks": `,
		"no gate":        `{"hooks": {"stop": []}}`,
		"two hooks maps": `{"hooks": {"beforeMCPExecution": [{"matcher": "x"}]}, "x": {"hooks": {}}}`,
	} {
		out := []artifact{{Path: path, Content: []byte(raw)}}
		if err := addCursorConsentHooks(out, path, "memory"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := addCursorConsentHooks(nil, path, "memory"); err == nil {
		t.Error("missing hooks.json: no error")
	}
}
