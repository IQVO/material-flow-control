package arearestriction

import (
	"reflect"
	"testing"
)

// closingWithAcceptedClose is a REQUESTED restriction whose close the producer accepted (its own, or another
// caller's closure it answered area-already-closing for).
func closingWithAcceptedClose() State {
	s := base(Requested)
	s.Close = Attempt{Count: 2, LastAt: at(1), LastOutcome: AnswerAccepted, AcceptedAt: at(1)}
	return s
}

func TestAReopenedAreaWhoseCloseWasAcceptedStartsANewCloseEpisode(t *testing.T) {
	r := Rehydrate(closingWithAcceptedClose())
	before := r.State()
	if events := r.BoundReopened(at(9).In(zone)); events != nil {
		t.Fatalf("a re-close revokes nothing, got %v", events)
	}
	want := before
	want.CloseEpisode = 2
	want.EpisodeAt = at(9)
	want.Close = Attempt{Count: 2} // the count keeps counting; the last call is forgotten, so the new close is due at once
	if got := r.State(); !reflect.DeepEqual(got, want) {
		t.Fatalf("state:\n got %+v\nwant %+v", got, want)
	}
	if got := r.State(); got.CloseKey() != "close-area-r-1-2" || got.ClosureID() != "r-1-2" {
		t.Fatalf("key %q closure %q", got.CloseKey(), got.ClosureID())
	}
	if !r.State().Close.Due(at(9), 5) {
		t.Fatal("the new close is due at once")
	}
}

func TestAReopenedAreaWhoseCloseWasNotAcceptedChangesNothing(t *testing.T) {
	for name, close := range map[string]Attempt{
		"never called": {},
		"retryable":    {Count: 1, LastAt: at(1), LastOutcome: AnswerRetryable, LastError: "area-already-closing"},
		"unreachable":  {Count: 1, LastAt: at(1), LastOutcome: AnswerUnreachable, LastError: "unreachable"},
		"final":        {Count: 1, LastAt: at(1), LastOutcome: AnswerFinal, LastError: "invalid-parameter", RefusedForGood: true},
	} {
		s := base(Requested)
		s.Close = close
		r := Rehydrate(s)
		if events := r.BoundReopened(at(9)); events != nil {
			t.Fatalf("%s: %v", name, events)
		}
		unchanged(t, r, s)
	}
}

func TestAReopenClearsAStallSoTheRestrictionCanStallAgain(t *testing.T) {
	s := closingWithAcceptedClose()
	s.Stalled, s.StallCause, s.StalledAt = true, CauseClearanceStalled, at(3)
	r := Rehydrate(s)
	if events := r.BoundReopened(at(9)); events != nil {
		t.Fatalf("events %v", events)
	}
	if got := r.State(); got.Stalled || got.StallCause != "" || !got.StalledAt.IsZero() || got.CloseEpisode != 2 {
		t.Fatalf("state %+v", got)
	}
	ev := one[AreaRestrictionStalled](t, r.BoundStalled(at(10)))
	if ev.Cause != CauseClearanceStalled || !ev.At.Equal(at(10)) {
		t.Fatalf("event %+v", ev)
	}
}

func TestTwoRestrictionsReopenedAreEachGivenTheirOwnEpisode(t *testing.T) {
	a, b := closingWithAcceptedClose(), closingWithAcceptedClose()
	b.RestrictionID, b.Area, b.CloseEpisode = "r-2", "other-zone", 4
	ra, rb := Rehydrate(a), Rehydrate(b)
	ra.BoundReopened(at(6))
	if got := rb.State(); !reflect.DeepEqual(got, b) {
		t.Fatalf("the other restriction changed: %+v", got)
	}
	rb.BoundReopened(at(7))
	if ga, gb := ra.State(), rb.State(); ga.CloseEpisode != 2 || gb.CloseEpisode != 5 || !ga.EpisodeAt.Equal(at(6)) || !gb.EpisodeAt.Equal(at(7)) {
		t.Fatalf("states %+v %+v", ga, gb)
	}
}
