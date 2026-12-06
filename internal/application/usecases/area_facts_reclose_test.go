package usecases_test

import (
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func TestAReopenedAreaWhoseCloseWasAcceptedIsClosedAgainUnderANewClosureID(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick() // the producer accepts our own closure
	before := len(te.events.All())
	te.clock.Set(after(5 * time.Second))
	te.ok(te.reopened("ev-1", "fa-decant"))
	st := te.wantState("r-1", arearestriction.Requested, 2)
	sameValue(t, "EpisodeAt", st.EpisodeAt, after(5*time.Second))
	te.noEvents(before) // nothing was cleared, so nothing is revoked
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	sameValue(t, "calls", te.areaCalls(), []memory.Call{
		closeCall("close-area-r-1-1", "r-1-1", "fa-decant"), closeCall("close-area-r-1-2", "r-1-2", "fa-decant")})
}

func TestAReopenedAreaClosedByAnotherCallersClosureIsClosedAgainToo(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(refused(409, "area-already-closing", true)) // another origin's closure holds the area
	te.tick()
	te.ok(te.reopened("ev-1", "fa-decant"))
	te.wantState("r-1", arearestriction.Requested, 2)
	te.tick()
	sameValue(t, "calls", te.areaCalls(), []memory.Call{
		closeCall("close-area-r-1-1", "r-1-1", "fa-decant"), closeCall("close-area-r-1-2", "r-1-2", "fa-decant")})
}

func TestAReopenedFactWhoseCloseWasNeverAcceptedChangesNothing(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	before, state := len(te.events.All()), te.state("r-1")
	te.ok(te.reopened("ev-1", "fa-decant"))
	te.noEvents(before)
	state.Version = te.state("r-1").Version // saved again with the unit of work, nothing else
	sameValue(t, "state", te.state("r-1"), state)
}

func TestAReopenedAreaCanStallAgain(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	te.ok(te.stalledFact("ev-1", "fa-decant"))
	te.clock.Advance(time.Second)
	te.ok(te.reopened("ev-2", "fa-decant"))
	if st := te.state("r-1"); st.Stalled || st.StallCause != "" {
		t.Fatalf("the stall outlived the new episode: %+v", st)
	}
	te.clock.Advance(time.Second)
	te.ok(te.stalledFact("ev-3", "fa-decant"))
	if got := te.stalls(); len(got) != 2 || !got[1].At.Equal(after(2*time.Second)) {
		t.Fatalf("stalls %v", got)
	}
}

func TestTwoReopenedAreasAreEachGivenTheirOwnEpisode(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-decant", "DECANT-ZONE")
	te.restrict("r-pack", "PACK-ZONE")
	te.tick()
	te.ok(te.reopened("ev-1", "fa-decant"))
	te.wantState("r-decant", arearestriction.Requested, 2)
	te.wantState("r-pack", arearestriction.Requested, 1)
	te.tick()
	te.ok(te.reopened("ev-2", "fa-pack"))
	te.wantState("r-decant", arearestriction.Requested, 2)
	te.wantState("r-pack", arearestriction.Requested, 2)
}
