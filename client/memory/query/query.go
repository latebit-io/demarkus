package query

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	pathpkg "path"
	"slices"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/listwalk"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/history"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/links"
)

// Source reads the stored history, never the navigation graph.
type Source interface {
	listwalk.Lister
	Fetch(context.Context, fetch.FetchRequest) (fetch.Result, error)
	Versions(context.Context, fetch.VersionsRequest) (fetch.Result, error)
}

// Window is inclusive at Since and exclusive at Until.
type Window struct {
	Since, Until time.Time
}

// Contains tests a recorded timestamp against the requested window.
func (w Window) Contains(at time.Time) bool {
	return !at.Before(w.Since) && (w.Until.IsZero() || at.Before(w.Until))
}

// Filter matches a metadata value or a tag.
type Filter struct{ Key, Value string }

// Options selects which stored revisions to emit.
type Options struct {
	Window
	History, IncludeArchived bool
	Where                    []Filter
}

// Row is one stored document revision, without its body.
type Row struct {
	World string `json:"world"`
	Path  string `json:"path"`
	URL   string `json:"url"`
	history.Revision
	Day      string            `json:"day"`
	User     string            `json:"user"`
	Agent    string            `json:"agent"`
	Title    string            `json:"title"`
	Status   string            `json:"status"`
	Tags     []string          `json:"tags"`
	Topics   []string          `json:"topics"`
	Archived bool              `json:"archived"`
	Pinned   bool              `json:"-"`
	Metadata map[string]string `json:"metadata"`
	Links    []Link            `json:"links"`
	Changes  *Changes          `json:"changes,omitempty"`
}

// Link uses the same identity as a document graph edge.
type Link struct {
	To  string `json:"to"`
	Rel string `json:"rel"`
}

// Changes compares adjacent stored revisions, including the initial publication.
type Changes struct {
	Added   []Link `json:"added"`
	Removed []Link `json:"removed"`
	Known   bool   `json:"known"`
}

func edges(raw string, resp protocol.Response) ([]Link, error) {
	result := graph.FetchResult{Body: resp.Body, Metadata: resp.Metadata}
	doc, err := result.Resolve(raw)
	if err != nil {
		return nil, err
	}
	extracted := doc.Edges()
	seen := make(map[Link]bool, len(extracted.Edges))
	out := make([]Link, 0, len(extracted.Edges))
	for i := range extracted.Edges {
		e := &extracted.Edges[i]
		l := Link{To: e.To, Rel: e.Rel}
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b Link) int {
		if v := strings.Compare(a.To, b.To); v != 0 {
			return v
		}
		return strings.Compare(a.Rel, b.Rel)
	})
	return out, nil
}

func difference(a, b []Link) []Link {
	exclude := make(map[Link]bool, len(b))
	for _, link := range b {
		exclude[link] = true
	}
	out := []Link{}
	for _, link := range a {
		if !exclude[link] {
			out = append(out, link)
		}
	}
	return out
}

