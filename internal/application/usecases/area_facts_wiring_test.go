package usecases_test

import (
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

func TestAFactIsAppliedInsideOneUnitOfWorkAndSavedThere(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.spy.reset()
	te.ordSpy.openInUnit, te.ordSpy.openOutside = 0, 0
	te.ok(te.closed("ev-1", "fa-decant"))
	for _, op := range []string{"OpenByArea", "Save"} {
		if te.spy.inUnit[op] != 1 || te.spy.outside[op] != 0 {
			t.Fatalf("%s: %d in the unit, %d outside", op, te.spy.inUnit[op], te.spy.outside[op])
		}
	}
	if te.ordSpy.openInUnit+te.ordSpy.openOutside != 0 {
		t.Fatal("a fact that lifts nothing read the orders")
	}
}

func TestAFactThatCannotBeCommittedRollsBackItsInboxClaimAndAppliesWhenRedelivered(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.store.FailNext("events")
	if err := te.closed("ev-1", "fa-decant"); err == nil {
		t.Fatal("the failed write was not reported")
	}
	te.wantState("r-1", arearestriction.Requested, 1)
	if len(eventsOf[arearestriction.AreaClearedForEntry](te.env)) != 0 {
		t.Fatal("the failed unit left an event behind")
	}
	te.ok(te.closed("ev-1", "fa-decant")) // the SAME id works
	te.wantState("r-1", arearestriction.Cleared, 1)
	if len(eventsOf[arearestriction.AreaClearedForEntry](te.env)) != 1 {
		t.Fatal("the redelivery did not clear")
	}
}

func TestAFactWhoseRestrictionCannotBeReadIsAnErrorAndLeavesNoClaim(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.spy.failOpenByArea = true
	if err := te.closed("ev-1", "fa-decant"); err != errBoom {
		t.Fatalf("err = %v", err)
	}
	te.spy.failOpenByArea = false
	te.wantState("r-1", arearestriction.Requested, 1)
	te.ok(te.closed("ev-1", "fa-decant")) // the claim of the failed fact was not kept
	te.wantState("r-1", arearestriction.Cleared, 1)
}

func TestALiftThatCannotRestartTheClocksIsRolledBackWithTheFact(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.cleared("r-1", "DECANT-ZONE", "fa-decant")
	te.lift("r-1")
	te.ordSpy.failOpen = true
	if err := te.reopened("ev-1", "fa-decant"); err != errBoom {
		t.Fatalf("err = %v", err)
	}
	te.wantState("r-1", arearestriction.Lifting, 1)
	if len(te.lifts()) != 0 {
		t.Fatal("the lift was kept without the clocks")
	}
	te.ordSpy.failOpen = false
	te.ok(te.reopened("ev-1", "fa-decant"))
	te.wantState("r-1", arearestriction.Lifted, 1)
}

// restartEnv has three open legs: into the pack area, out of the decant area, and one touching neither; both
// areas are restricted and have waited twenty minutes.
func restartEnv(t *testing.T) (te *tickEnv, into, from, elsewhere string) {
	t.Helper()
	te = newTickEnv(t, tickOpts{})
	into = te.mustAccept("rq-into", "TOTE-1", "ST1", pack, tr.PurposeOutbound).OrderID
	from = te.mustAccept("rq-from", "TOTE-2", decant, "ST1", tr.PurposeOutbound).OrderID
	elsewhere = te.mustAccept("rq-else", "TOTE-3", "ST1", "WH1-FWD-FWD1", tr.PurposeOutbound).OrderID
	te.dispatch()
	te.restrict("r-pack", "PACK-ZONE")
	te.restrict("r-decant", "DECANT-ZONE")
	te.tick()
	te.clock.Set(after(20 * time.Minute))
	return te, into, from, elsewhere
}

func TestTheReopenedFactRestartsTheLegClocksOfTheLiftedAreaOnly(t *testing.T) {
	te, into, from, elsewhere := restartEnv(t)
	started := te.legClock(elsewhere)
	te.lift("r-decant")
	te.lift("r-pack")
	te.ok(te.reopened("ev-1", "fa-decant"))
	now := after(20 * time.Minute)
	sameValue(t, "the leg out of the lifted area", te.legClock(from), now)
	if got := te.legClock(into); got.Equal(now) {
		t.Fatal("a leg into the area still restricted had its clock restarted")
	}
	sameValue(t, "the leg elsewhere", te.legClock(elsewhere), started)
	te.clock.Set(after(21 * time.Minute))
	te.ok(te.reopened("ev-2", "fa-pack"))
	sameValue(t, "the leg into the second lifted area", te.legClock(into), after(21*time.Minute))
	sameValue(t, "the first restart is not repeated", te.legClock(from), now)
	sameValue(t, "the leg elsewhere, again", te.legClock(elsewhere), started)
}

func TestALegThatWaitedTheWholeRestrictionIsNotTimedOutByTheLift(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	from := te.mustAccept("rq-from", "TOTE-2", decant, "ST1", tr.PurposeOutbound).OrderID
	te.dispatch()
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.clock.Set(after(30 * time.Minute))
	te.lift("r-1")
	te.ok(te.reopened("ev-1", "fa-decant"))
	if n, err := te.svc.Tick(ctx); err != nil || n != 0 {
		t.Fatalf("tick %d %v: a leg that waited was timed out by the lift", n, err)
	}
	te.clock.Advance(899 * time.Second)
	if n, _ := te.svc.Tick(ctx); n != 0 {
		t.Fatalf("timed out before the restarted clock ran out: %d", n)
	}
	te.clock.Advance(time.Second)
	if n, _ := te.svc.Tick(ctx); n != 1 {
		t.Fatalf("the usual clock no longer applies after the lift: %d", n)
	}
	if o, _ := te.orders.Get(ctx, from); o.Status() != transportorder.StatusFailed {
		t.Fatalf("status = %s", o.Status())
	}
}

func TestAFactThatLiftsNothingGivesNoLegItsClockBack(t *testing.T) {
	te, into, from, elsewhere := restartEnv(t)
	clocks := []time.Time{te.legClock(into), te.legClock(from), te.legClock(elsewhere)}
	te.ordSpy.openInUnit, te.ordSpy.openOutside = 0, 0
	te.ok(te.reopened("ev-1", "fa-decant")) // REQUESTED, close accepted: a new episode, not a lift
	te.ok(te.closed("ev-2", "fa-decant"))
	te.ok(te.reopened("ev-3", "fa-decant")) // CLEARED: revoked, not lifted
	te.ok(te.reverted("ev-4", "fa-pack"))
	te.ok(te.stalledFact("ev-5", "fa-pack"))
	sameValue(t, "clocks", []time.Time{te.legClock(into), te.legClock(from), te.legClock(elsewhere)}, clocks)
	if te.ordSpy.openInUnit+te.ordSpy.openOutside != 0 {
		t.Fatal("the orders were read for a fact that lifted nothing")
	}
}

func TestAnAreaIsRequestedClearedAndLiftedThroughTheFactsAndRequestedAgain(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("ar-1", "DECANT-ZONE")
	te.tick()
	te.ok(te.closed("ev-1", "fa-decant"))
	te.wantState("ar-1", arearestriction.Cleared, 1)
	te.lift("ar-1")
	te.tick()
	te.ok(te.reopened("ev-2", "fa-decant"))
	te.wantState("ar-1", arearestriction.Lifted, 1)
	sameValue(t, "calls", te.areaCalls()[0].Key, "close-area-ar-1-1")
	if _, err := te.svc.RequestRestriction(ctx, restrictionRequest("ar-2", "DECANT-ZONE")); err != nil {
		t.Fatalf("a new request for the area: %v", err)
	}
	sameValue(t, "published", len(eventsOf[arearestriction.AreaRestrictionLifted](te.env)), 1)
}
