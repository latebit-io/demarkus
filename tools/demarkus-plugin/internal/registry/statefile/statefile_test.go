package statefile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestApplyLeavesFailedWriteTargetUntouched(t *testing.T) {
	original := Writer
	t.Cleanup(func() { Writer = original })
	failure := errors.New("write failed")
	for _, test := range []struct{ name, initial, edit string }{
		{"unchanged", "original", ""},
		{"updated", "original", "new endpoint"},
		{"created", "", "new endpoint"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mcp.json")
			if test.initial != "" {
				if err := WriteFile(path, []byte(test.initial), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			change, err := Put(path, []byte("replacement"), 0o600)
			if err != nil {
				t.Fatal(err)
			}
			var before os.FileInfo
			Writer = func(target string, _ []byte, _ os.FileMode, _ func() error) error {
				if test.edit != "" {
					if err := WriteFile(target, []byte(test.edit), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				before, err = os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				return failure
			}
			if err := Apply([]Mutation{change}); !errors.Is(err, failure) {
				t.Fatalf("write error = %v", err)
			}
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("rollback replaced failed target: %v", err)
			}
		})
	}
}

func TestRollbackPreservesInterveningEdits(t *testing.T) {
	for _, operation := range []string{"write", "delete", "delete absent"} {
		t.Run(operation, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "first")
			if operation != "delete absent" {
				if err := Write(path, []byte("original")); err != nil {
					t.Fatal(err)
				}
			}
			var first Mutation
			var err error
			if operation == "write" {
				first, err = Put(path, []byte("changed"), 0o644)
			} else {
				first, err = Delete(path)
			}
			if err != nil {
				t.Fatal(err)
			}
			second, err := Put(filepath.Join(dir, "second"), []byte("next"), 0o644)
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("second write failed")
			original := Writer
			t.Cleanup(func() { Writer = original })
			Writer = func(target string, data []byte, mode os.FileMode, check func() error) error {
				if target == path {
					return original(target, data, mode, check)
				}
				if err := Write(path, []byte("editor")); err != nil {
					t.Fatal(err)
				}
				return failure
			}
			err = Apply([]Mutation{first, second})
			if !errors.Is(err, failure) || strings.Contains(err.Error(), "rollback") != (operation != "delete absent") {
				t.Fatalf("error = %v", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "editor" {
				t.Fatalf("lost editor changes: %q, %v", data, err)
			}
		})
	}
}

func TestAtomicWritePermConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	const writers = 32
	start := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			<-start
			errs <- WriteFile(path, []byte("writer-"+strconv.Itoa(i)), 0o600)
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(body), "writer-") {
		t.Fatalf("final state: body=%q err=%v", body, err)
	}
	temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".state.*.tmp"))
	if err != nil || len(temps) != 0 {
		t.Fatalf("temporary files: %v err=%v", temps, err)
	}
}
