package usecases_test

import (
	"errors"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

func TestTheFlowLockIsNeverHeldAcrossTheCallAndTheAnswerIsOneWritePerCall(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-pack", "PACK-ZONE")
	te.restrict("r-1", "DECANT-ZONE")
	before := te.lock.n.Load()
	if n := te.tick(); n != 2 {
		t.Fatalf("calls = %d", n)
	}
	if len(te.locks) != 2 || te.locks[0] != before || te.locks[1] != before+1 {
		t.Fatalf("lock count read inside the calls = %v, want [%d %d]: the lock is taken only by the write after each call", te.locks, before, before+1)
	}
	if got := te.lock.n.Load(); got != before+2 {
		t.Fatalf("lock taken %d times for two calls", got-before)
	}
}

func TestTheCallRunsOutsideAnyUnitOfWorkOnTheLoopsContextAndTheAnswerInsideOne(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.lift("r-1")
	te.spy.reset()
	te.tick() // the reopen
	if len(te.inUnit) != 1 || te.inUnit[0] || !te.loopCtx[0] {
		t.Fatalf("the reopen ran inside a unit of work or not on the loop's context: inUnit %v loop %v", te.inUnit, te.loopCtx)
	}
	if want := map[string]int{"Get": 1, "Save": 1}; !sameCounts(te.spy.inUnit, want) {
		t.Fatalf("in a unit: %v", te.spy.inUnit)
	}
	if want := map[string]int{"Open": 1}; !sameCounts(te.spy.outside, want) || len(te.spy.outside) != 1 {
		t.Fatalf("outside any unit: %v", te.spy.outside)
	}
	te2 := newTickEnv(t, tickOpts{})
	te2.restrict("r-1", "DECANT-ZONE")
	te2.tick() // the close
	if len(te2.inUnit) != 1 || te2.inUnit[0] || !te2.loopCtx[0] {
		t.Fatalf("the close ran inside a unit of work or not on the loop's context: inUnit %v loop %v", te2.inUnit, te2.loopCtx)
	}
}

func TestAFailedWriteOfTheAnswerIsReturnedAndTheAttemptIsNotRecorded(t *testing.T) {
	for _, repo := range []string{"restrictions", "events"} {
		t.Run(repo, func(t *testing.T) {
			te := newTickEnv(t, tickOpts{})
			te.restrict("r-1", "DECANT-ZONE")
			if repo == "events" {
				te.amr.Answer(refused(400, "bad-request", false)) // a stall to publish: the events write is reached
			}
			te.store.FailNext(repo)
			n, err := te.svc.TickRestrictions(ctx)
			if n != 1 || !errors.Is(err, memory.ErrInjected) {
				t.Fatalf("got %d %v", n, err)
			}
			te.assertNothingRecorded()
			if n := te.tick(); n != 1 {
				t.Fatalf("the next tick made %d calls, want the same close again", n)
			}
			if got := te.areaCalls(); len(got) != 2 || got[0] != got[1] {
				t.Fatalf("calls = %+v: the retry must carry the same key", got)
			}
		})
	}
}

func (te *tickEnv) assertNothingRecorded() {
	te.t.Helper()
	if st := te.state("r-1"); st.Close.Count != 0 || !st.Close.LastAt.IsZero() || st.Stalled || st.Close.RefusedForGood {
		te.t.Fatalf("the attempt was recorded: %+v", st)
	}
	if len(te.stalls()) != 0 || len(te.logged()) != 0 {
		te.t.Fatalf("stalls = %v, log = %v", te.stalls(), te.logged())
	}
}

func TestTheFirstFailureEndsTheTickAndTheRestAreLeftForTheNext(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-pack", "PACK-ZONE")
	te.restrict("r-1", "DECANT-ZONE")
	te.store.FailNext("restrictions")
	n, err := te.svc.TickRestrictions(ctx)
	if n != 1 || !errors.Is(err, memory.ErrInjected) || len(te.areaCalls()) != 1 {
		t.Fatalf("got %d %v, calls %+v", n, err, te.areaCalls())
	}
	if n := te.tick(); n != 2 {
		t.Fatalf("the next tick made %d calls", n)
	}
}

func TestAStallIsLoggedAtWarnWithItsAreaAndCauseOnceAndNothingElseIsLogged(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(422, "area-not-found", true))
	te.tick()
	if got := te.logged(); len(got) != 0 {
		t.Fatalf("a call without a stall logged %v", got)
	}
	te.amr.Answer(refused(400, "bad-request", false))
	te.clock.Set(after(5 * time.Second))
	te.tick()
	got := te.logged()
	if len(got) != 1 || got[0]["msg"] != "area restriction stalled" || got[0]["level"] != "WARN" || got[0]["area"] != "DECANT-ZONE" || got[0]["cause"] != "PRODUCER_REFUSED" {
		t.Fatalf("log = %v", got)
	}
	te.clock.Advance(time.Hour)
	te.tick()
	if len(te.logged()) != 1 {
		t.Fatalf("a stall already raised was logged again: %v", te.logged())
	}
}

