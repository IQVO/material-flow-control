package usecases_test

import (
	"errors"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// A leg that waits at a restricted area is never timed out because of it; a leg elsewhere is, as before.
func TestALegWithAnEndInARestrictedAreaIsNeverTimedOut(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-into", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.mustAccept("rq-from", "TOTE-2", decant, "ST1", tr.PurposeOutbound)
	e.mustAccept("rq-elsewhere", "TOTE-3", "ST1", "WH1-FWD-FWD1", tr.PurposeOutbound)
	e.dispatch()
	e.restrict("r-1", "PACK-ZONE")
	e.restrict("r-2", "DECANT-ZONE")
	e.clock.Advance(10 * 900 * time.Second)
	n, err := e.svc.Tick(ctx)
	if err != nil || n != 1 {
		t.Fatalf("Tick = %d %v, want only the leg elsewhere", n, err)
	}
	for id, want := range map[string]string{"rq-into": usecases.ViewCancelRequested, "rq-from": usecases.ViewCancelRequested, "rq-elsewhere": usecases.ViewFailed} {
		if got, _ := e.svc.Transport(ctx, id); got.Status != want {
			t.Errorf("%s = %+v, want %s", id, got, want)
		}
	}
}

func TestAPickedUpLegIntoARestrictedAreaIsNotTimedOutAndKeepsItsContainerOnTheRobot(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()
	e.pickedUp(legRef(v), "TOTE-1", "ST1")
	e.restrict("r-1", "PACK-ZONE")
	e.clock.Advance(5 * 900 * time.Second)
	if n, err := e.svc.Tick(ctx); n != 0 || err != nil {
		t.Fatalf("Tick = %d %v", n, err)
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewInProgress {
		t.Fatalf("transport = %+v", got)
	}
}

func TestTheTickReadsTheRestrictionsUnderTheLockOnlyForALegThatLooksStale(t *testing.T) {
	k := keyedService(t, nil)
	if err := k.request("rq-1", "TOTE-1", pack); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.DispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	k.spy.reset()
	if n, err := k.svc.Tick(ctx); n != 0 || err != nil || len(k.spy.inUnit)+len(k.spy.outside) != 0 {
		t.Fatalf("a fresh leg: Tick = %d %v, reads %v %v", n, err, k.spy.inUnit, k.spy.outside)
	}
	if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(900 * time.Second)
	k.spy.reset()
	if n, err := k.svc.Tick(ctx); n != 0 || err != nil {
		t.Fatalf("Tick = %d %v", n, err)
	}
	if len(k.spy.outside) != 0 || k.spy.inUnit["Open"] != 1 || len(k.spy.inUnit) != 1 {
		t.Fatalf("reads: outside %v, in the unit %v", k.spy.outside, k.spy.inUnit)
	}
}

func TestATickThatCannotReadTheRestrictionsTimesNothingOut(t *testing.T) {
	k := keyedService(t, nil)
	if err := k.request("rq-1", "TOTE-1", "WH1-FWD-FWD1"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.DispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	k.clock.Advance(900 * time.Second)
	k.spy.reset()
	k.spy.failOpenAt = 1
	if n, err := k.svc.Tick(ctx); n != 0 || !errors.Is(err, errBoom) {
		t.Fatalf("Tick = %d %v", n, err)
	}
	if got, _ := k.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewInProgress {
		t.Fatalf("transport = %+v", got)
	}
}
