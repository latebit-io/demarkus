// Package consent reads a session's opt-in to a brand's store.
package consent

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/project"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

// OptIn is the mode whose store starts off per session.
const OptIn = "opt-in"

// The surfaces a brand opts into.
const (
	Memory    = "memory"
	Knowledge = "knowledge"
)

// Required reports a brand whose store waits for consent.
func Required(b *config.Brand) bool { return b.ConsentMode == OptIn }

// asks reports b's store is opt-in and asked about.
func asks(b *config.Brand) bool {
	_, ok := storeText[b.Surface]
	return ok && Required(b)
}

// surface is a store's always-on env and file knobs.
type surface struct{ env, file string }

var surfaces = map[string]surface{
	Memory:    {"DEMARKUS_MEMORY_CONSENT", "plugin-memory.consent"},
	Knowledge: {"DEMARKUS_KNOWLEDGE_CONSENT", "plugin-knowledge.consent"},
}

// Saved setting values: on or off.
const (
	settingOn  = "on"
	settingOff = "off"
)

// always reports every-session consent from env or switch file.
func always(name string) (bool, error) {
	if env := override(name); env != "" {
		return config.IsOn(os.Getenv(env)), nil
	}
	return switchOn(name)
}

// switchOn reports name's switch file on, ignoring the env.
func switchOn(name string) (bool, error) {
	s, ok := surfaces[name]
	if !ok {
		return false, fmt.Errorf("consent: unknown surface %q", name)
	}
	v, err := config.Knob("", s.file)
	return config.IsOn(v), err
}

// override names name's set env variable, else empty.
func override(name string) string {
	if env := surfaces[name].env; os.Getenv(env) != "" {
		return env
	}
	return ""
}

// EverywhereNote is b's undo while its switch file is on.
func EverywhereNote(b *config.Brand) (string, error) {
	if !Required(b) || override(b.Surface) != "" {
		return "", nil
	}
	on, err := always(b.Surface)
	if err != nil || !on {
		return "", err
	}
	return b.PluginName + " is on everywhere by the user's choice. " + undo(b.Surface), nil
}

// undo tells how to be asked again about name.
func undo(name string) string {
	return "To be asked again, delete `~/.demarkus/" + surfaces[name].file + "`."
}

// saving is what an always answer did.
type saving int

// The outcomes of an always answer.
const (
	alwaysNone       saving = iota // not chosen
	alwaysSaved                    // saved, or queued to save
	alwaysUnsaved                  // not saved: this session or chat only
	alwaysOverridden               // saved, but the env variable overrides it
)

// alwaysNote tells the agent what an always answer did.
func alwaysNote(b *config.Brand, o saving, chat bool) string {
	scope, answer, then := "session", "Always on", ""
	if chat {
		scope, answer, then = "chat", `"always"`, " Then retry the call."
	}
	switch o {
	case alwaysSaved:
		return "Tell the user once: " + b.PluginName + " is on in every " + scope + " and project now. " + undo(b.Surface) + then
	case alwaysOverridden:
		return "⚠️ " + answer + " is saved, but `" + override(b.Surface) + "` is set and overrides it: later " + scope + "s follow that variable. Tell the user." + then
	case alwaysUnsaved:
		return "⚠️ " + answer + " was not saved: this " + scope + " is on, but later " + scope + "s ask again. Tell the user." + then
	}
	return ""
}

// target is a saved setting's file and epoch state.
type target struct{ setting, state string }

// projectTarget is name's last-used setting for project slug.
func projectTarget(name, slug string) target {
	return target{filepath.Join("consent", name, slug), filepath.Join("consent", "state", name, slug)}
}

// everywhereTarget is name's every-project switch.
func everywhereTarget(name string) target {
	return target{surfaces[name].file, filepath.Join("consent", "state", "everywhere", name)}
}

// projectSlug is the session's project: its repository's slug.
func projectSlug() (string, error) { return project.RootSlug(host.ProjectDir()) }

// setting is this project's saved value; "" when none.
func setting(name string) (string, error) {
	slug, err := projectSlug()
	if err != nil {
		if !errors.Is(err, project.ErrNoDir) {
			logf("project setting unread: %v", err)
		}
		return "", nil
	}
	return config.Knob("", projectTarget(name, slug).setting)
}

