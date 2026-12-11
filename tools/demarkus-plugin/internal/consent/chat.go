package consent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/project"
)

// chatsRel holds each chat's record under ~/.demarkus.
var chatsRel = filepath.Join("consent", "chats")

// A store's answer in one chat.
const (
	chatOn  = "on"
	chatOff = "off"
)

// The replies a chat question takes.
const (
	replyYes    = "yes"
	replyAlways = "always"
	replyNo     = "no"
)

// chatRecord is one chat's consent, shared by sibling plugins.
type chatRecord struct {
	States  map[string]string `json:"states,omitempty"`  // on or off
	Asked   map[string]string `json:"asked,omitempty"`   // generation whose refusal asked
	Unsaved map[string]bool   `json:"unsaved,omitempty"` // always answers whose project save failed
}

// chatPath is chat id's record under ~/.demarkus.
func chatPath(id string) string { return filepath.Join(chatsRel, id, "chat.json") }

// validChat refuses a chat id unsafe as a file name.
func validChat(id string) error {
	if !callID.MatchString(id) {
		return fmt.Errorf("consent: unusable chat id %q", id)
	}
	return nil
}

// loadChat reads chat id's record; empty when none.
func loadChat(id string) (chatRecord, error) {
	rec := chatRecord{}
	raw, err := config.Knob("", chatPath(id))
	if err == nil && raw != "" {
		if err = json.Unmarshal([]byte(raw), &rec); err != nil {
			err = fmt.Errorf("consent: chat record unread: %w", err)
		}
	}
	if rec.States == nil {
		rec.States = map[string]string{}
	}
	return rec, err
}

