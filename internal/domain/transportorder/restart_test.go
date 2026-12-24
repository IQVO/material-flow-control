package transportorder_test

import (
	"testing"
	"time"

	to "github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

func TestRestartClockRestartsOnlyTheCurrentLegOfAnOpenOrder(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	first, _ := o.Next(t0)
	must(t, o.Requested(first.Ref, "leg-1", t0))
	must(t, o.Assigned(first.Ref, "R1", t0.Add(time.Minute)))
	must(t, o.PickedUp(first.Ref, "R1", t0.Add(2*time.Minute)))
	must(t, o.Delivered(first.Ref, t0.Add(3*time.Minute)))
	second, _ := o.Next(t0.Add(4 * time.Minute))
	must(t, o.Requested(second.Ref, "job-1", t0.Add(5*time.Minute)))
	at := t0.Add(time.Hour)
	o.RestartClock(at)
	if got := legAt(t, o, second.Ref).UpdatedAt; !got.Equal(at) {
		t.Fatalf("current leg UpdatedAt = %v, want %v", got, at)
	}
	if got := legAt(t, o, first.Ref).UpdatedAt; !got.Equal(t0.Add(3 * time.Minute)) {
		t.Fatalf("the leg that ended had its clock touched: %v", got)
	}
	if o.CancelRequested() || o.Status() != to.StatusInProgress {
		t.Fatalf("the restart changed more than a clock: cancel=%v status=%s", o.CancelRequested(), o.Status())
	}
}

func TestRestartClockOfAPlannedLegBehindTheCurrentOneChangesNothingThere(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	first, _ := o.Next(t0)
	must(t, o.Requested(first.Ref, "leg-1", t0))
	before := o.Legs()
	o.RestartClock(t0.Add(time.Hour))
	after := o.Legs()
	if !after[1].UpdatedAt.Equal(before[1].UpdatedAt) {
		t.Fatalf("the planned leg behind the current one was touched: %v", after[1].UpdatedAt)
	}
}

func TestRestartClockOfAnEndedOrderChangesNothing(t *testing.T) {
	o := accept(t, tr.PurposePutaway, decant, asrs, putawayPlan())
	first, _ := o.Next(t0)
	must(t, o.Requested(first.Ref, "leg-1", t0))
	must(t, o.Fail(to.FailCancelled, "", "", t0.Add(time.Minute)))
	before := o.Legs()
	o.RestartClock(t0.Add(time.Hour))
	for i, l := range o.Legs() {
		if !l.UpdatedAt.Equal(before[i].UpdatedAt) {
			t.Fatalf("leg %d of an ended order was touched: %v", i, l.UpdatedAt)
		}
	}
}
