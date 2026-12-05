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
	"github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// internalService is a service over a small floor with one area (the forward handoff); no restriction is open.
func internalService(t *testing.T) (*Service, *memory.Store, time.Time) {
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
		Areas: []layout.Area{{Name: "FORWARD", LocationCodes: []string{"FWD"}, Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "fa-fwd"}},
			{Name: "OUTPUTS", LocationCodes: []string{"A-OUT1"}, Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: "fa-out"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	st := memory.NewStore()
	s, err := NewService(l, DefaultConfig(), Deps{UoW: memory.NewUnitOfWork(st), Lock: memory.FlowLock{}, Requests: memory.NewRequests(st),
		Orders: memory.NewOrders(st), Tracks: memory.NewTracks(st), Stations: memory.NewStations(st), Capacities: memory.NewCapacities(st),
		Units: memory.NewUnits(st), Commands: memory.NewCommands(st), Restrictions: memory.NewRestrictions(st), Inbox: memory.NewInbox(st),
		Sink: memory.NewEvents(st), Asrs: memory.NewAsrs(), Amr: memory.NewAmr(), Clock: memory.NewClock(t0), IDs: memory.NewIDs("u"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return s, st, t0
}

// internalAreaFlow is a flow over internalService with the forward area restricted.
func internalAreaFlow(t *testing.T) (*flow, layout.Place, layout.Place, layout.Place) {
	t.Helper()
	s, st, t0 := internalService(t)
	r, _, err := arearestriction.Request("r-1", "FORWARD", []string{"FWD"}, arearestriction.Binding{FleetID: "AMR1", AreaID: "fa-fwd"}, "jam", "sup", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.NewRestrictions(st).Insert(context.Background(), r.State()); err != nil {
		t.Fatal(err)
	}
	place := func(ref string) layout.Place { p, _ := s.l.Resolve(ref); return p }
	return s.newFlow(context.Background()), place("DEC"), place("PCK"), place("FWD")
}

func TestRestrictAreaCountsTheLegsItAsks(t *testing.T) {
	s, _, t0 := internalService(t)
	ctx := context.Background()
	request := func(id, src, dst string) {
		t.Helper()
		if _, err := s.RequestTransport(ctx, transportrequest.Request{ID: id, ContainerID: "TOTE-" + id, Source: src, Destination: dst,
			Purpose: transportrequest.PurposeOutbound, Priority: transportrequest.PriorityNormal, DueBy: t0.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	request("1", "DEC", "FWD")
	request("2", "FWD", "PCK")
	request("3", "PCK", "DEC")
	if _, err := s.DispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	request("4", "DEC", "FWD") // PENDING: the dispatcher holds it
	a, _ := s.l.Area("FORWARD")
	f := s.newFlow(ctx)
	n, err := f.restrictArea(a)
	if err != nil || n != 2 || len(f.cmds) != 2 {
		t.Fatalf("asked %d, %d commands, %v", n, len(f.cmds), err)
	}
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

func TestAHoldBlocksOnlyThePlacesOfARestrictedArea(t *testing.T) {
	f, dec, pck, fwd := internalAreaFlow(t)
	h, err := f.s.areaHold(context.Background())
	if err != nil || h == nil {
		t.Fatalf("hold = %v %v", h, err)
	}
	zero := layout.Place{}
	for name, c := range map[string]struct {
		from, to layout.Place
		want     bool
	}{
		"from in the area":    {fwd, pck, true},
		"to in the area":      {dec, fwd, true},
		"both in the area":    {fwd, fwd, true},
		"neither":             {dec, pck, false},
		"a zero from":         {zero, pck, false},
		"a zero to":           {dec, zero, false},
		"a zero from, to in":  {zero, fwd, true},
		"a zero to, from in":  {fwd, zero, true},
		"two zero places":     {zero, zero, false},
		"a zero from, to out": {zero, dec, false},
	} {
		if got := h.Blocks(c.from, c.to); got != c.want {
			t.Errorf("%s: Blocks = %v, want %v", name, got, c.want)
		}
	}
	var none *areaHold
	if none.Blocks(fwd, fwd) {
		t.Error("a nil hold blocks")
	}
}

func TestAHoldIsNilWithoutAnOpenRestrictionOrWhenTheLayoutNoLongerNamesTheArea(t *testing.T) {
	f, _, _, _ := internalAreaFlow(t)
	repo := f.s.d.Restrictions
	st, _ := repo.Get(context.Background(), "r-1")
	r := arearestriction.Rehydrate(st)
	if _, err := r.Lift("sup", nil, st.RequestedAt); err != nil {
		t.Fatal(err)
	}
	r.BoundReopened(st.RequestedAt)
	if err := repo.Save(context.Background(), r.State()); err != nil {
		t.Fatal(err)
	}
	if h, err := f.s.areaHold(context.Background()); h != nil || err != nil {
		t.Fatalf("lifted: %v %v", h, err)
	}
	gone, _, err := arearestriction.Request("r-2", "GONE", []string{"X"}, arearestriction.Binding{FleetID: "AMR1", AreaID: "fa-x"}, "jam", "sup", nil, st.RequestedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Insert(context.Background(), gone.State()); err != nil {
		t.Fatal(err)
	}
	if h, err := f.s.areaHold(context.Background()); h != nil || err != nil {
		t.Fatalf("an area the layout does not name: %v %v", h, err)
	}
}

func TestTheRestrictedAreasAreOnlyThoseOpen(t *testing.T) {
	f, _, _, _ := internalAreaFlow(t)
	got, err := f.restrictedAreas()
	if err != nil || len(got) != 1 || !got["FORWARD"] {
		t.Fatalf("restricted = %v %v", got, err)
	}
}

func TestTheRestrictionOfTheWorkingSetIsLoadedOnceAndThenKept(t *testing.T) {
	f, _, _, _ := internalAreaFlow(t)
	a, err := f.restriction("r-1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.restriction("r-1")
	if err != nil || a != b || f.restrictions["r-1"] != a {
		t.Fatalf("second load = %p %v, want %p kept", b, err, a)
	}
	if _, err := f.restriction("ghost"); err == nil || f.restrictions["ghost"] != nil {
		t.Fatalf("an unknown id: %v", err)
	}
}

// The source and the destination count even when no planned leg ends there.
func TestTheSourceAndTheDestinationAreCheckedEvenWhenThePlanDoesNotEndThere(t *testing.T) {
	f, dec, pck, fwd := internalAreaFlow(t)
	plan := []routing.LegPlan{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: dec, To: pck}}
	if area, code, err := f.areaRefusal(fwd, pck, plan); err != nil || area != "FORWARD" || code != "FWD" {
		t.Errorf("source: %q %q %v", area, code, err)
	}
	if area, code, err := f.areaRefusal(dec, fwd, plan); err != nil || area != "FORWARD" || code != "FWD" {
		t.Errorf("destination: %q %q %v", area, code, err)
	}
}

// Only a RETRIEVE depends on the output ports: a leg that merely starts at a place of the AS/RS does not.
func TestOnlyARetrieveIsRefusedForTheAsrsOutputPortsBeingRestricted(t *testing.T) {
	s, st, t0 := internalService(t)
	r, _, err := arearestriction.Request("r-out", "OUTPUTS", []string{"A-OUT1"}, arearestriction.Binding{FleetID: "AMR1", AreaID: "fa-out"}, "jam", "sup", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.NewRestrictions(st).Insert(context.Background(), r.State()); err != nil {
		t.Fatal(err)
	}
	f := s.newFlow(context.Background())
	place := func(ref string) layout.Place { p, _ := s.l.Resolve(ref); return p }
	in1, asrs, dec, pck := place("A-IN1"), place("A-S"), place("DEC"), place("PCK")
	move := []routing.LegPlan{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: in1, To: pck}}
	if area, code, err := f.areaRefusal(dec, pck, move); err != nil || area != "" || code != "" {
		t.Errorf("a move from an input port: %q %q %v", area, code, err)
	}
	retrieve := []routing.LegPlan{{Subsystem: routing.SubsystemAsrs, SubsystemID: "ASRS1", Kind: routing.KindRetrieve, From: asrs}}
	if area, code, err := f.areaRefusal(dec, pck, retrieve); err != nil || area != "OUTPUTS" || code != "A-S" {
		t.Errorf("a retrieve: %q %q %v", area, code, err)
	}
}
