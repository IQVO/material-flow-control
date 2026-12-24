package arearestriction

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"pgregory.net/rapid"
)

func arpText() *rapid.Generator[string] {
	return rapid.OneOf(rapid.StringMatching(`[A-Za-z0-9 _-]{1,12}`), rapid.String(),
		rapid.SampledFrom([]string{"", " ", "\t", runes(128), runes(129), runes(100), runes(101), strings.Repeat("a", 200), strings.Repeat("a", 201), "a\x00b", "a\u0085b", "é"}))
}

func arpNonBlank(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) }) >= 0
}

func arpWithin(s string, limit int) bool { return utf8.RuneCountInString(s) <= limit && arpNonBlank(s) }

func arpIdentifier(s string) bool {
	return arpWithin(s, MaxIDLength) && !strings.ContainsFunc(s, unicode.IsControl)
}

// arpArgs are the arguments of one Request call.
type arpArgs struct {
	id, area, by, reason string
	b                    Binding
	codes                []string
	at                   time.Time
}

func (a arpArgs) valid() bool {
	return arpIdentifier(a.id) && utf8.RuneCountInString(a.id) <= MaxRestrictionIDLength && arpIdentifier(a.area) && arpIdentifier(a.by) &&
		arpWithin(a.reason, MaxReasonLength) && arpWithin(a.b.FleetID, MaxIDLength) && arpWithin(a.b.AreaID, MaxIDLength) && len(a.codes) > 0 && !a.at.IsZero()
}

func arpDrawArgs(t *rapid.T) arpArgs {
	return arpArgs{id: arpText().Draw(t, "id"), area: arpText().Draw(t, "area"), by: arpText().Draw(t, "requestedBy"), reason: arpText().Draw(t, "reason"),
		b:     Binding{FleetID: arpText().Draw(t, "fleet"), AreaID: arpText().Draw(t, "boundArea")},
		codes: rapid.SliceOfN(rapid.SampledFrom([]string{"A-01", "A-02"}), 0, 2).Draw(t, "codes"),
		at:    rapid.SampledFrom([]time.Time{{}, t0}).Draw(t, "at")}
}

// TestRequestValidationProp: Request accepts exactly the arguments the contract allows (an id of at most 100 runes,
// an area and a requester of at most 128 runes without control characters, a reason of at most 200 runes, a bound
// fleet and area, at least one location code, a time), answers REQUESTED, episode 1, one AreaRestricted event and a deep
// copy of its codes; every refusal is ErrInvalid with no aggregate and no events.
func TestRequestValidationProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := arpDrawArgs(t)
		r, evs, err := Request(a.id, a.area, a.codes, a.b, a.reason, a.by, nil, a.at)
		if a.valid() != (err == nil) {
			t.Fatalf("Request(%+v) error = %v, want valid = %v", a, err, a.valid())
		}
		if err != nil {
			if !errors.Is(err, ErrInvalid) || r != nil || evs != nil {
				t.Fatalf("a refused request answered %v %v %v", r, evs, err)
			}
			return
		}
		arpCheckNew(t, a, r, evs)
	})
}

func arpCheckNew(t *rapid.T, a arpArgs, r *AreaRestriction, evs []any) {
	t.Helper()
	s := r.State()
	if r.Status() != Requested || s.CloseEpisode != 1 || len(evs) != 1 || !r.Open() || !r.Closing() || r.Reopening() || s.ClosureID() != a.id+"-1" {
		t.Fatalf("a new restriction = %+v events %v", s, evs)
	}
	if ev, ok := evs[0].(AreaRestricted); !ok || ev.RestrictionID != a.id || !reflect.DeepEqual(ev.LocationCodes, a.codes) {
		t.Fatalf("event = %+v", evs[0])
	}
	a.codes[0] = "SCRIBBLED"
	s.LocationCodes[0] = "SCRIBBLED"
	if got := r.State().LocationCodes; got[0] == "SCRIBBLED" {
		t.Fatalf("Request or State() aliases the location codes")
	}
}
