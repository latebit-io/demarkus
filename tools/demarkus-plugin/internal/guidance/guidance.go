// Package guidance assembles session start for every demarkus plugin: dynamic
// pieces (health warning, one-time offers, project status, joined systems)
// around generated static guidance, plus the user's status line.
package guidance

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/project"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/provision"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/broker"
	registryknowledge "github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/knowledge"
)

// Input selects which surface's session guidance to evaluate.
type Input struct {
	Surface      string `json:"surface"`      // memory | knowledge
	GuidanceFile string `json:"guidanceFile"` // path to the plugin's static guidance md
	// ProjectDir overrides the harness environment when the adapter passes one.
	ProjectDir string `json:"projectDir,omitempty"`
	// NoStatus: the host shows the user no status line, so a one-time notice
	// waits for a session on a host that does.
	NoStatus bool `json:"noStatus,omitempty"`
	// TranscriptPath is the session transcript consent is read from.
	TranscriptPath string `json:"transcriptPath,omitempty"`
	// Chat is Cursor's conversation id, its consent key.
	Chat string `json:"chat,omitempty"`
}

// Output carries the guidance text to inject for a session.
type Output struct {
	Context string `json:"context"`          // full text to inject; empty = nothing to say
	Status  string `json:"status,omitempty"` // one line for the user; empty = nothing to show
}

// baseBrand holds the words a base plugin's status line uses; a brand's
// context/brand.json beside its guidance file replaces them.
var baseBrand = map[string]config.Brand{
	"memory":    {PluginName: "demarkus", Store: "soul"},
	"knowledge": {PluginName: "demarkus-knowledge", Store: "soul"},
}

func readBrand(surface, guidanceFile string) (config.Brand, error) {
	b := baseBrand[surface]
	b.Surface = surface
	if guidanceFile == "" {
		return b, nil
	}
	err := config.ReadBrand(filepath.Join(filepath.Dir(guidanceFile), "brand.json"), &b)
	return b, err
}

// optedOut reports store off and question asked; errors mean off.
func optedOut(b *config.Brand, transcript, chat string) (off, asked bool) {
	if !consent.Required(b) {
		return false, false
	}
	v, err := consent.Open(b, transcript, chat)
	if err == nil {
		off, err = v.Off()
		asked = v.Asked()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: consent: "+err.Error())
		return true, asked
	}
	return off, asked
}

// memoryOff is session start while memory is off.
func memoryOff(b *config.Brand, asked bool) Output {
	when := "asked on your first message"
	if asked {
		when = "a new session asks again"
	}
	return Output{
		Context: fmt.Sprintf("Memory (%#q) is off this session (opt-in): no `mark_*` calls to it, nothing recorded; its guidance arrives once it is on. %s",
			b.PluginName, consent.SessionHint),
		Status: fmt.Sprintf("%s: %s off this session · %s", b.PluginName, b.Store, when),
	}
}

// memoryChatOff is a Cursor chat's start before its answer.
func memoryChatOff(b *config.Brand, guidanceFile, dir string) (Output, error) {
	g, err := readFile(guidanceFile)
	if err != nil {
		return Output{}, err
	}
	text := fmt.Sprintf("Memory (%#q) is opt-in per chat and off now; once the user replies yes or always, follow its guidance below. %s "+
		"No project header follows: before recall, run `\"$HOME/.demarkus/bin/demarkus-plugin\" registry project --dir <project dir>` and act on its `verdict=` line.",
		b.PluginName, consent.ChatHint)
	return Output{Context: text + localLine(dir) + "\n\n" + g}, nil
}

// knowledgeOff is a read-only knowledge context's note.
func knowledgeOff(chat string) string {
	if chat == "" {
		return knowledgeReadOnly
	}
	return "Writes are opt-in per chat and off now; reads work. " + consent.ChatHint
}

// knowledgeReadOnly is appended to a read-only session's knowledge context.
const knowledgeReadOnly = "Writes are off this session (opt-in): reads work; publish, append, archive and applied curate or promote are refused. " +
	consent.SessionHint

// memoryOfferText follows the plugin name on the status line, never in agent
// context: raised by the agent, it landed inside unrelated replies.
const memoryOfferText = " is now your persistent memory store; to make it the only one, ask to disable the host's built-in memory tool"

