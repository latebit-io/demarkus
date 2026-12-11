package gate

import (
	"fmt"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

// Consent blocks calls before opt-in; failing to decide blocks.
func Consent(in *Input) Decision {
	tool, args := in.call()
	b, err := config.HookBrand()
	switch {
	case err != nil:
		return unchecked(tool, err)
	case !consent.Required(&b):
		return unchecked(tool, "brand.json requires no consent")
	}
	kind, gated, err := consentGated(&b, tool, args)
	if err != nil {
		return unchecked(tool, err)
	}
	if !gated {
		return allow()
	}
	v, err := consent.Open(&b, in.TranscriptPath, in.ConversationID)
	if err != nil {
		return unchecked(tool, err)
	}
	off, err := v.Off()
	if err != nil {
		return unchecked(tool, err)
	}
	if !off {
		notice, err := v.UnsavedAlways()
		switch {
		case err != nil:
			return refused("%s refused %s: %v.", b.PluginName, tool, err)
		case notice != "":
			return refused("%s refused %s once: %s", b.PluginName, tool, notice)
		}
		return allow()
	}
	advice, err := v.Advice(in.GenerationID)
	if err != nil {
		return unchecked(tool, err)
	}
	if b.Surface == consent.Memory {
		return refused("%s memory is off for this %s (opt-in), so %s was refused%s. %s", b.PluginName, v.Scope(), tool, note(kind), advice)
	}
	return refused("%s is read-only for this %s (opt-in), so %s to %s was refused%s. %s",
		b.PluginName, v.Scope(), tool, urlOr(args, "the knowledge system"), note(kind), advice)
}

// note explains a call counted as a store though unknown.
func note(kind int) string {
	if kind == storeUnknown {
		return " (its server is not a known store, so it counts as one)"
	}
	return ""
}

func refused(format string, a ...any) Decision {
	return Decision{Decision: "block", Reason: fmt.Sprintf(format, a...)}
}

// unchecked blocks a call whose consent could not be read.
func unchecked(tool string, why any) Decision {
	return refused("%s: consent unchecked: %v.", tool, why)
}

// Kinds of store a call's server is.
const (
	storeUnknown = iota
	storeMemory
	storeKnowledge
)

// storeKind sorts server into memory, knowledge, or unknown.
func storeKind(b *config.Brand, server string) (int, error) {
	if consent.FamilyServer(b, consent.Memory, server) {
		return storeMemory, nil
	}
	if consent.FamilyServer(b, consent.Knowledge, server) {
		return storeKnowledge, nil
	}
	id, err := toolname.MemoryServerID(server)
	if err != nil || id != "" {
		return storeMemory, err
	}
	slug, err := toolname.KnowledgeSystem(server)
	if err != nil || slug != "" {
		return storeKnowledge, err
	}
	return storeUnknown, nil
}

// consentGated reports a call consent covers; unknown servers count.
func consentGated(b *config.Brand, tool string, args map[string]any) (kind int, gated bool, err error) {
	switch b.Surface {
	case consent.Memory:
		server, ok := toolname.Server(tool, args)
		if !ok {
			return storeUnknown, false, nil
		}
		if server == "" {
			return storeMemory, true, nil
		}
		kind, err = storeKind(b, server)
		return kind, kind != storeKnowledge, err
	case consent.Knowledge:
		pt, ok := toolname.Parse(tool)
		if !ok || !writes(pt, args) {
			return storeUnknown, false, nil
		}
		kind, err = storeKind(b, pt.Server)
		return kind, kind != storeMemory, err
	}
	return storeUnknown, false, fmt.Errorf("brand.json names no surface (%q)", b.Surface)
}
