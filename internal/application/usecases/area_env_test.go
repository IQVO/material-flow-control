package usecases_test

import (
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
)

const (
	fwd     = "WH1-FWD-FWD1"
	out2Loc = "WH1-AUTO-ASRS-ASRS1-02-00-OUT2"
	in2Loc  = "WH1-AUTO-ASRS-ASRS1-02-00-IN2"
)

// areaFloor is the example floor built here (never read from the example file) with the given automation areas.
func areaFloor(t *testing.T, areas ...layout.Area) *layout.Layout {
	t.Helper()
	l, err := layout.New(layout.Spec{
		SiteID: "WH1", Fleet: layout.Fleet{FleetID: "AMR1", LegsPerRobotHour: 30},
		Asrs: []layout.Asrs{{AsrsID: "ASRS1", LocationCode: asrsLoc, RetrievalsPerUnitHour: 60, Ports: []layout.Port{
			{PortID: "IN1", Kind: layout.PortInput, LocationCode: in1Loc, HandoffPointID: "ASRS1-IN1"},
			{PortID: "OUT1", Kind: layout.PortOutput, LocationCode: out1Loc, HandoffPointID: "ASRS1-OUT1"},
			{PortID: "IN2", Kind: layout.PortInput, LocationCode: in2Loc, HandoffPointID: "ASRS1-IN2"},
			{PortID: "OUT2", Kind: layout.PortOutput, LocationCode: out2Loc, HandoffPointID: "ASRS1-OUT2"},
		}}},
		Stations: []layout.Station{{StationID: "ST1", LocationCode: "WH1-GTP-ST1", HandoffPointID: "ST1", BufferLimit: 2}},
		Handoffs: []layout.Handoff{
			{LocationCode: decant, HandoffPointID: "ST2", Kind: layout.HandoffDecant},
			{LocationCode: pack, HandoffPointID: "PK1", Kind: layout.HandoffPack},
			{LocationCode: fwd, HandoffPointID: "FWD1", Kind: layout.HandoffForward},
		},
		ClarificationPoints: []layout.ClarificationPoint{{LocationCode: clrLoc, HandoffPointID: "CLR1"}},
		Areas:               areas,
	})
	if err != nil {
		t.Fatalf("areaFloor: %v", err)
	}
	return l
}

func area(name, fleetAreaID string, codes ...string) layout.Area {
	return layout.Area{Name: name, LocationCodes: codes, Amr: layout.AreaBinding{FleetID: "AMR1", AreaID: fleetAreaID}}
}

// areaEnv is an env over areaFloor.
func areaEnv(t *testing.T, areas ...layout.Area) *env {
	t.Helper()
	return newEnvWithLayout(t, areaFloor(t, areas...))
}

// restrictionRequest is a valid request for the area.
func restrictionRequest(id, areaName string) usecases.RestrictionRequest {
	return usecases.RestrictionRequest{ID: id, Area: areaName, Reason: "jam at the decant", RequestedBy: "supervisor-1"}
}

func (e *env) restrict(id, areaName string) usecases.RestrictionView {
	e.t.Helper()
	v, err := e.svc.RequestRestriction(ctx, restrictionRequest(id, areaName))
	if err != nil {
		e.t.Fatalf("restrict %s: %v", id, err)
	}
	return v
}

// lifted saves the restriction as LIFTED straight through the repository (the tick and the facts are later tasks).
func (e *env) lifted(id string) {
	e.t.Helper()
	repo := e.restrictions()
	st, err := repo.Get(ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	r := arearestriction.Rehydrate(st)
	if _, err := r.Lift("supervisor-1", nil, t0); err != nil {
		e.t.Fatal(err)
	}
	r.BoundReopened(t0)
	if err := repo.Save(ctx, r.State()); err != nil {
		e.t.Fatal(err)
	}
}

func tooLong(n int) string { return strings.Repeat("a", n) }

func (e *env) restrictions() *memory.Restrictions { return memory.NewRestrictions(e.store) }

// openRows counts the restrictions that are not LIFTED.
func (e *env) openRows() int {
	open, err := e.restrictions().Open(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return len(open)
}
