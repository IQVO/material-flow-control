package usecases_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

const (
	typeAreaClosed   = "com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaClosed"
	typeAreaReverted = "com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaClosureReverted"
	typeAreaReopened = "com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaReopened"
	typeAreaStalled  = "com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaClearanceStalled"

	// the fact's own time: far from this context's clock, so a copy of it shows
	factAt = "2031-01-02T03:04:05Z"
)

// another caller's closure id, and the producer's own clock: neither may matter.
func factTime() time.Time { t, _ := time.Parse(time.RFC3339, factAt); return t }

func closedFact(areaID string) facts.TrafficAreaClosed {
	return facts.TrafficAreaClosed{FleetID: "AMR1", AreaID: areaID, ClosureID: "someone-elses-id", MapVersion: "v1",
		HandoffPointIDs: []string{"H1"}, At: factTime()}
}

func revertedFact(areaID string) facts.TrafficAreaClosureReverted {
	return facts.TrafficAreaClosureReverted{FleetID: "AMR1", AreaID: areaID, ClosureID: "someone-elses-id", MapVersion: "v1",
		RobotsInside: []string{"EMU/R1"}, At: factTime()}
}

func reopenedFact(areaID string) facts.TrafficAreaReopened {
	return facts.TrafficAreaReopened{FleetID: "AMR1", AreaID: areaID, ClosureID: "someone-elses-id", MapVersion: "v1", At: factTime()}
}

func stalledFact(areaID string) facts.TrafficAreaClearanceStalled {
	return facts.TrafficAreaClearanceStalled{FleetID: "AMR1", AreaID: areaID, ClosureID: "someone-elses-id", MapVersion: "v1",
		RobotsInside: []string{"EMU/R1"}, At: factTime()}
}

func (te *tickEnv) closed(id, areaID string) error {
	return te.svc.OnTrafficAreaClosed(ctx, id, typeAreaClosed, closedFact(areaID))
}

func (te *tickEnv) reverted(id, areaID string) error {
	return te.svc.OnTrafficAreaClosureReverted(ctx, id, typeAreaReverted, revertedFact(areaID))
}

func (te *tickEnv) reopened(id, areaID string) error {
	return te.svc.OnTrafficAreaReopened(ctx, id, typeAreaReopened, reopenedFact(areaID))
}

func (te *tickEnv) stalledFact(id, areaID string) error {
	return te.svc.OnTrafficAreaClearanceStalled(ctx, id, typeAreaStalled, stalledFact(areaID))
}

// ok fails the test when a fact answers an error.
func (te *tickEnv) ok(err error) {
	te.t.Helper()
	if err != nil {
		te.t.Fatalf("fact: %v", err)
	}
}

// eventsOf is every published event of type T, in order.
func eventsOf[T any](e *env) []T {
	var out []T
	for _, ev := range e.events.All() {
		if v, ok := ev.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

// seen reports whether the inbox already holds the event id (a redelivery would be a no-op).
func (te *tickEnv) seen(id string) bool {
	te.t.Helper()
	fresh, err := te.inbox().Claim(ctx, id, "inbox-check", after(0))
	if err != nil {
		te.t.Fatal(err)
	}
	return !fresh
}

// cleared drives a restriction of the area to CLEARED through the facts.
func (te *tickEnv) cleared(restrictionID, areaName, areaID string) {
	te.t.Helper()
	te.restrict(restrictionID, areaName)
	te.ok(te.closed("cl-"+restrictionID, areaID))
}

func (te *tickEnv) wantState(id string, status arearestriction.Status, episode int) arearestriction.State {
	te.t.Helper()
	st := te.state(id)
	if st.Status != status || st.CloseEpisode != episode {
		te.t.Fatalf("state of %s = %s episode %d, want %s episode %d (%+v)", id, st.Status, st.CloseEpisode, status, episode, st)
	}
	return st
}

func (te *tickEnv) noEvents(before int) {
	te.t.Helper()
	if got := len(te.events.All()); got != before {
		te.t.Fatalf("%d events published, want %d: %v", got, before, te.events.All()[before:])
	}
}

func sameValue(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got %+v\nwant %+v", what, got, want)
	}
}

func (te *tickEnv) inbox() *memory.Inbox { return memory.NewInbox(te.store) }
