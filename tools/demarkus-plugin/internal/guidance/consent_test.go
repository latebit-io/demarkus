package guidance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent/consenttest"
)

// optInBrand writes guidance beside an opt-in brand.json.
func optInBrand(t *testing.T, plugin, surface string) string {
	t.Helper()
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "")
	dir := t.TempDir()
	gfile := filepath.Join(dir, "session-guidance.md")
	brand := `{"plugin_name":"` + plugin + `","store_noun":"memory","consent_mode":"opt-in","surface":"` + surface + `"}`
	for path, body := range map[string]string{gfile: "# standing guidance", filepath.Join(dir, "brand.json"): brand} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return gfile
}

func typedTranscript(t *testing.T, prompt string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line := `{"type":"user","isSidechain":false,"turnOrigin":"human","message":{"role":"user","content":"` + prompt + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// boundProject is a team-bound project; *probed records a probe.
func boundProject(t *testing.T) (project string, probed *bool) {
	t.Helper()
	project = filepath.Join(t.TempDir(), "app")
	setupHome(t, map[string]string{"project-souls": project + "\tteam\n", "souls": "team\tmark://team.example:6309\tfalse\t-\n"})
	stubHealth(t, "")
	probed = new(bool)
	stubProbe(t, ProjectStatus{State: ProjectKnown, Root: "/app/"})
	prev := probeProject
	probeProject = func(ctx context.Context, store, slug string) ProjectStatus {
		*probed = true
		return prev(ctx, store, slug)
	}
	t.Cleanup(func() { probeProject = prev })
	return project, probed
}

// Off-state hints on never being asked again.
const (
	sessionAlways = "to never be asked, they tick Always on: on in every session and project."
	chatAlways    = `If the user asks never to be asked: they reply "always" to the question, which turns it on in every chat and project.`
)

// hintsAlways fails unless ctx offers want, naming no switch.
func hintsAlways(t *testing.T, name, ctx, want string) {
	t.Helper()
	if !strings.Contains(ctx, want) {
		t.Errorf("%s: no %q in:\n%s", name, want, ctx)
	}
	for _, bad := range []string{".consent`", "_CONSENT=", "disable the plugin"} {
		if strings.Contains(ctx, bad) {
			t.Errorf("%s names a switch (%q):\n%s", name, bad, ctx)
		}
	}
}

// undo is surface's go-back line.
func undo(surface string) string {
	return "To be asked again, delete `~/.demarkus/plugin-" + surface + ".consent`."
}

// switchOn writes on to surface's every-project switch.
func switchOn(t *testing.T, surface string) {
	t.Helper()
	if err := config.SetKnob("plugin-"+surface+".consent", "on"); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryConsent(t *testing.T) {
	project, probed := boundProject(t)
	gfile := optInBrand(t, "acme-brain", "memory")

	off := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, TranscriptPath: typedTranscript(t, "hello")})
	if *probed || strings.Contains(off.Context, "standing guidance") || strings.Contains(off.Context, "Project slug") {
		t.Errorf("memory off read the store or injected its guidance (probed %v):\n%s", *probed, off.Context)
	}
	if !strings.Contains(off.Context, "is off this session") || !strings.Contains(off.Context, "opt-in question") {
		t.Errorf("off context = %q", off.Context)
	}
	hintsAlways(t, "memory off", off.Context, sessionAlways)
	if want := "acme-brain: memory off this session · asked on your first message"; off.Status != want {
		t.Errorf("off status = %q, want %q", off.Status, want)
	}

	if typed := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, TranscriptPath: typedTranscript(t, "memory on")}); *probed || typed.Status != off.Status {
		t.Errorf("typed memory on turned memory on: %q", typed.Status)
	}
	declined := consenttest.Answered(t, &config.Brand{PluginName: "acme-brain", ConsentMode: "opt-in", Surface: "memory"}, "Not now")
	if resumed := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, TranscriptPath: declined}); resumed.Status != "acme-brain: memory off this session · a new session asks again" {
		t.Errorf("resumed after Not now: status %q", resumed.Status)
	}
	answered := consenttest.Answered(t, &config.Brand{PluginName: "acme-brain", ConsentMode: "opt-in", Surface: "memory"}, "acme-brain on")
	on := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, TranscriptPath: answered})
	if !*probed || !strings.Contains(on.Context, "standing guidance") || !strings.HasPrefix(on.Status, "acme-brain: memory team") {
		t.Errorf("memory on: probed %v, status %q, context:\n%s", *probed, on.Status, on.Context)
	}
	if strings.Contains(on.Context, undo("memory")) {
		t.Errorf("session opt-in carries the switch's undo:\n%s", on.Context)
	}
	switchOn(t, "memory")
	every := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, TranscriptPath: typedTranscript(t, "hello")})
	if !strings.HasPrefix(every.Context, "acme-brain is on everywhere by the user's choice. "+undo("memory")) || !strings.Contains(every.Context, "standing guidance") {
		t.Errorf("switch on: context:\n%s", every.Context)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "on")
	if env := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, TranscriptPath: typedTranscript(t, "hello")}); strings.Contains(env.Context, undo("memory")) {
		t.Errorf("env on carries the file's undo:\n%s", env.Context)
	}
}

