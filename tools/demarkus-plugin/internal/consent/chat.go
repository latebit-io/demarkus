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
	States map[string]string `json:"states,omitempty"` // on or off
	Asked  map[string]string `json:"asked,omitempty"`  // generation whose refusal asked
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

// readChat is chat id's consent.
func readChat(b *config.Brand, id string) (*View, error) {
	if err := validChat(id); err != nil {
		return nil, err
	}
	rec, err := loadChat(id)
	if err != nil {
		return nil, err
	}
	return &View{b: b, chat: id, rec: &rec, st: newState()}, nil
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
	s, err := askedLast(b, p.Transcript)
	if err != nil || s == "" || rec.States[s] != "" {
		return err
	}
	if on, err := always(s); err != nil || on {
		return err
	}
	return withChat(p.Chat, func(r *chatRecord) (bool, error) {
		if r.States[s] != "" {
			return false, nil
		}
		r.answer(s, word)
		return true, nil
	})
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

// answer records word for store s and the project.
func (r *chatRecord) answer(s, word string) {
	on := word != replyNo
	r.States[s] = chatOff
	if on {
		r.States[s] = chatOn
	}
	if err := saveSetting(s, on, word == replyAlways); err != nil {
		logf("%s project setting not saved: %v", s, err)
	}
}

// transcriptTail bounds how much transcript a prompt reads.
const transcriptTail = 512 << 10

// questionMark is in every chat question.
var questionMark = []byte(" opt-in: may ")

// askedLast is the store whose question is the last message.
func askedLast(b *config.Brand, transcript string) (string, error) {
	raw, err := readTail(transcript)
	if err != nil || !bytes.Contains(raw, questionMark) {
		return "", err
	}
	text, err := lastAgentText(raw)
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

// lastAgentText is the agent's last message before the newest prompt.
func lastAgentText(raw []byte) (string, error) {
	lines := bytes.Split(bytes.TrimRight(raw, "\n"), []byte("\n"))
	var text, prior string
	prompted, ended := false, false
	for i, line := range lines {
		var l transcriptLine
		if err := json.Unmarshal(line, &l); err != nil {
			if i == len(lines)-1 {
				break // the last line, still being written
			}
			return "", fmt.Errorf("consent: transcript line unreadable: %w", err)
		}
		switch {
		case l.Role == "user":
			prior, text = text, ""
			prompted, ended = true, false
		case l.Role == "assistant":
			if ended {
				text, ended = "", false
			}
			prompted = false
			for _, c := range l.Message.Content {
				if c.Type == "text" {
					text = c.Text
				}
			}
		case l.Type == "turn_ended":
			ended = true
		}
	}
	if prompted {
		return prior, nil
	}
	return text, nil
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
	if g, ok := v.rec.Asked[s]; ok {
		return g == generation
	}
	ask := true
	err := withChat(v.chat, func(r *chatRecord) (bool, error) {
		g, ok := r.Asked[s]
		ask = r.States[s] != chatOff && (!ok || g == generation)
		if ok || !ask {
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

// askedOnce follows a refusal once the chat was asked.
const askedOnce = "The user was already asked in this chat: continue without it and tell them a new chat asks again; never ask again, offer a reply or work around it."

// saveSetting stores the project's setting, as the dialog does.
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
