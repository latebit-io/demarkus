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

// question is the text every brand in a family asks.
const question = "Privacy opt-in: what should be on for this session?"

// questionMarker finds dialog lines in transcript JSON.
var questionMarker = []byte(question)

// The checkboxes: one per store, then always-on, then leave.
var (
	storeOptions = map[string]option{
		Memory:    {"Memory on", "Read and write your memory this session."},
		Knowledge: {"Brain writes on", "Publish and edit in the knowledge system this session."},
	}
	alwaysOption = option{"Always on", "Keep the checked ones on in this project's future sessions."}
	leaveOption  = option{"Leave as is", "Change nothing; asked again when a store is needed."}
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

// ask is the question describing each store's state.
func ask(b *config.Brand, states map[string]int) askQuestion {
	q := askQuestion{Question: question, Header: "Opt-in", MultiSelect: true}
	for _, s := range stores(b) {
		o := storeOptions[s]
		q.Options = append(q.Options, option{o.Label, statePrefix[states[s]] + o.Description})
	}
	q.Options = append(q.Options, alwaysOption, leaveOption)
	return q
}

// labels is every label the family's question offers.
func labels(b *config.Brand) []string {
	ss := stores(b)
	out := make([]string, 0, len(ss)+2)
	out = append(out, alwaysOption.Label, leaveOption.Label)
	for _, s := range ss {
		out = append(out, storeOptions[s].Label)
	}
	return out
}

// sameJSON reports a and b decode to equal values.
func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// trusted reports raw is the question exactly, in some state.
func trusted(b *config.Brand, raw json.RawMessage) bool {
	ss := stores(b)
	combos := 1
	for range ss {
		combos *= len(statePrefix)
	}
	for n := range combos {
		states := map[string]int{}
		for _, s := range ss {
			states[s], n = n%len(statePrefix), n/len(statePrefix)
		}
		want, err := json.Marshal(ask(b, states))
		if err != nil {
			logf("question unmarshalable: %v", err)
			return false
		}
		if sameJSON(raw, want) {
			return true
		}
	}
	return false
}

// choice is the labels the user checked.
func choice(answers map[string]any) []string {
	v, _ := answers[question].(string)
	return strings.Split(v, ", ")
}

// acceptedFor reports checked labels turning surface on.
func acceptedFor(surface string, checked []string) bool {
	opt, ok := storeOptions[surface]
	return ok && slices.Contains(checked, opt.Label) && !slices.Contains(checked, leaveOption.Label)
}

// valid reports every checked label is an offered one.
func valid(b *config.Brand, checked []string) bool {
	offered := labels(b)
	for _, l := range checked {
		if !slices.Contains(offered, l) {
			return false
		}
	}
	return len(checked) > 0
}

// states is each family store's state this session.
func (v *View) states() (map[string]int, error) {
	out := map[string]int{}
	for _, s := range stores(v.b) {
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
	st, err := v.states()
	if err != nil {
		return "", err
	}
	input, err := json.Marshal(map[string]any{"questions": []askQuestion{ask(v.b, st)}})
	if err != nil {
		return "", err
	}
	return "call " + askTool + " once with exactly this input (never add answers, fields or questions; several hooks may ask the same): " + string(input), nil
}

// Ask is a prompt's question: the first, or a write's.
func (v *View) Ask(prompt string) (string, error) {
	if _, ok := storeOptions[v.b.Surface]; !ok || !Required(v.b) {
		return "", nil
	}
	on, err := v.On(v.b.Surface)
	lead := "Privacy opt-in, before anything else this turn: "
	switch {
	case err != nil || on:
		return "", err
	case v.st.asked && (v.b.Surface != Knowledge || !writeIntent.MatchString(prompt)):
		return "", nil
	case v.st.asked:
		lead = "Brain writes are off and the user asked for a knowledge write. Before any write: "
	}
	q, err := v.Question()
	if err != nil {
		return "", err
	}
	return lead + q + ". Then continue the user's request under their choice.", nil
}

// state is what the scan found.
type state struct {
	asked      bool
	stateShown bool                       // a hook sent StateMarker
	calls      map[string]json.RawMessage // trusted calls' question by tool_use id
	answers    map[string][]string        // user answers' labels by tool_use id
	resolved   map[string]bool            // dialog calls with any result line
}

func newState() state {
	return state{calls: map[string]json.RawMessage{}, answers: map[string][]string{}, resolved: map[string]bool{}}
}

// accepted reports a user answer turning surface on.
func (st *state) accepted(surface string) bool {
	for _, checked := range st.answers {
		if acceptedFor(surface, checked) {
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
			if q := st.calls[bl.ToolUseID]; q != nil {
				if checked, ok := userAnswer(b, &l, q); ok {
					st.answers[bl.ToolUseID] = checked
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
		var head struct {
			Question string `json:"question"`
		}
		if err := json.Unmarshal(q, &head); err != nil {
			logf("dialog call %s question unread: %v", id, err)
			continue
		}
		if head.Question != question {
			continue
		}
		st.asked = true
		if len(top) == 1 && len(qs) == 1 && trusted(b, q) {
			st.calls[id] = q
		}
	}
}

// userAnswer is the checked labels the user gave.
func userAnswer(b *config.Brand, l *toolLine, asked json.RawMessage) ([]string, bool) {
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
func checkedLabels(b *config.Brand, asked, recorded json.RawMessage, answers map[string]any) ([]string, bool) {
	if !sameJSON(recorded, append(append([]byte("["), asked...), ']')) {
		return nil, false
	}
	checked := choice(answers)
	return checked, valid(b, checked)
}
