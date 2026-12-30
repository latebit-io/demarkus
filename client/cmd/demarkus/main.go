package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/internal/bookmarks"
	"github.com/latebit-io/demarkus/client/internal/cache"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/internal/tokens"
	"github.com/latebit-io/demarkus/client/joinurl"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/storefmt"
)

const quicBufferWarningEnv = "QUIC_GO_DISABLE_RECEIVE_BUFFER_WARNING"

func requireDirect(command string) {
	if os.Getenv(knowledge.SystemEnv) != "" {
		fatalRequest(fmt.Errorf("%s is direct-only, unset %s first", command, knowledge.SystemEnv))
	}
}

func main() {
	if err := suppressQUICBufferWarning(); err != nil {
		log.Fatal(err)
	}
	ctx, stop := interruptContext()
	defer stop()
	if len(os.Args) > 1 {
		if slices.Contains([]string{"edit", "watch", "ping"}, os.Args[1]) {
			requireDirect(os.Args[1])
		}
		switch os.Args[1] {
		case "query", "diff", "reads":
			run := map[string]func(context.Context, []string, io.Writer, io.Writer) error{
				"query": queryCommand, "diff": diffCommand, "reads": readsCommand,
			}[os.Args[1]]
			if err := run(ctx, os.Args[2:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
				fatalRequest(err)
			}
			return
		case "knowledge":
			if err := knowledgeCommand(ctx, os.Args[2:], os.Stdout, os.Stderr); err != nil {
				fatalRequest(err)
			}
			return
		case "edit":
			editMain(ctx, os.Args[2:])
			return
		case "graph":
			graphMain(ctx, os.Args[2:])
			return
		case "info":
			infoMain(ctx, os.Args[2:])
			return
		case "token":
			tokenMain(os.Args[2:])
			return
		case "join":
			joinMain(os.Args[2:])
			return
		case "bookmark":
			bookmarkMain(ctx, os.Args[2:])
			return
		case "lookup":
			lookupMain(ctx, os.Args[2:])
			return
		case "okf":
			okfMain(ctx, os.Args[2:])
			return
		case "watch":
			watchMain(ctx, os.Args[2:])
			return
		case "ping":
			pingMain(ctx, os.Args[2:])
			return
		}
	}
	requestMain(ctx)
}

// interruptContext ends on Ctrl-C so an in flight request is cancelled, not
// abandoned. A second Ctrl-C gets the default disposition and kills the process.
func interruptContext() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// Short-lived CLI processes cannot tune host sysctls and would emit quic-go's
// advisory on every command. An explicit environment setting still wins.
func suppressQUICBufferWarning() error {
	if _, explicit := os.LookupEnv(quicBufferWarningEnv); explicit {
		return nil
	}
	if err := os.Setenv(quicBufferWarningEnv, "true"); err != nil {
		return fmt.Errorf("set %s: %w", quicBufferWarningEnv, err)
	}
	return nil
}

func requestUsage() {
	fmt.Fprintf(os.Stderr, "usage: demarkus [-v] [-X VERB] [-body TEXT] [-auth TOKEN | -auth-file PATH] mark://host:port/path\n")
	fmt.Fprintf(os.Stderr, "       demarkus -knowledge SYSTEM [-v] [-X FETCH|LIST|VERSIONS] [mark://world/path]\n")
	fmt.Fprintln(os.Stderr, "       demarkus query [-knowledge SYSTEM] [-history] [-links] [-where KEY=VALUE] mark://host/path")
	fmt.Fprintln(os.Stderr, "       demarkus query -knowledge SYSTEM -all [-since DATE] [-until DATE]")
	fmt.Fprintln(os.Stderr, "       demarkus reads [server.log | -]")
	fmt.Fprintln(os.Stderr, "       demarkus diff [-knowledge SYSTEM] [-from N] [-to N] mark://host/doc.md")
	fmt.Fprintf(os.Stderr, "       demarkus edit [-auth TOKEN] [-insecure] mark://host:port/path.md\n")
	fmt.Fprintf(os.Stderr, "       demarkus graph [-depth N] [-insecure] mark://host:port/path\n       demarkus graph -knowledge SYSTEM [-depth N] mark://world/path\n")
	fmt.Fprintf(os.Stderr, "       demarkus info [-insecure] mark://host:port\n       demarkus info -knowledge SYSTEM mark://world/\n")
	fmt.Fprintf(os.Stderr, "       demarkus bookmark <add|list|remove> [-knowledge SYSTEM]\n")
	fmt.Fprintf(os.Stderr, "       demarkus lookup [-query SUBJECT] [-filter K=V,...] [-limit N] [-match body|similar] mark://host:port/scope/\n       demarkus lookup -knowledge SYSTEM -query SUBJECT [-filter K=V,...] [-limit N] [-match catalog|body] mark://world/scope/\n")
	fmt.Fprintf(os.Stderr, "       demarkus watch [-since CURSOR] [-auth TOKEN] mark://host:port/prefix/\n       demarkus ping [-insecure] mark://host:port\n")
	fmt.Fprintf(os.Stderr, "       demarkus knowledge <systems|login|logout|worlds|search|list|fetch|versions>\n")
	fmt.Fprintf(os.Stderr, "       demarkus join 'mark://host[:port]#token=...'\n")
	fmt.Fprintf(os.Stderr, "       demarkus okf <validate|import|export>\n")
	fmt.Fprintf(os.Stderr, "       demarkus token <add|remove|list>\n\n")
	flag.PrintDefaults()
}

type requestAuth struct {
	explicit, file *string
}

func requestAuthFlags(fs *flag.FlagSet) *requestAuth {
	a := &requestAuth{}
	fs.Func("auth", "auth token for all requests including reads on private paths (env: DEMARKUS_AUTH)", func(value string) error {
		a.explicit = &value
		return nil
	})
	fs.Func("auth-file", "absolute path to a Soul token file", func(path string) error {
		a.file = &path
		return nil
	})
	return a
}

func (a *requestAuth) resolve(host string) (string, error) {
	if a.file != nil {
		if a.explicit != nil {
			return "", errors.New("-auth and -auth-file cannot be combined")
		}
		return tokens.ReadFile(*a.file)
	}
	credential := tokens.Credential{Origin: host}
	if a.explicit != nil {
		credential.Explicit = *a.explicit
	}
	return tokens.Resolve(credential, host, tokens.LoadDefault()), nil
}

func requestMain(ctx context.Context) {
	broker := knowledgeFlag(flag.CommandLine)
	structured := jsonFlag(flag.CommandLine)
	verb := flag.String("X", protocol.VerbFetch, "request verb (FETCH, LIST, VERSIONS, PUBLISH, ARCHIVE, APPEND)")
	body := flag.String("body", "", "request body (for PUBLISH/APPEND); reads stdin if omitted")
	auth := requestAuthFlags(flag.CommandLine)
	expectedVersion := flag.Int("expected-version", 0, "version check: 0 create-only, N replace version N; required for PUBLISH unless -force; APPEND resolves it when omitted")
	force := flag.Bool("force", false, "PUBLISH only: overwrite whatever version is there, without a version check")
	replaceMetadata := flag.Bool("replace-metadata", false, "PUBLISH only: store exactly the -meta given, keeping nothing; needs no read access")
	onConflict := flag.String("on-conflict", "", "PUBLISH only: merge (default) prints a merged candidate to review, fail reports the bare conflict")
	meta := metaFlag{}
	flag.Var(meta, "meta", "publisher metadata key=value for PUBLISH/APPEND (repeatable); e.g. -meta tags=go,auth -meta importance=0.9")
	yes := flag.Bool("yes", false, "skip the confirmation prompt for destructive metadata (retention)")
	includeArchived := flag.Bool("include-archived", false, "LIST only: include archived documents (and all-archived directories) in the listing")
	listCursor := flag.String("cursor", "", "LIST only: opaque continuation cursor from a prior response")
	listPageSize := flag.Int("page-size", 0, "LIST only: maximum entries per page, 1-1000 (default: server choice)")
	verbose := flag.Bool("v", false, "show status and metadata header before body")
	noCache := flag.Bool("no-cache", false, "disable caching")
	insecure := flag.Bool("insecure", false, "skip TLS certificate verification")
	cacheDir := flag.String("cache-dir", cache.DefaultDir(), "cache directory (env: DEMARKUS_CACHE_DIR)")
	flag.Usage = requestUsage
	flag.Parse()

	if flag.NArg() > 1 || (flag.NArg() == 0 && !broker.selected) {
		flag.Usage()
		os.Exit(1)
	}

	*verb = strings.ToUpper(*verb)
	if err := validateVerb(*verb); err != nil {
		log.Fatal(err)
	}

	if *structured && isWriteVerb(*verb) {
		fatalRequest(errors.New("-json is available for read requests only"))
	}
	if broker.selected {
		result, err := broker.request(ctx, *verb, fetch.ListRequest{Cursor: *listCursor, IncludeArchived: *includeArchived, PageSize: *listPageSize})
		if err != nil {
			fatalRequest(err)
		}
		readOutput{*verbose, *structured}.write(result, actionName(*verb, flag.Arg(0)), flag.Arg(0))
		return
	}
	target := mustTarget(flag.Arg(0))
	host := target.DialHost()

	token, err := auth.resolve(host)
	if err != nil {
		fatalRequest(err)
	}
	if *verb == protocol.VerbPublish || *verb == protocol.VerbAppend {
		if err := confirmRetention(metaMap(meta), *yes, os.Stdin, os.Stderr); err != nil {
			log.Fatal(err)
		}
	}

	client := fetch.NewClient(directOptions(*insecure, *noCache, *cacheDir))
	defer client.Close()

	if isWriteVerb(*verb) {
		outcome, err := runWrite(ctx, &cliWrite{
			verb: *verb, doc: directDoc(client, host, target.Path, token), body: resolveBody(*verb, *body),
			expectedVersion: givenInt("expected-version", expectedVersion),
			force:           *force, replaceMetadata: *replaceMetadata, onConflict: *onConflict, meta: metaMap(meta),
		})
		if err != nil {
			log.Fatal(err)
		}
		outcome.print(*verbose)
		if outcome.code != 0 {
			client.Close()
			os.Exit(outcome.code)
		}
		return
	}

	result, err := readVerb(ctx, client, *verb, &fetch.ListRequest{
		Host: host, Path: target.Path, Token: token,
		IncludeArchived: *includeArchived,
		Cursor:          *listCursor,
		PageSize:        *listPageSize,
	})
	if err == nil && *verb == protocol.VerbFetch && result.Response.Status == protocol.StatusOK {
		result.Response.Body, err = links.Section(flag.Arg(0), result.Response.Body)
	}
	if err != nil {
		fatalRequest(err)
	}
	readOutput{*verbose, *structured}.write(result, actionName(*verb, flag.Arg(0)), flag.Arg(0))
}

func directOptions(insecure, noCache bool, dir string) fetch.Options {
	opts := fetch.Options{Insecure: insecure}
	if !noCache {
		opts.Cache = cache.New(dir)
	}
	return opts
}

// readVerb sends FETCH, LIST or VERSIONS for the document r names; the
// listing fields are LIST's alone.
func readVerb(ctx context.Context, client *fetch.Client, verb string, r *fetch.ListRequest) (fetch.Result, error) {
	switch verb {
	case protocol.VerbList:
		return client.List(ctx, *r)
	case protocol.VerbVersions:
		return client.Versions(ctx, fetch.VersionsRequest{Host: r.Host, Path: r.Path, Token: r.Token})
	}
	return client.Fetch(ctx, fetch.FetchRequest{Host: r.Host, Path: r.Path, Token: r.Token})
}

func editMain(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("edit", flag.ExitOnError)
	authToken := fs.String("auth", "", "auth token (env: DEMARKUS_AUTH)")
	insecure := fs.Bool("insecure", false, "skip TLS certificate verification")
	useCache := fs.Bool("cache", false, "enable caching (disabled by default for edit)")
	cacheDir := fs.String("cache-dir", cache.DefaultDir(), "cache directory (env: DEMARKUS_CACHE_DIR)")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: demarkus edit [-auth TOKEN] [-insecure] mark://host:port/path.md\n\n")
		fmt.Fprintf(os.Stderr, "Fetch a document, open it in $EDITOR, and publish changes.\n")
		fmt.Fprintf(os.Stderr, "Creates a new document if it doesn't exist.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	if fs.NArg() < 1 {
		fs.Usage()
		os.Exit(1)
	}

	target := mustTarget(fs.Arg(0))
	host, path := target.DialHost(), target.Path

	editorEnv := os.Getenv("EDITOR")
	editorFields := strings.Fields(editorEnv)
	if len(editorFields) == 0 {
		editorFields = []string{"vi"}
	}

	token := tokens.Resolve(tokens.Credential{Explicit: *authToken, Origin: host}, host, tokens.LoadDefault())

	opts := fetch.Options{Insecure: *insecure}
	if *useCache {
		opts.Cache = cache.New(*cacheDir)
	}
	client := fetch.NewClient(opts)
	defer client.Close()

	result, err := client.Fetch(ctx, fetch.FetchRequest{Host: host, Path: path, Token: token})
	if err != nil {
		log.Fatal(err)
	}
	// Checked before the editor opens, so a document that cannot be edited costs no typing.
	edited, err := editedFrom(result.Response)
	if err != nil {
		log.Fatal(err)
	}
	original := result.Response.Body
	if result.Response.Status == protocol.StatusNotFound {
		original = ""
		fmt.Fprintf(os.Stderr, "Document not found, creating new document.\n")
	}

	edited.editorWork, err = editInEditor(editorFields, original)
	if err != nil {
		log.Fatal(err)
	}

	if strings.TrimSpace(edited.body) == "" {
		removeEditFile(edited.file)
		fmt.Fprintln(os.Stderr, "Document is empty, skipping publish.")
		os.Exit(1)
	}

	if edited.body == original {
		removeEditFile(edited.file)
		fmt.Fprintln(os.Stderr, "No changes, skipping publish.")
		return
	}

	if code := saveEdit(directDoc(client, host, path, token), edited); code != 0 {
		os.Exit(code)
	}
}

type editorWork struct {
	file string
	body string
}

func editInEditor(editorFields []string, original string) (editorWork, error) {
	file, err := saveWork(original)
	if err != nil {
		return editorWork{}, fmt.Errorf("write temp file: %w", err)
	}
	name, args := editorCommand(editorFields, file)
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()
	edited, err := os.ReadFile(file)
	if err != nil {
		return editorWork{}, errors.Join(runErr, fmt.Errorf("read the edited file: %w", err))
	}
	work := editorWork{file: file, body: string(edited)}
	if runErr == nil {
		return work, nil
	}
	runErr = fmt.Errorf("editor exited with error: %w", runErr)
	if work.body == "" || work.body == original {
		removeEditFile(file)
		return editorWork{}, runErr
	}
	return editorWork{}, fmt.Errorf("%w\n%s", runErr, savedNotice(file))
}

func removeEditFile(name string) {
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("remove temp file: %v", err)
	}
}

