package probe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/provision/progress"
)

func ownsUDP(ctx context.Context, pid, port int) (bool, error) {
	root := fmt.Sprintf("/proc/%d", pid)
	suffix := fmt.Sprintf(":%04X", port)
	for _, table := range []string{"udp", "udp6"} {
		found, err := ownsSocket(ctx, root, table, suffix)
		if found || err != nil {
			return found, err
		}
	}
	return false, nil
}

func ownsSocket(ctx context.Context, root, table, suffix string) (bool, error) {
	file, err := os.Open(filepath.Join(root, "net", table))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer progress.CloseOrWarn(file, file.Name())
	rows := bufio.NewScanner(file)
	for rows.Scan() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		fields := strings.Fields(rows.Text())
		if len(fields) <= 9 || !strings.HasSuffix(fields[1], suffix) {
			continue
		}
		found, err := hasDescriptor(ctx, filepath.Join(root, "fd"), "socket:["+fields[9]+"]")
		if found || err != nil {
			return found, err
		}
	}
	return false, rows.Err()
}

func hasDescriptor(ctx context.Context, dir, socket string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, fd := range entries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		link, err := os.Readlink(filepath.Join(dir, fd.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if link == socket {
			return true, nil
		}
	}
	return false, nil
}
