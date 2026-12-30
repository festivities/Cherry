package store

import (
	"slices"
	"testing"
)

// TestPlacesOf: one key and many keys find the same first rows; missing keys are -1.
func TestPlacesOf(t *testing.T) {
	list := []string{"a", "b", "c", "d"} // numbers are unique
	key := func(s *string) string { return *s }
	for _, k := range []string{"a", "b", "d", "x"} {
		if got, want := placesOf(list, []string{k}, key)[0], slices.Index(list, k); got != want {
			t.Errorf("one key %s = %d, want %d", k, got, want)
		}
	}
	if got := placesOf(list, []string{"x", "b", "a", "b"}, key); !slices.Equal(got, []int{-1, 1, 0, 1}) {
		t.Errorf("many keys = %v, want -1 1 0 1", got)
	}
	if got := placesOf(list, nil, key); len(got) != 0 {
		t.Errorf("no keys = %v", got)
	}
}