func graphMain(ctx context.Context, args []string) {
	if len(args) > 0 && args[0] == "export" {
		graphExportMain(args[1:])
		return
	}

	fs := flag.NewFlagSet("graph", flag.ExitOnError)
	broker := knowledgeFlag(fs)
	structured := jsonFlag(fs)
	depth := fs.Int("depth", 2, "maximum crawl depth (link hops from start)")
	insecure := fs.Bool("insecure", false, "skip TLS certificate verification")
	noCache := fs.Bool("no-cache", false, "disable caching")
	cacheDir := fs.String("cache-dir", cache.DefaultDir(), "cache directory (env: DEMARKUS_CACHE_DIR)")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: demarkus graph [-depth N] [-insecure] mark://host:port/path\n       demarkus graph -knowledge SYSTEM [-depth N] mark://world/path\n")
		fmt.Fprintf(os.Stderr, "       demarkus graph export [-knowledge SYSTEM] [-o file.md]\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(1)
	}

	rawURL := fs.Arg(0)
	if broker.selected {
		rawURL = knowledgeURL(rawURL)
	}
	profile, err := broker.profile("depth", "no-cache", "json")
	if err != nil {
		fatalRequest(err)
	}
	var read graphstore.FetchFunc
	opts := graphstore.CrawlOptions{
		MaxDepth: *depth,
	}
	if profile.reader != nil {
		opts.Workers = 1
		read = knowledge.GraphFetch(profile.reader, profile.loginID)
	} else {
		client := fetch.NewClient(directOptions(*insecure, *noCache, *cacheDir))
		defer client.Close()
		target := mustTarget(rawURL)
		rawURL = target.NodeURL()
		cred := tokens.Credential{Origin: target.DialHost()}
		read = knowledge.Direct{Client: client, Credentials: tokens.Resolver{Credential: cred, Store: tokens.LoadDefault()}}.GraphFetch()
	}

	gs, err := graphstore.Load(profile.files.Graph)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: graph store unavailable, results will not be persisted: %v\n", err)
	}
	if !*structured {
		opts.OnNode = func(n *graph.Node) { fmt.Println(crawlNodeLine(n)) }
		fmt.Printf("Crawling %s (depth %d)...\n", hiddentext.Reveal(rawURL), *depth)
	}
	g, err := gs.CrawlAndPersist(ctx, rawURL, read, opts)
	closeErr := profile.close()
	if g == nil {
		fatalRequest(errors.Join(err, closeErr))
	}
	warning := graph.CrawlWarning(err, g.Outcome)
	failure := errors.Join(graphRootError(g), closeErr)
	if *structured && closeErr == nil {
		failure = errors.Join(failure, graphJSON(os.Stdout, g))
	}
	if failure != nil {
		fatalRequest(errors.Join(failure, warning))
	}
	if warning != nil {
		fmt.Fprintf(os.Stderr, "warning: %s\n", hiddentext.Reveal(warning.Error()))
	}
	if *structured {
		return
	}
	fmt.Printf("\nGraph: %d nodes, %d edges\n%s\n", g.NodeCount(), g.EdgeCount(), g.Outcome.Summary())
	if g.EdgeCount() > 0 {
		fmt.Println("\nEdges:")
		for _, e := range g.GetEdges() {
			fmt.Println(crawlEdgeLine(g, e.From, e.To))
		}
	}
}

