package fetch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/quic-go/quic-go"
)

// Every request names its server as Host (host:port for a direct client, a
// world name behind the broker) and may carry a capability Token. An empty
// Token sends no auth.

// FetchRequest reads one document.
type FetchRequest struct { //nolint:revive // named for the FETCH verb; fetch.Request would not say which of seven
	Host, Path, Token string
	// IfNoneMatch makes the read conditional for callers that track freshness
	// themselves; a match answers not-modified with an empty body.
	IfNoneMatch string
}

// ListRequest reads one page of a directory listing.
type ListRequest struct {
	Host, Path, Token string
	// IncludeArchived also lists archived documents and the directories that
	// hold nothing else.
	IncludeArchived bool
	// Cursor continues the same directory and archive mode listing.
	Cursor string
	// PageSize caps the entries returned; zero leaves it to the server.
	PageSize int
}

// VersionsRequest reads a document's version history.
type VersionsRequest struct {
	Host, Path, Token string
}

// LookupRequest queries the catalog under Scope. Query is required; zero
// values of the rest are omitted so the server applies its own defaults.
type LookupRequest struct {
	Host, Scope, Token string
	Query              string
	Filter             string // comma separated key=value predicates
	Limit              int    // max results; <= 0 lets the server choose
	Match              string // MatchCatalog (default), MatchBody or MatchSimilar
	Body               string // MatchSimilar: the draft the server judges
	Pins               bool   // ask for the Pins column; an older server omits it
	Weak               bool   // MatchBody: ask for weak rows too
}

// BasedOn reports whether a LOOKUP filter has a based-on clause, for a
// caller deciding whether to ask for pins.
func BasedOn(filter string) bool { return filtersBy(filter, "based-on") }

// LinksTo reports a links-to or relates-to clause in filter.
func LinksTo(filter string) bool {
	return filtersBy(filter, "links-to") || filtersBy(filter, "relates-to")
}

func filtersBy(filter, name string) bool {
	for clause := range strings.SplitSeq(filter, ",") {
		key, _, _ := strings.Cut(clause, "=")
		if strings.TrimSpace(key) == name {
			return true
		}
	}
	return false
}

// WriteRequest is a PUBLISH or an APPEND. ExpectedVersion is the optimistic
// lock: 0 creates only, above 0 must equal the current version, below 0 skips
// the check (PUBLISH only). The zero value therefore never overwrites.
type WriteRequest struct {
	Host, Path, Token string
	Body              string
	ExpectedVersion   int
	Metadata          map[string]string // publisher metadata; not modified
}

// ArchiveRequest archives one document.
type ArchiveRequest struct {
	Host, Path, Token string
}

// Request is the FETCH this read encodes.
func (r FetchRequest) Request() (protocol.Request, error) {
	var extra map[string]string
	if r.IfNoneMatch != "" {
		extra = map[string]string{"if-none-match": r.IfNoneMatch}
	}
	return newRequest(protocol.VerbFetch, r.Path, r.Token, extra), nil
}

// Request is the LIST this read encodes; it refuses a page size the
// protocol does not allow.
func (r ListRequest) Request() (protocol.Request, error) {
	if r.PageSize < 0 || r.PageSize > protocol.MaxListPageSize {
		return protocol.Request{}, fmt.Errorf("LIST page size must be between 1 and %d, or 0 for the server default", protocol.MaxListPageSize)
	}
	extra := make(map[string]string)
	if r.IncludeArchived {
		extra["include-archived"] = "true"
	}
	if r.Cursor != "" {
		extra["cursor"] = r.Cursor
	}
	if r.PageSize > 0 {
		extra["page-size"] = strconv.Itoa(r.PageSize)
	}
	return newRequest(protocol.VerbList, r.Path, r.Token, extra), nil
}

// Request is the VERSIONS this read encodes.
func (r VersionsRequest) Request() (protocol.Request, error) {
	return newRequest(protocol.VerbVersions, r.Path, r.Token, nil), nil
}

// Request is the LOOKUP this query encodes; an empty query or an unknown
// match mode is refused here once for every surface, not relayed back as a
// bad-request body.
func (r LookupRequest) Request() (protocol.Request, error) {
	if r.Query == "" && r.Match != MatchSimilar {
		return protocol.Request{}, errors.New("LOOKUP requires a non-empty query")
	}
	if r.Match == MatchSimilar && strings.TrimSpace(r.Body) == "" {
		return protocol.Request{}, errors.New("LOOKUP match similar requires the draft as Body")
	}
	if _, err := protocol.ParseMatch(r.Match); err != nil {
		return protocol.Request{}, err
	}
	req := newRequest(protocol.VerbLookup, r.Scope, r.Token, map[string]string{"query": r.Query})
	if r.Filter != "" {
		req.Metadata["filter"] = r.Filter
	}
	if r.Limit > 0 {
		req.Metadata["limit"] = strconv.Itoa(r.Limit)
	}
	if r.Match != "" {
		req.Metadata["match"] = r.Match
	}
	if r.Pins {
		req.Metadata["pins"] = "true"
	}
	if LinksTo(r.Filter) {
		req.Metadata["links"] = "true"
	}
	if r.Weak {
		req.Metadata["weak"] = "true"
	}
	req.Body = r.Body
	return req, nil
}

