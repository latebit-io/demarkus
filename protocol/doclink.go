package protocol

import (
	"cmp"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// DocLink is one kind of link; empty Rel means body.
type DocLink struct {
	Rel    string
	Count  int
	Anchor string
	Label  string
}

// Absorb adds a repeat of the link to its count.
func (l *DocLink) Absorb(next DocLink) {
	l.Count += next.Count
	if l.Label == "" && (next.Label != "" || l.Anchor == "") {
		l.Label, l.Anchor = next.Label, next.Anchor
	}
}

// FormatDocLinks writes a Links cell (SPEC 6.7).
func FormatDocLinks(links []DocLink) string {
	fields := make([]string, len(links))
	for i, l := range links {
		fields[i] = strconv.Itoa(l.Count) + ":" + escapeField(l.Rel) + ":" + escapeField(l.Anchor) + ":" + escapeField(l.Label)
	}
	return strings.Join(fields, " ")
}

// ParseDocLinks reads a Links cell, dropping invalid predicates.
func ParseDocLinks(value string) ([]DocLink, error) {
	var links []DocLink
	for field := range strings.FieldsSeq(value) {
		parts := strings.Split(field, ":")
		if len(parts) < 4 {
			return nil, fmt.Errorf("links: field %q", field)
		}
		count, err := strconv.Atoi(parts[0])
		if err != nil || count < 1 {
			return nil, fmt.Errorf("links: count in %q", field)
		}
		rel, relErr := url.PathUnescape(parts[1])
		anchor, anchorErr := url.PathUnescape(parts[2])
		label, labelErr := url.PathUnescape(parts[3])
		if err := cmp.Or(relErr, anchorErr, labelErr); err != nil {
			return nil, fmt.Errorf("links: %w", err)
		}
		if rel != "" && !IsValidMetaKey(rel) {
			continue
		}
		links = append(links, DocLink{Rel: rel, Count: count, Anchor: anchor, Label: label})
	}
	return links, nil
}

func escapeField(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
