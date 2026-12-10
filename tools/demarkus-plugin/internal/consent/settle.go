package consent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// pendingTTL drops a queued answer never recorded.
const pendingTTL = 24 * time.Hour

// pending is a dialog answer awaiting the transcript's user record.
type pending struct {
	Transcript string   `json:"transcript"`
	Project    string   `json:"project"`
	Checked    []string `json:"checked"`
	On         bool     `json:"on"`
	Always     bool     `json:"always"`
	Created    int64    `json:"created"`
}

// pendingRel is the brand's queue under ~/.demarkus.
func pendingRel(b *config.Brand) string { return filepath.Join("consent", "pending", b.PluginName) }

// pendingDir is the brand's queue's absolute path.
func pendingDir(b *config.Brand) (string, error) {
	h, err := config.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, pendingRel(b)), nil
}

// queue stores p until the transcript confirms it.
func queue(b *config.Brand, id string, p *pending) error {
	slug, err := projectSlug()
	if err != nil {
		return err
	}
	p.Project = slug
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return config.SetKnob(filepath.Join(pendingRel(b), id+".json"), string(raw))
}

// settle saves user-recorded queued answers once; drops the rest.
func settle(v *View) {
	dir, err := pendingDir(v.b)
	if err != nil {
		logf("queued answers unread: %v", err)
		return
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		logf("queued answers unread: %v", err)
		return
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !callID.MatchString(id) {
			continue
		}
		settleOne(v, filepath.Join(dir, e.Name()), id)
	}
}

// settleOne applies or drops one queued answer at path.
func settleOne(v *View, path, id string) {
	raw, err := os.ReadFile(path) //nolint:gosec // under ~/.demarkus
	if err != nil {
		logf("queued answer %s unread: %v", id, err)
		return
	}
	var p pending
	if err := json.Unmarshal(raw, &p); err != nil {
		logf("queued answer %s dropped: %v", id, err)
		drop(path)
		return
	}
	st := v.st
	if p.Transcript != v.transcript {
		if st, err = scan(v.b, p.Transcript); err != nil {
			logf("queued answer %s: transcript unread: %v", id, err)
			return
		}
	}
	checked, answered := st.answers[id]
	switch {
	case answered && slices.Equal(checked, p.Checked):
		if err := os.Remove(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				logf("queued answer %s not claimed: %v", id, err)
			}
			return
		}
		if err := remember(v.b.Surface, p.Project, p.On, p.Always); err != nil {
			logf("settings not saved: %v", err)
		}
	case answered || st.resolved[id]:
		logf("queued answer %s dropped: not the user's recorded answer", id)
		drop(path)
	case time.Since(time.Unix(p.Created, 0)) > pendingTTL:
		logf("queued answer %s dropped: never recorded", id)
		drop(path)
	}
}

// drop removes a queued answer; failure is logged.
func drop(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logf("queued answer not removed: %v", err)
	}
}
