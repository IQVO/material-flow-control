package usecases_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// A command of an order that ended finishes at once, whatever restriction covers its leg: it is not deferred.
func TestACommandOfAnEndedOrdersLegInARestrictedAreaFinishesInsteadOfWaiting(t *testing.T) {
	for name, dst := range map[string]string{"a leg into the area": pack, "a leg out of the area": "ST1"} {
		e := decantAreaEnv(t)
		src := "ST1"
		if dst == "ST1" {
			src = pack
		}
		v := e.mustAccept("rq-1", "TOTE-1", src, dst, tr.PurposeOutbound)
		e.restrict("r-1", "PACK-ZONE")
		o, err := e.orders.Get(ctx, v.OrderID)
		if err != nil {
			t.Fatal(err)
		}
		if err := o.Fail(transportorder.FailCancelled, "", src, t0); err != nil {
			t.Fatal(err)
		}
		if err := e.orders.Save(ctx, o); err != nil {
			t.Fatal(err)
		}
		e.dispatch()
		c := e.commandOf(v.OrderID, command.RequestLeg)
		if c.Status != command.StatusDone || c.LastError != "" || len(e.amr.Calls()) != 0 {
			t.Errorf("%s: command = %+v, calls = %v", name, c, opsOf(e.amr.Calls()))
		}
	}
}

// A restriction that commits while the call runs cancels a leg that LEAVES the area as well, with a second area
// already restricted.
func TestARestrictionCommittedWhileTheCallRanCancelsALegLeavingTheArea(t *testing.T) {
	var k *keyed
	k = keyedService(t, func(a *memory.Amr) ports.AmrClient {
		return raceAmr{Amr: a, restrict: func() {
			if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-2", "DECANT-ZONE")); err != nil {
				t.Error(err)
			}
		}}
	})
	if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.RequestTransport(ctx, tr.Request{ID: "rq-1", ContainerID: "TOTE-1", Source: decant, Destination: "WH1-FWD-FWD1",
		Purpose: tr.PurposeOutbound, Priority: tr.PriorityNormal, DueBy: t0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if n, err := k.svc.DispatchDue(ctx); n != 1 || err != nil {
		t.Fatalf("dispatched %d %v", n, err)
	}
	o, _ := k.svc.OrderDetail(ctx, "rq-1")
	cancels := pendingOf(k.cmds, command.CancelLeg)
	if o.Legs[0].Status != transportorder.LegRequested || !o.CancelRequested || len(cancels) != 1 || cancels[0].LegRef != o.Legs[0].Ref {
		t.Fatalf("leg = %+v cancel %v, cancel commands = %+v", o.Legs[0], o.CancelRequested, cancels)
	}
}

// A station's canonical code (ST1) is not its layout location code (WH1-GTP-ST1): the hold is built from the former.
func TestALegFromAStationInARestrictedAreaIsHeld(t *testing.T) {
	e := areaEnv(t, area("GTP", "fa-gtp", "WH1-GTP-ST1"))
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "GTP")
	e.dispatch()
	if c := e.commandOf(v.OrderID, command.RequestLeg); c.Status != command.StatusPending || c.LastError != heldReason || len(e.amr.Calls()) != 0 {
		t.Fatalf("command = %+v, calls = %v", c, opsOf(e.amr.Calls()))
	}
}

func TestTheRestrictionRequestReadsTheOpenOrdersInItsUnitOfWork(t *testing.T) {
	k := keyedService(t, nil)
	if err := k.request("rq-1", "TOTE-1", pack); err != nil {
		t.Fatal(err)
	}
	k.orders.openInUnit, k.orders.openOutside = 0, 0
	if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	if k.orders.openInUnit != 1 || k.orders.openOutside != 0 {
		t.Fatalf("Open of the orders: %d in the unit, %d outside", k.orders.openInUnit, k.orders.openOutside)
	}
	k.orders.openInUnit = 0
	if _, err := k.svc.PreviewRestriction(ctx, restrictionRequest("", "DECANT-ZONE")); err != nil {
		t.Fatal(err)
	}
	if k.orders.openInUnit != 0 || k.orders.openOutside != 1 {
		t.Fatalf("Open of the orders by a preview: %d in the unit, %d outside", k.orders.openInUnit, k.orders.openOutside)
	}
}

// The tick decides on the order as it is under the lock, not on the one it listed before: a leg that picked up
// between the two is not stale.
func TestTheTickJudgesTheOrderAsItIsUnderTheLockNotAsItWasListed(t *testing.T) {
	k := keyedService(t, nil)
	if err := k.request("rq-1", "TOTE-1", "WH1-FWD-FWD1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.DispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	o, _ := k.svc.OrderDetail(ctx, "rq-1")
	k.clock.Advance(900 * time.Second)
	k.orders.afterOpen = func() {
		err := k.svc.OnContainerPickedUp(ctx, "ev-1", typePicked, facts.ContainerPickedUp{LegID: "leg", FleetID: "AMR1", ContainerID: "TOTE-1",
			From: "ST1", Reference: o.Legs[0].Ref, Robot: "EMU/R1"})
		if err != nil {
			t.Error(err)
		}
	}
	if n, err := k.svc.Tick(ctx); n != 0 || err != nil {
		t.Fatalf("Tick = %d %v", n, err)
	}
	if got, _ := k.svc.OrderDetail(ctx, "rq-1"); got.Status != "IN_PROGRESS" || got.Legs[0].Status != transportorder.LegPickedUp ||
		!reflect.DeepEqual(pendingOf(k.cmds, command.CancelLeg), []command.Command(nil)) {
		t.Fatalf("order = %+v", got)
	}
	if got, _ := k.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewInProgress {
		t.Fatalf("transport = %+v", got)
	}
}

// The dispatcher polls often: with nothing due it reads nothing of the restrictions.
func TestAnEmptyBatchReadsNoRestrictions(t *testing.T) {
	k := keyedService(t, nil)
	k.spy.reset()
	if n, err := k.svc.DispatchDue(ctx); n != 0 || err != nil {
		t.Fatalf("DispatchDue = %d %v", n, err)
	}
	if len(k.spy.outside)+len(k.spy.inUnit) != 0 {
		t.Fatalf("reads: outside %v, in a unit %v", k.spy.outside, k.spy.inUnit)
	}
}
