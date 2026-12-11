package consent

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// pendingTTL drops a queued answer not saved in time.
const pendingTTL = 24 * time.Hour

// pending is a dialog answer awaiting the transcript's user record.
type pending struct {
	Transcript string   `json:"transcript"`
	Project    string   `json:"project"`
	Epoch      string   `json:"epoch"` // setting epoch when queued
	Checked    []string `json:"checked"`
	On         bool     `json:"on"`
	Always     bool     `json:"always"` // saves the every-project switch
	Created    int64    `json:"created"`
}

// target is p's setting: everywhere for Always, else its project's.
func (p *pending) target(name string) target {
	if p.Always {
		return everywhereTarget(name)
	}
	return projectTarget(name, p.Project)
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

// queue stores p, stamped with its setting's epoch, until confirmed.
func queue(b *config.Brand, id string, p *pending) error {
	return locked(b.Surface, p, func(_ target, st settingState) error {
		p.Epoch = st.Epoch
		return store(b, id, p)
	})
}

// store writes p as queued answer id.
func store(b *config.Brand, id string, p *pending) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return config.SetKnob(filepath.Join(pendingRel(b), id+".json"), string(raw))
}

// queuedAnswer is one queued answer on disk.
type queuedAnswer struct {
	id, path string
	p        pending
}

// settle saves recorded queued answers oldest first; returns Always failures.
func settle(v *View) error {
	dir, err := pendingDir(v.b)
	if err != nil {
		logf("queued answers unread: %v", err)
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		logf("queued answers unread: %v", err)
		return nil
	}
	var recs []queuedAnswer
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !callID.MatchString(id) {
			continue
		}
		if r, ok := load(id, filepath.Join(dir, e.Name())); ok {
			recs = append(recs, r)
		}
	}
	slices.SortFunc(recs, func(a, b queuedAnswer) int {
		return cmp.Or(cmp.Compare(a.p.Created, b.p.Created), strings.Compare(a.id, b.id))
	})
	var failed []error
	for i := range recs {
		if err := settleOne(v, &recs[i]); err != nil && recs[i].p.Always {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// load reads queued answer id; drops one unparsable.
func load(id, path string) (queuedAnswer, bool) {
	raw, err := os.ReadFile(path) //nolint:gosec // under ~/.demarkus
	if err != nil {
		logf("queued answer %s unread: %v", id, err)
		return queuedAnswer{}, false
	}
	r := queuedAnswer{id: id, path: path}
	if err := json.Unmarshal(raw, &r.p); err != nil {
		logf("queued answer %s dropped: %v", id, err)
		drop(path)
		return queuedAnswer{}, false
	}
	return r, true
}

// settleOne applies or drops a queued answer; returns save errors.
func settleOne(v *View, r *queuedAnswer) error {
	st, id, p := v.st, r.id, &r.p
	if expired(p) {
		logf("queued answer %s dropped: not saved within a day", id)
		drop(r.path)
		return nil
	}
	if p.Transcript != v.transcript {
		var err error
		if st, err = scan(v.b, p.Transcript); err != nil {
			logf("queued answer %s: transcript unread: %v", id, err)
			return nil
		}
	}
	a, answered := st.answers[id]
	switch {
	case answered && slices.Equal(a.checked, p.Checked):
		if err := remember(v.b, id, p); err != nil {
			logf("queued answer %s not saved: %v", id, err)
			return err
		}
	case st.resolved[id]:
		logf("queued answer %s dropped: not the user's recorded answer", id)
		drop(r.path)
	}
	return nil
}

// expired reports p queued longer than pendingTTL.
func expired(p *pending) bool { return time.Since(time.Unix(p.Created, 0)) > pendingTTL }

// drop removes a queued answer; failure is logged.
func drop(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logf("queued answer not removed: %v", err)
	}
}
