package usecases_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// heldAndCancelled is a decant-area floor with a restricted PACK-ZONE, a transport into it that the dispatcher
// held, and the WES cancellation of that transport.
func heldAndCancelled(t *testing.T) *env {
	t.Helper()
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	e.dispatch()
	v, outcome, err := e.svc.CancelTransport(ctx, "rq-1")
	if err != nil || outcome != usecases.CancelAsked || v.Status != usecases.ViewCancelRequested {
		t.Fatalf("CancelTransport = %+v %v %v", v, outcome, err)
	}
	return e
}

func commandStates(e *env, orderID string) map[command.Kind]command.Status {
	out := map[command.Kind]command.Status{}
	for _, c := range e.cmds.All() {
		if c.OrderID == orderID {
			out[c.Kind] = c.Status
		}
	}
	return out
}

func TestACancelOfATransportWhoseLegIsHeldEndsItCancelledWithoutACall(t *testing.T) {
	e := heldAndCancelled(t)
	before := len(e.events.All())
	e.dispatch()
	o, _ := e.svc.OrderDetail(ctx, "rq-1")
	if o.Status != "FAILED" || o.Reason != "CANCELLED" || o.ContainerLocation != "ST1" || len(o.Legs) != 1 || o.Legs[0].Status != transportorder.LegCancelled {
		t.Fatalf("order = %+v", o)
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" {
		t.Fatalf("transport = %+v", got)
	}
	if calls := e.amr.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %+v", calls)
	}
	if got, want := e.types()[before:], []string{"transportorder.TransportFailed"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("events after the cancel = %v, want %v", got, want)
	}
	if f, ok := e.events.All()[before].(transportorder.TransportFailed); !ok || f.Reason != transportorder.FailCancelled || f.OrderID != o.ID {
		t.Fatalf("event = %+v", e.events.All()[before])
	}
}

func TestTheCommandsOfACancelledHeldTransportFinishWithoutACall(t *testing.T) {
	e := heldAndCancelled(t)
	id := e.mustOrderID("rq-1")
	e.dispatch()
	want := map[command.Kind]command.Status{command.RequestLeg: command.StatusPending, command.CancelLeg: command.StatusDone}
	if got := commandStates(e, id); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	e.clock.Advance(5 * time.Second) // the held REQUEST_LEG is due again: the transport ended, so it finishes
	e.dispatch()
	want[command.RequestLeg] = command.StatusDone
	if got := commandStates(e, id); !reflect.DeepEqual(got, want) || len(e.amr.Calls()) != 0 {
		t.Fatalf("commands = %v, want %v, calls = %v", got, want, opsOf(e.amr.Calls()))
	}
}

func TestACancelledHeldTransportSendsNothingAfterTheLift(t *testing.T) {
	e := heldAndCancelled(t)
	e.dispatch()
	e.lifted("r-1")
	e.clock.Advance(10 * time.Second)
	e.dispatch()
	if calls := e.amr.Calls(); len(calls) != 0 {
		t.Fatalf("calls after the lift = %v", opsOf(calls))
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" {
		t.Fatalf("transport = %+v", got)
	}
	if n := len(e.pending(command.RequestLeg)) + len(e.pending(command.CancelLeg)); n != 0 {
		t.Fatalf("%d commands still pending", n)
	}
}

func TestOnlyTheCancelledOfTwoHeldTransportsEnds(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.mustAccept("rq-2", "TOTE-2", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	e.dispatch()
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil {
		t.Fatal(err)
	}
	e.dispatch()
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" {
		t.Fatalf("rq-1 = %+v", got)
	}
	other, _ := e.svc.OrderDetail(ctx, "rq-2")
	if other.Status != "IN_PROGRESS" || other.CancelRequested || other.Legs[0].Status != transportorder.LegPending {
		t.Fatalf("rq-2 = %+v", other)
	}
	if c := e.commandOf(other.ID, command.RequestLeg); c.Status != command.StatusPending || c.LastError != heldReason {
		t.Fatalf("rq-2 command = %+v", c)
	}
	e.lifted("r-1")
	e.clock.Advance(10 * time.Second)
	e.dispatch()
	if got := opsOf(e.amr.Calls()); !reflect.DeepEqual(got, []string{"RequestLeg"}) {
		t.Fatalf("calls = %v, want only the transport that was not cancelled", got)
	}
	if o, _ := e.svc.OrderDetail(ctx, "rq-2"); o.Legs[0].Status != transportorder.LegRequested {
		t.Fatalf("rq-2 = %+v", o)
	}
}