func TestKnowledgeConsent(t *testing.T) {
	setupHome(t, map[string]string{"knowledge-systems": "acme\n", "knowledge-urls": "acme\thttps://acme.example\n"})
	stubBroker(t)
	gfile := optInBrand(t, "acme-knowledge", "knowledge")

	off := eval(t, Input{Surface: "knowledge", GuidanceFile: gfile})
	if !strings.Contains(off.Context, "Writes are off this session") || !strings.Contains(off.Context, "standing guidance") {
		t.Errorf("read-only context:\n%s", off.Context)
	}
	if want := "acme-knowledge: acme reachable"; off.Status != want {
		t.Errorf("read-only status = %q, want %q", off.Status, want)
	}
	hintsAlways(t, "knowledge read-only", off.Context, sessionAlways)
	switchOn(t, "knowledge")
	if on := eval(t, Input{Surface: "knowledge", GuidanceFile: gfile}); strings.Contains(on.Context, "Writes are off") || !strings.Contains(on.Context, "acme-knowledge is on everywhere by the user's choice. "+undo("knowledge")) {
		t.Errorf("switch on: context:\n%s", on.Context)
	}
	t.Setenv("DEMARKUS_KNOWLEDGE_CONSENT", "on")
	if on := eval(t, Input{Surface: "knowledge", GuidanceFile: gfile}); strings.Contains(on.Context, "Writes are off") || strings.Contains(on.Context, undo("knowledge")) || on.Status != "acme-knowledge: acme reachable" {
		t.Errorf("knob on: status %q, context:\n%s", on.Status, on.Context)
	}
}

