package usecases_test

import (
	"errors"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	ct "github.com/IQVO/material-flow-control/internal/domain/containertrack"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// A restriction cancels a leg that leaves a FREE output port into the area although a WES cancellation of the same
// leg is refused (the container may not be left on an output port): the leg cannot enter the area, so the
// transport ends CANCELLED and the container stays AT_PORT on the output port until a new request moves it.
func TestARestrictionCancelsALegLeavingAFreeOutputPortAndTheContainerStaysOnThePort(t *testing.T) {
	e := areaEnv(t, area("FWD-ZONE", "fa-fwd", fwd))
	e.stored("TOTE-1")
	v := e.mustAccept("rq-1", "TOTE-1", asrsLoc, fwd, tr.PurposeReplenish)
	e.dispatch()
	e.presented(legRef(v), "TOTE-1", "OUT2", "READ")
	e.dispatch()
	before, _ := e.svc.OrderDetail(ctx, "rq-1")
	move := before.Legs[1]
	if _, _, err := e.svc.CancelTransport(ctx, "rq-1"); !errors.Is(err, usecases.ErrNotCancellable) {
		t.Fatalf("a WES cancellation of the leg from the output port = %v, want ErrNotCancellable", err)
	}
	e.restrict("r-1", "FWD-ZONE")
	if o, _ := e.svc.OrderDetail(ctx, "rq-1"); !o.CancelRequested || o.Legs[1].Status != transportorder.LegRequested {
		t.Fatalf("after the restriction: %+v", o)
	}
	e.dispatch()
	e.legFailed(move.Ref, "TOTE-1", "CANCELLED", false)
	o, _ := e.svc.OrderDetail(ctx, "rq-1")
	if o.Status != "FAILED" || o.Reason != "CANCELLED" || o.ContainerLocation != out2Loc || o.Legs[1].Status != transportorder.LegFailed {
		t.Fatalf("order = %+v", o)
	}
	if got, want := e.position("TOTE-1"), (ct.Position{Kind: ct.AtPort, Code: out2Loc}); got != want {
		t.Fatalf("container position = %+v, want %+v", got, want)
	}
	if got, _ := e.svc.Transport(ctx, "rq-1"); got.Status != usecases.ViewFailed || got.Reason != "CANCELLED" || got.ContainerLocation != out2Loc {
		t.Fatalf("transport = %+v", got)
	}
}
