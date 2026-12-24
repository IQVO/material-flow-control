package arearestriction

import (
	"reflect"
	"testing"
	"time"
)

type answerFn func(r *AreaRestriction, at time.Time, o Outcome, code string) []any

func closeAnswer(r *AreaRestriction, at time.Time, o Outcome, code string) []any {
	return r.CloseAnswer(r.State().CloseEpisode, at, o, code)
}

func reopenAnswer(r *AreaRestriction, at time.Time, o Outcome, code string) []any {
	return r.ReopenAnswer(at, o, code)
}

// side picks the attempt an answer function records on, and the one it must leave alone.
func side(s State, close bool) (Attempt, Attempt) {
	if close {
		return s.Close, s.Reopen
	}
	return s.Reopen, s.Close
}

func TestAnswersRecordOnTheirOwnAttempt(t *testing.T) {
	cases := map[string]struct {
		fn    answerFn
		close bool
	}{"close": {closeAnswer, true}, "reopen": {reopenAnswer, false}}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := in(Lifting)
			if events := c.fn(r, at(1).In(zone), AnswerRetryable, "area-not-found"); events != nil {
				t.Fatalf("events %v", events)
			}
			c.fn(r, at(2), AnswerAccepted, "")
			c.fn(r, at(3), AnswerAccepted, "")
			c.fn(r, at(4), AnswerUnreachable, "unreachable")
			mine, other := side(r.State(), c.close)
			want := Attempt{Count: 4, LastAt: at(4), LastOutcome: AnswerUnreachable, LastError: "unreachable", AcceptedAt: at(2)}
			if mine != want || other != (Attempt{}) {
				t.Fatalf("mine %+v other %+v", mine, other)
			}
			if mine.LastAt.Location() != time.UTC || mine.AcceptedAt.Location() != time.UTC {
				t.Fatal("times must be stored UTC")
			}
		})
	}
}

func TestAnswersRecordFromEveryStatus(t *testing.T) {
	for _, from := range allStatuses {
		r := in(from)
		r.CloseAnswer(1, at(1), AnswerRetryable, "closure-not-found")
		r.ReopenAnswer(at(1), AnswerRetryable, "area-closed")
		if s := r.State(); s.Close.Count != 1 || s.Reopen.Count != 1 {
			t.Fatalf("%s: %+v", from, s)
		}
	}
}

func TestACloseAnswerWithAnUnknownOutcomeRecordsNothing(t *testing.T) {
	r := in(Requested)
	before := r.State()
	if events := r.CloseAnswer(1, at(1), Outcome("MAYBE"), "x"); events != nil {
		t.Fatalf("events %v", events)
	}
	r.ReopenAnswer(at(1), Outcome("MAYBE"), "x")
	unchanged(t, r, before)
}

func TestACloseAnswerOfAcceptedClearsTheLastError(t *testing.T) {
	r := in(Requested)
	r.CloseAnswer(1, at(1), AnswerRetryable, "area-not-found")
	if got := r.State().Close; got.LastOutcome != AnswerRetryable || got.LastError != "area-not-found" {
		t.Fatalf("%+v", got)
	}
	r.CloseAnswer(1, at(2), AnswerAccepted, "")
	if got := r.State().Close; got.LastOutcome != AnswerAccepted || got.LastError != "" || !got.AcceptedAt.Equal(at(2)) {
		t.Fatalf("%+v", got)
	}
}

func TestAFinalCloseAnswerFromRequestedStalls(t *testing.T) {
	r := in(Requested)
	ev := one[AreaRestrictionStalled](t, r.CloseAnswer(1, at(1).In(zone), AnswerFinal, "area-not-found-for-good"))
	want := AreaRestrictionStalled{RestrictionID: "r-1", Area: "pick-zone", Cause: CauseProducerRefused, LocationCodes: []string{"A-01", "A-02"}, At: at(1)}
	if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
		t.Fatalf("event %+v, want %+v", ev, want)
	}
	got := r.State()
	if !got.Stalled || got.StallCause != CauseProducerRefused || !got.StalledAt.Equal(at(1)) || got.StalledAt.Location() != time.UTC {
		t.Fatalf("state %+v", got)
	}
	if !got.Close.RefusedForGood || got.Close.LastOutcome != AnswerFinal || got.Close.LastError != "area-not-found-for-good" {
		t.Fatalf("attempt %+v", got.Close)
	}
}

func TestAFinalCloseAnswerRaisesNoSecondStall(t *testing.T) {
	r := in(Requested)
	r.BoundStalled(at(1))
	if events := r.CloseAnswer(1, at(2), AnswerFinal, "x"); events != nil {
		t.Fatalf("events %v", events)
	}
	if got := r.State(); got.StallCause != CauseClearanceStalled || !got.StalledAt.Equal(at(1)) || !got.Close.RefusedForGood {
		t.Fatalf("state %+v", got)
	}
}

func TestOnlyAFinalCloseAnswerOfRequestedStalls(t *testing.T) {
	for _, from := range []Status{Cleared, Lifting, Lifted} {
		r := in(from)
		if events := r.CloseAnswer(1, at(1), AnswerFinal, "x"); events != nil {
			t.Fatalf("%s: %v", from, events)
		}
		if got := r.State(); got.Stalled || !got.Close.RefusedForGood || got.Close.Count != 1 {
			t.Fatalf("%s: %+v", from, got)
		}
	}
	for _, o := range []Outcome{AnswerAccepted, AnswerRetryable, AnswerUnreachable} {
		r := in(Requested)
		if events := r.CloseAnswer(1, at(1), o, "x"); events != nil || r.State().Stalled || r.State().Close.RefusedForGood {
			t.Fatalf("%s stalled: %v", o, events)
		}
	}
}

func TestAFinalReopenAnswerRaisesNothing(t *testing.T) {
	for _, from := range allStatuses {
		r := in(from)
		if events := r.ReopenAnswer(at(1), AnswerFinal, "x"); events != nil {
			t.Fatalf("%s: %v", from, events)
		}
		if got := r.State(); got.Stalled || !got.Reopen.RefusedForGood {
			t.Fatalf("%s: %+v", from, got)
		}
	}
}