func graphRootError(g *graph.Graph) error {
	root := g.GetNode(g.Outcome.StartURL)
	if root == nil || root.Status == "" {
		return fmt.Errorf("cannot read graph root %s: %w", g.Outcome.StartURL, g.Outcome)
	}
	if root.Error != "" {
		return fmt.Errorf("cannot read graph root %s: %s", root.URL, root.Error)
	}
	if root.Status != protocol.StatusOK {
		return fmt.Errorf("cannot read graph root %s: %s", root.URL, root.Status)
	}
	return nil
}

func crawlNodeLine(n *graph.Node) string {
	title := n.Title
	if title == "" {
		title = n.URL
	}
	if n.Error != "" {
		title += ": " + n.Error
	}
	return hiddentext.Reveal(fmt.Sprintf("  [%s] %s (%d links)%s", n.Status, title, n.LinkCount, n.Observation.Annotation()))
}

func crawlEdgeLine(g *graph.Graph, from, to string) string {
	return hiddentext.Reveal(fmt.Sprintf("  %s -> %s", nodeLabel(g, from), nodeLabel(g, to)))
}

func nodeLabel(g *graph.Graph, url string) string {
	if n := g.GetNode(url); n != nil && n.Title != "" {
		return n.Title
	}
	return url
}

func graphExportMain(args []string) {
	fs := flag.NewFlagSet("graph export", flag.ExitOnError)
	broker := knowledgeFlag(fs)
	outFile := fs.String("o", "", "output file (default: stdout)")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: demarkus graph export [-knowledge SYSTEM] [-o file.md]\n\nExport the stored graph as a publishable markdown document.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}
	if fs.NArg() != 0 {
		fs.Usage()
		os.Exit(2)
	}

	profile, err := broker.profile("o")
	if err != nil {
		fatalRequest(err)
	}
	gs, err := graphstore.Load(profile.files.Graph)
	if err := errors.Join(err, profile.close()); err != nil {
		log.Fatalf("failed to load graph store: %v", err)
	}
	md := gs.Export()

	if *outFile != "" {
		if err := writeGraphExport(*outFile, md, broker.selected); err != nil {
			log.Fatalf("failed to write %s: %v", *outFile, err)
		}
		fmt.Fprintf(os.Stderr, "Exported graph (%d nodes, %d edges) to %s\n", gs.NodeCount(), gs.EdgeCount(), *outFile)
	} else {
		fmt.Print(md)
	}
}

