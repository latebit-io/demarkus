// Package mcpconfig edits the MCP server config file of a harness that reads
// one on load (pi-mcp-adapter, Cursor); the others register servers themselves.
package mcpconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
)

type mcpFile struct {
	source statefile.Snapshot
	data   map[string]any
}

func loadMcp(path string) (*mcpFile, error) {
	source, err := statefile.ReadTarget(path)
	if err != nil {
		return nil, err
	}
	b := source.Data()
	if b == nil {
		return &mcpFile{source, map[string]any{"mcpServers": map[string]any{}}}, nil
	}
	var obj any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if !json.Valid(b) || dec.Decode(&obj) != nil {
		return nil, errors.New(path + " is not valid JSON; fix it by hand before retrying")
	}
	m, ok := obj.(map[string]any)
	if !ok {
		return nil, errors.New(path + " is not a JSON object; fix it by hand before retrying")
	}
	if raw, present := m["mcpServers"]; present {
		srv, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New(path + ": mcpServers is not a JSON object; fix it by hand before retrying")
		}
		m["mcpServers"] = srv
	} else {
		m["mcpServers"] = map[string]any{}
	}
	return &mcpFile{source, m}, nil
}

func (m *mcpFile) save() error {
	change, err := m.mutation()
	if err != nil {
		return err
	}
	return statefile.Apply([]statefile.Mutation{change})
}

func (m *mcpFile) mutation() (statefile.Mutation, error) {
	out, err := json.MarshalIndent(m.data, "", "  ")
	if err != nil {
		return statefile.Mutation{}, err
	}
	return m.source.Replace(append(out, '\n'), 0o644), nil
}

func (m *mcpFile) servers() map[string]any { return m.data["mcpServers"].(map[string]any) }

// Add registers a stdio MCP server (a command + optional args) in h's config.
func Add(h host.Host, name, command string, args []string) error {
	path, err := h.McpConfigPath()
	if err != nil {
		return err
	}
	return statefile.WithLock(path, func() error {
		m, err := loadMcp(path)
		if err != nil {
			return err
		}
		entry := map[string]any{"command": command}
		if len(args) > 0 {
			entry["args"] = args
		}
		m.servers()[name] = entry
		return m.save()
	})
}

// AddHTTP registers an HTTP/broker MCP server by URL (OAuth auto-detected).
func AddHTTP(h host.Host, name, url string) error {
	path, err := h.McpConfigPath()
	if err != nil {
		return err
	}
	return statefile.WithLock(path, func() error {
		m, err := loadMcp(path)
		if err != nil {
			return err
		}
		m.servers()[name] = h.HTTPEntry(url)
		return m.save()
	})
}

// Remove deletes a server entry; reports whether it existed.
func Remove(h host.Host, name string) (bool, error) {
	path, err := h.McpConfigPath()
	if err != nil {
		return false, err
	}
	existed := false
	err = statefile.WithLock(path, func() error {
		m, err := loadMcp(path)
		if err != nil {
			return err
		}
		s := m.servers()
		if _, ok := s[name]; ok {
			delete(s, name)
			existed = true
			return m.save()
		}
		return nil
	})
	return existed, err
}

// List returns the configured server names (sorted).
func List(h host.Host) ([]string, error) {
	path, err := h.McpConfigPath()
	if err != nil {
		return nil, err
	}
	m, err := loadMcp(path)
	if err != nil {
		return nil, err
	}
	var names []string
	for k := range m.servers() {
		names = append(names, k)
	}
	sort.Strings(names)
	return names, nil
}
