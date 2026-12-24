package usecases_test

import (
	"errors"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/command"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

func detailOf(code, area string) string {
	return "the place " + code + " is in automation area " + area + ", which is restricted for entry"
}

// wantRefused asserts the exact refusal, the recorded REJECTED outcome and the one TransportRejected it published.
func wantRefused(t *testing.T, e *env, id, container, src, dst string, p tr.Purpose, detail string) {
	t.Helper()
	before := len(e.events.All())
	_, err := e.request(id, container, src, dst, p)
	var rej *usecases.RejectedError
	if !errors.As(err, &rej) || *rej != (usecases.RejectedError{RequestID: id, Reason: tr.ReasonDestinationUnreachable, Detail: detail}) {
		t.Fatalf("%s: err = %v, want DESTINATION_UNREACHABLE %q", id, err, detail)
	}
	v, verr := e.svc.Transport(ctx, id)
	if verr != nil || v.Status != usecases.ViewRejected || v.Reason != string(tr.ReasonDestinationUnreachable) || !v.RejectedAt.Equal(t0) {
		t.Fatalf("%s: record = %+v %v", id, v, verr)
	}
	got := e.events.All()[before:]
	want := tr.TransportRejected{RequestID: id, ContainerID: container, Source: src, Destination: dst, Purpose: p,
		Reason: tr.ReasonDestinationUnreachable, Detail: detail, At: t0}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("%s: events = %#v, want %#v", id, got, want)
	}
}

func TestARequestFromAPlaceOfARestrictedAreaIsRefused(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	wantRefused(t, e, "rq-1", "TOTE-1", decant, "ST1", tr.PurposeOutbound, detailOf(decant, "DECANT-ZONE"))
	if len(e.cmds.All()) != 0 {
		t.Fatal("a refused request queued a command")
	}
}

func TestARequestToAPlaceOfARestrictedAreaIsRefused(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	wantRefused(t, e, "rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound, detailOf(pack, "PACK-ZONE"))
	wantRefused(t, e, "rq-2", "TOTE-2", asrsLoc, pack, tr.PurposeReplenish, detailOf(pack, "PACK-ZONE"))
}

func TestTheSourceIsNamedBeforeTheDestination(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	e.restrict("r-2", "DECANT-ZONE")
	wantRefused(t, e, "rq-1", "TOTE-1", decant, pack, tr.PurposeOutbound, detailOf(decant, "DECANT-ZONE"))
	wantRefused(t, e, "rq-2", "TOTE-2", pack, decant, tr.PurposeOutbound, detailOf(pack, "PACK-ZONE"))
}

func TestAStationInARestrictedAreaIsRefusedByItsCanonicalCode(t *testing.T) {
	e := areaEnv(t, area("GTP", "fa-gtp", "WH1-GTP-ST1"))
	e.restrict("r-1", "GTP")
	wantRefused(t, e, "rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick, detailOf("ST1", "GTP"))
	wantRefused(t, e, "rq-2", "TOTE-2", asrsLoc, "WH1-GTP-ST1", tr.PurposePick, detailOf("ST1", "GTP"))
}

func TestARequestTouchingNoRestrictedAreaIsAccepted(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "DECANT-ZONE")
	if v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound); v.Status != usecases.ViewInProgress {
		t.Fatalf("view = %+v", v)
	}
}

func TestARequestIsAcceptedOnceTheRestrictionIsLiftedAndRefusedWhileItIsLifting(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	if _, err := e.svc.LiftRestriction(ctx, "r-1", "supervisor-1", nil); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, e, "rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound, detailOf(pack, "PACK-ZONE"))
	e.lifted("r-1")
	e.mustAccept("rq-2", "TOTE-2", "ST1", pack, tr.PurposeOutbound)
}

