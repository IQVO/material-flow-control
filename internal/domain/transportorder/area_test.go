package transportorder_test

import (
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/domain/routing"
	to "github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// legAt reads one leg of the order.
func legAt(t *testing.T, o *to.Order, ref string) to.Leg {
	t.Helper()
	l, ok := o.LegByRef(ref)
	if !ok {
		t.Fatalf("leg %s not found", ref)
	}
	return l
}

func TestCancelForAreaAsksARequestedLegWithoutRestartingItsClock(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	leg, _ := o.Next(t0)
	must(t, o.Requested(leg.Ref, "leg-1", t0.Add(time.Minute)))
	asked, ok := o.CancelForArea(t0.Add(time.Hour))
	if !ok || asked.Ref != leg.Ref || asked.Status != to.LegRequested {
		t.Fatalf("got %+v %v", asked, ok)
	}
	if !o.CancelRequested() {
		t.Fatal("CancelRequested must be set")
	}
	if got := legAt(t, o, leg.Ref).UpdatedAt; !got.Equal(t0.Add(time.Minute)) {
		t.Fatalf("UpdatedAt %v: the leg-timeout clock was restarted", got)
	}
}

func TestCancelForAreaAsksAnAssignedLeg(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	leg, _ := o.Next(t0)
	must(t, o.Requested(leg.Ref, "leg-1", t0))
	must(t, o.Assigned(leg.Ref, "R1", t0.Add(time.Minute)))
	asked, ok := o.CancelForArea(t0.Add(time.Hour))
	if !ok || asked.Status != to.LegAssigned || !o.CancelRequested() {
		t.Fatalf("got %+v %v cancelRequested=%v", asked, ok, o.CancelRequested())
	}
	if got := legAt(t, o, leg.Ref).UpdatedAt; !got.Equal(t0.Add(time.Minute)) {
		t.Fatalf("UpdatedAt %v", got)
	}
}

func TestCancelForAreaLeavesAPendingLegToTheDispatcher(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	o.Next(t0)
	if leg, ok := o.CancelForArea(t0); ok || leg.Ref != "" || o.CancelRequested() {
		t.Fatalf("got %+v %v cancelRequested=%v", leg, ok, o.CancelRequested())
	}
}

func TestCancelForAreaLeavesAPlannedLegAlone(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	if leg, ok := o.CancelForArea(t0); ok || leg.Ref != "" || o.CancelRequested() {
		t.Fatalf("got %+v %v", leg, ok)
	}
}

func TestCancelForAreaLetsAPickedUpLegRunToCompletion(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	leg, _ := o.Next(t0)
	must(t, o.Requested(leg.Ref, "leg-1", t0))
	must(t, o.Assigned(leg.Ref, "R1", t0))
	must(t, o.PickedUp(leg.Ref, "R1", t0.Add(time.Minute)))
	if got, ok := o.CancelForArea(t0.Add(time.Hour)); ok || got.Ref != "" || o.CancelRequested() {
		t.Fatalf("got %+v %v cancelRequested=%v", got, ok, o.CancelRequested())
	}
}

func TestCancelForAreaOfAnEndedOrderAsksNothing(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	leg, _ := o.Next(t0)
	must(t, o.Requested(leg.Ref, "leg-1", t0))
	must(t, o.Fail(to.FailCancelled, "", "", t0.Add(time.Minute)))
	if got, ok := o.CancelForArea(t0.Add(time.Hour)); ok || got.Ref != "" || o.CancelRequested() {
		t.Fatalf("got %+v %v", got, ok)
	}
}

func TestCancelForAreaAsksOnlyOnce(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	leg, _ := o.Next(t0)
	must(t, o.Requested(leg.Ref, "leg-1", t0))
	if _, ok := o.CancelForArea(t0); !ok {
		t.Fatal("the first ask must report the leg")
	}
	if got, ok := o.CancelForArea(t0); ok || got.Ref != "" {
		t.Fatalf("a second ask reported %+v", got)
	}
}

func TestCancelForAreaIgnoresTheOutputPortRuleOfARegularCancellation(t *testing.T) {
	// A leg from an AS/RS output port: RequestCancel refuses it (the container would stay on the port), the area
	// cancellation does not (the container already stands inside the area).
	plan := []routing.LegPlan{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: out1, To: pack}}
	o := accept(t, tr.PurposePick, out1, pack, plan)
	leg, _ := o.Next(t0)
	must(t, o.Requested(leg.Ref, "leg-1", t0))
	if _, _, err := o.RequestCancel(t0); err == nil {
		t.Fatal("RequestCancel must refuse a leg from an output port")
	}
	if _, ok := o.CancelForArea(t0); !ok || !o.CancelRequested() {
		t.Fatal("CancelForArea must ask a leg from an output port")
	}
}