// lockState runs fn holding rel's lock under ~/.demarkus.
func lockState(rel string, fn func() error) error {
	h, err := config.Home()
	if err != nil {
		return err
	}
	return statefile.WithLock(filepath.Join(h, rel), fn)
}

// settingState is a setting as this package left it.
type settingState struct {
	Epoch string `json:"epoch"` // renewed when the setting changes elsewhere
	Value string `json:"value"` // setting value last seen or saved
}

// current returns t's state, renewing epoch; caller holds lock.
func current(t target) (settingState, error) {
	cur, err := config.Knob("", t.setting)
	if err != nil {
		return settingState{}, err
	}
	raw, err := config.Knob("", t.state)
	if err != nil {
		return settingState{}, err
	}
	var st settingState
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			logf("setting state unread, renewed: %v", err)
			st = settingState{}
		}
	}
	if st.Epoch != "" && st.Value == cur {
		return st, nil
	}
	if st.Epoch != "" {
		logf("%s changed elsewhere: earlier queued answers dropped", t.setting)
	}
	st = settingState{Epoch: rand.Text(), Value: cur}
	return st, writeState(t, st)
}

// writeState saves t's state.
func writeState(t target, st settingState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return setKnob(t.state, string(raw))
}

// locked resolves p's target, then runs fn under its lock.
func locked(name string, p *pending, fn func(t target, st settingState) error) error {
	if !p.Always {
		slug, err := projectSlug()
		if err != nil {
			return err
		}
		p.Project = slug
	}
	t := p.target(name)
	return lockState(t.state, func() error {
		st, err := current(t)
		if err != nil {
			return err
		}
		return fn(t, st)
	})
}

// setKnob writes a consent setting or state; tests replace it.
var setKnob = config.SetKnob

// remember claims queued answer id, then saves its setting.
func remember(b *config.Brand, id string, p *pending) error {
	dir, err := pendingDir(b)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, id+".json")
	return lockState(p.target(b.Surface).state, func() error {
		if err := os.Remove(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // settled or dropped already
			}
			return err
		}
		err := save(b.Surface, p)
		if err == nil {
			return nil
		}
		if qerr := store(b, id, p); qerr != nil {
			return fmt.Errorf("answer lost: %w", errors.Join(err, qerr))
		}
		return fmt.Errorf("kept: %w", err)
	})
}

// save writes p's setting if its epoch holds; caller locks.
func save(name string, p *pending) error {
	t := p.target(name)
	st, err := current(t)
	if err != nil {
		return err
	}
	if st.Epoch != p.Epoch {
		logf("queued answer dropped: its setting changed or was deleted since")
		return nil
	}
	return write(t, st, p.On)
}

// write saves state, then t's setting; caller locks.
func write(t target, st settingState, on bool) error {
	v := settingOff
	if on {
		v = settingOn
	}
	next := st
	next.Value = v
	if err := writeState(t, next); err != nil {
		return err
	}
	if err := setKnob(t.setting, v); err != nil {
		if rerr := writeState(t, st); rerr != nil {
			return fmt.Errorf("state not rolled back, queue drops: %w", errors.Join(err, rerr))
		}
		return err
	}
	return nil
}

// logger writes consent logs to stderr; tests redirect it.
var logger = log.New(os.Stderr, "[demarkus-plugin] consent: ", 0)

func logf(format string, a ...any) { logger.Printf(format, a...) }

// View is one read of a session's or chat's consent.
type View struct {
	b          *config.Brand
	transcript string
	chat       string      // Cursor conversation id; "" on Claude Code
	rec        *chatRecord // the chat's record; nil on Claude Code
	st         state
}

// Settle saves recorded queued answers; warns of unsaved Always on.
func Settle(b *config.Brand) string {
	if !Required(b) {
		return ""
	}
	if err := settle(&View{b: b, st: newState()}); err != nil {
		return "⚠️ " + b.PluginName + " Always on is not saved (" + err.Error() + "): retried each turn for a day; until saved, new sessions ask again."
	}
	return ""
}

