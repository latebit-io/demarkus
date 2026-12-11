package consent

import (
	"bytes"
	"encoding/json"
	"reflect"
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
	Memory:    "Memory opt-in, for this session only.",
	Knowledge: "Knowledge opt-in, for this session only.",
}

// alwaysLabel is the checkbox turning every offered store on everywhere.
const alwaysLabel = "Always on"

// notNowOption keeps every store as it is.
var notNowOption = option{"Not now", "Keep everything as is; a new session asks again."}

// alwaysOption is the Always on checkbox naming offered's plugins.
func alwaysOption(b *config.Brand, offered []string) option {
	names := pluginNames(b, offered)
	if len(offered) > 1 {
		names = "both " + names
	}
	return option{alwaysLabel, "Opt in to " + names + " for all projects; you will no longer get this prompt."}
}

// A store's state as the question describes it.
const (
	stateOff = iota
	stateOffLastOn
	stateOn
)

var statePrefix = map[int]string{stateOff: "Off now. ", stateOffLastOn: "Off now, on last time. ", stateOn: "On now. "}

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

// pluginNames joins offered's plugin names with "and".
func pluginNames(b *config.Brand, offered []string) string {
	names := make([]string, 0, len(offered))
	for _, s := range offered {
		names = append(names, family(b)[s])
	}
	return strings.Join(names, " and ")
}

// questionText names the offered stores' plugins.
func questionText(b *config.Brand, offered []string) string {
	return pluginNames(b, offered) + questionSuffix
}

// ask is the question offering stores, each in its state.
func ask(b *config.Brand, offered []string, states map[string]int) askQuestion {
	q := askQuestion{Question: questionText(b, offered), Header: "Opt-in", MultiSelect: true}
	for _, s := range offered {
		q.Options = append(q.Options, option{storeLabel(b, s), statePrefix[states[s]] + storeText[s]})
	}
	q.Options = append(q.Options, alwaysOption(b, offered), notNowOption)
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

// acceptedFor reports surface on: its box or Always on.
func acceptedFor(b *config.Brand, surface string, offered, checked []string) bool {
	if !slices.Contains(offered, surface) || slices.Contains(checked, notNowOption.Label) {
		return false
	}
	return slices.Contains(checked, storeLabel(b, surface)) || slices.Contains(checked, alwaysLabel)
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

// Ask is a prompt's question until a dialog asked it.
func (v *View) Ask() (string, error) {
	if !asks(v.b) || v.st.asked(v.b.Surface) {
		return "", nil
	}
	on, err := v.On(v.b.Surface)
	if err != nil || on {
		return "", err
	}
	q, err := v.Question()
	if err != nil {
		return "", err
	}
	return "Opt-in, before anything else this turn: " + q + ". Then continue the user's request under their choice.", nil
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
	stateShown bool                 // a hook sent StateMarker
	calls      map[string]askedCall // trusted calls not timed out, by tool_use id
	answers    map[string]reply     // user answers by tool_use id
	resolved   map[string]bool      // dialog calls with any result line
}

func newState() state {
	return state{calls: map[string]askedCall{}, answers: map[string]reply{}, resolved: map[string]bool{}}
}

// asked reports a recorded call offered surface.
func (st *state) asked(surface string) bool {
	for _, c := range st.calls {
		if slices.Contains(c.offered, surface) {
			return true
		}
	}
	return false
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
			st.outcome(b, bl.ToolUseID, &l)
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
	if len(top) != 1 || len(qs) != 1 {
		return
	}
	if offered, ok := trusted(b, qs[0]); ok {
		st.calls[id] = askedCall{qs[0], offered}
	}
}

// outcome records call id's result; idle timeout forgets the call.
func (st *state) outcome(b *config.Brand, id string, l *toolLine) {
	st.resolved[id] = true
	c, ok := st.calls[id]
	if !ok || bytes0(l.ToolUseResult) != '{' {
		return
	}
	var r result
	if err := json.Unmarshal(l.ToolUseResult, &r); err != nil {
		logf("dialog result unread: %v", err)
		return
	}
	if r.AfkTimeoutMs != nil {
		delete(st.calls, id)
		return
	}
	pd := l.PermissionDecision
	if pd.Decision != "accept" || !strings.HasPrefix(pd.Source, "user_") {
		return
	}
	if checked, ok := checkedLabels(b, c, r.Questions, r.Answers); ok {
		st.answers[id] = reply{checked, c.offered}
	}
}

// checkedLabels validates a result against the asked question.
func checkedLabels(b *config.Brand, asked askedCall, recorded json.RawMessage, answers map[string]any) ([]string, bool) {
	if !sameJSON(recorded, append(append([]byte("["), asked.raw...), ']')) {
		return nil, false
	}
	return asked.checked(b, answers)
}
