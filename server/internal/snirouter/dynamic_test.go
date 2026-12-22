package snirouter

import (
	"errors"
	"testing"

	"github.com/latebit-io/demarkus/server/internal/quicserve"
)

func TestSwapWithRoutesOnlyCommittedMappings(t *testing.T) {
	const authority = "team.example.com"
	errCommit := errors.New("commit refused")
	for name, tt := range map[string]struct {
		commit error
		want   quicserve.Endpoint
	}{
		"committed": {want: testEndpoint("next")},
		"refused":   {commit: errCommit, want: testEndpoint("previous")},
	} {
		t.Run(name, func(t *testing.T) {
			router, err := NewDynamic([]Mapping{{Authority: authority, Endpoint: testEndpoint("previous")}})
			if err != nil {
				t.Fatal(err)
			}
			err = router.SwapWith([]Mapping{{Authority: authority, Endpoint: testEndpoint("next")}}, func() error {
				if got, err := router.Lookup(authority); err != nil || got != testEndpoint("previous") {
					t.Errorf("during the commit: %v, %v, want the previous endpoint", got, err)
				}
				return tt.commit
			})
			if !errors.Is(err, tt.commit) {
				t.Errorf("SwapWith: %v, want %v", err, tt.commit)
			}
			if got, err := router.Lookup(authority); err != nil || got != tt.want {
				t.Errorf("after the commit: %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}
