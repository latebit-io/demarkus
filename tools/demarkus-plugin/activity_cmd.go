package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/gate"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/taint"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/toolname"
)

type sessionActivity struct {
	ChangedFiles bool     `json:"changedFiles"`
	JournalWrite bool     `json:"journalWrite"`
	Taint        []string `json:"taint"`
}

type observedCall struct {
	Tool    string `json:"tool"`
	URL     string `json:"url"`
	Route   string `json:"route"`
	Command string `json:"command"`
}

func cmdActivity(stdin io.Reader) error {
	var in struct {
		sessionActivity
		Calls []observedCall `json:"calls"`
	}
	if err := decodeHook(host.Host{}, stdin, &in); err != nil {
		return err
	}
	in.Taint = taint.Merge(in.Taint)
	for _, c := range in.Calls {
		if err := in.observe(c); err != nil {
			return err
		}
	}
	if in.Taint == nil {
		in.Taint = []string{}
	}
	printJSON(in.sessionActivity)
	return nil
}

func (s *sessionActivity) observe(c observedCall) error {
	switch lower := strings.ToLower(c.Tool); {
	case lower == "edit", lower == "write", lower == "patch", lower == "multiedit", lower == "notebookedit",
		strings.HasSuffix(c.Tool, "_Edit"), strings.HasSuffix(c.Tool, "_Write"), strings.HasSuffix(c.Tool, "_NotebookEdit"):
		s.ChangedFiles = true
		s.JournalWrite = false
	case toolname.IsJournalWrite(c.Tool, c.URL, c.Route):
		s.JournalWrite = true
	}
	if len(s.Taint) < taint.MaxSources {
		source, err := taint.Native(c.Tool, c.URL, c.Command)
		if err != nil {
			return fmt.Errorf("classify read: %w", err)
		}
		if source != "" {
			s.Taint = taint.Merge(s.Taint, []string{source})
		}
	}
	return nil
}

type nativeDecision struct {
	gate.Decision
	Stamp map[string]string `json:"stamp,omitempty"`
}

func nativeVerdict(d gate.Decision) nativeDecision {
	v := nativeDecision{Decision: d}
	if metadata, ok := d.UpdatedInput["metadata"].(map[string]any); ok {
		if from, ok := metadata[protocol.TaintFromKey].(string); ok {
			v.Stamp = map[string]string{protocol.TaintKey: protocol.TaintValue, protocol.TaintFromKey: from}
		}
	}
	return v
}
