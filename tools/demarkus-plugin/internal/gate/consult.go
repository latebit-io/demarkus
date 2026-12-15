package gate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/firstcall"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// ConsultFirst refuses a listed live source once per turn.
func ConsultFirst(in *Input) (Decision, error) {
	tool, _ := in.call()
	read, memory, err := in.storeRead(tool)
	if err != nil || memory {
		return allow(), err
	}
	if !read {
		if mark, err := in.markTool(tool); err != nil || mark {
			return allow(), err
		}
	}
	b, err := config.HookBrand()
	if err != nil {
		return allow(), err
	}
	sources, err := config.ConsultSources(&b)
	if err != nil || sources.Empty() {
		return allow(), err
	}
	source := ""
	if !read {
		if source = sources.Match(in.names(tool)); source == "" {
			return allow(), nil
		}
		if joined, err := config.KnowledgePresent(); err != nil || !joined {
			return allow(), err
		}
	}
	first, err := firstcall.SettleTurn(firstcall.Call{Session: in.session(), Turn: cmp.Or(in.GenerationID, in.PromptID, in.TurnID)})
	if err != nil || !first || read {
		return allow(), err
	}
	return Decision{Decision: "block", Reason: fmt.Sprintf(
		"%s: check the knowledge system first, mark_lookup_all on this subject, then retry this call for what changed since. No knowledge tool in this session: retry now.",
		source)}, nil
}

func (in *Input) session() string { return cmp.Or(in.RootID, in.ConversationID, in.SessionID) }

func (in *Input) names(tool string) []string {
	if len(in.Names) > 0 {
		return in.Names
	}
	return []string{tool}
}

func (in *Input) markTool(tool string) (bool, error) {
	if len(in.Names) == 0 {
		return toolname.Mark(tool), nil
	}
	for _, name := range in.Names {
		if !toolname.Mark(name) {
			continue
		}
		server, _ := toolname.Server(name, nil)
		if joined, err := joinedStore(server); err != nil || joined {
			return joined, err
		}
	}
	return false, nil
}

func joinedStore(server string) (bool, error) {
	if id, err := toolname.MemoryServerID(server); err != nil || id != "" {
		return id != "", err
	}
	if slug, err := toolname.KnowledgeSystem(server); err != nil || slug != "" {
		return slug != "", err
	}
	targets, err := config.PromoteTargets()
	return slices.ContainsFunc(targets, func(row string) bool {
		slug, _, _ := strings.Cut(row, " ")
		return config.SameName(slug, server)
	}), err
}

func (in *Input) storeRead(tool string) (read, memory bool, err error) {
	pt, known := toolname.Parse(tool)
	if !known || !pt.Consult() || !pt.Exact(tool) {
		return false, false, nil
	}
	id, err := toolname.MemoryServerID(pt.Server)
	if err != nil || id != "" || len(in.Names) == 0 {
		return true, id != "", err
	}
	joined, err := joinedStore(pt.Server)
	return joined, false, err
}
