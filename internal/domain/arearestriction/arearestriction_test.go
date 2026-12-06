package arearestriction

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestRequestValid(t *testing.T) {
	codes := []string{"A-01", "A-02"}
	v := &InitiatedBy{Via: "mcp", ProposalID: "p-1", ApprovedBy: "bob", AgentID: "agent-7"}
	zone := time.FixedZone("BRT", -3*3600)
	when := time.Date(2026, 12, 4, 7, 0, 0, 0, zone)
	r, events, err := Request("r-1", "pick-zone", codes, binding, "jam", "alice", v, when)
	if err != nil {
		t.Fatal(err)
	}
	codes[0] = "changed"
	v.Via = "changed"
	want := State{
		RestrictionID: "r-1", Area: "pick-zone", LocationCodes: []string{"A-01", "A-02"}, Binding: binding,
		Status: Requested, Reason: "jam", RequestedBy: "alice", RequestedAt: t0, EpisodeAt: t0, CloseEpisode: 1,
		InitiatedBy: via,
	}
	if got := r.State(); !reflect.DeepEqual(got, want) {
		t.Fatalf("state:\n got %+v\nwant %+v", got, want)
	}
	if r.State().RequestedAt.Location() != time.UTC || r.State().EpisodeAt.Location() != time.UTC {
		t.Fatal("times must be stored UTC")
	}
	ev := one[AreaRestricted](t, events)
	wantEv := AreaRestricted{
		RestrictionID: "r-1", Area: "pick-zone", Reason: "jam", RequestedBy: "alice",
		LocationCodes: []string{"A-01", "A-02"}, InitiatedBy: via, At: t0,
	}
	if !reflect.DeepEqual(ev, wantEv) || ev.At.Location() != time.UTC {
		t.Fatalf("event:\n got %+v\nwant %+v", ev, wantEv)
	}
}

func TestRequestEventSharesNothingWithTheAggregate(t *testing.T) {
	r, events, _ := Request("r-1", "pick-zone", []string{"A-01"}, binding, "jam", "alice", via, t0)
	ev := one[AreaRestricted](t, events)
	ev.LocationCodes[0] = "changed"
	ev.InitiatedBy.Via = "changed"
	if got := r.State(); got.LocationCodes[0] != "A-01" || got.InitiatedBy.Via != "mcp" {
		t.Fatalf("the event aliases the aggregate: %+v", got)
	}
}

func TestRequestAcceptsTheLimits(t *testing.T) {
	_, _, err := Request(runes(MaxRestrictionIDLength), runes(MaxIDLength), []string{"A"}, Binding{runes(MaxIDLength), runes(MaxIDLength)},
		runes(MaxReasonLength), runes(MaxIDLength), nil, t0)
	if err != nil {
		t.Fatalf("limits are valid: %v", err)
	}
}

func TestRequestInvalid(t *testing.T) {
	tests := map[string]func(a *requestArgs){
		"blank id":             func(a *requestArgs) { a.id = "" },
		"whitespace id":        func(a *requestArgs) { a.id = " \t " },
		"long id":              func(a *requestArgs) { a.id = runes(MaxIDLength + 1) },
		"control in id":        func(a *requestArgs) { a.id = "r\n1" },
		"blank area":           func(a *requestArgs) { a.area = "" },
		"long area":            func(a *requestArgs) { a.area = runes(MaxIDLength + 1) },
		"control in area":      func(a *requestArgs) { a.area = "zone\x00" },
		"blank requestedBy":    func(a *requestArgs) { a.by = "  " },
		"long requestedBy":     func(a *requestArgs) { a.by = runes(MaxIDLength + 1) },
		"control in requester": func(a *requestArgs) { a.by = "al\tice" },
		"blank reason":         func(a *requestArgs) { a.reason = "" },
		"long reason":          func(a *requestArgs) { a.reason = runes(MaxReasonLength + 1) },
		"blank fleet":          func(a *requestArgs) { a.b.FleetID = "" },
		"long fleet":           func(a *requestArgs) { a.b.FleetID = runes(MaxIDLength + 1) },
		"blank fleet area":     func(a *requestArgs) { a.b.AreaID = "" },
		"long fleet area":      func(a *requestArgs) { a.b.AreaID = runes(MaxIDLength + 1) },
		"no codes":             func(a *requestArgs) { a.codes = nil },
		"zero time":            func(a *requestArgs) { a.at = time.Time{} },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			a := validArgs()
			mutate(&a)
			r, events, err := a.call()
			if !errors.Is(err, ErrInvalid) || r != nil || events != nil {
				t.Fatalf("want ErrInvalid and nothing else, got %v %v %v", r, events, err)
			}
		})
	}
}