// A cancel that reaches the dispatcher first (its REQUEST_LEG still waiting for its next attempt) ends the
// transport too: no retry window of the CANCEL_LEG runs out for a leg that was never handed over.
func TestACancelLegOfALegNeverHandedOverEndsTheTransportWithoutRetries(t *testing.T) {
	e := heldAndCancelled(t)
	c := e.commandOf(e.mustOrderID("rq-1"), command.CancelLeg)
	e.clock.Advance(time.Second) // the REQUEST_LEG is deferred 5 s; the CANCEL_LEG is due
	if n := e.dispatch(); n != 1 {
		t.Fatalf("dispatched %d, want only %s", n, c.Kind)
	}
	if got := commandStates(e, c.OrderID); got[command.CancelLeg] != command.StatusDone || len(e.amr.Calls()) != 0 {
		t.Fatalf("commands = %v, calls = %v", got, opsOf(e.amr.Calls()))
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" {
		t.Fatalf("transport = %+v", got)
	}
}

func (e *env) mustOrderID(requestID string) string {
	e.t.Helper()
	o, err := e.svc.OrderDetail(ctx, requestID)
	if err != nil {
		e.t.Fatal(err)
	}
	return o.ID
}

func TestACancelOfAMoveHeldAtARestrictedInputPortEndsTheTransportWithoutACall(t *testing.T) {
	e := areaEnv(t, area("INPUT-1", "fa-in1", in1Loc))
	e.asrs.SetRecommended("IN1", nil)
	e.mustAccept("rq-1", "TOTE-1", decant, asrsLoc, tr.PurposePutaway)
	e.restrict("r-1", "INPUT-1")
	e.dispatch()
	if _, out, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil || out != usecases.CancelAsked {
		t.Fatalf("CancelTransport = %v %v", out, err)
	}
	e.dispatch()
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" || len(e.amr.Calls()) != 0 {
		t.Fatalf("transport = %+v, calls = %v", got, opsOf(e.amr.Calls()))
	}
}

func TestTheCancelOfAnUnsentMoveWaitsForItsRequestWhileNothingIsRestricted(t *testing.T) {
	e := decantAreaEnv(t)
	e.asrs.SetRecommended("IN1", nil)
	e.mustAccept("rq-1", "TOTE-1", decant, asrsLoc, tr.PurposePutaway)
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil {
		t.Fatal(err)
	}
	e.amr.Answer(fmt.Errorf("dial: %w", subsystem.ErrUnreachable)) // the request is not handed over: the cancel waits for it
	if n := e.dispatch(); n != 2 {
		t.Fatalf("dispatched %d", n)
	}
	if got := opsOf(e.asrs.Calls()); !reflect.DeepEqual(got, []string{"RecommendedInputPort"}) {
		t.Fatalf("asrs calls = %v, want the one of the request", got)
	}
	if c := e.commandOf(e.mustOrderID("rq-1"), command.CancelLeg); c.Status != command.StatusPending || c.Attempts != 1 {
		t.Fatalf("command = %+v", c)
	}
}

// The REQUEST_LEG goes first in Seq order: with the cancellation already asked it ends the transport itself.
func TestACancelAskedBeforeTheFirstDispatchOfAHeldLegEndsItAtTheRequest(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.restrict("r-1", "PACK-ZONE")
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil {
		t.Fatal(err)
	}
	if n := e.dispatch(); n != 2 {
		t.Fatalf("dispatched %d", n)
	}
	want := map[command.Kind]command.Status{command.RequestLeg: command.StatusDone, command.CancelLeg: command.StatusDone}
	if got := commandStates(e, e.mustOrderID("rq-1")); !reflect.DeepEqual(got, want) || len(e.amr.Calls()) != 0 {
		t.Fatalf("commands = %v, calls = %v", got, opsOf(e.amr.Calls()))
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" {
		t.Fatalf("transport = %+v", got)
	}
}

func TestACancelOfATransportLeavingTheRestrictedAreaEndsItWithoutACall(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", decant, "ST1", tr.PurposeOutbound)
	e.restrict("r-1", "DECANT-ZONE")
	e.dispatch()
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil {
		t.Fatal(err)
	}
	e.dispatch()
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" || len(e.amr.Calls()) != 0 {
		t.Fatalf("transport = %+v, calls = %v", got, opsOf(e.amr.Calls()))
	}
}

// A CANCEL_LEG whose leg never got a subsystem id and whose transport ended meanwhile is simply finished.
func TestACancelLegOfALegThatEndedWithoutBeingHandedOverIsFinished(t *testing.T) {
	e := newEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil {
		t.Fatal(err)
	}
	e.amr.Answer(&subsystem.Refusal{Status: 422, Code: "unknown-handoff-point"}) // refused for good: the transport fails
	if n := e.dispatch(); n != 2 {
		t.Fatalf("dispatched %d", n)
	}
	want := map[command.Kind]command.Status{command.RequestLeg: command.StatusFailed, command.CancelLeg: command.StatusDone}
	if got := commandStates(e, e.mustOrderID("rq-1")); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}
