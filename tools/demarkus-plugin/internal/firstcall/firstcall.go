// Package firstcall records each settled session and turn.
package firstcall

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

const (
	recordTTL   = 7 * 24 * time.Hour
	recordFresh = 24 * time.Hour
	recordsRel  = "firstcall"
	turnsKept   = 8
)

// Call places one hook call in its session and turn.
type Call struct {
	Session string
	Turn    string
}

type record struct {
	Session bool     `json:"session,omitempty"`
	Turns   []string `json:"turns,omitempty"`
}

func (r *record) settleSession() bool {
	first := !r.Session
	r.Session = true
	return first
}

func (r *record) settleTurn(id string) bool {
	if slices.Contains(r.Turns, id) {
		return false
	}
	r.Turns = append(slices.Clone(r.Turns[max(0, len(r.Turns)-turnsKept+1):]), id)
	return true
}

// SettleTurn settles c's turn; true the first time.
func SettleTurn(c Call) (bool, error) {
	if !config.SafeID(c.Turn) {
		return false, fmt.Errorf("firstcall: no usable turn id (%q)", c.Turn)
	}
	return settle(c.Session, func(r *record) bool { return r.settleTurn(c.Turn) })
}

// SettleSession settles session; true the first time.
func SettleSession(session string) (bool, error) {
	return settle(session, (*record).settleSession)
}

// Settled reports a session already read or refused, without locking.
func Settled(session string) (bool, error) {
	rel, err := recordFile(session)
	if err != nil {
		return false, err
	}
	r, err := load(rel)
	if err != nil || !r.Session {
		return false, err
	}
	return true, keep(rel)
}

func recordFile(session string) (string, error) {
	if !config.SafeID(session) {
		return "", fmt.Errorf("firstcall: no usable session id (%q)", session)
	}
	return filepath.Join(recordsRel, session, "state.json"), nil
}

func load(rel string) (r record, err error) {
	raw, err := config.Knob("", rel)
	if err != nil || raw == "" {
		return r, err
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return record{}, fmt.Errorf("firstcall: record unread: %w", err)
	}
	return r, nil
}

func keep(rel string) error {
	home, err := config.Home()
	if err != nil {
		return err
	}
	dir := filepath.Dir(filepath.Join(home, rel))
	info, err := os.Stat(dir)
	if err != nil || time.Since(info.ModTime()) < recordFresh {
		return err
	}
	now := time.Now()
	return os.Chtimes(dir, now, now)
}

func settle(session string, change func(*record) bool) (first bool, err error) {
	rel, err := recordFile(session)
	if err != nil {
		return false, err
	}
	seen, err := load(rel)
	if err != nil {
		return false, err
	}
	if !change(&seen) {
		return false, keep(rel)
	}
	home, err := config.Home()
	if err != nil {
		return false, err
	}
	created := false
	err = statefile.WithLock(filepath.Join(home, rel), func() error {
		r, err := load(rel)
		if err != nil {
			return err
		}
		created = !r.Session && len(r.Turns) == 0
		if first = change(&r); !first {
			return nil
		}
		out, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return config.SetKnob(rel, string(out))
	})
	if err != nil {
		return false, err
	}
	if first && created {
		pruneRecords(filepath.Join(home, recordsRel))
	}
	return first, nil
}

func pruneRecords(dir string) {
	err := config.Sweep(dir, time.Now().Add(-recordTTL))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "[demarkus-plugin] firstcall: records not pruned: %v\n", err)
	}
}
