package usecases_test

import (
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

var closeDeadline = 60 * time.Second // the default AREA_CLOSE_DEADLINE_SECONDS the tick env runs with

// A reopen the producer has no closure for ends a restriction whose close it never answered only once the deadline
// is past: until then a close that landed late may still be there and its reopen is answered 200.
func TestAClosureNotFoundOnALiftIsReopenedAtTheDeadlineAndNotBefore(t *testing.T) {
	for _, c := range []struct {
		name   string
		offset time.Duration
		lifted bool
	}{
		{"one microsecond before", -time.Microsecond, false},
		{"at the deadline", 0, true},
		{"one microsecond after", time.Microsecond, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			te := newTickEnv(t, tickOpts{})
			te.restrict("r-1", "DECANT-ZONE")
			te.restrict("r-pack", "PACK-ZONE")
			te.lift("r-1") // lifted at t0, before any close was sent
			te.clock.Set(after(10 * time.Second))
			te.lift("r-pack") // ten seconds later: its deadline is ten seconds later
			te.clock.Set(after(closeDeadline + c.offset))
			te.amr.Answer(closureNotFound(), closureNotFound())
			if n := te.tick(); n != 2 {
				t.Fatalf("calls = %d", n)
			}
			if first := te.state("r-1"); (first.Status == ar.Lifted) != c.lifted || (c.lifted && first.Reopen.AcceptedAt.IsZero()) {
				t.Fatalf("r-1 (lifted at the start) = %s, want lifted %v", first.Status, c.lifted)
			}
			if second := te.state("r-pack"); second.Status != ar.Lifting {
				t.Fatalf("r-pack (lifted ten seconds later) = %s, want LIFTING", second.Status)
			}
			if got := len(te.lifts()); (got == 1) != c.lifted || got > 1 {
				t.Fatalf("lift events = %d, want lifted %v", got, c.lifted)
			}
		})
	}
}

// The second restriction is ended at its own deadline, ten seconds after the first.
func TestAClosureNotFoundOnTheSecondLiftIsReopenedAtItsOwnDeadline(t *testing.T) {
	for _, c := range []struct {
		name   string
		offset time.Duration
		lifted bool
	}{
		{"one microsecond before", -time.Microsecond, false},
		{"at the deadline", 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			te := newTickEnv(t, tickOpts{})
			te.restrict("r-1", "DECANT-ZONE")
			te.restrict("r-pack", "PACK-ZONE")
			te.lift("r-1")
			te.clock.Set(after(10 * time.Second))
			te.lift("r-pack")
			te.clock.Set(after(closeDeadline))
			te.amr.Answer(closureNotFound(), closureNotFound())
			te.tick()
			if te.state("r-1").Status != ar.Lifted || te.state("r-pack").Status != ar.Lifting {
				t.Fatalf("at the first deadline: %s %s", te.state("r-1").Status, te.state("r-pack").Status)
			}
			te.clock.Set(after(10*time.Second + closeDeadline + c.offset))
			te.amr.Answer(closureNotFound())
			te.tick()
			if got := te.state("r-pack"); (got.Status == ar.Lifted) != c.lifted {
				t.Fatalf("r-pack = %s, want lifted %v", got.Status, c.lifted)
			}
			if c.lifted && !te.state("r-pack").LiftedAt.Equal(after(10*time.Second+closeDeadline)) {
				t.Fatalf("lifted at %v", te.state("r-pack").LiftedAt)
			}
		})
	}
}

// A close that only ever went unanswered counts as no answer: the deadline decides.
func TestAClosureNotFoundOnALiftAfterOnlyUnreachableClosesIsReopenedAtTheDeadline(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.amr.Answer(errUnreachable)
	te.tick()
	te.clock.Set(after(10 * time.Second))
	te.lift("r-1")
	te.amr.Answer(closureNotFound())
	te.clock.Set(after(10*time.Second + closeDeadline - time.Microsecond))
	te.tick()
	if got := te.state("r-1").Status; got != ar.Lifting {
		t.Fatalf("one microsecond before the deadline: %s", got)
	}
	te.clock.Set(after(10*time.Second + closeDeadline + 5*time.Second))
	te.amr.Answer(closureNotFound())
	te.tick()
	if got := te.state("r-1").Status; got != ar.Lifted {
		t.Fatalf("past the deadline: %s", got)
	}
}

// The close reached the producer but its answer was never recorded (Count 0): the restriction is not lifted without
// a call. The reopen goes out, the producer holds the closure and answers 200, and the fact ends it.
func TestAClosureTheProducerHoldsIsReopenedByTheCallEvenWhenItsAnswerWasNeverRecorded(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.store.FailNext("restrictions")
	if _, err := te.svc.TickRestrictions(ctx); err == nil {
		t.Fatal("the answer's write should have failed")
	}
	if st := te.state("r-1"); st.Close.Count != 0 {
		t.Fatalf("close count = %d, want the lost answer", st.Close.Count)
	}
	te.clock.Set(after(10 * time.Second))
	te.lift("r-1")
	te.clock.Set(after(10*time.Second + closeDeadline + time.Second)) // past the deadline: the 200 decides, not the clock
	if n := te.tick(); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	want := []memory.Call{closeCall("close-area-r-1-1", "r-1-1", "fa-decant"), {Op: "ReopenArea", Key: reopenKey, SubsystemID: "AMR1", ClosureID: "r-1-1"}}
	if got := te.areaCalls(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
	st := te.state("r-1")
	if st.Status != ar.Lifting || st.Reopen.AcceptedAt.IsZero() || len(te.lifts()) != 0 {
		t.Fatalf("a closure the producer reopened was lifted without its fact: %s %+v", st.Status, st.Reopen)
	}
}

// Before the deadline a restriction that never had a call is not lifted either: the 404 is retried at the base cadence.
func TestAClosureNotFoundBeforeTheDeadlineIsRetriedAtTheBaseCadence(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.lift("r-1")
	for i := 0; i < 11; i++ {
		te.amr.Answer(closureNotFound())
		te.tick()
		te.clock.Advance(5 * time.Second)
	}
	if got := te.state("r-1"); got.Status != ar.Lifting || got.Reopen.Count != 11 || len(te.lifts()) != 0 {
		t.Fatalf("state = %s, %d calls, %d lifts", got.Status, got.Reopen.Count, len(te.lifts()))
	}
}
