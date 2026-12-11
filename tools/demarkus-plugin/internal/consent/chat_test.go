package consent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

const chat1 = "0cc739cf-a9ef-4ebd-8cd7-6f1cb914986a"
const chat2 = "1cc739cf-a9ef-4ebd-8cd7-6f1cb914986a"

const (
	memoryQ    = `acme-brain opt-in: may acme-brain read and write your memory in this chat? Reply "yes" (this chat), "always" (every chat, every project) or "no".`
	knowledgeQ = `acme-knowledge opt-in: may acme-knowledge publish and edit in the knowledge system in this chat? Reply "yes" (this chat), "always" (every chat, every project) or "no".`
)

// cursorProject sets the Cursor project dir; returns its slug.
func cursorProject(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shop")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CURSOR_PROJECT_DIR", dir)
	return "shop"
}

// chatLog is a Cursor transcript built turn by turn.
type chatLog struct {
	t    *testing.T
	path string
}

func newChatLog(t *testing.T) *chatLog {
	t.Helper()
	return &chatLog{t: t, path: transcript(t)}
}

// line appends one transcript entry.
func (c *chatLog) line(v map[string]any) {
	c.t.Helper()
	appendLine(c.t, c.path, record(c.t, v))
}

// said appends a message from role.
func (c *chatLog) said(role, text string) {
	c.t.Helper()
	c.line(map[string]any{"role": role, "message": map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}})
}

// turn appends a prompt, the agent's reply, and turn end.
func (c *chatLog) turn(user, agent string) {
	c.t.Helper()
	c.said("user", user)
	c.said("assistant", agent)
	c.line(map[string]any{"type": "turn_ended", "status": "success"})
}

// reply sends text from hooks as one prompt in chat.
func (c *chatLog) reply(chat, text string, hooks ...*config.Brand) {
	c.t.Helper()
	for _, b := range hooks {
		if err := Prompt(b, &ChatPrompt{chat, c.path, text}); err != nil {
			c.t.Fatalf("Prompt(%q): %v", text, err)
		}
	}
}

// isOff reports b's store off in chat.
func isOff(t *testing.T, b *config.Brand, chat string) bool {
	t.Helper()
	off, err := Off(b, "", chat)
	if err != nil {
		t.Fatal(err)
	}
	return off
}

// siblings is the memory and knowledge brands of one family.
func siblings() (brain, know config.Brand) {
	brain, know = familyBrand, familyBrand
	brain.PluginName, brain.Surface = "acme-brain", Memory
	return brain, know
}

func TestChatReply(t *testing.T) {
	for _, tc := range []struct {
		reply, setting, every string
		on                    bool
	}{
		{"yes", settingOn, "", true},
		{" Always! ", "", settingOn, true},
		{`"yes".`, settingOn, "", true},
		{"no", settingOff, "", false},
	} {
		t.Run(tc.reply, func(t *testing.T) {
			home := isolate(t)
			slug := cursorProject(t)
			b := memoryBrand
			log := newChatLog(t)
			log.turn("what is in the soul", memoryQ)
			log.reply(chat1, tc.reply, &b)
			if got := isOff(t, &b, chat1); got == tc.on {
				t.Errorf("off = %v after %q", got, tc.reply)
			}
			if v, err := config.Knob("", projectTarget(Memory, slug).setting); err != nil || v != tc.setting {
				t.Errorf("project setting = %q, %v; want %q", v, err, tc.setting)
			}
			if v := readSetting(t, everyFile(home, Memory)); v != tc.every {
				t.Errorf("every-project switch = %q; want %q", v, tc.every)
			}
		})
	}
}

