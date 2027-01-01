package gateway

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/knowledge/internal/broker/core"
	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/layout"
	"github.com/latebit-io/demarkus/protocol/publishpolicy"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

const (
	rulePagesTTL    = time.Minute
	rulePagesBudget = 2 * time.Second
	maxRuleWorlds   = 32
)

const readRules = "First fetch with force=true the floor world's (usually root) /.well-known/demarkus/policy.md and template.md, and the target world's own policy.md, which may tighten it."

const noRules = "No world has rule pages of its own: nothing to read first."

type rulePages struct {
	mu    sync.Mutex
	line  string
	until time.Time
}

func (g *Gateway) nameRulePagesOn(hooks *mcpserver.Hooks) {
	hooks.AddAfterInitialize(func(ctx context.Context, _ any, _ *mcp.InitializeRequest, result *mcp.InitializeResult) {
		result.Instructions = g.nameRulePages(ctx, result.Instructions)
	})
	hooks.AddAfterDiscover(func(ctx context.Context, _ any, _ *mcp.DiscoverRequest, result *mcp.DiscoverResult) {
		result.Instructions = g.nameRulePages(ctx, result.Instructions)
	})
}

func (g *Gateway) nameRulePages(ctx context.Context, instructions string) string {
	if g.dispatcher == nil {
		return instructions
	}
	return strings.Replace(instructions, readRules, g.ruleLine(ctx), 1)
}

func (g *Gateway) ruleLine(ctx context.Context) string {
	g.rules.mu.Lock()
	defer g.rules.mu.Unlock()
	if now := g.deps.Clock(); !now.Before(g.rules.until) {
		g.rules.line, g.rules.until = g.findRulePages(ctx), now.Add(rulePagesTTL)
	}
	return g.rules.line
}

func (g *Gateway) findRulePages(ctx context.Context) string {
	writable := slices.DeleteFunc(g.scopedWorlds(ctx), func(w core.WorldConfig) bool { return !w.Local })
	if len(writable) > maxRuleWorlds {
		return readRules
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rulePagesBudget)
	defer cancel()
	pages := make([][]string, len(writable))
	var wg sync.WaitGroup
	for i := range writable {
		wg.Go(func() {
			for _, doc := range []string{publishpolicy.DocumentPath, layout.DocumentPath} {
				if g.writtenOrUnreadable(ctx, writable[i].Name, doc) {
					pages[i] = append(pages[i], qualifiedLookupURL(writable[i].Name, doc))
				}
			}
		})
	}
	wg.Wait()
	var floor, own []string
	for i := range writable {
		if writable[i].Name == g.deps.Floor {
			floor = pages[i]
		} else {
			own = append(own, pages[i]...)
		}
	}
	if len(own) > 0 {
		floor = append(floor, "the target world's own, if listed: "+strings.Join(own, ", "))
	}
	if len(floor) == 0 {
		return noRules
	}
	return "First fetch with force=true " + strings.Join(floor, " and ") + "."
}

func (g *Gateway) writtenOrUnreadable(ctx context.Context, world, doc string) bool {
	res, err := g.dispatcher.Fetch(ctx, fetch.FetchRequest{Host: world, Path: doc})
	if err != nil {
		g.deps.Log.WarnContext(ctx, "broker: rule page not checked", "world", world, "path", doc, "err", err)
		return true
	}
	switch res.Response.Status {
	case protocol.StatusNotFound, protocol.StatusArchived:
		return false
	case protocol.StatusOK:
		meta := res.Response.Metadata
		return meta["version"] != "1" || meta[protocol.MetaAgent] != publishpolicy.SeedAgent
	default:
		return true
	}
}
