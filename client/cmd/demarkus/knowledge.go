package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
)

const knowledgeUsage = `Usage
  demarkus -knowledge SYSTEM [-v] [-X FETCH|LIST|VERSIONS] [mark://world/path]
  demarkus lookup -knowledge SYSTEM -query SUBJECT mark://world/scope/
  demarkus info -knowledge SYSTEM mark://world/
  demarkus graph -knowledge SYSTEM [-depth N] mark://world/path
  demarkus graph export -knowledge SYSTEM [-o file.md]
  demarkus bookmark add|remove|list -knowledge SYSTEM [mark://world/path]
  demarkus query -knowledge SYSTEM [-history] [-links] [-where KEY=VALUE] -all
  demarkus diff -knowledge SYSTEM [-from N] [-to N] mark://world/doc.md
  demarkus knowledge systems [-json]
  demarkus knowledge login|logout|worlds SYSTEM
  demarkus knowledge search [-limit N] [-scope /dir/] [-filter K=V] [-match catalog|body] SYSTEM "query"
  demarkus knowledge list [-cursor CURSOR] SYSTEM mark://world/dir/
  demarkus knowledge fetch SYSTEM mark://world/doc.md[#section]
  demarkus knowledge versions SYSTEM mark://world/doc.md

SYSTEM is a joined slug or HTTPS broker URL. Login uses a browser code.
Logout forgets the local session. Search spans readable worlds.
Use -knowledge with a mark:// address to read a page, or alone for worlds.
Bookmarks and graph data are private to the selected login.
Set DEMARKUS_KNOWLEDGE_SYSTEM to select the system for browsing.
Use -json on read commands for structured output.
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
		return listSystems(args[1:], out)
	}
	r := knowledge.Request{Action: args[0]}
	fs := flag.NewFlagSet("knowledge "+r.Action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	structured := false
	if r.Action != "login" && r.Action != "logout" {
		fs.BoolVar(&structured, "json", false, "write JSON")
	}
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
	return runKnowledgeReadCommand(ctx, system, r, readDestination{out, structured})
}

func listSystems(args []string, out io.Writer) error {
	structured := len(args) == 1 && (args[0] == "-json" || args[0] == "--json")
	if len(args) != 0 && !structured {
		return fmt.Errorf("usage error\n%s", knowledgeUsage)
	}
	systems, err := knowledge.Systems()
	if err != nil {
		return err
	}
	type joined struct {
		Slug   string `json:"slug"`
		Origin string `json:"origin"`
	}
	rows := make([]joined, 0, len(systems))
	for _, name := range slices.Sorted(maps.Keys(systems)) {
		if structured {
			rows = append(rows, joined{name, systems[name].Origin()})
		} else if _, err := fmt.Fprintf(out, "%s\t%s\n", hiddentext.Reveal(name), systems[name].Origin()); err != nil {
			return err
		}
	}
	if structured {
		return json.NewEncoder(out).Encode(rows)
	}
	return nil
}

type readDestination struct {
	out        io.Writer
	structured bool
}

func runKnowledgeReadCommand(ctx context.Context, system knowledge.System, r knowledge.Request, dest readDestination) error {
	out := dest.out
	if dest.structured {
		reader := system.NewReader()
		result, err := reader.Page(ctx, r)
		if err := errors.Join(err, reader.Close()); err != nil {
			return err
		}
		return encodeRead(out, r.Action, r.Target, result.Response)
	}
	text, err := system.Read(ctx, r)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, hiddentext.Reveal(text))
	return err
}

type knowledgeOption struct {
	flags    *flag.FlagSet
	system   string
	selected bool
}

func knowledgeFlag(fs *flag.FlagSet) *knowledgeOption {
	system := os.Getenv(knowledge.SystemEnv)
	k := &knowledgeOption{flags: fs, system: system, selected: system != ""}
	fs.Func("knowledge", "read through a Knowledge slug or HTTPS broker (env: DEMARKUS_KNOWLEDGE_SYSTEM)", func(raw string) error {
		k.system, k.selected = raw, true
		return nil
	})
	return k
}

func (k *knowledgeOption) resolve(allowed ...string) (knowledge.System, error) {
	var bad string
	k.flags.Visit(func(f *flag.Flag) {
		if bad == "" && f.Name != "knowledge" && !slices.Contains(allowed, f.Name) {
			bad = f.Name
		}
	})
	if bad != "" {
		return knowledge.System{}, fmt.Errorf("-%s cannot be used with -knowledge for this command", bad)
	}
	return knowledge.Resolve(k.system)
}

func (k *knowledgeOption) page(ctx context.Context, req knowledge.Request, allowed ...string) (fetch.Result, error) {
	system, err := k.resolve(allowed...)
	if err != nil {
		return fetch.Result{}, err
	}
	reader := system.NewReader()
	result, err := reader.Page(ctx, req)
	return result, errors.Join(err, reader.Close())
}

func (k *knowledgeOption) request(ctx context.Context, verb string, list fetch.ListRequest) (fetch.Result, error) {
	allowed := []string{"X", "v", "no-cache", "json"}
	args := k.flags.Args()
	if len(args) == 0 && verb == protocol.VerbFetch {
		return k.page(ctx, knowledge.Request{Action: "worlds"}, allowed...)
	}
	if len(args) != 1 {
		return fetch.Result{}, errors.New("expected one mark://world/path")
	}
	req := knowledge.Request{Action: strings.ToLower(verb), Target: args[0]}
	switch verb {
	case protocol.VerbList:
		allowed = append(allowed, "cursor", "include-archived", "page-size")
		req.Cursor, req.IncludeArchived, req.Limit = list.Cursor, list.IncludeArchived, list.PageSize
	case protocol.VerbVersions, protocol.VerbFetch:
	default:
		return fetch.Result{}, errors.New("browsing Knowledge is read-only, use FETCH, LIST or VERSIONS")
	}
	return k.page(ctx, req, allowed...)
}

func fatalRequest(err error) {
	fmt.Fprintln(os.Stderr, hiddentext.Reveal(err.Error()))
	os.Exit(1)
}

func knowledgeURL(raw string) string {
	normalized, err := knowledge.NormalizeURL(raw)
	if err != nil {
		fatalRequest(err)
	}
	return normalized
}

type browserProfile struct {
	reader  *knowledge.Reader
	loginID string
	files   knowledge.BrowserFiles
}

func (k *knowledgeOption) profile(allowed ...string) (*browserProfile, error) {
	if !k.selected {
		files := knowledge.BrowserFiles{Bookmarks: bookmarks.DefaultPath(), Graph: graphstore.DefaultPath()}
		return &browserProfile{files: files}, nil
	}
	system, err := k.resolve(allowed...)
	if err != nil {
		return nil, err
	}
	reader := system.NewReader()
	id, err := knowledge.RequireLogin(reader)
	if err != nil {
		return nil, errors.Join(err, reader.Close())
	}
	files, err := knowledge.Files(reader.Origin(), id)
	if err != nil {
		return nil, errors.Join(err, reader.Close())
	}
	return &browserProfile{reader: reader, loginID: id, files: files}, nil
}

func (p *browserProfile) close() error {
	if p.reader == nil {
		return nil
	}
	id, err := p.reader.LoginID()
	if err == nil && id != p.loginID {
		err = knowledge.ErrLoginChanged
	}
	return errors.Join(err, p.reader.Close())
}
