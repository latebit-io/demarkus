package probe

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ValidPort reports whether port identifies a specific UDP port.
func ValidPort(port int) bool { return port > 0 && port <= 65535 }

// WaitUDP waits until pid owns the requested UDP port.
func WaitUDP(ctx context.Context, pid, port int) error {
	if pid <= 0 || !ValidPort(port) {
		return fmt.Errorf("invalid UDP probe for pid %d, port %d", pid, port)
	}
	_, err := WaitServer(ctx, port, func() int { return pid })
	return err
}

// WaitServer follows restarts until the current process binds.
func WaitServer(ctx context.Context, port int, findPID func() int) (int, error) {
	if port != 0 && !ValidPort(port) {
		return 0, fmt.Errorf("invalid server port %d", port)
	}
	var lastErr error
	for ctx.Err() == nil {
		if pid := findPID(); pid > 0 && ctx.Err() == nil {
			if port == 0 {
				return pid, nil
			}
			bound, err := ownsUDP(ctx, pid, port)
			if bound {
				return pid, nil
			}
			lastErr = err
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, fmt.Errorf("waiting for server on UDP port %d: %w", port, errors.Join(ctx.Err(), lastErr))
}
