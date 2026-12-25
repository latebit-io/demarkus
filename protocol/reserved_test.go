package protocol

import "testing"

func TestIsReservedMetadataKey(t *testing.T) {
	for _, key := range []string{"version", "etag", "status", "matches", "warning"} {
		if !IsReservedMetadataKey(key) {
			t.Errorf("%q should be reserved", key)
		}
	}
	for _, key := range []string{"tags", "title", "all-terms", ""} {
		if IsReservedMetadataKey(key) {
			t.Errorf("%q should not be reserved", key)
		}
	}
}