func TestChatReplyNeedsTheQuestionLastTurn(t *testing.T) {
	isolate(t)
	cursorProject(t)
	b := memoryBrand
	log := newChatLog(t)
	log.turn("hi", "Hello. What should I do?")
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes with no question turned memory on")
	}
	log.turn("what is in the soul", memoryQ)
	log.turn("what do you mean?", "It is the opt-in question.")
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes to a question two turns back turned memory on")
	}
	log.turn("ok", "Delete the 40 stale cache files? Reply yes.\n\n<!-- "+memoryQ+" -->")
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes to a message holding more than the question turned memory on")
	}
	log.said("user", "ok")
	log.line(map[string]any{"role": "assistant", "message": map[string]any{"content": []map[string]any{
		{"type": "text", "text": "Delete the 40 stale cache files? Reply yes."}, {"type": "text", "text": memoryQ}}}})
	log.line(map[string]any{"type": "turn_ended", "status": "success"})
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes to a two-part message ending in the question turned memory on")
	}
	log.turn("ok", memoryQ)
	log.said("user", "what is that?")
	log.said("assistant", "Delete the stale cache? (yes/no)")
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes after an unfinished later turn answered the earlier question")
	}
	log.turn("ok", memoryQ)
	log.said("assistant", "Delete the stale cache? (yes/no)")
	log.line(map[string]any{"type": "turn_ended", "status": "success"})
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes after a later turn with no prompt answered the earlier question")
	}
	log.turn("ok", memoryQ)
	log.line(map[string]any{"role": "assistant", "message": map[string]any{"content": []map[string]any{{"type": "tool_use", "name": "Shell"}}}})
	log.line(map[string]any{"type": "turn_ended", "status": "success"})
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes after a later tool-only turn answered the earlier question")
	}
	log.turn("ok", memoryQ)
	log.said("user", "what is that?")
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes after an unanswered later prompt answered the earlier question")
	}
	log.turn("ok", memoryQ)
	appendLine(t, log.path, `{"role":"assistant","message":{"content":[{"type":"te`)
	if err := Prompt(&b, &ChatPrompt{chat1, log.path, "yes"}); err == nil || !isOff(t, &b, chat1) {
		t.Errorf("yes after a cut-short final line: err %v; want an error, memory off", err)
	}
	log = newChatLog(t)
	log.turn("ok", "\n "+strings.ReplaceAll(memoryQ, `"`, "“")+"\n")
	log.said("user", "yes")
	log.reply(chat1, "yes", &b)
	if isOff(t, &b, chat1) {
		t.Error("yes to a curly-quote question, prompt already logged, left memory off")
	}
}

func TestChatUnreadableTranscript(t *testing.T) {
	isolate(t)
	cursorProject(t)
	b := memoryBrand
	log := newChatLog(t)
	log.said("user", "hi")
	appendLine(t, log.path, "{broken\n")
	log.turn("what is in the soul", memoryQ)
	if err := Prompt(&b, &ChatPrompt{chat1, log.path, "yes"}); err == nil || !isOff(t, &b, chat1) {
		t.Errorf("unreadable line: err %v, off %v; want an error, memory off", err, isOff(t, &b, chat1))
	}
}

func TestChatFirstAnswerHolds(t *testing.T) {
	isolate(t)
	cursorProject(t)
	b := memoryBrand
	log := newChatLog(t)
	log.turn("hi", memoryQ)
	log.reply(chat1, "no", &b)
	log.turn("no", "Memory is off.")
	log.turn("/soul", memoryQ)
	log.reply(chat1, "yes", &b)
	if !isOff(t, &b, chat1) {
		t.Error("yes to a re-shown question overrode the no")
	}
	brain, know := siblings()
	log.turn("hi", memoryQ)
	log.reply(chat2, "no", &brain, &know)
	log.turn("/soul", memoryQ)
	log.reply(chat2, "yes", &brain, &know)
	if !isOff(t, &brain, chat2) {
		t.Error("with knowledge unanswered, a re-shown question overrode memory's no")
	}
}

func TestChatFamilyInTurn(t *testing.T) {
	isolate(t)
	cursorProject(t)
	brain, know := siblings()
	log := newChatLog(t)
	log.turn("hi", memoryQ)
	log.reply(chat1, "yes", &know, &brain)
	if isOff(t, &brain, chat1) || !isOff(t, &know, chat1) {
		t.Error("memory's yes did not answer memory alone")
	}
	log.turn("yes", knowledgeQ)
	log.reply(chat1, "always", &brain, &know)
	if isOff(t, &know, chat1) {
		t.Error("knowledge's always left it off")
	}
	if v, err := config.Knob("", everywhereTarget(Knowledge).setting); err != nil || v != settingOn {
		t.Errorf("knowledge switch = %q, %v", v, err)
	}
	other := strings.Replace(chat1, "0", "1", 1)
	log.turn("always", "Both asked at once.\n"+memoryQ+"\n"+knowledgeQ)
	log.reply(other, "yes", &brain, &know)
	if !isOff(t, &brain, other) {
		t.Error("a reply to two questions at once was recorded")
	}
}

