package usecases_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// saves is how many times a fact saved a restriction inside its unit of work since the spy was reset.
func (te *tickEnv) saves() int { return te.spy.inUnit["Save"] + te.spy.outside["Save"] }

// A fact that leaves the restriction as it was saves nothing: the row keeps its version and its time stamps.
func TestAFactThatChangesNothingSavesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(te *tickEnv)
		fact  func(te *tickEnv) error
	}{
		"reopened while no close was accepted": {func(te *tickEnv) {}, func(te *tickEnv) error { return te.reopened("ev-1", "fa-decant") }},
		"reverted while requested":             {func(te *tickEnv) {}, func(te *tickEnv) error { return te.reverted("ev-1", "fa-decant") }},
		"closed again while cleared":           {func(te *tickEnv) { te.ok(te.closed("ev-0", "fa-decant")) }, func(te *tickEnv) error { return te.closed("ev-1", "fa-decant") }},
		"stalled while cleared":                {func(te *tickEnv) { te.ok(te.closed("ev-0", "fa-decant")) }, func(te *tickEnv) error { return te.stalledFact("ev-1", "fa-decant") }},
		"closed while lifting":                 {func(te *tickEnv) { te.lift("r-1") }, func(te *tickEnv) error { return te.closed("ev-1", "fa-decant") }},
		"stalled again in the same period": {func(te *tickEnv) { te.ok(te.stalledFact("ev-0", "fa-decant")) },
			func(te *tickEnv) error { return te.stalledFact("ev-1", "fa-decant") }},
	} {
		te := newTickEnv(t, tickOpts{})
		te.restrict("r-1", "DECANT-ZONE")
		c.setup(te)
		before, events := te.state("r-1"), len(te.events.All())
		te.spy.reset()
		te.clock.Set(after(3 * time.Second))
		te.ok(c.fact(te))
		if n := te.saves(); n != 0 {
			t.Errorf("%s: saved %d times", name, n)
		}
		if got := te.state("r-1"); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: the row changed\n got %+v\nwant %+v", name, got, before)
		}
		te.noEvents(events)
		if !te.seen("ev-1") {
			t.Errorf("%s: the fact's inbox claim was not committed", name)
		}
	}
}

// The state is what decides, not the events: a reopening after an accepted close starts a new close episode and
// raises nothing, and it must be saved.
func TestAFactThatChangesTheStateAndRaisesNothingIsSaved(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.tick() // the producer accepts our own closure
	before, events := te.state("r-1"), len(te.events.All())
	te.spy.reset()
	te.clock.Set(after(5 * time.Second))
	te.ok(te.reopened("ev-1", "fa-decant"))
	if n := te.saves(); n != 1 {
		t.Fatalf("saved %d times, want once", n)
	}
	te.noEvents(events)
	if got := te.state("r-1"); got.CloseEpisode != before.CloseEpisode+1 || got.Version <= before.Version {
		t.Fatalf("the new episode was not saved: %+v, was %+v", got, before)
	}
}

// A fact that raises an event saves the state that raised it.
func TestAFactThatRaisesAnEventIsSaved(t *testing.T) {
	te := newTickEnv(t, tickOpts{})
	te.restrict("r-1", "DECANT-ZONE")
	te.spy.reset()
	te.ok(te.stalledFact("ev-1", "fa-decant"))
	if n := te.saves(); n != 1 || len(te.stalls()) != 1 || !te.state("r-1").Stalled {
		t.Fatalf("saves %d stalls %d state %+v", n, len(te.stalls()), te.state("r-1"))
	}
	te.spy.reset()
	te.ok(te.closed("ev-2", "fa-decant"))
	if n := te.saves(); n != 1 {
		t.Fatalf("a clearance saved %d times", n)
	}
	te.wantState("r-1", arearestriction.Cleared, 1)
}