// Read scans the transcript once and settles queued answers.
func Read(b *config.Brand, transcript string) (*View, error) {
	v := &View{b: b, transcript: transcript, st: newState()}
	if transcript != "" {
		st, err := scan(b, transcript)
		if err != nil {
			return nil, err
		}
		v.st = st
	}
	if Required(b) {
		settle(v) //nolint:errcheck,gosec // settle's error: logged; Settle reports at turn end
	}
	return v, nil
}

// On reports surface on: env, switch file, or answer.
func (v *View) On(surface string) (bool, error) {
	on, err := always(surface)
	if err != nil || on {
		return on, err
	}
	return v.accepted(surface), nil
}

// accepted reports the user's answer turned surface on.
func (v *View) accepted(surface string) bool {
	if v.rec != nil {
		return v.rec.States[surface] == chatOn
	}
	return v.st.accepted(v.b, surface)
}

// Scope names what consent covers: session or chat.
func (v *View) Scope() string {
	if v.rec != nil {
		return "chat"
	}
	return "session"
}

// Advice is a refusal's advice: the question until asked once.
func (v *View) Advice(generation string) (string, error) {
	if v.rec != nil {
		return v.chatAdvice(generation), nil
	}
	if v.st.asked(v.b.Surface) {
		return askedSession, nil
	}
	ask, err := v.Question()
	if err != nil {
		return "", err
	}
	return "Ask the user now: " + ask + ". Retry only if their answer turns it on; never work around it.", nil
}

// Refusal advice once the session's or chat's question was asked.
const (
	askedSession = "The user was already asked this session: retry only if their answer turned it on; otherwise continue without it and tell them once that a new session asks again. Never ask again or work around it."
	askedChat    = "The user was already asked in this chat: continue without it and tell them a new chat asks again; never ask again, offer a reply or work around it."
)

// Off reports the brand's store not yet opted in.
func (v *View) Off() (bool, error) {
	if !Required(v.b) {
		return false, nil
	}
	on, err := v.On(v.b.Surface)
	return !on, err
}

// Asked reports this store's exact question asked this session.
func (v *View) Asked() bool { return v.st.asked(v.b.Surface) }

// OptedIn reports a recorded user answer turned the store on.
func (v *View) OptedIn() bool { return v.accepted(v.b.Surface) }

// StateShown reports the post-opt-in project state was sent.
func (v *View) StateShown() bool { return v.st.stateShown }

// StateMarker opens the project state sent after opt-in.
const StateMarker = "Memory is on; where the project stands:"

var stateMarker = []byte(StateMarker)

// Open reads chat's consent, else transcript's.
func Open(b *config.Brand, transcript, chat string) (*View, error) {
	if chat != "" {
		return readChat(b, chat, transcript)
	}
	return Read(b, transcript)
}

// Off reports a consent brand's store not yet opted in.
func Off(b *config.Brand, transcript, chat string) (bool, error) {
	if !Required(b) {
		return false, nil
	}
	v, err := Open(b, transcript, chat)
	if err != nil {
		return true, err
	}
	return v.Off()
}

// scan reads the whole main transcript's dialog lines.
func scan(b *config.Brand, path string) (state, error) {
	st := newState()
	f, err := os.Open(path) //nolint:gosec // the host's transcript path
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	defer f.Close() //nolint:errcheck // read-only handle
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		raw, err := br.ReadBytes('\n')
		if bytes.Contains(raw, questionMarker) || bytes.Contains(raw, stateMarker) {
			st.dialogLine(b, raw)
		}
		if errors.Is(err, io.EOF) {
			return st, nil
		}
		if err != nil {
			return st, err
		}
	}
}

// FamilyServer reports server belongs to the family's surface plugin.
func FamilyServer(b *config.Brand, surface, server string) bool {
	plugin := family(b)[surface]
	return plugin != "" && strings.HasPrefix(server, "plugin_"+plugin+"_")
}

// SessionHint is a Claude Code session's opt-in rule.
const SessionHint = "A refusal carries the opt-in question until it was asked once this session; later refusals say to continue without the store. " +
	"Never work around it. Only the user turns it on, by answering the opt-in question; " +
	"to never be asked, they tick Always on: on in every session and project."