func writeGraphExport(path, md string, private bool) error {
	if !private {
		return os.WriteFile(path, []byte(md), 0o644) //nolint:gosec // publishable direct export
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".demarkus-graph-*")
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(md)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return nil
}

func infoMain(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	broker := knowledgeFlag(fs)
	structured := jsonFlag(fs)
	insecure := fs.Bool("insecure", false, "skip TLS certificate verification")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: demarkus info [-insecure] mark://host:port\n       demarkus info -knowledge SYSTEM mark://world/\n\n")
		fmt.Fprintf(os.Stderr, "Fetch the agent manifest from a Mark Protocol server.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(1)
	}

	var result fetch.Result
	var err error
	if broker.selected {
		raw := knowledgeURL(fs.Arg(0))
		result, err = broker.page(ctx, knowledge.Request{Action: "fetch", Target: links.Resolve(raw, protocol.WellKnownManifestPath)}, "json")
	} else {
		host := mustTarget(fs.Arg(0)).DialHost()
		client := fetch.NewClient(fetch.Options{Insecure: *insecure})
		defer client.Close()
		result, err = client.Fetch(ctx, fetch.FetchRequest{Host: host, Path: protocol.WellKnownManifestPath})
	}
	if err != nil {
		log.Fatal(hiddentext.Reveal(err.Error()))
	}

	if *structured {
		readOutput{structured: true}.write(result, "info", fs.Arg(0))
		return
	}
	if result.Response.Status == protocol.StatusNotFound {
		fmt.Fprintln(os.Stderr, "No agent manifest found at "+protocol.WellKnownManifestPath)
		os.Exit(1)
	}
	fmt.Println(hiddentext.Reveal(statusLine(result.Response.Status, result.Response.Metadata)))
	fmt.Print(display(result.Response.Body))
	if result.Response.Status != protocol.StatusOK {
		fatalRequest(fmt.Errorf("demarkus: %s", result.Response.Status))
	}
}

