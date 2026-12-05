package usecases_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

const reopenKey = "reopen-area-r-1"

var reopenCall = memory.Call{Op: "ReopenArea", Key: reopenKey, SubsystemID: "AMR1", ClosureID: "r-1-1"}

// liftingEnv is an env whose restriction r-1 on the decant area had its close accepted at t0 and was lifted at
// t0 + 10 s, the clock being there.
func liftingEnv(t *testing.T) *tickEnv {
	t.Helper()
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.clock.Set(after(10 * time.Second))
	te.lift("r-1")
	return te
}

func TestALiftingRestrictionIsReopenedOnceUnderItsKeyAndIsDoneWhenAccepted(t *testing.T) {
	te := liftingEnv(t)
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	if got := te.areaCalls(); len(got) != 2 || got[1] != reopenCall {
		t.Fatalf("calls = %+v", got)
	}
	st := te.state("r-1")
	if st.Reopen.Count != 1 || st.Reopen.LastOutcome != ar.AnswerAccepted || !st.Reopen.AcceptedAt.Equal(after(10*time.Second)) ||
		st.Reopen.LastError != "" || st.Status != ar.Lifting || st.Close.Count != 1 {
		t.Fatalf("state = %+v", st)
	}
	te.clock.Advance(time.Second)
	if n := te.tick(); n != 0 || len(te.areaCalls()) != 2 {
		t.Fatalf("a second tick made %d calls", n)
	}
	if len(te.stalls()) != 0 || len(te.lifts()) != 0 {
		t.Fatalf("events: stalls %v lifts %v", te.stalls(), te.lifts())
	}
}

func TestAnUnreachableReopenIsRetriedAtTheIntervalWithoutAnEvent(t *testing.T) {
	te := liftingEnv(t)
	te.amr.Answer(fmt.Errorf("dial: %w", errUnreachable))
	te.tick()
	if st := te.state("r-1"); st.Reopen.Count != 1 || st.Reopen.LastError != "unreachable" || st.Reopen.LastOutcome != ar.AnswerUnreachable || !st.Reopen.AcceptedAt.IsZero() {
		t.Fatalf("state = %+v", st.Reopen)
	}
	te.clock.Advance(time.Second)
	if n := te.tick(); n != 0 {
		t.Fatalf("one second later: %d calls", n)
	}
	te.clock.Advance(4 * time.Second)
	if n := te.tick(); n != 1 || te.state("r-1").Reopen.Count != 2 || te.state("r-1").Reopen.AcceptedAt.IsZero() {
		t.Fatalf("after the interval: %d calls, %+v", n, te.state("r-1").Reopen)
	}
	if len(te.stalls()) != 0 || len(te.lifts()) != 0 {
		t.Fatalf("events: stalls %v lifts %v", te.stalls(), te.lifts())
	}
}

func TestARetryableReopenRefusalIsRetriedAtTheInterval(t *testing.T) {
	te := liftingEnv(t)
	te.amr.Answer(refused(409, "area-already-closing", true))
	te.tick()
	if st := te.state("r-1"); st.Reopen.LastOutcome != ar.AnswerRetryable || st.Reopen.LastError != "area-already-closing" || !st.Reopen.AcceptedAt.IsZero() {
		t.Fatalf("a refusal that is only a close answer counted as accepted on a reopen: %+v", st.Reopen)
	}
}

func TestAFinalReopenRefusalStopsTheCallsAndRaisesNoEventWithinTheDeadline(t *testing.T) {
	te := liftingEnv(t)
	te.amr.Answer(refused(400, "invalid-parameter", false))
	te.tick()
	st := te.state("r-1")
	if st.Reopen.Count != 1 || !st.Reopen.RefusedForGood || st.Reopen.LastError != "invalid-parameter" || st.Reopen.LastOutcome != ar.AnswerFinal || st.Stalled {
		t.Fatalf("state = %+v", st)
	}
	te.clock.Advance(30 * time.Second)
	if n := te.tick(); n != 0 || len(te.areaCalls()) != 2 || len(te.stalls()) != 0 {
		t.Fatalf("calls %d (%d total), stalls %v", n, len(te.areaCalls()), te.stalls())
	}
}

