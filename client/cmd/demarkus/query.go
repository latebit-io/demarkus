package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"github.com/latebit-io/demarkus/client/memory/query"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
)

func parseBound(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if date, err := time.Parse(time.DateOnly, raw); err == nil {
		return date, nil
	}
	stamp, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("expected UTC date or RFC3339 time, got %q", raw)
	}
	return stamp, nil
}

func window(since, until string) (query.Window, error) {
	start, err := parseBound(since)
	if err != nil {
		return query.Window{}, err
	}
	end, err := parseBound(until)
	if err != nil {
		return query.Window{}, err
	}
	if !end.IsZero() && !start.Before(end) {
		return query.Window{}, errors.New("-since must precede -until")
	}
	return query.Window{Since: start, Until: end}, nil
}

func queryCommand(ctx context.Context, args []string, out, stderr io.Writer) (err error) {
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	fs.SetOutput(stderr)
	setUsage(fs, "usage: demarkus query [options] mark://host/directory/|mark://host/doc.md", "       demarkus query -knowledge SYSTEM [options] -all", "Stream metadata as JSON Lines. A trailing slash selects a recursive listing. No bodies are printed.")
	var opts query.Options
	broker := knowledgeFlag(fs)
	all := fs.Bool("all", false, "query every readable world in the selected Knowledge system")
	insecure := fs.Bool("insecure", false, "skip TLS verification for a direct soul")
	auth := fs.String("auth", "", "direct soul token (env: DEMARKUS_AUTH)")
	fs.BoolVar(&opts.History, "history", false, "emit each retained revision, oldest first per document")
	fs.BoolVar(&opts.IncludeArchived, "include-archived", false, "also include archived documents")
	linkRows := fs.Bool("links", false, "emit one row per link, or each addition and removal with -history")
	since := fs.String("since", "", "inclusive modification date (UTC) or RFC3339 time")
	until := fs.String("until", "", "exclusive modification date (UTC) or RFC3339 time")
	format := fs.String("format", "jsonl", "jsonl, json, tsv or urls")
	fs.Func("where", "metadata key=value, tag=value, topic=value or status=value (repeat for AND)", func(arg string) error {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || !protocol.IsValidMetaKey(strings.TrimPrefix(key, "meta.")) {
			return errors.New("expected key=value")
		}
		opts.Where = append(opts.Where, query.Filter{Key: key, Value: value})
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *all && (!broker.selected || fs.NArg() != 0) {
		return errors.New("-all needs -knowledge and no URL")
	}
	if !*all && fs.NArg() != 1 {
		return errors.New("specify one mark:// URL or use -knowledge SYSTEM -all")
	}
	opts.Window, err = window(*since, *until)
	if err != nil {
		return err
	}
	writer := rowWriter{out: out, format: *format, links: *linkRows}
	if err := writer.validate(); err != nil {
		return err
	}
	session, err := openReads(broker, *insecure, *auth, "all", "links", "history", "include-archived", "where", "since", "until", "format")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, session.close()) }()
	roots := fs.Args()
	if *all {
		roots, err = session.worlds(ctx)
		if err != nil {
			return err
		}
	}
	for _, raw := range roots {
		target, err := session.target(raw)
		if err != nil {
			return err
		}
		if err := opts.Scan(ctx, target, writer.visit); err != nil {
			return err
		}
	}
	return writer.finish()
}

type reads struct {
	profile *browserProfile
	client  *fetch.Client
	auth    string
}

func openReads(k *knowledgeOption, insecure bool, auth string, allowed ...string) (*reads, error) {
	s := &reads{auth: auth}
	if !k.selected {
		s.client = fetch.NewClient(fetch.Options{Insecure: insecure})
		return s, nil
	}
	p, err := k.profile(allowed...)
	if err != nil {
		return nil, err
	}
	s.profile = p
	return s, nil
}

func (s *reads) close() error {
	if s.client != nil {
		s.client.Close()
		return nil
	}
	return s.profile.close()
}

func (s *reads) worlds(ctx context.Context) ([]string, error) {
	result, err := s.profile.reader.Page(ctx, knowledge.Request{Action: "worlds", LoginID: s.profile.loginID})
	if err != nil {
		return nil, err
	}
	resp := result.Response
	if err := knowledge.ResponseError(resp); err != nil {
		return nil, err
	}
	worlds, err := knowledge.Worlds(resp.Body, resp.Metadata["count"])
	if err != nil {
		return nil, err
	}
	roots := make([]string, len(worlds))
	for i, w := range worlds {
		roots[i] = w.URL
	}
	return roots, nil
}

