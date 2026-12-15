package config

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

const consultFirstFile = "plugin-knowledge.consult-first"

type liveSource struct {
	name  string
	tools []*regexp.Regexp
}

// ConsultList is the brand's and user's live sources.
type ConsultList struct{ sources []liveSource }

// Empty reports no source listed.
func (l ConsultList) Empty() bool { return len(l.sources) == 0 }

// Names lists each source once, in order.
func (l ConsultList) Names() []string {
	var names []string
	for _, s := range l.sources {
		if !slices.Contains(names, s.name) {
			names = append(names, s.name)
		}
	}
	return names
}

// Match names the first source listing one of names.
func (l ConsultList) Match(names []string) string {
	for _, s := range l.sources {
		for _, re := range s.tools {
			if slices.ContainsFunc(names, re.MatchString) {
				return s.name
			}
		}
	}
	return ""
}

func (l *ConsultList) add(name string, patterns ...string) error {
	s := liveSource{name: name}
	for _, p := range patterns {
		re, err := regexp.Compile("^(?:" + p + ")$")
		if err != nil {
			return fmt.Errorf("consult-first source %q: %w", name, err)
		}
		s.tools = append(s.tools, re)
	}
	l.sources = append(l.sources, s)
	return nil
}

// ConsultSources compiles brand and user live sources; none when off.
func ConsultSources(b *Brand) (ConsultList, error) {
	var list ConsultList
	if IsOff(os.Getenv("DEMARKUS_CONSULT_FIRST")) {
		return list, nil
	}
	lines, err := Records(consultFirstFile)
	if err != nil || (len(lines) == 1 && IsOff(lines[0])) {
		return list, err
	}
	for _, s := range b.ConsultFirst {
		if err := list.add(s.Source, s.Tools...); err != nil {
			return ConsultList{}, err
		}
	}
	for _, line := range lines {
		name, pattern, _ := strings.Cut(line, ":")
		name, pattern = strings.TrimSpace(name), strings.TrimSpace(pattern)
		if name == "" || pattern == "" {
			return ConsultList{}, fmt.Errorf("%s: %q: want \"Source: pattern\"", consultFirstFile, line)
		}
		if err := list.add(name, pattern); err != nil {
			return ConsultList{}, err
		}
	}
	return list, nil
}
