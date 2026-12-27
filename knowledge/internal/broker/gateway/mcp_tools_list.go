package gateway

import (
	"github.com/latebit-io/demarkus/client/mcpfmt"
	"github.com/latebit-io/demarkus/client/memory/promote"
	"github.com/mark3labs/mcp-go/mcp"
)

// mcpURLDesc is the per-argument description wherever a tool takes a
// mark:// URL. The broker addresses worlds by name, so there is no default
// host mode; the URL form is stated once in the server instructions.
const mcpURLDesc = "mark:// URL, e.g. mark://team-a/index.md"

func mcpTools() []mcp.Tool {
	return []mcp.Tool{
		markFetchTool(),
		markExploreTool(),
		markListTool(),
		markVersionsTool(),
		markLookupTool(),
		markPublishTool(),
		markAppendTool(),
		markArchiveTool(),
		markDiscoverTool(),
		markBacklinksTool(),
		markGraphTool(),
		markGraphExportTool(),
		markWorldsTool(),
		markPresenceTool(),
		markDoctorTool(),
		markCurateTool(),
		markPromoteTool(promote.KnowledgePhases),
	}
}

func markFetchTool() mcp.Tool { return mcpfmt.FetchTool(mcpURLDesc, "") }

func markExploreTool() mcp.Tool { return mcpfmt.ExploreTool(mcpURLDesc, "") }

func markListTool() mcp.Tool { return mcpfmt.ListTool(mcpURLDesc, "") }

func markVersionsTool() mcp.Tool { return mcpfmt.VersionsTool(mcpURLDesc, "") }

func markLookupTool() mcp.Tool {
	return lookupTool("; across worlds: mark:// rows, one global limit, failed worlds listed",
		"mark://{worldName}/ or a directory; /docs/ for that directory in every world; omit for all readable worlds; docs: mark_fetch")
}

func markLookupSelfTool() mcp.Tool {
	return lookupTool("", mcpfmt.LookupScopeDesc("mark://{worldName}/ (default)"))
}

func lookupTool(reach, urlDesc string) mcp.Tool {
	options := append([]mcp.ToolOption{
		mcp.WithDescription(mcpfmt.LookupDescription + " A world without body match answers from the catalog and says so" + reach + "."),
		mcp.WithString("url", mcp.Description(urlDesc)),
	}, mcpfmt.LookupParams()...)
	return mcpfmt.NewTool("mark_lookup", options...)
}

func markPublishTool() mcp.Tool { return mcpfmt.PublishTool(mcpURLDesc, "") }

func markAppendTool() mcp.Tool { return mcpfmt.AppendTool(mcpURLDesc, "") }

func markArchiveTool() mcp.Tool { return mcpfmt.ArchiveTool(mcpURLDesc, "") }

func markDoctorTool() mcp.Tool {
	return mcpfmt.DoctorTool("world root or a directory, e.g. mark://team-a/ or mark://team-a/docs/", "")
}

func markCurateTool() mcp.Tool { return mcpfmt.CurateTool(mcpURLDesc, "") }

func markPromoteTool(phases []string) mcp.Tool { return mcpfmt.PromoteTool(mcpURLDesc, "", phases) }

func markDiscoverTool() mcp.Tool {
	return mcpfmt.NewTool("mark_discover",
		mcp.WithDescription(mcpfmt.DiscoverDescription),
		mcp.WithString("url", mcp.Required(), mcp.Description(mcpURLDesc)),
	)
}

func markBacklinksTool() mcp.Tool { return mcpfmt.BacklinksTool(mcpURLDesc, "The store is per pod.") }

func markGraphTool() mcp.Tool { return mcpfmt.GraphTool(mcpURLDesc, "") }

func markGraphExportTool() mcp.Tool { return mcpfmt.GraphExportTool("") }

func markPresenceTool() mcp.Tool {
	return mcpfmt.NewTool("mark_presence",
		mcp.WithDescription("Who used this system lately; window is in the output. Columns: user, clients (self-reported), seen (UTC)."),
	)
}

func markWorldsTool() mcp.Tool {
	return mcpfmt.NewTool("mark_worlds",
		mcp.WithDescription("Readable worlds with a writable flag. Columns: world ({worldName} in mark://{worldName}/{path}), url, address, writable. Discover the system and pick a write destination."),
	)
}
