package merge

import (
	"strings"
	"testing"
)

func TestUnifiedHunks(t *testing.T) {
	for _, tc := range []struct{ old, new, want string }{
		{"", "one\n", "@@ -0,0 +1,1 @@\n+one\n"},
		{"x\nold\n", "x\nnew\n", "@@ -2,1 +2,1 @@\n-old\n+new\n"},
		{"a\n", "", "@@ -1,1 +0,0 @@\n-a\n"},
		{"a", "a\n", "-a\n\\ No newline at end of file\n+a\n"},
	} {
		if got := Diff("v1", "v2", tc.old, tc.new); !strings.Contains(got, tc.want) {
			t.Errorf("want %q in %q", tc.want, got)
		}
	}
	if Diff("a", "b", "same", "same") != "" {
		t.Fatal("spurious changes")
	}
}
