package links

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
)

// Target is a parsed mark:// URL. Dialing needs a port and identity omits the
// default one (ADR 0005), so both forms come from this one parse.
type Target struct {
	Path string // decoded request path, "/" when the URL has none

	hostname    string // as written, without IPv6 brackets
	port        int
	escapedPath string
}

// ParseMark parses a mark:// URL. Query, fragment and userinfo are dropped:
// none of them reaches a request or names a node. Errors say what is wrong
// and leave naming the failure ("invalid URL: ...") to the caller.
func ParseMark(raw string) (Target, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Target{}, err
	}
	return targetOf(u)
}

func targetOf(u *url.URL) (Target, error) {
	var err error
	if u.Scheme != protocol.ALPN {
		return Target{}, fmt.Errorf("unsupported scheme: %s (expected mark://)", u.Scheme)
	}
	hostname := u.Hostname()
	if hostname == "" {
		return Target{}, errors.New("authority host is required")
	}
	port := protocol.DefaultPort
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return Target{}, fmt.Errorf("port %q must be between 1 and 65535", p)
		}
	}
	target := Target{Path: u.Path, hostname: hostname, port: port, escapedPath: u.EscapedPath()}
	if target.Path == "" {
		target.Path, target.escapedPath = "/", "/"
	}
	return target, nil
}

// DialHost is the lowercase host:port to open a connection to.
func (t Target) DialHost() string {
	return net.JoinHostPort(strings.ToLower(t.hostname), strconv.Itoa(t.port))
}

// Hostname is the lowercase host without port or IPv6 brackets. The broker
// routes it as a world name.
func (t Target) Hostname() string { return strings.ToLower(t.hostname) }

// AuthorityURL is the identity of the server: mark://host in lowercase, with
// a port only when it is not the default (ADR 0005, ADR 0018).
func (t Target) AuthorityURL() string {
	host := strings.ToLower(t.hostname)
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if t.port != protocol.DefaultPort {
		host += ":" + strconv.Itoa(t.port)
	}
	return markScheme + host
}

// NodeURL is the graph identity of the document.
func (t Target) NodeURL() string { return t.AuthorityURL() + t.escapedPath }

// AuthorityURL builds a server identity from host[:port]. A host that does
// not parse is returned as written, so a caller never loses what it was given.
func AuthorityURL(host string) string {
	target, err := ParseMark(markScheme + host)
	if err != nil {
		return markScheme + host
	}
	return target.AuthorityURL()
}

// DialHost parses raw and returns only the address to dial, for callers that
// name a server rather than a document.
func DialHost(raw string) (string, error) {
	target, err := ParseMark(raw)
	if err != nil {
		return "", err
	}
	return target.DialHost(), nil
}

// ScopePath validates a decoded path before normalizing its scope.
func ScopePath(raw string) (string, error) {
	if err := protocol.ValidateRequestPath(raw); err != nil {
		return "", err
	}
	if storefmt.ContainsDotDot(raw) {
		return "", fmt.Errorf("invalid path %q: traversal", raw)
	}
	return storefmt.ScopePath(raw), nil
}

// DirectoryBase resolves children from a canonical directory path.
func DirectoryBase(raw string) (string, error) {
	target, err := ParseMark(raw)
	if err != nil {
		return "", err
	}
	scope, err := ScopePath(target.Path)
	if err != nil {
		return "", err
	}
	dir := url.URL{Path: strings.TrimSuffix(scope, "/") + "/"}
	return target.AuthorityURL() + dir.EscapedPath(), nil
}
