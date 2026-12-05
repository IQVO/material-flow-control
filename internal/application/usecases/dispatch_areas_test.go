package usecases_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

const heldReason = "the leg's place is in a restricted automation area"

func (e *env) commandOf(orderID string, kind command.Kind) command.Command {
	e.t.Helper()
	for _, c := range e.cmds.All() {
		if c.OrderID == orderID && c.Kind == kind {
			return c
		}
	}
	e.t.Fatalf("no %s command of %s", kind, orderID)
	return command.Command{}
}

func (e *env) commandOfLeg(ref string) command.Command {
	e.t.Helper()
	for _, c := range e.cmds.All() {
		if c.LegRef == ref && c.Kind == command.RequestLeg {
			return c
		}
	}
	e.t.Fatalf("no REQUEST_LEG command of %s", ref)
	return command.Command{}
}

func opsOf(calls []memory.Call) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.Op)
	}
	return out
}

func TestAPendingLegIntoARestrictedAreaIsHeldWithoutACall(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	e.clock.Advance(100 * time.Second)
	if n := e.dispatch(); n != 1 {
		t.Fatalf("dispatched %d", n)
	}
	if calls := e.amr.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %+v", calls)
	}
	now := t0.Add(100 * time.Second)
	c := e.commandOf(v.OrderID, command.RequestLeg)
	if c.Status != command.StatusPending || c.Attempts != 0 || !c.NextAttemptAt.Equal(now.Add(5*time.Second)) ||
		!c.Deadline.Equal(now.Add(300*time.Second)) || c.LastError != heldReason {
		t.Fatalf("command = %+v", c)
	}
	if o, _ := e.svc.OrderDetail(ctx, "rq-1"); o.Legs[0].Status != transportorder.LegPending {
		t.Fatalf("leg = %+v", o.Legs[0])
	}
}

func TestALegFromARestrictedAreaIsHeld(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", decant, "ST1", tr.PurposeOutbound)
	e.restrict("r-1", "DECANT-ZONE")
	e.dispatch()
	if c := e.commandOf(v.OrderID, command.RequestLeg); len(e.amr.Calls()) != 0 || c.LastError != heldReason {
		t.Fatalf("calls %+v, command %+v", e.amr.Calls(), c)
	}
}

func TestAStoreIntoARestrictedAsrsIsHeldWithoutAJob(t *testing.T) {
	e := areaEnv(t, area("RACK", "fa-rack", asrsLoc))
	v := e.mustAccept("rq-1", "TOTE-1", decant, asrsLoc, tr.PurposePutaway)
	e.dispatch() // the MOVE to the input port
	e.completed(legRef(v), "TOTE-1", "ASRS1-IN1")
	e.restrict("r-1", "RACK")
	e.dispatch()
	for _, c := range e.asrs.Calls() {
		if c.Op == "CreateStorageJob" {
			t.Fatalf("a storage job was created: %+v", e.asrs.Calls())
		}
	}
	o, _ := e.svc.OrderDetail(ctx, "rq-1")
	store := e.commandOfLeg(o.Legs[1].Ref)
	if o.Legs[1].Status != transportorder.LegPending || store.Status != command.StatusPending || store.LastError != heldReason || store.Attempts != 0 {
		t.Fatalf("store leg %+v, command %+v", o.Legs[1], store)
	}
}

func TestAMoveIntoTheAsrsWhoseInputPortIsRestrictedIsHeldAndTheLegKeepsNoPort(t *testing.T) {
	e := areaEnv(t, area("INPUT-1", "fa-in1", in1Loc))
	e.asrs.SetRecommended("IN1", nil)
	v := e.mustAccept("rq-1", "TOTE-1", decant, asrsLoc, tr.PurposePutaway)
	e.restrict("r-1", "INPUT-1")
	e.dispatch()
	if len(e.amr.Calls()) != 0 {
		t.Fatalf("amr calls = %+v", e.amr.Calls())
	}
	o, _ := e.svc.OrderDetail(ctx, "rq-1")
	if !o.Legs[0].To.IsZero() || e.commandOf(v.OrderID, command.RequestLeg).LastError != heldReason {
		t.Fatalf("leg = %+v", o.Legs[0])
	}
	// The recommendation moves to the free port: the next attempt sends the move there.
	e.asrs.SetRecommended("IN2", nil)
	e.clock.Advance(5 * time.Second)
	e.dispatch()
	calls := e.amr.Calls()
	if len(calls) != 1 || calls[0].Leg.To != "ASRS1-IN2" {
		t.Fatalf("amr calls = %+v", calls)
	}
	if o, _ := e.svc.OrderDetail(ctx, "rq-1"); o.Legs[0].To.PortID != "IN2" || o.Legs[0].Status != transportorder.LegRequested {
		t.Fatalf("leg = %+v", o.Legs[0])
	}
}

