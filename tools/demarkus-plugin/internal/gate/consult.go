package gate

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/firstcall"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// ConsultFirst refuses a listed live source once per turn.
func ConsultFirst(in *Input) (Decision, error) {
	tool, _ := in.call()
	read, memory, err := storeRead(tool)
	if err != nil || memory || (!read && in.markTool(tool)) {
		return allow(), err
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

func (in *Input) markTool(tool string) bool {
	return slices.ContainsFunc(in.names(tool), toolname.Mark)
}

func storeRead(tool string) (read, memory bool, err error) {
	pt, known := toolname.Parse(tool)
	if !known || !pt.Consult() {
		return false, false, nil
	}
	id, err := toolname.MemoryServerID(pt.Server)
	return true, id != "", err
}
