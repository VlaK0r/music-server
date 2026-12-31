package metadata

import "testing"

func TestOrderedMBIDsPreservesInvalidPositions(t *testing.T) {
	got := orderedMBIDs([]string{
		"not-a-uuid",
		"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
	})
	if len(got) != 2 {
		t.Fatalf("got %d MBID slots, want 2: %#v", len(got), got)
	}
	if got[0] != "" {
		t.Fatalf("invalid first MBID slot was not preserved: %#v", got)
	}
	if got[1] != "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb" {
		t.Fatalf("second MBID shifted or normalized incorrectly: %#v", got)
	}
}
