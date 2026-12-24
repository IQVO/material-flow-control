package usecases_test

import (
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// revertToRequested takes the restriction to CLEARED and back to REQUESTED, as a fact of the area does.
func (te *tickEnv) revertToRequested(id string) {
	te.t.Helper()
	r := ar.Rehydrate(te.state(id))
	r.BoundClosed(te.clock.Now())
	r.BoundReverted(te.clock.Now())
	if err := te.restrictions().Save(ctx, r.State()); err != nil {
		te.t.Fatal(err)
	}
}

// A closure the producer saw reopened cannot be requested again under its id: every close episode names its own.
func TestEveryCloseEpisodeAsksForItsOwnClosureAndTheKeyFollowsTheEpisode(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.restrict("r-pack", "PACK-ZONE")
	te.tick()
	te.clock.Advance(time.Second)
	te.revertToRequested("r-1")
	te.tick()
	want := []memory.Call{
		closeCall("close-area-r-1-1", "r-1-1", "fa-decant"),
		closeCall("close-area-r-pack-1", "r-pack-1", "fa-pack"),
		closeCall("close-area-r-1-2", "r-1-2", "fa-decant"),
	}
	got := te.areaCalls()
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
}

// A retry inside one episode is the same request: same key, same closure id.
func TestARetriedCloseKeepsItsKeyAndItsClosureID(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.restrict("r-pack", "PACK-ZONE")
	te.amr.Answer(refused(422, "area-not-found", true), errUnreachable)
	te.tick()
	te.clock.Advance(5 * time.Second)
	te.tick()
	want := []memory.Call{
		closeCall("close-area-r-1-1", "r-1-1", "fa-decant"),
		closeCall("close-area-r-pack-1", "r-pack-1", "fa-pack"),
		closeCall("close-area-r-1-1", "r-1-1", "fa-decant"),
		closeCall("close-area-r-pack-1", "r-pack-1", "fa-pack"),
	}
	got := te.areaCalls()
	if len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
}

// Our own closure was reopened by someone else: the producer refuses its id for good, so the new episode must ask
// under another one; the double answers as the producer does.
func TestAnOwnClosureReopenedByAnotherCallerIsClosedAgainUnderANewClosureID(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick()
	if _, err := te.amr.ReopenArea(ctx, "someone-else", "AMR1", "r-1-1"); err != nil {
		t.Fatal(err)
	}
	te.clock.Advance(time.Second)
	te.revertToRequested("r-1")
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	st := te.state("r-1")
	if st.CloseEpisode != 2 || st.Close.LastOutcome != ar.AnswerAccepted || st.Close.RefusedForGood || st.Stalled || st.Close.AcceptedAt.IsZero() {
		t.Fatalf("the new episode was not accepted: %+v %+v", st, st.Close)
	}
	if got := te.areaCalls(); got[len(got)-1] != closeCall("close-area-r-1-2", "r-1-2", "fa-decant") {
		t.Fatalf("calls = %+v", got)
	}
}

// The reopen names the closure of the episode the producer accepted, not the first one.
func TestTheReopenNamesTheClosureOfTheEpisodeThatWasAccepted(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.restrict("r-pack", "PACK-ZONE")
	te.tick()
	te.clock.Advance(time.Second)
	te.revertToRequested("r-1")
	te.tick()
	te.lift("r-1")
	te.lift("r-pack")
	te.clock.Advance(time.Second)
	te.tick()
	got := te.areaCalls()
	reopen := func(key, closure string) memory.Call {
		return memory.Call{Op: "ReopenArea", Key: key, SubsystemID: "AMR1", ClosureID: closure}
	}
	if len(got) != 5 || got[3] != reopen("reopen-area-r-1", "r-1-2") || got[4] != reopen("reopen-area-r-pack", "r-pack-1") {
		t.Fatalf("calls = %+v", got)
	}
}
