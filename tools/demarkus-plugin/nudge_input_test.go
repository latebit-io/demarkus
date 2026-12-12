package main

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/host"
)

func TestReadNudgeInput(t *testing.T) {
	t.Run("empty input is a zero request", func(t *testing.T) {
		in, err := readNudgeInput(host.Host{}, strings.NewReader("  \n"))
		if err != nil || in.Event != "" {
			t.Errorf("in = %+v, err = %v", in, err)
		}
	})
	t.Run("payload decodes", func(t *testing.T) {
		in, err := readNudgeInput(host.Host{}, strings.NewReader(`{"event":"recall"}`))
		if err != nil || in.Event != "recall" {
			t.Errorf("in = %+v, err = %v", in, err)
		}
	})
	t.Run("non-object tool_response decodes", func(t *testing.T) {
		in, err := readNudgeInput(host.Host{}, strings.NewReader(`{"event":"promote","tool_response": [{"type":"text","text":"ok"}]}`))
		if err != nil || in.Event != "promote" || in.ToolResponse != nil {
			t.Errorf("in = %+v, err = %v", in, err)
		}
	})
	t.Run("text tool_input decodes", func(t *testing.T) {
		in, err := readNudgeInput(host.Host{}, strings.NewReader(`{"event":"promote","tool_input":"{\"url\":\"/a.md\"}"}`))
		if err != nil || in.ToolInput["url"] != "/a.md" {
			t.Errorf("in = %+v, err = %v", in, err)
		}
	})
	t.Run("read failure is reported", func(t *testing.T) {
		boom := errors.New("pipe closed")
		if _, err := readNudgeInput(host.Host{}, iotest.ErrReader(boom)); !errors.Is(err, boom) {
			t.Errorf("err = %v, want the read error", err)
		}
	})
	t.Run("bad JSON is reported", func(t *testing.T) {
		if _, err := readNudgeInput(host.Host{}, strings.NewReader("{")); err == nil {
			t.Error("want a parse error")
		}
	})
	t.Run("antigravity payload maps to the snake_case fields", func(t *testing.T) {
		raw := `{"conversationId":"c1","cwd":"/w","invocationNum":0,"lastUserInput":"what did we decide",` +
			`"continuationActive":true,"transcriptPath":"/t.jsonl","toolCall":{"id":"t1","name":"call_mcp_tool",` +
			`"args":{"ServerName":"demarkus-memory_demarkus-memory","ToolName":"mark_publish","Arguments":{"url":"/adr/0001-x.md"}}}}`
		in, err := readNudgeInput(host.Antigravity, strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if in.ConversationID != "c1" || in.SessionID != "c1" || in.Cwd != "/w" || in.Prompt != "what did we decide" ||
			!in.StopHookActive || in.TranscriptPath != "/t.jsonl" || in.ToolUseID != "t1" ||
			in.ToolName != "mcp__demarkus-memory_demarkus-memory__mark_publish" || in.ToolInput["url"] != "/adr/0001-x.md" {
			t.Errorf("in = %+v", in)
		}
	})
	t.Run("antigravity prompt only at a turn's first model call", func(t *testing.T) {
		in, err := readNudgeInput(host.Antigravity, strings.NewReader(`{"invocationNum":2,"lastUserInput":"what did we decide"}`))
		if err != nil || in.Prompt != "" {
			t.Errorf("in = %+v, err = %v", in, err)
		}
	})
	t.Run("antigravity aborted stop", func(t *testing.T) {
		for reason, want := range map[string]bool{"NO_TOOL_CALL": false, "USER_CANCELED": true, "ERROR": true, "": false} {
			in, err := readNudgeInput(host.Antigravity, strings.NewReader(`{"terminationReason":"`+reason+`"}`))
			if err != nil || in.Aborted != want {
				t.Errorf("%s: aborted = %v, err = %v; want %v", reason, in.Aborted, err, want)
			}
		}
	})
}
