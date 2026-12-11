// Package consenttest writes transcripts answering the opt-in question.
package consenttest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/consent"
)

// asked is the question b's hooks ask with nothing on.
func asked(t testing.TB, b *config.Brand) (input map[string]any, question string) {
	t.Helper()
	v, err := consent.Read(b, "")
	if err != nil {
		t.Fatal(err)
	}
	text, err := v.Question()
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(text, `{"questions"`)
	if i < 0 {
		t.Fatalf("no dialog input in %q", text)
	}
	var in struct {
		Questions []map[string]any `json:"questions"`
	}
	if err := json.Unmarshal([]byte(text[i:]), &in); err != nil || len(in.Questions) != 1 {
		t.Fatalf("dialog input %q: %v", text[i:], err)
	}
	if err := json.Unmarshal([]byte(text[i:]), &input); err != nil {
		t.Fatal(err)
	}
	q, _ := in.Questions[0]["question"].(string)
	return input, q
}

// Response is the PostToolUse tool_response checking answer.
func Response(t testing.TB, b *config.Brand, answer string) map[string]any {
	t.Helper()
	input, q := asked(t, b)
	return map[string]any{"questions": input["questions"], "answers": map[string]any{q: answer}, "annotations": map[string]any{}}
}

// Called is a transcript holding the call "ask1", unanswered.
func Called(t testing.TB, b *config.Brand) string {
	t.Helper()
	input, _ := asked(t, b)
	return write(t, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "tool_use", "id": "ask1", "name": "AskUserQuestion", "input": input}}}})
}

// Answered is a transcript where the user checked answer.
func Answered(t testing.TB, b *config.Brand, answer string) string {
	t.Helper()
	path := Called(t, b)
	Answer(t, b, path, answer)
	return path
}

// Answer appends the user's answer to "ask1" to path.
func Answer(t testing.TB, b *config.Brand, path, answer string) {
	t.Helper()
	reply := map[string]any{"type": "user",
		"message":            map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "ask1", "content": "answered"}}},
		"permissionDecision": map[string]any{"decision": "accept", "source": "user_temporary"},
		"toolUseResult":      Response(t, b, answer)}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// write is a new transcript holding lines.
func write(t testing.TB, lines ...any) string {
	t.Helper()
	var buf strings.Builder
	for _, l := range lines {
		raw, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(append(raw, '\n'))
	}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(buf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// CursorAsked writes a Cursor transcript ending on b's question.
func CursorAsked(t testing.TB, b *config.Brand) string {
	t.Helper()
	said := func(role, text string) map[string]any {
		return map[string]any{"role": role, "message": map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}}
	}
	return write(t, said("user", "hi"), said("assistant", consent.ChatQuestion(b, b.Surface)), map[string]any{"type": "turn_ended", "status": "success"})
}
