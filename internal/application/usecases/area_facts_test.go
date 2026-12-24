package usecases_test

import (
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func TestAClosedFactClearsTheRestrictionOfTheBoundAreaAtThisContextsClock(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.clock.Set(after(7 * time.Second))
	te.ok(te.closed("ev-1", "fa-decant")) // the closure id is another caller's
	st := te.wantState("r-1", arearestriction.Cleared, 1)
	sameValue(t, "ClearedAt", st.ClearedAt, after(7*time.Second))
	sameValue(t, "events", eventsOf[arearestriction.AreaClearedForEntry](te.env), []arearestriction.AreaClearedForEntry{
		{RestrictionID: "r-1", Area: "DECANT-ZONE", LocationCodes: []string{decant}, At: after(7 * time.Second)}})
	before := len(te.events.All())
	te.clock.Set(after(9 * time.Second))
	te.ok(te.closed("ev-1", "fa-decant")) // the same event id again
	te.noEvents(before)
	sameValue(t, "ClearedAt after the redelivery", te.state("r-1").ClearedAt, after(7*time.Second))
}

func TestAFactChangesOnlyTheRestrictionOfItsOwnArea(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-decant", "DECANT-ZONE")
	te.restrict("r-pack", "PACK-ZONE")
	te.ok(te.closed("ev-1", "fa-pack"))
	te.wantState("r-decant", arearestriction.Requested, 1)
	te.wantState("r-pack", arearestriction.Cleared, 1)
	te.ok(te.closed("ev-2", "fa-decant"))
	te.wantState("r-decant", arearestriction.Cleared, 1)
}

func TestAFactForAnUnboundAreaOrAnotherFleetIsSkippedAndItsIDIsKept(t *testing.T) {
	for name, fn := range map[string]func(te *tickEnv) error{
		"unknown area": func(te *tickEnv) error { return te.closed("ev-x", "NOPE") },
		"another fleet": func(te *tickEnv) error {
			f := closedFact("fa-decant")
			f.FleetID = "AMR2"
			return te.svc.OnTrafficAreaClosed(ctx, "ev-x", typeAreaClosed, f)
		},
	} {
		te := newTickEnv(t, tickOpts{})
		te.restrict("r-1", "DECANT-ZONE")
		te.spy.reset()
		before := len(te.events.All())
		te.ok(fn(te))
		te.wantState("r-1", arearestriction.Requested, 1)
		te.noEvents(before)
		if !te.seen("ev-x") {
			t.Fatalf("%s: the inbox does not hold the id, a redelivery would be read again", name)
		}
		if n := te.spy.inUnit["OpenByArea"] + te.spy.outside["OpenByArea"]; n != 0 {
			t.Fatalf("%s: the restrictions were read %d times for a fact of no known area", name, n)
		}
	}
}

func TestAFactForABoundAreaWithoutAnOpenRestrictionIsSkippedWithoutAnError(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.ok(te.closed("ev-none", "fa-decant"))
	if !te.seen("ev-none") || len(te.events.All()) != 0 {
		t.Fatalf("seen %v events %v", te.seen("ev-none"), te.events.All())
	}
	te.restrict("r-1", "DECANT-ZONE")
	te.lifted("r-1")
	before := len(te.events.All())
	te.ok(te.closed("ev-lifted", "fa-decant"))
	te.wantState("r-1", arearestriction.Lifted, 1)
	te.noEvents(before)
	if !te.seen("ev-lifted") {
		t.Fatal("the inbox does not hold the id of a fact for a lifted restriction")
	}
}

func TestARevertedFactRevokesTheClearanceUnderANewEpisode(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	before := len(te.events.All())
	te.ok(te.reverted("ev-0", "fa-decant")) // from REQUESTED: nothing
	te.wantState("r-1", arearestriction.Requested, 1)
	te.noEvents(before)
	te.ok(te.closed("ev-1", "fa-decant"))
	te.clock.Set(after(4 * time.Second))
	te.ok(te.reverted("ev-2", "fa-decant"))
	st := te.wantState("r-1", arearestriction.Requested, 2)
	sameValue(t, "EpisodeAt", st.EpisodeAt, after(4*time.Second))
	sameValue(t, "events", eventsOf[arearestriction.AreaEntryRevoked](te.env), []arearestriction.AreaEntryRevoked{
		{RestrictionID: "r-1", Area: "DECANT-ZONE", LocationCodes: []string{decant}, At: after(4 * time.Second)}})
}

func TestAReopenedFactLiftsALiftingRestrictionAndRevokesAClearedOne(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.cleared("r-lift", "DECANT-ZONE", "fa-decant")
	te.cleared("r-clear", "PACK-ZONE", "fa-pack")
	te.lift("r-lift")
	te.clock.Set(after(6 * time.Second))
	te.ok(te.reopened("ev-1", "fa-decant"))
	st := te.wantState("r-lift", arearestriction.Lifted, 1)
	sameValue(t, "LiftedAt", st.LiftedAt, after(6*time.Second))
	sameValue(t, "lifted events", eventsOf[arearestriction.AreaRestrictionLifted](te.env), []arearestriction.AreaRestrictionLifted{
		{RestrictionID: "r-lift", Area: "DECANT-ZONE", LiftedBy: "supervisor-1", LocationCodes: []string{decant}, At: after(6 * time.Second)}})
	te.ok(te.reopened("ev-2", "fa-pack"))
	te.wantState("r-clear", arearestriction.Requested, 2)
	sameValue(t, "revoked events", eventsOf[arearestriction.AreaEntryRevoked](te.env), []arearestriction.AreaEntryRevoked{
		{RestrictionID: "r-clear", Area: "PACK-ZONE", LocationCodes: []string{pack}, At: after(6 * time.Second)}})
	if got := len(eventsOf[arearestriction.AreaRestrictionLifted](te.env)); got != 1 {
		t.Fatalf("%d lifted events", got)
	}
}

func TestAClearanceStalledFactStallsARequestedRestrictionOncePerPeriod(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.restrict("r-2", "PACK-ZONE")
	te.clock.Set(after(3 * time.Second))
	te.ok(te.stalledFact("ev-1", "fa-decant"))
	st := te.state("r-1")
	if !st.Stalled || st.StallCause != arearestriction.CauseClearanceStalled || !st.StalledAt.Equal(after(3*time.Second)) {
		t.Fatalf("state %+v", st)
	}
	if te.state("r-2").Stalled {
		t.Fatal("the other area's restriction stalled")
	}
	sameValue(t, "events", te.stalls(), []arearestriction.AreaRestrictionStalled{
		{RestrictionID: "r-1", Area: "DECANT-ZONE", Cause: arearestriction.CauseClearanceStalled, LocationCodes: []string{decant}, At: after(3 * time.Second)}})
	te.clock.Advance(time.Second)
	te.ok(te.stalledFact("ev-2", "fa-decant")) // twice: nothing
	if len(te.stalls()) != 1 {
		t.Fatalf("stalls %v", te.stalls())
	}
}

func TestAClearedRestrictionIsNotStalledByAClearanceStalledFact(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.cleared("r-1", "DECANT-ZONE", "fa-decant")
	te.ok(te.stalledFact("ev-1", "fa-decant"))
	if te.state("r-1").Stalled || len(te.stalls()) != 0 {
		t.Fatal("a CLEARED restriction stalled")
	}
}

func TestAFactOfAnotherTypeNeverDoesWhatTheTypeDoes(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick() // the close is accepted
	te.lift("r-1")
	before := len(te.events.All())
	te.ok(te.reverted("ev-1", "fa-decant")) // a revert does not lift a LIFTING restriction
	te.ok(te.closed("ev-2", "fa-decant"))
	te.ok(te.stalledFact("ev-3", "fa-decant"))
	te.wantState("r-1", arearestriction.Lifting, 1)
	te.noEvents(before)
	te.restrict("r-2", "PACK-ZONE")
	te.tick()
	te.ok(te.reverted("ev-4", "fa-pack")) // nor does it close a REQUESTED restriction again
	te.wantState("r-2", arearestriction.Requested, 1)
}

func TestARedeliveredFactIsNeverAppliedASecondTimeWhateverItsType(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.ok(te.stalledFact("st-1", "fa-decant"))
	te.ok(te.closed("cl-1", "fa-decant"))
	te.ok(te.reverted("rv-1", "fa-decant"))
	te.wantState("r-1", arearestriction.Requested, 2)
	te.ok(te.stalledFact("st-1", "fa-decant")) // the stall id again, while REQUESTED and not stalled
	if te.state("r-1").Stalled {
		t.Fatal("a redelivered ClearanceStalled stalled it again")
	}
	te.ok(te.closed("cl-2", "fa-decant"))
	te.ok(te.reverted("rv-1", "fa-decant")) // the revert id again, while CLEARED
	te.wantState("r-1", arearestriction.Cleared, 2)
	te.ok(te.reopened("ro-1", "fa-decant"))
	te.wantState("r-1", arearestriction.Requested, 3)
	te.ok(te.closed("cl-3", "fa-decant"))
	te.ok(te.reopened("ro-1", "fa-decant")) // the reopen id again, while CLEARED
	te.wantState("r-1", arearestriction.Cleared, 3)
}
