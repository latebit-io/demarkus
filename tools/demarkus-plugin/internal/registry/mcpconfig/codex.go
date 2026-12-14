package mcpconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/joinurl"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/catalog"
)

type codexServer struct {
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Transport struct {
		Type    string                     `json:"type"`
		URL     string                     `json:"url"`
		Command string                     `json:"command"`
		Args    []string                   `json:"args"`
		Env     map[string]json.RawMessage `json:"env"`
		EnvVars []string                   `json:"env_vars"`
	} `json:"transport"`
}

var codexSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

type codexTarget struct {
	surface string
	slug    string
	address string
	joining bool
}

// CodexEndpoint checks ownership without exposing the MCP configuration.
func CodexEndpoint(surface, target, expected string) (string, error) {
	slug := target
	if surface == "preview" {
		var err error
		slug, expected, err = previewAddress(target)
		if err != nil {
			return "", err
		}
	} else if surface != "memory" && surface != "knowledge" {
		return "", errors.New("unknown Codex surface")
	}
	if !codexSlug.MatchString(slug) {
		return "", errors.New("invalid Codex slug")
	}
	if err := catalog.RejectLocalName(slug); err != nil {
		return "", err
	}
	address, err := registeredAddress(surface, slug)
	if err != nil {
		return "", err
	}
	if expected != "" && address != "" && brokerBase(address) != brokerBase(expected) {
		return "", errors.New("registered address differs from requested address")
	}
	servers, err := codexServers()
	if err != nil {
		return "", err
	}
	store := codexTarget{surface: surface, slug: slug, address: address, joining: expected != ""}
	return store.check(servers)
}

func codexServers() ([]codexServer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "codex", "mcp", "list", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("list Codex endpoints: %w", err)
	}
	return decodeServers(raw)
}

func decodeServers(raw []byte) ([]codexServer, error) {
	var servers []codexServer
	if err := json.Unmarshal(raw, &servers); err != nil || servers == nil {
		return nil, errors.New("invalid Codex server list")
	}
	return servers, nil
}

func previewAddress(target string) (slug, address string, err error) {
	if strings.HasPrefix(target, "https://") {
		u, err := url.Parse(target)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", "", errors.New("invalid broker address")
		}
		return catalog.DeriveSlug(u.Hostname()), strings.TrimRight(u.String(), "/"), nil
	}
	j, err := joinurl.Parse(target)
	if err != nil || j.Token != "" {
		return "", "", errors.New("expected a QUIC host without credentials")
	}
	name, _, _ := strings.Cut(j.Host, ":")
	return catalog.DeriveSlug(name), "mark://" + j.Host, nil
}

func registryEntry(file, slug string) (value string, found bool, err error) {
	rows, err := config.Records(file)
	if err != nil {
		return "", false, err
	}
	for _, row := range rows {
		name, rest, _ := strings.Cut(row, "\t")
		if !config.SameName(name, slug) {
			continue
		}
		if found || name != slug {
			return "", false, fmt.Errorf("ambiguous name in %s", file)
		}
		found = true
		value, _, _ = strings.Cut(rest, "\t")
	}
	return value, found, nil
}

func registeredAddress(surface, slug string) (string, error) {
	address, soul, err := registryEntry("souls", slug)
	if err != nil {
		return "", err
	}
	_, system, err := registryEntry("knowledge-systems", slug)
	if err != nil {
		return "", err
	}
	if surface != "knowledge" {
		if system {
			return "", errors.New("name belongs to a knowledge system")
		}
		if address == "" && (soul || surface != "preview") {
			return "", errors.New("missing soul catalog entry")
		}
		return address, nil
	}
	if soul {
		return "", errors.New("name belongs to a remote soul")
	}
	if !system {
		return "", nil
	}
	broker, _, err := registryEntry("knowledge-urls", slug)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(broker, "https://") {
		return "", errors.New("missing registered broker URL")
	}
	return broker, nil
}

func (store codexTarget) check(servers []codexServer) (string, error) {
	var endpoint *codexServer
	for i := range servers {
		name := servers[i].Name
		if name == "" {
			return "", errors.New("missing Codex server name")
		}
		if !config.SameName(name, store.slug) {
			continue
		}
		if endpoint != nil || name != store.slug || store.surface == "preview" || store.address == "" {
			return "", errors.New("server name already taken in Codex")
		}
		endpoint = &servers[i]
	}
	if store.surface == "preview" {
		if store.address != "" {
			return "existing " + store.slug, nil
		}
		return store.slug, nil
	}
	if endpoint == nil {
		if store.address == "" {
			return "unregistered", nil
		}
		return "absent", nil
	}
	if !endpoint.Enabled && (store.surface == "memory" || store.joining) {
		return "", errors.New("disabled Codex endpoint")
	}
	return endpoint.verify(store)
}

func brokerBase(address string) string {
	if strings.HasPrefix(address, "https://") {
		return strings.TrimRight(address, "/")
	}
	return address
}

func (endpoint *codexServer) verify(store codexTarget) (string, error) {
	t := endpoint.Transport
	if strings.HasPrefix(store.address, "https://") && t.Type == "streamable_http" && t.URL == brokerBase(store.address)+"/mcp" {
		return "match", nil
	}
	if store.surface == "memory" && strings.HasPrefix(store.address, "mark://") && t.Type == "stdio" {
		helper, err := config.StatePath("bin/demarkus-plugin")
		if err != nil {
			return "", err
		}
		if t.Command == helper && slices.Equal(t.Args, []string{"mcp-serve", "--memory", store.slug}) && len(t.Env) == 0 && len(t.EnvVars) == 0 {
			return "match", nil
		}
	}
	return "", errors.New("registered store differs from the Codex endpoint")
}