func TestARefusedRequestIsReplayedWithItsOutcomeAfterTheLift(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	wantRefused(t, e, "rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound, detailOf(pack, "PACK-ZONE"))
	e.lifted("r-1")
	before := len(e.events.All())
	_, err := e.request("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	var rej *usecases.RejectedError
	if !errors.As(err, &rej) || rej.Detail != detailOf(pack, "PACK-ZONE") || len(e.events.All()) != before {
		t.Fatalf("replay = %v, %d new events", err, len(e.events.All())-before)
	}
}

func TestTheAreaRefusalComesBeforeTheContainerChecks(t *testing.T) {
	e := decantAreaEnv(t)
	e.mustAccept("rq-1", "TOTE-1", "ST1", "WH1-FWD-FWD1", tr.PurposeOutbound) // TOTE-1 is now busy
	e.restrict("r-1", "PACK-ZONE")
	wantRefused(t, e, "rq-2", "TOTE-1", "ST1", pack, tr.PurposeOutbound, detailOf(pack, "PACK-ZONE"))
}

func TestAPickFromAnAsrsWhoseEveryOutputPortIsRestrictedIsRefusedNamingTheAsrs(t *testing.T) {
	e := areaEnv(t, area("AISLES", "fa-aisles", out1Loc, out2Loc))
	e.restrict("r-1", "AISLES")
	e.stored("TOTE-1")
	wantRefused(t, e, "rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick, detailOf(asrsLoc, "AISLES"))
}

func TestTheAsrsIsNamedByTheAreaOfItsFirstOutputPortAcrossTwoAreas(t *testing.T) {
	e := areaEnv(t, area("AISLE-1", "fa-1", out1Loc), area("AISLE-2", "fa-2", out2Loc))
	e.restrict("r-1", "AISLE-2")
	e.stored("TOTE-1")
	e.mustAccept("rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick) // OUT1 is free
	e.restrict("r-2", "AISLE-1")
	wantRefused(t, e, "rq-2", "TOTE-2", asrsLoc, "ST1", tr.PurposePick, detailOf(asrsLoc, "AISLE-1"))
}

func TestAPickIsAcceptedWhileOneOutputPortIsFree(t *testing.T) {
	e := areaEnv(t, area("AISLE-1", "fa-1", out1Loc))
	e.restrict("r-1", "AISLE-1")
	e.stored("TOTE-1")
	if v := e.mustAccept("rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick); v.Status != usecases.ViewInProgress {
		t.Fatalf("view = %+v", v)
	}
}

func TestARestrictedInputPortDoesNotRefuseAPickAndAPutawayIsNotRefusedForIt(t *testing.T) {
	e := areaEnv(t, area("INPUTS", "fa-in", in1Loc, in2Loc))
	e.restrict("r-1", "INPUTS")
	e.stored("TOTE-1")
	e.mustAccept("rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick)
	e.mustAccept("rq-2", "TOTE-2", decant, asrsLoc, tr.PurposePutaway)
}

func TestAnAreaOverTheAsrsLocationRefusesARequestToAndFromIt(t *testing.T) {
	e := areaEnv(t, area("RACK", "fa-rack", asrsLoc))
	e.restrict("r-1", "RACK")
	e.stored("TOTE-1")
	wantRefused(t, e, "rq-1", "TOTE-1", asrsLoc, "ST1", tr.PurposePick, detailOf(asrsLoc, "RACK"))
	wantRefused(t, e, "rq-2", "TOTE-2", decant, asrsLoc, tr.PurposePutaway, detailOf(asrsLoc, "RACK"))
}

// ---- restrictArea

func legRef(v usecases.TransportView) string { return v.OrderID + ".1.1" }

func cancelsOf(e *env, orderID string) []command.Command {
	var out []command.Command
	for _, c := range e.pending(command.CancelLeg) {
		if c.OrderID == orderID {
			out = append(out, c)
		}
	}
	return out
}

func TestARequestedLegIntoTheAreaIsAskedToCancelAndTheTransportEndsCancelled(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()
	e.restrict("r-1", "PACK-ZONE")
	cancels := cancelsOf(e, v.OrderID)
	if len(cancels) != 1 || cancels[0].LegRef != legRef(v) || cancels[0].Key != "cancel-"+legRef(v) || len(e.pending(command.CancelLeg)) != 1 {
		t.Fatalf("cancel commands = %+v", e.pending(command.CancelLeg))
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewCancelRequested {
		t.Fatalf("status = %s", got.Status)
	}
	e.dispatch()
	if c := e.amr.Calls(); c[len(c)-1].Op != "CancelLeg" || c[len(c)-1].Key != "cancel-"+legRef(v) {
		t.Fatalf("calls = %+v", c)
	}
	e.legFailed(legRef(v), "TOTE-1", "CANCELLED", false)
	got, _ := e.svc.Transport(ctx, "rq-1")
	failed, ok := e.last().(transportorder.TransportFailed)
	if got.Status != usecases.ViewFailed || got.Reason != string(transportorder.FailCancelled) || !ok || failed.Reason != transportorder.FailCancelled {
		t.Fatalf("view = %+v, last = %#v", got, e.last())
	}
}

func TestAnAssignedLegFromTheAreaIsAskedToCancel(t *testing.T) {
	e := decantAreaEnv(t)
	v := e.mustAccept("rq-1", "TOTE-1", decant, "ST1", tr.PurposeOutbound)
	e.dispatch()
	e.must(e.svc.OnLegAssigned(ctx, e.id(), typeAssigned, facts.LegAssigned{Reference: legRef(v), Robot: "EMU/R1", FleetID: "AMR1"}))
	e.restrict("r-1", "DECANT-ZONE")
	if c := cancelsOf(e, v.OrderID); len(c) != 1 || c[0].LegRef != legRef(v) {
		t.Fatalf("cancels = %+v", c)
	}
}

func TestAPendingLegIsLeftToTheDispatcherAndAPickedUpLegRunsOn(t *testing.T) {
	e := decantAreaEnv(t)
	pending := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	e.mustAccept("rq-2", "TOTE-2", "ST1", "WH1-FWD-FWD1", tr.PurposeOutbound)
	e.dispatch() // both legs REQUESTED; rq-1 is the one into the area
	picked := e.mustAccept("rq-3", "TOTE-3", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()
	e.pickedUp(legRef(picked), "TOTE-3", "ST1")
	later := e.mustAccept("rq-4", "TOTE-4", "ST1", pack, tr.PurposeOutbound) // PENDING: not dispatched
	e.restrict("r-1", "PACK-ZONE")
	asked := map[string]bool{}
	for _, c := range e.pending(command.CancelLeg) {
		asked[c.OrderID] = true
	}
	if len(asked) != 1 || !asked[pending.OrderID] {
		t.Fatalf("orders asked to cancel = %v, want only %s", asked, pending.OrderID)
	}
	for _, id := range []string{"rq-2", "rq-3", "rq-4"} {
		if o, _ := e.svc.OrderDetail(ctx, id); o.CancelRequested {
			t.Errorf("%s was asked to cancel", id)
		}
	}
	if o, _ := e.svc.OrderDetail(ctx, "rq-4"); o.Legs[0].Status != transportorder.LegPending || o.ID != later.OrderID {
		t.Fatalf("the pending leg changed: %+v", o.Legs[0])
	}
}

func TestOnlyTheRestrictedAreasLegsAreAskedWhenTwoAreasHoldLegs(t *testing.T) {
	e := decantAreaEnv(t)
	inDecant := e.mustAccept("rq-1", "TOTE-1", decant, "ST1", tr.PurposeOutbound)
	inPack := e.mustAccept("rq-2", "TOTE-2", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()
	e.restrict("r-1", "PACK-ZONE")
	if len(cancelsOf(e, inDecant.OrderID)) != 0 || len(cancelsOf(e, inPack.OrderID)) != 1 {
		t.Fatalf("cancels = %+v", e.pending(command.CancelLeg))
	}
	e.restrict("r-2", "DECANT-ZONE")
	if len(cancelsOf(e, inDecant.OrderID)) != 1 || len(cancelsOf(e, inPack.OrderID)) != 1 {
		t.Fatalf("cancels = %+v", e.pending(command.CancelLeg))
	}
}

func TestAnEndedOrderAndAnOrderAlreadyAskedAreNotAskedAgain(t *testing.T) {
	e := decantAreaEnv(t)
	asked := e.mustAccept("rq-1", "TOTE-1", "ST1", pack, tr.PurposeOutbound)
	ended := e.mustAccept("rq-2", "TOTE-2", "ST1", pack, tr.PurposeOutbound)
	e.dispatch()
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); err != nil {
		t.Fatal(err)
	}
	e.legFailed(legRef(ended), "TOTE-2", "CANCELLED", false)
	e.restrict("r-1", "PACK-ZONE")
	if c := e.pending(command.CancelLeg); len(c) != 1 || c[0].OrderID != asked.OrderID {
		t.Fatalf("cancels = %+v", c)
	}
}

func TestAnInternalClarificationOrderIsAskedToCancelToo(t *testing.T) {
	e := areaEnv(t, area("CLARIFY", "fa-clr", clrLoc))
	move := e.timedOutAtOut1()
	e.must(e.svc.OnLegFailed(ctx, e.id(), typeLegFailed, facts.LegFailed{LegID: "leg", FleetID: "AMR1", ContainerID: "TOTE-1", Reference: move, Reason: "DROP_FAILED"}))
	e.dispatch() // the internal order's MOVE to the clarification point is REQUESTED
	io := e.openInternal("TOTE-1")
	if io == nil {
		t.Fatal("no internal order")
	}
	e.restrict("r-1", "CLARIFY")
	c := cancelsOf(e, io.ID())
	if len(c) != 1 || !e.openInternal("TOTE-1").CancelRequested() {
		t.Fatalf("cancels = %+v", e.pending(command.CancelLeg))
	}
}

func TestARestrictionAsksNothingWhenNoOrderIsOpen(t *testing.T) {
	e := decantAreaEnv(t)
	e.restrict("r-1", "PACK-ZONE")
	if len(e.cmds.All()) != 0 {
		t.Fatalf("commands = %+v", e.cmds.All())
	}
	if st, _ := e.restrictions().Get(ctx, "r-1"); st.Status != arearestriction.Requested {
		t.Fatalf("state = %+v", st)
	}
}