type requestArgs struct {
	id, area, reason, by string
	codes                []string
	b                    Binding
	at                   time.Time
}

func validArgs() requestArgs {
	return requestArgs{id: "r-1", area: "pick-zone", reason: "jam", by: "alice", codes: []string{"A-01"}, b: binding, at: t0}
}

func (a requestArgs) call() (*AreaRestriction, []any, error) {
	return Request(a.id, a.area, a.codes, a.b, a.reason, a.by, nil, a.at)
}

func TestAccessors(t *testing.T) {
	want := map[Status][3]bool{ // open, closing, reopening
		Requested: {true, true, false}, Cleared: {true, false, false},
		Lifting: {true, false, true}, Lifted: {false, false, false},
	}
	for status, w := range want {
		r := in(status)
		if r.Status() != status || r.Open() != w[0] || r.Closing() != w[1] || r.Reopening() != w[2] {
			t.Fatalf("%s: status %s open %v closing %v reopening %v", status, r.Status(), r.Open(), r.Closing(), r.Reopening())
		}
	}
}

func TestLiftFromRequestedAndCleared(t *testing.T) {
	zone := time.FixedZone("BRT", -3*3600)
	for _, from := range []Status{Requested, Cleared} {
		t.Run(string(from), func(t *testing.T) {
			s := base(from)
			s.Stalled, s.StallCause, s.StalledAt = true, CauseProducerRefused, at(1)
			r := Rehydrate(s)
			v := &InitiatedBy{Via: "a2a"}
			events, err := r.Lift("dave", v, at(5).In(zone))
			v.Via = "changed"
			if err != nil || events != nil {
				t.Fatalf("want no event and no error, got %v %v", events, err)
			}
			got := r.State()
			if got.Status != Lifting || got.LiftedBy != "dave" || !got.LiftRequestedAt.Equal(at(5)) || got.LiftRequestedAt.Location() != time.UTC {
				t.Fatalf("unexpected state %+v", got)
			}
			if got.InitiatedBy == nil || got.InitiatedBy.Via != "a2a" {
				t.Fatalf("InitiatedBy = %+v", got.InitiatedBy)
			}
			if got.Stalled || got.StallCause != "" || !got.StalledAt.IsZero() {
				t.Fatalf("a lift starts without a stall: %+v", got)
			}
		})
	}
}

func TestLiftWithoutViaClearsThePreviousOne(t *testing.T) {
	r := in(Requested)
	if _, err := r.Lift("dave", nil, at(5)); err != nil {
		t.Fatal(err)
	}
	if r.State().InitiatedBy != nil {
		t.Fatal("a nil via clears the previous one")
	}
}

func TestLiftIsANoOpFromLiftingAndLifted(t *testing.T) {
	for _, from := range []Status{Lifting, Lifted} {
		r := in(from)
		before := r.State()
		events, err := r.Lift("dave", nil, at(5))
		if events != nil || err != nil {
			t.Fatalf("%s: %v %v", from, events, err)
		}
		unchanged(t, r, before)
	}
}

func TestLiftInvalid(t *testing.T) {
	tests := map[string]struct {
		by string
		at time.Time
	}{
		"long requestedBy": {runes(MaxIDLength + 1), at(5)},
		"zero time":        {"dave", time.Time{}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			r := in(Requested)
			before := r.State()
			events, err := r.Lift(tc.by, nil, tc.at)
			if !errors.Is(err, ErrInvalid) || events != nil {
				t.Fatalf("want ErrInvalid, got %v %v", events, err)
			}
			unchanged(t, r, before)
		})
	}
	if _, err := in(Requested).Lift(runes(MaxIDLength), nil, at(5)); err != nil {
		t.Fatalf("the limit is valid: %v", err)
	}
}

