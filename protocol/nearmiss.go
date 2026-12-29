package protocol

import (
	"cmp"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// NearMiss is a left-out section and its subject term count.
type NearMiss struct {
	Terms        int
	Path, Anchor string
}

// FormatNearMisses writes a left-out-closest header value.
func FormatNearMisses(misses []NearMiss) string {
	fields := make([]string, len(misses))
	for i, m := range misses {
		fields[i] = strconv.Itoa(m.Terms) + ":" + (&url.URL{Path: m.Path, Fragment: m.Anchor}).String()
	}
	return strings.Join(fields, " ")
}

// ParseNearMisses reads a left-out-closest header value.
func ParseNearMisses(value string) ([]NearMiss, error) {
	var misses []NearMiss
	for field := range strings.FieldsSeq(value) {
		count, location, _ := strings.Cut(field, ":")
		terms, err := strconv.Atoi(count)
		if err != nil || terms < 1 {
			return nil, fmt.Errorf("left-out-closest: term count in %q", field)
		}
		rawPath, rawAnchor, _ := strings.Cut(location, "#")
		path, pathErr := url.PathUnescape(rawPath)
		anchor, anchorErr := url.PathUnescape(rawAnchor)
		if err := cmp.Or(pathErr, anchorErr, ValidateRequestPath(path)); err != nil {
			return nil, fmt.Errorf("left-out-closest: %w", err)
		}
		if strings.ContainsFunc(anchor, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return nil, fmt.Errorf("left-out-closest: anchor %q", anchor)
		}
		misses = append(misses, NearMiss{Terms: terms, Path: path, Anchor: anchor})
	}
	return misses, nil
}
