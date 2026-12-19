// Package lockdir provides an atomic mkdir mutex with stale-lock recovery,
// stamped with its owner's PID and process identity, shared by registry
// (state writes) and provision (session startup).
// The directory remains the held-lock marker, so no fd spans the critical
// section. A short-lived flock serializes acquire/reclaim/release transitions.
// Assumption: mixed-version writers never overlap. Legacy (pre-staging) locks
// are reclaimed as stale when unstamped or corrupt; a live legacy writer
// caught mid-stamp could be stolen from, but the plugin binary is replaced
// between short-lived invocations, so old and new writers cannot coexist.
package lockdir

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// nameSeq makes reclaim aside-names unique across goroutines in one process;
// the PID alone is not enough when several writers race in-process.
var nameSeq atomic.Uint64

var errGuardTimeout = errors.New("lock transition guard timed out")

const (
	guardAttempts = 100
	guardSleep    = time.Millisecond
)

// WithLock runs fn while holding the mutex at lockDir. Acquisition stages a
// pre-stamped dir and renames it into place, so a lock dir is never visible
// without its PID stamp. attempts*sleep bounds the total wait.
func WithLock(lockDir string, attempts int, sleep time.Duration, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(lockDir), 0o750); err != nil {
		return err
	}
	// proven is the stamp last shown to be a live owner's, so a long wait
	// probes the holder's start time once, not once per attempt.
	var proven string
	for range attempts {
		acquired, err := tryOrReclaim(lockDir, &proven)
		if err != nil {
			return err
		}
		if acquired {
			return runLocked(lockDir, fn)
		}
		time.Sleep(sleep)
	}
	// One last look, with no cache: the lock may have been released during
	// the final sleep, or its proven owner's PID gone to another process.
	// Two tries, since a reclaim only frees the lock for the next one.
	var fresh string
	for range 2 {
		acquired, err := tryOrReclaim(lockDir, &fresh)
		if err != nil {
			return err
		}
		if acquired {
			return runLocked(lockDir, fn)
		}
	}
	return fmt.Errorf("could not acquire %s (held by another process?)", lockDir)
}

// tryOrReclaim takes the lock when it is free. When it is not and its
// recorded owner is gone, or it has no stamp at all (a legacy crash left
// one), the stale lock is moved aside for the next try.
func tryOrReclaim(lockDir string, proven *string) (bool, error) {
	acquired, err := tryAcquire(lockDir)
	if err != nil || acquired {
		return acquired, err
	}
	held, err := heldBy(lockDir, proven)
	if err != nil || held {
		return false, err
	}
	return false, reclaimStale(lockDir)
}

// tryAcquire stages a pre-stamped dir and renames it into place: no unstamped
// window, rename onto a stamped lock fails (contention). MkdirTemp's naming
// keeps leftover stages collision-free; its 0700 is the lock's mode.
func tryAcquire(lockDir string) (bool, error) {
	stage, err := os.MkdirTemp(filepath.Dir(lockDir), filepath.Base(lockDir)+".stage-")
	if err != nil {
		return false, fmt.Errorf("stage lock: %w", err)
	}
	// A separate file: an older binary reads "pid" as a bare number. With no
	// identity to give, the lock is a legacy one: its live PID stands.
	stamps := map[string]string{"pid": strconv.Itoa(os.Getpid())}
	if id, ok := ownIdentity(); ok {
		stamps[stampedFile] = id
	}
	for name, value := range stamps {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(value), 0o600); err != nil {
			return false, errors.Join(fmt.Errorf("stamp lock %s: %w", name, err), os.RemoveAll(stage))
		}
	}
	var renameErr error
	renamed := false
	guardErr := withGuard(lockDir, 1, func() error {
		renameErr = os.Rename(stage, lockDir)
		renamed = renameErr == nil
		return nil
	})
	if guardErr != nil {
		if renamed {
			return false, errors.Join(guardErr, release(lockDir))
		}
		var acquireErr error
		if renameErr != nil {
			acquireErr = fmt.Errorf("acquire lock: %w", renameErr)
		}
		cleanupErr := os.RemoveAll(stage)
		if errors.Is(guardErr, errGuardTimeout) {
			return false, cleanupErr
		}
		return false, errors.Join(guardErr, acquireErr, cleanupErr)
	}
	if renamed {
		return true, nil
	}
	cleanupErr := os.RemoveAll(stage)
	if isContention(renameErr) {
		return false, cleanupErr
	}
	return false, errors.Join(fmt.Errorf("acquire lock: %w", renameErr), cleanupErr)
}

