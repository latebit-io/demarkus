package knowledge

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/lookuptable"
)

// SystemEnv selects a gateway for the current shell.
const SystemEnv = "DEMARKUS_KNOWLEDGE_SYSTEM"

// World is one readable world in the selected gateway.
type World struct {
	Name     string `json:"world"`
	URL      string `json:"url"`
	Writable bool   `json:"writable"`
}

// Worlds decodes the broker's table without exposing internal addresses.
func Worlds(body, count string) ([]World, error) {
	worlds := []World{}
	seen := map[string]bool{}
	for line := range strings.Lines(body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || len(cells) != 4 || (cells[3] != "yes" && cells[3] != "no") {
			continue
		}
		name := strings.ToLower(cells[0])
		if name == "" || seen[name] || strings.ContainsAny(name, " /?#@:<>()[]\\%\t") {
			return nil, errors.New("invalid or duplicate Knowledge world name")
		}
		raw, err := NormalizeURL("mark://" + name + "/")
		if err != nil {
			return nil, err
		}
		seen[name] = true
		worlds = append(worlds, World{Name: strings.Clone(name), URL: raw, Writable: cells[3] == "yes"})
	}
	if strconv.Itoa(len(worlds)) != count {
		return nil, errors.New("unexpected Knowledge worlds table")
	}
	return worlds, nil
}

// Source adapts one world to the read-only store interface.
type Source struct {
	Browser        Browser
	World, LoginID string
}

func (s Source) read(ctx context.Context, path string, r Request) (fetch.Result, error) {
	if s.LoginID == "" {
		return fetch.Result{}, ErrLoginChanged
	}
	r.Target = (&url.URL{Scheme: "mark", Host: s.World, Path: path}).String()
	r.LoginID = s.LoginID
	return s.Browser.Page(ctx, r)
}

// Fetch returns a document through this login.
func (s Source) Fetch(ctx context.Context, r fetch.FetchRequest) (fetch.Result, error) {
	return s.read(ctx, r.Path, Request{Action: "fetch"})
}

// List returns one directory page.
func (s Source) List(ctx context.Context, r fetch.ListRequest) (fetch.Result, error) {
	return s.read(ctx, r.Path, Request{Action: "list", Cursor: r.Cursor, IncludeArchived: r.IncludeArchived, Limit: r.PageSize})
}

// Versions returns the stored history.
func (s Source) Versions(ctx context.Context, r fetch.VersionsRequest) (fetch.Result, error) {
	return s.read(ctx, r.Path, Request{Action: "versions"})
}
