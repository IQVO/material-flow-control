package routing_test

import (
	"errors"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/IQVO/material-flow-control/internal/domain/layout"
	"github.com/IQVO/material-flow-control/internal/domain/routing"
)

// TestPlanShapesEveryRouteProp: for any two places of the floor the route is the one ADR 0002 prescribes. Nothing
// moves between one place and itself; nothing is routed TO a port (the leg chooses its input port when dispatched);
// an AS/RS is never joined to another AS/RS; a route out of an AS/RS is a retrieve then a robot move, into an AS/RS a
// robot move then a store, between two robot places one move; every robot leg is run by the fleet and ends at places
// a robot can reach; a plan is never empty.
func TestPlanShapesEveryRouteProp(t *testing.T) {
	l := example(t)
	var places []layout.Place
	for _, ref := range []string{asrsCode, "WH1-AUTO-ASRS-ASRS1-01-00-IN1", "WH1-AUTO-ASRS-ASRS1-01-00-OUT1", "WH1-AUTO-ASRS-ASRS1-02-00-IN2", "ST1",
		"WH1-RCV-DEC1", "WH1-PCK-PK1", "WH1-CLR-CLR1"} {
		places = append(places, place(t, l, ref))
	}
	rapid.Check(t, func(t *rapid.T) {
		src, dst := rapid.SampledFrom(places).Draw(t, "src"), rapid.SampledFrom(places).Draw(t, "dst")
		legs, err := routing.Plan(l, src, dst)
		switch {
		case src.Code == dst.Code:
			wantErr(t, err, routing.ErrSamePlace, src, dst)
		case dst.Kind == layout.PlacePort, src.Kind == layout.PlaceAsrs && (dst.Kind == layout.PlaceAsrs || !dst.AMR()), src.Kind != layout.PlaceAsrs && !src.AMR(),
			dst.Kind == layout.PlaceAsrs && !src.AMR():
			wantErr(t, err, routing.ErrUnreachable, src, dst)
		default:
			if err != nil {
				t.Fatalf("Plan(%s, %s) = %v, want a route", src.Code, dst.Code, err)
			}
			checkRoute(t, l, legs, src, dst)
		}
		if err != nil && legs != nil {
			t.Fatalf("Plan(%s, %s) answered legs %+v with the error %v", src.Code, dst.Code, legs, err)
		}
	})
}

func wantErr(t *rapid.T, err, want error, src, dst layout.Place) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("Plan(%s -> %s) error = %v, want %v", src.Code, dst.Code, err, want)
	}
}

func checkRoute(t *rapid.T, l *layout.Layout, legs []routing.LegPlan, src, dst layout.Place) {
	t.Helper()
	var kinds []routing.LegKind
	for _, p := range legs {
		kinds = append(kinds, p.Kind)
		checkLeg(t, l, p, src, dst)
	}
	want := []routing.LegKind{routing.KindMove}
	switch {
	case src.Kind == layout.PlaceAsrs:
		want = []routing.LegKind{routing.KindRetrieve, routing.KindMove}
	case dst.Kind == layout.PlaceAsrs:
		want = []routing.LegKind{routing.KindMove, routing.KindStore}
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("Plan(%s -> %s) = %v, want %v", src.Code, dst.Code, kinds, want)
	}
	if legs[0].From != src || legs[len(legs)-1].To != dst {
		t.Fatalf("Plan(%s -> %s) does not start at the source and end at the destination: %+v", src.Code, dst.Code, legs)
	}
}

// checkLeg: a robot move is run by the fleet between robot places; a retrieve or store is the AS/RS's own.
func checkLeg(t *rapid.T, l *layout.Layout, p routing.LegPlan, src, dst layout.Place) {
	t.Helper()
	if p.Kind == routing.KindMove {
		if p.Subsystem != routing.SubsystemAmr || p.SubsystemID != l.Fleet().FleetID || (!p.From.IsZero() && !p.From.AMR()) || (!p.To.IsZero() && !p.To.AMR()) {
			t.Fatalf("move %+v is not a fleet leg between robot places (%s -> %s)", p, src.Code, dst.Code)
		}
		return
	}
	if p.Subsystem != routing.SubsystemAsrs || p.SubsystemID == "" {
		t.Fatalf("%s leg %+v is not an AS/RS leg (%s -> %s)", p.Kind, p, src.Code, dst.Code)
	}
}
