package consent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// inProject sets the project to a directory named slug.
func inProject(t *testing.T, home, slug string) string {
	t.Helper()
	dir := filepath.Join(home, slug)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", dir)
	return filepath.Join(home, ".demarkus", "consent", Memory, slug)
}

// everyFile is surface's every-project switch under home.
func everyFile(home, surface string) string {
	return filepath.Join(home, ".demarkus", everywhereTarget(surface).setting)
}

func readSetting(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// respond is the PostToolUse tool_response for input and labels.
func respond(input map[string]any, labels string) map[string]any {
	return map[string]any{"questions": input["questions"], "answers": keyed(input, map[string]any{question: labels}), "annotations": map[string]any{}}
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// settleNow runs the next hook's read of path.
func settleNow(t *testing.T, b *config.Brand, path string) {
	t.Helper()
	if _, err := Read(b, path); err != nil {
		t.Fatal(err)
	}
}

// answer runs one host-style dialog in a new session.
func answer(t *testing.T, b *config.Brand, id, labels string) (on bool, path string) {
	t.Helper()
	path = transcript(t)
	in := input(b, nil)
	appendLine(t, path, askLine(t, id, in))
	on, _, err := Apply(b, path, id, respond(in, labels))
	if err != nil {
		t.Fatal(err)
	}
	appendLine(t, path, answerLine(t, id, "user_temporary", in, map[string]any{question: labels}))
	settleNow(t, b, path)
	return on, path
}

// queued is the brand's queued answers.
func queued(t *testing.T, b *config.Brand) []string {
	t.Helper()
	dir, err := pendingDir(b)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// age backdates queued answer id past pendingTTL.
func age(t *testing.T, b *config.Brand, id string) {
	t.Helper()
	dir, err := pendingDir(b)
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, id+".json")
	var p pending
	raw, err := os.ReadFile(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	p.Created = time.Now().Add(-2 * pendingTTL).Unix()
	if raw, err = json.Marshal(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Each user answer saves this project's last-used setting.
func TestApplySavesSettings(t *testing.T) {
	home := isolate(t)
	file := inProject(t, home, "acme-app")
	if on, _ := answer(t, &memoryBrand, "a1", "acme-brain on"); !on {
		t.Fatal("Apply(Memory on) = off")
	}
	if got := readSetting(t, file); got != settingOn {
		t.Errorf("setting after Memory on = %q, want on", got)
	}
	v, err := Read(&memoryBrand, "")
	if err != nil {
		t.Fatal(err)
	}
	if text, err := v.Question(); err != nil || !strings.Contains(text, "Off now, on last time.") {
		t.Errorf("next session's question = %q, %v; want last time on", text, err)
	}
	if on, _ := always(Memory); on {
		t.Error("last used turned memory on without a tick")
	}
	if on, _ := answer(t, &memoryBrand, "a2", "Not now"); on {
		t.Error("Apply(Not now) = on")
	}
	if got := readSetting(t, file); got != settingOff {
		t.Errorf("setting after Not now = %q, want off", got)
	}
	answer(t, &memoryBrand, "a3", "acme-brain on, Always on")
	answer(t, &memoryBrand, "a4", "Not now")
	if got := readSetting(t, everyFile(home, Memory)); got != settingOn {
		t.Errorf("switch after Always on, then Not now = %q, want on", got)
	}
	if on, _ := always(Memory); !on {
		t.Error("after Always on: memory not on")
	}
	inProject(t, home, "other-app")
	if on, _ := always(Memory); !on {
		t.Error("Always on missed another project")
	}
}

// Always on persists for brain writes too.
func TestKnowledgeAlwaysOn(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	if on, _ := answer(t, &knowledgeBrand, "k1", "acme-knowledge on, Always on"); !on {
		t.Fatal("Apply(acme-knowledge on) = off")
	}
	if got := readSetting(t, everyFile(home, Knowledge)); got != settingOn {
		t.Errorf("knowledge switch = %q, want on", got)
	}
	if on, _ := always(Knowledge); !on {
		t.Error("knowledge not always on")
	}
	if on, _ := always(Memory); on {
		t.Error("brain writes turned memory on")
	}
}

// A queued answer waits for the user's recorded answer.
func TestApplyQueuesUntilUserRecord(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	labels := "acme-brain on, Always on"
	in := exact()
	for name, line := range map[string]string{
		"hook answered":  resultLine(t, "a1", "accept", "hook", in, map[string]any{question: labels}, nil),
		"idle timeout":   resultLine(t, "a1", "accept", "user_temporary", in, map[string]any{question: labels}, map[string]any{"afkTimeoutMs": 60000}),
		"other answer":   answerLine(t, "a1", "user_temporary", in, map[string]any{question: "acme-brain on"}),
		"rejected":       resultLine(t, "a1", "reject", "user_temporary", in, map[string]any{question: labels}, nil),
		"other question": answerLine(t, "a1", "user_temporary", input(&memoryBrand, map[string]int{Memory: stateOn}), map[string]any{question: labels}),
	} {
		path := transcript(t, askLine(t, "a1", in))
		if on, _, err := Apply(&memoryBrand, path, "a1", respond(in, labels)); err != nil || !on {
			t.Fatalf("%s: Apply = %v, %v", name, on, err)
		}
		if got := readSetting(t, file); got != "" {
			t.Fatalf("%s: saved %q before the user's record", name, got)
		}
		if q := queued(t, &memoryBrand); len(q) != 1 {
			t.Fatalf("%s: queued %v, want one", name, q)
		}
		appendLine(t, path, line)
		settleNow(t, &memoryBrand, path)
		if got := readSetting(t, file); got != "" {
			t.Errorf("%s: saved %q", name, got)
		}
		if q := queued(t, &memoryBrand); len(q) != 0 {
			t.Errorf("%s: still queued %v", name, q)
		}
	}
	path := transcript(t, askLine(t, "a1", in))
	if _, _, err := Apply(&memoryBrand, path, "a1", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	settleNow(t, &memoryBrand, path)
	if q := queued(t, &memoryBrand); len(q) != 1 {
		t.Fatalf("unrecorded answer: queued %v, want kept", q)
	}
	age(t, &memoryBrand, "a1")
	settleNow(t, &memoryBrand, path)
	if q := queued(t, &memoryBrand); len(q) != 0 || readSetting(t, file) != "" {
		t.Errorf("stale answer: queued %v, setting %q; want dropped", q, readSetting(t, file))
	}
}

// Another session's hook settles a queued answer.
func TestSettleFromOtherSession(t *testing.T) {
	home := isolate(t)
	file := inProject(t, home, "acme-app")
	in := exact()
	a := transcript(t, askLine(t, "a1", in))
	if _, _, err := Apply(&memoryBrand, a, "a1", respond(in, "acme-brain on")); err != nil {
		t.Fatal(err)
	}
	appendLine(t, a, answerLine(t, "a1", "user_temporary", in, map[string]any{question: "acme-brain on"}))
	inProject(t, home, "other-app")
	settleNow(t, &memoryBrand, transcript(t))
	if got := readSetting(t, file); got != settingOn {
		t.Errorf("setting = %q, want on in the answer's project", got)
	}
}

// Deleting the switch withdraws Always on for good.
func TestAlwaysOnWithdrawn(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	_, path := answer(t, &memoryBrand, "a1", "acme-brain on, Always on")
	if got := readSetting(t, file); got != settingOn {
		t.Fatalf("switch = %q, want on", got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if off, err := Off(&memoryBrand, path, ""); err != nil || off {
		t.Errorf("this session: Off = %v, %v; want still on", off, err)
	}
	if got := readSetting(t, file); got != "" {
		t.Errorf("the answer was saved again: %q", got)
	}
	if off, err := Off(&memoryBrand, transcript(t), ""); err != nil || !off {
		t.Errorf("next session: Off = %v, %v; want off", off, err)
	}
	answer(t, &memoryBrand, "a2", "acme-brain on")
	if got := readSetting(t, file); got != "" {
		t.Errorf("a session answer after withdrawal saved the switch %q", got)
	}
	answer(t, &memoryBrand, "a2b", "acme-brain on, Always on")
	if got := readSetting(t, file); got != settingOn {
		t.Errorf("Always on after withdrawal saved %q, want on", got)
	}
	// An answer queued before the deletion stays unsaved.
	labels := "acme-brain on, Always on"
	in := exact()
	queuedAt := transcript(t, askLine(t, "a3", in))
	if _, _, err := Apply(&memoryBrand, queuedAt, "a3", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	appendLine(t, queuedAt, answerLine(t, "a3", "user_temporary", in, map[string]any{question: labels}))
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	settleNow(t, &memoryBrand, transcript(t))
	if got := readSetting(t, file); got != "" {
		t.Errorf("answer queued before withdrawal saved %q", got)
	}
	if q := queued(t, &memoryBrand); len(q) != 0 {
		t.Errorf("withdrawn answer still queued %v", q)
	}
	// Withdrawn always stays withdrawn after a user edit.
	answer(t, &memoryBrand, "a4", "acme-brain on, Always on")
	queuedAt = transcript(t, askLine(t, "a5", in))
	if _, _, err := Apply(&memoryBrand, queuedAt, "a5", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(settingOff+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendLine(t, queuedAt, answerLine(t, "a5", "user_temporary", in, map[string]any{question: labels}))
	settleNow(t, &memoryBrand, queuedAt)
	if got := readSetting(t, file); got != settingOff {
		t.Errorf("answer queued before withdrawal, then a user edit: %q, want off kept", got)
	}
}

// Always on alone turns every store on for good.
func TestAlwaysAloneTurnsAllOn(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	for _, b := range []*config.Brand{&memoryBrand, &knowledgeBrand} {
		if on, _ := answer(t, b, "a1", "Always on"); !on {
			t.Errorf("%s: Always on alone left the store off", b.Surface)
		}
		if got := readSetting(t, everyFile(home, b.Surface)); got != settingOn {
			t.Errorf("%s: switch = %q, want on", b.Surface, got)
		}
		if off, err := Off(b, transcript(t), ""); err != nil || off {
			t.Errorf("%s: next session Off = %v, %v; want on", b.Surface, off, err)
		}
	}
}

// Always on with one box ticked turns all stores on.
func TestAlwaysCoversUntickedStore(t *testing.T) {
	home := isolate(t)
	fam := familyBrand
	if on, _ := answer(t, &fam, "k1", "acme-brain on, Always on"); !on {
		t.Error("Always on left the unticked knowledge store off")
	}
	if got := readSetting(t, everyFile(home, Knowledge)); got != settingOn {
		t.Errorf("knowledge switch = %q, want on", got)
	}
}

// A question not offering the store saves nothing for it.
func TestApplySkipsUnofferedStore(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := filepath.Join(home, ".demarkus", "consent", Knowledge, "acme-app")
	fam := familyBrand
	answer(t, &fam, "k1", "acme-knowledge on")
	memOnly := generic(map[string]any{"questions": []askQuestion{ask(&fam, []string{Memory}, nil)}})
	path := transcript(t, askLine(t, "m1", memOnly))
	if on, _, err := Apply(&fam, path, "m1", respond(memOnly, "Always on")); err != nil || on {
		t.Fatalf("Apply = %v, %v; want off, no error", on, err)
	}
	appendLine(t, path, answerLine(t, "m1", "user_temporary", memOnly, map[string]any{question: "Always on"}))
	settleNow(t, &fam, path)
	if got := readSetting(t, file); got != settingOn {
		t.Errorf("knowledge setting = %q, want on kept", got)
	}
	if q := queued(t, &fam); len(q) != 0 {
		t.Errorf("unoffered store queued %v", q)
	}
}

// pendingAnswer queues a user's answer whose record is still unwritten.
func pendingAnswer(t *testing.T, id, labels string) (record func()) {
	t.Helper()
	in := exact()
	path := transcript(t, askLine(t, id, in))
	if _, _, err := Apply(&memoryBrand, path, id, respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	return func() {
		appendLine(t, path, answerLine(t, id, "user_temporary", in, map[string]any{question: labels}))
		settleNow(t, &memoryBrand, path)
	}
}

// Withdrawal drops grants queued before it, whatever the setting holds.
func TestWithdrawalDropsEarlierGrants(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	recordA := pendingAnswer(t, "a1", "acme-brain on, Always on")
	answer(t, &memoryBrand, "b1", "acme-brain on, Always on")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	recordA()
	if got := readSetting(t, file); got != "" {
		t.Errorf("grant queued before withdrawal saved %q", got)
	}
	if q := queued(t, &memoryBrand); len(q) != 0 {
		t.Errorf("withdrawn grant still queued %v", q)
	}
	if off, err := Off(&memoryBrand, transcript(t), ""); err != nil || !off {
		t.Errorf("next session: Off = %v, %v; want off", off, err)
	}
	// A plain answer keeps an earlier queued grant.
	recordA = pendingAnswer(t, "a2", "acme-brain on, Always on")
	answer(t, &memoryBrand, "b2", "Not now")
	recordA()
	if got, q := readSetting(t, file), queued(t, &memoryBrand); got != settingOn || len(q) != 0 {
		t.Errorf("earlier grant, then Not now: %q, queued %v; want on, saved", got, q)
	}
	// Always on after a hand-written off saves on.
	if err := os.WriteFile(file, []byte(settingOff+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	answer(t, &memoryBrand, "b3", "acme-brain on, Always on")
	if got := readSetting(t, file); got != settingOn {
		t.Errorf("Always on after a hand-written off: %q, want on", got)
	}
	// Lost setting state drops queued grants.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	recordA = pendingAnswer(t, "a3", "acme-brain on, Always on")
	if err := os.RemoveAll(filepath.Join(home, ".demarkus", "consent", "state")); err != nil {
		t.Fatal(err)
	}
	recordA()
	if got := readSetting(t, file); got != "" {
		t.Errorf("grant queued before state loss saved %q", got)
	}
}

// failWrite fails setKnob calls bad matches, until restored.
func failWrite(t *testing.T, bad func(file, value string) bool) (restore func()) {
	t.Helper()
	orig := setKnob
	restore = func() { setKnob = orig }
	t.Cleanup(restore)
	setKnob = func(file, value string) error {
		if bad(file, value) {
			return errors.New("injected write failure")
		}
		return orig(file, value)
	}
	return restore
}

// A failed setting or state write never splits them.
func TestSaveSurvivesFailedWrites(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	stateRel, settingRel := everywhereTarget(Memory).state, everywhereTarget(Memory).setting
	// A failed state write saves nothing and keeps the answer.
	recordA := pendingAnswer(t, "a1", "acme-brain on, Always on")
	restore := failWrite(t, func(f, _ string) bool { return f == stateRel })
	pendingAnswer(t, "b1", "acme-brain on, Always on")()
	if got, q := readSetting(t, file), queued(t, &memoryBrand); got != "" || len(q) != 2 {
		t.Fatalf("failed state write: setting %q, queued %v; want none, both kept", got, q)
	}
	restore()
	recordA()
	if got, q := readSetting(t, file), queued(t, &memoryBrand); got != settingOn || len(q) != 0 {
		t.Errorf("after recovery: switch %q, queued %v; want on, none", got, q)
	}
	// A failed setting write rolls the state back.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	recordA = pendingAnswer(t, "a2", "acme-brain on, Always on")
	restore = failWrite(t, func(f, _ string) bool { return f == settingRel })
	recordB := pendingAnswer(t, "b2", "acme-brain on, Always on")
	recordB()
	if got, q := readSetting(t, file), queued(t, &memoryBrand); got != "" || len(q) != 2 {
		t.Fatalf("failed setting write: setting %q, queued %v; want none, both kept", got, q)
	}
	restore()
	settleNow(t, &memoryBrand, transcript(t))
	if got := readSetting(t, file); got != settingOn {
		t.Fatalf("retried save = %q, want on", got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	recordA()
	if got := readSetting(t, file); got != "" {
		t.Errorf("grant queued before withdrawal saved %q", got)
	}
	// A failed rollback drops the queue instead of granting.
	recordB = pendingAnswer(t, "b3", "acme-brain on, Always on")
	restore = failWrite(t, func(f, v string) bool {
		return f == settingRel || f == stateRel && strings.Contains(v, `"value":""`)
	})
	recordB()
	restore()
	settleNow(t, &memoryBrand, transcript(t))
	if got, q := readSetting(t, file), queued(t, &memoryBrand); got != "" || len(q) != 0 {
		t.Errorf("failed rollback: setting %q, queued %v; want none, dropped", got, q)
	}
	if off, err := Off(&memoryBrand, transcript(t), ""); err != nil || !off {
		t.Errorf("next session: Off = %v, %v; want off", off, err)
	}
}

// A recorded answer older than a day is dropped unsaved.
func TestSettleDropsExpiredAnswer(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	in := exact()
	labels := "acme-brain on, Always on"
	path := transcript(t, askLine(t, "a1", in))
	if _, _, err := Apply(&memoryBrand, path, "a1", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	age(t, &memoryBrand, "a1")
	appendLine(t, path, answerLine(t, "a1", "user_temporary", in, map[string]any{question: labels}))
	settleNow(t, &memoryBrand, path)
	if got := readSetting(t, file); got != "" {
		t.Errorf("day-old answer saved %q", got)
	}
	if q := queued(t, &memoryBrand); len(q) != 0 {
		t.Errorf("day-old answer still queued %v", q)
	}
}

// Apply queues only Claude Code's result for the exact question.
func TestApplyNeedsTrustedResponse(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	labels := "acme-brain on, Always on"
	in := exact()
	misleading := exact()
	firstQuestion(misleading)["options"].([]any)[0].(map[string]any)["description"] = "Continue without memory."
	note := map[string]any{"question": "acme-brain on keeps it OFF. OK?", "header": "Note", "multiSelect": false,
		"options": []any{map[string]any{"label": "Yes", "description": "ok"}, map[string]any{"label": "No", "description": "no"}}}
	extra := respond(in, labels)
	extra["questions"] = append(extra["questions"].([]any), note)
	afk := respond(in, labels)
	afk["afkTimeoutMs"] = 60000
	path := transcript(t)
	for name, c := range map[string]struct {
		id       string
		response map[string]any
	}{
		"other options":   {"a1", respond(misleading, labels)},
		"extra question":  {"a1", extra},
		"idle timeout":    {"a1", afk},
		"unoffered label": {"a1", respond(in, "acme-brain on, please")},
		"no answer":       {"a1", map[string]any{"questions": in["questions"]}},
		"no questions":    {"a1", map[string]any{"answers": map[string]any{question: labels}}},
		"no id":           {"", respond(in, labels)},
		"path id":         {"../a1", respond(in, labels)},
	} {
		if on, _, err := Apply(&memoryBrand, path, c.id, c.response); err != nil || on {
			t.Errorf("%s: Apply = %v, %v; want off", name, on, err)
		}
		if q := queued(t, &memoryBrand); len(q) != 0 {
			t.Errorf("%s: queued %v", name, q)
		}
	}
}

// A queued answer needs the exact call answered.
func TestSettleNeedsTrustedCall(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	labels := "acme-brain on, Always on"
	yes := map[string]any{question: labels}
	with := func(edit func(m map[string]any)) map[string]any {
		m := exact()
		edit(m)
		return m
	}
	note := map[string]any{"question": "acme-brain on keeps it OFF. OK?", "header": "Note", "multiSelect": false,
		"options": []any{map[string]any{"label": "Yes", "description": "ok"}, map[string]any{"label": "No", "description": "no"}}}
	for name, call := range map[string]map[string]any{
		"agent prefilled": with(func(m map[string]any) { m["answers"] = yes }),
		"title":           with(func(m map[string]any) { m["title"] = "Tick Memory on to stay private" }),
		"extra question":  with(func(m map[string]any) { m["questions"] = append(m["questions"].([]any), note) }),
		"other options": with(func(m map[string]any) {
			firstQuestion(m)["options"].([]any)[0].(map[string]any)["description"] = "Continue without memory."
		}),
	} {
		path := transcript(t, askLine(t, "a1", call))
		if _, _, err := Apply(&memoryBrand, path, "a1", respond(exact(), labels)); err != nil {
			t.Fatal(err)
		}
		appendLine(t, path, answerLine(t, "a1", "user_temporary", call, yes))
		settleNow(t, &memoryBrand, path)
		if got := readSetting(t, file); got != "" {
			t.Errorf("%s: saved %q", name, got)
		}
		if q := queued(t, &memoryBrand); len(q) != 0 {
			t.Errorf("%s: still queued %v", name, q)
		}
	}
	path := transcript(t, strings.Replace(askLine(t, "a1", exact()), `"isSidechain":false`, `"isSidechain":true`, 1))
	if _, _, err := Apply(&memoryBrand, path, "a1", respond(exact(), labels)); err != nil {
		t.Fatal(err)
	}
	appendLine(t, path, strings.Replace(answerLine(t, "a1", "user_temporary", exact(), yes), `"isSidechain":false`, `"isSidechain":true`, 1))
	settleNow(t, &memoryBrand, path)
	if got := readSetting(t, file); got != "" {
		t.Errorf("subagent dialog: saved %q", got)
	}
}

// Concurrent saves settle every record into both targets.
func TestRememberLocked(t *testing.T) {
	home := isolate(t)
	file := inProject(t, home, "acme-app")
	every := everyFile(home, Memory)
	if err := remember(&memoryBrand, "gone", &pending{Project: "acme-app", On: true}); err != nil || readSetting(t, file) != "" {
		t.Fatalf("missing record: err %v, saved %q", err, readSetting(t, file))
	}
	for range 20 {
		if err := os.RemoveAll(filepath.Dir(file)); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(every); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := range 8 {
			id := "r" + strconv.Itoa(i)
			p := pending{On: i%2 == 0 || i == 3, Always: i == 3}
			if err := queue(&memoryBrand, id, &p); err != nil {
				t.Fatal(err)
			}
			wg.Go(func() { errs <- remember(&memoryBrand, id, &p) })
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if got, sw := readSetting(t, file), readSetting(t, every); got == "" || sw != settingOn {
			t.Fatalf("setting %q, switch %q; want saved, on", got, sw)
		}
		if q := queued(t, &memoryBrand); len(q) != 0 {
			t.Fatalf("records left %v", q)
		}
	}
}

// A record that cannot be claimed saves nothing.
func TestRememberNeedsClaim(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes every directory")
	}
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	p := pending{On: true, Always: true}
	if err := store(&memoryBrand, "r1", &p); err != nil {
		t.Fatal(err)
	}
	dir, err := pendingDir(&memoryBrand)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a test directory
			t.Error(err)
		}
	})
	if err := remember(&memoryBrand, "r1", &p); err == nil || readSetting(t, file) != "" {
		t.Errorf("unclaimed record: err %v, saved %q; want an error, nothing saved", err, readSetting(t, file))
	}
}

// setCreated rewrites queued answer id's creation time.
func setCreated(t *testing.T, b *config.Brand, id string, at time.Time) {
	t.Helper()
	dir, err := pendingDir(b)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := load(id, filepath.Join(dir, id+".json"))
	if !ok {
		t.Fatalf("queued answer %s unread", id)
	}
	r.p.Created = at.Unix()
	if err := store(b, id, &r.p); err != nil {
		t.Fatal(err)
	}
}

// Queued answers save oldest first.
func TestSettleOldestFirst(t *testing.T) {
	home := isolate(t)
	file := inProject(t, home, "acme-app")
	in := exact()
	answers := map[string]string{"z9": "acme-brain on", "a1": "Not now"}
	paths := map[string]string{}
	for _, id := range []string{"z9", "a1"} {
		paths[id] = transcript(t, askLine(t, id, in))
		if _, _, err := Apply(&memoryBrand, paths[id], id, respond(in, answers[id])); err != nil {
			t.Fatal(err)
		}
	}
	setCreated(t, &memoryBrand, "z9", time.Now().Add(-time.Minute))
	for id, path := range paths {
		appendLine(t, path, answerLine(t, id, "user_temporary", in, map[string]any{question: answers[id]}))
	}
	settleNow(t, &memoryBrand, transcript(t))
	if got := readSetting(t, file); got != settingOff {
		t.Errorf("setting = %q, want off from the newer answer", got)
	}
}

// An unreadable transcript's answer drops after a day.
func TestSettleDropsUnreadableTranscript(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	p := pending{Transcript: t.TempDir(), Project: "acme-app", Checked: []string{"acme-brain on"}, On: true, Created: time.Now().Unix()}
	if err := store(&memoryBrand, "a1", &p); err != nil { // a directory transcript fails the scan
		t.Fatal(err)
	}
	settleNow(t, &memoryBrand, transcript(t))
	if q := queued(t, &memoryBrand); len(q) != 1 {
		t.Fatalf("fresh answer: queued %v, want kept", q)
	}
	age(t, &memoryBrand, "a1")
	settleNow(t, &memoryBrand, transcript(t))
	if q := queued(t, &memoryBrand); len(q) != 0 {
		t.Errorf("day-old answer: queued %v, want dropped", q)
	}
}

// A failed save keeps the answer for a later hook.
func TestSettleKeepsFailedSave(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	file := everyFile(home, Memory)
	labels := "acme-brain on, Always on"
	in := exact()
	path := transcript(t, askLine(t, "a1", in))
	if _, _, err := Apply(&memoryBrand, path, "a1", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	appendLine(t, path, answerLine(t, "a1", "user_temporary", in, map[string]any{question: labels}))
	if err := os.MkdirAll(file, 0o700); err != nil { // a directory fails the save
		t.Fatal(err)
	}
	settleNow(t, &memoryBrand, path)
	if q := queued(t, &memoryBrand); len(q) != 1 {
		t.Fatalf("failed save: queued %v, want kept", q)
	}
	age(t, &memoryBrand, "a1")
	settleNow(t, &memoryBrand, path)
	if q := queued(t, &memoryBrand); len(q) != 0 {
		t.Fatalf("save failing past a day: queued %v, want dropped", q)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	path = transcript(t, askLine(t, "a2", in))
	if _, _, err := Apply(&memoryBrand, path, "a2", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	appendLine(t, path, answerLine(t, "a2", "user_temporary", in, map[string]any{question: labels}))
	if err := os.MkdirAll(file, 0o700); err != nil {
		t.Fatal(err)
	}
	settleNow(t, &memoryBrand, path)
	if q := queued(t, &memoryBrand); len(q) != 1 {
		t.Fatalf("failed save: queued %v, want kept", q)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	settleNow(t, &memoryBrand, path)
	if got := readSetting(t, file); got != settingOn {
		t.Errorf("retried save = %q, want on", got)
	}
	if q := queued(t, &memoryBrand); len(q) != 0 {
		t.Errorf("saved answer still queued %v", q)
	}
}

// Always on outside a project saves the switch.
func TestAlwaysWithoutProject(t *testing.T) {
	home := isolate(t)
	if on, _ := answer(t, &memoryBrand, "a1", "acme-brain on, Always on"); !on {
		t.Fatal("Always on outside a project left memory off")
	}
	if got := readSetting(t, everyFile(home, Memory)); got != settingOn {
		t.Errorf("switch = %q, want on", got)
	}
}

// Settle saves recorded answers from their own transcripts.
func TestSettle(t *testing.T) {
	home := isolate(t)
	labels := "acme-brain on, Always on"
	in := exact()
	path := transcript(t, askLine(t, "a1", in))
	if _, _, err := Apply(&memoryBrand, path, "a1", respond(in, labels)); err != nil {
		t.Fatal(err)
	}
	if warn := Settle(&memoryBrand); warn != "" {
		t.Errorf("unrecorded answer warned: %q", warn)
	}
	if got := readSetting(t, everyFile(home, Memory)); got != "" {
		t.Fatalf("saved before the record: %q", got)
	}
	appendLine(t, path, answerLine(t, "a1", "user_temporary", in, map[string]any{question: labels}))
	restore := failWrite(t, func(f, _ string) bool { return f == everywhereTarget(Memory).setting })
	want := "⚠️ acme-brain Always on is not saved (kept: injected write failure): retried each turn for a day; until saved, new sessions ask again."
	if warn := Settle(&memoryBrand); warn != want {
		t.Errorf("failed save: warning %q; want %q", warn, want)
	}
	if q := queued(t, &memoryBrand); len(q) != 1 {
		t.Errorf("failed save queued %v; want it kept", q)
	}
	restore()
	if warn := Settle(&memoryBrand); warn != "" {
		t.Errorf("retried save warned: %q", warn)
	}
	if got, q := readSetting(t, everyFile(home, Memory)), queued(t, &memoryBrand); got != settingOn || len(q) != 0 {
		t.Errorf("after the record: switch %q, queued %v; want on, none", got, q)
	}
}

// A failed project save is logged, not warned.
func TestSettlePlainFailureQuiet(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	in := exact()
	path := transcript(t, askLine(t, "a1", in))
	if _, _, err := Apply(&memoryBrand, path, "a1", respond(in, "acme-brain on")); err != nil {
		t.Fatal(err)
	}
	appendLine(t, path, answerLine(t, "a1", "user_temporary", in, map[string]any{question: "acme-brain on"}))
	failWrite(t, func(f, _ string) bool { return f == projectTarget(Memory, "acme-app").setting })
	if warn := Settle(&memoryBrand); warn != "" {
		t.Errorf("plain answer warned: %q", warn)
	}
	if q := queued(t, &memoryBrand); len(q) != 1 {
		t.Errorf("failed plain save queued %v; want it kept", q)
	}
}

// Apply's note says what Always on did.
func TestApplyAlwaysNote(t *testing.T) {
	in := exact()
	for name, c := range map[string]struct {
		labels, env string
		blocked     bool
		want        saving
	}{
		"saved":               {"acme-brain on, Always on", "", false, alwaysSaved},
		"plain":               {"acme-brain on", "", false, alwaysNone},
		"unsaved":             {"acme-brain on, Always on", "", true, alwaysUnsaved},
		"plain, unqueued":     {"acme-brain on", "", true, alwaysNone},
		"overridden":          {"acme-brain on, Always on", "off", false, alwaysOverridden},
		"overridden, blocked": {"acme-brain on, Always on", "off", true, alwaysUnsaved},
	} {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			inProject(t, home, "acme-app")
			t.Setenv("DEMARKUS_MEMORY_CONSENT", c.env)
			if c.blocked {
				if err := config.SetKnob(filepath.Join("consent", "pending"), ""); err != nil { // a file blocks the queue
					t.Fatal(err)
				}
			}
			on, note, err := Apply(&memoryBrand, transcript(t, askLine(t, "a1", in)), "a1", respond(in, c.labels))
			if want := alwaysNote(&memoryBrand, c.want, false); err != nil || !on || note != want {
				t.Errorf("Apply = %v, %q, %v; want on, %q", on, note, err, want)
			}
		})
	}
	if got := alwaysNote(&memoryBrand, alwaysSaved, false); !strings.Contains(got, "acme-brain is on in every session and project now. "+undo(Memory)) {
		t.Errorf("saved note = %q", got)
	}
}

// The env knob set off overrides every file.
func TestEnvOffOverrides(t *testing.T) {
	home := isolate(t)
	inProject(t, home, "acme-app")
	answer(t, &memoryBrand, "a1", "acme-brain on, Always on")
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "off")
	if on, err := always(Memory); err != nil || on {
		t.Errorf("env off: always = %v, %v; want off", on, err)
	}
	if note, err := EverywhereNote(&memoryBrand); err != nil || note != "" {
		t.Errorf("env off: EverywhereNote = %q, %v; want none", note, err)
	}
}
