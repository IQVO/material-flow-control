package usecases_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

const decantClose = "close-area-r-1-1"

func closeCall(key, closure, area string) memory.Call {
	return memory.Call{Op: "CloseArea", Key: key, SubsystemID: "AMR1", TargetID: area, ClosureID: closure, Reason: "jam at the decant"}
}

func TestNoOpenRestrictionMakesNoCall(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	if n := te.tick(); n != 0 || len(te.amr.Calls()) != 0 {
		t.Fatalf("calls = %d %+v", n, te.amr.Calls())
	}
}

func TestTheTickNeedsTheAmrClient(t *testing.T) {
	te := newTickEnv(t, tickOpts{noAmr: true})
	te.restrict("r-1", "DECANT-ZONE")
	n, err := te.svc.TickRestrictions(ctx)
	if n != 0 || err == nil || err.Error() != "usecases: the restriction tick needs the amr client" {
		t.Fatalf("got %d %v", n, err)
	}
}

func TestARequestedRestrictionIsClosedOnceUnderItsKeyAndIsDoneWhenAccepted(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	want := closeCall(decantClose, "r-1-1", "fa-decant")
	if got := te.areaCalls(); len(got) != 1 || got[0] != want {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
	st := te.state("r-1")
	if st.Close.Count != 1 || st.Close.LastOutcome != ar.AnswerAccepted || !st.Close.AcceptedAt.Equal(t0) || !st.Close.LastAt.Equal(t0) ||
		st.Close.LastError != "" || st.Close.RefusedForGood || st.Stalled || st.Status != ar.Requested {
		t.Fatalf("state = %+v", st.Close)
	}
}

func TestAnAcceptedCloseIsNotCalledAgain(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.clock.Advance(time.Second)
	if n := te.tick(); n != 0 {
		t.Fatalf("a second tick after the acceptance made %d calls", n)
	}
	te.clock.Advance(time.Hour)
	if n := te.tick(); n != 0 || len(te.areaCalls()) != 1 || len(te.stalls()) != 0 {
		t.Fatalf("an hour later: %d calls, %d total, stalls %v", n, len(te.areaCalls()), te.stalls())
	}
}

func TestAnAreaAlreadyClosingIsAcceptedWhateverItsReplayClass(t *testing.T) {
	for _, retryable := range []bool{true, false} {
		t.Run(fmt.Sprintf("retryable=%v", retryable), func(t *testing.T) {
			te := newTickEnv(t, tickOpts{})
			te.restrict("r-1", "DECANT-ZONE")
			te.amr.Answer(refused(409, "area-already-closing", retryable))
			te.tick()
			st := te.state("r-1")
			if st.Close.LastOutcome != ar.AnswerAccepted || st.Close.AcceptedAt.IsZero() || st.Close.LastError != "" || st.Stalled || len(te.stalls()) != 0 {
				t.Fatalf("state = %+v stalls %v", st, te.stalls())
			}
			te.clock.Advance(time.Hour)
			if n := te.tick(); n != 0 {
				t.Fatalf("calls after acceptance = %d", n)
			}
		})
	}
}

func TestARetryableRefusalIsRetriedAtTheInterval(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	for range 8 {
		te.amr.Answer(refused(422, "area-not-found", true))
	}
	te.tick()
	if st := te.state("r-1"); st.Close.Count != 1 || st.Close.LastError != "area-not-found" || st.Close.LastOutcome != ar.AnswerRetryable ||
		!st.Close.AcceptedAt.IsZero() || st.Close.RefusedForGood || st.Stalled {
		t.Fatalf("after the first answer: %+v", st)
	}
	te.clock.Advance(time.Second)
	if n := te.tick(); n != 0 {
		t.Fatalf("one second later: %d calls", n)
	}
	te.clock.Set(after(5 * time.Second))
	if n := te.tick(); n != 1 || te.state("r-1").Close.Count != 2 {
		t.Fatalf("after the interval: %d calls, state %+v", n, te.state("r-1").Close)
	}
}

func TestARetryableRefusalStallsAtTheDeadlineButTheCallsGoOn(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	for range 8 {
		te.amr.Answer(refused(422, "area-not-found", true))
	}
	te.tick()
	te.clock.Set(after(55 * time.Second))
	te.tick()
	if len(te.stalls()) != 0 || te.state("r-1").Stalled {
		t.Fatalf("stalled before the deadline: %v", te.stalls())
	}
	te.clock.Set(after(60 * time.Second))
	te.tick()
	want := ar.AreaRestrictionStalled{RestrictionID: "r-1", Area: "DECANT-ZONE", Cause: ar.CauseProducerRefused,
		LocationCodes: []string{decant}, At: after(60 * time.Second)}
	if got := te.stalls(); len(got) != 1 || fmt.Sprint(got[0]) != fmt.Sprint(want) {
		t.Fatalf("stalls = %+v, want %+v", got, want)
	}
	st := te.state("r-1")
	if !st.Stalled || st.StallCause != ar.CauseProducerRefused || !st.StalledAt.Equal(after(60*time.Second)) {
		t.Fatalf("state = %+v", st)
	}
	before := st.Close.Count
	te.clock.Set(after(65 * time.Second))
	if n := te.tick(); n != 1 || te.state("r-1").Close.Count != before+1 || len(te.stalls()) != 1 {
		t.Fatalf("after the stall: %d calls, count %d (was %d), stalls %d", n, te.state("r-1").Close.Count, before, len(te.stalls()))
	}
}

func TestAnUnreachableProducerIsRetriedAndStallsAsUnreachable(t *testing.T) {
	for name, err := range map[string]error{"the sentinel": subsystem.ErrUnreachable, "a wrapped one": fmt.Errorf("dial: %w", subsystem.ErrUnreachable),
		"an error of no known class": errors.New("boom")} {
		t.Run(name, func(t *testing.T) {
			te := newTickEnv(t, tickOpts{})
			te.restrict("r-1", "DECANT-ZONE")
			te.amr.Answer(err, err)
			te.tick()
			if st := te.state("r-1"); st.Close.Count != 1 || st.Close.LastError != "unreachable" || st.Close.LastOutcome != ar.AnswerUnreachable || st.Close.RefusedForGood || st.Stalled {
				t.Fatalf("state = %+v", st.Close)
			}
			te.clock.Set(after(60 * time.Second))
			te.tick()
			want := ar.AreaRestrictionStalled{RestrictionID: "r-1", Area: "DECANT-ZONE", Cause: ar.CauseProducerUnreachable,
				LocationCodes: []string{decant}, At: after(60 * time.Second)}
			if got := te.stalls(); len(got) != 1 || fmt.Sprint(got[0]) != fmt.Sprint(want) {
				t.Fatalf("stalls = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAFinalRefusalStallsAtOnceAndStopsTheCalls(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(400, "bad-request", false))
	te.tick()
	st := te.state("r-1")
	if st.Close.Count != 1 || !st.Close.RefusedForGood || st.Close.LastError != "bad-request" || st.Close.LastOutcome != ar.AnswerFinal ||
		!st.Stalled || st.StallCause != ar.CauseProducerRefused {
		t.Fatalf("state = %+v", st)
	}
	want := ar.AreaRestrictionStalled{RestrictionID: "r-1", Area: "DECANT-ZONE", Cause: ar.CauseProducerRefused, LocationCodes: []string{decant}, At: t0}
	if got := te.stalls(); len(got) != 1 || fmt.Sprint(got[0]) != fmt.Sprint(want) {
		t.Fatalf("stalls = %+v, want %+v", got, want)
	}
	te.clock.Advance(time.Hour)
	if n := te.tick(); n != 0 || len(te.areaCalls()) != 1 || len(te.stalls()) != 1 {
		t.Fatalf("after the final refusal: %d calls, %d total, %d stalls", n, len(te.areaCalls()), len(te.stalls()))
	}
}

func TestADeadlineReachedBetweenTwoCallsStallsWithoutACall(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(422, "area-not-found", true), refused(422, "area-not-found", true))
	te.clock.Set(after(57 * time.Second))
	te.tick()
	te.clock.Set(after(60 * time.Second))
	if n := te.tick(); n != 0 || len(te.areaCalls()) != 1 {
		t.Fatalf("calls = %d (%d total)", n, len(te.areaCalls()))
	}
	got := te.stalls()
	if len(got) != 1 || got[0].Cause != ar.CauseProducerRefused || !got[0].At.Equal(after(60*time.Second)) {
		t.Fatalf("stalls = %+v", got)
	}
}

func TestARestrictionWithAnAcceptedCloseWritesNothingWhenNothingIsDue(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.clock.Advance(time.Hour)
	before := te.lock.n.Load()
	te.tick()
	if got := te.lock.n.Load(); got != before {
		t.Fatalf("the flow lock was taken %d times for nothing", got-before)
	}
}

func TestAClearedRestrictionMakesNoCall(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	r := ar.Rehydrate(te.state("r-1"))
	r.BoundClosed(t0)
	if err := te.restrictions().Save(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	te.clock.Advance(time.Hour)
	if n := te.tick(); n != 0 || len(te.areaCalls()) != 1 {
		t.Fatalf("calls = %d (%d total)", n, len(te.areaCalls()))
	}
}

func TestALiftedRestrictionMakesNoCall(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.lifted("r-1")
	if n := te.tick(); n != 0 || len(te.amr.Calls()) != 0 {
		t.Fatalf("calls = %d %+v", n, te.amr.Calls())
	}
}

func TestEachOpenRestrictionIsCalledInAreaOrderAndAnsweredOnItsOwn(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-pack", "PACK-ZONE")
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(422, "area-not-found", true), nil)
	if n := te.tick(); n != 2 {
		t.Fatalf("calls = %d", n)
	}
	got := te.areaCalls()
	if len(got) != 2 || got[0] != closeCall("close-area-r-1-1", "r-1-1", "fa-decant") || got[1] != closeCall("close-area-r-pack-1", "r-pack-1", "fa-pack") {
		t.Fatalf("calls = %+v", got)
	}
	if st := te.state("r-1"); st.Close.LastOutcome != ar.AnswerRetryable || st.Close.LastError != "area-not-found" {
		t.Fatalf("first = %+v", st.Close)
	}
	if st := te.state("r-pack"); st.Close.LastOutcome != ar.AnswerAccepted || st.Close.Count != 1 || st.Close.LastError != "" {
		t.Fatalf("second = %+v", st.Close)
	}
}

func TestAReturnedToRequestedRestrictionIsClosedAgainUnderANewKeyAtOnce(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	r := ar.Rehydrate(te.state("r-1"))
	r.BoundClosed(t0)
	r.BoundReverted(t0)
	if err := te.restrictions().Save(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d, want the new close at once", n)
	}
	got := te.areaCalls()
	if len(got) != 2 || got[1] != closeCall("close-area-r-1-2", "r-1-2", "fa-decant") {
		t.Fatalf("calls = %+v", got)
	}
	if st := te.state("r-1"); st.Close.Count != 2 || st.CloseEpisode != 2 || st.Close.AcceptedAt.IsZero() {
		t.Fatalf("state = %+v", st)
	}
}

func TestAnAnswerForAnEpisodeTheAreaLeftWhileTheCallRanChangesNothing(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.onCall = func(string) {
		r := ar.Rehydrate(te.state("r-1"))
		r.BoundClosed(t0)
		r.BoundReverted(t0)
		if err := te.restrictions().Save(ctx, r.State()); err != nil {
			t.Error(err)
		}
	}
	te.tick()
	te.onCall = nil
	st := te.state("r-1")
	if st.CloseEpisode != 2 || st.Close.Count != 0 || !st.Close.AcceptedAt.IsZero() || st.Status != ar.Requested {
		t.Fatalf("the answer of the old key was recorded: %+v", st)
	}
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	got := te.areaCalls()
	if got[0].Key != "close-area-r-1-1" || got[1].Key != "close-area-r-1-2" {
		t.Fatalf("keys = %q %q", got[0].Key, got[1].Key)
	}
	if st := te.state("r-1"); st.Close.Count != 1 || st.Close.AcceptedAt.IsZero() {
		t.Fatalf("state = %+v", st)
	}
}

func TestTheAnswerIsRecordedAtTheTimeItWasMadeNotTheTimeTheCallStarted(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(400, "bad-request", false))
	te.onCall = func(string) { te.clock.Advance(7 * time.Second) }
	te.tick()
	st := te.state("r-1")
	if !st.Close.LastAt.Equal(after(7*time.Second)) || !st.StalledAt.Equal(after(7*time.Second)) {
		t.Fatalf("LastAt %v StalledAt %v", st.Close.LastAt, st.StalledAt)
	}
	if got := te.stalls(); len(got) != 1 || !got[0].At.Equal(after(7*time.Second)) {
		t.Fatalf("stalls = %+v", got)
	}
}

func TestARestrictionThatVanishedBeforeItsAnswerRecordsNothingAndIsNoError(t *testing.T) {
	te := newTickEnv(t, tickOpts{gone: true})
	te.restrict("r-1", "DECANT-ZONE")
	n, err := te.svc.TickRestrictions(ctx)
	if n != 1 || err != nil {
		t.Fatalf("got %d %v", n, err)
	}
	if got := te.stalls(); len(got) != 0 {
		t.Fatalf("stalls = %+v", got)
	}
}

func TestTheRestrictionReadFailureIsReturnedAndNothingIsCalled(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.spy.reset()
	te.spy.failOpenAt = 1
	n, err := te.svc.TickRestrictions(ctx)
	if n != 0 || !errors.Is(err, errBoom) || len(te.amr.Calls()) != 0 {
		t.Fatalf("got %d %v, calls %+v", n, err, te.amr.Calls())
	}
}

func TestAnAnswerThatCannotLoadItsRestrictionIsAnErrorAndIsNotRecorded(t *testing.T) {
	te2 := newTickEnv(t, tickOpts{brokenGet: true})
	r, _, err := ar.Request("r-1", "DECANT-ZONE", []string{decant}, ar.Binding{FleetID: "AMR1", AreaID: "fa-decant"}, "jam", "supervisor-1", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := te2.restrictions().Insert(ctx, r.State()); err != nil {
		t.Fatal(err)
	}
	n, err := te2.svc.TickRestrictions(ctx)
	if n != 1 || !errors.Is(err, errBoom) {
		t.Fatalf("got %d %v", n, err)
	}
}

func TestADeadlineStallThatCannotBeWrittenIsAnErrorAndTheNextTickTriesAgain(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(422, "area-not-found", true))
	te.clock.Set(after(57 * time.Second))
	te.tick()
	te.clock.Set(after(60 * time.Second))
	te.store.FailNext("events")
	n, err := te.svc.TickRestrictions(ctx)
	if n != 0 || !errors.Is(err, memory.ErrInjected) || len(te.stalls()) != 0 || te.state("r-1").Stalled {
		t.Fatalf("got %d %v, stalls %v", n, err, te.stalls())
	}
	if n := te.tick(); n != 0 || len(te.stalls()) != 1 {
		t.Fatalf("the next tick: %d calls, stalls %v", n, te.stalls())
	}
}