func TestRehydrateRoundTripsEveryField(t *testing.T) {
	s := State{
		RestrictionID: "r-9", Area: "zone", LocationCodes: []string{"X-1"}, Binding: binding, Status: Lifting,
		Reason: "why", RequestedBy: "ann", RequestedAt: at(1), ClearedAt: at(2), Stalled: true,
		StallCause: CauseLiftUnconfirmed, StalledAt: at(3), LiftRequestedAt: at(4), LiftedBy: "lou", LiftedAt: at(5),
		InitiatedBy: via, CloseEpisode: 3, EpisodeAt: at(6),
		Close:   Attempt{Count: 2, LastAt: at(7), LastOutcome: AnswerRetryable, LastError: "e", AcceptedAt: at(8), RefusedForGood: true},
		Reopen:  Attempt{Count: 1, LastAt: at(9), LastOutcome: AnswerFinal, LastError: "f", AcceptedAt: at(10), RefusedForGood: true},
		Version: 42,
	}
	if got := Rehydrate(s).State(); !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, s)
	}
}

func TestStateIsADeepCopy(t *testing.T) {
	given := base(Requested)
	r := Rehydrate(given)
	given.LocationCodes[0] = "changed"
	given.InitiatedBy.Via = "changed"
	got := r.State()
	got.LocationCodes[0] = "changed"
	got.InitiatedBy.Via = "changed"
	if again := r.State(); again.LocationCodes[0] != "A-01" || again.InitiatedBy.Via != "mcp" {
		t.Fatalf("the aggregate aliases a copy: %+v", again)
	}
}

func TestAnUnusableAggregateChangesNothing(t *testing.T) {
	blank := func(s Status) State { b := base(s); b.RestrictionID = ""; return b }
	unknown := func() State { b := base(Requested); b.Status = "WEIRD"; return b }
	commands := map[string]struct {
		state State
		run   func(r *AreaRestriction) []any
	}{
		"BoundClosed":   {blank(Requested), func(r *AreaRestriction) []any { return r.BoundClosed(at(1)) }},
		"BoundReverted": {blank(Cleared), func(r *AreaRestriction) []any { return r.BoundReverted(at(1)) }},
		"ReopenedLift":  {blank(Lifting), func(r *AreaRestriction) []any { return r.BoundReopened(at(1)) }},
		"ReopenedClear": {blank(Cleared), func(r *AreaRestriction) []any { return r.BoundReopened(at(1)) }},
		"BoundStalled":  {blank(Requested), func(r *AreaRestriction) []any { return r.BoundStalled(at(1)) }},
		"CloseAnswer":   {blank(Requested), func(r *AreaRestriction) []any { return r.CloseAnswer(1, at(1), AnswerFinal, "x") }},
		"ReopenAnswer":  {blank(Requested), func(r *AreaRestriction) []any { return r.ReopenAnswer(at(1), AnswerFinal, "x") }},
		"DeadlineClose": {blank(Requested), func(r *AreaRestriction) []any { return r.CheckDeadline(at(60), time.Minute) }},
		"DeadlineLift":  {blank(Lifting), func(r *AreaRestriction) []any { return r.CheckDeadline(at(60), time.Minute) }},
		"UnknownClose":  {unknown(), func(r *AreaRestriction) []any { return r.CloseAnswer(1, at(1), AnswerAccepted, "") }},
		"UnknownReopen": {unknown(), func(r *AreaRestriction) []any { return r.ReopenAnswer(at(1), AnswerAccepted, "") }},
	}
	for name, tc := range commands {
		t.Run(name, func(t *testing.T) {
			r := Rehydrate(tc.state)
			before := r.State()
			if events := tc.run(r); events != nil {
				t.Fatalf("events %v", events)
			}
			unchanged(t, r, before)
		})
	}
	for _, s := range []State{blank(Requested), blank(Cleared), unknown()} {
		r := Rehydrate(s)
		events, err := r.Lift("dave", nil, at(1))
		if !errors.Is(err, ErrInvalid) || events != nil {
			t.Fatalf("Lift on %+v: %v %v", s, events, err)
		}
		unchanged(t, r, s)
	}
}
