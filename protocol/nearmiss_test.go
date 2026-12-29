package protocol

import (
	"strings"
	"testing"
)

func TestParseNearMissesRefusesMalformed(t *testing.T) {
	for _, value := range []string{"/a.md", "x:/a.md", "0:/a.md", "-1:/a.md", "1:", "1:a.md", "1:/%zz.md", "1:/a.md#%zz", "1:/a%0Anote.md", "1:/a.md#b%0Anote:%20x", "2:/ok.md 1:b.md"} {
		if got, err := ParseNearMisses(value); err == nil {
			t.Errorf("ParseNearMisses(%q) = %v, want an error", value, got)
		}
	}
	long := "1:/a.md#" + strings.Repeat("x", MaxRequestPathLength+1)
	if got, err := ParseNearMisses(long); err != nil || len(got) != 1 {
		t.Errorf("long anchor: %d names, %v", len(got), err)
	}
}
