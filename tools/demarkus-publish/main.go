// demarkus-publish writes documents directly to a versioned content directory,
// bypassing the server. Use this when the server runs in read-only mode or inside
// a chroot — publish locally, serve publicly.
//
// Usage:
//
//	demarkus-publish -root /srv/site -path /index.md -body "# Hello"
//	demarkus-publish -root /srv/site -path /index.md < file.md
//	cat file.md | demarkus-publish -root /srv/site -path /index.md
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
	"github.com/latebit-io/demarkus/server/store"
)

// exitNotSynced is the status for a publish that is current but whose
// directory sync, or notice to a running server, failed.
const exitNotSynced = 2

func main() {
	root := flag.String("root", "", "content directory (same as DEMARKUS_ROOT)")
	path := flag.String("path", "", "document path (e.g. /index.md)")
	body := flag.String("body", "", "document content (reads stdin if empty)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: demarkus-publish [options]\n\n")
		fmt.Fprintf(os.Stderr, "Publish a document directly to the versioned store on disk.\n")
		fmt.Fprintf(os.Stderr, "Reads from stdin if -body is not provided.\n\n")
		fmt.Fprintf(os.Stderr, "Exit status: 0 published or unchanged, 1 failed, %d published but the\n", exitNotSynced)
		fmt.Fprintf(os.Stderr, "directory sync or the notice to a running server failed (the version is current).\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *root == "" {
		*root = os.Getenv("DEMARKUS_ROOT")
	}
	if *root == "" {
		fmt.Fprintf(os.Stderr, "error: -root or DEMARKUS_ROOT is required\n")
		os.Exit(1)
	}
	if *path == "" {
		fmt.Fprintf(os.Stderr, "error: -path is required\n")
		os.Exit(1)
	}
	for _, r := range *path {
		if r == 0 || (r < 32 && r != '\t') || r == 127 {
			fmt.Fprintf(os.Stderr, "error: -path contains control characters\n")
			os.Exit(1)
		}
	}
	*path = pathpkg.Clean(*path)
	if !strings.HasPrefix(*path, "/") {
		fmt.Fprintf(os.Stderr, "error: -path must start with \"/\" (e.g. /index.md)\n")
		os.Exit(1)
	}
	if *path == "/" {
		fmt.Fprintf(os.Stderr, "error: -path must be a document path, not \"/\"\n")
		os.Exit(1)
	}
	if protocol.IsReservedHashPath(*path) {
		fmt.Fprintf(os.Stderr, "error: /sha256-<hash> paths are reserved\n")
		os.Exit(1)
	}

	var content []byte
	if *body != "" {
		content = []byte(*body)
	} else {
		var err error
		content, err = io.ReadAll(io.LimitReader(os.Stdin, protocol.MaxBodyLength+1))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading stdin: %v\n", err)
			os.Exit(1)
		}
	}

	if int64(len(content)) > protocol.MaxBodyLength {
		fmt.Fprintf(os.Stderr, "error: content exceeds %d byte limit\n", protocol.MaxBodyLength)
		os.Exit(1)
	}
	if len(content) == 0 {
		fmt.Fprintf(os.Stderr, "error: empty content\n")
		os.Exit(1)
	}

	os.Exit(publish(store.New(*root), *path, content))
}

func publish(s *store.Store, path string, content []byte) (exit int) {
	unsettled := finishInterrupted(s, path)
	if !storefmt.Committed(unsettled) {
		fmt.Fprintf(os.Stderr, "error: %v\n", unsettled)
		return 1
	}
	doc, err := s.Write(path, content, nil)
	switch {
	case storefmt.Committed(err):
		if err = errors.Join(err, notifyServer(s)); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
			exit = exitNotSynced
		}
		fmt.Fprintf(os.Stderr, "published %s v%d\n", path, doc.Version)
		return exit
	case errors.Is(err, storefmt.ErrNotModified) && doc != nil:
		fmt.Fprintf(os.Stderr, "unchanged (v%d)\n", doc.Version)
	case errors.Is(err, storefmt.ErrNotModified):
		fmt.Fprintf(os.Stderr, "unchanged\n")
	default:
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if unsettled == nil {
		unsettled = notifyMissed(s, path)
	}
	if unsettled != nil {
		return exitNotSynced
	}
	return 0
}

func notifyMissed(s *store.Store, path string) error {
	marked, err := s.MarkedSince(path)
	if err == nil && !marked {
		err = notifyServer(s)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	return err
}

func finishInterrupted(s *store.Store, path string) error {
	finished, err := s.FinishInterrupted(path)
	if finished != nil {
		fmt.Fprintf(os.Stderr, "finished an interrupted publish of %s as v%d\n", path, finished.Version)
		err = errors.Join(err, notifyServer(s))
	}
	aside := errors.Is(err, store.ErrSetAside)
	if err != nil && (aside || storefmt.Committed(err)) {
		fmt.Fprintf(os.Stderr, "warning: interrupted publish: %v\n", err)
	}
	if aside {
		return nil
	}
	return err
}

func notifyServer(s *store.Store) error {
	if err := s.MarkChanged(); err != nil {
		return fmt.Errorf("%w: a running server serves the old index until restarted: %w", storefmt.ErrCommittedNotSynced, err)
	}
	return nil
}
