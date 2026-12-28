package store

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// ErrLocked means another process kept the store locked too long.
var ErrLocked = errors.New("store is locked by another writer")

const lockPoll = 2 * time.Millisecond

var (
	lockWait = 5 * time.Second
	tryLock  = syscall.Flock
)

func (s *Store) lock() (release func(), err error) {
	if err := s.mkdirAllDurable(s.root); err != nil {
		return nil, fmt.Errorf("lock store: %w", err)
	}
	dir, err := os.Open(s.root)
	if err != nil {
		return nil, fmt.Errorf("lock store: %w", err)
	}
	release = func() {
		_ = dir.Close() //nolint:errcheck // read-only handle
	}
	if err := flock(dir); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func flock(dir *os.File) error {
	for deadline := time.Now().Add(lockWait); ; {
		err := tryLock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
		case !errors.Is(err, syscall.EWOULDBLOCK):
			return fmt.Errorf("lock store: %w", err)
		case time.Now().After(deadline):
			return ErrLocked
		default:
			time.Sleep(lockPoll)
		}
	}
}
