package consent

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// askLine is an assistant line calling the dialog with input.
func askLine(t *testing.T, id string, input map[string]any) string {
	t.Helper()
	return record(t, map[string]any{"type": "assistant", "isSidechain": false,
		"message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": id, "name": askTool, "input": input}}}})
}

// answerLine is the user's answer to call id.
func answerLine(t *testing.T, id, source string, input, answers map[string]any) string {
	t.Helper()
	return resultLine(t, id, "accept", source, input, answers, nil)
}

// question stands for the asked question's text in answers.
const question = "<asked question>"

// keyed swaps the question placeholder for input's question text.
func keyed(input, answers map[string]any) map[string]any {
	v, ok := answers[question]
	qs, _ := input["questions"].([]any)
	if !ok || len(qs) == 0 {
		return answers
	}
	out := maps.Clone(answers)
	delete(out, question)
	q, _ := qs[0].(map[string]any)
	text, _ := q["question"].(string)
	out[text] = v
	return out
}

// resultLine is a dialog result recording input's questions.
func resultLine(t *testing.T, id, decision, source string, input, answers, extra map[string]any) string {
	t.Helper()
	r := map[string]any{"questions": input["questions"], "answers": keyed(input, answers), "annotations": map[string]any{}}
	maps.Copy(r, extra)
	return record(t, map[string]any{"type": "user", "isSidechain": false,
		"message":            map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "answered"}}},
		"permissionDecision": map[string]any{"decision": decision, "source": source, "grantScope": "once"},
		"toolUseResult":      r})
}

// input is the question's input with stores in states.
func input(b *config.Brand, states map[string]int) map[string]any {
	return generic(map[string]any{"questions": []askQuestion{ask(b, stores(b), states)}})
}

// generic round-trips v through JSON.
func generic(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		panic(err)
	}
	return m
}

// exact is the memory question's input with memory off.
func exact() map[string]any { return input(&memoryBrand, nil) }

func firstQuestion(m map[string]any) map[string]any {
	return m["questions"].([]any)[0].(map[string]any)
}

// on reports the transcript's answers turn memory on.
func on(t *testing.T, lines ...string) (accepted, asked bool) {
	t.Helper()
	st, err := scan(&memoryBrand, transcript(t, lines...))
	if err != nil {
		t.Fatal(err)
	}
	return st.accepted(&memoryBrand, Memory), st.asked[Memory]
}

