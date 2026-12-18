package taint

import (
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// Native classifies pi and OpenCode tool calls.
func Native(tool, rawURL, command string) (string, error) {
	if pt, ok := toolname.Parse(tool); ok {
		if pt.StoreWrite() || !markURL(rawURL) {
			return "", nil
		}
		memory, err := toolname.TargetsMemory(tool)
		if err != nil || !memory {
			return "", err
		}
		return markSource(rawURL), nil
	}
	switch {
	case strings.EqualFold(tool, "tool_search"):
		return "", nil
	case webToolRe.MatchString(tool):
		if rawURL != "" {
			return Clean(tool + " " + publicURL(rawURL)), nil
		}
		return Clean(tool), nil
	case browserRe.MatchString(tool):
		return Clean(tool), nil
	case strings.EqualFold(tool, "bash"), strings.EqualFold(tool, "shell"):
		return shellSource(command), nil
	}
	return "", nil
}