func (s *reads) target(raw string) (query.Target, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return query.Target{}, errors.New("expected mark://host/path without credentials, query or fragment")
	}
	if s.profile != nil {
		raw, err = knowledge.NormalizeURL(raw)
		if err != nil {
			return query.Target{}, err
		}
	}
	root, err := links.ParseMark(raw)
	if err != nil {
		return query.Target{}, err
	}
	if s.profile != nil {
		return query.Target{Root: root, Source: knowledge.Source{Browser: s.profile.reader, World: root.Hostname(), LoginID: s.profile.loginID}}, nil
	}
	host := root.DialHost()
	token := tokens.Resolve(tokens.Credential{Origin: host, Explicit: s.auth}, host, tokens.LoadDefault())
	return query.Target{Root: root, Source: s.client, Token: token}, nil
}

type rowWriter struct {
	out            io.Writer
	format         string
	started, links bool
	unknown        int
}

func (w *rowWriter) validate() error {
	switch w.format {
	case "jsonl", "json", "tsv":
	case "urls":
		if w.links {
			return errors.New("use -format tsv or JSON for link changes")
		}
	default:
		return fmt.Errorf("unknown format %q", w.format)
	}
	return nil
}

func (w *rowWriter) visit(r *query.Row) error {
	if !w.links {
		if w.format == "urls" {
			raw := r.URL
			if r.Changes != nil || (r.Archived && !r.Pinned) {
				raw = protocol.VersionPath(raw, r.Version)
			}
			_, err := fmt.Fprintln(w.out, raw)
			return err
		}
		var cells []string
		if w.format == "tsv" {
			cells = []string{r.World, r.Path, r.URL, strconv.Itoa(r.Version), r.Modified.Format(time.RFC3339), r.Day,
				r.User, r.Agent, r.Status, r.Title, strings.Join(r.Tags, ","), strings.Join(r.Topics, ","), strconv.FormatBool(r.Archived)}
		}
		return w.write(r, cells)
	}
	if r.Changes == nil {
		return w.edges(r, r.Links, "present")
	}
	if !r.Changes.Known {
		w.unknown++
		return nil
	}
	if err := w.edges(r, r.Changes.Added, "added"); err != nil {
		return err
	}
	return w.edges(r, r.Changes.Removed, "removed")
}

type edgeRow struct {
	World string `json:"world"`
	From  string `json:"from"`
	query.Link
	Change   string    `json:"change"`
	Version  int       `json:"version"`
	Modified time.Time `json:"modified"`
	Day      string    `json:"day"`
	User     string    `json:"user"`
	Agent    string    `json:"agent"`
}

func (w *rowWriter) edges(r *query.Row, ls []query.Link, change string) error {
	for _, l := range ls {
		e := edgeRow{r.World, r.URL, l, change, r.Version, r.Modified, r.Day, r.User, r.Agent}
		var cells []string
		if w.format == "tsv" {
			cells = []string{r.World, r.URL, l.To, l.Rel, change, strconv.Itoa(r.Version), r.Modified.Format(time.RFC3339), r.Day, r.User, r.Agent}
		}
		if err := w.write(&e, cells); err != nil {
			return err
		}
	}
	return nil
}

func (w *rowWriter) begin() error {
	if w.started {
		return nil
	}
	w.started = true
	var prefix string
	switch w.format {
	case "json":
		prefix = "["
	case "tsv":
		prefix = "world\tpath\turl\tversion\tmodified\tday\tuser\tagent\tstatus\ttitle\ttags\ttopics\tarchived\n"
		if w.links {
			prefix = "world\tfrom\tto\trel\tchange\tversion\tmodified\tday\tuser\tagent\n"
		}
	default:
		return nil
	}
	_, err := io.WriteString(w.out, prefix)
	return err
}

func (w *rowWriter) write(value any, cells []string) error {
	if w.format == "json" && w.started {
		if _, err := io.WriteString(w.out, ","); err != nil {
			return err
		}
	}
	if err := w.begin(); err != nil {
		return err
	}
	if w.format == "tsv" {
		for i, cell := range cells {
			cells[i] = tsvEscape.Replace(hiddentext.Reveal(cell))
		}
		_, err := fmt.Fprintln(w.out, strings.Join(cells, "\t"))
		return err
	}
	return json.NewEncoder(w.out).Encode(value)
}

var tsvEscape = strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\t", "\\t", "\r", "\\r")

func (w *rowWriter) finish() error {
	if err := w.begin(); err != nil {
		return err
	}
	if w.format == "json" {
		if _, err := fmt.Fprintln(w.out, "]"); err != nil {
			return err
		}
	}
	if w.unknown > 0 {
		return fmt.Errorf("link changes unavailable for %d revisions without a retained predecessor", w.unknown)
	}
	return nil
}

func setUsage(fs *flag.FlagSet, lines ...string) {
	fs.Usage = func() {
		if _, err := fmt.Fprintln(fs.Output(), strings.Join(lines, "\n")); err != nil {
			log.Printf("write usage: %v", err)
		}
		fs.PrintDefaults()
	}
}
