package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
)

const maxSessionBytes = 1 << 20

type savedTabs struct {
	URLs   []string `json:"tabs"`
	Active int      `json:"active"`
	Recent []string `json:"recent"`
}

func tabsPath(system knowledge.Browser, login string) (string, error) {
	location := bookmarks.DefaultPath()
	if system != nil {
		files, err := knowledge.Files(system.Origin(), login)
		if err != nil {
			return "", err
		}
		location = files.Bookmarks
	}
	if location == "" {
		return "", errors.New("cannot locate home directory")
	}
	return filepath.Join(filepath.Dir(location), "tabs.json"), nil
}

func sessionAddress(system knowledge.Browser, raw string) (string, error) {
	if raw == "worlds" && system != nil {
		return raw, nil
	}
	if system != nil {
		if _, err := knowledge.NormalizeURL(raw); err != nil {
			return "", err
		}
	}
	address := saveAddress(raw)
	if address == "" {
		return "", errors.New("invalid saved document address")
	}
	return address, nil
}

func (m model) snapshot() (savedTabs, error) {
	s := savedTabs{Recent: m.recent}
	for i := range max(1, len(m.tabs)) {
		var tab browserTab
		if i == m.activeTab {
			tab = m.currentTab()
		} else {
			tab = m.tabs[i]
		}
		raw := tab.address()
		if raw == "" || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, listPrefix) {
			continue
		}
		raw, err := sessionAddress(m.system, raw)
		if err != nil {
			return savedTabs{}, fmt.Errorf("tab %d: %w", i+1, err)
		}
		if i == m.activeTab {
			s.Active = len(s.URLs)
		}
		s.URLs = append(s.URLs, raw)
	}
	if len(s.URLs) == 0 {
		return savedTabs{}, errors.New("open a document first")
	}
	return s, s.validate(m.system)
}

func saveDiagnostic(err error) string {
	var move *os.LinkError
	var file *os.PathError
	switch {
	case errors.As(err, &move):
		return fmt.Sprintf("%v · %s", move.Err, move.New)
	case errors.As(err, &file):
		return fmt.Sprintf("%v · %s", file.Err, file.Path)
	default:
		return err.Error()
	}
}

func (m model) saveSession() (err error) {
	s, err := m.snapshot()
	if err != nil {
		return err
	}
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if len(body) > maxSessionBytes {
		return errors.New("saved tabs file too large")
	}
	location, err := tabsPath(m.system, m.loginID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(location), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(location), ".tabs-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	_, err = f.Write(body)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), location)
}

func loadTabs(system knowledge.Browser, login string) (s savedTabs, err error) {
	location, err := tabsPath(system, login)
	if err != nil {
		return s, err
	}
	f, err := os.Open(location)
	if err != nil {
		return s, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	body, err := io.ReadAll(io.LimitReader(f, maxSessionBytes+1))
	if err != nil {
		return s, err
	}
	if len(body) > maxSessionBytes {
		return s, errors.New("saved tabs file too large")
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return s, fmt.Errorf("read saved tabs: %w", err)
	}
	return s, s.validate(system)
}

func (s savedTabs) validate(system knowledge.Browser) error {
	if len(s.URLs) > maxTabs || s.Active < 0 || s.Active >= len(s.URLs) || len(s.Recent) > maxRecent {
		return errors.New("invalid saved tab count or selection")
	}
	for _, group := range [][]string{s.URLs, s.Recent} {
		for _, raw := range group {
			address, err := sessionAddress(system, raw)
			if err != nil {
				return err
			}
			if address != raw || strings.ContainsAny(raw, "?#") {
				return errors.New("invalid saved document address")
			}
		}
	}
	return nil
}

func (m *model) restoreTabs(s savedTabs) {
	m.recent = s.Recent
	m.tabs = make([]browserTab, len(s.URLs))
	m.activeTab = s.Active
	for i, raw := range s.URLs {
		if i != s.Active {
			m.tabs[i].pending = pageRequest{address: raw}
		}
	}
}
