package facts

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var wrappers = map[string]bool{"sudo": true, "doas": true, "env": true, "exec": true, "nohup": true, "time": true,
	"nice": true, "timeout": true, "xargs": true, "stdbuf": true, "command": true}

var describes = regexp.MustCompile(`^-[A-Za-z]*[vV]`)

var commandScript = regexp.MustCompile(`^-[a-zA-Z]*c[a-zA-Z]*$`)

var numericArg = regexp.MustCompile(`^\d[0-9.]*[smhd]?$`)

func commandWords(tokens []string) []string {
	for len(tokens) > 0 {
		name := strings.ToLower(filepath.Base(tokens[0]))
		switch {
		case isEnvAssignment(tokens[0]):
			tokens = tokens[1:]
		case wrappers[name]:
			tokens = tokens[1:]
			for len(tokens) > 0 && (strings.HasPrefix(tokens[0], "-") || numericArg.MatchString(tokens[0])) {
				if name == "command" && describes.MatchString(tokens[0]) {
					return nil
				}
				tokens = tokens[1:]
			}
		default:
			return tokens
		}
	}
	return tokens
}

type programs [][]string

// Runs identifies commands without executing shell input.
func Runs(command string, names ...[]string) (string, error) {
	return programs(names).find(command, 0)
}

func (names programs) find(script string, depth int) (string, error) {
	if depth > 3 {
		return "", errors.New("shell script too nested to check")
	}
	f, err := syntax.NewParser(syntax.KeepComments(true)).Parse(strings.NewReader(script), "")
	if err != nil {
		f, err = syntax.NewParser(syntax.Variant(syntax.LangZsh), syntax.KeepComments(true)).Parse(strings.NewReader(script), "")
	}
	if err != nil {
		return "", errors.New("unparseable shell command")
	}
	var found string
	syntax.Walk(f, func(node syntax.Node) bool {
		if found != "" {
			return false
		}
		var issue error
		switch n := node.(type) {
		case *syntax.CallExpr:
			words := make([]string, len(n.Args))
			for i, arg := range n.Args {
				words[i] = wordText(arg.Parts)
			}
			found, issue = names.call(commandWords(words), depth)
		case *syntax.Comment:
			if strings.ContainsAny(n.Text, ";&|$\x60") {
				found, issue = names.find("echo "+n.Text, depth+1)
			}
		}
		if issue != nil && err == nil {
			err = issue
		}
		return found == ""
	})
	return found, err
}

func wordText(parts []syntax.WordPart) string {
	var word strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			word.WriteString(strings.ReplaceAll(p.Value, "\\", ""))
		case *syntax.SglQuoted:
			word.WriteString(p.Value)
		case *syntax.DblQuoted:
			word.WriteString(wordText(p.Parts))
		}
	}
	return word.String()
}

func (names programs) call(words []string, depth int) (string, error) {
	if len(words) == 0 {
		return "", nil
	}
	words[0] = strings.ToLower(filepath.Base(words[0]))
	for _, name := range names {
		if hasPrefix(words, name) {
			return strings.Join(name, " "), nil
		}
	}
	switch words[0] {
	case "eval":
		return names.find(strings.Join(words[1:], " "), depth+1)
	case "sh", "bash", "zsh", "dash", "ksh":
		for i := 1; i+1 < len(words); i++ {
			if commandScript.MatchString(words[i]) {
				return names.find(words[i+1], depth+1)
			}
		}
	}
	return "", nil
}