func TestChatRefusalAsksOnce(t *testing.T) {
	isolate(t)
	cursorProject(t)
	brain, know := siblings()
	refusal := func(b *config.Brand, chat, gen string) string {
		t.Helper()
		v, err := readChat(b, chat, "")
		if err != nil {
			t.Fatal(err)
		}
		return v.chatAdvice(gen)
	}
	asks := func(got, q string) bool {
		return strings.HasPrefix(got, "Ask the user exactly this, alone in your message, then stop and wait: "+q)
	}
	if got := refusal(&brain, chat1, "g1"); !asks(got, memoryQ) || !strings.Contains(got, "or ask again in this chat") {
		t.Errorf("first refusal = %q, want the question, asked once", got)
	}
	if got := refusal(&brain, chat1, "g1"); !asks(got, memoryQ) {
		t.Errorf("same turn's second refusal = %q, want the question", got)
	}
	if got := refusal(&brain, chat1, "g2"); got != askedChat {
		t.Errorf("later turn's refusal = %q, want no re-ask", got)
	}
	if got := refusal(&know, chat1, "g2"); !asks(got, knowledgeQ) {
		t.Errorf("knowledge's first refusal = %q, want its question", got)
	}
	other := strings.Replace(chat1, "0", "1", 1)
	log := newChatLog(t)
	log.turn("what is in the soul", memoryQ)
	log.reply(other, "no", &brain, &know)
	if got := refusal(&brain, other, "g3"); got != askedChat {
		t.Errorf("refusal after no = %q, want no re-ask", got)
	}
	log.turn("publish it", "Memory stays off for this chat.")
	log.reply(other, "yes", &brain, &know)
	if !isOff(t, &brain, other) {
		t.Error("yes without the question turned memory on after a no")
	}
	third := strings.Replace(chat1, "0", "2", 1)
	refusal(&brain, third, "g4")
	log.turn("what is in the soul", memoryQ)
	log.reply(third, "yes", &brain, &know)
	if isOff(t, &brain, third) {
		t.Error("yes to the refusal's question left memory off")
	}
}

func TestChatPromptErrors(t *testing.T) {
	isolate(t)
	cursorProject(t)
	b := memoryBrand
	log := newChatLog(t)
	log.turn("hi", memoryQ)
	for _, id := range []string{"", "../x", "a/b"} {
		if err := Prompt(&b, &ChatPrompt{id, log.path, "yes"}); err == nil {
			t.Errorf("chat id %q accepted", id)
		}
		if _, err := readChat(&b, id, ""); err == nil {
			t.Errorf("readChat(%q) accepted", id)
		}
	}
	if err := Prompt(&b, &ChatPrompt{chat1, "", "yes"}); err == nil {
		t.Error("reply with no transcript accepted")
	}
	if err := Prompt(&b, &ChatPrompt{chat1, "", "what is in the soul"}); err != nil {
		t.Errorf("non-reply prompt: %v", err)
	}
	plain := config.Brand{PluginName: "acme-brain", Surface: Memory}
	if err := Prompt(&plain, &ChatPrompt{"", "", "yes"}); err != nil {
		t.Errorf("non-consent brand: %v", err)
	}
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "on")
	log.reply(chat1, "no", &b)
	if isOff(t, &b, chat1) {
		t.Error("env on, yet a no turned memory off")
	}
}

func TestChatLongTranscript(t *testing.T) {
	isolate(t)
	cursorProject(t)
	b := memoryBrand
	log := newChatLog(t)
	log.turn("hi", strings.Repeat("x", transcriptTail+10))
	log.turn("what is in the soul", memoryQ)
	log.reply(chat1, "yes", &b)
	if isOff(t, &b, chat1) {
		t.Error("question after a long line not found")
	}
}