func TestALiftNobodyConfirmsIsStalledOnceAtTheDeadlineWithoutACall(t *testing.T) {
	te := liftingEnv(t)
	te.tick() // the reopen is accepted at t0 + 10 s
	te.clock.Set(after(69 * time.Second))
	before := te.lock.n.Load()
	if n := te.tick(); n != 0 || len(te.stalls()) != 0 || te.lock.n.Load() != before {
		t.Fatalf("before the deadline: %d calls, stalls %v, lock taken %d times", n, te.stalls(), te.lock.n.Load()-before)
	}
	te.clock.Set(after(70 * time.Second))
	if n := te.tick(); n != 0 {
		t.Fatalf("calls = %d", n)
	}
	want := ar.AreaRestrictionStalled{RestrictionID: "r-1", Area: "DECANT-ZONE", Cause: ar.CauseLiftUnconfirmed, LocationCodes: []string{decant}, At: after(70 * time.Second)}
	if got := te.stalls(); len(got) != 1 || fmt.Sprint(got[0]) != fmt.Sprint(want) {
		t.Fatalf("stalls = %+v, want %+v", got, want)
	}
	if st := te.state("r-1"); !st.Stalled || st.StallCause != ar.CauseLiftUnconfirmed || st.Status != ar.Lifting {
		t.Fatalf("state = %+v", st)
	}
	te.clock.Advance(time.Hour)
	if te.tick(); len(te.stalls()) != 1 {
		t.Fatalf("the stall was published again: %v", te.stalls())
	}
}

func TestAReopenThatKeepsFailingStallsTheLiftWhileTheCallsGoOn(t *testing.T) {
	te := liftingEnv(t)
	for range 20 {
		te.amr.Answer(errUnreachable)
	}
	te.tick()
	te.clock.Set(after(70 * time.Second))
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	if got := te.stalls(); len(got) != 1 || got[0].Cause != ar.CauseLiftUnconfirmed {
		t.Fatalf("stalls = %+v", got)
	}
	te.clock.Advance(5 * time.Second)
	if n := te.tick(); n != 1 {
		t.Fatalf("the calls stopped after the stall: %d", n)
	}
}

func closureNotFound() error { return refused(404, "closure-not-found", true) }

func TestAReopenTheProducerHasNoClosureForIsAcceptedAndLiftsAnAnsweredRestriction(t *testing.T) {
	for name, answer := range map[string]error{"the close was accepted": nil, "the close was refused as retryable": refused(422, "area-not-found", true)} {
		t.Run(name, func(t *testing.T) {
			te := newTickEnv(t, tickOpts{})
			te.restrict("r-1", "DECANT-ZONE")
			te.amr.Answer(answer)
			te.tick()
			te.clock.Set(after(10 * time.Second))
			te.lift("r-1")
			te.clock.Set(after(12 * time.Second))
			te.amr.Answer(closureNotFound())
			if n := te.tick(); n != 1 {
				t.Fatalf("calls = %d", n)
			}
			st := te.state("r-1")
			if st.Status != ar.Lifted || !st.LiftedAt.Equal(after(12*time.Second)) || st.Reopen.Count != 1 || st.Reopen.LastOutcome != ar.AnswerAccepted ||
				st.Reopen.LastError != "" || st.Reopen.AcceptedAt.IsZero() || st.Stalled {
				t.Fatalf("state = %+v", st)
			}
			want := ar.AreaRestrictionLifted{RestrictionID: "r-1", Area: "DECANT-ZONE", LiftedBy: "supervisor-1", LocationCodes: []string{decant}, At: after(12 * time.Second)}
			if got := te.lifts(); len(got) != 1 || fmt.Sprint(got[0]) != fmt.Sprint(want) {
				t.Fatalf("lifts = %+v, want %+v", got, want)
			}
			if n := te.tick(); n != 0 {
				t.Fatalf("a lifted restriction was called again: %d", n)
			}
		})
	}
}

