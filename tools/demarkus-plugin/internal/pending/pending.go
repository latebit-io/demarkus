// Package pending queues post-call notes for the next model call.
package pending

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

// notesDir holds one file per note, under ~/.demarkus.
const notesDir = "pending-notes"

// ttl evicts notes no model call drained.
const ttl = time.Hour

// conversationID matches an id safe in a file name.
var conversationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Push queues n for conversation; errors on bad id, IO.
func Push(conversation string, n host.Note) error {
	dir, err := notes(conversation)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := config.Sweep(dir, time.Now().Add(-ttl)); err != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] pending: sweep: "+err.Error())
	}
	raw, err := json.Marshal(n)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%s.%020d-%d.json", conversation, time.Now().UnixNano(), os.Getpid())
	return statefile.WriteFile(filepath.Join(dir, name), raw, 0o600)
}

// Drain removes conversation's notes; returns unexpired ones, oldest first.
func Drain(conversation string) ([]host.Note, error) {
	dir, err := notes(conversation)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := conversation + "."
	var names []string
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, prefix) && strings.HasSuffix(n, ".json") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	cutoff := time.Now().Add(-ttl)
	var out []host.Note
	var errs []error
	for _, name := range names {
		n, fresh, err := take(filepath.Join(dir, name), cutoff)
		if err != nil {
			errs = append(errs, err)
		}
		if fresh {
			out = append(out, n)
		}
	}
	return out, errors.Join(errs...)
}

// take claims a note by rename; fresh: non-empty, after cutoff.
func take(path string, cutoff time.Time) (n host.Note, fresh bool, err error) {
	claimed := fmt.Sprintf("%s.taken-%d", path, os.Getpid())
	if err := os.Rename(path, claimed); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return host.Note{}, false, nil
		}
		return host.Note{}, false, err
	}
	info, err := os.Stat(claimed)
	var raw []byte
	if err == nil {
		raw, err = os.ReadFile(claimed)
	}
	if rmErr := os.Remove(claimed); rmErr != nil {
		fmt.Fprintln(os.Stderr, "[demarkus-plugin] pending: "+rmErr.Error())
	}
	if err != nil {
		return host.Note{}, false, err
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return host.Note{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return n, n.Text != "" && info.ModTime().After(cutoff), nil
}

// notes is the queue directory; errors on bad id.
func notes(conversation string) (string, error) {
	if !conversationID.MatchString(conversation) {
		return "", fmt.Errorf("conversation id %q is not a plain token", conversation)
	}
	return config.StatePath(notesDir)
}
