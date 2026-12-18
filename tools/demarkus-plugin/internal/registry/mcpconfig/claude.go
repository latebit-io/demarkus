package mcpconfig

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/joinurl"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

// ClaudeManual lists direct remote connections without exposing credentials.
func ClaudeManual() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "mcp", "list")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("claude mcp list: %w", ctx.Err())
		}
		return "", errors.New("claude mcp list failed, manual connections unchecked")
	}
	return manualConnections(string(out)), nil
}

func manualConnections(list string) string {
	var rows []string
	for line := range strings.SplitSeq(list, "\n") {
		name, command, ok := strings.Cut(line, ": ")
		if !ok || !statefile.ValidSlug(name) {
			continue
		}
		args, ok := manualArgs(command)
		if !ok {
			continue
		}
		if row := manualRow(name, args); row != "" {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return "NONE"
	}
	return "MANUAL\n" + strings.Join(rows, "\n")
}

func manualArgs(command string) ([]string, bool) {
	exe, rest, ok := strings.Cut(command, " ")
	switch {
	case strings.HasPrefix(command, "\""), strings.HasPrefix(command, "'"):
		exe, rest, ok = strings.Cut(command[1:], command[:1]+" ")
	case filepath.IsAbs(exe) && filepath.Base(exe) != "demarkus-mcp":
		var dir string
		dir, rest, ok = strings.Cut(command, "/demarkus-mcp ")
		if !ok {
			return nil, false
		}
		exe = dir + "/demarkus-mcp"
		if _, err := exec.LookPath(exe); err != nil {
			return nil, false
		}
	}
	if !ok || filepath.Base(exe) != "demarkus-mcp" {
		return nil, false
	}
	return strings.Fields(rest), true
}

func manualRow(name string, args []string) string {
	fs := flag.NewFlagSet("demarkus-mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	address := fs.String("host", "", "")
	dial := fs.String("dial-address", "", "")
	token := fs.String("token", "", "")
	insecure := fs.Bool("insecure", false, "")
	version := fs.Bool("version", false, "")
	fs.String("profile", "", "")
	fs.String("cache-dir", "", "")
	fs.String("tool-provider", "", "")
	fs.Bool("no-cache", false, "")
	if err := fs.Parse(args); err != nil || *version || *dial != "" || !strings.HasPrefix(*address, "mark://") {
		return ""
	}
	j, err := joinurl.Parse(*address)
	if err != nil {
		return ""
	}
	bit := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	return strings.Join([]string{name, "mark://" + j.Host, bit(*insecure), bit(*token != "" || j.Token != "")}, "\t")
}
