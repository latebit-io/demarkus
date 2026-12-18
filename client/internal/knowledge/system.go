// Package knowledge connects terminal clients to Knowledge gateways.
package knowledge

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// System identifies one HTTPS broker origin.
type System struct{ origin string }

// Origin returns the broker's HTTPS origin.
func (s System) Origin() string { return s.origin }

func parseOrigin(raw string) (System, error) {
	s, path, err := parseHTTPS(raw)
	if err != nil || (path != "" && path != "/" && strings.TrimSuffix(path, "/") != "/mcp") {
		return System{}, errors.New("expected a Knowledge HTTPS origin or /mcp endpoint")
	}
	return s, nil
}

func parseHTTPS(raw string) (System, string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return System{}, "", errors.New("invalid Knowledge HTTPS URL")
	}
	if strings.Contains(u.Hostname(), ":") && !strings.HasPrefix(u.Host, "[") {
		return System{}, "", errors.New("invalid Knowledge HTTPS URL")
	}
	port := u.Port()
	host := strings.TrimSuffix(strings.ToLower(u.Host), ":"+port)
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return System{}, "", errors.New("invalid Knowledge HTTPS port")
		}
		if n != 443 {
			host += ":" + strconv.FormatUint(n, 10)
		}
	}
	return System{origin: "https://" + host}, u.EscapedPath(), nil
}

func (s System) matchesEndpoint(raw, path string) bool {
	system, actual, err := parseHTTPS(raw)
	return err == nil && s == system && path == actual
}

// Resolve accepts a joined slug or explicit gateway.
func Resolve(raw string) (System, error) {
	if strings.Contains(raw, ":") {
		return parseOrigin(raw)
	}
	systems, err := registeredSystems(raw)
	if err != nil {
		return System{}, err
	}
	if s, ok := systems[raw]; ok {
		return s, nil
	}
	return System{}, fmt.Errorf("unknown Knowledge system %q (run demarkus knowledge systems or supply an HTTPS URL)", raw)
}

func records(home, name string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(home, ".demarkus", name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out, nil
}

// Systems lists joined systems with registered endpoints.
func Systems() (map[string]System, error) {
	return registeredSystems("")
}

func registeredSystems(only string) (map[string]System, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	names, err := records(home, "knowledge-systems")
	if err != nil {
		return nil, err
	}
	rows, err := records(home, "knowledge-urls")
	if err != nil {
		return nil, err
	}
	joined := make(map[string]bool, len(names))
	for _, name := range names {
		joined[name] = true
	}
	systems := make(map[string]System)
	seen := make(map[string]bool)
	var problems error
	for _, row := range rows {
		name, raw, ok := strings.Cut(row, "\t")
		if !joined[name] || (only != "" && only != name) {
			continue
		}
		duplicate := seen[name]
		seen[name] = true
		if !ok || duplicate {
			delete(systems, name)
			problems = errors.Join(problems, fmt.Errorf("invalid or duplicate knowledge-urls entry for %q", name))
			continue
		}
		s, err := parseOrigin(raw)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("knowledge-urls entry for %q: %w", name, err))
			continue
		}
		systems[strings.Clone(name)] = s
	}
	return systems, problems
}