// withChat runs fn locked; saves changes; a new record prunes.
func withChat(id string, fn func(*chatRecord) (bool, error)) error {
	created := false
	err := lockState(chatPath(id), func() error {
		rec, err := loadChat(id)
		if err != nil {
			return err
		}
		fresh := len(rec.States) == 0 && len(rec.Asked) == 0
		changed, err := fn(&rec)
		if err != nil || !changed {
			return err
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		created = fresh
		return config.SetKnob(chatPath(id), string(raw))
	})
	if created {
		prune(chatsRel, "chats")
	}
	return err
}

// readChat is chat id's consent; transcript checks question delivery.
func readChat(b *config.Brand, id, transcript string) (*View, error) {
	if err := validChat(id); err != nil {
		return nil, err
	}
	rec, err := loadChat(id)
	if err != nil {
		return nil, err
	}
	return &View{b: b, transcript: transcript, chat: id, rec: &rec, st: newState()}, nil
}

// ChatPrompt is a Cursor prompt hook's payload.
type ChatPrompt struct {
	Chat       string `json:"conversation_id"`
	Transcript string `json:"transcript_path"`
	Text       string `json:"prompt"`
}

// Prompt records a reply to the question; first answers stand.
func Prompt(b *config.Brand, p *ChatPrompt) error {
	word := replyWord(p.Text)
	if !asks(b) || word == "" {
		return nil
	}
	if err := validChat(p.Chat); err != nil {
		return err
	}
	rec, err := loadChat(p.Chat)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(stores(b), func(s string) bool { return rec.States[s] == "" }) {
		return nil
	}
	s, err := askedLast(b, p.Transcript, p.Text)
	if err != nil || s == "" || rec.States[s] != "" {
		return err
	}
	if on, err := always(s); err != nil || on {
		return err
	}
	recorded := false
	err = withChat(p.Chat, func(r *chatRecord) (bool, error) {
		if r.States[s] != "" {
			return false, nil
		}
		r.answer(s, word)
		recorded = true
		return true, nil
	})
	if err != nil || !recorded {
		return err
	}
	return saveAnswer(p.Chat, s, word)
}

// replyWord is prompt's reply word, quotes trimmed, or "".
func replyWord(prompt string) string {
	w := strings.ToLower(strings.Trim(prompt, " \t\r\n\"'`“”‘’.!"))
	switch w {
	case replyYes, replyAlways, replyNo:
		return w
	}
	return ""
}

// answer records word for s; marks an always unsaved.
func (r *chatRecord) answer(s, word string) {
	r.States[s] = chatOff
	if word != replyNo {
		r.States[s] = chatOn
	}
	if word == replyAlways {
		if r.Unsaved == nil {
			r.Unsaved = map[string]bool{}
		}
		r.Unsaved[s] = true
	}
}

// saveAnswer saves word's project setting; a saved always clears unsaved.
func saveAnswer(chat, s, word string) error {
	err := saveSetting(s, word != replyNo, word == replyAlways)
	switch {
	case err != nil && word == replyAlways:
		return fmt.Errorf("consent: %s %w: %w", s, ErrChatOnly, err)
	case err != nil:
		logf("%s project setting not saved: %v", s, err)
		return nil
	case word != replyAlways:
		return nil
	}
	if err := withChat(chat, func(r *chatRecord) (bool, error) {
		delete(r.Unsaved, s)
		return true, nil
	}); err != nil {
		logf("%s unsaved mark not cleared: %v", s, err)
	}
	return nil
}

// ErrChatOnly marks an always saved for its chat only.
var ErrChatOnly = errors.New("always is on for this chat only")

// UnsavedAlways returns an unsaved always's notice once; uncleared errors.
func (v *View) UnsavedAlways() (string, error) {
	s := v.b.Surface
	if v.rec == nil || !v.rec.Unsaved[s] {
		return "", nil
	}
	on, err := always(s)
	if err != nil {
		logf("%s always unchecked: %v", s, err)
	}
	told := false
	err = withChat(v.chat, func(r *chatRecord) (bool, error) {
		told = r.Unsaved[s]
		delete(r.Unsaved, s)
		return told, nil
	})
	switch {
	case err != nil && !on:
		return "", fmt.Errorf("%s: %w", unclearedAlways, err)
	case err != nil:
		logf("%s unsaved mark not cleared: %v", s, err)
	}
	if !told || on {
		return "", nil
	}
	return unsavedAlways, nil
}

// unclearedAlways refuses calls while the unsaved mark stays.
const unclearedAlways = "the user's always was not saved for this project (on for this chat only; a new chat asks again), and its notice could not be cleared, so calls stay refused until ~/.demarkus/consent is writable again. Tell the user"

// unsavedAlways tells the agent an always covers this chat only.
const unsavedAlways = "the user's always was not saved for this project: it is on for this chat only, and a new chat asks again. Tell the user, then retry the call."

// transcriptTail bounds how much transcript a prompt reads.
const transcriptTail = 512 << 10

// questionMark is in every chat question.
var questionMark = []byte(" opt-in: may ")

// askedLast is the store whose question is the last message.
func askedLast(b *config.Brand, transcript, prompt string) (string, error) {
	raw, err := readTail(transcript)
	if err != nil || !bytes.Contains(raw, questionMark) {
		return "", err
	}
	text, err := lastAgentText(raw, prompt)
	if err != nil || text == "" {
		return "", err
	}
	text = normalize(text)
	for _, s := range stores(b) {
		if text == normalize(ChatQuestion(b, s)) {
			return s, nil
		}
	}
	return "", nil
}

// readTail is transcript's last transcriptTail bytes, whole lines.
func readTail(transcript string) ([]byte, error) {
	if transcript == "" {
		return nil, errors.New("consent: prompt has no transcript")
	}
	f, err := os.Open(transcript)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := f.Close(); err != nil {
			logf("transcript not closed: %v", err)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := max(info.Size()-transcriptTail, 0)
	raw := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(raw, start); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if start > 0 {
		_, raw, _ = bytes.Cut(raw, []byte("\n"))
	}
	return raw, nil
}

// transcriptLine is one Cursor transcript entry.
type transcriptLine struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

// lastAgentText is the agent's message before prompt; bad lines error.
func lastAgentText(raw []byte, prompt string) (string, error) {
	lines := bytes.Split(bytes.TrimRight(raw, "\n"), []byte("\n"))
	var text, prior, said string
	prompted, ended := false, false
	for _, line := range lines {
		var l transcriptLine
		if err := json.Unmarshal(line, &l); err != nil {
			return "", fmt.Errorf("consent: transcript line unreadable: %w", err)
		}
		switch {
		case l.Role == "user":
			prior, text, said = text, "", userQuery(&l)
			prompted, ended = true, false
		case l.Role == "assistant":
			if ended {
				text, ended = "", false
			}
			prompted = false
			if t, ok := messageText(&l); ok {
				text = t
			}
		case l.Type == "turn_ended":
			ended = true
		}
	}
	switch {
	case !prompted:
		return text, nil
	case said == strings.TrimSpace(prompt):
		return prior, nil
	}
	return "", nil
}

// messageText joins a line's text parts; false without any.
func messageText(l *transcriptLine) (string, bool) {
	var parts []string
	for _, c := range l.Message.Content {
		if c.Type == "text" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n"), len(parts) > 0
}

// userQuery is a user line's typed text, Cursor's tags removed.
func userQuery(l *transcriptLine) string {
	var b strings.Builder
	for _, c := range l.Message.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	text := b.String()
	if _, rest, ok := strings.Cut(text, "<user_query>"); ok {
		text, _, _ = strings.Cut(rest, "</user_query>")
	}
	return strings.TrimSpace(text)
}

// curlyQuotes maps curly double quotes to straight ones.
var curlyQuotes = strings.NewReplacer("“", `"`, "”", `"`)

// normalize folds whitespace and curly quotes for matching.
func normalize(s string) string {
	return strings.Join(strings.Fields(curlyQuotes.Replace(s)), " ")
}

// chatText says what each store does once on.
var chatText = map[string]string{
	Memory:    "read and write your memory",
	Knowledge: "publish and edit in the knowledge system",
}

// ChatQuestion is store s's Cursor chat question, naming its plugin.
func ChatQuestion(b *config.Brand, s string) string {
	name := family(b)[s]
	return name + " opt-in: may " + name + " " + chatText[s] +
		` in this chat? Reply "yes" (this chat), "always" (this project, every chat) or "no".`
}

// chatAdvice is a chat refusal's advice; the first one asks.
func (v *View) chatAdvice(generation string) string {
	if !v.firstAsk(generation) {
		return askedOnce
	}
	return "Ask the user exactly this, alone in your message, then stop and wait: " + ChatQuestion(v.b, v.b.Surface) +
		" Retry only after they reply yes or always. Only that exact question takes a reply: never offer one in other words or ask again in this chat."
}

// firstAsk reports generation asks; records it when none did.
func (v *View) firstAsk(generation string) bool {
	s := v.b.Surface
	if v.rec.States[s] == chatOff {
		return false
	}
	if g, ok := v.rec.Asked[s]; ok && (g == generation || v.delivered()) {
		return g == generation
	}
	ask := true
	err := withChat(v.chat, func(r *chatRecord) (bool, error) {
		g, ok := r.Asked[s]
		ask = r.States[s] != chatOff && (!ok || g == generation || g == v.rec.Asked[s])
		if !ask || g == generation {
			return false, nil
		}
		if r.Asked == nil {
			r.Asked = map[string]string{}
		}
		r.Asked[s] = generation
		return true, nil
	})
	if err != nil {
		logf("refusal not recorded: %v", err)
	}
	return ask
}

// delivered reports the question shown; true without a transcript.
func (v *View) delivered() bool {
	raw, err := readTail(v.transcript)
	if err != nil {
		if v.transcript != "" {
			logf("question delivery unchecked: %v", err)
		}
		return true
	}
	q := normalize(ChatQuestion(v.b, v.b.Surface))
	for line := range bytes.SplitSeq(raw, []byte("\n")) {
		var l transcriptLine
		if !bytes.Contains(line, questionMark) || json.Unmarshal(line, &l) != nil || l.Role != "assistant" {
			continue
		}
		if t, ok := messageText(&l); ok && normalize(t) == q {
			return true
		}
	}
	return false
}

// askedOnce follows a refusal once the chat was asked.
const askedOnce = "The user was already asked in this chat: continue without it and tell them a new chat asks again; never ask again, offer a reply or work around it."

// saveSetting saves name's project setting; no project: nil unless always.
func saveSetting(name string, on, always bool) error {
	slug, err := projectSlug()
	if errors.Is(err, project.ErrNoDir) && !always {
		return nil
	}
	if err != nil {
		return err
	}
	return lockSetting(name, slug, func() error {
		st, err := current(name, slug)
		if err != nil {
			return err
		}
		return save(name, &pending{Project: slug, Epoch: st.Epoch, On: on, Always: always})
	})
}

// ChatHint is a Cursor chat's opt-in rule for session guidance.
const ChatHint = "The first refused call carries the question to ask: ask it once, alone in your message, then stop and wait. After that, a refusal means continue without it; never ask again or work around it."
