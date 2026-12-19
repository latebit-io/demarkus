package mcpconfig

import (
	"context"
	"fmt"
	"os/exec"
	"reflect"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/broker"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/knowledge"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

// CursorMemory connects Cursor Agent to the local launcher.
func CursorMemory() error {
	bin, err := config.BinPath("demarkus-plugin")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	probe := exec.CommandContext(ctx, bin, "hook", "supported") //nolint:gosec // Fixed installed helper and arguments.
	if err := probe.Run(); err != nil {
		return fmt.Errorf("install or update the Memory plugin before configuring its launcher: %w", err)
	}
	return cursorServer(config.LocalMemoryID, map[string]any{"command": bin, "args": []any{"launch"}}, "")
}

// CursorKnowledge registers one broker and its write checks together.
func CursorKnowledge(raw string) (string, error) {
	endpoint, err := broker.Validate(raw)
	if err != nil {
		return "", err
	}
	return endpoint.Slug, cursorServer(endpoint.Slug, host.Cursor.HTTPEntry(endpoint.McpURL), endpoint.URL)
}

func cursorServer(name string, entry map[string]any, brokerURL string) error {
	path, err := host.Cursor.McpConfigPath()
	if err != nil {
		return err
	}
	return statefile.WithLock(path, func() error {
		m, err := loadMcp(path)
		if err != nil {
			return err
		}
		entries := servers(m)
		for id, current := range entries {
			if config.SameName(id, name) && (id != name || !reflect.DeepEqual(current, entry)) {
				return fmt.Errorf("MCP server %q already configured differently in %s", id, path)
			}
		}
		var changes []statefile.Mutation
		if _, ok := entries[name]; !ok {
			entries[name] = entry
			change, err := mcpMutation(path, m)
			if err != nil {
				return err
			}
			changes = append(changes, change)
		}
		if brokerURL != "" {
			return knowledge.Register(name, brokerURL, changes...)
		}
		return statefile.Apply(changes)
	})
}
