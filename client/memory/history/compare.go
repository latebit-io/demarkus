package history

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/merge"
	"github.com/latebit-io/demarkus/protocol"
)

// Reader reads stored versions, including immutable historical bodies.
type Reader interface {
	Versions(context.Context, fetch.VersionsRequest) (fetch.Result, error)
	Fetch(context.Context, fetch.FetchRequest) (fetch.Result, error)
}

// Comparison holds the change between two retained revisions.
type Comparison struct {
	From   Revision          `json:"from"`
	To     Revision          `json:"to"`
	Diff   string            `json:"diff"`
	Before map[string]string `json:"before"`
	After  map[string]string `json:"after"`
}

// Pair selects two stored version numbers.
type Pair struct{ From, To int }

// Compare defaults to the newest two retained versions.
func Compare(ctx context.Context, r Reader, req fetch.VersionsRequest, pair Pair) (Comparison, error) {
	from, to := pair.From, pair.To
	result, err := r.Versions(ctx, req)
	if err != nil {
		return Comparison{}, err
	}
	list, err := Parse(req.Path, result.Response)
	if err != nil {
		return Comparison{}, err
	}
	end := 0
	if to != 0 {
		end = slices.IndexFunc(list, func(v Revision) bool { return v.Version == to })
	}
	if end < 0 {
		return Comparison{}, fmt.Errorf("v%d is not retained", to)
	}
	start := end + 1
	if from != 0 {
		start = slices.IndexFunc(list, func(v Revision) bool { return v.Version == from })
	}
	if start < 0 || start >= len(list) {
		return Comparison{}, errors.New("no matching earlier revision retained")
	}
	if start <= end {
		return Comparison{}, errors.New("from must precede to")
	}
	read := func(v Revision) (protocol.Response, error) {
		path := protocol.VersionPath(req.Path, v.Version)
		resp, err := r.Fetch(ctx, fetch.FetchRequest{Host: req.Host, Token: req.Token, Path: path})
		if err != nil {
			return protocol.Response{}, err
		}
		if resp.Response.Status != protocol.StatusOK {
			return protocol.Response{}, fmt.Errorf("%s: %s", path, resp.Response.Refusal())
		}
		if resp.Binary() {
			return protocol.Response{}, fmt.Errorf("%s: cannot compare binary document", path)
		}
		got, err := Stamp(resp.Response)
		if err != nil {
			return protocol.Response{}, err
		}
		if got.Version != v.Version || !got.Modified.Equal(v.Modified) {
			return protocol.Response{}, fmt.Errorf("revision mismatch at %s", path)
		}
		return resp.Response, nil
	}
	a, b := list[start], list[end]
	previous, err := read(a)
	if err != nil {
		return Comparison{}, err
	}
	current, err := read(b)
	if err != nil {
		return Comparison{}, err
	}
	diff := merge.Diff(protocol.VersionPath(req.Path, a.Version), protocol.VersionPath(req.Path, b.Version), previous.Body, current.Body)
	return Comparison{From: a, To: b, Diff: diff, Before: previous.Metadata, After: current.Metadata}, nil
}
