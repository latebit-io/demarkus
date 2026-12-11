package consent

import (
	"encoding/json"
	"regexp"
	"slices"
	"time"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// callID matches a tool_use id safe as a file name.
var callID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Apply queues an answer; reports store on, Always on's note.
func Apply(b *config.Brand, transcript, id string, response map[string]any) (on bool, note string, err error) {
	if !asks(b) || transcript == "" || !callID.MatchString(id) {
		return false, "", nil
	}
	if _, afk := response["afkTimeoutMs"]; afk {
		return false, "", nil
	}
	raw, err := json.Marshal(response["questions"])
	if err != nil {
		return false, "", err
	}
	var qs []json.RawMessage
	var offered []string
	ok := json.Unmarshal(raw, &qs) == nil && len(qs) == 1
	if ok {
		offered, ok = trusted(b, qs[0])
	}
	if !ok {
		logf("dialog result %s is not the opt-in question alone", id)
		return false, "", nil
	}
	if !slices.Contains(offered, b.Surface) {
		return false, "", nil // the question did not offer this store
	}
	answers, _ := response["answers"].(map[string]any)
	checked, ok := askedCall{qs[0], offered}.checked(b, answers)
	if !ok {
		return false, "", nil
	}
	v, err := Read(b, transcript)
	if err != nil {
		return false, "", err
	}
	accepted := acceptedFor(b, b.Surface, offered, checked)
	on = accepted
	if !on {
		if on, err = v.On(b.Surface); err != nil {
			return false, "", err
		}
	}
	p := pending{Transcript: transcript, Checked: checked, On: on,
		Always: accepted && slices.Contains(checked, alwaysOption.Label), Created: time.Now().Unix()}
	qerr := queue(b, id, &p)
	if qerr != nil {
		logf("settings not queued: %v", qerr)
	}
	o := alwaysSaved
	switch {
	case !p.Always:
		o = alwaysNone
	case qerr != nil:
		o = alwaysUnsaved
	case override(b.Surface) != "":
		o = alwaysOverridden
	}
	return accepted, alwaysNote(b, o, false), nil
}
