package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
)

const knowledgeUsage = `Usage
  demarkus knowledge systems
  demarkus knowledge login|logout|worlds SYSTEM
  demarkus knowledge search [-limit N] [-scope /dir/] [-filter K=V] [-match catalog|body] SYSTEM "query"
  demarkus knowledge list [-cursor CURSOR] SYSTEM mark://world/dir/
  demarkus knowledge fetch SYSTEM mark://world/doc.md[#section]
  demarkus knowledge versions SYSTEM mark://world/doc.md

SYSTEM is a joined slug or HTTPS broker URL. Login uses a browser code.
Logout forgets the local session. Search spans readable worlds.
`

func knowledgeCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage error\n%s", knowledgeUsage)
	}
	switch args[0] {
	case "help", "-h", "--help":
		_, err := io.WriteString(out, knowledgeUsage)
		return err
	case "systems":
		if len(args) != 1 {
			return fmt.Errorf("usage error\n%s", knowledgeUsage)
		}
		systems, err := knowledge.Systems()
		if err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(systems)) {
			if _, err := fmt.Fprintf(out, "%s\t%s\n", hiddentext.Reveal(name), systems[name].Origin()); err != nil {
				return err
			}
		}
		return nil
	}
	r := knowledge.Request{Action: args[0]}
	fs := flag.NewFlagSet("knowledge "+r.Action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	count := 2
	switch r.Action {
	case "login", "logout", "worlds":
		count = 1
	case "search":
		fs.IntVar(&r.Limit, "limit", 10, "results")
		fs.StringVar(&r.Match, "match", "", "match mode")
		fs.StringVar(&r.Scope, "scope", "/", "directory")
		fs.StringVar(&r.Filter, "filter", "", "metadata filter")
	case "list":
		fs.StringVar(&r.Cursor, "cursor", "", "continuation cursor")
	case "fetch", "versions":
	default:
		return fmt.Errorf("usage error\n%s", knowledgeUsage)
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, writeErr := io.WriteString(out, knowledgeUsage)
			return writeErr
		}
		return err
	}
	if r.Action == "search" && r.Limit < 1 {
		return errors.New("search limit must be between 1 and 1000")
	}
	if fs.NArg() != count {
		return fmt.Errorf("usage error\n%s", knowledgeUsage)
	}
	system, err := knowledge.Resolve(fs.Arg(0))
	if err != nil {
		return err
	}
	switch r.Action {
	case "login":
		return system.Login(ctx, stderr)
	case "logout":
		return system.Logout(ctx)
	}
	r.Target = fs.Arg(1)
	text, err := system.Read(ctx, r)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, hiddentext.Reveal(text))
	return err
}
