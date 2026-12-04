package arearestriction

import (
	"reflect"
	"testing"
	"time"
)

var zone = time.FixedZone("BRT", -3*3600)

func TestBoundClosed(t *testing.T) {
	s := base(Requested)
	s.Stalled, s.StallCause, s.StalledAt = true, CauseClearanceStalled, at(1)
	r := Rehydrate(s)
	ev := one[AreaClearedForEntry](t, r.BoundClosed(at(5).In(zone)))
	want := AreaClearedForEntry{RestrictionID: "r-1", Area: "pick-zone", LocationCodes: []string{"A-01", "A-02"}, At: at(5)}
	if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
		t.Fatalf("event %+v, want %+v", ev, want)
	}
	got := r.State()
	if got.Status != Cleared || !got.ClearedAt.Equal(at(5)) || got.ClearedAt.Location() != time.UTC {
		t.Fatalf("state %+v", got)
	}
	if got.Stalled || got.StallCause != "" || !got.StalledAt.IsZero() {
		t.Fatalf("a clearance ends the stall: %+v", got)
	}
}

func TestBoundClosedIsANoOpElsewhere(t *testing.T) {
	for _, from := range []Status{Cleared, Lifting, Lifted} {
		r := in(from)
		before := r.State()
		if events := r.BoundClosed(at(5)); events != nil {
			t.Fatalf("%s: %v", from, events)
		}
		unchanged(t, r, before)
	}
}

func TestBoundReopenedFromLifting(t *testing.T) {
	r := in(Lifting)
	ev := one[AreaRestrictionLifted](t, r.BoundReopened(at(5).In(zone)))
	want := AreaRestrictionLifted{
		RestrictionID: "r-1", Area: "pick-zone", LiftedBy: "carol", LocationCodes: []string{"A-01", "A-02"}, InitiatedBy: via, At: at(5),
	}
	if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
		t.Fatalf("event %+v, want %+v", ev, want)
	}
	ev.InitiatedBy.Via = "changed"
	if got := r.State(); got.Status != Lifted || !got.LiftedAt.Equal(at(5)) || got.LiftedAt.Location() != time.UTC || got.InitiatedBy.Via != "mcp" {
		t.Fatalf("state %+v", got)
	}
}

func revertedState(t *testing.T) State {
	t.Helper()
	s := base(Cleared)
	s.ClearedAt = at(2)
	s.Close = Attempt{Count: 3, LastAt: at(1), LastOutcome: AnswerAccepted, LastError: "old", AcceptedAt: at(1), RefusedForGood: true}
	s.Reopen = Attempt{Count: 4, LastAt: at(1)}
	return s
}

func assertReverted(t *testing.T, r *AreaRestriction, events []any, before State) {
	t.Helper()
	ev := one[AreaEntryRevoked](t, events)
	want := AreaEntryRevoked{RestrictionID: "r-1", Area: "pick-zone", LocationCodes: []string{"A-01", "A-02"}, At: at(9)}
	if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
		t.Fatalf("event %+v, want %+v", ev, want)
	}
	want2 := before
	want2.Status = Requested
	want2.CloseEpisode = 2
	want2.EpisodeAt = at(9)
	want2.Close = Attempt{Count: 3} // the count keeps counting; the last call is forgotten, so the new key is due at once
	if got := r.State(); !reflect.DeepEqual(got, want2) {
		t.Fatalf("state:\n got %+v\nwant %+v", got, want2)
	}
}

func TestBoundReopenedFromClearedRevertsUnderANewEpisode(t *testing.T) {
	r := Rehydrate(revertedState(t))
	before := r.State()
	assertReverted(t, r, r.BoundReopened(at(9).In(zone)), before)
}

func TestBoundRevertedFromCleared(t *testing.T) {
	r := Rehydrate(revertedState(t))
	before := r.State()
	assertReverted(t, r, r.BoundReverted(at(9).In(zone)), before)
}

func TestEveryRevertStartsAnotherEpisode(t *testing.T) {
	r := Rehydrate(revertedState(t))
	r.BoundReverted(at(9))
	r.BoundClosed(at(10))
	r.BoundReopened(at(11))
	if got := r.State(); got.CloseEpisode != 3 || got.Status != Requested || !got.EpisodeAt.Equal(at(11)) {
		t.Fatalf("state %+v", got)
	}
}

func TestBoundReopenedIsANoOpFromRequestedAndLifted(t *testing.T) {
	for _, from := range []Status{Requested, Lifted} {
		r := in(from)
		before := r.State()
		if events := r.BoundReopened(at(5)); events != nil {
			t.Fatalf("%s: %v", from, events)
		}
		unchanged(t, r, before)
	}
}

func TestBoundRevertedIsANoOpElsewhere(t *testing.T) {
	for _, from := range []Status{Requested, Lifting, Lifted} {
		r := in(from)
		before := r.State()
		if events := r.BoundReverted(at(5)); events != nil {
			t.Fatalf("%s: %v", from, events)
		}
		unchanged(t, r, before)
	}
}

func TestBoundStalled(t *testing.T) {
	r := in(Requested)
	ev := one[AreaRestrictionStalled](t, r.BoundStalled(at(5).In(zone)))
	want := AreaRestrictionStalled{RestrictionID: "r-1", Area: "pick-zone", Cause: CauseClearanceStalled, LocationCodes: []string{"A-01", "A-02"}, At: at(5)}
	if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
		t.Fatalf("event %+v, want %+v", ev, want)
	}
	got := r.State()
	if !got.Stalled || got.StallCause != CauseClearanceStalled || !got.StalledAt.Equal(at(5)) || got.StalledAt.Location() != time.UTC {
		t.Fatalf("state %+v", got)
	}
	if events := r.BoundStalled(at(6)); events != nil {
		t.Fatalf("a second stall in the same period: %v", events)
	}
	if !r.State().StalledAt.Equal(at(5)) {
		t.Fatal("the first stall time stays")
	}
}

func TestBoundStalledIsANoOpOutsideRequested(t *testing.T) {
	for _, from := range []Status{Cleared, Lifting, Lifted} {
		r := in(from)
		before := r.State()
		if events := r.BoundStalled(at(5)); events != nil {
			t.Fatalf("%s: %v", from, events)
		}
		unchanged(t, r, before)
	}
}

func TestASecondStallPeriodRaisesAgain(t *testing.T) {
	r := requested(t)
	one[AreaRestrictionStalled](t, r.BoundStalled(at(1)))
	one[AreaClearedForEntry](t, r.BoundClosed(at(2)))
	if got := r.State(); got.Stalled || got.StallCause != "" || !got.StalledAt.IsZero() {
		t.Fatalf("clearance resets the stall: %+v", got)
	}
	one[AreaEntryRevoked](t, r.BoundReverted(at(3)))
	ev := one[AreaRestrictionStalled](t, r.BoundStalled(at(4)))
	if !ev.At.Equal(at(4)) || ev.Cause != CauseClearanceStalled {
		t.Fatalf("event %+v", ev)
	}
}