func TestAReopenTheProducerHasNoClosureForIsNotAcceptedWhenOurCloseWasNeverAnswered(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(errUnreachable)
	te.tick()
	te.clock.Set(after(10 * time.Second))
	te.lift("r-1")
	te.amr.Answer(closureNotFound())
	te.tick()
	st := te.state("r-1")
	if st.Status != ar.Lifting || st.Reopen.LastOutcome != ar.AnswerRetryable || st.Reopen.LastError != "closure-not-found" || !st.Reopen.AcceptedAt.IsZero() || len(te.lifts()) != 0 {
		t.Fatalf("state = %+v lifts %v", st, te.lifts())
	}
	te.clock.Set(after(65 * time.Second)) // 55 s after the lift: the deadline is not there yet
	te.amr.Answer(closureNotFound())
	te.tick()
	if st := te.state("r-1"); st.Status != ar.Lifting || len(te.stalls()) != 0 || len(te.lifts()) != 0 {
		t.Fatalf("before the deadline: %s stalls %v lifts %v", st.Status, te.stalls(), te.lifts())
	}
	te.clock.Set(after(70 * time.Second)) // the lift was asked at 10 s: the deadline is here
	te.amr.Answer(closureNotFound())
	te.tick()
	if st := te.state("r-1"); st.Status != ar.Lifted || len(te.lifts()) != 1 || len(te.stalls()) != 0 {
		t.Fatalf("at the deadline: %s stalls %v lifts %v", st.Status, te.stalls(), te.lifts())
	}
}

func TestAClosureNotFoundOnACloseIsRetriedNotAccepted(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(422, "area-not-found", true), closureNotFound())
	te.tick()
	te.clock.Advance(5 * time.Second)
	te.tick()
	if st := te.state("r-1"); st.Close.Count != 2 || st.Close.LastOutcome != ar.AnswerRetryable || st.Close.LastError != "closure-not-found" || !st.Close.AcceptedAt.IsZero() || st.Status != ar.Requested || len(te.lifts()) != 0 {
		t.Fatalf("state = %+v", st)
	}
}

func TestOnlyTheClosureNotFoundSlugCountsAsAReopenedArea(t *testing.T) {
	te := liftingEnv(t)
	te.amr.Answer(refused(404, "fleet-not-found", false))
	te.tick()
	st := te.state("r-1")
	if st.Status != ar.Lifting || st.Reopen.LastOutcome != ar.AnswerFinal || st.Reopen.LastError != "fleet-not-found" || len(te.lifts()) != 0 {
		t.Fatalf("state = %+v", st)
	}
}

func TestARestrictionLiftedByTheFactWhileTheReopenRanIsNotLiftedAgain(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	v := te.mustAccept("rq-1", "TOTE-1", "ST1", decant, tr.PurposeOutbound)
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.clock.Set(after(10 * time.Second))
	te.lift("r-1")
	te.clock.Set(after(20 * time.Second))
	te.amr.Answer(closureNotFound())
	te.onCall = func(string) {
		r := ar.Rehydrate(te.state("r-1"))
		r.BoundReopened(t0)
		if err := te.restrictions().Save(ctx, r.State()); err != nil {
			t.Error(err)
		}
	}
	te.tick()
	if got := te.lifts(); len(got) != 0 {
		t.Fatalf("the fact's lift was published twice: %+v", got)
	}
	if st := te.state("r-1"); st.Status != ar.Lifted || !st.LiftedAt.Equal(t0) {
		t.Fatalf("state = %+v", st)
	}
	if got := te.legClock(v.OrderID); !got.Equal(t0) {
		t.Fatalf("the clocks were restarted again by the answer: %v", got)
	}
}