func TestOnPrompt(t *testing.T) {
	project := filepath.Join(t.TempDir(), "app")
	setupHome(t, map[string]string{"project-souls": project + "\tteam\n", "souls": "team\tmark://team.example:6309\tfalse\t-\n"})
	stubHealth(t, "")
	t.Setenv("CLAUDE_PROJECT_DIR", project)
	gfile := optInBrand(t, "acme-brain", "memory")

	if got, err := OnPrompt("memory", gfile, ""); err != nil || !strings.HasPrefix(got, "Opt-in, before anything else") || !strings.Contains(got, "AskUserQuestion") {
		t.Errorf("OnPrompt = %q, %v; want the question", got, err)
	}
	mem := &config.Brand{PluginName: "acme-brain", ConsentMode: "opt-in", Surface: "memory"}
	yes := consenttest.Response(t, mem, "acme-brain on")
	if got, err := OnAnswer(gfile, "", "ask1", yes); err != nil || got != "" {
		t.Errorf("OnAnswer, no transcript = %q, %v; want nothing", got, err)
	}
	got, err := OnAnswer(gfile, consenttest.Called(t, mem), "ask1", yes)
	if err != nil || !strings.HasPrefix(got, "The user turned acme-brain on") || !strings.Contains(got, "standing guidance") ||
		!strings.Contains(got, "Project slug: `app`. Bound store: `team`.") || strings.Contains(got, "Project root:") {
		t.Errorf("OnAnswer(Memory on) = %q, %v; want guidance without store reads", got, err)
	}
	answered := consenttest.Answered(t, mem, "acme-brain on")
	got, err = OnPrompt("memory", gfile, answered)
	if err != nil || !strings.HasPrefix(got, consent.StateMarker+" Project slug: `app`. Project root:") {
		t.Errorf("next prompt after opt-in = %q, %v; want the project state", got, err)
	}
	shown := filepath.Join(t.TempDir(), "shown.jsonl")
	line := `{"type":"attachment","attachment":{"type":"hook_additional_context","content":["` + consent.StateMarker + ` Project slug: x."]}}` + "\n"
	raw, err := os.ReadFile(answered)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shown, append(raw, line...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := OnPrompt("memory", gfile, shown); err != nil || got != "" {
		t.Errorf("state already shown: OnPrompt = %q, %v; want nothing", got, err)
	}
	typedMarker := filepath.Join(t.TempDir(), "typed.jsonl")
	userLine := `{"type":"user","message":{"role":"user","content":"` + consent.StateMarker + `"}}` + "\n"
	if err := os.WriteFile(typedMarker, append(raw, userLine...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := OnPrompt("memory", gfile, typedMarker); err != nil || !strings.HasPrefix(got, consent.StateMarker) {
		t.Errorf("typed marker: OnPrompt = %q, %v; want the state", got, err)
	}
	blocker := filepath.Join(os.Getenv("HOME"), ".demarkus", "consent", "pending")
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, nil, 0o600); err != nil { // a file blocks the queue
		t.Fatal(err)
	}
	for labels, warned := range map[string]bool{"acme-brain on, Always on": true, "acme-brain on": false} {
		got, err := OnAnswer(gfile, consenttest.Called(t, mem), "ask1", consenttest.Response(t, mem, labels))
		if err != nil || !strings.Contains(got, "standing guidance") || strings.Contains(got, "⚠️ Always on was not saved: this session is on, but later sessions ask again.") != warned || strings.Contains(got, undo("memory")) {
			t.Errorf("OnAnswer(%s), queue blocked = %q, %v; want warning %v, no undo", labels, got, err, warned)
		}
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	got, err = OnAnswer(gfile, consenttest.Called(t, mem), "ask1", consenttest.Response(t, mem, "Always on"))
	if err != nil || !strings.HasPrefix(got, "The user turned acme-brain on") ||
		!strings.HasSuffix(got, "\n\nTell the user once: acme-brain is on in every session and project now. "+undo("memory")) {
		t.Errorf("OnAnswer(Always on) = %q, %v; want memory on, then the undo", got, err)
	}
	if got, err := OnAnswer(gfile, consenttest.Called(t, mem), "ask1", yes); err != nil || strings.Contains(got, undo("memory")) {
		t.Errorf("OnAnswer(acme-brain on) = %q, %v; want no undo", got, err)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "off")
	got, err = OnAnswer(gfile, consenttest.Called(t, mem), "ask1", consenttest.Response(t, mem, "acme-brain on, Always on"))
	if err != nil || !strings.HasSuffix(got, "⚠️ Always on is saved, but `DEMARKUS_MEMORY_CONSENT` is set and overrides it: later sessions follow that variable. Tell the user.") || strings.Contains(got, undo("memory")) {
		t.Errorf("env off: OnAnswer(Always on) = %q, %v; want the override warning", got, err)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "")
	if got, err := OnAnswer(gfile, consenttest.Called(t, mem), "ask1", consenttest.Response(t, mem, "Always on, Not now")); err != nil || got != "" {
		t.Errorf("OnAnswer(Always on, Not now) = %q, %v; want nothing", got, err)
	}
	if sentinel := filepath.Join(os.Getenv("HOME"), ".demarkus", ".memory-offer-shown"); fileExists(sentinel) {
		t.Error("opt-in spent the one-time status-line offer")
	}

	kfile := optInBrand(t, "acme-knowledge", "knowledge")
	know := &config.Brand{PluginName: "acme-knowledge", ConsentMode: "opt-in", Surface: "knowledge"}
	if got, err := OnAnswer(kfile, consenttest.Called(t, know), "ask1", consenttest.Response(t, know, "acme-knowledge on")); err != nil || !strings.Contains(got, "The user turned acme-knowledge on") {
		t.Errorf("OnAnswer(acme-knowledge on) = %q, %v", got, err)
	}
	if got, err := OnPrompt("memory", filepath.Join(t.TempDir(), "session-guidance.md"), ""); err != nil || got != "" {
		t.Errorf("base plugin OnPrompt = %q, %v; want nothing", got, err)
	}
	// A directory transcript fails reads; base plugins read none.
	if got, err := OnPrompt("memory", filepath.Join(t.TempDir(), "session-guidance.md"), t.TempDir()); err != nil || got != "" {
		t.Errorf("base plugin read the transcript: OnPrompt = %q, %v", got, err)
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestCursorChatConsent(t *testing.T) {
	project, probed := boundProject(t)
	t.Setenv("CURSOR_PROJECT_DIR", project)
	gfile := optInBrand(t, "acme-brain", "memory")
	const chat = "c1"

	other := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CURSOR_PROJECT_DIR", other)
	start := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, NoStatus: true, Chat: chat})
	t.Setenv("CURSOR_PROJECT_DIR", project)
	if !strings.Contains(start.Context, "Project slug: `app`") || !strings.Contains(start.Context, "registry project --dir <project dir>` and act on its `verdict=` line") {
		t.Errorf("chat start names the env's project or no registry fallback:\n%s", start.Context)
	}
	if *probed || !strings.Contains(start.Context, "opt-in per chat") || !strings.Contains(start.Context, "The first refused call carries the question to ask") || !strings.Contains(start.Context, "standing guidance") || strings.Contains(start.Context, "off this session") {
		t.Errorf("chat start (probed %v):\n%s", *probed, start.Context)
	}
	hintsAlways(t, "memory chat start", start.Context, chatAlways)
	b := &config.Brand{PluginName: "acme-brain", ConsentMode: "opt-in", Surface: "memory"}
	if err := consent.Prompt(b, &consent.ChatPrompt{Chat: chat, Transcript: consenttest.CursorAsked(t, b), Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	if on := eval(t, Input{Surface: "memory", GuidanceFile: gfile, ProjectDir: project, Chat: chat}); !*probed || strings.Contains(on.Context, "opt-in per chat") {
		t.Errorf("chat on: probed %v, context:\n%s", *probed, on.Context)
	}

	setupHome(t, map[string]string{"knowledge-systems": "acme\n", "knowledge-urls": "acme\thttps://acme.example\n"})
	stubBroker(t)
	kfile := optInBrand(t, "acme-knowledge", "knowledge")
	k := eval(t, Input{Surface: "knowledge", GuidanceFile: kfile, Chat: chat})
	if !strings.Contains(k.Context, "Writes are opt-in per chat") || !strings.Contains(k.Context, "The first refused call carries the question to ask") || strings.Contains(k.Context, "off this session") {
		t.Errorf("knowledge chat context:\n%s", k.Context)
	}
	hintsAlways(t, "knowledge chat", k.Context, chatAlways)
}