// noticeOf is chat's next Notice for b.
func noticeOf(t *testing.T, b *config.Brand, chat string) string {
	t.Helper()
	v, err := readChat(b, chat, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Notice()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A saved always, even projectless, tells its undo once.
func TestChatAlwaysSaved(t *testing.T) {
	home := isolate(t)
	b := memoryBrand
	log := newChatLog(t)
	log.turn("hi", memoryQ)
	if err := Prompt(&b, &ChatPrompt{chat1, log.path, "always"}); err != nil {
		t.Fatal(err)
	}
	if rec, err := loadChat(chat1); err != nil || rec.States[Memory] != chatOn || !rec.Always[Memory] {
		t.Errorf("saved always: record %+v, %v; want on, untold", rec, err)
	}
	if v := readSetting(t, everyFile(home, Memory)); v != settingOn {
		t.Errorf("switch = %q, want on", v)
	}
	if got := noticeOf(t, &b, chat1); got != alwaysNote(&b, alwaysSaved, true) || !strings.Contains(got, "on in every chat and project") || !strings.Contains(got, undo(Memory)+" Then retry the call.") {
		t.Errorf("first notice = %q; want on everywhere, the undo, retry", got)
	}
	if got := noticeOf(t, &b, chat1); got != "" {
		t.Errorf("second notice = %q, want none", got)
	}
	cursorProject(t)
	if isOff(t, &b, strings.Replace(chat1, "0", "1", 1)) {
		t.Error("another chat in a project was asked again")
	}
}

func TestChatUnsavedAlwaysUncleared(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes every directory")
	}
	home := isolate(t)
	cursorProject(t)
	b := memoryBrand
	flagAlways(t, chat1, Memory)
	dir := filepath.Join(home, ".demarkus", filepath.Dir(chatPath(chat1)))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	})
	for i := range 2 {
		v, err := readChat(&b, chat1, "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := v.Notice()
		if got != "" || err == nil || !strings.Contains(err.Error(), "could not be cleared") || strings.Contains(err.Error(), "retry") {
			t.Errorf("call %d with an unwritable record = %q, %v; want the uncleared error, no retry", i, got, err)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	v, err := readChat(&b, chat1, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.Notice(); got != alwaysNote(&b, alwaysUnsaved, true) || err != nil {
		t.Errorf("once writable = %q, %v; want the notice", got, err)
	}
}

// An unsaved always says so, even under an off override.
func TestChatAlwaysUnsaved(t *testing.T) {
	for _, env := range []string{"", "off"} {
		t.Run("env="+env, func(t *testing.T) {
			home := isolate(t)
			cursorProject(t)
			if env != "" {
				t.Setenv("DEMARKUS_MEMORY_CONSENT", env)
			}
			restore := failWrite(t, func(f, _ string) bool { return f == everywhereTarget(Memory).setting })
			b := memoryBrand
			log := newChatLog(t)
			log.turn("hi", memoryQ)
			if err := Prompt(&b, &ChatPrompt{chat1, log.path, "always"}); !errors.Is(err, ErrChatOnly) {
				t.Errorf("unsaved always: err %v; want ErrChatOnly", err)
			}
			restore()
			if v := readSetting(t, everyFile(home, Memory)); v != "" {
				t.Errorf("failed save left switch %q", v)
			}
			if isOff(t, &b, chat1) {
				t.Error("unsaved always left this chat off")
			}
			if got := noticeOf(t, &b, chat1); got != alwaysNote(&b, alwaysUnsaved, true) {
				t.Errorf("first notice = %q", got)
			}
			if got := noticeOf(t, &b, chat1); got != "" {
				t.Errorf("second notice = %q, want none", got)
			}
			if v := readSetting(t, everyFile(home, Memory)); v != "" {
				t.Errorf("the notice retried the save: switch %q", v)
			}
			if isOff(t, &b, chat1) {
				t.Error("unsaved always turned this chat off")
			}
		})
	}
}

// An env override's always tells the user once.
func TestChatAlwaysOverridden(t *testing.T) {
	home := isolate(t)
	cursorProject(t)
	t.Setenv("DEMARKUS_MEMORY_CONSENT", "off")
	b := memoryBrand
	log := newChatLog(t)
	log.turn("hi", memoryQ)
	if err := Prompt(&b, &ChatPrompt{chat1, log.path, "always"}); err != nil {
		t.Fatal(err)
	}
	if v := readSetting(t, everyFile(home, Memory)); v != settingOn {
		t.Errorf("switch = %q, want on", v)
	}
	if isOff(t, &b, chat1) {
		t.Error("overridden always left this chat off")
	}
	for i, want := range []string{alwaysNote(&b, alwaysOverridden, true), ""} {
		if got := noticeOf(t, &b, chat1); got != want {
			t.Errorf("notice %d = %q; want %q", i, got, want)
		}
	}
	if got := alwaysNote(&b, alwaysOverridden, true); !strings.Contains(got, "`DEMARKUS_MEMORY_CONSENT` is set and overrides it: later chats follow that variable.") {
		t.Errorf("overridden note = %q", got)
	}
}

// flagAlways marks store s's always answer untold in chat.
func flagAlways(t *testing.T, chat, s string) {
	t.Helper()
	err := withChat(chat, func(r *chatRecord) (bool, error) {
		r.States[s] = chatOn
		r.Always = map[string]bool{s: true}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestChatUnsavedAlwaysOnce(t *testing.T) {
	isolate(t)
	cursorProject(t)
	brain, know := siblings()
	flagAlways(t, chat1, Knowledge)
	view := func(b *config.Brand, chat string) *View {
		t.Helper()
		v, err := readChat(b, chat, "")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got, err := view(&brain, chat1).Notice(); got != "" || err != nil {
		t.Errorf("memory got knowledge's notice: %q", got)
	}
	views := make([]*View, 8)
	for i := range views {
		views[i] = view(&know, chat1)
	}
	var told atomic.Int32
	var wg sync.WaitGroup
	for _, v := range views {
		wg.Go(func() {
			if got, err := v.Notice(); err == nil && got == alwaysNote(&know, alwaysUnsaved, true) {
				told.Add(1)
			}
		})
	}
	wg.Wait()
	if n := told.Load(); n != 1 {
		t.Errorf("concurrent calls told %d times, want 1", n)
	}

	flagAlways(t, chat2, Memory)
	if err := saveSetting(Memory, true, true); err != nil {
		t.Fatal(err)
	}
	if got, err := view(&brain, chat2).Notice(); got != alwaysNote(&brain, alwaysSaved, true) || err != nil {
		t.Errorf("notice after always saved elsewhere = %q, %v; want the undo", got, err)
	}
	if rec, err := loadChat(chat2); err != nil || len(rec.Always) != 0 {
		t.Errorf("flag kept after its notice: %v, %v", rec.Always, err)
	}
}

func TestChatQuestionDelivered(t *testing.T) {
	isolate(t)
	cursorProject(t)
	b := memoryBrand
	log := newChatLog(t)
	log.turn("what is in the soul", "Memory is off for this chat.")
	refusal := func(gen string) string {
		t.Helper()
		v, err := readChat(&b, chat1, log.path)
		if err != nil {
			t.Fatal(err)
		}
		return v.chatAdvice(gen)
	}
	if got := refusal("g1"); got == askedChat {
		t.Fatal("first refusal did not ask")
	}
	if got := refusal("g2"); got == askedChat {
		t.Error("a question never shown was not asked again")
	}
	log.said("user", "what is in the soul")
	log.line(map[string]any{"role": "assistant", "message": map[string]any{"content": []map[string]any{
		{"type": "text", "text": "Memory is off."}, {"type": "text", "text": memoryQ}}}})
	log.line(map[string]any{"type": "turn_ended", "status": "success"})
	if got := refusal("g2b"); got == askedChat {
		t.Error("a question shown inside a longer message counted as asked")
	}
	log.turn("what is in the soul", memoryQ)
	if got := refusal("g3"); got != askedChat {
		t.Errorf("after the question was shown = %q, want no re-ask", got)
	}
}

func TestChatPrune(t *testing.T) {
	home := isolate(t)
	cursorProject(t)
	b := memoryBrand
	old := filepath.Join(home, ".demarkus", chatsRel, "old")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-sessionTTL - time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	log := newChatLog(t)
	log.turn("hi", memoryQ)
	log.reply(chat1, "yes", &b)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("old chat kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".demarkus", chatPath(chat1))); err != nil {
		t.Errorf("new chat not recorded: %v", err)
	}
}

func TestChatSiblingsConcurrent(t *testing.T) {
	isolate(t)
	cursorProject(t)
	brain, know := siblings()
	log := newChatLog(t)
	for _, step := range []struct{ question, reply, memory, knowledge string }{
		{memoryQ, "yes", chatOn, ""},
		{knowledgeQ, "no", chatOn, chatOff},
		{"Done.", "yes", chatOn, chatOff},
	} {
		log.turn("prompt", step.question)
		errs := make([]error, 2, 3)
		var wg sync.WaitGroup
		for j, b := range []*config.Brand{&brain, &know} {
			wg.Go(func() { errs[j] = Prompt(b, &ChatPrompt{chat1, log.path, step.reply}) })
		}
		wg.Wait()
		rec, err := loadChat(chat1)
		if err = errors.Join(append(errs, err)...); err != nil || rec.States[Memory] != step.memory || rec.States[Knowledge] != step.knowledge {
			t.Errorf("%q to %q: %+v, %v; want memory %q, knowledge %q", step.reply, step.question, rec, err, step.memory, step.knowledge)
		}
	}
}
