package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

const hookInputBudget = 2 * time.Second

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

func decodeHook(h host.Host, r io.Reader, target any) error {
	raw, err := hookPayload(r, hookInputBudget)
	if err != nil {
		return err
	}
	raw, err = h.Payload(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