// isContention reports a rename failure that just means another process
// holds the lock (target exists and is non-empty).
func isContention(err error) bool {
	return errors.Is(err, os.ErrExist) || errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST)
}

// reclaimStale revalidates ownership under the transition guard, then renames a
// dead or legacy lock aside. The live lock path is never moved speculatively.
func reclaimStale(lockDir string) error {
	aside := fmt.Sprintf("%s.stale.%d-%d", lockDir, os.Getpid(), nameSeq.Add(1))
	moved := false
	guardErr := withGuard(lockDir, 1, func() error {
		// Revalidated under the guard: the owner may have changed since the caller looked.
		var none string
		if held, err := heldBy(lockDir, &none); err != nil || held {
			return err
		}
		if err := os.Rename(lockDir, aside); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("rename stale lock aside: %w", err)
		}
		moved = true
		return nil
	})
	if guardErr != nil {
		if moved {
			return errors.Join(guardErr, os.RemoveAll(aside))
		}
		if errors.Is(guardErr, errGuardTimeout) {
			return nil
		}
		return guardErr
	}
	if moved {
		if err := os.RemoveAll(aside); err != nil {
			return fmt.Errorf("remove stale lock %s: %w", aside, err)
		}
	}
	return nil
}

// runLocked runs fn and releases the lock dir afterward, even if fn panics.
// A failed release joins the returned error; during panic unwinding it logs
// to stderr instead (the named return is dead, recover would hide it).
func runLocked(lockDir string, fn func() error) (err error) {
	completed := false
	defer func() {
		rmErr := release(lockDir)
		if rmErr == nil {
			return
		}
		if completed {
			err = errors.Join(err, fmt.Errorf("release %s: %w", lockDir, rmErr))
			return
		}
		fmt.Fprintf(os.Stderr, "lockdir: release %s during panic: %v\n", lockDir, rmErr)
	}()
	err = fn()
	completed = true
	return err
}

// release vacates the lock path atomically before recursive cleanup. Removing
// in place exposes a pid-less dir that another waiter can mistake for stale.
func release(lockDir string) error {
	aside := fmt.Sprintf("%s.release.%d-%d", lockDir, os.Getpid(), nameSeq.Add(1))
	moved := false
	guardErr := withGuard(lockDir, guardAttempts, func() error {
		if err := os.Rename(lockDir, aside); err != nil {
			return err
		}
		moved = true
		return nil
	})
	if guardErr != nil {
		if moved {
			return errors.Join(fmt.Errorf("rename lock aside: %w", guardErr), os.RemoveAll(aside))
		}
		return fmt.Errorf("rename lock aside: %w", guardErr)
	}
	if err := os.RemoveAll(aside); err != nil {
		return fmt.Errorf("remove released lock %s: %w", aside, err)
	}
	return nil
}

func withGuard(lockDir string, attempts int, fn func() error) error {
	guard, err := os.OpenFile(lockDir+".guard", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open lock transition guard: %w", err)
	}
	return withGuardFile(guard, attempts, fn)
}