func tokenMain(args []string) {
	if len(args) < 1 {
		fmt.Fprintf(os.Stderr, "usage: demarkus token <add|remove|list>\n")
		fmt.Fprintf(os.Stderr, "  add    mark://host:port <token>  Store a token for a server\n")
		fmt.Fprintf(os.Stderr, "  remove mark://host:port          Remove a stored token\n")
		fmt.Fprintf(os.Stderr, "  list                             List servers with stored tokens\n")
		os.Exit(1)
	}

	ts, err := tokens.Load(tokens.DefaultPath())
	if err != nil {
		log.Fatalf("load tokens: %v", err)
	}

	switch args[0] {
	case "add":
		if len(args) < 3 {
			log.Fatal("usage: demarkus token add mark://host:port <token>")
		}
		host, err := links.DialHost(args[1])
		if err != nil {
			log.Fatalf("invalid URL: %v", err)
		}
		if err := ts.Set(host, args[2]); err != nil {
			log.Fatalf("save token: %v", err)
		}
		fmt.Fprintf(os.Stderr, "Token stored for %s\n", host)

	case "remove":
		if len(args) < 2 {
			log.Fatal("usage: demarkus token remove mark://host:port")
		}
		host, err := links.DialHost(args[1])
		if err != nil {
			log.Fatalf("invalid URL: %v", err)
		}
		if err := ts.Remove(host); err != nil {
			log.Fatalf("remove token: %v", err)
		}
		fmt.Fprintf(os.Stderr, "Token removed for %s\n", host)

	case "list":
		hosts := ts.Hosts()
		if len(hosts) == 0 {
			fmt.Println("No stored tokens.")
			return
		}
		for _, h := range hosts {
			fmt.Println(h)
		}

	default:
		log.Fatalf("unknown token command: %s", strconv.Quote(args[0]))
	}
}

