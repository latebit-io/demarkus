package lockdir

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestPrivateGuardRejectsUntrustedFiles(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	for name, data := range map[string]string{"target": "", "linked": "", "shared": "", "nonempty": "content"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Chmod("shared", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("target", "symlink"); err != nil {
		t.Fatal(err)
	}
	if err := root.Link("linked", "hardlink"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shared", "nonempty", "symlink", "hardlink"} {
		if err := WithPrivateGuard(filepath.Join(dir, name), time.Second, func() error {
			t.Errorf("locked %s", name)
			return nil
		}); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestPrivateGuardReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat")
	old, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := old.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if current, err := currentGuard(old); current || err != nil {
		t.Fatal("removed guard", current, err)
	}
	failed := errors.New("failed update")
	err = WithPrivateGuard(path, time.Second, func() error {
		if current, err := currentGuard(old); current || err != nil {
			t.Error("replaced guard", current, err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatal("update failure lost", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("guard retained", err)
	}
}

func TestPrivateGuardTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy")
	err := WithPrivateGuard(path, time.Second, func() error {
		return WithPrivateGuard(path, 30*time.Millisecond, func() error {
			t.Error("concurrent guard acquired")
			return nil
		})
	})
	if !errors.Is(err, errGuardTimeout) {
		t.Fatal("missing timeout", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("guard retained", err)
	}
}

func TestPrivateGuardHandoff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guards", "chat")
	var inside atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 5 {
				if err := WithPrivateGuard(path, time.Second, func() error {
					if inside.Add(1) != 1 {
						t.Error("simultaneous guard owners")
					}
					time.Sleep(time.Millisecond)
					inside.Add(-1)
					return nil
				}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("guard retained", err)
	}
}

func TestWithLock(t *testing.T) {
	t.Run("serializes concurrent holders", func(t *testing.T) {
		lock := filepath.Join(t.TempDir(), "state.lock")
		var mu sync.Mutex
		var inside, maxInside int

		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				err := WithLock(lock, 500, time.Millisecond, func() error {
					mu.Lock()
					inside++
					if inside > maxInside {
						maxInside = inside
					}
					mu.Unlock()
					time.Sleep(2 * time.Millisecond)
					mu.Lock()
					inside--
					mu.Unlock()
					return nil
				})
				if err != nil {
					t.Errorf("WithLock: %v", err)
				}
			})
		}
		wg.Wait()
		if maxInside != 1 {
			t.Errorf("critical section overlap: max %d holders", maxInside)
		}
	})

	t.Run("reclaims stale lock of dead owner", func(t *testing.T) {
		lock := filepath.Join(t.TempDir(), "state.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		// PID 1 is never signalable as ours on darwin/linux CI... use an
		// impossible-but-parseable dead pid instead: a huge value FindProcess
		// accepts and Signal(0) rejects.
		if err := os.WriteFile(filepath.Join(lock, "pid"), []byte("99999999"), 0o644); err != nil {
			t.Fatal(err)
		}
		ran := false
		if err := WithLock(lock, 100, time.Millisecond, func() error { ran = true; return nil }); err != nil {
			t.Fatalf("WithLock: %v", err)
		}
		if !ran {
			t.Error("fn did not run after stale reclaim")
		}
	})

	t.Run("reclaims lock dir with no pid stamp", func(t *testing.T) {
		// Legacy pre-staging crash shape: lock dir exists, never stamped.
		lock := filepath.Join(t.TempDir(), "state.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lock, "marker"), []byte("x"), 0o644); err != nil {
			t.Fatal(err) // non-empty so the staged rename can't silently replace it
		}
		ran := false
		if err := WithLock(lock, 100, time.Millisecond, func() error { ran = true; return nil }); err != nil {
			t.Fatalf("WithLock: %v", err)
		}
		if !ran {
			t.Error("fn did not run after unstamped-lock reclaim")
		}
	})

	t.Run("acquires over empty legacy lock dir", func(t *testing.T) {
		// Pre-staging crash between mkdir and stamp left an EMPTY dir.
		// Mixed-version writers never overlap (see package doc), so this is
		// always garbage; acquisition must succeed, not time out.
		lock := filepath.Join(t.TempDir(), "state.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		ran := false
		if err := WithLock(lock, 100, time.Millisecond, func() error { ran = true; return nil }); err != nil {
			t.Fatalf("WithLock: %v", err)
		}
		if !ran {
			t.Error("fn did not run over empty legacy lock dir")
		}
	})

	t.Run("reclaims lock with malformed pid stamp", func(t *testing.T) {
		lock := filepath.Join(t.TempDir(), "state.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lock, "pid"), []byte("not-a-pid"), 0o644); err != nil {
			t.Fatal(err)
		}
		ran := false
		if err := WithLock(lock, 100, time.Millisecond, func() error { ran = true; return nil }); err != nil {
			t.Fatalf("WithLock: %v", err)
		}
		if !ran {
			t.Error("fn did not run after corrupt-stamp reclaim")
		}
	})

	t.Run("times out on live holder", func(t *testing.T) {
		lock := filepath.Join(t.TempDir(), "state.lock")
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lock, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
			t.Fatal(err)
		}
		err := WithLock(lock, 3, time.Millisecond, func() error {
			t.Error("fn must not run while a live holder owns the lock")
			return nil
		})
		if err == nil {
			t.Fatal("expected acquisition timeout")
		}
	})

	t.Run("times out on stuck transition guard", func(t *testing.T) {
		lock := filepath.Join(t.TempDir(), "state.lock")
		guard, err := os.OpenFile(lock+".guard", os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(guard.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lock, "pid"), []byte("0"), 0o644); err != nil {
			t.Fatal(err)
		}
		guardClosed := false
		defer func() {
			if guardClosed {
				return
			}
			if err := syscall.Flock(int(guard.Fd()), syscall.LOCK_UN); err != nil {
				t.Errorf("unlock guard: %v", err)
			}
			if err := guard.Close(); err != nil {
				t.Errorf("close guard: %v", err)
			}
		}()

		result := make(chan error, 1)
		go func() {
			result <- WithLock(lock, 100, time.Millisecond, func() error {
				t.Error("fn must not run while transition guard is held")
				return nil
			})
		}()

		time.Sleep(5 * time.Millisecond)
		if err := os.RemoveAll(lock); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(lock, 0o755); err != nil {
			t.Fatal(err)
		}
		wantPID := strconv.Itoa(os.Getpid())
		if err := os.WriteFile(filepath.Join(lock, "pid"), []byte(wantPID), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(guard.Fd()), syscall.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		if err := guard.Close(); err != nil {
			t.Fatal(err)
		}
		guardClosed = true
		var contenderErr error
		select {
		case contenderErr = <-result:
		case <-time.After(time.Second):
			t.Fatal("contender did not exhaust retries")
		}
		if contenderErr == nil {
			t.Fatal("expected transition guard timeout")
		}
		pid, err := os.ReadFile(filepath.Join(lock, "pid"))
		if err != nil || string(pid) != wantPID {
			t.Fatalf("live holder was disturbed: pid=%q err=%v", pid, err)
		}
		stages, err := filepath.Glob(lock + ".stage-*")
		if err != nil {
			t.Fatal(err)
		}
		if len(stages) != 0 {
			t.Fatalf("contender leaked stages: %v", stages)
		}
		ran := false
		if err := WithLock(lock, 1, time.Millisecond, func() error { ran = true; return nil }); err == nil || ran {
			t.Fatalf("live holder was not preserved: err=%v ran=%v", err, ran)
		}
	})
}

// stampLock leaves a lock dir as a holder with pid left it; stamp "" is a
// legacy lock with no identity.
func stampLock(t *testing.T, pid int, stamp string) string {
	t.Helper()
	lock := filepath.Join(t.TempDir(), "state.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"pid": strconv.Itoa(pid)}
	if stamp != "" {
		files[stampedFile] = stamp
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(lock, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return lock
}

// own is this process's identity; the test is skipped where none can be read.
func own(t *testing.T) string {
	t.Helper()
	id, ok := identity(os.Getpid())
	if !ok {
		t.Skip("no process identity can be read here")
	}
	return id
}

// A lock stamped with another process's identity under this live PID is a
// reused number: reclaimed, whatever the clock says.
func TestWithLockReclaimsAReusedPID(t *testing.T) {
	other := kind(own(t)) + ":1"
	ran := false
	if err := WithLock(stampLock(t, os.Getpid(), other), 20, time.Millisecond, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("a lock stamped by another process under this PID was not reclaimed: ran=%v err=%v", ran, err)
	}
}

// A live holder is never stolen from: one stamped with its own identity, a
// legacy lock with none, or one whose identity cannot be compared.
func TestWithLockWaitsOnALiveHolder(t *testing.T) {
	for name, stamp := range map[string]string{"stamped": own(t), "legacy": "", "another kind": "unknown:1"} {
		lock := stampLock(t, os.Getpid(), stamp)
		err := WithLock(lock, 5, time.Millisecond, func() error { t.Errorf("%s: ran inside a held lock", name); return nil })
		if err == nil {
			t.Errorf("%s: a live holder's lock was acquired", name)
		}
		if _, statErr := os.Stat(filepath.Join(lock, "pid")); statErr != nil {
			t.Errorf("%s: the held lock was disturbed: %v", name, statErr)
		}
	}
}

// Only an identity shown to match is remembered: one that could not be
// compared is asked again on the next attempt.
func TestHeldByCachesOnlyAVerifiedOwner(t *testing.T) {
	var proven string
	if held, err := heldBy(stampLock(t, os.Getpid(), "unknown:1"), &proven); err != nil || !held || proven != "" {
		t.Errorf("uncomparable identity: held %v, proven %q, %v; want held and nothing cached", held, proven, err)
	}
	if held, err := heldBy(stampLock(t, os.Getpid(), own(t)), &proven); err != nil || !held || proven == "" {
		t.Errorf("matching identity: held %v, proven %q, %v; want held and cached", held, proven, err)
	}
}

// A stamp that exists but cannot be read is an error now, not a contention
// timeout later.
func TestUnreadableStampIsAnError(t *testing.T) {
	lock := stampLock(t, os.Getpid(), "")
	if err := os.Mkdir(filepath.Join(lock, stampedFile), 0o700); err != nil {
		t.Fatal(err)
	}
	var proven string
	if held, err := heldBy(lock, &proven); err == nil {
		t.Errorf("heldBy over an unreadable stamp = %v, nil; want the read error", held)
	}
}

func TestAcquireStampsPIDAndIdentity(t *testing.T) {
	want := own(t)
	lock := filepath.Join(t.TempDir(), "state.lock")
	err := WithLock(lock, 5, time.Millisecond, func() error {
		pid, err := os.ReadFile(filepath.Join(lock, "pid"))
		if err != nil || string(pid) != strconv.Itoa(os.Getpid()) {
			t.Errorf("pid stamp = %q, %v (a bare number: older binaries read it)", pid, err)
		}
		if stamp, err := os.ReadFile(filepath.Join(lock, stampedFile)); err != nil || string(stamp) != want {
			t.Errorf("identity stamp = %q, %v; want %q", stamp, err, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Before giving up, the holder is looked at once more without the cache: a
// PID reused during the wait is seen even when every attempt was spent.
func TestWithLockLooksAgainBeforeGivingUp(t *testing.T) {
	other := kind(own(t)) + ":1"
	ran := false
	if err := WithLock(stampLock(t, os.Getpid(), other), 0, time.Millisecond, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("with no attempts left a reused PID's lock was not taken: ran=%v err=%v", ran, err)
	}
	if err := WithLock(stampLock(t, os.Getpid(), own(t)), 0, time.Millisecond, func() error { return nil }); err == nil {
		t.Error("a live holder's lock was taken on the last look")
	}
}

// The start ps reports is read the same whatever TZ the process runs under:
// two contenders in different zones must name one process alike.
func TestProcessStartIgnoresTheTimeZone(t *testing.T) {
	started, ok := ProcessStart(os.Getpid())
	if !ok {
		t.Skip("ps reports no start time here")
	}
	for _, tz := range []string{"UTC-1", "America/Toronto", "Asia/Tokyo"} {
		t.Setenv("TZ", tz)
		if again, ok := ProcessStart(os.Getpid()); !ok || !again.Equal(started) {
			t.Errorf("under TZ=%s the start is %v (%v), want %v", tz, again, ok, started)
		}
	}
	if d := time.Since(started); d < 0 || d > time.Hour {
		t.Errorf("start %v is %v from now: not this test process's", started, d)
	}
}

// A lock released during the final sleep is free: the last look takes it
// instead of reporting a timeout.
func TestWithLockTakesALockReleasedDuringTheLastSleep(t *testing.T) {
	lock := stampLock(t, os.Getpid(), own(t))
	released := make(chan error, 1)
	go func() {
		time.Sleep(20 * time.Millisecond)
		released <- os.RemoveAll(lock)
	}()
	ran := false
	err := WithLock(lock, 1, 200*time.Millisecond, func() error { ran = true; return nil })
	if relErr := <-released; relErr != nil {
		t.Fatal(relErr)
	}
	if err != nil || !ran {
		t.Fatalf("a lock released during the last sleep was not taken: ran=%v err=%v", ran, err)
	}
}