// PublishRequest is the PUBLISH this write encodes.
func (r WriteRequest) PublishRequest() (protocol.Request, error) {
	req := newRequest(protocol.VerbPublish, r.Path, r.Token, r.Metadata)
	req.Body = r.Body
	if r.ExpectedVersion >= 0 {
		req.Metadata["expected-version"] = strconv.Itoa(r.ExpectedVersion)
	}
	return req, nil
}

// AppendRequest is the APPEND this write encodes; it needs a body and an
// expected version of at least 1.
func (r WriteRequest) AppendRequest() (protocol.Request, error) {
	if r.ExpectedVersion < 1 {
		return protocol.Request{}, fmt.Errorf("APPEND requires expected-version >= 1, got %d", r.ExpectedVersion)
	}
	if r.Body == "" {
		return protocol.Request{}, errors.New("APPEND requires a non-empty body")
	}
	req := newRequest(protocol.VerbAppend, r.Path, r.Token, r.Metadata)
	req.Body = r.Body
	req.Metadata["expected-version"] = strconv.Itoa(r.ExpectedVersion)
	return req, nil
}

// Request is the ARCHIVE this encodes.
func (r ArchiveRequest) Request() (protocol.Request, error) {
	return newRequest(protocol.VerbArchive, r.Path, r.Token, nil), nil
}

// Fetch retrieves a document. An unconditional, tokenless read is served
// through the response cache when one is configured.
func (c *Client) Fetch(ctx context.Context, r FetchRequest) (Result, error) {
	req, err := r.Request()
	if err != nil {
		return Result{}, err
	}
	return c.cachedRead(ctx, r.Host, req)
}

// List retrieves one page of a directory listing.
func (c *Client) List(ctx context.Context, r ListRequest) (Result, error) {
	req, err := r.Request()
	if err != nil {
		return Result{}, err
	}
	return c.cachedRead(ctx, r.Host, req)
}

// Versions retrieves the version history of a document.
func (c *Client) Versions(ctx context.Context, r VersionsRequest) (Result, error) {
	req, err := r.Request()
	if err != nil {
		return Result{}, err
	}
	return c.read(ctx, r.Host, req)
}

// Lookup queries a server's catalog and returns an importance ranked table.
func (c *Client) Lookup(ctx context.Context, r LookupRequest) (Result, error) {
	req, err := r.Request()
	if err != nil {
		return Result{}, err
	}
	return c.read(ctx, r.Host, req)
}

// Publish creates or replaces a document. It is sent at most once: a failure
// after the first byte answers protocol.ErrOutcomeUnknown.
func (c *Client) Publish(ctx context.Context, r WriteRequest) (Result, error) {
	req, err := r.PublishRequest()
	if err != nil {
		return Result{}, err
	}
	return c.write(ctx, r.Host, req)
}

// Append adds Body to the end of an existing document, so ExpectedVersion
// must be at least 1. Sent at most once, like Publish.
func (c *Client) Append(ctx context.Context, r WriteRequest) (Result, error) {
	req, err := r.AppendRequest()
	if err != nil {
		return Result{}, err
	}
	return c.write(ctx, r.Host, req)
}

// Archive marks a document as archived. Sent at most once, like Publish.
func (c *Client) Archive(ctx context.Context, r ArchiveRequest) (Result, error) {
	req, err := r.Request()
	if err != nil {
		return Result{}, err
	}
	return c.write(ctx, r.Host, req)
}

// newRequest copies meta, so the caller's map is never modified, then adds auth.
func newRequest(verb, path, token string, meta map[string]string) protocol.Request {
	req := protocol.Request{Verb: verb, Path: path, Metadata: make(map[string]string, len(meta)+2)}
	maps.Copy(req.Metadata, meta)
	if token != "" {
		req.Metadata["auth"] = token
	}
	return req
}

func (c *Client) write(ctx context.Context, host string, req protocol.Request) (Result, error) {
	return c.doWriteContext(ctx, host, func(conn *quic.Conn) (Result, error) {
		return c.requestOnConnContext(ctx, conn, req)
	})
}

// read sends an uncached read with retries.
func (c *Client) read(ctx context.Context, host string, req protocol.Request) (Result, error) {
	return c.doWithRetryContext(ctx, host, func(conn *quic.Conn) (Result, error) {
		return c.requestOnConnContext(ctx, conn, req)
	})
}

