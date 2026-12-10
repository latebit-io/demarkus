package consent

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// askTool is Claude Code's question dialog.
const askTool = "AskUserQuestion"

// questionSuffix ends every opt-in question.
const questionSuffix = " opt-in: what should be on for this session?"

// questionMarker finds dialog lines in transcript JSON.
var questionMarker = []byte(questionSuffix)

// storeText describes each store's checkbox.
var storeText = map[string]string{
	Memory:    "Read and write your memory this session.",
	Knowledge: "Publish and edit in the knowledge system this session.",
}

// The checkboxes after the stores'.
var (
	alwaysOption = option{"Always on", "The ticked stores, or all when none: on now and in this project's later sessions."}
	notNowOption = option{"Not now", "Keep everything as is; asked again when needed."}
)

// A store's state as the question describes it.
const (
	stateOff = iota
	stateOffLastOn
	stateOn
)

var statePrefix = map[int]string{stateOff: "Off now. ", stateOffLastOn: "Off now, on last time. ", stateOn: "On now. "}

// writeIntent matches a prompt asking for a knowledge write.
var writeIntent = regexp.MustCompile(`(?i)\b(?:promote|publish)\b`)

type option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// askQuestion is one AskUserQuestion question.
type askQuestion struct {
	Question    string   `json:"question"`
	Header      string   `json:"header"`
	MultiSelect bool     `json:"multiSelect"`
	Options     []option `json:"options"`
}

// family is the brand's opt-in plugins by surface.
func family(b *config.Brand) map[string]string {
	if len(b.ConsentPlugins) > 0 {
		return b.ConsentPlugins
	}
	return map[string]string{b.Surface: b.PluginName}
}

// stores is the family's surfaces in question order.
func stores(b *config.Brand) []string {
	fam := family(b)
	var out []string
	for _, s := range []string{Memory, Knowledge} {
		if _, ok := fam[s]; ok {
			out = append(out, s)
		}
	}
	return out
}

// storeLabel is surface's checkbox: its plugin's name, then "on".
func storeLabel(b *config.Brand, surface string) string { return family(b)[surface] + " on" }

// questionText names the offered stores' plugins.
func questionText(b *config.Brand, offered []string) string {
	names := make([]string, 0, len(offered))
	for _, s := range offered {
		names = append(names, family(b)[s])
	}
	return strings.Join(names, " and ") + questionSuffix
}

// ask is the question offering stores, each in its state.
func ask(b *config.Brand, offered []string, states map[string]int) askQuestion {
	q := askQuestion{Question: questionText(b, offered), Header: "Opt-in", MultiSelect: true}
	for _, s := range offered {
		q.Options = append(q.Options, option{storeLabel(b, s), statePrefix[states[s]] + storeText[s]})
	}
	q.Options = append(q.Options, alwaysOption, notNowOption)
	return q
}

// sameJSON reports a and b decode to equal values.
func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// trusted reports raw an exact question; returns its offered stores.
func trusted(b *config.Brand, raw json.RawMessage) ([]string, bool) {
	var q askQuestion
	if err := json.Unmarshal(raw, &q); err != nil {
		logf("question unread: %v", err)
		return nil, false
	}
	var offered []string
	states := map[string]int{}
	for _, s := range stores(b) {
		i := slices.IndexFunc(q.Options, func(o option) bool { return o.Label == storeLabel(b, s) })
		if i < 0 {
			continue
		}
		offered = append(offered, s)
		for k, p := range statePrefix {
			if q.Options[i].Description == p+storeText[s] {
				states[s] = k
			}
		}
	}
	if len(offered) == 0 {
		return nil, false
	}
	want, err := json.Marshal(ask(b, offered, states))
	if err != nil {
		logf("question unmarshalable: %v", err)
		return nil, false
	}
	if !sameJSON(raw, want) {
		return nil, false
	}
	return offered, true
}

// titled is the stores an exact opt-in title names.
func titled(b *config.Brand, text string) []string {
	names := strings.Split(strings.TrimSuffix(text, questionSuffix), " and ")
	var out []string
	for _, s := range stores(b) {
		if slices.Contains(names, family(b)[s]) {
			out = append(out, s)
		}
	}
	if len(out) == 0 || questionText(b, out) != text {
		return nil
	}
	return out
}

