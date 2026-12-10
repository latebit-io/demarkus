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

// Apply queues a well-formed answer; reports it checks the store.
func Apply(b *config.Brand, transcript, id string, response map[string]any) (bool, error) {
	if _, ok := storeOptions[b.Surface]; !ok || !Required(b) || transcript == "" || !callID.MatchString(id) {
		return false, nil
	}
	if _, afk := response["afkTimeoutMs"]; afk {
		return false, nil
	}
	raw, err := json.Marshal(response["questions"])
	if err != nil {
		return false, err
	}
	var qs []json.RawMessage
	if err := json.Unmarshal(raw, &qs); err != nil || len(qs) != 1 || !trusted(b, qs[0]) {
		logf("dialog result %s is not the opt-in question alone", id)
		return false, nil
	}
	answers, _ := response["answers"].(map[string]any)
	checked := choice(answers)
	if !valid(b, checked) {
		return false, nil
	}
	v, err := Read(b, transcript)
	if err != nil {
		return false, err
	}
	accepted := acceptedFor(b.Surface, checked)
	on := accepted
	if !on {
		if on, err = v.On(b.Surface); err != nil {
			return false, err
		}
	}
	p := pending{Transcript: transcript, Checked: checked, On: on,
		Always: accepted && slices.Contains(checked, alwaysOption.Label), Created: time.Now().Unix()}
	if err := queue(b, id, &p); err != nil {
		logf("settings not queued: %v", err)
	}
	return accepted, nil
}
