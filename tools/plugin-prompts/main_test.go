package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAddMarkerPreservesFrontmatter(t *testing.T) {
	got := string(addMarker([]byte("---\nname: demo\ndescription: test\n---\n\n# Demo\n")))
	want := "---\nname: demo\ndescription: test\n---\n" + markdownlintDirective + "\n" + generatedMarker + "\n\n# Demo\n"
	if got != want {
		t.Fatalf("addMarker() = %q, want %q", got, want)
	}
}

func TestForbiddenTermsAreHarnessSpecific(t *testing.T) {
	for _, test := range []struct {
		harness string
		term    string
	}{
		{harness: "claude", term: "OpenCode"},
		{harness: "pi", term: "AskUserQuestion"},
		{harness: "opencode", term: "mcp__"},
		{harness: "opencode", term: "OpenClaw"},
		{harness: "gateway", term: "demarkus-plugin"},
		{harness: "mcp", term: "$HOME"},
	} {
		t.Run(test.harness+"/"+test.term, func(t *testing.T) {
			if !contains(forbiddenTerms(test.harness), test.term) {
				t.Fatalf("%s forbidden terms do not contain %q", test.harness, test.term)
			}
		})
	}
}

func TestValidateArtifactRejectsForeignHarness(t *testing.T) {
	err := validateArtifact("commands/test.md", []byte("---\ndescription: Test\n---\n"+generatedMarker+"\nUse OpenClaw here.\n"), &target{Harness: "pi"})
	if err == nil || !strings.Contains(err.Error(), "OpenClaw") {
		t.Fatalf("validateArtifact() error = %v, want OpenClaw rejection", err)
	}
}

func TestRepositoryCorpusRendersAllArtifacts(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, "")
	if err != nil {
		t.Fatal(err)
	}
	// A plugin target renders its surface's templates, a prompt target
	// (gateway, mcp) its listed commands, plus each brand's share; derived
	// from the manifest and source tree rather than from the render.
	spec, err := loadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	canonical := 0
	for i := range spec.Targets {
		tg := &spec.Targets[i]
		if tg.ServesPrompts() {
			canonical += len(tg.Commands)
			continue
		}
		canonical += countTemplates(t, filepath.Join(root, "plugins", "prompt-source", tg.Surface))
	}
	want := canonical + expectedBrandArtifacts(t, root)
	if len(artifacts) != want {
		t.Fatalf("renderAll() produced %d artifacts, want %d", len(artifacts), want)
	}
	if got := brandArtifactCount(t, root, artifacts); got != want-canonical {
		t.Fatalf("brand artifacts = %d, want %d", got, want-canonical)
	}
}

func TestDecodeManifestRejectsUnknownField(t *testing.T) {
	_, err := decodeManifest([]byte(`{"targets": [], "unexpected": true}`))
	if err == nil {
		t.Fatal("decodeManifest() accepted an unknown field")
	}
}

func TestValidateManifestRejectsIncompleteTarget(t *testing.T) {
	spec := validManifest()
	spec.Targets[0].ToolForm = ""
	if err := validateManifest(&spec); err == nil {
		t.Fatal("validateManifest() accepted an empty tool_form")
	}
}

func TestValidateManifestRejectsDuplicatePair(t *testing.T) {
	spec := validManifest()
	spec.Targets[1].Surface = spec.Targets[0].Surface
	spec.Targets[1].Harness = spec.Targets[0].Harness
	if err := validateManifest(&spec); err == nil {
		t.Fatal("validateManifest() accepted a duplicate surface/harness pair")
	}
}

func TestValidateManifestRejectsDuplicateOutput(t *testing.T) {
	spec := validManifest()
	spec.Targets[1].Output = spec.Targets[0].Output
	if err := validateManifest(&spec); err == nil || !strings.Contains(err.Error(), "duplicate output") {
		t.Fatalf("validateManifest() error = %v, want duplicate output rejection", err)
	}
}

func TestValidateManifestRejectsInvalidOutput(t *testing.T) {
	for name, output := range map[string]string{
		"noncanonical": "plugins/pi-memory-typo",
		"absolute":     "/tmp/pi-memory",
		"traversal":    "plugins/../pi-memory",
	} {
		t.Run(name, func(t *testing.T) {
			spec := validManifest()
			spec.Targets[1].Output = output
			if err := validateManifest(&spec); err == nil {
				t.Fatalf("validateManifest() accepted output %q", output)
			}
		})
	}
}