// Evaluate builds the session guidance to inject for the requested surface.
func Evaluate(in Input) (Output, error) {
	surface := "memory"
	if in.Surface == "knowledge" {
		surface = "knowledge"
	}
	brand, err := readBrand(surface, in.GuidanceFile)
	if err != nil {
		return Output{}, err
	}
	consent.Register(&brand, in.TranscriptPath)
	if surface == "knowledge" {
		return knowledge(in, brand)
	}
	return memory(in, brand)
}

// readFile returns the static guidance without the generator's leading HTML
// comments, which would otherwise ride every session. An empty path is
// optional; a configured path that cannot be read is an error.
func readFile(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read guidance file: %w", err)
	}
	return mcpfmt.TrimGeneratedHeader(string(b)), nil
}

func memory(in Input, brand config.Brand) (Output, error) {
	off, asked := optedOut(&brand, in.TranscriptPath, in.Chat)
	switch {
	case off && in.Chat != "":
		return memoryChatOff(&brand, in.GuidanceFile, in.ProjectDir)
	case off:
		return memoryOff(&brand, asked), nil
	}
	out, err := memoryOn(in, brand)
	if err != nil {
		return out, err
	}
	if line := undoLine(&brand); line != "" {
		out.Context = line + "\n\n" + out.Context
	}
	return out, nil
}

// undoLine is a consent store's undo when on everywhere.
func undoLine(b *config.Brand) string {
	line, err := consent.EverywhereNote(b)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: consent: "+err.Error())
	}
	return line
}

// memoryOn is the guidance for a memory store in use.
func memoryOn(in Input, brand config.Brand) (Output, error) {
	var parts []string
	warn, err := serverHealthWarning()
	if err != nil {
		return Output{}, err
	}
	if warn != "" {
		parts = append(parts, "⚠️ "+warn)
	}
	header, status, err := projectHeader(in.ProjectDir, warn, brand)
	if err != nil {
		return Output{}, err
	}
	if header != "" {
		parts = append(parts, header)
	}
	// The offer waits for a session that shows the user a healthy status line.
	if warn == "" && status != "" && !in.NoStatus {
		offer, err := memoryOffer(brand)
		if err != nil {
			return Output{}, err
		}
		if offer != "" {
			status += " · " + offer
		}
	}
	g, err := readFile(in.GuidanceFile)
	if err != nil {
		return Output{}, err
	}
	if g != "" {
		parts = append(parts, g)
	}
	return Output{Context: strings.Join(parts, "\n\n"), Status: status}, nil
}

// projectHeader states the project, its root, state and where the work stands
// for the agent; status is the user's line. Both are empty without a project
// directory, or when an unbound project would name an unconfigured local store.
func projectHeader(dir, warn string, brand config.Brand) (header, status string, err error) {
	r, err := ResolveProject(dir)
	if errors.Is(err, project.ErrNoDir) {
		return "", "", nil
	}
	if err != nil {
		if slugErr, ok := errors.AsType[*project.SlugError](err); ok {
			return "Project slug: none (" + slugErr.Error() + ").", slugStatus(slugErr, brand), nil
		}
		// No root is named, so nothing lands under a guessed one.
		if idErr, ok := errors.AsType[*project.IdentityError](err); ok {
			return "Project slug: none (" + idErr.Error() + ").", identityStatus(idErr, brand), nil
		}
		return "", "", err
	}
	if ok, err := localUsable(r); err != nil || !ok {
		return "", "", err
	}
	s := readStatus(r)
	return s.agentHeader(r), s.userLine(r, warn, brand), nil
}

// serverHealthWarning is provision.HealthWarning (the PID-at-root ownership
// test lives there alone); a variable so tests can stand in a healthy server.
var serverHealthWarning = provision.HealthWarning

// memoryOffer returns the one-time offer text the first time, "" thereafter.
func memoryOffer(brand config.Brand) (string, error) {
	sentinel, err := config.StatePath(".memory-offer-shown")
	if err != nil {
		return "", err
	}
	if _, e := os.Stat(sentinel); e == nil {
		return "", nil // already shown
	}
	markShown(sentinel)
	return brand.PluginName + memoryOfferText, nil
}