// AnsweredFromCatalog reports a body match request that the server answered
// in catalog mode: an ok response without the match: body echo.
func AnsweredFromCatalog(req LookupRequest, r Result) bool {
	return r.Response.Status == protocol.StatusOK && protocol.Downgraded(req.Match, r.Response.Metadata["match"])
}

// LinksUnanswered reports a links filter the server left out unexplained.
func LinksUnanswered(req LookupRequest, r Result) bool {
	return LinksTo(req.Filter) && r.Response.Status == protocol.StatusOK && lookuptable.LacksLinks(r.Response.Body)
}

// AllTerms counts full matches before limit; rows when unsent.
func AllTerms(resp protocol.Response, rows int) (int, error) {
	return bodyCount(resp, "all-terms", rows)
}

// LeftOut counts sections below the term threshold; zero when unsent.
func LeftOut(resp protocol.Response) (int, error) { return bodyCount(resp, "left-out", 0) }

// Closest names the best left-out documents; nil when unsent.
func Closest(resp protocol.Response) ([]protocol.NearMiss, error) {
	if resp.Metadata["match"] != protocol.MatchBody || resp.Metadata["left-out"] == "" {
		return nil, nil
	}
	closest, err := protocol.ParseNearMisses(resp.Metadata["left-out-closest"])
	if err != nil {
		return nil, fmt.Errorf("malformed LOOKUP response: %w", err)
	}
	return closest, nil
}

func bodyCount(resp protocol.Response, key string, unsent int) (int, error) {
	value, sent := resp.Metadata[key]
	if !sent || resp.Metadata["match"] != protocol.MatchBody {
		return unsent, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("malformed LOOKUP response: %s %q", key, value)
	}
	return n, nil
}

// UnmatchedTerms lists query terms the answer reports as matching nothing.
func UnmatchedTerms(resp protocol.Response, query string) []string {
	if resp.Metadata["match"] != protocol.MatchBody {
		return nil
	}
	query = strings.ToLower(query)
	rest := query
	var terms []string
	seen := make(map[string]bool)
	for term := range strings.FieldsSeq(resp.Metadata["unmatched-terms"]) {
		at := strings.Index(rest, term)
		if at < 0 {
			rest = query
			at = strings.Index(rest, term)
		}
		if at < 0 || seen[term] {
			continue
		}
		seen[term] = true
		terms = append(terms, term)
		rest = rest[at:]
	}
	return terms
}

// LookupAnswer is a LOOKUP response read for merging.
type LookupAnswer struct {
	lookuptable.Answer[lookuptable.Row]
	render.Columns
	AllTerms int
}

// ReadLookup parses an ok response's table and counts.
func ReadLookup(resp protocol.Response, query string) (LookupAnswer, error) {
	body, weak := render.SplitWeak(resp.Body)
	table, err := lookuptable.ParseTable(body)
	if err != nil {
		return LookupAnswer{}, err
	}
	answer := LookupAnswer{Columns: table.Columns}
	if err := answer.readWeak(weak, resp.Metadata["weak-terms"]); err != nil {
		return LookupAnswer{}, err
	}
	if answer.AllTerms, err = AllTerms(resp, len(table.Rows)); err != nil {
		return LookupAnswer{}, err
	}
	if answer.LeftOut, err = LeftOut(resp); err != nil {
		return LookupAnswer{}, err
	}
	if answer.Closest, err = Closest(resp); err != nil {
		return LookupAnswer{}, err
	}
	answer.Unmatched = UnmatchedTerms(resp, query)
	answer.Rows = make([]lookuptable.Ranked[lookuptable.Row], len(table.Rows))
	for i := range table.Rows {
		answer.Rows[i] = lookuptable.Ranked[lookuptable.Row]{Row: table.Rows[i], Full: i < answer.AllTerms}
	}
	return answer, nil
}

func (a *LookupAnswer) readWeak(table, terms string) error {
	if table == "" {
		return nil
	}
	weak, err := lookuptable.ParseTable(table)
	if err != nil {
		return err
	}
	fields := strings.Fields(terms)
	if len(fields) != len(weak.Rows) {
		return fmt.Errorf("malformed LOOKUP response: weak-terms %q for %d rows", terms, len(weak.Rows))
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 1 {
			return fmt.Errorf("malformed LOOKUP response: weak-terms %q", terms)
		}
		a.Weak = append(a.Weak, lookuptable.Ranked[lookuptable.Row]{Row: weak.Rows[i], Terms: n})
	}
	return nil
}

// TokenResolver answers the capability token to send to host (host:port), or
// "" for none. A crawl reaches hosts the user never named, so the token is
// asked for per host and never assumed.
type TokenResolver interface {
	Token(host string) string
}

// TokenResolverFunc adapts a function to TokenResolver.
type TokenResolverFunc func(host string) string

// Token calls f.
func (f TokenResolverFunc) Token(host string) string { return f(host) }
