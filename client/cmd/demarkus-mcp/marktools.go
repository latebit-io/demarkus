package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/latebit-io/demarkus/client/docwrite"
	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchdedup"
	"github.com/latebit-io/demarkus/client/internal/knowledge"
	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/latebit-io/demarkus/client/mcpbind"
	"github.com/latebit-io/demarkus/protocol/links"
)

// bodies binds the shared tool bodies to this server: URLs resolve against
// -host, reads carry the token stored for their host, writes need one.
func (h *handler) bodies() (*marktools.Tools, error) {
	tools, err := marktools.New(h.client, marktools.Hooks{
		Resolve:   h.resolveTarget,
		ReadToken: func(_ context.Context, host string) string { return h.resolveToken(host) },
		Writer:    h.writer,
		Seen:      processSeen{h},
		Agent:     mcpbind.ClientName,
		Graph:     h.graphScope,
	})
	if err != nil {
		return nil, err
	}
	// This server ships with the memory plugin, whose commands a report cites.
	tools.SetCommands(marktools.SoulCommands())
	tools.ShowOutside()
	return tools, nil
}

func (h *handler) resolveTarget(_ context.Context, raw string) (marktools.Target, error) {
	target, err := h.resolveURL(raw)
	if err != nil {
		return marktools.Target{}, err
	}
	return toolTarget(target), nil
}

// Identity omits the default port (ADR 0005), so keys match seeded rows.
func toolTarget(t links.Target) marktools.Target {
	return marktools.Target{Host: t.DialHost(), Path: t.Path, NodeURL: t.NodeURL(), Authority: t.AuthorityURL()}
}

func (h *handler) graphScope(context.Context) (*marktools.GraphScope, error) {
	if h.graphStore == nil {
		return nil, errors.New("graph store not available")
	}
	reader := knowledge.Direct{Client: h.client, Credentials: fetch.TokenResolverFunc(h.resolveToken)}
	return &marktools.GraphScope{
		Store:       h.graphStore,
		Fetch:       reader.GraphFetch(),
		ResolveRead: reader.GraphResult,
		Seed:        func(ctx context.Context, target marktools.Target) { h.seedGraph(ctx, target.Host) },
	}, nil
}

// writer refuses a write to a host with no token; this server sends a write once.
func (h *handler) writer(_ context.Context, target marktools.Target, verb string) (marktools.WriteFunc, error) {
	token := h.resolveToken(target.Host)
	if token == "" {
		return nil, fmt.Errorf("%s requires a token (-token flag, DEMARKUS_AUTH env var, or stored via 'demarkus token add')", verb)
	}
	return docwrite.SendOnce(token), nil
}

// run answers a tool call with a shared tool body.
func (h *handler) run(call func(*marktools.Tools) marktools.Result) (*mcp.CallToolResult, error) {
	tools, err := h.bodies()
	if err != nil {
		return mcp.NewToolResultError("internal: " + err.Error()), nil
	}
	return mcpbind.Result(call(tools)), nil
}

// processSeen is this server's seen store: one agent per stdio process.
type processSeen struct{ h *handler }

func (s processSeen) Lookup(_ context.Context, key string) (fetchdedup.Doc, bool) {
	return s.h.seenLookup(key)
}

func (s processSeen) Record(_ context.Context, key string, d fetchdedup.Doc) { s.h.seenRecord(key, d) }
