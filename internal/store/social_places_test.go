package store

import (
	"slices"
	"testing"
)

// TestPlacesOf: one key and many keys find the same first rows; missing keys are -1, and a pair is found in either order.
func TestPlacesOf(t *testing.T) {
	list := []string{"a", "b", "c", "b"}
	key := func(s *string) string { return *s }
	for _, k := range []string{"a", "b", "c", "x"} {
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
	SocialMu.Lock()
	defer SocialMu.Unlock()
	old := Friendships
	defer func() { Friendships = old }()
	Friendships = []Friendship{{A: "1", B: "2"}, {A: "3", B: "1"}, {A: "2", B: "3"}}
	for _, pair := range [][2]string{{"2", "1"}, {"1", "3"}, {"1", "4"}} {
		if got, want := friendPlaces([][2]string{pair})[0], FriendshipIndex(pair[0], pair[1], ""); got != want {
			t.Errorf("pair %v = %d, want %d", pair, got, want)
		}
	}
	if got := friendPlaces([][2]string{{"1", "3"}, {"4", "1"}, {"2", "1"}}); !slices.Equal(got, []int{1, -1, 0}) {
		t.Errorf("pairs = %v, want 1 -1 0", got)
	}
}