// questionOf is raw question's text; "" when unreadable.
func questionOf(raw json.RawMessage) string {
	var head struct {
		Question string `json:"question"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		logf("question unread: %v", err)
	}
	return head.Question
}

// acceptedFor reports surface on: its box, or Always alone.
func acceptedFor(b *config.Brand, surface string, offered, checked []string) bool {
	if !slices.Contains(offered, surface) || slices.Contains(checked, notNowOption.Label) {
		return false
	}
	if slices.Contains(checked, storeLabel(b, surface)) {
		return true
	}
	ticked := slices.ContainsFunc(offered, func(s string) bool { return slices.Contains(checked, storeLabel(b, s)) })
	return slices.Contains(checked, alwaysOption.Label) && !ticked
}

// valid reports checked non-empty, every label an offered option.
func valid(b *config.Brand, offered, checked []string) bool {
	opts := ask(b, offered, nil).Options
	for _, l := range checked {
		if !slices.ContainsFunc(opts, func(o option) bool { return o.Label == l }) {
			return false
		}
	}
	return len(checked) > 0
}

// states is each offered store's state this session.
func (v *View) states(offered []string) (map[string]int, error) {
	out := map[string]int{}
	for _, s := range offered {
		on, err := v.On(s)
		if err != nil {
			return nil, err
		}
		last, err := setting(s)
		if err != nil {
			return nil, err
		}
		switch {
		case on:
			out[s] = stateOn
		case last == settingOn:
			out[s] = stateOffLastOn
		}
	}
	return out, nil
}

// Question is the instruction to ask, with current settings.
func (v *View) Question() (string, error) {
	offered := v.offered()
	st, err := v.states(offered)
	if err != nil {
		return "", err
	}
	input, err := json.Marshal(map[string]any{"questions": []askQuestion{ask(v.b, offered, st)}})
	if err != nil {
		return "", err
	}
	return "call " + askTool + " once with exactly this input (never add answers, fields or questions; several hooks may ask the same): " + string(input), nil
}

// Ask is a prompt's question: the first, or a write's.
func (v *View) Ask(prompt string) (string, error) {
	if !asks(v.b) {
		return "", nil
	}
	on, err := v.On(v.b.Surface)
	lead := "Opt-in, before anything else this turn: "
	switch {
	case err != nil || on:
		return "", err
	case v.st.asked[v.b.Surface] && (v.b.Surface != Knowledge || !writeIntent.MatchString(prompt)):
		return "", nil
	case v.st.asked[v.b.Surface]:
		lead = "Knowledge writes are off and the user asked for one. Before any write: "
	}
	q, err := v.Question()
	if err != nil {
		return "", err
	}
	return lead + q + ". Then continue the user's request under their choice.", nil
}

// askedCall is a trusted dialog call's question.
type askedCall struct {
	raw     json.RawMessage
	offered []string // stores it offers
}

// checked is answers' labels for c; false unless all offered.
func (c askedCall) checked(b *config.Brand, answers map[string]any) ([]string, bool) {
	v, _ := answers[questionText(b, c.offered)].(string)
	labels := strings.Split(v, ", ")
	return labels, valid(b, c.offered, labels)
}

// reply is a user's checked labels and the stores offered.
type reply struct {
	checked, offered []string
}

// state is what the scan found.
type state struct {
	asked      map[string]bool      // surfaces an opt-in question offered
	stateShown bool                 // a hook sent StateMarker
	calls      map[string]askedCall // trusted calls by tool_use id
	answers    map[string]reply     // user answers by tool_use id
	resolved   map[string]bool      // dialog calls with any result line
}

func newState() state {
	return state{asked: map[string]bool{}, calls: map[string]askedCall{}, answers: map[string]reply{}, resolved: map[string]bool{}}
}

// accepted reports a user answer turning surface on.
func (st *state) accepted(b *config.Brand, surface string) bool {
	for _, a := range st.answers {
		if acceptedFor(b, surface, a.offered, a.checked) {
			return true
		}
	}
	return false
}

// toolLine holds a dialog call's or answer's fields.
type toolLine struct {
	Type        string `json:"type"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Attachment  struct {
		Type string `json:"type"`
	} `json:"attachment"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	// PermissionDecision records who answered the dialog.
	PermissionDecision struct {
		Decision string `json:"decision"`
		Source   string `json:"source"`
	} `json:"permissionDecision"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

// result is the host's record of a dialog's outcome.
type result struct {
	Questions json.RawMessage `json:"questions"`
	Answers   map[string]any  `json:"answers"`
	// AfkTimeoutMs marks a dialog resolved by idle timeout.
	AfkTimeoutMs json.RawMessage `json:"afkTimeoutMs"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
}

// dialogLine records the exact question and the user's answers.
func (st *state) dialogLine(b *config.Brand, raw []byte) {
	var l toolLine
	if err := json.Unmarshal(raw, &l); err != nil {
		logf("dialog line unread: %v", err)
		return
	}
	if l.IsMeta || l.IsSidechain {
		return
	}
	if l.Type == "attachment" {
		st.stateShown = st.stateShown || (l.Attachment.Type == "hook_additional_context" && bytes.Contains(raw, stateMarker))
		return
	}
	if bytes0(l.Message.Content) != '[' {
		return
	}
	var blocks []block
	if err := json.Unmarshal(l.Message.Content, &blocks); err != nil {
		logf("dialog line content unread: %v", err)
		return
	}
	for _, bl := range blocks {
		switch {
		case l.Type == "assistant" && bl.Type == "tool_use" && bl.Name == askTool:
			st.call(b, bl.ID, bl.Input)
		case l.Type == "user" && bl.Type == "tool_result":
			st.resolved[bl.ToolUseID] = true
			if c, ok := st.calls[bl.ToolUseID]; ok {
				if checked, ok := userAnswer(b, &l, c); ok {
					st.answers[bl.ToolUseID] = reply{checked, c.offered}
				}
			}
		}
	}
}

// bytes0 is raw's first byte, or 0.
func bytes0(raw json.RawMessage) byte {
	if len(raw) == 0 {
		return 0
	}
	return raw[0]
}

// call records a dialog call, trusted as the sole question.
func (st *state) call(b *config.Brand, id string, input json.RawMessage) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(input, &top); err != nil {
		logf("dialog call %s unread: %v", id, err)
		return
	}
	var qs []json.RawMessage
	if err := json.Unmarshal(top["questions"], &qs); err != nil {
		logf("dialog call %s questions unread: %v", id, err)
		return
	}
	for _, q := range qs {
		text := questionOf(q)
		if !strings.HasSuffix(text, questionSuffix) {
			continue
		}
		offered, ok := trusted(b, q)
		if !ok {
			offered = titled(b, text)
		}
		for _, s := range offered {
			st.asked[s] = true
		}
		if ok && len(top) == 1 && len(qs) == 1 {
			st.calls[id] = askedCall{q, offered}
		}
	}
}

// userAnswer is the checked labels the user gave.
func userAnswer(b *config.Brand, l *toolLine, asked askedCall) ([]string, bool) {
	pd := l.PermissionDecision
	if pd.Decision != "accept" || !strings.HasPrefix(pd.Source, "user_") || bytes0(l.ToolUseResult) != '{' {
		return nil, false
	}
	var r result
	if err := json.Unmarshal(l.ToolUseResult, &r); err != nil {
		logf("dialog result unread: %v", err)
		return nil, false
	}
	if r.AfkTimeoutMs != nil {
		return nil, false
	}
	return checkedLabels(b, asked, r.Questions, r.Answers)
}

// checkedLabels validates a result against the asked question.
func checkedLabels(b *config.Brand, asked askedCall, recorded json.RawMessage, answers map[string]any) ([]string, bool) {
	if !sameJSON(recorded, append(append([]byte("["), asked.raw...), ']')) {
		return nil, false
	}
	return asked.checked(b, answers)
}
