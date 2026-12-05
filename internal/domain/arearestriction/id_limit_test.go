package arearestriction

import (
	"errors"
	"testing"
)

func TestTheRestrictionIDIsAtMostOneHundredRunes(t *testing.T) {
	if MaxRestrictionIDLength != 100 {
		t.Fatalf("limit %d", MaxRestrictionIDLength)
	}
	for _, tc := range []struct {
		n    int
		want error
	}{{100, nil}, {101, ErrInvalid}} {
		_, _, err := Request(runes(tc.n), "pick-zone", []string{"A-01"}, binding, "jam", "alice", nil, t0)
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Fatalf("%d runes: %v, want %v", tc.n, err, tc.want)
		}
	}
}
