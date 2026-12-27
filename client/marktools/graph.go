package marktools

import (
	"context"
	"errors"
	"fmt"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/graph"
	"github.com/latebit-io/demarkus/client/memory/graphstore"
)

// GraphScope binds graph operations to the current caller.
type GraphScope struct {
	Store       *graphstore.Store
	Fetch       graphstore.FetchFunc
	ResolveRead func(context.Context, string, fetch.Result) (graph.FetchResult, error)
	Source      func(target Target) string
	Seed        func(ctx context.Context, target Target)
}

// graphScope returns the call's scope, or why there is none.
func (t *Tools) graphScope(ctx context.Context) (*GraphScope, error) {
	if t.hooks.Graph == nil {
		return nil, errors.New("graph store not available")
	}
	return t.hooks.Graph(ctx)
}

func (s *GraphScope) seed(ctx context.Context, target Target) {
	if s.Seed != nil {
		s.Seed(ctx, target)
	}
}

// maxCrawlNodes bounds one crawl.
const maxCrawlNodes = 200

// crawl follows the target's links and records what it finds.
func (s *GraphScope) crawl(ctx context.Context, target *Target, depth int) (string, error) {
	g, err := s.Store.CrawlAndPersist(ctx, target.NodeURL, s.Fetch, graphstore.CrawlOptions{
		MaxDepth: min(depth, mcpfmt.MaxCrawlDepth),
		MaxNodes: maxCrawlNodes,
		Workers:  5,
	})
	if err != nil && g == nil {
		return "", err
	}
	out := graph.Summary(g, target.NodeURL, exploreSectionCap)
	if warning := graph.CrawlWarning(err, g.Outcome); warning != nil {
		out += fmt.Sprintf("\nwarning: %v\n", warning)
	}
	return out, nil
}
