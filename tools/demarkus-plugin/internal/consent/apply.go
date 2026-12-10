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

// Apply queues an answer; reports store on and Always unsaved.
func Apply(b *config.Brand, transcript, id string, response map[string]any) (on, unsaved bool, err error) {
	if !asks(b) || transcript == "" || !callID.MatchString(id) {
		return false, false, nil
	}
	if _, afk := response["afkTimeoutMs"]; afk {
		return false, false, nil
	}
	raw, err := json.Marshal(response["questions"])
	if err != nil {
		return false, false, err
	}
	var qs []json.RawMessage
	var offered []string
	ok := json.Unmarshal(raw, &qs) == nil && len(qs) == 1
	if ok {
		offered, ok = trusted(b, qs[0])
	}
	if !ok {
		logf("dialog result %s is not the opt-in question alone", id)
		return false, false, nil
	}
	if !slices.Contains(offered, b.Surface) {
		return false, false, nil // the question did not offer this store
	}
	answers, _ := response["answers"].(map[string]any)
	checked, ok := askedCall{qs[0], offered}.checked(b, answers)
	if !ok {
		return false, false, nil
	}
	v, err := Read(b, transcript)
	if err != nil {
		return false, false, err
	}
	accepted := acceptedFor(b, b.Surface, offered, checked)
	on = accepted
	if !on {
		if on, err = v.On(b.Surface); err != nil {
			return false, false, err
		}
	}
	p := pending{Transcript: transcript, Checked: checked, On: on,
		Always: accepted && slices.Contains(checked, alwaysOption.Label), Created: time.Now().Unix()}
	if err := queue(b, id, &p); err != nil {
		logf("settings not queued: %v", err)
		return accepted, p.Always, nil
	}
	return accepted, false, nil
}