// legClock reads the leg-timeout clock of the order's current leg.
func (te *tickEnv) legClock(orderID string) time.Time {
	te.t.Helper()
	o, err := te.orders.Get(ctx, orderID)
	if err != nil {
		te.t.Fatal(err)
	}
	cur, ok := o.Current()
	if !ok {
		te.t.Fatalf("order %s has no current leg", orderID)
	}
	return cur.UpdatedAt
}

func TestALiftConfirmedByTheProducersAbsenceRestartsTheClockOfTheLegsInTheArea(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	into := te.mustAccept("rq-into", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	from := te.mustAccept("rq-from", "TOTE-2", decant, "ST1", tr.PurposeOutbound)
	elsewhere := te.mustAccept("rq-else", "TOTE-3", "ST1", "WH1-FWD-FWD1", tr.PurposeOutbound)
	te.dispatch()
	te.restrict("r-pack", "PACK-ZONE")
	te.restrict("r-decant", "DECANT-ZONE")
	te.tick()
	te.clock.Set(after(20 * time.Minute))
	te.lift("r-pack")
	te.lift("r-decant")
	te.amr.Answer(closureNotFound(), refused(422, "area-not-found", true)) // DECANT-ZONE comes first
	te.tick()
	if st := te.state("r-decant"); st.Status != ar.Lifted {
		t.Fatalf("decant = %+v", st)
	}
	now := after(20 * time.Minute)
	if got := te.legClock(from.OrderID); !got.Equal(now) {
		t.Errorf("the leg from the lifted area kept its clock: %v", got)
	}
	if got := te.legClock(into.OrderID); got.Equal(now) {
		t.Errorf("a leg into an area still restricted had its clock restarted")
	}
	if got := te.legClock(elsewhere.OrderID); got.Equal(now) {
		t.Errorf("a leg elsewhere had its clock restarted")
	}
	later := after(20*time.Minute + 5*time.Second)
	te.clock.Set(later)
	te.amr.Answer(closureNotFound())
	te.tick()
	if st := te.state("r-pack"); st.Status != ar.Lifted {
		t.Fatalf("pack = %+v", st)
	}
	if got := te.legClock(into.OrderID); !got.Equal(later) {
		t.Errorf("the leg into the lifted area kept its clock: %v", got)
	}
	if got := te.legClock(from.OrderID); !got.Equal(now) {
		t.Errorf("the first lift's restart was done again: %v", got)
	}
	if got := te.legClock(elsewhere.OrderID); got.Equal(later) || got.Equal(now) {
		t.Errorf("a leg elsewhere had its clock restarted: %v", got)
	}
}

func TestTheLegOfALiftedRestrictionIsTimedOutOnlyByTheClockThatWasRestarted(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	v := te.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	te.dispatch()
	te.restrict("r-1", "PACK-ZONE")
	te.tick()
	te.clock.Set(after(30 * time.Minute))
	te.lift("r-1")
	te.amr.Answer(closureNotFound())
	te.tick()
	if st := te.state("r-1"); st.Status != ar.Lifted {
		t.Fatalf("state = %+v", st)
	}
	if n, err := te.svc.Tick(ctx); n != 0 || err != nil {
		t.Fatalf("the leg that waited 30 minutes was timed out: %d %v", n, err)
	}
	te.clock.Advance(899 * time.Second)
	if n, _ := te.svc.Tick(ctx); n != 0 {
		t.Fatalf("timed out before the restarted clock ran out: %d", n)
	}
	te.clock.Advance(time.Second)
	if n, _ := te.svc.Tick(ctx); n != 1 {
		t.Fatalf("the usual clock did not time the leg out after the lift: %d", n)
	}
	if o, _ := te.orders.Get(ctx, v.OrderID); o.Status() != transportorder.StatusFailed {
		t.Fatalf("status = %s", o.Status())
	}
}