func TestAnAreaNameFromAStoredRowCannotForgeALogLine(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	r, _, err := ar.Request("r-evil", "DECANT-ZONE", []string{decant}, ar.Binding{FleetID: "AMR1", AreaID: "fa-decant"}, "r", "u", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	st := r.State()
	st.Area = "DECANT-ZONE\nlevel=ERROR forged"
	if err := te.restrictions().Insert(ctx, st); err != nil {
		t.Fatal(err)
	}
	te.amr.Answer(refused(400, "bad-request", false))
	te.tick()
	got := te.logged()
	if len(got) != 1 || got[0]["area"] != "DECANT-ZONElevel=ERROR forged" {
		t.Fatalf("log = %v", got)
	}
}

func TestTheOrdersOfTheRestartAreReadInsideTheUnitOfWork(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	te.restrict("r-1", "PACK-ZONE")
	te.tick()
	te.lift("r-1")
	te.amr.Answer(closureNotFound())
	te.ordSpy.openInUnit, te.ordSpy.openOutside = 0, 0
	te.tick()
	if te.ordSpy.openInUnit != 1 || te.ordSpy.openOutside != 0 {
		t.Fatalf("Orders.Open: %d in the unit, %d outside", te.ordSpy.openInUnit, te.ordSpy.openOutside)
	}
}

func TestTheOrdersOfARestrictionThatIsNotLiftedAreNeverRead(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "PACK-ZONE")
	te.tick()
	te.lift("r-1")
	te.ordSpy.openInUnit, te.ordSpy.openOutside = 0, 0
	te.clock.Advance(10 * time.Second)
	te.tick() // the reopen is accepted: nothing is lifted yet
	te.clock.Advance(time.Hour)
	te.tick()
	if te.ordSpy.openInUnit+te.ordSpy.openOutside != 0 {
		t.Fatalf("the orders were read %d times without a lift", te.ordSpy.openInUnit+te.ordSpy.openOutside)
	}
}

func TestALiftThatCannotReadTheOrdersIsRolledBackAndTriedAgain(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "PACK-ZONE")
	te.tick()
	te.lift("r-1")
	te.amr.Answer(closureNotFound(), closureNotFound())
	te.ordSpy.failOpen = true
	n, err := te.svc.TickRestrictions(ctx)
	if n != 1 || !errors.Is(err, errBoom) {
		t.Fatalf("got %d %v", n, err)
	}
	st := te.state("r-1")
	if st.Status != ar.Lifting || st.Reopen.Count != 0 || len(te.lifts()) != 0 {
		t.Fatalf("the lift was recorded: %+v", st)
	}
	te.ordSpy.failOpen = false
	if n := te.tick(); n != 1 || te.state("r-1").Status != ar.Lifted || len(te.lifts()) != 1 {
		t.Fatalf("the next tick: %d calls, state %+v", n, te.state("r-1"))
	}
}
