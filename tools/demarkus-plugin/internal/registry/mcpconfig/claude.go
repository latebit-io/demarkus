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
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/catalog"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

// ClaudeManual lists or verifies connections without exposing credentials.
func ClaudeManual(args ...string) (string, error) {
	if len(args) == 0 {
		list, err := claudeOutput("")
		if err != nil {
			return "", err
		}
		return manualConnections(list), nil
	}
	if len(args) != 2 || args[0] != "--check" || !statefile.ValidSlug(args[1]) {
		return "", errors.New("usage: registry detect-manual [--check <name>]")
	}
	bin, err := config.BinPath("demarkus-plugin")
	if err != nil {
		return "", err
	}
	out, err := claudeOutput(args[1])
	if err != nil {
		return "", err
	}
	return claudeEntry(out, args[1], bin)
}

func claudeOutput(name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if name == "" {
		cmd = exec.CommandContext(ctx, "claude", "mcp", "list")
	} else {
		cmd = exec.CommandContext(ctx, "claude", "mcp", "get", "--", name) //nolint:gosec // Validated slug follows the option terminator.
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("claude mcp %s: %w", cmd.Args[2], ctx.Err())
		}
		return "", fmt.Errorf("claude mcp %s failed, manual connections unchecked", cmd.Args[2])
	}
	return string(out), nil
}

// CheckClaudeAdoption verifies the selected endpoint and destination name.
func CheckClaudeAdoption(name, address string, insecure, token bool) error {
	parsed, err := joinurl.Parse(address)
	if err != nil {
		return errors.New("invalid adoption address, use a host or a mark:// join URL")
	}
	if err := statefile.ValidateField("memory token", parsed.Token); err != nil {
		return err
	}
	checked, err := ClaudeManual("--check", name)
	if err != nil {
		return err
	}
	fields := strings.Split(checked, "\t")
	if len(fields) != 7 || fields[0] != "DIRECT" || fields[3] != "mark://"+parsed.Host ||
		(fields[4] == "1") != insecure || fields[5] == "1" && !token && parsed.Token == "" {
		return errors.New("manual connection differs from requested host, TLS or authentication, recheck before adopting")
	}
	list, err := claudeOutput("")
	if err != nil {
		return err
	}
	found := false
	for line := range strings.SplitSeq(list, "\n") {
		id, _, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		if config.SameName(id, fields[6]) {
			return fmt.Errorf("proposed Claude MCP name %q is already in use", fields[6])
		}
		found = found || id == name
	}
	if !found {
		return errors.New("manual connection missing from Claude MCP list")
	}
	return nil
}

func claudeEntry(out, name, bin string) (string, error) {
	lines := strings.Split(out, "\n")
	invalid := errors.New("could not verify Claude MCP entry, keep existing connections")
	if len(lines) < 6 || lines[0] != name+":" || !strings.HasPrefix(lines[1], "  Scope: ") ||
		!strings.HasPrefix(lines[2], "  Status: ") || lines[3] != "  Type: stdio" {
		return "", invalid
	}
	scope, _, ok := strings.Cut(strings.TrimPrefix(lines[1], "  Scope: "), " config ")
	if !ok || (scope != "User" && scope != "Project" && scope != "Local") {
		return "", invalid
	}
	if strings.Contains(lines[2], "Pending approval") {
		return "", errors.New("project entry awaiting Claude MCP approval, ask the user to review it")
	}
	scope = strings.ToLower(scope)
	command, ok := strings.CutPrefix(lines[4], "  Command: ")
	raw, hasArgs := strings.CutPrefix(lines[5], "  Args: ")
	if !ok || !hasArgs {
		return "", invalid
	}
	if command == bin && raw == "mcp-serve --memory "+name && !strings.Contains(out, "\n  Environment:") {
		return "MANAGED\t" + scope, nil
	}
	if filepath.Base(command) != "demarkus-mcp" {
		return "", invalid
	}
	args, err := shell.Split(raw)
	if err != nil {
		return "", invalid
	}
	row, authority := manualRow(name, mergeClaudePaths(args), strings.Contains(out, "\n    DEMARKUS_AUTH="))
	if row == "" {
		return "", invalid
	}
	if scope != "user" && config.SameName(name, catalog.DirectSlug(authority, "")) {
		return "", fmt.Errorf("resolve the %s-scope Claude name conflict before joining", scope)
	}
	slug := catalog.DirectSlug(authority, name)
	if slug == "" {
		return "", invalid
	}
	return "DIRECT\t" + scope + "\t" + row + "\t" + slug, nil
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
		if row, _ := manualRow(name, args, false); row != "" {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return "NONE"
	}
	return "MANUAL\n" + strings.Join(rows, "\n")
}

func manualArgs(command string) ([]string, bool) {
	command = strings.TrimSuffix(command, " - - Not checked (folder not trusted; run `claude` here)")
	command = strings.TrimSuffix(command, " - ⏸ Pending approval (run `claude` to approve)")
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

func manualRow(name string, args []string, envAuth bool) (row, authority string) {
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
		return "", ""
	}
	j, err := joinurl.Parse(*address)
	if err != nil {
		return "", ""
	}
	bit := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	return strings.Join([]string{name, "mark://" + j.Host, bit(*insecure), bit(envAuth || *token != "" || j.Token != "")}, "\t"), j.Host
}
