package probe

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
)

func ownsUDP(ctx context.Context, pid, port int) (bool, error) {
	suffix := ":" + strconv.Itoa(port)
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-iUDP"+suffix, "-Fn") //nolint:gosec // fixed path and numeric arguments
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(exit.Stderr) == 0 {
			return false, nil
		}
		return false, err
	}
	for line := range strings.Lines(string(out)) {
		local, _, _ := strings.Cut(strings.TrimSpace(line), "->")
		if strings.HasPrefix(local, "n") && strings.HasSuffix(local, suffix) {
			return true, nil
		}
	}
	return false, nil
}
