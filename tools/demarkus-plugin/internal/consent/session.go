package consent

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// sessionTTL prunes session registrations this old.
const sessionTTL = 30 * 24 * time.Hour

// sessionsRel holds each session's loaded plugins under ~/.demarkus.
var sessionsRel = filepath.Join("consent", "sessions")

// sessionID is transcript's file name; false when unusable.
func sessionID(transcript string) (string, bool) {
	id := strings.TrimSuffix(filepath.Base(transcript), ".jsonl")
	return id, transcript != "" && callID.MatchString(id)
}

// Register records b loaded in transcript's session; prunes old ones.
func Register(b *config.Brand, transcript string) {
	if !asks(b) {
		return
	}
	id, ok := sessionID(transcript)
	if !ok {
		return
	}
	if err := config.SetKnob(filepath.Join(sessionsRel, id, b.Surface), b.PluginName); err != nil {
		logf("session not registered: %v", err)
	}
	prune(sessionsRel, "sessions")
}

// prune removes what's entries under rel older than sessionTTL.
func prune(rel, what string) {
	dir, err := config.StatePath(rel)
	if err == nil {
		err = config.Sweep(dir, time.Now().Add(-sessionTTL))
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logf("%s not pruned: %v", what, err)
	}
}

// offered: own store, siblings loaded, or all if unidentified.
func (v *View) offered() []string {
	id, ok := sessionID(v.transcript)
	if !ok {
		return stores(v.b)
	}
	fam := family(v.b)
	var out []string
	for _, s := range stores(v.b) {
		if s != v.b.Surface {
			name, err := config.Knob("", filepath.Join(sessionsRel, id, s))
			if err != nil {
				logf("session registration unread: %v", err)
			}
			if name != fam[s] {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}
