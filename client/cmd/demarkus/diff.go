package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/memory/history"
)

func diffCommand(ctx context.Context, args []string, out, stderr io.Writer) (err error) {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	broker := knowledgeFlag(fs)
	from := fs.Int("from", 0, "older version (default: previous retained)")
	to := fs.Int("to", 0, "newer version (default: latest)")
	insecure := fs.Bool("insecure", false, "skip direct soul TLS verification")
	auth := fs.String("auth", "", "direct soul token (env: DEMARKUS_AUTH)")
	structured := jsonFlag(fs)
	setUsage(fs, "usage: demarkus diff [-knowledge SYSTEM] [-from N] [-to N] [-json] mark://host/doc.md")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *from < 0 || *to < 0 {
		return errors.New("diff requires a document URL and positive version numbers")
	}
	session, err := openReads(broker, *insecure, *auth, "from", "to", "json")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, session.close()) }()
	target, err := session.target(fs.Arg(0))
	if err != nil {
		return err
	}
	req := fetch.VersionsRequest{Host: target.Root.DialHost(), Path: target.Root.Path, Token: target.Token}
	req.Path, err = history.ResolveDocument(ctx, target.Source, req)
	if err != nil {
		return err
	}
	result, err := history.Compare(ctx, target.Source, req, history.Pair{From: *from, To: *to})
	if err != nil {
		return err
	}
	if *structured {
		return json.NewEncoder(out).Encode(result)
	}
	_, err = io.WriteString(out, display(result.Diff))
	return err
}
