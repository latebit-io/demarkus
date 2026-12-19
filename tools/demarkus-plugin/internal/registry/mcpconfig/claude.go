package mcpconfig

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mvdan.cc/sh/v3/shell"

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
	words, err := shell.Split(command)
	if err != nil || len(words) < 2 {
		return nil, false
	}
	if filepath.Base(words[0]) == "demarkus-mcp" {
		return mergeClaudePaths(words[1:]), true
	}
	dir, rest, ok := strings.Cut(command, "/demarkus-mcp ")
	if !ok || !filepath.IsAbs(command) {
		return nil, false
	}
	if _, err := exec.LookPath(dir + "/demarkus-mcp"); err != nil {
		return nil, false
	}
	args, err := shell.Split(rest)
	if err != nil {
		return nil, false
	}
	return mergeClaudePaths(args), true
}

func mergeClaudePaths(args []string) []string {
	for i := 0; i < len(args); i++ {
		name, _, inline := strings.Cut(args[i], "=")
		switch name {
		case "-cache-dir", "--cache-dir", "-tool-provider", "--tool-provider":
		default:
			continue
		}
		if !inline {
			i++
		}
		end := i + 1
		for end < len(args) && (args[end] == "-" || !strings.HasPrefix(args[end], "-")) {
			end++
		}
		if end > i+1 {
			args[i] = strings.Join(args[i:end], " ")
			args = slices.Delete(args, i+1, end)
		}
	}
	return args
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
