// Package render writes the markdown bodies of LIST, LOOKUP and VERSIONS
// responses. The server renders with it and clients and test fakes reuse it,
// so a parser is always tested against what the wire really carries.
package render

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/protocol"
)

var escaper = strings.NewReplacer(
	`\`, `\\`,
	`[`, `\[`, `]`, `\]`,
	`(`, `\(`, `)`, `\)`,
	`*`, `\*`, `_`, `\_`,
	"`", "\\`", `~`, `\~`,
	`#`, `\#`, `|`, `\|`,
)

var lineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// escapable is every byte Escape puts a backslash before.
const escapable = `\[]()*_` + "`~#|"

// Escape makes s literal markdown text.
func Escape(s string) string {
	return escaper.Replace(s)
}

// EscapeCell is Escape for a table cell: a line break of any form becomes
// one space, since a raw one would end the row.
func EscapeCell(s string) string {
	return escaper.Replace(lineBreaks.Replace(s))
}

// Unescape reverses Escape.
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(escapable, s[i+1]) >= 0 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// EscapePath escapes one path or path segment for a link destination.
func EscapePath(s string) string {
	return url.PathEscape(s)
}

// IndexHeading opens a LIST page; a directory path always shows a trailing slash.
func IndexHeading(dirPath string) string {
	if dirPath != "/" && !strings.HasSuffix(dirPath, "/") {
		dirPath += "/"
	}
	return "\n# Index of " + Escape(dirPath) + "\n\n"
}

// EntryLine is one LIST entry; a directory carries a trailing slash.
func EntryLine(name string, isDir bool) string {
	display, link := Escape(name), EscapePath(name)
	if isDir {
		return "- [" + display + "/](" + link + "/)\n"
	}
	return "- [" + display + "](" + link + ")\n"
}

// LookupRow is one LOOKUP match. Anchor and Snippet are body mode only;
// Pins only when the request asked for them.
type LookupRow struct {
	Path       string
	Anchor     string
	Importance float64
	Title      string
	Tags       []string
	Snippet    string
	Pins       []string
	Links      []protocol.DocLink
	Terms      int
}

// Columns names the optional LOOKUP columns, which follow Tags in this order.
type Columns struct {
	Snippet bool // body and similar mode
	Pins    bool // the request carried pins: true
	Links   bool
}

// LookupHeading opens a LOOKUP result.
func LookupHeading(query, scope string) string {
	return "\n# Lookup matches for \"" + Escape(query) + "\" in " + Escape(scope) + "\n\n"
}

// LookupHeader is the table header and separator.
func LookupHeader(c Columns) string {
	header, separator := "| Path | Importance | Title | Tags |", "|------|------------|-------|------|"
	if c.Snippet {
		header, separator = header+" Snippet |", separator+"---------|"
	}
	if c.Pins {
		header, separator = header+" Pins |", separator+"------|"
	}
	if c.Links {
		header, separator = header+" Links |", separator+"-------|"
	}
	return header + "\n" + separator + "\n"
}

// JoinRow renders already escaped cells as one table line, no newline.
func JoinRow(cells []string) string {
	return "| " + strings.Join(cells, " | ") + " |"
}

// Location is the escaped path, then the anchor as sent.
func Location(path, anchor string) string {
	if anchor == "" {
		return EscapeCell(path)
	}
	return EscapeCell(path) + "#" + anchor
}

// LookupRowLine renders one match as a table line.
func LookupRowLine(row *LookupRow, c Columns) string {
	cells := []string{
		Location(row.Path, row.Anchor),
		strconv.FormatFloat(row.Importance, 'f', 2, 64),
		EscapeCell(row.Title),
		EscapeCell(strings.Join(row.Tags, ", ")),
	}
	if c.Snippet {
		cells = append(cells, EscapeCell(row.Snippet))
	}
	if c.Pins {
		cells = append(cells, EscapeCell(strings.Join(row.Pins, ", ")))
	}
	if c.Links {
		cells = append(cells, EscapeCell(protocol.FormatDocLinks(row.Links)))
	}
	return JoinRow(cells) + "\n"
}

// VersionsHeading opens a VERSIONS body.
func VersionsHeading(docPath string) string {
	return "\n# Version History: " + Escape(docPath) + "\n\n"
}

// VersionLine is one VERSIONS entry, newest first in a real response.
func VersionLine(docPath string, version int, modified time.Time) string {
	return fmt.Sprintf("- [v%d](%s/v%d) - %s\n", version, EscapePath(docPath), version, modified.Format(time.RFC3339))
}
