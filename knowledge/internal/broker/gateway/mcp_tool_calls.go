package gateway

import (
	"context"
	"regexp"

	"github.com/latebit-io/demarkus/client/mcpbind"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

var resultStatus = regexp.MustCompile(`\Astatus: ([a-z-]{1,32})[ \n]`)

func (g *Gateway) logToolCall(next mcpserver.ToolHandlerFunc) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (res *mcp.CallToolResult, err error) {
		client := toolAgent(ctx)
		if !validAgent(client) {
			client = mcpbind.UnknownClient
		}
		defer func() {
			g.deps.Log.InfoContext(ctx, "tool call", "tool", req.Params.Name, "client", client, "outcome", callOutcome(res, err))
		}()
		return next(ctx, req)
	}
}

func callOutcome(res *mcp.CallToolResult, err error) string {
	if err != nil || res == nil || res.IsError {
		return "error"
	}
	if len(res.Content) > 0 {
		if text, ok := mcp.AsTextContent(res.Content[0]); ok {
			if status := resultStatus.FindStringSubmatch(text.Text); status != nil {
				return status[1]
			}
		}
	}
	return "ok"
}
