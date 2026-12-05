package usecases

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
	"github.com/IQVO/material-flow-control/internal/domain/routing"
)

// internalAreaFlow is a flow over a floor with one area (the forward handoff) restricted.
func internalAreaFlow(t *testing.T) (*flow, layout.Place, layout.Place, layout.Place) {
	t.Helper()
	t0 := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	l, err := layout.New(layout.Spec{
		SiteID: "WH1", Fleet: layout.Fleet{FleetID: "AMR1", LegsPerRobotHour: 30},
		Asrs: []layout.Asrs{{AsrsID: "ASRS1", LocationCode: "A-S", RetrievalsPerUnitHour: 60, Ports: []layout.Port{
			{PortID: "IN1", Kind: layout.PortInput, LocationCode: "A-IN1", HandoffPointID: "H-IN1"},
			{PortID: "OUT1", Kind: layout.PortOutput, LocationCode: "A-OUT1", HandoffPointID: "H-OUT1"}}}},
		Handoffs: []layout.Handoff{{LocationCode: "DEC", HandoffPointID: "H-DEC", Kind: layout.HandoffDecant},
			{LocationCode: "FWD", HandoffPointID: "H-FWD", Kind: layout.HandoffForward},
			{LocationCode: "PCK", HandoffPointID: "H-PCK", Kind: layout.HandoffPack}},
		ClarificationPoints: []layout.ClarificationPoint{{LocationCode: "CLR", HandoffPointID: "H-CLR"}},
		Areas:               []layout.Area{{Name: "FORWARD", LocationCodes: []string{"FWD"}, Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "fa-fwd"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	st := memory.NewStore()
	s, err := NewService(l, DefaultConfig(), Deps{UoW: memory.NewUnitOfWork(st), Lock: memory.FlowLock{}, Requests: memory.NewRequests(st),
		Orders: memory.NewOrders(st), Tracks: memory.NewTracks(st), Stations: memory.NewStations(st), Capacities: memory.NewCapacities(st),
		Units: memory.NewUnits(st), Commands: memory.NewCommands(st), Restrictions: memory.NewRestrictions(st), Inbox: memory.NewInbox(st),
		Sink: memory.NewEvents(st), Clock: memory.NewClock(t0), IDs: memory.NewIDs("u"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := arearestriction.Request("r-1", "FORWARD", []string{"FWD"}, arearestriction.Binding{FleetID: "AMR1", AreaID: "fa-fwd"}, "jam", "sup", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.NewRestrictions(st).Insert(context.Background(), r.State()); err != nil {
		t.Fatal(err)
	}
	place := func(ref string) layout.Place { p, _ := l.Resolve(ref); return p }
	return s.newFlow(context.Background()), place("DEC"), place("PCK"), place("FWD")
}

// A planned leg's non-zero end counts even when it is neither the source nor the destination (a route with a
// stop in between); today's routing plans none, so the check is pinned here on a hand-built plan.
func TestAPlannedLegsEndsAreCheckedBesidesTheSourceAndTheDestination(t *testing.T) {
	f, dec, pck, fwd := internalAreaFlow(t)
	via := func(from, to layout.Place) []routing.LegPlan {
		return []routing.LegPlan{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: from, To: to}}
	}
	cases := map[string][]routing.LegPlan{
		"a leg's From": via(fwd, layout.Place{}),
		"a leg's To":   via(layout.Place{}, fwd),
	}
	for name, plan := range cases {
		if area, code, err := f.areaRefusal(dec, pck, plan); err != nil || area != "FORWARD" || code != "FWD" {
			t.Errorf("%s: %q %q %v", name, area, code, err)
		}
	}
	if area, code, err := f.areaRefusal(dec, pck, via(layout.Place{}, layout.Place{})); err != nil || area != "" || code != "" {
		t.Errorf("zero ends are never members: %q %q %v", area, code, err)
	}
}