func topics(tags []string) []string {
	out := []string{}
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if axis, value, ok := strings.Cut(tag, ":"); ok {
			if axis != "topic" {
				continue
			}
			tag = strings.TrimSpace(value)
		}
		if tag != "" {
			out = append(out, tag)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (r *Row) matches(filters []Filter) bool {
	for _, f := range filters {
		switch f.Key {
		case "status":
			if !strings.EqualFold(r.Status, f.Value) {
				return false
			}
		case "tag", "tags":
			if !slices.ContainsFunc(r.Tags, func(tag string) bool { return strings.EqualFold(tag, f.Value) }) {
				return false
			}
		case "topic":
			if !slices.Contains(r.Topics, strings.ToLower(f.Value)) {
				return false
			}
		default:
			key := strings.TrimPrefix(f.Key, "meta.")
			if v, ok := r.Metadata[key]; !ok || v != f.Value {
				return false
			}
		}
	}
	return true
}

type walk struct {
	Options
	source             Source
	host, token, world string
	visit              func(*Row) error
}

// Target binds an address to its transport and credential.
type Target struct {
	Root   links.Target
	Source Source
	Token  string
}

// Scan visits a document or every file under a directory.
func (o *Options) Scan(ctx context.Context, t Target, visit func(*Row) error) error {
	src, root, token := t.Source, t.Root, t.Token
	w := walk{Options: *o, source: src, host: root.DialHost(), token: token, world: strings.TrimPrefix(root.AuthorityURL(), "mark://"), visit: visit}
	document := func(path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.document(ctx, path); err != nil {
			return fmt.Errorf("query %s%s: %w", root.AuthorityURL(), path, err)
		}
		return nil
	}
	scope, err := links.ScopePath(root.Path)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(scope, "/") {
		doc, err := history.ResolveDocument(ctx, src, fetch.VersionsRequest{Host: w.host, Path: scope, Token: token})
		if err != nil {
			return err
		}
		return document(doc)
	}
	walker := listwalk.Walker{Client: src, Host: w.host, Token: token, IncludeArchived: o.IncludeArchived, SkipGraphData: true}
	if err := walker.Walk(ctx, scope, document); err != nil {
		return fmt.Errorf("%s: %w", root.AuthorityURL(), err)
	}
	return nil
}

func (w *walk) get(ctx context.Context, path string) (protocol.Response, error) {
	res, err := w.source.Fetch(ctx, fetch.FetchRequest{Host: w.host, Path: path, Token: w.token})
	if err != nil {
		return protocol.Response{}, err
	}
	if res.Binary() {
		res.Response.Body = ""
	}
	return res.Response, nil
}

func (w *walk) archiveState(ctx context.Context, path, base string, head protocol.Response) (bool, error) {
	if base != path && head.Status == protocol.StatusOK {
		if w.History {
			return false, fmt.Errorf("use %s to query the complete document history", base)
		}
		current, err := w.get(ctx, base)
		if err != nil {
			return false, err
		}
		head = current
	}
	if head.Status == protocol.StatusArchived && w.IncludeArchived {
		return true, nil
	}
	if head.Status != protocol.StatusOK {
		return false, fmt.Errorf("fetch: %s", head.Refusal())
	}
	return false, nil
}

func (w *walk) document(ctx context.Context, path string) error {
	head, err := w.get(ctx, path)
	if err != nil {
		return err
	}
	base := links.DocumentPath(path, head.Metadata)
	archived, err := w.archiveState(ctx, path, base, head)
	if err != nil {
		return err
	}
	revisions, err := w.revisions(ctx, path, head, head.Status == protocol.StatusArchived)
	if err != nil {
		return err
	}
	raw := (&url.URL{Scheme: "mark", Host: w.world, Path: path}).String()
	fallbackTitle := pathpkg.Base(base)
	var previous []Link
	priorVersion := 0
	for i, rev := range slices.Backward(revisions) {
		if err := ctx.Err(); err != nil {
			return err
		}
		emit := w.Contains(rev.Modified)
		if !emit && (i == 0 || !w.Contains(revisions[i-1].Modified) || revisions[i-1].Version != rev.Version+1) {
			continue
		}
		resp, fetchedURL := head, raw
		if i != 0 || head.Status == protocol.StatusArchived {
			resp, err = w.revision(ctx, path, rev)
			if err != nil {
				return err
			}
			if resp.Metadata["current-version"] != "" {
				fetchedURL = protocol.VersionPath(raw, rev.Version)
			}
		}
		current, err := edges(fetchedURL, resp)
		if err != nil {
			return err
		}
		if emit {
			row := Row{World: w.world, Path: path, URL: raw, Archived: archived, Pinned: base != path, Links: current, Revision: rev}
			row.populate(resp, fallbackTitle)
			if row.matches(w.Where) {
				if w.History {
					row.Changes = &Changes{Known: rev.Version == priorVersion+1}
					if row.Changes.Known {
						row.Changes.Added = difference(current, previous)
						row.Changes.Removed = difference(previous, current)
					}
				}
				if err := w.visit(&row); err != nil {
					return err
				}
			}
		}
		previous, priorVersion = current, rev.Version
	}
	return nil
}

func (w *walk) revision(ctx context.Context, path string, rev history.Revision) (protocol.Response, error) {
	resp, err := w.get(ctx, protocol.VersionPath(path, rev.Version))
	if err != nil {
		return protocol.Response{}, err
	}
	if resp.Status != protocol.StatusOK {
		return protocol.Response{}, fmt.Errorf("v%d: %s", rev.Version, resp.Refusal())
	}
	stamp, err := history.Stamp(resp)
	if err != nil || stamp.Version != rev.Version || !stamp.Modified.Equal(rev.Modified) {
		return protocol.Response{}, fmt.Errorf("mismatched revision for v%d", rev.Version)
	}
	return resp, nil
}

func (r *Row) populate(resp protocol.Response, fallbackTitle string) {
	r.Modified = r.Modified.UTC()
	tags := protocol.SplitTags(resp.Metadata["tags"])
	if tags == nil {
		tags = []string{}
	}
	status, _ := protocol.StatusOf(tags)
	title := strings.TrimSpace(resp.Metadata["title"])
	if title == "" {
		title = links.ExtractTitle(resp.Body)
	}
	if title == "" {
		title = fallbackTitle
	}
	r.Day = r.Modified.Format(time.DateOnly)
	r.User, r.Agent = resp.Metadata[protocol.MetaUser], resp.Metadata[protocol.MetaAgent]
	r.Title, r.Status, r.Tags, r.Topics = title, status, tags, topics(tags)
	r.Metadata = resp.Metadata
}

func (w *walk) revisions(ctx context.Context, path string, head protocol.Response, archived bool) ([]history.Revision, error) {
	var stamp history.Revision
	if !archived {
		var err error
		stamp, err = history.Stamp(head)
		if err != nil {
			return nil, err
		}
		if !w.History || stamp.Version == 1 {
			return []history.Revision{stamp}, nil
		}
	}
	result, err := w.source.Versions(ctx, fetch.VersionsRequest{Host: w.host, Path: path, Token: w.token})
	if err != nil {
		return nil, err
	}
	all, err := history.Parse(path, result.Response)
	if err != nil {
		return nil, err
	}
	if !archived && (all[0].Version != stamp.Version || !all[0].Modified.Equal(stamp.Modified)) {
		return nil, errors.New("document changed during query, retry")
	}
	if !w.History {
		return all[:1], nil
	}
	return all, nil
}
