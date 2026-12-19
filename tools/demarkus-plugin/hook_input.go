package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

const (
	hookInputBudget       = 2 * time.Second
	invocationInputBudget = 10 * time.Second
	toolInputBudget       = 20 * time.Second
)

func inputBudget(h host.Host) time.Duration {
	if h.Name == "" {
		return hookInputBudget
	}
	return invocationInputBudget
}

func toolBudget(hostHook bool) time.Duration {
	if hostHook {
		return toolInputBudget
	}
	return hookInputBudget
}

type hookPipe struct {
	*os.File
	until time.Time
}

func (r hookPipe) Read(data []byte) (int, error) {
	fds := []unix.PollFd{{Fd: int32(r.Fd()), Events: unix.POLLIN}} //nolint:gosec // Unix descriptors fit C int.
	for {
		left := time.Until(r.until)
		if left <= 0 {
			return 0, os.ErrDeadlineExceeded
		}
		n, err := unix.Poll(fds, int(left/time.Millisecond)+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, os.ErrDeadlineExceeded
		}
		return r.File.Read(data)
	}
}

func hookPayload(r io.Reader, budget time.Duration) (json.RawMessage, error) {
	if f, ok := r.(*os.File); ok {
		r = hookPipe{f, time.Now().Add(budget)}
	}
	var raw json.RawMessage
	err := json.NewDecoder(r).Decode(&raw)
	return raw, err
}

func readHook(h host.Host, r io.Reader, budget time.Duration) ([]byte, error) {
	raw, err := hookPayload(r, budget)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read input: %w", err)
	}
	raw, err = h.Payload(raw)
	if err != nil {
		return nil, fmt.Errorf("parse input: %w", err)
	}
	return raw, nil
}

func decodeHook(h host.Host, r io.Reader, target any) error {
	return decodeHookWithin(h, r, target, inputBudget(h))
}

func decodeHookWithin(h host.Host, r io.Reader, target any, budget time.Duration) error {
	raw, err := readHook(h, r, budget)
	if err != nil {
		return err
	}
	if raw == nil {
		return io.EOF
	}
	return json.Unmarshal(raw, target)
}
