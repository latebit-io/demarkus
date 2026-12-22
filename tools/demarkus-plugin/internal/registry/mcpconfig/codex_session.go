package mcpconfig

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

type sessionPin struct {
	Surface  string
	Identity string
}

func sessionPath(session string) (string, error) {
	if session == "" {
		return "", errors.New("missing Codex session ID")
	}
	return config.StatePath(fmt.Sprintf("codex-sessions/%x", sha256.Sum256([]byte(session))))
}

func endpointIdentity(address string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(brokerBase(address))))
}

func codexPins() (map[string]sessionPin, error) {
	memories, err := config.ListRemoteMemories()
	if err != nil {
		return nil, err
	}
	systems, err := config.ListKnowledgeSystems()
	if err != nil {
		return nil, err
	}
	pins := map[string]sessionPin{}
	if len(memories)+len(systems) == 0 {
		return pins, nil
	}
	servers, err := codexServers()
	if err != nil {
		return nil, err
	}
	for surface, names := range map[string][]string{"memory": memories, "knowledge": systems} {
		for _, slug := range names {
			pin := sessionPin{Surface: surface}
			address, err := registeredAddress(surface, slug)
			if err == nil {
				target := codexTarget{surface: surface, slug: slug, address: address, joining: true}
				var status string
				status, err = target.check(servers)
				if status == "match" {
					pin.Identity = endpointIdentity(address)
				}
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "[demarkus] cannot verify %q: %v\n", slug, err)
			}
			pins[slug] = pin
		}
	}
	return pins, nil
}

// PinCodexEndpoints records verified remote identities once per Codex session.
func PinCodexEndpoints(session string) error {
	path, err := sessionPath(session)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	pins, err := codexPins()
	if err != nil {
		return err
	}
	data, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	return statefile.WithLock(dir, func() error {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := statefile.WriteFile(path, data, 0o600); err != nil {
			return err
		}
		return config.Sweep(dir, time.Now().Add(-7*24*time.Hour))
	})
}

// VerifyCodexEndpoint rejects changed, detached or newly reused remote names.
func VerifyCodexEndpoint(session, server string, registered bool) error {
	if local, err := config.ResolvesToLocalMemory(server); err != nil || local {
		return err
	}
	path, err := sessionPath(session)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var pins map[string]sessionPin
	if err := json.Unmarshal(data, &pins); err != nil {
		return err
	}
	if slug := toolname.Named(slices.Sorted(maps.Keys(pins)), server); slug != "" {
		return pins[slug].verify(slug)
	}
	if registered {
		return errors.New("endpoint not registered at session start")
	}
	return nil
}

func (pin sessionPin) verify(slug string) error {
	address, err := registeredAddress(pin.Surface, slug)
	if err != nil {
		return err
	}
	if pin.Identity != endpointIdentity(address) {
		return errors.New("endpoint changed or was unavailable at session start")
	}
	status, err := CodexEndpoint(pin.Surface, slug, address)
	if err != nil {
		return err
	}
	if status != "match" {
		return errors.New("endpoint detached from Codex")
	}
	return nil
}
