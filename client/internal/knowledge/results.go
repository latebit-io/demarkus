package knowledge

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/client/lookuptable"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
)

// Match identifies a search result and its optional section preview.
type Match struct {
	URL        string   `json:"url"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	Importance float64  `json:"importance"`
	Snippet    string   `json:"snippet,omitempty"`
}

// Matches qualifies local paths or consumes cross-world search results.
func Matches(base string, resp protocol.Response) ([]Match, error) {
	out := []Match{}
	for line := range strings.Lines(resp.Body) {
		cells, ok := lookuptable.SplitRow(line)
		if !ok || !lookuptable.IsDataRow(cells) {
			continue
		}
		loc, anchor := lookuptable.SplitLocation(cells[0])
		var u *url.URL
		var err error
		if base == "" {
			normalized, e := NormalizeURL(loc)
			if e != nil {
				return nil, e
			}
			u, err = url.Parse(normalized)
		} else {
			if !strings.HasPrefix(loc, "/") {
				return nil, errors.New("invalid relative search location")
			}
			u, err = url.Parse(base)
			if err == nil {
				u = &url.URL{Scheme: u.Scheme, Host: u.Host, Path: loc}
			}
		}
		if err != nil || u.Scheme != "mark" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(loc+anchor, "<>\r\n") {
			return nil, errors.New("invalid search location")
		}
		u.Fragment, u.RawFragment = anchor, ""
		score, err := strconv.ParseFloat(cells[1], 64)
		if err != nil || !(score >= 0 && score <= 1) {
			return nil, errors.New("invalid search importance")
		}
		row := Match{URL: u.String(), Title: render.Unescape(cells[2]), Tags: protocol.SplitTags(render.Unescape(cells[3])), Importance: score}
		if row.Tags == nil {
			row.Tags = []string{}
		}
		if len(cells) > 4 && protocol.MatchSectioned(resp.Metadata["match"]) {
			row.Snippet = render.Unescape(cells[4])
		}
		out = append(out, row)
	}
	if strconv.Itoa(len(out)) != resp.Metadata["matches"] {
		return nil, errors.New("unexpected search result count")
	}
	return out, nil
}
