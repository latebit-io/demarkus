package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

var (
	directive     = regexp.MustCompile(`^(//(go:|lint:|gosec:|revive:|gocyclo:|line |export |nolint\b|\s*nolint:[a-z]|\s*#nosec\b)|/\*line )`)
	exampleOutput = regexp.MustCompile(`(?i)^\s*(unordered )?output:`)
	undocumented  = []string{"Error", "Read", "ServeHTTP", "String", "Unwrap", "Write"}
)

type finding struct {
	line int
	text string
}

type source struct {
	file  *ast.File
	fset  *token.FileSet
	lines []string
	test  bool
}

func check(path string, src []byte, changed touched) (count int, optional []finding, err error) {
	s := source{fset: token.NewFileSet(), lines: strings.Split(string(src), "\n"), test: strings.HasSuffix(path, "_test.go")}
	s.file, err = parser.ParseFile(s.fset, path, src, parser.ParseComments)
	if err != nil {
		return 0, nil, err
	}
	if ast.IsGenerated(s.file) {
		return 0, nil, nil
	}
	required := s.requiredDocs()
	starts, ends := s.discardLines()
	for _, group := range s.file.Comments {
		first, last := s.line(group.Pos()), s.line(group.End())
		alone := s.standalone(group)
		if !changed.covers(first, last, alone) {
			continue
		}
		count++
		if required[group] || starts[first] || ends[first] || alone && starts[last+1] || toolText(group) {
			continue
		}
		optional = append(optional, finding{first, strings.TrimSpace(s.lines[first-1])})
	}
	return count, optional, nil
}

func (s *source) line(pos token.Pos) int { return s.fset.PositionFor(pos, false).Line }

func (s *source) standalone(group *ast.CommentGroup) bool {
	pos := s.fset.PositionFor(group.Pos(), false)
	return strings.TrimSpace(s.lines[pos.Line-1][:pos.Column-1]) == ""
}

func toolText(group *ast.CommentGroup) bool {
	return deprecation(group) || !slices.ContainsFunc(group.List, func(c *ast.Comment) bool { return !directive.MatchString(c.Text) })
}

func (s *source) requiredDocs() map[*ast.CommentGroup]bool {
	docs := map[*ast.CommentGroup]bool{}
	linted := !s.test && s.file.Name.Name != "main"
	for _, decl := range s.file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			docs[d.Doc] = linted && documentedFunc(d)
			if s.test && d.Recv == nil && strings.HasPrefix(d.Name.Name, "Example") {
				docs[s.exampleOutput(d)] = true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				requireSpec(docs, d, spec, linted)
			}
		}
	}
	delete(docs, nil)
	return docs
}

func (s *source) exampleOutput(d *ast.FuncDecl) *ast.CommentGroup {
	var last *ast.CommentGroup
	for _, group := range s.file.Comments {
		if d.Body != nil && group.Pos() > d.Body.Lbrace && group.End() <= d.Body.Rbrace {
			last = group
		}
	}
	if !exampleOutput.MatchString(last.Text()) {
		return nil
	}
	return last
}

func deprecation(doc *ast.CommentGroup) bool { return strings.HasPrefix(doc.Text(), "Deprecated: ") }

func documents(doc *ast.CommentGroup) bool { return doc.Text() != "" && !deprecation(doc) }

func documentedFunc(d *ast.FuncDecl) bool {
	if !d.Name.IsExported() {
		return false
	}
	return d.Recv == nil || exportedReceiver(d.Recv.List[0].Type) && !slices.Contains(undocumented, d.Name.Name)
}

func requireSpec(docs map[*ast.CommentGroup]bool, d *ast.GenDecl, spec ast.Spec, linted bool) {
	switch v := spec.(type) {
	case *ast.ImportSpec:
		if v.Path.Value == `"C"` {
			docs[d.Doc], docs[v.Doc] = true, true
		}
	case *ast.TypeSpec:
		if !linted || !v.Name.IsExported() {
			return
		}
		if documents(v.Doc) {
			docs[v.Doc] = true
		} else {
			docs[d.Doc] = true
		}
	case *ast.ValueSpec:
		if !linted || !slices.ContainsFunc(v.Names, (*ast.Ident).IsExported) {
			return
		}
		if documents(d.Doc) {
			docs[d.Doc] = true
		} else {
			docs[v.Doc] = true
		}
	}
}

func exportedReceiver(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return exportedReceiver(t.X)
	case *ast.ParenExpr:
		return exportedReceiver(t.X)
	case *ast.IndexExpr:
		return exportedReceiver(t.X)
	case *ast.IndexListExpr:
		return exportedReceiver(t.X)
	case *ast.Ident:
		return t.IsExported()
	}
	return true
}

func (s *source) discardLines() (starts, ends map[int]bool) {
	starts, ends = map[int]bool{}, map[int]bool{}
	ast.Inspect(s.file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		_, call := assign.Rhs[len(assign.Rhs)-1].(*ast.CallExpr)
		last, ident := assign.Lhs[len(assign.Lhs)-1].(*ast.Ident)
		if call && ident && last.Name == "_" {
			starts[s.line(assign.Pos())], ends[s.line(assign.End())] = true, true
		}
		return true
	})
	return starts, ends
}