func TestAPickPresentedAtARestrictedPortIsHeldAndAtTheFreePortIsSent(t *testing.T) {
	e := areaEnv(t, area("AISLE-1", "fa-1", out1Loc))
	e.restrict("r-1", "AISLE-1")
	e.stored("TOTE-1")
	e.stored("TOTE-2")
	a := e.mustAccept("rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick)
	b := e.mustAccept("rq-2", "TOTE-2", asrsLoc, "ST1", tr.PurposePick)
	e.dispatch() // both RETRIEVE jobs
	e.presented(legRef(a), "TOTE-1", "OUT1", "READ")
	e.presented(legRef(b), "TOTE-2", "OUT2", "READ")
	e.dispatch()
	calls := e.amr.Calls()
	if len(calls) != 1 || calls[0].Leg.From != "ASRS1-OUT2" || calls[0].Leg.ContainerID != "TOTE-2" {
		t.Fatalf("amr calls = %+v", calls)
	}
	o, _ := e.svc.OrderDetail(ctx, "rq-1")
	held := e.commandOfLeg(o.Legs[1].Ref)
	if o.Legs[1].Status != transportorder.LegPending || held.Status != command.StatusPending || held.LastError != heldReason || held.Attempts != 0 {
		t.Fatalf("rq-1 move %+v, command %+v", o.Legs[1], held)
	}
	if free, _ := e.svc.OrderDetail(ctx, "rq-2"); free.Legs[1].Status != transportorder.LegRequested || free.ID != b.OrderID {
		t.Fatalf("rq-2 move %+v", free.Legs[1])
	}
}

func TestACancelForALegIntoTheAreaAndAPickupConfirmationAreNeverHeld(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()
	e.restrict("r-1", "PACK-ZONE") // asks the REQUESTED leg to cancel
	e.dispatch()
	calls := e.amr.Calls()
	if len(calls) != 2 || calls[1].Op != "CancelLeg" || calls[1].Key != "cancel-"+legRef(v) {
		t.Fatalf("amr calls = %+v", calls)
	}
	if c := e.commandOf(v.OrderID, command.CancelLeg); c.Status != command.StatusDone {
		t.Fatalf("cancel command = %+v", c)
	}
}

func TestAPickupConfirmationIsSentFromARestrictedPort(t *testing.T) {
	e := areaEnv(t, area("AISLE-1", "fa-1", out1Loc))
	e.pickedUpAtOut1()
	e.restrict("r-1", "AISLE-1")
	e.dispatch()
	var confirmed bool
	for _, c := range e.asrs.Calls() {
		confirmed = confirmed || c.Op == "ConfirmPickup"
	}
	if !confirmed {
		t.Fatalf("asrs calls = %v", opsOf(e.asrs.Calls()))
	}
}

func TestALegElsewhereIsSentWhileAnotherAreaIsRestricted(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", "WH1-FWD-FWD1", tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	e.dispatch()
	if o, _ := e.svc.OrderDetail(ctx, "rq-1"); len(e.amr.Calls()) != 1 || o.Legs[0].Status != transportorder.LegRequested {
		t.Fatalf("calls %+v, leg %+v", e.amr.Calls(), o.Legs[0])
	}
}

func TestAHeldLegIsDueAgainAfterTheIntervalAndStaysHeldWithoutCountingAnAttempt(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	e.dispatch()
	if n := e.dispatch(); n != 0 {
		t.Fatalf("right after the deferral %d were due", n)
	}
	e.clock.Advance(4 * time.Second)
	if n := e.dispatch(); n != 0 {
		t.Fatalf("one second early %d were due", n)
	}
	e.clock.Advance(time.Second)
	if n := e.dispatch(); n != 1 {
		t.Fatalf("at the interval %d were due", n)
	}
	c := e.commandOf(v.OrderID, command.RequestLeg)
	if c.Attempts != 0 || c.Status != command.StatusPending || !c.NextAttemptAt.Equal(t0.Add(10*time.Second)) || len(e.amr.Calls()) != 0 {
		t.Fatalf("command = %+v, calls %+v", c, e.amr.Calls())
	}
}

func TestAHeldLegWhoseOriginalDeadlinePassedIsNotFailedWhileHeld(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	for range 5 { // 5 x 100 s: the original window (300 s) is long over
		e.clock.Advance(100 * time.Second)
		e.dispatch()
	}
	e.clock.Advance(10 * time.Second)
	e.dispatch()
	c := e.commandOf(v.OrderID, command.RequestLeg)
	if c.Status != command.StatusPending || !c.Deadline.After(e.clock.Now()) {
		t.Fatalf("command = %+v at %s", c, e.clock.Now())
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewInProgress {
		t.Fatalf("transport = %+v", got)
	}
}

func TestAHeldLegIsSentOnceTheRestrictionIsLifted(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	e.dispatch()
	e.clock.Advance(5 * time.Second)
	e.lifted("r-1")
	e.dispatch()
	calls := e.amr.Calls()
	if len(calls) != 1 || calls[0].Key != legRef(v) || calls[0].Leg.To != "PK1" {
		t.Fatalf("amr calls = %+v", calls)
	}
	if o, _ := e.svc.OrderDetail(ctx, "rq-1"); o.Legs[0].Status != transportorder.LegRequested {
		t.Fatalf("leg = %+v", o.Legs[0])
	}
}

func TestALegIsHeldWhileTheRestrictionIsLiftingToo(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	if _, err := e.svc.LiftRestriction(ctx, "r-1", "supervisor-1", nil); err != nil {
		t.Fatal(err)
	}
	e.dispatch()
	if len(e.amr.Calls()) != 0 {
		t.Fatalf("calls = %+v", e.amr.Calls())
	}
}

func TestEachBatchReadsTheOpenRestrictionsOnceOutsideAnyUnitOfWork(t *testing.T) {
	k := keyedService(t, nil)
	for i, c := range []string{"TOTE-1", "TOTE-2", "TOTE-3"} {
		if err := k.request("rq-"+string(rune('1'+i)), c, "WH1-FWD-FWD1"); err != nil {
			t.Fatal(err)
		}
	}
	k.spy.reset()
	if n, err := k.svc.DispatchDue(ctx); n != 3 || err != nil {
		t.Fatalf("dispatched %d %v", n, err)
	}
	if k.spy.outside["Open"] != 1 || len(k.spy.outside) != 1 {
		t.Fatalf("outside a unit: %v", k.spy.outside)
	}
	if k.spy.inUnit["Open"] != 3 || len(k.spy.inUnit) != 1 {
		t.Fatalf("in the units: %v (one re-check per accepted leg)", k.spy.inUnit)
	}
	if len(k.amr.Calls()) != 3 {
		t.Fatalf("calls = %+v", k.amr.Calls())
	}
}

// raceAmr restricts the destination area while the call is in flight, as another request would.
type raceAmr struct {
	*memory.Amr
	restrict func()
}

func (r raceAmr) RequestLeg(c context.Context, key, fleetID string, req subsystem.LegRequest) (subsystem.Accepted, error) {
	r.restrict()
	return r.Amr.RequestLeg(c, key, fleetID, req)
}

func TestARestrictionCommittedWhileTheCallRanCancelsTheAcceptedLeg(t *testing.T) {
	var k *keyed
	k = keyedService(t, func(a *memory.Amr) ports.AmrClient {
		return raceAmr{Amr: a, restrict: func() {
			if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
				t.Error(err)
			}
		}}
	})
	if err := k.request("rq-1", "TOTE-1", pack); err != nil {
		t.Fatal(err)
	}
	if err := k.request("rq-2", "TOTE-2", "WH1-FWD-FWD1"); err != nil {
		t.Fatal(err)
	}
	if n, err := k.svc.DispatchDue(ctx); n != 2 || err != nil {
		t.Fatalf("dispatched %d %v", n, err)
	}
	o, _ := k.svc.OrderDetail(ctx, "rq-1")
	if o.Legs[0].Status != transportorder.LegRequested || !o.CancelRequested {
		t.Fatalf("rq-1 = %+v cancel %v", o.Legs[0], o.CancelRequested)
	}
	cancels := pendingOf(k.cmds, command.CancelLeg)
	if len(cancels) != 1 || cancels[0].LegRef != o.Legs[0].Ref || cancels[0].OrderID != o.ID {
		t.Fatalf("cancel commands = %+v", cancels)
	}
	// The other leg runs elsewhere: nothing to cancel for it (the restriction names PACK-ZONE only).
	if other, _ := k.svc.OrderDetail(ctx, "rq-2"); other.CancelRequested {
		t.Fatal("a leg elsewhere was cancelled")
	}
}

func TestARestrictionThatDoesNotTouchTheLegCancelsNothingInTheRace(t *testing.T) {
	var k *keyed
	k = keyedService(t, func(a *memory.Amr) ports.AmrClient {
		return raceAmr{Amr: a, restrict: func() {
			if _, err := k.svc.RequestRestriction(ctx, restrictionRequest("r-1", "DECANT-ZONE")); err != nil {
				t.Error(err)
			}
		}}
	})
	if err := k.request("rq-1", "TOTE-1", pack); err != nil {
		t.Fatal(err)
	}
	if _, err := k.svc.DispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	if o, _ := k.svc.OrderDetail(ctx, "rq-1"); o.CancelRequested || len(pendingOf(k.cmds, command.CancelLeg)) != 0 {
		t.Fatalf("rq-1 = %+v", o)
	}
}

func pendingOf(c *memory.Commands, kind command.Kind) []command.Command {
	var out []command.Command
	for _, x := range c.All() {
		if x.Kind == kind && x.Status == command.StatusPending {
			out = append(out, x)
		}
	}
	return out
}

func TestARetrieveFromARestrictedAsrsIsHeldWithoutAJob(t *testing.T) {
	e := areaEnv(t, area("RACK", "fa-rack", asrsLoc))
	e.stored("TOTE-1")
	v := e.mustAccept("rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick)
	e.restrict("r-1", "RACK")
	e.dispatch()
	if len(e.asrs.Calls()) != 0 {
		t.Fatalf("asrs calls = %v", opsOf(e.asrs.Calls()))
	}
	if c := e.commandOf(v.OrderID, command.RequestLeg); c.Status != command.StatusPending || c.LastError != heldReason {
		t.Fatalf("command = %+v", c)
	}
}

func TestADispatchThatCannotReadTheRestrictionsMakesNoCall(t *testing.T) {
	k := keyedService(t, nil)
	if err := k.request("rq-1", "TOTE-1", "WH1-FWD-FWD1"); err != nil {
		t.Fatal(err)
	}
	k.spy.reset()
	k.spy.failOpenAt = 1
	if n, err := k.svc.DispatchDue(ctx); n != 0 || !errors.Is(err, errBoom) || len(k.amr.Calls()) != 0 {
		t.Fatalf("DispatchDue = %d %v, calls %+v", n, err, k.amr.Calls())
	}
}

func TestARestrictionReadThatFailsAfterTheCallRollsTheAcceptanceBack(t *testing.T) {
	k := keyedService(t, nil)
	if err := k.request("rq-1", "TOTE-1", "WH1-FWD-FWD1"); err != nil {
		t.Fatal(err)
	}
	k.spy.reset()
	k.spy.failOpenAt = 2 // the batch's read passes; the re-check under the lock fails
	if n, err := k.svc.DispatchDue(ctx); n != 0 || !errors.Is(err, errBoom) {
		t.Fatalf("DispatchDue = %d %v", n, err)
	}
	o, _ := k.svc.OrderDetail(ctx, "rq-1")
	pending := pendingOf(k.cmds, command.RequestLeg)
	if o.Legs[0].Status != transportorder.LegPending || len(pending) != 1 {
		t.Fatalf("leg %+v, pending commands %+v: the acceptance must not be half recorded", o.Legs[0], pending)
	}
	// The next batch repeats the call under the same key and records it.
	k.spy.failOpenAt = 0
	if _, err := k.svc.DispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	if calls := k.amr.Calls(); len(calls) != 2 || calls[0].Key != calls[1].Key {
		t.Fatalf("calls = %+v", calls)
	}
}
