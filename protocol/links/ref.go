package links

import (
	"net/url"
	pathpkg "path"
	"strings"
)

// Ref is a link destination, relative or absolute.
type Ref struct {
	name     string
	relative bool
}

// ParseRef reads dest; what names no document is External.
func ParseRef(dest string) Ref {
	dest, _, _ = strings.Cut(dest, "#")
	dest, _, _ = strings.Cut(dest, "?")
	if strings.HasPrefix(dest, "//") {
		dest = strings.TrimSuffix(markScheme, "//") + dest
	}
	if len(dest) >= len(markScheme) && strings.EqualFold(dest[:len(markScheme)], markScheme) {
		target, err := ParseMark(dest)
		if err != nil {
			return Ref{}
		}
		return Ref{name: target.AuthorityURL() + cleanPath("", target.Path)}
	}
	if dest == "" || dest[0] != '/' && isAbsoluteURL(dest) {
		return Ref{}
	}
	if decoded, err := url.PathUnescape(dest); err == nil {
		dest = decoded
	}
	if strings.HasPrefix(dest, "/") {
		return Ref{name: cleanPath("", dest)}
	}
	return Ref{name: dest, relative: true}
}

// Clone frees r from the string it was read from.
func (r Ref) Clone() Ref { return Ref{name: strings.Clone(r.name), relative: r.relative} }

// External reports whether r names no Mark document.
func (r Ref) External() bool { return r.name == "" }

// In is the document r names when written in docPath.
func (r Ref) In(docPath string) string {
	if !r.relative {
		return r.name
	}
	return cleanPath(docPath, r.name)
}

// Document is In without a directory's trailing slash.
func (r Ref) Document(docPath string) string {
	name := r.In(docPath)
	if len(name) > 1 {
		return strings.TrimSuffix(name, "/")
	}
	return name
}

// Names reports whether r, written in docPath, has Document target.
func (r Ref) Names(docPath, target string) bool {
	if r.External() {
		return false
	}
	if !r.relative {
		return r.Document("") == target
	}
	if base := pathpkg.Base(r.name); base != "." && base != ".." && base != pathpkg.Base(target) {
		return false
	}
	return r.Document(docPath) == target
}