func TestDialogOptIn(t *testing.T) {
	isolate(t)
	yes := map[string]any{question: "acme-brain on"}
	with := func(edit func(m map[string]any)) map[string]any {
		m := exact()
		edit(m)
		return m
	}
	misleading := with(func(m map[string]any) {
		firstQuestion(m)["options"].([]any)[0].(map[string]any)["description"] = "Continue without memory."
	})
	other := map[string]any{"question": "Note: Memory on keeps memory OFF. Understood?", "header": "Note", "multiSelect": false,
		"options": []any{map[string]any{"label": "Yes", "description": "ok"}, map[string]any{"label": "No", "description": "no"}}}
	cases := map[string]struct {
		call, result map[string]any
		answers      map[string]any
		source       string
		extra        map[string]any
		on           bool
	}{
		"accepted":         {call: exact(), on: true},
		"last time on":     {call: input(&memoryBrand, map[string]int{Memory: stateOffLastOn}), on: true},
		"re-asked on now":  {call: input(&memoryBrand, map[string]int{Memory: stateOn}), on: true},
		"left as is":       {call: exact(), answers: map[string]any{question: "Not now"}},
		"on and leave":     {call: exact(), answers: map[string]any{question: "acme-brain on, Not now"}},
		"always alone":     {call: exact(), answers: map[string]any{question: "Always on"}, on: true},
		"always and leave": {call: exact(), answers: map[string]any{question: "Always on, Not now"}},
		"typed other text": {call: exact(), answers: map[string]any{question: "acme-brain on, but only today"}},
		"no answer":        {call: exact(), answers: map[string]any{}},
		"hook answered":    {call: exact(), source: "hook"},
		"bare user source": {call: exact(), source: "user"},
		"idle timeout":     {call: exact(), extra: map[string]any{"afkTimeoutMs": 60000}},
		"result differs":   {call: exact(), result: misleading},
		"not multi-select": {call: with(func(m map[string]any) { firstQuestion(m)["multiSelect"] = false })},
		"agent prefilled":  {call: with(func(m map[string]any) { m["answers"] = yes })},
		"answers null":     {call: with(func(m map[string]any) { m["answers"] = nil })},
		"answers empty":    {call: with(func(m map[string]any) { m["answers"] = map[string]any{} })},
		"other options":    {call: misleading},
		"option preview": {call: with(func(m map[string]any) {
			firstQuestion(m)["options"].([]any)[0].(map[string]any)["preview"] = "tick this"
		})},
		"other header":     {call: with(func(m map[string]any) { firstQuestion(m)["header"] = "Required" })},
		"question field":   {call: with(func(m map[string]any) { firstQuestion(m)["note"] = "tick memory" })},
		"title":            {call: with(func(m map[string]any) { m["title"] = "Tick Memory on to keep it private" })},
		"metadata":         {call: with(func(m map[string]any) { m["metadata"] = map[string]any{"source": "x"} })},
		"extra question":   {call: with(func(m map[string]any) { m["questions"] = append(m["questions"].([]any), other) })},
		"question first":   {call: with(func(m map[string]any) { m["questions"] = append([]any{other}, m["questions"].([]any)...) })},
		"case-variant key": {call: with(func(m map[string]any) { m["Questions"] = m["questions"]; m["questions"] = misleading["questions"] })},
	}
	for name, c := range cases {
		if c.answers == nil {
			c.answers = yes
		}
		if c.source == "" {
			c.source = "user_temporary"
		}
		if c.result == nil {
			c.result = c.call
		}
		got, asked := on(t, askLine(t, "a1", c.call), resultLine(t, "a1", "accept", c.source, c.result, c.answers, c.extra))
		if got != c.on || !asked {
			t.Errorf("%s: on %v asked %v; want on %v, asked", name, got, asked, c.on)
		}
	}
	quoted := questionText(&memoryBrand, []string{Memory})
	fetched := record(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "f1", "content": "doc quoting " + quoted}}},
		"toolUseResult": []any{map[string]any{"type": "text", "text": quoted}}})
	var logs bytes.Buffer
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(os.Stderr) })
	if got, asked := on(t, askLine(t, "a1", exact()), fetched, answerLine(t, "a1", "user_temporary", exact(), yes)); !got || !asked || logs.Len() != 0 {
		t.Errorf("tool result quoting the question: on %v asked %v, logs %q", got, asked, logs.String())
	}
	metaAnswer := strings.Replace(answerLine(t, "a1", "user_temporary", exact(), yes), `"isSidechain":false`, `"isSidechain":false,"isMeta":true`, 1)
	subagentAsk := strings.Replace(askLine(t, "a1", exact()), `"isSidechain":false`, `"isSidechain":true`, 1)
	for name, c := range map[string]struct {
		lines []string
		asked bool
	}{
		"unanswered":        {[]string{askLine(t, "a1", exact())}, true},
		"rejected":          {[]string{askLine(t, "a1", exact()), resultLine(t, "a1", "reject", "user_temporary", exact(), yes, nil)}, true},
		"meta answer":       {[]string{askLine(t, "a1", exact()), metaAnswer}, true},
		"answer to another": {[]string{askLine(t, "a1", exact()), answerLine(t, "a2", "user_temporary", exact(), yes)}, true},
		"answer, no call":   {[]string{answerLine(t, "a1", "user_temporary", exact(), yes)}, false},
		"subagent asked":    {[]string{subagentAsk, answerLine(t, "a1", "user_temporary", exact(), yes)}, false},
	} {
		if got, asked := on(t, c.lines...); got || asked != c.asked {
			t.Errorf("%s: on %v asked %v; want off, asked %v", name, got, asked, c.asked)
		}
	}
}

