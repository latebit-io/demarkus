package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/listing"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/history"
	"github.com/latebit-io/demarkus/protocol"
)

func jsonFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("json", false, "write structured JSON to stdout")
}

type readOutput struct{ verbose, structured bool }

func (o readOutput) write(r fetch.Result, action, raw string) {
	if !o.structured {
		printResult(r, o.verbose)
		return
	}
	if err := encodeRead(os.Stdout, action, raw, r.Response); err != nil {
		fatalRequest(err)
	}
}

func encodeRead(out io.Writer, action, raw string, resp protocol.Response) error {
	data := map[string]any{"status": resp.Status, "metadata": resp.Metadata, "body": resp.Body}
	if !utf8.ValidString(resp.Body) {
		delete(data, "body")
		data["body_base64"] = []byte(resp.Body)
	}
	if resp.Status != protocol.StatusOK && (action != "search" || resp.Status != "partial") {
		return errors.Join(json.NewEncoder(out).Encode(data), knowledge.ResponseError(resp))
	}
	var err error
	switch action {
	case "worlds":
		data["worlds"], err = knowledge.Worlds(resp.Body, resp.Metadata["count"])
	case "search":
		data["matches"], err = knowledge.Matches("", resp)
	case "lookup":
		data["matches"], err = knowledge.Matches(raw, resp)
	case "versions", "list":
		var u *url.URL
		u, err = url.Parse(raw)
		if err != nil {
			return err
		}
		if u.Path == "" {
			u.Path = "/"
		}
		if action == "versions" {
			data["versions"], err = history.Parse(u.Path, resp)
		} else {
			data["entries"], err = jsonEntries(u, resp)
		}
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(data)
}

type entryJSON struct {
	URL       string `json:"url"`
	Name      string `json:"name"`
	Directory bool   `json:"directory"`
}

func jsonEntries(u *url.URL, resp protocol.Response) ([]entryJSON, error) {
	page, err := listing.ParsePage(u.Path, resp, "")
	if err != nil {
		return nil, err
	}
	if len(page.Invalid) > 0 {
		return nil, fmt.Errorf("invalid listing entry %q", page.Invalid[0])
	}
	out := make([]entryJSON, 0, len(page.Entries))
	for _, e := range page.Entries {
		dest := url.URL{Scheme: "mark", Host: u.Host, Path: e.Path}
		if e.IsDir {
			dest.Path += "/"
		}
		out = append(out, entryJSON{dest.String(), e.Name, e.IsDir})
	}
	return out, nil
}

func graphJSON(out io.Writer, g *graph.Graph) error {
	nodes := make([]map[string]any, 0, g.NodeCount())
	for _, n := range g.AllNodes() {
		nodes = append(nodes, map[string]any{"url": n.URL, "title": n.Title, "status": n.Status, "depth": n.Depth, "error": n.Error, "incomplete": n.Incomplete})
	}
	edges := make([]map[string]any, 0, g.EdgeCount())
	for _, e := range g.GetEdges() {
		edges = append(edges, map[string]any{"from": e.From, "to": e.To, "rel": e.Rel, "count": e.Count, "label": e.Label, "anchor": e.Anchor})
	}
	return json.NewEncoder(out).Encode(map[string]any{"root": g.Outcome.StartURL, "complete": g.Outcome.Complete, "reasons": g.Outcome.Reasons, "nodes": nodes, "edges": edges})
}

func actionName(verb, raw string) string {
	if raw == "" {
		return "worlds"
	}
	return strings.ToLower(verb)
}

func bookmarksJSON(out io.Writer, bs *bookmarks.Store) error {
	list := bs.List()
	rows := make([]map[string]string, 0, len(list))
	for _, b := range list {
		rows = append(rows, map[string]string{"url": b.URL, "title": b.Title, "date": b.Date})
	}
	return json.NewEncoder(out).Encode(rows)
}