// joinMain stores the token carried by a join URL for the host, so
// subsequent requests resolve it automatically.
func joinMain(args []string) {
	if len(args) != 1 {
		fmt.Fprintf(os.Stderr, "usage: demarkus join 'mark://host[:port]#token=...'\n")
		fmt.Fprintf(os.Stderr, "Stores the join URL's token for the host; quote the URL so the shell keeps the fragment.\n")
		os.Exit(1)
	}
	j, err := joinurl.Parse(args[0])
	if err != nil {
		log.Fatal(err)
	}
	if j.Token == "" {
		log.Fatal("join URL carries no token; nothing to store (did the shell strip the #fragment? quote the URL)")
	}
	host, err := links.DialHost("mark://" + j.Host)
	if err != nil {
		log.Fatal(err)
	}
	ts, err := tokens.Load(tokens.DefaultPath())
	if err != nil {
		log.Fatalf("load tokens: %v", err)
	}
	if err := ts.Set(host, j.Token); err != nil {
		log.Fatalf("save token: %v", err)
	}
	fmt.Fprintf(os.Stderr, "Joined %s: token stored.\n", host)
	fmt.Fprintf(os.Stderr, "Try: demarkus mark://%s/index.md\n", host)
}

func bookmarkMain(ctx context.Context, args []string) {
	const usage = "usage: demarkus bookmark add|remove|list [-knowledge SYSTEM] [mark://host/path]"
	if len(args) == 0 || !slices.Contains([]string{"add", "remove", "list"}, args[0]) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(1)
	}
	action := args[0]
	fs := flag.NewFlagSet("bookmark "+action, flag.ExitOnError)
	broker := knowledgeFlag(fs)
	var insecure, structured bool
	if action == "list" {
		fs.BoolVar(&structured, "json", false, "write bookmarks as JSON")
	}
	if action == "add" {
		fs.BoolVar(&insecure, "insecure", false, "skip TLS certificate verification")
	}
	if err := fs.Parse(args[1:]); err != nil {
		log.Fatal(err)
	}
	if action == "list" && fs.NArg() != 0 || action != "list" && fs.NArg() != 1 {
		log.Fatal(usage)
	}
	raw := fs.Arg(0)
	if broker.selected && action != "list" {
		raw = knowledgeURL(raw)
	}
	profile, err := broker.profile("json")
	if err != nil {
		fatalRequest(err)
	}
	var title string
	if action == "add" {
		title, err = profile.bookmarkTitle(ctx, raw, insecure)
	}
	if err := errors.Join(err, profile.close()); err != nil {
		fatalRequest(err)
	}
	bs, err := bookmarks.Load(profile.files.Bookmarks)
	if err != nil {
		fatalRequest(err)
	}
	switch action {
	case "add":
		if bs.Has(raw) {
			fmt.Fprintln(os.Stderr, "Already bookmarked.")
			return
		}
		if err := bs.Add(raw, title); err != nil {
			log.Fatalf("add bookmark: %v", err)
		}
		fmt.Fprintln(os.Stderr, hiddentext.Reveal(fmt.Sprintf("Bookmarked: [%s](%s)", title, raw)))
	case "remove":
		if err := bs.Remove(raw); err != nil {
			log.Fatalf("remove bookmark: %v", err)
		}
		fmt.Fprintf(os.Stderr, "Bookmark removed: %s\n", hiddentext.Reveal(raw))
	case "list":
		if structured {
			if err := bookmarksJSON(os.Stdout, bs); err != nil {
				fatalRequest(err)
			}
			return
		}
		if len(bs.List()) == 0 {
			fmt.Println("No bookmarks.")
			return
		}
		fmt.Print(hiddentext.Reveal(bs.Render()))
	}
}

func (p *browserProfile) bookmarkTitle(ctx context.Context, raw string, insecure bool) (string, error) {
	target, err := links.ParseMark(raw)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	var result fetch.Result
	if p.reader != nil {
		result, err = p.reader.Page(ctx, knowledge.Request{Action: "fetch", Target: raw, LoginID: p.loginID})
		if err != nil {
			return "", err
		}
	} else {
		client := fetch.NewClient(fetch.Options{Insecure: insecure})
		defer client.Close()
		host := target.DialHost()
		token := tokens.Resolve(tokens.Credential{Origin: host}, host, tokens.LoadDefault())
		result, err = client.Fetch(ctx, fetch.FetchRequest{Host: host, Path: target.Path, Token: token})
		if err != nil {
			fmt.Fprintln(os.Stderr, "Could not read bookmark title:", hiddentext.Reveal(err.Error()))
		}
	}
	if result.Response.Status == protocol.StatusOK {
		if title := links.ExtractTitle(result.Response.Body); title != "" {
			return title, nil
		}
	}
	return target.Path, nil
}

// resolveBody returns the request body from the flag or stdin for write verbs.
func resolveBody(verb, flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if verb != protocol.VerbPublish && verb != protocol.VerbAppend {
		return ""
	}
	info, err := os.Stdin.Stat()
	if err != nil {
		log.Fatalf("stat stdin: %v", err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			log.Fatalf("read stdin: %v", err)
		}
		return string(data)
	}
	return ""
}

