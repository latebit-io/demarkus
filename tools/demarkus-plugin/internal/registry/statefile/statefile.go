package statefile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/lockdir"
)

// WithLock runs fn while holding an atomic mkdir mutex for path+".lock".
// Bounded ~2s.
func WithLock(path string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return lockdir.WithLock(path+".lock", 100, 20*time.Millisecond, fn)
}

// Write writes data to path via a temp file + rename (no torn writes).
func Write(path string, data []byte) error { return WriteFile(path, data, 0o644) }

// WriteFile replaces path atomically with the requested permissions.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return writeFile(path, data, perm, nil)
}

func writeFile(path string, data []byte, perm os.FileMode, check func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close(), os.Remove(tmp))
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close(), os.Remove(tmp))
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if check != nil {
		if err := check(); err != nil {
			return errors.Join(err, os.Remove(tmp))
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

// slugSafe is the path-safe alphabet a slug must satisfy (it's embedded in mirror
// file paths and compared against MCP server names).
var slugSafe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValidSlug reports whether slug is safe to embed in state file names.
func ValidSlug(slug string) bool { return slugSafe.MatchString(slug) }

// ValidateField rejects a record field that would break the line or tab framing.
func ValidateField(name, value string) error {
	if value != strings.TrimSpace(value) {
		return fmt.Errorf("%s must not start or end with whitespace", name)
	}
	if strings.ContainsAny(value, "\t\r\n\x00") {
		return fmt.Errorf("%s must not contain tab, line break, or NUL delimiters", name)
	}
	return nil
}

// Snapshot records file contents and permissions before a mutation.
type Snapshot struct {
	path   string
	via    string
	data   []byte
	mode   os.FileMode
	exists bool
}

// Mutation describes a conditional write or deletion.
type Mutation struct {
	before, after Snapshot
}

// Writer atomically commits each prepared write.
var Writer = writeFile

// Put prepares an atomic file write.
func Put(path string, data []byte, mode os.FileMode) (Mutation, error) {
	before, err := snapshotFile(path)
	if err != nil {
		return Mutation{}, err
	}
	return before.put(data, mode), nil
}

// Delete prepares removal of an existing file.
func Delete(path string) (Mutation, error) {
	before, err := snapshotFile(path)
	if err != nil {
		return Mutation{}, err
	}
	return Mutation{before: before, after: Snapshot{path: path}}, nil
}

func resolveTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	return filepath.EvalSymlinks(path)
}

// ReadTarget snapshots a file through its configured path.
func ReadTarget(path string) (Snapshot, error) {
	target, err := resolveTarget(path)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve %s: %w", path, err)
	}
	snapshot, err := snapshotFile(target)
	snapshot.via = path
	return snapshot, err
}

func snapshotFile(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{path: path}, nil
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("snapshot %s: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return Snapshot{}, fmt.Errorf("stat snapshot %s: %w", path, err)
	}
	return Snapshot{path: path, data: data, mode: info.Mode().Perm(), exists: true}, nil
}

// Data returns nil for an absent file.
func (s Snapshot) Data() []byte { return bytes.Clone(s.data) }

// Replace prepares a write preserving existing permissions.
func (s Snapshot) Replace(data []byte, defaultMode os.FileMode) Mutation {
	if s.exists {
		return s.put(data, s.mode)
	}
	return s.put(data, defaultMode)
}

func (s Snapshot) put(data []byte, mode os.FileMode) Mutation {
	return Mutation{before: s, after: Snapshot{path: s.path, via: s.via, data: data, mode: mode, exists: true}}
}

func (s Snapshot) check() error {
	if s.via != "" {
		target, err := resolveTarget(s.via)
		if err != nil {
			return err
		}
		if target != s.path {
			return fmt.Errorf("target of %s changed, retry with the current configuration", s.via)
		}
	}
	current, err := snapshotFile(s.path)
	if err != nil {
		return err
	}
	if current.exists != s.exists || current.mode != s.mode || !bytes.Equal(current.data, s.data) {
		return errors.New("file changed since it was read, retry with the current version")
	}
	return nil
}

type fileWriter func(string, []byte, os.FileMode, func() error) error

func (s Snapshot) replaceWith(next Snapshot, write fileWriter) error {
	if next.exists {
		return write(s.path, next.data, next.mode, s.check)
	}
	if !s.exists {
		return nil
	}
	if err := s.check(); err != nil {
		return err
	}
	return os.Remove(s.path)
}

// Apply rolls back only committed mutations on failure.
func Apply(mutations []Mutation) error {
	for i := range mutations {
		mutation := &mutations[i]
		if err := mutation.before.replaceWith(mutation.after, Writer); err != nil {
			rollbackErr := rollbackStateMutations(mutations[:i])
			return errors.Join(fmt.Errorf("mutate %s: %w", mutation.before.path, err), rollbackErr)
		}
	}
	return nil
}

func rollbackStateMutations(mutations []Mutation) error {
	var rollbackErr error
	for i := len(mutations) - 1; i >= 0; i-- {
		mutation := &mutations[i]
		if err := mutation.after.replaceWith(mutation.before, writeFile); err != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback %s: %w", mutation.before.path, err))
		}
	}
	return rollbackErr
}
