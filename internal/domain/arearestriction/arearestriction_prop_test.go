package arearestriction

import (
	"errors"
	"reflect"
	"strconv"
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

// arpHarness drives a restriction through the commands the producer's facts and the supervisor can send, in any
// order, against the lifecycle REQUESTED -> CLEARED -> LIFTING -> LIFTED (CLEARED reverts to REQUESTED).
type arpHarness struct {
	t       *rapid.T
	r       *AreaRestriction
	status  Status
	episode int
	stalled bool
	tick    int
}

func (h *arpHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Minute) }

func (h *arpHarness) events(evs []any, want ...any) {
	h.t.Helper()
	if len(evs) != len(want) {
		h.t.Fatalf("events = %#v, want types %v (status %s)", evs, want, h.status)
	}
	for i, w := range want {
		if reflect.TypeOf(evs[i]) != reflect.TypeOf(w) {
			h.t.Fatalf("event %d = %T, want %T", i, evs[i], w)
		}
	}
}

func (h *arpHarness) lift(t *rapid.T) {
	by := rapid.SampledFrom([]string{"carol", "", " ", "a\x00"}).Draw(t, "by")
	zero := rapid.Bool().Draw(t, "zeroTime")
	at := h.at()
	if zero {
		at = time.Time{}
	}
	before := h.r.State()
	evs, err := h.r.Lift(by, via, at)
	if by != "carol" || zero {
		if !errors.Is(err, ErrInvalid) || evs != nil || !reflect.DeepEqual(before, h.r.State()) {
			t.Fatalf("Lift(%q, zero time %v) = %v %v and changed the state", by, zero, evs, err)
		}
		return
	}
	h.events(evs)
	if err != nil {
		t.Fatalf("Lift: %v", err)
	}
	if h.status == Requested || h.status == Cleared {
		h.status, h.stalled = Lifting, false
	}
}

func (h *arpHarness) boundClosed(*rapid.T) {
	evs := h.r.BoundClosed(h.at())
	if h.status == Requested {
		h.events(evs, AreaClearedForEntry{})
		h.status, h.stalled = Cleared, false
		return
	}
	h.events(evs)
}

func (h *arpHarness) boundReverted(*rapid.T) {
	evs := h.r.BoundReverted(h.at())
	if h.status == Cleared {
		h.events(evs, AreaEntryRevoked{})
		h.status = Requested
		h.episode++
		return
	}
	h.events(evs)
}

func (h *arpHarness) boundReopened(*rapid.T) {
	evs := h.r.BoundReopened(h.at())
	switch h.status {
	case Lifting:
		h.events(evs, AreaRestrictionLifted{})
		h.status = Lifted
	case Cleared:
		h.events(evs, AreaEntryRevoked{})
		h.status = Requested
		h.episode++
	default:
		h.events(evs) // REQUESTED with no accepted close, LIFTED: nothing happens
	}
}

func (h *arpHarness) boundStalled(*rapid.T) {
	evs := h.r.BoundStalled(h.at())
	if h.status == Requested && !h.stalled {
		h.events(evs, AreaRestrictionStalled{})
		h.stalled = true
		return
	}
	h.events(evs) // once per REQUESTED period
}

func (h *arpHarness) check(*rapid.T) {
	s := h.r.State()
	if s.Status != h.status || s.CloseEpisode != h.episode || s.Stalled != h.stalled || h.r.Open() != (h.status != Lifted) ||
		h.r.Closing() != (h.status == Requested) || h.r.Reopening() != (h.status == Lifting) {
		h.t.Fatalf("restriction = %s episode %d stalled %v, model %s episode %d stalled %v", s.Status, s.CloseEpisode, s.Stalled,
			h.status, h.episode, h.stalled)
	}
	if (h.status == Lifted) != !s.LiftedAt.IsZero() || (h.stalled && s.StallCause == "") || (!h.stalled && (s.StallCause != "" || !s.StalledAt.IsZero())) {
		h.t.Fatalf("state %+v disagrees with status %s / stalled %v", s, h.status, h.stalled)
	}
	if s.CloseKey() == "" || s.ClosureID() != s.RestrictionID+"-"+strconv.Itoa(s.CloseEpisode) {
		h.t.Fatalf("keys %q %q for episode %d", s.CloseKey(), s.ClosureID(), s.CloseEpisode)
	}
}

// TestAreaRestrictionLifecycleProp: any order of the producer's facts and the supervisor's lift moves a restriction
// only along REQUESTED -> CLEARED -> LIFTING -> LIFTED (CLEARED reverts to REQUESTED), raising each event once and
// only with its transition, starting a new close episode exactly on a revert, stalling once per REQUESTED period,
// and leaving a LIFTED restriction untouched.
func TestAreaRestrictionLifecycleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		r, _, err := Request("ar-1", "RACK_FACE", []string{"A-01", "A-02"}, binding, "jam", "alice", nil, t0)
		if err != nil {
			t.Fatal(err)
		}
		h := &arpHarness{t: t, r: r, status: Requested, episode: 1}
		h.check(t)
		t.Repeat(map[string]func(*rapid.T){"lift": h.lift, "closed": h.boundClosed, "reverted": h.boundReverted, "reopened": h.boundReopened,
			"stalled": h.boundStalled, "": h.check})
	})
}
