package protocol

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"
)

// Grant is what a caller in the server's own process verified for an
// identity: it rides the request context in place of a token and never
// crosses the wire, so no request from the network can put one there.
type Grant struct {
	// Label names the writer in the audit log, as a token's label would.
	Label string
	// User is the person the grant's issuer verified. A write under the
	// grant stores it as MetaUser in place of whatever the request carried;
	// empty, for a service, stores none.
	User string
	// Paths is the glob scope, in the token file's pattern language; none
	// grants no write.
	Paths []string
	// Expires is when the credential behind the grant lapses: a WATCH
	// served under it ends unauthorized then. Zero never lapses.
	Expires time.Time
	// Govern lets the grant write governance documents on a world that
	// restricts them (storefmt.IsGovernancePath); Paths still bound it.
	Govern bool
	// Graph lets the grant write generated graph data
	// (storefmt.GeneratedGraphTarget): derived by its holder, never authored.
	// Paths still bound it.
	Graph bool
	Prune bool
}

// GovernancePrefix holds the documents that steer every writer: publish
// policy, layout, style guide, world descriptor.
const GovernancePrefix = "/.well-known/demarkus/"

// OpGovern is the token operation that writes governance documents on a
// world that restricts them; publish does not imply it, nor it publish.
const OpGovern = "govern"

// OpPrune is the token operation that permits setting retention.
const OpPrune = "prune"

// Gate admits one request a bearer listener read: the grant to serve it
// under, or a refusal (ErrNotPermitted, else unauthorized).
type Gate func(ctx context.Context, req Request) (Grant, error)

// ErrNotPermitted is a gate's refusal of a verified caller the world does
// not admit, answered not-permitted; any other refusal is unauthorized.
var ErrNotPermitted = errors.New("not permitted on this world")

type grantKey struct{}

// WithGrant attaches g to ctx for the request it serves.
func WithGrant(ctx context.Context, g Grant) context.Context {
	return context.WithValue(ctx, grantKey{}, g)
}

// GrantFrom returns the grant on ctx, if one was attached.
func GrantFrom(ctx context.Context) (Grant, bool) {
	g, ok := ctx.Value(grantKey{}).(Grant)
	return g, ok
}

// ValidatePathPattern checks a token or grant path pattern: path.Match
// syntax plus at most one ** wildcard, written /** (trailing) or /**/ (infix).
// Every producer of a pattern validates here so a typo fails at load.
func ValidatePathPattern(pattern string) error {
	if n := strings.Count(pattern, "**"); n > 1 {
		return errors.New("only one ** wildcard is supported per pattern")
	} else if n == 1 {
		stripped := strings.ReplaceAll(pattern, "/**/", "/")
		stripped = strings.TrimSuffix(stripped, "/**")
		if strings.Contains(stripped, "**") {
			return errors.New("** must be delimited by slashes (use /** or /**/)")
		}
	}
	clean := strings.ReplaceAll(pattern, "**", "placeholder")
	_, err := path.Match(clean, clean)
	return err
}

// MatchesAnyPath reports whether p matches a pattern: path.Match, plus one
// ** as /** (anything under) or /**/ (any depth between) after a literal
// prefix; read protection and grants rely on that, so it stays literal.
func MatchesAnyPath(patterns []string, p string) bool {
	for _, pattern := range patterns {
		if matchPath(pattern, p) {
			return true
		}
	}
	return false
}

func matchPath(pattern, p string) bool {
	if !strings.Contains(pattern, "**") {
		matched, err := path.Match(pattern, p)
		return err == nil && matched
	}
	if prefix, ok := strings.CutSuffix(pattern, "/**"); ok {
		return strings.HasPrefix(p, prefix+"/")
	}
	prefix, suffix, ok := strings.Cut(pattern, "/**/")
	if !ok || !strings.HasPrefix(p, prefix+"/") {
		return false
	}
	// The suffix may span segments (/**/sub/*.md): try every tail that
	// starts on a segment boundary.
	remaining := p[len(prefix)+1:]
	for i := range len(remaining) {
		if i > 0 && remaining[i-1] != '/' {
			continue
		}
		if matched, err := path.Match(suffix, remaining[i:]); err == nil && matched {
			return true
		}
	}
	return false
}