// editorCommand splits $EDITOR fields and appends the file path.
// Returns the executable name and its arguments.
// waitEditors maps GUI editor binaries that return immediately to the flag
// that makes them block until the file is closed.
var waitEditors = map[string]string{
	"zed":  "--wait",
	"code": "--wait",
	"subl": "--wait",
	"atom": "--wait",
}

func editorCommand(fields []string, file string) (name string, args []string) {
	args = make([]string, len(fields)-1, len(fields)+1)
	copy(args, fields[1:])

	base := filepath.Base(fields[0])
	if waitFlag, ok := waitEditors[base]; ok {
		hasWait := false
		for _, a := range args {
			if a == waitFlag || a == "-w" {
				hasWait = true
				break
			}
		}
		if !hasWait {
			args = append(args, waitFlag)
		}
	}

	args = append(args, file)
	return fields[0], args
}

func lookupMain(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("lookup", flag.ExitOnError)
	broker := knowledgeFlag(fs)
	structured := jsonFlag(fs)
	query := fs.String("query", "", "subject to look up; matched against document tags and titles (required unless -match similar, where it only names the report)")
	filter := fs.String("filter", "", "comma-separated key=value predicates (e.g. project=broker,modified-after=2025-01-01)")
	limit := fs.Int("limit", 0, "maximum results (0 = server default)")
	match := fs.String("match", "", "catalog (default), body (match section text too; rows carry path#anchor and a snippet) or similar (the draft on stdin; rows are the documents it repeats)")
	authToken := fs.String("auth", "", "auth token (env: DEMARKUS_AUTH)")
	insecure := fs.Bool("insecure", false, "skip TLS certificate verification")
	verbose := fs.Bool("v", false, "show status and metadata header before the results table")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: demarkus lookup [-query SUBJECT] [-filter K=V,...] [-limit N] [-match body|similar] [-auth TOKEN] mark://host:port/scope/\n       demarkus lookup -knowledge SYSTEM -query SUBJECT [-filter K=V,...] [-limit N] [-match catalog|body] mark://world/scope/\n\n")
		fmt.Fprintf(os.Stderr, "Look up documents by subject against the server's catalog. Use / as the scope\n")
		fmt.Fprintf(os.Stderr, "to search everything, or a subtree like /docs/ to narrow it. -match body also\n")
		fmt.Fprintf(os.Stderr, "matches section text; a server without body match answers from the catalog.\n")
		fmt.Fprintf(os.Stderr, "-query is required except with -match similar, which reads a draft from stdin\n")
		fmt.Fprintf(os.Stderr, "and lists the documents it repeats; a server that predates the mode refuses\n")
		fmt.Fprintf(os.Stderr, "it and the command exits non-zero.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		log.Fatal(err)
	}

	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(1)
	}
	if *query == "" && *match != fetch.MatchSimilar {
		log.Fatal("lookup requires -query")
	}
	if broker.selected {
		if *match == fetch.MatchSimilar {
			fatalRequest(errors.New("use -match catalog or body with -knowledge"))
		}
		req := knowledge.Request{Action: "lookup", Scope: fs.Arg(0), Target: *query, Match: *match, Filter: *filter, Limit: *limit}
		result, err := broker.page(ctx, req, "query", "match", "filter", "limit", "v", "json")
		if err != nil {
			fatalRequest(err)
		}
		readOutput{*verbose, *structured}.write(result, "lookup", fs.Arg(0))
		return
	}
	var draft string
	if *match == fetch.MatchSimilar {
		body, err := readDraft(ctx, os.Stdin)
		if err != nil {
			log.Fatalf("read the draft from stdin: %v", err)
		}
		draft = body
	}

	target := mustTarget(fs.Arg(0))
	host, scope := target.DialHost(), target.Path

	token := tokens.Resolve(tokens.Credential{Explicit: *authToken, Origin: host}, host, tokens.LoadDefault())

	client := fetch.NewClient(fetch.Options{Insecure: *insecure})
	defer client.Close()

	req := fetch.LookupRequest{
		Host: host, Scope: scope, Token: token,
		Query: *query, Filter: *filter, Limit: *limit, Match: *match, Body: draft,
	}
	result, err := client.Lookup(ctx, req)
	if err != nil {
		log.Fatal(err)
	}
	if fetch.AnsweredFromCatalog(req, result) {
		fmt.Fprintln(os.Stderr, "note: server answered from the catalog (no body match); an empty table is not evidence of absence")
	}
	if fetch.LinksUnanswered(req, result) {
		fmt.Fprintln(os.Stderr, "note: links-to not answered, the server predates it; an empty table is not evidence of absence")
	}

	readOutput{*verbose, *structured}.write(result, "lookup", fs.Arg(0))
}

