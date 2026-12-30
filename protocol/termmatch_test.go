package protocol

import "testing"

func TestTagMatches(t *testing.T) {
	for tag, terms := range map[string]map[string]bool{
		"Harrow-Fuels":       {"harrow": true, "fuels": true, "harrow-fuels": true, "fuel": false, "harrow-": false, "": false},
		"team:harrow-fuels":  {"team:harrow-fuels": true, "harrow": true, "fuels": true, "harrow-fuels": true, "team": false, "team:harrow": false},
		"review-status:done": {"review-status:done": true, "review": false, "done": false},
		"status:superseded":  {"status:superseded": true, "status": false, "superseded": false},
		"-lead--trail-":      {"lead": true, "trail": true, "": false, "-": false},
		"straße-ÜBER":        {"straße": true, "über": true},
		"smart-meter":        {"art": false, "meter": true},
	} {
		for term, want := range terms {
			if got := tagMatches(tag, term); got != want {
				t.Errorf("tagMatches(%q, %q) = %v, want %v", tag, term, got, want)
			}
		}
	}
}