func TestCheckAllReturnsArtifactReadError(t *testing.T) {
	root := t.TempDir()
	artifactPath := filepath.Join(root, "artifact.md")
	if err := os.Mkdir(artifactPath, 0o755); err != nil {
		t.Fatal(err)
	}
	err := checkAll(root, []artifact{{Path: artifactPath, Content: []byte("body")}})
	if err == nil || !strings.Contains(err.Error(), "read generated artifact") {
		t.Fatalf("checkAll() error = %v, want artifact read error", err)
	}
}

func TestCheckAllReportsMissingArtifactAsDrift(t *testing.T) {
	root := t.TempDir()
	output := "plugins/test"
	for _, subtree := range []string{"commands", "context", "skills"} {
		if err := os.MkdirAll(filepath.Join(root, output, subtree), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	target := &target{Output: output}
	artifactPath := filepath.Join(root, output, "commands", "missing.md")
	err := checkAll(root, []artifact{{Path: artifactPath, Content: []byte("body"), Target: target}})
	if err == nil || !strings.Contains(err.Error(), "generated plugin prompts are stale") {
		t.Fatalf("checkAll() error = %v, want stale artifact error", err)
	}
}

func validManifest() manifest {
	spec := manifest{}
	add := func(surface, harness string) {
		pair := surface + "/" + harness
		spec.Targets = append(spec.Targets, target{
			Name:             surface + "-" + harness,
			Surface:          surface,
			Harness:          harness,
			Agent:            harness,
			Output:           canonicalOutputs[pair],
			RepoInstructions: "instructions",
			ToolForm:         "tools",
		})
	}
	for _, surface := range []string{"memory", "knowledge"} {
		for _, harness := range []string{"claude", "pi", "opencode", "cursor", "antigravity", "codex"} {
			add(surface, harness)
		}
	}
	for _, harness := range []string{"gateway", "mcp"} {
		add("memory", harness)
		spec.Targets[len(spec.Targets)-1].Commands = []string{"soul-context"}
	}
	return spec
}

func TestValidateManifestScopesCommandsToPromptTargets(t *testing.T) {
	for _, i := range []int{1, 2} {
		spec := validManifest()
		spec.Targets[len(spec.Targets)-i].Commands = nil
		if err := validateManifest(&spec); err == nil || !strings.Contains(err.Error(), "commands") {
			t.Fatalf("validateManifest() error = %v, want a prompt target without commands rejected", err)
		}
	}
	spec := validManifest()
	spec.Targets[0].Commands = []string{"soul"}
	if err := validateManifest(&spec); err == nil || !strings.Contains(err.Error(), "commands") {
		t.Fatalf("validateManifest() error = %v, want a plugin target with commands rejected", err)
	}
}

func TestGatewayTargetRendersListedCommandsOnly(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	gw := &target{Name: "gw", Surface: "memory", Harness: "gateway", Agent: "Agent", Output: "out", RepoInstructions: "r", ToolForm: "t", Commands: []string{"soul-journal"}}
	applyStoreDefaults(gw)
	artifacts, err := renderSurface(root, gw, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 1 || artifacts[0].Path != filepath.Join(root, "out", "commands", "soul-journal.md") {
		t.Fatalf("rendered %v, want only commands/soul-journal.md", artifactPaths(artifacts))
	}
	if !strings.Contains(string(artifacts[0].Content), "`mark_worlds` names your world `<w>`") {
		t.Fatalf("gateway store block missing:\n%s", artifacts[0].Content)
	}
	mcpTarget := *gw
	mcpTarget.Harness = "mcp"
	artifacts, err = renderSurface(root, &mcpTarget, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if text := string(artifacts[0].Content); strings.Contains(text, "mark_worlds") || !strings.Contains(text, "`/` for the root project") {
		t.Fatalf("mcp store block must address bare paths without mark_worlds:\n%s", text)
	}
	gw.Commands = []string{"soul-missing"}
	if _, err := renderSurface(root, gw, map[string]string{}); err == nil || !strings.Contains(err.Error(), "soul-missing") {
		t.Fatalf("renderSurface() error = %v, want the unknown command named", err)
	}
}

func TestCmdNamesCommandPerHarness(t *testing.T) {
	plugin := &target{Harness: "claude"}
	if got, err := plugin.Cmd("soul-journal", `"<entry>"`); err != nil || got != "`/soul-journal \"<entry>\"`" {
		t.Errorf("plugin Cmd = %q, %v", got, err)
	}
	if got, _ := plugin.Cmd("soul-doctor", ""); got != "`/soul-doctor`" {
		t.Errorf("plugin Cmd without args = %q", got)
	}
	gw := &target{Name: "gw", Harness: "gateway", Commands: []string{"soul-journal"}}
	if got, err := gw.Cmd("soul-journal", `"<entry>"`); err != nil || got != "the `soul-journal` prompt with `\"<entry>\"`" {
		t.Errorf("prompt target Cmd = %q, %v", got, err)
	}
	if got, _ := gw.Cmd("soul-journal", ""); got != "the `soul-journal` prompt" {
		t.Errorf("prompt target Cmd without args = %q", got)
	}
	if _, err := gw.Cmd("soul-curate", ""); err == nil {
		t.Error("a prompt target must refuse a command it does not serve")
	}
}

// TestPromptTargetsCoverMemoryCommands holds gateway parity: every memory
// command a plugin-less host can run is served on each prompt target.
func TestPromptTargetsCoverMemoryCommands(t *testing.T) {
	pluginOnly := []string{"soul-init", "soul-join", "soul-default", "soul-status"} // host provisioning
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(root, "plugins", "prompt-source", "memory", "commands", "*.md.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".md.tmpl")
		if i := slices.Index(pluginOnly, name); i >= 0 {
			pluginOnly = slices.Delete(pluginOnly, i, i+1)
			continue
		}
		want = append(want, name)
	}
	if len(pluginOnly) > 0 {
		t.Errorf("plugin-only names without a template: %v", pluginOnly)
	}
	slices.Sort(want)
	spec, err := loadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	// validateManifest guarantees both memory prompt targets exist.
	for i := range spec.Targets {
		target := &spec.Targets[i]
		if !target.ServesPrompts() || target.Surface != "memory" {
			continue
		}
		if got := slices.Sorted(slices.Values(target.Commands)); !slices.Equal(got, want) {
			t.Errorf("%s commands = %v, want %v", target.Name, got, want)
		}
	}
}

func artifactPaths(artifacts []artifact) []string {
	paths := make([]string, len(artifacts))
	for i := range artifacts {
		paths[i] = artifacts[i].Path
	}
	return paths
}

func contains(values []string, want string) bool {
	return slices.Contains(values, want)
}

func TestRenderTemplateRejectsUnclosedFrontmatter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.md.tmpl")
	if err := os.WriteFile(path, []byte("---\ndescription: Open block\n\nBody for {{.Agent}}.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := renderTemplate(path, &target{Agent: "Claude Code"}, nil); err == nil || !strings.Contains(err.Error(), "not closed") {
		t.Fatalf("renderTemplate() error = %v, want unclosed frontmatter rejection", err)
	}
}

func TestValidateArtifactRejectsInvalidFrontmatterYAML(t *testing.T) {
	tgt := &target{Harness: "claude"}
	bad := []byte("---\ndescription: Audit the soul for hygiene: orphans, broken links\n---\n\nBody.\n")
	if err := validateArtifact("plugins/x/commands/a.md", bad, tgt); err == nil || !strings.Contains(err.Error(), "valid YAML") {
		t.Fatalf("validateArtifact() error = %v, want YAML rejection", err)
	}
	good := []byte("---\ndescription: \"Audit the soul for hygiene: orphans, broken links\"\n---\n\nBody.\n")
	if err := validateArtifact("plugins/x/commands/a.md", good, tgt); err != nil {
		t.Fatalf("validateArtifact() rejected quoted description: %v", err)
	}
}

func TestValidateArtifactRequiresCommandDescription(t *testing.T) {
	tgt := &target{Harness: "claude"}
	for name, body := range map[string]string{
		"missing key": "---\nname: a\n---\n\nBody.\n",
		"empty":       "---\ndescription: \"\"\n---\n\nBody.\n",
		"no block":    "Body only.\n",
	} {
		if err := validateArtifact("plugins/x/commands/a.md", []byte(body), tgt); err == nil {
			t.Fatalf("%s: command without a description was accepted", name)
		}
	}
	guidance := []byte("---\nname: a\n---\n\n# Guidance\n")
	if err := validateArtifact("plugins/x/context/session-guidance.md", guidance, tgt); err != nil {
		t.Fatalf("non-command artifact should not need a description: %v", err)
	}
}

func TestClaimOutputRejectsDuplicateArtifactPath(t *testing.T) {
	seen := map[string]string{}
	if err := claimOutput(seen, "/out/commands/foo.md", "foo.md.tmpl"); err != nil {
		t.Fatal(err)
	}
	err := claimOutput(seen, "/out/commands/./foo.md", "other/foo.md.tmpl")
	if err == nil || !strings.Contains(err.Error(), "foo.md.tmpl") {
		t.Fatalf("expected duplicate-path error naming the first source, got %v", err)
	}
}

// brandArtifactCount counts artifacts under plugins/brands/ so the corpus
// expectation tracks the manifest's brand list without hard-coding it.
func brandArtifactCount(t *testing.T, root string, artifacts []artifact) int {
	t.Helper()
	prefix := filepath.Join(root, filepath.FromSlash(brandOutputPrefix)) + string(filepath.Separator)
	n := 0
	for i := range artifacts {
		if strings.HasPrefix(artifacts[i].Path, prefix) {
			n++
		}
	}
	return n
}

// expectedBrandArtifacts derives each brand's artifact count from the
// manifest and the base plugin's source files.
func expectedBrandArtifacts(t *testing.T, root string) int {
	t.Helper()
	spec, err := loadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	bases := map[string]target{}
	for i := range spec.Targets {
		bases[spec.Targets[i].Name] = spec.Targets[i]
	}
	total := 0
	for i := range spec.Brands {
		base := bases[spec.Brands[i].Base]
		total += countTemplates(t, filepath.Join(root, "plugins", "prompt-source", base.Surface))
		for _, name := range brandCopiedRoots(&base) {
			total += countFiles(t, filepath.Join(root, base.Output, name), func(string) bool { return true })
		}
		total += 2 // plugin.json and README
	}
	return total
}

// countTemplates counts a surface's rendered templates; partials are only
// included by name, never rendered on their own.
func countTemplates(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(_ string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && entry.Name() == partialsDir {
			return filepath.SkipDir
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".tmpl") {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func countFiles(t *testing.T, dir string, keep func(string) bool) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(_ string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && keep(entry.Name()) {
			n++
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return n
}

func TestWriteAllPreservesCopyModeAndPrunesStaleBrandFiles(t *testing.T) {
	root := t.TempDir()
	output := "plugins/brands/acme"
	hooks := filepath.Join(root, output, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(hooks, "removed-upstream.sh")
	if err := os.WriteFile(stale, []byte("stale"), 0o755); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(hooks, "gate.sh")
	// Pre-existing non-executable file: the copy's mode must still win.
	if err := os.WriteFile(hook, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := &target{Output: output}
	arts := []artifact{
		{Path: hook, Content: []byte("#!/bin/sh\n"), Target: target, Copied: true, Mode: 0o755},
		{Path: filepath.Join(root, output, "commands", "memory.md"), Content: []byte("# m\n"), Target: target},
	}
	if err := writeAll(root, arts); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(hook)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("copied hook is not executable: %v", info.Mode())
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale brand file still present (err=%v)", err)
	}
	if err := checkAll(root, arts); err != nil {
		t.Fatalf("check after write should be clean, got %v", err)
	}
}

func TestBrandArtifactCountMatchesBrandPrefix(t *testing.T) {
	root := t.TempDir()
	arts := []artifact{
		{Path: filepath.Join(root, "plugins", "brands", "acme", "hooks", "a.sh")},
		{Path: filepath.Join(root, "plugins", "claude-code", "commands", "x.md")},
	}
	if got := brandArtifactCount(t, root, arts); got != 1 {
		t.Fatalf("brandArtifactCount = %d, want 1", got)
	}
}

func TestCheckAllReportsStaleCopiedBrandFile(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join("plugins", "brands", "acme")
	dir := filepath.Join(root, output, "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "keep.sh")
	if err := os.WriteFile(keep, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "removed-upstream.sh"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := &target{Output: filepath.ToSlash(output)}
	err := checkAll(root, []artifact{{Path: keep, Content: []byte("ok"), Target: target, Copied: true}})
	if err == nil || !strings.Contains(err.Error(), "hooks/removed-upstream.sh (unexpected)") {
		t.Fatalf("checkAll() error = %v, want the stale copied file reported", err)
	}
}

func TestBrandTargetNamesItself(t *testing.T) {
	base := &target{Name: "claude-memory", Surface: "memory", Harness: "claude", Output: "plugins/claude-code", PluginName: "demarkus-memory", MemoryPluginName: "demarkus-memory", KnowledgePluginName: "demarkus-knowledge"}
	b := &brand{Name: "acme", Base: "claude-memory", Output: "plugins/brands/acme", PluginName: "acme-brain", Description: "d"}
	got := brandTarget(b, base)
	if got.PluginName != "acme-brain" || got.MemoryPluginName != "acme-brain" || got.KnowledgePluginName != "demarkus-knowledge" || got.Output != b.Output {
		t.Fatalf("unexpected brand target: %+v", got)
	}
	b.KnowledgePluginName = "acme-knowledge"
	if brandTarget(b, base).KnowledgePluginName != "acme-knowledge" {
		t.Fatal("brand knowledge_plugin_name should override the base sibling name")
	}
}

func TestValidateBrandsRejectsBadEntries(t *testing.T) {
	base := target{Name: "claude-memory", Surface: "memory", Harness: "claude", Output: "plugins/claude-code", PluginName: "demarkus-memory"}
	pi := target{Name: "pi-memory", Surface: "memory", Harness: "pi", Output: "plugins/pi-memory", PluginName: "demarkus-memory"}
	ok := brand{Name: "acme", Base: "claude-memory", Output: "plugins/brands/acme", PluginName: "acme-brain", Description: "d"}
	cases := map[string]brand{
		"unknown base":    {Name: "x", Base: "nope", Output: "plugins/brands/x", PluginName: "x-brain", Description: "d"},
		"non-claude base": {Name: "x", Base: "pi-memory", Output: "plugins/brands/x", PluginName: "x-brain", Description: "d"},
		"bad plugin name": {Name: "x", Base: "claude-memory", Output: "plugins/brands/x", PluginName: "X Brain", Description: "d"},
		"base name":       {Name: "x", Base: "claude-memory", Output: "plugins/brands/x", PluginName: "demarkus-memory", Description: "d"},
		"output outside":  {Name: "x", Base: "claude-memory", Output: "plugins/x", PluginName: "x-brain", Description: "d"},
		"bad sibling":     {Name: "x", Base: "claude-memory", Output: "plugins/brands/x", PluginName: "x-brain", Description: "d", MemoryPluginName: "bad\nname"},
	}
	if err := validateBrands(&manifest{Targets: []target{base, pi}, Brands: []brand{ok}}); err != nil {
		t.Fatalf("valid brand rejected: %v", err)
	}
	for name, bad := range cases {
		if err := validateBrands(&manifest{Targets: []target{base, pi}, Brands: []brand{bad}}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if err := validateBrands(&manifest{Targets: []target{base}, Brands: []brand{ok, ok}}); err == nil {
		t.Error("duplicate brand should be rejected")
	}
}

func TestBrandPluginJSONRewritesNameAndDescription(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "plugin.json")
	src := "{\n  \"name\": \"demarkus-memory\",\n  \"version\": \"0.1.0\",\n  \"description\": \"base \\\"quoted\\\" text\",\n  \"hooks\": {}\n}\n"
	if err := os.WriteFile(basePath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := brandPluginJSON(basePath, &brand{PluginName: "acme-brain", Description: "Acme \"brain\""})
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	for _, want := range []string{"\"name\": \"acme-brain\"", "\"description\": \"Acme \\\"brain\\\"\"", "\"version\": \"0.1.0\""} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
}

func TestNamedCommandFrontmatter(t *testing.T) {
	in := []byte("---\ndescription: Do a thing\nargument-hint: <entry text>\n---\n" + generatedMarker + "\nBody.\n")
	out, err := namedCommand("soul-journal", in)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nname: soul-journal\ndescription: Do a thing\n---\n" + generatedMarker + "\nBody.\n"
	if string(out) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	if _, err := namedCommand("x", []byte("no frontmatter\n")); err == nil {
		t.Fatal("missing frontmatter should error")
	}
}

// splitMcpHarness in demarkus-plugin consumes --harness only before the mcp
// subcommand, so a rendered command with the flag after it would fail at runtime.
func TestCursorArtifactsPutHarnessFlagBeforeSubcommand(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, "")
	if err != nil {
		t.Fatal(err)
	}
	wrong := regexp.MustCompile(`registry mcp (add|add-http|remove|list)\b[^\n]*--harness`)
	seen := 0
	for _, a := range artifacts {
		if a.Target == nil || a.Target.Harness != "cursor" {
			continue
		}
		if m := wrong.Find(a.Content); m != nil {
			t.Errorf("%s: harness flag after the subcommand: %s", a.Path, m)
		}
		seen += strings.Count(string(a.Content), "registry mcp --harness cursor ")
	}
	if seen == 0 {
		t.Fatal("no rendered Cursor command registers an MCP server with --harness cursor")
	}
}

func TestClaudeAdoptionChecksTheSavedDefault(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range artifacts {
		if a.Target == nil || a.Target.Harness != "claude" || filepath.Base(a.Path) != "soul-join.md" {
			continue
		}
		prompt := string(a.Content)
		before, after, ok := strings.Cut(prompt, "registry memory-default --set")
		if !ok || !strings.Contains(before, "force: true") || !strings.Contains(before, "registry memory-default --list") {
			t.Fatal("adoption must check prior binding and verify reads before binding")
		}
		line, rest, _ := strings.Cut(after, "\n")
		if !strings.Contains(line, "--expect") || !strings.Contains(rest, "registry memory-default --list") {
			t.Fatal("adoption must guard the switch and reread the catalog")
		}
		if strings.Contains(prompt, "mcp remove --scope <scope>") || strings.Contains(prompt, "mcp remove --scope user -- <shell-escaped-old-name>") {
			t.Fatal("adoption must preserve the original connection")
		}
		return
	}
	t.Fatal("missing Claude join command")
}

func TestRenderTemplateIncludesPartials(t *testing.T) {
	dir := t.TempDir()
	partial := filepath.Join(dir, "store.tmpl")
	if err := os.WriteFile(partial, []byte("Store {{.Store}} for {{.Agent}}."), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "SKILL.md.tmpl")
	if err := os.WriteFile(path, []byte("# Skill\n\n{{template \"store.tmpl\" .}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tgt := &target{Agent: "Claude Code", Store: "soul"}
	out, err := renderTemplate(path, tgt, []string{partial})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "Store soul for Claude Code.") {
		t.Fatalf("partial not rendered:\n%s", out)
	}
	if _, err := renderTemplate(path, tgt, nil); err == nil {
		t.Fatal("an undefined partial must fail the render")
	}
}

// Antigravity has no commands: each renders as a skill.
func TestAntigravityCommandsRenderAsSkills(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, "")
	if err != nil {
		t.Fatal(err)
	}
	skills := map[string]bool{}
	for _, a := range artifacts {
		if a.Target == nil || a.Target.Harness != "antigravity" {
			continue
		}
		rel := filepath.ToSlash(strings.TrimPrefix(a.Path, filepath.Join(root, a.Target.Output)+string(filepath.Separator)))
		if strings.HasPrefix(rel, "commands/") {
			t.Errorf("%s: antigravity has no commands directory", a.Path)
		}
		dir, file := filepath.Split(rel)
		if file != "SKILL.md" {
			continue
		}
		name := filepath.Base(dir)
		if !strings.Contains(string(a.Content), "\nname: "+name+"\n") {
			t.Errorf("%s: frontmatter name does not match its directory %s", a.Path, name)
		}
		if strings.Contains(string(a.Content), "argument-hint:") {
			t.Errorf("%s: carries argument-hint", a.Path)
		}
		skills[a.Target.Surface+"/"+name] = true
	}
	for _, want := range []string{"memory/soul-journal", "memory/remember", "memory/soul-join", "knowledge/knowledge-join", "knowledge/knowledge-promote"} {
		if !skills[want] {
			t.Errorf("no antigravity skill %s; have %v", want, skills)
		}
	}
}

func TestPluginsExposeEverySkillTheyName(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, "")
	if err != nil {
		t.Fatal(err)
	}
	shipped, named := map[string]bool{}, map[string]string{}
	piSkills := map[string][]string{}
	reference := regexp.MustCompile(`\$(demarkus-(?:memory|knowledge)):([a-z-]+)`)
	for _, a := range artifacts {
		if a.Target == nil {
			continue
		}
		dir, isSkill := strings.CutSuffix(filepath.ToSlash(a.Path), "/SKILL.md")
		switch a.Target.Harness {
		case "codex":
			if isSkill {
				shipped["demarkus-"+a.Target.Surface+":"+filepath.Base(dir)] = true
			}
			for _, ref := range reference.FindAllStringSubmatch(string(a.Content), -1) {
				named[ref[1]+":"+ref[2]] = a.Path
			}
		case "pi":
			if isSkill {
				piSkills[a.Target.Output] = append(piSkills[a.Target.Output], "./skills/"+filepath.Base(dir)+"/SKILL.md")
			}
		}
	}
	if len(named) == 0 || len(piSkills) != 2 {
		t.Fatalf("found %d Codex references and %d Pi plugins", len(named), len(piSkills))
	}
	for ref, path := range named {
		if !shipped[ref] {
			t.Errorf("%s names %s, which no Codex plugin ships", path, ref)
		}
	}
	for output, skills := range piSkills {
		raw, err := os.ReadFile(filepath.Join(root, output, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct{ Pi struct{ Skills []string } }
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		slices.Sort(skills)
		if !slices.Equal(manifest.Pi.Skills, skills) {
			t.Errorf("%s/package.json exposes %v, the plugin ships %v", output, manifest.Pi.Skills, skills)
		}
	}
}

func TestCodexSkills(t *testing.T) {
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := renderAll(root, "")
	if err != nil {
		t.Fatal(err)
	}
	skills := map[string]string{}
	for _, a := range artifacts {
		if a.Target == nil || a.Target.Harness != "codex" {
			continue
		}
		if filepath.Base(a.Path) == "session-guidance.md" {
			continue
		}
		name := filepath.Base(filepath.Dir(a.Path))
		body := string(a.Content)
		if !strings.HasSuffix(a.Path, filepath.Join("skills", name, "SKILL.md")) ||
			!strings.Contains(body, "\nname: "+name+"\n") || strings.Contains(body, "argument-hint:") {
			t.Errorf("invalid Codex skill %s", a.Path)
		}
		skills[name] = body
	}
	for name, refs := range map[string][]string{
		"soul-join":      {"codex mcp add '<slug>' --url", "mcp-serve --memory", "codex mcp remove", "$demarkus-knowledge:knowledge-join"},
		"knowledge-join": {"codex mcp add '<slug>' --url", "codex mcp login", "codex mcp remove", "$demarkus-memory:soul-join"},
		"promote":        {"$demarkus-knowledge:knowledge-promote"},
		"remember":       {"$demarkus-memory:soul-journal"},
	} {
		for _, ref := range refs {
			if !strings.Contains(skills[name], ref) {
				t.Errorf("%s missing %q", name, ref)
			}
		}
	}
	soul := skills["soul-join"]
	preview := strings.Index(soul, "<check> endpoint preview ")
	if preview < 0 || preview > strings.Index(soul, "registry memory-join ") ||
		!strings.Contains(soul, "existing <slug>") || !strings.Contains(soul, "Skip step 2") {
		t.Error("Codex must check endpoint collisions before changing the catalog")
	}
	choose := skills["soul-default"]
	verify := strings.Index(choose, "<check> endpoint memory '<slug>'")
	if verify < 0 || verify > strings.Index(choose, "registry memory-default --set") {
		t.Error("Codex must verify the selected remote endpoint before binding")
	}
	if strings.Count(soul, "registry memory-join ") != 3 || strings.Count(soul, "--bind") != 1 ||
		!strings.Contains(soul, "registry memory-default --set '<slug>' --bind") ||
		strings.Index(soul, "--bind") < strings.LastIndex(soul, "codex mcp add") {
		t.Error("Codex must register before binding any soul")
	}
	knowledge := skills["knowledge-join"]
	detach, retire, ok := strings.Cut(knowledge, "## Retire across all harnesses")
	if !ok || !strings.Contains(detach, "codex mcp remove") || strings.Contains(detach, "knowledge-unregister") ||
		!strings.Contains(retire, "registry knowledge-unregister") {
		t.Error("Codex detach must preserve the shared registration")
	}
	if strings.Count(knowledge, "codex mcp add") != 1 || !strings.Contains(knowledge, "no automatic retry") ||
		!strings.Contains(knowledge, "scripts/codex.sh") || !strings.Contains(knowledge, "skip endpoint removal") {
		t.Error("Codex must verify ownership and stop after one registration attempt")
	}
	if strings.Contains(skills["soul-journal"], "Entry: ") {
		t.Error("Codex cannot expand a literal journal entry")
	}
}
