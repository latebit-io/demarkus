package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/cache"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"github.com/latebit-io/demarkus/client/links"
)

type destination struct {
	label, address, system   string
	tokenFile                string
	local, insecure, restore bool
}

type soulAccess struct {
	token    string
	insecure bool
}

type soulAccounts map[string]soulAccess

func (accounts soulAccounts) options(insecure bool) fetch.Options {
	opts := fetch.Options{Cache: cache.New(cache.DefaultDir()), Insecure: insecure, Endpoints: make(map[string]fetch.Endpoint)}
	for host, account := range accounts {
		if account.insecure {
			opts.Endpoints[host] = fetch.Endpoint{Insecure: true}
		}
	}
	return opts
}

func (d destination) accounts(tabs []string) (soulAccounts, error) {
	accounts := soulAccounts{}
	selected := []destination{d}
	if d.restore {
		list, err := configuredSouls()
		if err != nil {
			return nil, err
		}
		selected = nil
		for _, candidate := range list {
			host := originHost(candidate.address)
			if slices.ContainsFunc(tabs, func(raw string) bool { return originHost(raw) == host }) {
				selected = append(selected, candidate)
			}
		}
	}
	for _, item := range selected {
		host := originHost(item.address)
		if _, ok := accounts[host]; ok {
			return nil, fmt.Errorf("multiple Soul configurations for %s", host)
		}
		token, err := item.token()
		if err != nil {
			return nil, err
		}
		if token != "" || item.insecure {
			accounts[host] = soulAccess{token: token, insecure: item.insecure}
		}
	}
	return accounts, nil
}

func (d destination) token() (string, error) {
	if d.tokenFile == "" || d.tokenFile == "-" {
		return "", nil
	}
	if !filepath.IsAbs(d.tokenFile) {
		return "", errors.New("invalid Soul token path")
	}
	info, err := os.Lstat(d.tokenFile)
	if d.local && errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<16 {
		return "", errors.New("expected a regular Soul token file")
	}
	raw, err := os.ReadFile(d.tokenFile)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, "\n\r") {
		return "", errors.New("invalid Soul token file")
	}
	return token, nil
}

func configLines(dir, name string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []string
	for line := range strings.Lines(string(data)) {
		row := strings.TrimSpace(line)
		if row != "" && !strings.HasPrefix(row, "#") {
			records = append(records, row)
		}
	}
	return records, nil
}

func localSoul(dir string) (destination, error) {
	lines, err := configLines(dir, "plugin-memory.conf")
	if err != nil || len(lines) == 0 {
		return destination{}, err
	}
	for _, line := range lines {
		if raw, ok := strings.CutPrefix(line, "PORT="); ok {
			port, err := strconv.ParseUint(strings.Trim(strings.TrimSpace(raw), "'\""), 10, 16)
			if err != nil || port == 0 {
				break
			}
			return destination{label: "Local Soul", address: fmt.Sprintf("mark://localhost:%d/", port),
				local: true, insecure: true, tokenFile: filepath.Join(dir, "plugin-memory.token")}, nil
		}
	}
	return destination{}, errors.New("invalid port in plugin-memory.conf")
}

func joinedSouls(dir string) ([]destination, error) {
	rows, err := configLines(dir, "souls")
	if err != nil {
		return nil, err
	}
	var list []destination
	var problems error
	for _, line := range rows {
		fields := strings.Split(line, "\t")
		if len(fields) >= 2 && (strings.HasPrefix(fields[1], "https://") || strings.HasPrefix(fields[1], "http://")) {
			continue
		}
		if len(fields) < 2 || len(fields) > 4 || fields[0] == "" {
			problems = errors.Join(problems, errors.New("invalid joined Soul entry"))
			continue
		}
		u, err := knowledge.DirectURL(fields[1])
		if err != nil || u.Fragment != "" || u.Path != "/" || (len(fields) > 2 && fields[2] != "0" && fields[2] != "1") {
			problems = errors.Join(problems, fmt.Errorf("invalid joined Soul %q", fields[0]))
			continue
		}
		d := destination{label: "Soul · " + fields[0], address: u.String(), insecure: len(fields) > 2 && fields[2] == "1"}
		if len(fields) == 4 {
			d.tokenFile = fields[3]
		}
		list = append(list, d)
	}
	return list, problems
}

func configuredSouls() ([]destination, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, ".demarkus")
	var list []destination
	local, localErr := localSoul(dir)
	if local.local {
		list = append(list, local)
	}
	joined, joinErr := joinedSouls(dir)
	list = append(list, joined...)
	return list, errors.Join(localErr, joinErr)
}

func homeSources() ([]destination, error) {
	list, soulErr := configuredSouls()
	known := map[string]destination{}
	for _, d := range list {
		known[originHost(d.address)] = d
	}
	store, tokenErr := tokens.Load(tokens.DefaultPath())
	if store != nil {
		for _, host := range store.Hosts() {
			raw := links.AuthorityURL(host) + "/"
			if _, found := known[originHost(raw)]; !found && saveAddress(raw) != "" {
				list = append(list, destination{label: "Soul", address: raw})
			}
		}
	}
	systems, systemsErr := knowledge.Systems()
	for _, name := range slices.Sorted(maps.Keys(systems)) {
		list = append(list, destination{label: "Knowledge · " + name, system: systems[name].Origin()})
	}
	saved, restoreErr := loadTabs(nil, "")
	if restoreErr == nil {
		list = append(list, destination{label: "Restore saved Soul tabs", restore: true})
	} else {
		saved = savedTabs{}
		if errors.Is(restoreErr, os.ErrNotExist) {
			restoreErr = nil
		}
	}
	docs, bookmarkErr := bookmarks.Load(bookmarks.DefaultPath())
	if docs != nil {
		for _, b := range docs.List() {
			list = appendDocument(list, known, "★ "+b.Title, b.URL)
		}
	}
	for _, raw := range saved.Recent {
		list = appendDocument(list, known, "Recent", raw)
	}
	return list, errors.Join(soulErr, tokenErr, systemsErr, restoreErr, bookmarkErr)
}

func appendDocument(list []destination, known map[string]destination, label, raw string) []destination {
	if saveAddress(raw) == "" {
		return list
	}
	d := known[originHost(raw)]
	d.address, d.label = raw, label
	return append(list, d)
}