// markShown records a one-time notice's sentinel. A failure is logged, not
// returned: a missing sentinel only repeats the notice next session.
func markShown(sentinel string) {
	if err := os.MkdirAll(filepath.Dir(sentinel), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: record notice shown: "+err.Error())
		return
	}
	if err := os.WriteFile(sentinel, nil, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: record notice shown: "+err.Error())
	}
}

// probeBroker is the broker reachability probe; tests replace it so none
// dials out.
var probeBroker = broker.Reach

// systemStatus is one joined system as the session start reports it: a
// probe error, or none with an empty url when the join recorded no url.
type systemStatus struct {
	slug, url string
	err       error
}

// probeSystems reaches every joined broker side by side within statusBudget.
func probeSystems(systems []string) ([]systemStatus, error) {
	out := make([]systemStatus, len(systems))
	ctx, cancel := context.WithTimeout(context.Background(), statusBudget)
	defer cancel()
	var wg sync.WaitGroup
	for i, slug := range systems {
		u, err := registryknowledge.URL(slug)
		if err != nil {
			return nil, err
		}
		out[i] = systemStatus{slug: slug, url: u}
		if u == "" {
			continue
		}
		wg.Go(func() { out[i].err = probeBroker(ctx, u) })
	}
	wg.Wait()
	return out, nil
}

// agentLine is the system's bullet in the session header.
func (s *systemStatus) agentLine() string {
	line := "- **" + s.slug + "** (MCP server `" + s.slug + "`"
	switch {
	case s.url == "":
		return line + "; broker URL not recorded, re-join to enable the reachability check)"
	case s.err != nil:
		return line + ", " + s.url + "): ⚠️ " + s.err.Error()
	}
	return line + ", " + s.url + "): broker reachable"
}

// userWord is the system's word on the status line.
func (s *systemStatus) userWord() string {
	switch {
	case s.url == "":
		return s.slug + " joined"
	case s.err != nil:
		return s.slug + " ⚠️ broker unreachable"
	}
	return s.slug + " reachable"
}

// knowledgeNotConnected tells the agent how an unreachable or unauthenticated
// system shows up: its tools are missing, so no shared read can run.
const knowledgeNotConnected = "A joined system whose `mark_*` tools are absent from this session is not connected (OAuth pending, or its MCP server not registered on this host): say so before answering a shared question, never answer from memory as if it were."

func knowledge(in Input, brand config.Brand) (Output, error) {
	systems, err := config.ListKnowledgeSystems()
	if err != nil {
		return Output{}, err
	}
	if len(systems) == 0 {
		status := brand.PluginName + ": no system joined · /knowledge-join <broker-url>"
		// One-time pointer to /knowledge-join in the agent's context; the
		// status line says it every session.
		sentinel, err := config.StatePath(".knowledge-join-hint-shown")
		if err != nil {
			return Output{}, err
		}
		if _, e := os.Stat(sentinel); e == nil {
			return Output{Status: status}, nil
		}
		markShown(sentinel)
		return Output{Context: brand.PluginName + " is installed but no knowledge system is joined yet. To connect this installation to your organization's shared demarkus knowledge base, run `/knowledge-join <broker-url>`.", Status: status}, nil
	}
	states, err := probeSystems(systems)
	if err != nil {
		return Output{}, err
	}

	var b strings.Builder
	b.WriteString("# demarkus knowledge system(s) joined\n\n")
	b.WriteString("You are connected to the following organizational demarkus knowledge system(s), available as MCP servers (use `mark://<world>/<path>` URLs against them):\n")
	words := make([]string, 0, len(states))
	for i := range states {
		b.WriteString("\n" + states[i].agentLine())
		words = append(words, states[i].userWord())
	}
	b.WriteString("\n\n" + knowledgeNotConnected)
	status := brand.PluginName + ": " + strings.Join(words, " · ")
	if off, _ := optedOut(&brand, in.TranscriptPath, in.Chat); off {
		b.WriteString("\n\n" + knowledgeOff(in.Chat))
	} else if line := undoLine(&brand); line != "" {
		b.WriteString("\n\n" + line)
	}
	if line := consultLine(&brand); line != "" {
		b.WriteString("\n\n" + line)
	}
	parts := []string{b.String()}
	g, err := readFile(in.GuidanceFile)
	if err != nil {
		return Output{}, err
	}
	if g != "" {
		parts = append(parts, g)
	}
	memory, err := config.MemoryConfigured()
	if err != nil {
		return Output{}, err
	}
	if !memory {
		parts = append(parts, "(No local demarkus store is configured here, so the store↔system guidance above is informational only; everything durable goes to the knowledge system.)")
	}
	return Output{Context: strings.Join(parts, "\n\n"), Status: status}, nil
}

