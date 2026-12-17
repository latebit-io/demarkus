// Package filelock serializes access to shared files.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// With runs fn under an exclusive sidecar lock.
func With(path string, fn func() error) error {
	return WithContext(context.Background(), path, fn)
}

// WithContext lets callers cancel while waiting for the lock.
func WithContext(ctx context.Context, path string, fn func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	lockPath := path + ".lock"
	lf, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("open lock file %q: %w", lockPath, err)
	}
	defer func() {
		if cerr := lf.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close lock file %q: %w", lockPath, cerr))
		}
	}()
	if err := lockExclusive(ctx, lf); err != nil {
		return fmt.Errorf("acquire lock on %q: %w", lockPath, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}
