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

// Project setting values in ~/.demarkus/consent/<surface>/<slug>.
const (
	settingAlways = "always" // on every session
	settingOn     = "on"     // on when last used
	settingOff    = "off"    // off when last used
)

// always reports every-session consent from env or files.
func always(name string) (bool, error) {
	s, ok := surfaces[name]
	if !ok {
		return false, fmt.Errorf("consent: unknown surface %q", name)
	}
	if v := os.Getenv(s.env); v != "" {
		return config.IsOn(v), nil
	}
	v, err := config.Knob("", s.file)
	if err != nil || config.IsOn(v) {
		return config.IsOn(v), err
	}
	v, err = setting(name)
	return v == settingAlways, err
}

// projectSlug is the session's project: its repository's slug.
func projectSlug() (string, error) { return project.RootSlug(host.ProjectDir()) }

func settingFile(name, slug string) string { return filepath.Join("consent", name, slug) }

// setting is this project's saved value; "" when none.
func setting(name string) (string, error) {
	slug, err := projectSlug()
	if err != nil {
		if !errors.Is(err, project.ErrNoDir) {
			logf("project setting unread: %v", err)
		}
		return "", nil
	}
	return config.Knob("", settingFile(name, slug))
}

// lockSetting runs fn holding a project setting's lock.
func lockSetting(name, slug string, fn func() error) error {
	return lockState(settingFile(name, slug), fn)
}

// lockState runs fn holding rel's lock under ~/.demarkus.
func lockState(rel string, fn func() error) error {
	h, err := config.Home()
	if err != nil {
		return err
	}
	return statefile.WithLock(filepath.Join(h, rel), fn)
}

// stateFile holds the epoch of ~/.demarkus/consent/<name>/<slug>.
func stateFile(name, slug string) string { return filepath.Join("consent", "state", name, slug) }

// settingState is a setting as this package left it.
type settingState struct {
	Epoch string `json:"epoch"` // renewed when the setting changes elsewhere
	Value string `json:"value"` // setting value last seen or saved
}

// current returns setting state, renewing epoch; caller holds lock.
func current(name, slug string) (settingState, error) {
	cur, err := config.Knob("", settingFile(name, slug))
	if err != nil {
		return settingState{}, err
	}
	raw, err := config.Knob("", stateFile(name, slug))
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
		logf("%s setting changed elsewhere: earlier queued answers dropped", name)
	}
	st = settingState{Epoch: rand.Text(), Value: cur}
	return st, writeState(name, slug, st)
}

// writeState saves the setting's state.
func writeState(name, slug string, st settingState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return setKnob(stateFile(name, slug), string(raw))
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
	return lockSetting(b.Surface, p.Project, func() error {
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

// save writes state then setting in p's epoch; caller locks.
func save(name string, p *pending) error {
	st, err := current(name, p.Project)
	if err != nil {
		return err
	}
	if st.Epoch != p.Epoch {
		logf("queued answer dropped: its setting changed or was deleted since")
		return nil
	}
	v := settingOff
	switch {
	case p.Always:
		v = settingAlways
	case st.Value == settingAlways:
		return nil
	case p.On:
		v = settingOn
	}
	next := st
	next.Value = v
	if err := writeState(name, p.Project, next); err != nil {
		return err
	}
	if err := setKnob(settingFile(name, p.Project), v); err != nil {
		if rerr := writeState(name, p.Project, st); rerr != nil {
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
		settle(v)
	}
	return v, nil
}

// On reports surface on: knob, project setting, or answer.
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

// SessionHint is a Claude Code session's opt-in rule for guidance.
const SessionHint = "A refusal carries the opt-in question until it was asked once this session; later refusals say to continue without the store. " +
	"Never work around it. Only the user turns it on, by answering the opt-in question."