func consultLine(b *config.Brand) string {
	sources, err := config.ConsultSources(b)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: consult-first: "+err.Error())
	}
	if sources.Empty() {
		return ""
	}
	return strings.Join(sources.Names(), ", ") + ": knowledge system first, live source second for what changed since."
}

func localUsable(r project.Resolution) (bool, error) {
	if r.State != project.StateLocal {
		return true, nil
	}
	return LocalConfigured()
}

// Recallable names a known project's store and root.
func Recallable(dir string) (store, root string, err error) {
	r, err := ResolveProject(dir)
	if err != nil || r.State == project.StateStale {
		return "", "", err
	}
	if ok, err := localUsable(r); err != nil || !ok {
		return "", "", err
	}
	switch st := Probe(r.Store, r.Slug); st.State {
	case ProjectKnown:
		return r.Store, st.Root, nil
	case ProjectUnknown:
		return "", "", fmt.Errorf("project not checked in store %s: %s", r.Store, st.Reason)
	}
	return "", "", nil
}

// LocalConfigured reports a usable plugin-memory.conf: the local store an
// unbound project would write to exists. An unreadable one is an error.
func LocalConfigured() (bool, error) {
	cfg, err := config.LoadConfig()
	return cfg != nil, err
}

// OnPrompt is the prompt's opt-in question, if one is due.
func OnPrompt(surface, guidanceFile, transcript string) (string, error) {
	b, err := readBrand(surface, guidanceFile)
	if err != nil || !consent.Required(&b) {
		return "", err
	}
	v, err := consent.Read(&b, transcript)
	if err != nil {
		return "", err
	}
	if b.Surface == consent.Memory && v.OptedIn() && !v.StateShown() {
		return memoryState(&b)
	}
	return v.Ask()
}

// memoryState is the project state, read once memory is on.
func memoryState(b *config.Brand) (string, error) {
	warn, err := serverHealthWarning()
	if err != nil {
		return "", err
	}
	header, _, err := projectHeader("", warn, *b)
	if err != nil {
		return "", err
	}
	text := consent.StateMarker + " " + cmp.Or(header, "no project.")
	if warn != "" {
		text += "\n\n⚠️ " + warn
	}
	return text, nil
}

// OnAnswer applies a recorded answer; context if it turned on.
func OnAnswer(guidanceFile, transcript, id string, response map[string]any) (string, error) {
	b, err := readBrand("", guidanceFile)
	if err != nil {
		return "", err
	}
	on, note, err := consent.Apply(&b, transcript, id, response)
	if err != nil || !on {
		return "", err
	}
	text, err := optedIn(&b, guidanceFile)
	if err != nil || note == "" {
		return text, err
	}
	return text + "\n\n" + note, nil
}

// optedIn is the context once the store turns on.
func optedIn(b *config.Brand, guidanceFile string) (string, error) {
	if b.Surface == consent.Knowledge {
		return "The user turned " + b.PluginName + " on; knowledge writes are allowed once Claude Code records their answer, before your next tool call. The session guidance's write rules apply.", nil
	}
	local := localLine("")
	g, err := readFile(guidanceFile)
	if err != nil {
		return "", err
	}
	return "The user turned " + b.PluginName + " on; memory turns on once Claude Code records their answer, before your next tool call." + local +
		" The project root and where it stands arrive with the user's next message. Its guidance follows.\n\n" + g, nil
}

// localLine names dir's project and store; "" uses the harness's.
func localLine(dir string) string {
	r, err := ResolveProject(dir)
	switch {
	case err == nil:
		return " Project slug: `" + r.Slug + "`. " + storeLine(r)
	case !errors.Is(err, project.ErrNoDir):
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] guidance: project: "+err.Error())
	}
	return ""
}