// WithPrivateGuard serializes updates using a temporary private file.
func WithPrivateGuard(path string, budget time.Duration, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	for until := time.Now().Add(budget); time.Now().Before(until); {
		guard, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
		if err != nil {
			return err
		}
		var acquired bool
		err = withGuardFile(guard, 1, func() error {
			current, err := currentGuard(guard)
			if err != nil || !current {
				return err
			}
			acquired = true
			return errors.Join(fn(), os.Remove(path))
		})
		if !acquired && errors.Is(err, errGuardTimeout) {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if err != nil || acquired {
			return err
		}
	}
	return fmt.Errorf("%w after %s, retry the update", errGuardTimeout, budget)
}

func currentGuard(guard *os.File) (bool, error) {
	info, err := guard.Stat()
	if err != nil {
		return false, err
	}
	current, err := os.Lstat(guard.Name())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !os.SameFile(info, current) {
		return false, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 0 {
		return false, fmt.Errorf("unsafe lock file %s", guard.Name())
	}
	return true, nil
}

func withGuardFile(guard *os.File, attempts int, fn func() error) (err error) {
	locked := false
	for attempt := range attempts {
		lockErr := syscall.Flock(int(guard.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if lockErr == nil {
			locked = true
			break
		}
		if !errors.Is(lockErr, syscall.EWOULDBLOCK) && !errors.Is(lockErr, syscall.EAGAIN) {
			return errors.Join(fmt.Errorf("lock transition guard: %w", lockErr), guard.Close())
		}
		if attempt+1 < attempts {
			time.Sleep(guardSleep)
		}
	}
	if !locked {
		if closeErr := guard.Close(); closeErr != nil {
			return fmt.Errorf("%v after %s: %w", errGuardTimeout, time.Duration(attempts)*guardSleep, closeErr)
		}
		return errGuardTimeout
	}
	defer func() {
		unlockErr := syscall.Flock(int(guard.Fd()), syscall.LOCK_UN)
		closeErr := guard.Close()
		if unlockErr != nil {
			unlockErr = fmt.Errorf("unlock transition guard: %w", unlockErr)
		}
		if closeErr != nil {
			closeErr = fmt.Errorf("close transition guard: %w", closeErr)
		}
		err = errors.Join(err, unlockErr, closeErr)
	}()
	return fn()
}

// dirExists distinguishes "not there" from a failing Stat; unexpected
// failures surface instead of degrading into an acquisition timeout.
func dirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	return info.IsDir(), nil
}

// stampedFile holds the owner's process identity: a live PID with another
// identity is a reused number, not the owner.
const stampedFile = "stamped"

// heldBy reports whether lockDir is held by a live owner. A lock dir with no
// PID, a corrupt one, or a dead or replaced owner is not held; a vanished dir
// is. proven caches the stamp already shown to be the live owner's.
func heldBy(lockDir string, proven *string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(lockDir, "pid"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Released between the caller's attempt and this read, or never stamped.
		exists, statErr := dirExists(lockDir)
		return !exists, statErr
	case err != nil:
		// Permission/IO/ENOTDIR: surface now, not as a timeout later.
		return false, fmt.Errorf("read lock pid %s: %w", filepath.Join(lockDir, "pid"), err)
	}
	// Staged acquisition only writes valid PIDs, so a corrupt stamp self-heals.
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || !PidAlive(pid) {
		return false, nil
	}
	stamp, err := os.ReadFile(filepath.Join(lockDir, stampedFile))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true, nil // legacy lock or released meanwhile: the live PID stands
	case err != nil:
		return false, fmt.Errorf("read lock stamp %s: %w", filepath.Join(lockDir, stampedFile), err)
	}
	want := strings.TrimSpace(string(stamp))
	id := strings.TrimSpace(string(b)) + "@" + want
	if id == *proven {
		return true, nil
	}
	got, ok := identity(pid)
	if !ok || kind(got) != kind(want) {
		return true, nil // cannot tell: wait, and ask again; never cached
	}
	if got != want {
		return false, nil
	}
	*proven = id
	return true, nil
}

// ownIdentity is this process's identity, read once.
var ownIdentity = sync.OnceValues(func() (string, bool) { return identity(os.Getpid()) })

// identity names one process for as long as it lives, whatever the wall
// clock does meanwhile: its start in kernel ticks where /proc has it, else
// the start ps recorded. ok is false when neither can be read.
func identity(pid int) (string, bool) {
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		// comm, the second field, may hold spaces and parentheses.
		_, rest, _ := strings.Cut(string(b[max(bytes.LastIndexByte(b, ')'), 0):]), " ")
		if fields := strings.Fields(rest); len(fields) > procStartField {
			return "ticks:" + fields[procStartField], true
		}
	}
	if started, ok := ProcessStart(pid); ok {
		return "lstart:" + strconv.FormatInt(started.Unix(), 10), true
	}
	return "", false
}

// procStartField is starttime, field 22 of /proc/<pid>/stat, counted from
// the state field that follows comm.
const procStartField = 19

// kind is the part of an identity that says how it was read: two of
// different kinds cannot be compared.
func kind(id string) string {
	k, _, _ := strings.Cut(id, ":")
	return k
}

// PidAlive reports whether pid refers to a live process.
func PidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}
