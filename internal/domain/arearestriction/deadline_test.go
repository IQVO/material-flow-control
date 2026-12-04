package arearestriction

import (
	"reflect"
	"testing"
	"time"
)

const deadline = 10 * time.Minute

func closeCase(mutate func(s *State)) *AreaRestriction {
	s := base(Requested)
	mutate(&s)
	return Rehydrate(s)
}

func TestCheckDeadlineCauses(t *testing.T) {
	cases := map[string]struct {
		last  Outcome
		cause Cause
	}{
		"no call ever":     {"", CauseProducerUnreachable},
		"last unreachable": {AnswerUnreachable, CauseProducerUnreachable},
		"last retryable":   {AnswerRetryable, CauseProducerRefused},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := closeCase(func(s *State) { s.Close.LastOutcome = c.last })
			ev := one[AreaRestrictionStalled](t, r.CheckDeadline(t0.Add(deadline).In(zone), deadline))
			want := AreaRestrictionStalled{RestrictionID: "r-1", Area: "pick-zone", Cause: c.cause, LocationCodes: []string{"A-01", "A-02"}, At: t0.Add(deadline)}
			if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
				t.Fatalf("event %+v, want %+v", ev, want)
			}
			got := r.State()
			if !got.Stalled || got.StallCause != c.cause || !got.StalledAt.Equal(t0.Add(deadline)) || got.StalledAt.Location() != time.UTC {
				t.Fatalf("state %+v", got)
			}
		})
	}
}

func TestCheckDeadlineIsANoOpBeforeTheDeadlineOrOnceAccepted(t *testing.T) {
	cases := map[string]struct {
		at     time.Time
		mutate func(s *State)
	}{
		"a nanosecond early": {t0.Add(deadline - time.Nanosecond), func(s *State) {}},
		"accepted":           {t0.Add(time.Hour), func(s *State) { s.Close.AcceptedAt = at(1) }},
		"already stalled":    {t0.Add(time.Hour), func(s *State) { s.Stalled = true }},
		"cleared":            {t0.Add(time.Hour), func(s *State) { s.Status = Cleared }},
		"lifted":             {t0.Add(time.Hour), func(s *State) { s.Status = Lifted }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := closeCase(c.mutate)
			before := r.State()
			if events := r.CheckDeadline(c.at, deadline); events != nil {
				t.Fatalf("events %v", events)
			}
			unchanged(t, r, before)
		})
	}
}

func TestCheckDeadlineAfterAFinalRefusalIsANoOp(t *testing.T) {
	r := requested(t)
	one[AreaRestrictionStalled](t, r.CloseAnswer(1, at(1), AnswerFinal, "x"))
	if events := r.CheckDeadline(at(120), deadline); events != nil {
		t.Fatalf("events %v", events)
	}
}

func TestTheCloseDeadlineCountsFromTheCurrentEpisode(t *testing.T) {
	r := Rehydrate(revertedState(t))
	r.BoundReverted(at(100))
	if events := r.CheckDeadline(at(100).Add(deadline-time.Nanosecond), deadline); events != nil {
		t.Fatalf("a re-close is given the whole deadline: %v", events)
	}
	ev := one[AreaRestrictionStalled](t, r.CheckDeadline(at(100).Add(deadline), deadline))
	if ev.Cause != CauseProducerUnreachable {
		t.Fatalf("event %+v", ev)
	}
}

func liftingCase(mutate func(s *State)) *AreaRestriction {
	s := base(Lifting)
	s.RequestedAt, s.EpisodeAt = t0, t0
	s.LiftRequestedAt = at(60)
	mutate(&s)
	return Rehydrate(s)
}

func TestCheckDeadlineStallsAnUnconfirmedLift(t *testing.T) {
	cases := map[string]func(s *State){
		"nothing sent":         func(s *State) {},
		"reopen accepted":      func(s *State) { s.Reopen.AcceptedAt = at(61) },
		"reopen refused":       func(s *State) { s.Reopen.RefusedForGood = true },
		"close never accepted": func(s *State) { s.Close.LastOutcome = AnswerRetryable },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := liftingCase(mutate)
			when := at(60).Add(deadline)
			ev := one[AreaRestrictionStalled](t, r.CheckDeadline(when.In(zone), deadline))
			want := AreaRestrictionStalled{RestrictionID: "r-1", Area: "pick-zone", Cause: CauseLiftUnconfirmed, LocationCodes: []string{"A-01", "A-02"}, At: when}
			if !reflect.DeepEqual(ev, want) || ev.At.Location() != time.UTC {
				t.Fatalf("event %+v, want %+v", ev, want)
			}
			got := r.State()
			if !got.Stalled || got.StallCause != CauseLiftUnconfirmed || !got.StalledAt.Equal(when) {
				t.Fatalf("state %+v", got)
			}
			if events := r.CheckDeadline(when.Add(time.Hour), deadline); events != nil {
				t.Fatalf("once per lift: %v", events)
			}
		})
	}
}

func TestTheLiftDeadlineCountsFromTheLift(t *testing.T) {
	r := liftingCase(func(s *State) {})
	if events := r.CheckDeadline(at(60).Add(deadline-time.Nanosecond), deadline); events != nil {
		t.Fatalf("events %v", events)
	}
}

func TestAStalledLiftIsNotStalledAgainButAnotherLiftIs(t *testing.T) {
	r := requested(t)
	one[AreaRestrictionStalled](t, r.CheckDeadline(t0.Add(deadline), deadline))
	if _, err := r.Lift("dave", nil, at(30)); err != nil {
		t.Fatal(err)
	}
	if events := r.CheckDeadline(at(30).Add(deadline-time.Nanosecond), deadline); events != nil {
		t.Fatalf("events %v", events)
	}
	ev := one[AreaRestrictionStalled](t, r.CheckDeadline(at(30).Add(deadline), deadline))
	if ev.Cause != CauseLiftUnconfirmed {
		t.Fatalf("event %+v", ev)
	}
}
