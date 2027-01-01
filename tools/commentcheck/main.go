package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	if err := run(".", os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "commentcheck:", err)
		os.Exit(1)
	}
}

func run(dir string, out io.Writer) error {
	repo, err := openRepo(dir)
	if err != nil {
		return err
	}
	changed, err := repo.changedFiles()
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(changed))
	for path := range changed {
		if strings.HasSuffix(path, ".go") && !strings.Contains("/"+path, "/testdata/") {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)

	total, optional := 0, 0
	for _, path := range paths {
		file := filepath.Join(repo.root, path)
		if info, err := os.Lstat(file); err != nil {
			return err
		} else if !info.Mode().IsRegular() {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		touched, found, err := check(path, src, changed[path])
		if err != nil {
			return err
		}
		total += touched
		optional += len(found)
		for _, f := range found {
			if _, err := fmt.Fprintf(out, "%s:%d: optional comment: %s\n", path, f.line, f.text); err != nil {
				return err
			}
		}
	}
	if optional > 0 {
		return errors.New("remove the comments that no compiler, linter or AGENTS.md rule requires")
	}
	_, err = fmt.Fprintf(out, "✓ every touched Go comment is required (%d)\n", total)
	return err
}
