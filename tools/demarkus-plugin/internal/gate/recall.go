package gate

import (
	"errors"
	"fmt"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/firstcall"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/guidance"
)

var recallExempt = map[string]bool{"ToolSearch": true, "Skill": true}

// RecallFirst refuses a session's first call lacking a soul read.
func RecallFirst(in *Input) (Decision, error) { return recallFirst(in, recallTarget) }

func recallFirst(in *Input, target func(*Input) (store, root string, err error)) (Decision, error) {
	tool, _ := in.call()
	knob, err := config.Knob("DEMARKUS_RECALL_FIRST", "plugin-memory.recall-first")
	if err != nil || config.IsOff(knob) {
		return allow(), err
	}
	session := in.session()
	settled, err := firstcall.Settled(session)
	if err != nil || settled {
		return allow(), err
	}
	_, recalled, err := in.storeRead(tool)
	if err != nil || (!recalled && recallExempt[tool]) {
		return allow(), err
	}
	if !recalled {
		if mark, err := in.markTool(tool); err != nil || mark {
			return allow(), err
		}
	}
	b, err := config.HookBrand()
	if err != nil {
		return allow(), err
	}
	off, err := consent.Off(&b, in.TranscriptPath, in.ConversationID)
	if err != nil || off {
		return allow(), err
	}
	first, err := firstcall.SettleSession(session)
	if err != nil || !first || recalled {
		return allow(), err
	}
	store, root, err := target(in)
	if err != nil || root == "" {
		return allow(), err
	}
	scope := fmt.Sprintf("%#q", root)
	if root != "/" {
		scope += " and `/`"
	}
	return Decision{Decision: "block", Reason: fmt.Sprintf(
		"Recall first: mark_lookup %s in store %#q for this task's subject, then retry this call. No tool for that store in this session: retry now.",
		scope, store)}, nil
}

func recallTarget(in *Input) (store, root string, err error) {
	cwd, ambiguous, err := in.projectDir()
	if err != nil {
		return "", "", err
	}
	if ambiguous != "" {
		return "", "", errors.New(ambiguous)
	}
	return guidance.Recallable(cwd)
}
