package main

import (
	"fmt"
	"regexp"
	"strings"
)

type consultSource struct {
	Source string   `json:"source"`
	Tools  []string `json:"tools"`
}

var consultSourceRE = regexp.MustCompile(`^[\pL\pN][\pL\pN .&/+'-]{0,39}$`)

func validateConsultFirst(b *brand, base *target) error {
	if len(b.ConsultFirst) > 0 && base.Surface != "knowledge" {
		return fmt.Errorf("brand %q: consult_first applies to knowledge bases only", b.Name)
	}
	seen := map[string]bool{}
	for _, s := range b.ConsultFirst {
		if !consultSourceRE.MatchString(s.Source) || seen[s.Source] {
			return fmt.Errorf("brand %q: consult_first source %q must be a unique plain name of at most 40 characters", b.Name, s.Source)
		}
		seen[s.Source] = true
		if len(s.Tools) == 0 {
			return fmt.Errorf("brand %q: consult_first source %q needs at least one tool pattern", b.Name, s.Source)
		}
		for _, pattern := range s.Tools {
			if _, err := regexp.Compile("^(?:" + pattern + ")$"); err != nil || pattern == "" {
				return fmt.Errorf("brand %q: consult_first tool pattern %q must be a Go regular expression", b.Name, pattern)
			}
		}
	}
	return nil
}

func consultReadme(b *brand, base *target) string {
	if len(b.ConsultFirst) == 0 {
		return ""
	}
	turn := "turn"
	if base.Harness == "cursor" {
		turn = "prompt"
	}
	names := make([]string, len(b.ConsultFirst))
	for i, s := range b.ConsultFirst {
		names[i] = s.Source
	}
	return fmt.Sprintf(`
Consult first: each %s, the first call to %s is refused
unless the knowledge system was read in that %s; after that one
refusal its calls pass. DEMARKUS_CONSULT_FIRST=off, or "off" in
~/.demarkus/plugin-knowledge.consult-first, turns the check off.
`, turn, strings.Join(names, ", "), turn)
}
