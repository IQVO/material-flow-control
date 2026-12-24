package usecases_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

// Every limit counts characters, never bytes: a name of three-byte runes at its limit is accepted and one more is
// refused, so a check on len() (which would refuse 43 of them) dies here.
func TestEveryRestrictionLimitCountsCharactersNotBytes(t *testing.T) {
	good := usecases.RestrictionRequest{ID: "ar-1", Area: "RACK_FACE", Reason: "maintenance", RequestedBy: "supervisor-1"}
	for _, f := range []struct {
		name  string
		limit int
		set   func(r usecases.RestrictionRequest, v string) usecases.RestrictionRequest
	}{
		{"restriction_id", 100, func(r usecases.RestrictionRequest, v string) usecases.RestrictionRequest { r.ID = v; return r }},
		{"area", 128, func(r usecases.RestrictionRequest, v string) usecases.RestrictionRequest { r.Area = v; return r }},
		{"requested_by", 128, func(r usecases.RestrictionRequest, v string) usecases.RestrictionRequest { r.RequestedBy = v; return r }},
		{"reason", 200, func(r usecases.RestrictionRequest, v string) usecases.RestrictionRequest { r.Reason = v; return r }},
	} {
		for _, rn := range []string{"a", "é", "€", "😀"} {
			if err := f.set(good, strings.Repeat(rn, f.limit)).Validate(); err != nil {
				t.Fatalf("%s of %d x %q: %v, want accepted", f.name, f.limit, rn, err)
			}
			err := f.set(good, strings.Repeat(rn, f.limit+1)).Validate()
			if !errors.Is(err, usecases.ErrInvalidRestriction) || !strings.Contains(err.Error(), f.name) {
				t.Fatalf("%s of %d x %q: %v, want invalid area restriction naming the field", f.name, f.limit+1, rn, err)
			}
		}
	}
}
