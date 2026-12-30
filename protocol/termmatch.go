package protocol

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// TermMatches reports whether title or tags match lowercase, non-empty term.
func TermMatches(title string, tags []string, term string) bool {
	return containsLower(title, term) || slices.ContainsFunc(tags, func(tag string) bool { return tagMatches(tag, term) })
}

func tagMatches(tag, term string) bool {
	if strings.EqualFold(tag, term) {
		return true
	}
	if _, value, axis := strings.Cut(tag, ":"); axis {
		tag = value
	}
	if strings.IndexByte(tag, '-') < 0 {
		return false
	}
	start := 0
	for end := range len(tag) + 1 {
		if end < len(tag) && tag[end] != '-' {
			continue
		}
		if end > start && strings.EqualFold(tag[start:end], term) {
			return true
		}
		start = end + 1
	}
	return strings.EqualFold(tag, term)
}

func containsLower(s, term string) bool {
	if !isASCII(s) {
		return strings.Contains(strings.ToLower(s), term)
	}
	for start := 0; start+len(term) <= len(s); start++ {
		if equalLowerASCII(s[start:start+len(term)], term) {
			return true
		}
	}
	return false
}

func equalLowerASCII(s, term string) bool {
	for index := range len(s) {
		c := s[index]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != term[index] {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for index := range len(s) {
		if s[index] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