// readDraft reads a similar-mode draft up to the protocol's body limit; a
// cancelled ctx returns at once even while stdin stays open.
func readDraft(ctx context.Context, in io.Reader) (string, error) {
	type read struct {
		body []byte
		err  error
	}
	done := make(chan read, 1)
	go func() {
		body, err := io.ReadAll(io.LimitReader(in, protocol.MaxBodyLength+1))
		done <- read{body, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-done:
		if r.err != nil {
			return "", r.err
		}
		if int64(len(r.body)) > protocol.MaxBodyLength {
			return "", fmt.Errorf("draft exceeds %d bytes", protocol.MaxBodyLength)
		}
		return string(r.body), nil
	}
}

// exitCodeForStatus lets scripts detect a refused request: the body of a
// conflict or not-found is still printed, but the exit is non zero.
func exitCodeForStatus(status string) int {
	switch status {
	case protocol.StatusOK, protocol.StatusCreated, protocol.StatusNotModified:
		return 0
	}
	return 1
}

// printResult writes the body, the status line when verbose, and exits non
// zero for a refused request.
func printResult(result fetch.Result, verbose bool) {
	if verbose {
		line := statusLine(result.Response.Status, result.Response.Metadata)
		if result.FromCache {
			line += " (cached)"
		}
		fmt.Fprintln(os.Stderr, hiddentext.Reveal(line))
	}
	fmt.Print(display(result.Response.Body))
	exitOnFailedStatus(result.Response.Status)
}

// display reveals hidden text (terminal escapes, bidi overrides) when stdout
// is a terminal; a pipe or file gets the stored bytes unchanged.
func display(body string) string {
	if term.IsTerminal(int(os.Stdout.Fd())) {
		return hiddentext.Reveal(body)
	}
	return body
}

func exitOnFailedStatus(status string) {
	if code := exitCodeForStatus(status); code != 0 {
		fmt.Fprintf(os.Stderr, "demarkus: %s\n", status)
		os.Exit(code)
	}
}

// metaFlag collects repeatable `-meta key=value` publisher-metadata pairs.
// The underlying map is shared by flag.Var, so Set accumulates across repeats.
type metaFlag map[string]string

func (m metaFlag) String() string {
	if len(m) == 0 {
		return ""
	}
	pairs := make([]string, 0, len(m))
	for k, v := range m {
		pairs = append(pairs, k+"="+v)
	}
	return strings.Join(pairs, ",")
}

func (m metaFlag) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("invalid -meta %q: want key=value", s)
	}
	if !protocol.IsValidMetaKey(k) {
		return fmt.Errorf("invalid -meta key %q: lowercase letters, digits, and hyphens only", k)
	}
	m[k] = v
	return nil
}

// metaMap returns the collected publisher metadata, or nil when empty so the
// client omits the frontmatter entirely rather than sending an empty block.
func metaMap(m metaFlag) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}

// confirmRetention guards the destructive retention metadata key: the write
// carrying it (and every later one) permanently deletes versions older than
// the newest N. Interactive runs confirm on the prompt; non-interactive runs
// (stdin is not a TTY) must pass -yes so scripts state the intent explicitly.
func confirmRetention(meta map[string]string, yes bool, in *os.File, out io.Writer) error {
	r, ok := meta["retention"]
	if !ok || yes {
		return nil
	}
	// Only a positive integer can prune; anything else (0, negative,
	// non-numeric) is rejected by the server's validation, so a destructive
	// warning here would be misleading — let the server report the precise
	// bad-request error instead. store.ParseRetention is the same predicate
	// the server enforces.
	if _, ok := storefmt.ParseRetention(r); !ok {
		return nil
	}
	if !term.IsTerminal(int(in.Fd())) {
		return fmt.Errorf("retention=%s permanently deletes older versions on this and every later write carrying it; pass -yes to confirm in non-interactive mode", r)
	}
	if _, err := fmt.Fprintf(out, "retention=%s permanently deletes all but the newest %s versions of this document, on this write and every later write carrying the key. Continue? [y/N] ", r, r); err != nil {
		return fmt.Errorf("write confirmation prompt: %w", err)
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		return fmt.Errorf("read confirmation: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	default:
		return fmt.Errorf("aborted: retention not confirmed")
	}
}

// validateVerb accepts the verbs -X sends; LOOKUP and WATCH have subcommands.
func validateVerb(verb string) error {
	switch verb {
	case protocol.VerbLookup:
		return errors.New("use 'demarkus lookup' for LOOKUP requests, see 'demarkus lookup -h'")
	case protocol.VerbWatch:
		return errors.New("use 'demarkus watch mark://host/prefix/' for WATCH requests")
	}
	if !protocol.IsValidVerb(verb) {
		return fmt.Errorf("unsupported verb: %s (valid: FETCH, LIST, VERSIONS, PUBLISH, ARCHIVE, APPEND)", verb)
	}
	return nil
}

// mustTarget parses the URL argument or exits.
func mustTarget(raw string) links.Target {
	target, err := links.ParseMark(raw)
	if err != nil {
		log.Fatalf("invalid URL: %v", err)
	}
	return target
}