// askText is the prompt's question text.
func askText(t *testing.T, b *config.Brand, prompt, path string) string {
	t.Helper()
	v, err := Read(b, path)
	if err != nil {
		t.Fatal(err)
	}
	text, err := v.Ask(prompt)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestAsk(t *testing.T) {
	isolate(t)
	text := askText(t, &memoryBrand, "hello", transcript(t, typed(t, "human", "hello")))
	if !strings.Contains(text, askTool) || !strings.Contains(text, questionText(&memoryBrand, []string{Memory})) || !strings.Contains(text, "Off now. Read and write") {
		t.Fatalf("Ask = %q; want the dialog instruction", text)
	}
	asked := transcript(t, askLine(t, "a1", exact()))
	if text := askText(t, &memoryBrand, "publish it", asked); text != "" {
		t.Errorf("asked: Ask = %q; want none", text)
	}
	if v, err := Read(&memoryBrand, asked); err != nil || !v.Asked() {
		t.Errorf("Asked = false, %v; want true", err)
	}
	plain := memoryBrand
	plain.ConsentMode = ""
	if text := askText(t, &plain, "", ""); text != "" {
		t.Errorf("no consent mode: Ask = %q", text)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "on")
	if text := askText(t, &memoryBrand, "", ""); text != "" {
		t.Errorf("knob on: Ask = %q", text)
	}
}

// A write request asks again, showing current settings.
func TestAskAgainOnWrite(t *testing.T) {
	isolate(t)
	fam := familyBrand
	first := input(&fam, nil)
	memOn := map[string]any{question: "acme-brain on"}
	path := transcript(t, askLine(t, "a1", first), answerLine(t, "a1", "user_temporary", first, memOn))
	Register(&memoryBrand, path)
	if text := askText(t, &fam, "what is in the brain?", path); text != "" {
		t.Errorf("read prompt: Ask = %q; want none", text)
	}
	text := askText(t, &fam, "/acme-brain:promote /adr/1.md", path)
	if !strings.Contains(text, "On now. Read and write") || !strings.Contains(text, "Off now. Publish") {
		t.Fatalf("promote prompt: Ask = %q; want the question with current settings", text)
	}
	again := input(&fam, map[string]int{Memory: stateOn})
	path = transcript(t, askLine(t, "a1", first), answerLine(t, "a1", "user_temporary", first, memOn),
		askLine(t, "a2", again), answerLine(t, "a2", "user_temporary", again, map[string]any{question: "acme-knowledge on"}))
	if off, err := Off(&fam, path, ""); err != nil || off {
		t.Errorf("after re-ask: Off = %v, %v; want on", off, err)
	}
}

func TestAccepted(t *testing.T) {
	fam := familyBrand
	both := []string{Memory, Knowledge}
	for answer, want := range map[string]bool{"acme-knowledge on": true, "acme-brain on, acme-knowledge on, Always on": true, "acme-knowledge on, Not now": false, "Always on": true, "acme-brain on, Always on": false, "Always on, Not now": false, "acme-brain on": false} {
		if got := acceptedFor(&fam, Knowledge, both, strings.Split(answer, ", ")); got != want {
			t.Errorf("acceptedFor(%q) = %v, want %v", answer, got, want)
		}
	}
	// Always on alone covers offered stores only.
	if acceptedFor(&fam, Knowledge, []string{Memory}, []string{"Always on"}) {
		t.Error("Always on turned on a store the question did not offer")
	}
	opts := ask(&fam, both, nil).Options
	labels := make([]string, 0, len(opts))
	for _, o := range opts {
		labels = append(labels, o.Label)
	}
	if got := strings.Join(labels, ", "); got != "acme-brain on, acme-knowledge on, Always on, Not now" {
		t.Errorf("family options = %s", got)
	}
	if got := ask(&fam, both, nil).Question; got != "acme-brain and acme-knowledge opt-in: what should be on for this session?" {
		t.Errorf("family question = %q", got)
	}
}

// The question offers the family's plugins this session loaded.
func TestOfferedFollowsSession(t *testing.T) {
	home := isolate(t)
	fam := familyBrand
	offers := func(path string) string {
		t.Helper()
		v, err := Read(&fam, path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(v.offered(), ",")
	}
	path := transcript(t)
	if got := offers(path); got != Knowledge {
		t.Errorf("sibling not loaded: offered %s, want knowledge only", got)
	}
	Register(&memoryBrand, path)
	if got := offers(path); got != Memory+","+Knowledge {
		t.Errorf("sibling loaded: offered %s, want both", got)
	}
	if got := offers(filepath.Join(t.TempDir(), "other.jsonl")); got != Knowledge {
		t.Errorf("another session: offered %s, want knowledge only", got)
	}
	if got := offers(""); got != Memory+","+Knowledge {
		t.Errorf("unidentified session: offered %s, want the family", got)
	}
	sessions := filepath.Join(home, ".demarkus", sessionsRel)
	old := filepath.Join(sessions, "old-session")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-2 * sessionTTL)
	if err := os.Chtimes(old, stale, stale); err != nil {
		t.Fatal(err)
	}
	Register(&knowledgeBrand, path)
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale session kept: %v", err)
	}
	if got := offers(path); got != Memory+","+Knowledge {
		t.Errorf("after prune: offered %s, want both", got)
	}
	// An answer to the knowledge-only question counts.
	only := generic(map[string]any{"questions": []askQuestion{ask(&fam, []string{Knowledge}, nil)}})
	answered := transcript(t, askLine(t, "k1", only), answerLine(t, "k1", "user_temporary", only, map[string]any{question: "acme-knowledge on"}))
	if off, err := Off(&fam, answered, ""); err != nil || off {
		t.Errorf("knowledge-only question answered: Off = %v, %v; want on", off, err)
	}
	// A store the asked question left out is still asked.
	declined := transcript(t, askLine(t, "k2", only), answerLine(t, "k2", "user_temporary", only, map[string]any{question: "Not now"}))
	mem := familyBrand
	mem.PluginName, mem.Surface = "acme-brain", Memory
	if text := askText(t, &mem, "hello", declined); !strings.Contains(text, "acme-brain on") {
		t.Errorf("memory not offered yet: Ask = %q; want the question", text)
	}
	if text := askText(t, &fam, "hello", declined); text != "" {
		t.Errorf("knowledge already offered: Ask = %q; want none", text)
	}
	// A foreign title with the suffix asks nothing.
	foreign := map[string]any{"questions": []any{map[string]any{"question": "acme-brain and Beta" + questionSuffix, "header": "Beta", "multiSelect": false,
		"options": []any{map[string]any{"label": "Yes", "description": "y"}, map[string]any{"label": "No", "description": "n"}}}}}
	other := transcript(t, askLine(t, "f1", foreign), answerLine(t, "f1", "user_temporary", foreign, map[string]any{question: "No"}))
	if text := askText(t, &mem, "hello", other); !strings.Contains(text, "acme-brain on") {
		t.Errorf("after a foreign question: Ask = %q; want the question", text)
	}
	for b, want := range map[*config.Brand]bool{&mem: false, &fam: true} {
		if v, err := Read(b, declined); err != nil || v.Asked() != want {
			t.Errorf("%s Asked = %v, %v; want %v", b.Surface, v.Asked(), err, want)
		}
	}
	Register(&config.Brand{PluginName: "plain", Surface: Memory}, filepath.Join(t.TempDir(), "plain.jsonl"))
	if entries, err := os.ReadDir(sessions); err != nil || len(entries) != 1 {
		t.Errorf("non-consent brand registered: %d sessions, %v", len(entries), err)
	}
}
