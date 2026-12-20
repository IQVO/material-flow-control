package transportorder_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/IQVO/material-flow-control/internal/domain/layout"
	"github.com/IQVO/material-flow-control/internal/domain/routing"
	to "github.com/IQVO/material-flow-control/internal/domain/transportorder"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// The model keeps its own copy of every leg attempt (the Leg struct is only the data shape) and updates it from the
// specification of each command: ADR 0002 legs in order, decisions D13 (retry / re-plan), D15 (cancellation),
// rulings P4-R6 / P4-R7 and the area-restriction commands. It never reads the aggregate back; check() compares the
// whole snapshot and the raised events with the model after every step.

type mdlScenario struct {
	name    string
	purpose tr.Purpose
	src     layout.Place
	dst     layout.Place
	plan    func() []routing.LegPlan
}

var mdlScenarios = []mdlScenario{
	{"pick", tr.PurposePick, asrs, station, pickPlan},
	{"putaway", tr.PurposePutaway, decant, asrs, putawayPlan},
	{"replenish", tr.PurposeReplenish, asrs, pack, func() []routing.LegPlan {
		return []routing.LegPlan{{Subsystem: routing.SubsystemAsrs, SubsystemID: "ASRS1", Kind: routing.KindRetrieve, From: asrs},
			{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, To: pack}}
	}},
	{"move", tr.PurposeOutbound, decant, pack, func() []routing.LegPlan {
		return []routing.LegPlan{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: decant, To: pack}}
	}},
}

// mdlReplans are the re-plans a failed STORE may receive: none (refused), a store at once, the D13 detour.
var mdlReplans = [][]routing.LegPlan{nil,
	{{Subsystem: routing.SubsystemAsrs, SubsystemID: "ASRS1", Kind: routing.KindStore, To: asrs}},
	{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: in1, To: in2},
		{Subsystem: routing.SubsystemAsrs, SubsystemID: "ASRS1", Kind: routing.KindStore, To: asrs}}}

type orderHarness struct {
	o         *to.Order
	cov       *modelCoverage
	sc        mdlScenario
	internal  bool
	legs      []to.Leg
	status    to.Status
	reason    to.FailReason
	subReason string
	location  string
	asked     bool
	refused   bool
	retries   int
	replans   int
	replanned map[string]bool
	endedAt   time.Time
	tick      int
	events    []any // raised since the last check, as the model predicts them
}

func newOrderHarness(t *rapid.T, cov *modelCoverage) *orderHarness {
	// The two deep paths are drawn twice as often: the goods-to-person pick (retrieve, wait for a slot, move, arrive)
	// and the putaway (move, store, re-plan after a failed store).
	sc := mdlScenarios[rapid.SampledFrom([]int{0, 0, 1, 1, 2, 3}).Draw(t, "scenario")]
	h := &orderHarness{cov: cov, sc: sc, internal: rapid.Bool().Draw(t, "internal"), status: to.StatusInProgress,
		replanned: map[string]bool{}}
	// A transport order needs at least one leg: both constructors refuse an empty plan and build nothing.
	if o, err := to.Accept("to-1", req(sc.purpose, sc.src, sc.dst), sc.src, sc.dst, nil, t0); o != nil || !errors.Is(err, to.ErrNoLegs) {
		t.Fatalf("Accept with no legs = %v, %v", o, err)
	}
	if o, err := to.NewInternal("to-1", "TOTE-1", sc.src, sc.dst, []routing.LegPlan{}, t0); o != nil || !errors.Is(err, to.ErrNoLegs) {
		t.Fatalf("NewInternal with no legs = %v, %v", o, err)
	}
	var err error
	if h.internal {
		h.o, err = to.NewInternal("to-1", "TOTE-1", sc.src, sc.dst, sc.plan(), t0)
	} else {
		h.o, err = to.Accept("to-1", req(sc.purpose, sc.src, sc.dst), sc.src, sc.dst, sc.plan(), t0)
		h.events = append(h.events, to.TransportAccepted{OrderID: "to-1", RequestID: "rq-1", ContainerID: "TOTE-1", Source: sc.src.Code,
			Destination: sc.dst.Code, Purpose: sc.purpose, Priority: tr.PriorityNormal, DueBy: t0.Add(time.Hour), Legs: len(sc.plan()), At: t0})
	}
	if err != nil {
		t.Fatalf("building the order: %v", err)
	}
	h.appendPlan(sc.plan(), t0)
	return h
}

// appendPlan adds planned legs numbered after the highest seq so far, attempt 1.
func (h *orderHarness) appendPlan(plan []routing.LegPlan, at time.Time) {
	seq := 0
	for _, l := range h.legs {
		seq = max(seq, l.Seq)
	}
	for _, p := range plan {
		seq++
		h.legs = append(h.legs, to.Leg{Seq: seq, Attempt: 1, Ref: fmt.Sprintf("to-1.%d.1", seq), Subsystem: p.Subsystem,
			SubsystemID: p.SubsystemID, Kind: p.Kind, From: p.From, To: p.To, Status: to.LegPlanned, UpdatedAt: at})
	}
}

func (h *orderHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Minute) }
func (h *orderHarness) ended() bool   { return h.status != to.StatusInProgress }

func (h *orderHarness) idx(ref string) int {
	return slices.IndexFunc(h.legs, func(l to.Leg) bool { return l.Ref == ref })
}

func mdlEnded(s to.LegStatus) bool {
	return s == to.LegDone || s == to.LegFailed || s == to.LegCancelled
}

func mdlActive(s to.LegStatus) bool {
	return s == to.LegPending || s == to.LegRequested || s == to.LegAssigned || s == to.LegPickedUp
}

func mdlHeld(s to.LegStatus) bool { return mdlActive(s) || s == to.LegWaitingStation }

// current is the first leg that has not ended, -1 when none.
func (h *orderHarness) current() int {
	return slices.IndexFunc(h.legs, func(l to.Leg) bool { return !mdlEnded(l.Status) })
}

// currentLeg is the model's answer of Current(): the first leg that has not ended, the zero leg when none.
func (h *orderHarness) currentLeg() (to.Leg, bool) {
	if i := h.current(); i >= 0 {
		return h.legs[i], true
	}
	return to.Leg{}, false
}

// previousDone is the last DONE leg before index i (-1 when none).
func (h *orderHarness) previousDone(i int) int {
	prev := -1
	for j := range i {
		if h.legs[j].Status == to.LegDone {
			prev = j
		}
	}
	return prev
}

// replaced: a failed leg was replaced by a later attempt of its seq, or it is a STORE after a re-plan.
func (h *orderHarness) replaced(i int) bool {
	for _, later := range h.legs[i+1:] {
		if later.Seq == h.legs[i].Seq || (h.legs[i].Kind == routing.KindStore && h.replans > 0) {
			return true
		}
	}
	return false
}

// scan names what Next must do: "planned" (the leg at index i starts), "blocked" (leg i runs or failed unreplaced)
// or "complete".
func (h *orderHarness) scan() (string, int) {
	for i, l := range h.legs {
		switch {
		case l.Status == to.LegDone, l.Status == to.LegCancelled, l.Status == to.LegFailed && h.replaced(i):
		case l.Status == to.LegPlanned:
			return "planned", i
		default:
			return "blocked", i
		}
	}
	return "complete", -1
}

// inFlightErr is the model's refusal of a fact about ref ("" kind: any kind).
func (h *orderHarness) inFlightErr(ref string, kind routing.LegKind) error {
	i := h.idx(ref)
	switch {
	case i < 0:
		return to.ErrUnknownLeg
	case h.ended() || !mdlActive(h.legs[i].Status):
		return to.ErrNotInFlight
	case kind != "" && h.legs[i].Kind != kind:
		return to.ErrWrongLeg
	}
	return nil
}

func expectErr(t *rapid.T, what string, err, want error) {
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: error = %v, want %v", what, err, want)
	case want == nil && err != nil:
		t.Fatalf("%s: unexpected error %v", what, err)
	}
}

func (h *orderHarness) pickRef(t *rapid.T) string {
	refs := []string{"to-1.99.1"} // never a leg of this order
	for _, l := range h.legs {
		refs = append(refs, l.Ref)
	}
	// Two draws in three name the leg that is current (the one a fact would legitimately be about).
	if i := h.current(); i >= 0 && rapid.IntRange(0, 2).Draw(t, "focus") > 0 {
		return h.legs[i].Ref
	}
	return rapid.SampledFrom(refs).Draw(t, "ref")
}

// ---- commands; each do* takes explicit arguments so the advance action can drive the happy path ----

func (h *orderHarness) doNext(t *rapid.T) {
	at := h.at()
	twin := to.Restore(h.o.Snapshot()) // Restore(Snapshot()) behaves exactly like the original
	tl, ta := twin.Next(at)
	leg, act := h.o.Next(at)
	if ta != act || !reflect.DeepEqual(tl, leg) {
		t.Fatalf("a restored twin answered Next %v/%+v, the original %v/%+v", ta, tl, act, leg)
	}
	wantAct, wantLeg := to.ActionNone, to.Leg{}
	if !h.ended() {
		switch what, i := h.scan(); what {
		case "complete":
			wantAct = to.ActionComplete
		case "planned":
			wantAct, wantLeg = h.activate(i, at)
		}
	}
	if act != wantAct || !reflect.DeepEqual(leg, wantLeg) {
		t.Fatalf("Next = %q %+v, want %q %+v", act, leg, wantAct, wantLeg)
	}
}

// activate starts planned leg i: it begins where the previous DONE leg ended when its start is open; a MOVE into a
// station of a transport order waits for a slot.
func (h *orderHarness) activate(i int, at time.Time) (to.Action, to.Leg) {
	l := &h.legs[i]
	if p := h.previousDone(i); l.From.IsZero() && p >= 0 {
		l.From = h.legs[p].To
	}
	l.UpdatedAt = at
	act := to.ActionRequest
	l.Status = to.LegPending
	if l.Kind == routing.KindMove && l.To.Kind == layout.PlaceStation && !h.internal {
		act, l.Status = to.ActionAwaitStation, to.LegWaitingStation
	}
	return act, *l
}

func (h *orderHarness) doRequested(t *rapid.T, ref, sub string) {
	at := h.at()
	err := h.o.Requested(ref, sub, at)
	i := h.idx(ref)
	if i < 0 {
		expectErr(t, "Requested", err, to.ErrUnknownLeg)
		return
	}
	expectErr(t, "Requested", err, nil)
	l := &h.legs[i]
	if l.SubsystemRef == "" { // the first id wins
		l.SubsystemRef = sub
	}
	if l.Status == to.LegPending { // never moves a leg back: a fact may have arrived first
		l.Status, l.UpdatedAt = to.LegRequested, at
	}
}

func (h *orderHarness) doAssigned(t *rapid.T, ref, robot string) {
	at := h.at()
	want := h.inFlightErr(ref, routing.KindMove)
	expectErr(t, "Assigned("+ref+")", h.o.Assigned(ref, robot, at), want)
	if want != nil {
		return
	}
	l := &h.legs[h.idx(ref)]
	if l.Status == to.LegPending || l.Status == to.LegRequested {
		l.Status = to.LegAssigned
	}
	l.Robot, l.UpdatedAt = robot, at
}

func (h *orderHarness) doPickedUp(t *rapid.T, ref, robot string) {
	at := h.at()
	want := h.inFlightErr(ref, routing.KindMove)
	expectErr(t, "PickedUp("+ref+")", h.o.PickedUp(ref, robot, at), want)
	if want == nil {
		l := &h.legs[h.idx(ref)]
		l.Status, l.Robot, l.UpdatedAt = to.LegPickedUp, robot, at
	}
}

// doEnd runs a fact that ends a leg of one kind ("" = any) with status.
func (h *orderHarness) doEnd(t *rapid.T, what, ref string, kind routing.LegKind, status to.LegStatus, call func(string, time.Time) error) {
	at := h.at()
	want := h.inFlightErr(ref, kind)
	expectErr(t, what+"("+ref+")", call(ref, at), want)
	if want == nil {
		l := &h.legs[h.idx(ref)]
		l.Status, l.UpdatedAt, l.EndedAt = status, at, at
	}
}

func (h *orderHarness) doPresented(t *rapid.T, ref string) {
	at := h.at()
	want := h.inFlightErr(ref, routing.KindRetrieve)
	expectErr(t, "Presented("+ref+")", h.o.Presented(ref, out1, at), want)
	if want == nil { // the RETRIEVE ends at the output port it was presented at
		l := &h.legs[h.idx(ref)]
		l.Status, l.UpdatedAt, l.EndedAt, l.To = to.LegDone, at, at, out1
	}
}

func (h *orderHarness) doAdmitted(t *rapid.T) {
	at := h.at()
	leg, err := h.o.Admitted(at)
	i := slices.IndexFunc(h.legs, func(l to.Leg) bool { return l.Status == to.LegWaitingStation })
	if i < 0 {
		expectErr(t, "Admitted", err, to.ErrNotWaiting)
		if leg != (to.Leg{}) {
			t.Fatalf("a refused Admitted answered %+v", leg)
		}
		return
	}
	expectErr(t, "Admitted", err, nil)
	h.legs[i].Status, h.legs[i].UpdatedAt = to.LegPending, at
	if !reflect.DeepEqual(leg, h.legs[i]) {
		t.Fatalf("Admitted = %+v, want %+v", leg, h.legs[i])
	}
}

func (h *orderHarness) doRetry(t *rapid.T, ref string) {
	i := h.idx(ref)
	at := h.at()
	leg, err := h.o.RetryLeg(ref, at)
	switch {
	case i < 0:
		expectErr(t, "RetryLeg", err, to.ErrUnknownLeg)
	case h.ended() || h.legs[i].Status != to.LegFailed || h.legs[i].Kind != routing.KindMove || h.superseded(i):
		expectErr(t, "RetryLeg", err, to.ErrNotRetryable)
	default:
		expectErr(t, "RetryLeg", err, nil)
		next := h.legs[i]
		next.Attempt++
		next.Ref = fmt.Sprintf("to-1.%d.%d", next.Seq, next.Attempt)
		next.Status, next.SubsystemRef, next.Robot, next.UpdatedAt, next.EndedAt = to.LegPending, "", "", at, time.Time{}
		h.legs = slices.Insert(h.legs, i+1, next)
		h.retries++
		if !reflect.DeepEqual(leg, next) {
			t.Fatalf("RetryLeg = %+v, want %+v", leg, next)
		}
		return
	}
	if leg != (to.Leg{}) {
		t.Fatalf("a refused RetryLeg answered %+v", leg)
	}
}

// superseded: a failed attempt that was already retried (a later attempt of its Seq exists) or a failed
// STORE that was already re-planned (legs follow it once a re-plan happened) is not retried or re-planned
// again (PBT.md, observation 1, fixed).
func (h *orderHarness) superseded(i int) bool {
	l := h.legs[i]
	return slices.ContainsFunc(h.legs[i+1:], func(later to.Leg) bool {
		return later.Seq == l.Seq || l.Kind == routing.KindStore && h.replans > 0
	})
}

func (h *orderHarness) doReplan(t *rapid.T, ref string, plan []routing.LegPlan) {
	i := h.idx(ref)
	at := h.at()
	err := h.o.Replan(ref, plan, at)
	switch {
	case i < 0:
		expectErr(t, "Replan", err, to.ErrUnknownLeg)
	case h.ended() || h.legs[i].Status != to.LegFailed || h.legs[i].Kind != routing.KindStore || len(plan) == 0 || h.superseded(i):
		expectErr(t, "Replan", err, to.ErrNotRetryable)
	default:
		expectErr(t, "Replan", err, nil)
		h.appendPlan(plan, at)
		h.replans++
		h.replanned[ref] = true
	}
}

func (h *orderHarness) doComplete(t *rapid.T, queuePosition int) {
	at := h.at()
	err := h.o.Complete(queuePosition, at)
	switch what, _ := h.scan(); {
	case h.ended():
		expectErr(t, "Complete", err, to.ErrEnded)
	case what != "complete":
		expectErr(t, "Complete", err, to.ErrLegsRemaining)
	default:
		expectErr(t, "Complete", err, nil)
		h.status, h.endedAt = to.StatusCompleted, at
		if h.internal {
			return
		}
		if h.sc.dst.Kind == layout.PlaceStation {
			h.events = append(h.events, to.ContainerArrivedAtStation{OrderID: "to-1", RequestID: "rq-1", ContainerID: "TOTE-1",
				StationID: h.sc.dst.StationID, Purpose: h.sc.purpose, Priority: tr.PriorityNormal, DueBy: t0.Add(time.Hour),
				QueuePosition: queuePosition, At: at})
		}
		h.events = append(h.events, to.TransportCompleted{OrderID: "to-1", RequestID: "rq-1", ContainerID: "TOTE-1",
			Destination: h.sc.dst.Code, Purpose: h.sc.purpose, At: at})
	}
}

func (h *orderHarness) doFail(t *rapid.T, reason to.FailReason, subReason, location string) {
	at := h.at()
	err := h.o.Fail(reason, subReason, location, at)
	if h.ended() {
		expectErr(t, "Fail", err, to.ErrEnded)
		return
	}
	expectErr(t, "Fail", err, nil)
	for i := range h.legs {
		if !mdlEnded(h.legs[i].Status) { // every leg that has not ended is abandoned
			h.legs[i].Status, h.legs[i].EndedAt = to.LegCancelled, at
		}
	}
	h.status, h.reason, h.subReason, h.location, h.endedAt = to.StatusFailed, reason, subReason, location, at
	if !h.internal {
		h.events = append(h.events, to.TransportFailed{OrderID: "to-1", RequestID: "rq-1", ContainerID: "TOTE-1", Purpose: h.sc.purpose,
			Reason: reason, SubsystemReason: subReason, ContainerLocation: location, At: at})
	}
}

// predictCancel is decision D15 with ruling P4-R6, from the model alone.
func (h *orderHarness) predictCancel() (to.CancelDecision, to.Leg, error) {
	if h.ended() {
		return "", to.Leg{}, to.ErrEnded
	}
	i := h.current()
	cur, _ := h.currentLeg()
	switch {
	case h.asked:
		return to.CancelAlreadyAsked, cur, nil
	case cur.From.Kind == layout.PlacePort && cur.From.PortKind == layout.PortOutput: // the container stands on an output port
		return "", cur, to.ErrNotCancellable
	case cur.Status == to.LegPlanned || cur.Status == to.LegWaitingStation:
		if p := h.previousDone(i); p >= 0 && h.legs[p].Kind == routing.KindRetrieve {
			return "", cur, to.ErrNotCancellable
		}
		return to.CancelNow, cur, nil
	case cur.Status == to.LegPending || cur.Status == to.LegRequested || cur.Status == to.LegAssigned:
		return to.CancelAsk, cur, nil
	}
	return "", cur, to.ErrNotCancellable // on a robot, or no leg left
}

func (h *orderHarness) requestCancel(t *rapid.T) {
	wantDec, wantLeg, wantErr := h.predictCancel()
	dec, leg, err := h.o.RequestCancel(h.at())
	expectErr(t, "RequestCancel", err, wantErr)
	if dec != wantDec || !reflect.DeepEqual(leg, wantLeg) {
		t.Fatalf("RequestCancel = %q %+v, want %q %+v (legs %+v)", dec, leg, wantDec, wantLeg, h.legs)
	}
	if dec == to.CancelAsk {
		h.asked = true
	}
}

func (h *orderHarness) cancelRefused(*rapid.T) {
	h.o.CancelRefused(h.at())
	h.asked, h.refused = false, true
}

func (h *orderHarness) cancelForArea(t *rapid.T) {
	leg, ok := h.o.CancelForArea(h.at())
	cur, _ := h.currentLeg()
	want := !h.ended() && !h.asked && (cur.Status == to.LegRequested || cur.Status == to.LegAssigned)
	if ok != want || ok && !reflect.DeepEqual(leg, cur) || !ok && leg != (to.Leg{}) {
		t.Fatalf("CancelForArea = %+v %v, want %v for the current leg %+v (asked %v)", leg, ok, want, cur, h.asked)
	}
	if ok {
		h.asked = true
	}
}

func (h *orderHarness) restartClock(*rapid.T) {
	at := h.at()
	h.o.RestartClock(at)
	if i := h.current(); i >= 0 {
		h.legs[i].UpdatedAt = at
	}
}

// ---- drawn actions ----

func (h *orderHarness) requested(t *rapid.T) {
	h.doRequested(t, h.pickRef(t), rapid.SampledFrom([]string{"sub-1", "sub-2"}).Draw(t, "subsystemRef"))
}

func mdlRobot(t *rapid.T) string {
	return rapid.SampledFrom([]string{"EMU/R1", "EMU/R2"}).Draw(t, "robot")
}

func (h *orderHarness) assigned(t *rapid.T) { h.doAssigned(t, h.pickRef(t), mdlRobot(t)) }
func (h *orderHarness) pickedUp(t *rapid.T) { h.doPickedUp(t, h.pickRef(t), mdlRobot(t)) }
func (h *orderHarness) presented(t *rapid.T) {
	h.doPresented(t, h.pickRef(t))
}

func (h *orderHarness) delivered(t *rapid.T) {
	h.doEnd(t, "Delivered", h.pickRef(t), routing.KindMove, to.LegDone, h.o.Delivered)
}

func (h *orderHarness) stored(t *rapid.T) {
	h.doEnd(t, "Stored", h.pickRef(t), routing.KindStore, to.LegDone, h.o.Stored)
}

func (h *orderHarness) legFailed(t *rapid.T) {
	h.doEnd(t, "LegFailed", h.pickRef(t), "", to.LegFailed, h.o.LegFailed)
}

func (h *orderHarness) legFailedAs(t *rapid.T) {
	kinds := rapid.SliceOfNDistinct(rapid.SampledFrom([]routing.LegKind{routing.KindMove, routing.KindStore, routing.KindRetrieve}), 1, 2,
		func(k routing.LegKind) routing.LegKind { return k }).Draw(t, "kinds")
	ref := h.pickRef(t)
	if i := h.idx(ref); i >= 0 && !slices.Contains(kinds, h.legs[i].Kind) {
		// a known leg of another kind is refused whether or not it is in flight
		expectErr(t, "LegFailedAs("+ref+")", h.o.LegFailedAs(ref, h.at(), kinds...), to.ErrWrongLeg)
		return
	}
	h.doEnd(t, "LegFailedAs", ref, "", to.LegFailed, func(r string, at time.Time) error { return h.o.LegFailedAs(r, at, kinds...) })
}

func (h *orderHarness) resolveTo(t *rapid.T) {
	ref := h.pickRef(t)
	want := h.inFlightErr(ref, "")
	if i := h.idx(ref); want == nil && !h.legs[i].To.IsZero() {
		want = to.ErrNotInFlight // the end is already fixed
	}
	expectErr(t, "ResolveTo("+ref+")", h.o.ResolveTo(ref, in1), want)
	if want == nil {
		h.legs[h.idx(ref)].To = in1
	}
}

func (h *orderHarness) retry(t *rapid.T) { h.doRetry(t, h.pickRef(t)) }
func (h *orderHarness) replan(t *rapid.T) {
	h.doReplan(t, h.pickRef(t), rapid.SampledFrom(mdlReplans).Draw(t, "plan"))
}
func (h *orderHarness) complete(t *rapid.T) {
	h.doComplete(t, rapid.IntRange(0, 3).Draw(t, "queuePosition"))
}

func (h *orderHarness) fail(t *rapid.T) {
	h.doFail(t, rapid.SampledFrom([]to.FailReason{to.FailClarification, to.FailSubsystemFault, to.FailCancelled, to.FailTimeout}).Draw(t, "reason"),
		rapid.SampledFrom([]string{"", "jam"}).Draw(t, "subsystemReason"), rapid.SampledFrom([]string{"", "WH1-CLR-CLR1"}).Draw(t, "location"))
}

// advance runs the next happy-path command of the current leg (the real command, with every postcondition), so the
// explicit loop reaches the deep states (a completed pick at the station, a re-planned store) at the default checks;
// some of its steps on a leg in flight are the subsystem's failure, which the next advance retries or re-plans (D13).
func (h *orderHarness) advance(t *rapid.T) {
	if h.ended() {
		h.observe(t)
		return
	}
	what, i := h.scan()
	switch {
	case what == "complete":
		h.doComplete(t, 1)
	case what == "planned":
		h.doNext(t)
	case h.legs[i].Status == to.LegFailed:
		h.recover(t, h.legs[i])
	case h.injectFailure(t, h.legs[i]): // the subsystem gave up on the leg
	default:
		h.step(t, h.legs[i])
	}
}

// injectFailure fails a STORE in flight one step in two and a MOVE one in ten (both recover, D13), never a RETRIEVE.
func (h *orderHarness) injectFailure(t *rapid.T, l to.Leg) bool {
	odds := map[routing.LegKind]int{routing.KindStore: 2, routing.KindMove: 10}[l.Kind]
	if odds == 0 || !mdlActive(l.Status) || rapid.IntRange(1, odds).Draw(t, "subsystemFails") > 1 {
		return false
	}
	h.doEnd(t, "LegFailed", l.Ref, "", to.LegFailed, h.o.LegFailed)
	return true
}

// recover retries a failed MOVE, re-plans a failed STORE once, and fails the order otherwise.
func (h *orderHarness) recover(t *rapid.T, l to.Leg) {
	switch {
	case l.Kind == routing.KindMove && h.retries < 2:
		h.doRetry(t, l.Ref)
	case l.Kind == routing.KindStore && !h.replanned[l.Ref]:
		h.doReplan(t, l.Ref, mdlReplans[2])
	default:
		h.doFail(t, to.FailSubsystemFault, "jam", "")
	}
}

func (h *orderHarness) step(t *rapid.T, l to.Leg) {
	switch {
	case l.Status == to.LegWaitingStation:
		h.doAdmitted(t)
	case l.Status == to.LegPending:
		h.doRequested(t, l.Ref, "sub-1")
	case l.Kind == routing.KindRetrieve:
		h.doPresented(t, l.Ref)
	case l.Kind == routing.KindStore:
		h.doEnd(t, "Stored", l.Ref, routing.KindStore, to.LegDone, h.o.Stored)
	case l.Status == to.LegRequested:
		h.doAssigned(t, l.Ref, "EMU/R1")
	case l.Status == to.LegAssigned:
		h.doPickedUp(t, l.Ref, "EMU/R1")
	default:
		h.doEnd(t, "Delivered", l.Ref, routing.KindMove, to.LegDone, h.o.Delivered)
	}
}

// observe compares the reads with the model.
func (h *orderHarness) observe(t *rapid.T) {
	ref := h.pickRef(t)
	wantLeg, wantPrev, known, hasPrev := to.Leg{}, to.Leg{}, false, false
	if i := h.idx(ref); i >= 0 {
		wantLeg, known = h.legs[i], true
		if p := h.previousDone(i); p >= 0 {
			wantPrev, hasPrev = h.legs[p], true
		}
	}
	if l, ok := h.o.LegByRef(ref); ok != known || !reflect.DeepEqual(l, wantLeg) {
		t.Fatalf("LegByRef(%s) = %+v %v, model %+v %v", ref, l, ok, wantLeg, known)
	}
	if p, ok := h.o.Previous(ref); ok != hasPrev || !reflect.DeepEqual(p, wantPrev) {
		t.Fatalf("Previous(%s) = %+v %v, model %+v %v", ref, p, ok, wantPrev, hasPrev)
	}
	wantCur, wantOK := h.currentLeg()
	if cur, ok := h.o.Current(); ok != wantOK || !reflect.DeepEqual(cur, wantCur) {
		t.Fatalf("Current() = %+v %v, model %+v %v", cur, ok, wantCur, wantOK)
	}
}

func (h *orderHarness) want() to.Snapshot {
	s := to.Snapshot{ID: "to-1", ContainerID: "TOTE-1", Source: h.sc.src, Destination: h.sc.dst, Internal: h.internal,
		Legs: slices.Clone(h.legs), Status: h.status, Reason: h.reason, SubsystemReason: h.subReason, ContainerLocation: h.location,
		CancelRequested: h.asked, CancelRefused: h.refused, Retries: h.retries, Replans: h.replans, AcceptedAt: t0, EndedAt: h.endedAt,
		Priority: tr.PriorityUrgent}
	if !h.internal {
		s.RequestID, s.Purpose, s.Priority, s.DueBy = "rq-1", h.sc.purpose, tr.PriorityNormal, t0.Add(time.Hour)
	}
	return s
}

// check is the invariant action: the whole snapshot and the events equal the model's, the getters agree, the
// snapshot and Legs() are copies, Restore(Snapshot()) is the identity, and the order keeps its invariants.
func (h *orderHarness) check(t *rapid.T) {
	if got := h.o.PullEvents(); !reflect.DeepEqual(got, h.events) && (len(got) > 0 || len(h.events) > 0) {
		t.Fatalf("events = %#v, model %#v", got, h.events)
	}
	h.events = nil
	want := h.want()
	if s := h.o.Snapshot(); !reflect.DeepEqual(s, want) {
		t.Fatalf("snapshot =\n %+v\nmodel\n %+v", s, want)
	}
	h.checkGetters(t, want)
	h.checkCopies(t, want)
	h.checkSequential(t)
}

// mdlGetters is what the getters answer, compared as one value.
type mdlGetters struct {
	id, requestID, containerID string
	source, destination        layout.Place
	purpose                    tr.Purpose
	priority                   tr.Priority
	dueBy                      time.Time
	internal, ended, asked     bool
	status                     to.Status
	reason                     to.FailReason
	version                    int64
	retries, replans           int
}

func (h *orderHarness) checkGetters(t *rapid.T, w to.Snapshot) {
	o := h.o
	got := mdlGetters{o.ID(), o.RequestID(), o.ContainerID(), o.Source(), o.Destination(), o.Purpose(), o.Priority(), o.DueBy(),
		o.Internal(), o.Ended(), o.CancelRequested(), o.Status(), o.Reason(), o.Version(), o.Retries(), o.Replans()}
	want := mdlGetters{w.ID, w.RequestID, w.ContainerID, w.Source, w.Destination, w.Purpose, w.Priority, w.DueBy,
		w.Internal, h.ended(), w.CancelRequested, w.Status, w.Reason, 0, w.Retries, w.Replans}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("getters = %+v, model %+v", got, want)
	}
	for _, l := range o.Legs() {
		if l.Ended() != mdlEnded(l.Status) || l.InFlight() != mdlActive(l.Status) {
			t.Fatalf("leg %s (%s): Ended=%v InFlight=%v", l.Ref, l.Status, l.Ended(), l.InFlight())
		}
		if l.Ref != fmt.Sprintf("to-1.%d.%d", l.Seq, l.Attempt) {
			t.Fatalf("leg ref %s does not spell seq %d attempt %d", l.Ref, l.Seq, l.Attempt)
		}
	}
}

func (h *orderHarness) checkCopies(t *rapid.T, want to.Snapshot) {
	s := h.o.Snapshot()
	for i := range s.Legs {
		s.Legs[i].Status = "SCRIBBLED"
	}
	legs := h.o.Legs()
	legs[0].Status = "SCRIBBLED"
	if !reflect.DeepEqual(h.o.Snapshot(), want) {
		t.Fatalf("Snapshot() or Legs() aliases the order's legs")
	}
	if got := to.Restore(h.o.Snapshot()).Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Restore(Snapshot()) is not the identity")
	}
}

// checkSequential: a leg is held (waiting for a slot or with its subsystem) only when every leg before it ended,
// at most one leg is held (responsibility 2), refs are unique, and an ended order has no leg left to run.
func (h *orderHarness) checkSequential(t *rapid.T) {
	held, refs := 0, map[string]bool{}
	for i, l := range h.legs {
		if refs[l.Ref] {
			t.Fatalf("ref %s used twice", l.Ref)
		}
		refs[l.Ref] = true
		if !mdlHeld(l.Status) {
			continue
		}
		held++
		if j := slices.IndexFunc(h.legs[:i], func(p to.Leg) bool { return !mdlEnded(p.Status) }); j >= 0 {
			t.Fatalf("leg %s is %s while the earlier leg %s is %s", l.Ref, l.Status, h.legs[j].Ref, h.legs[j].Status)
		}
	}
	if held > 1 || h.ended() && h.current() >= 0 {
		t.Fatalf("%d legs held, status %s: %+v", held, h.status, h.legs)
	}
}

func (h *orderHarness) states() []string {
	out := []string{string(h.status)}
	if h.status == to.StatusCompleted && h.sc.dst.Kind == layout.PlaceStation && !h.internal {
		out = append(out, "arrivedAtStation")
	}
	for _, l := range h.legs {
		out = append(out, "leg:"+string(l.Status))
	}
	if h.retries > 0 {
		out = append(out, "retried")
	}
	if h.replans > 0 {
		out = append(out, "replanned")
	}
	if h.asked {
		out = append(out, "cancelAsked")
	}
	if h.refused {
		out = append(out, "cancelRefused")
	}
	return out
}

// mdlMenu weights the explicit loop: advance makes the happy path likely, every other command (most of them
// illegal in most states) still runs often.
var mdlMenu = []string{"advance", "advance", "advance", "advance", "advance", "advance", "advance", "advance",
	"advance", "advance", "advance", "advance", "advance", "advance", "advance", "advance",
	"advance", "advance", "advance", "advance", "advance", "advance", "advance", "advance",
	"next", "requested", "assigned", "pickedUp", "delivered", "stored", "presented", "legFailed", "legFailedAs", "resolveTo",
	"admitted", "retry", "replan", "complete", "fail", "requestCancel", "cancelRefused", "cancelForArea", "restartClock", "observe"}

func (h *orderHarness) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){"advance": h.advance, "next": h.doNext, "requested": h.requested, "assigned": h.assigned,
		"pickedUp": h.pickedUp, "delivered": h.delivered, "stored": h.stored, "presented": h.presented, "legFailed": h.legFailed,
		"legFailedAs": h.legFailedAs, "resolveTo": h.resolveTo, "admitted": h.doAdmitted, "retry": h.retry, "replan": h.replan,
		"complete": h.complete, "fail": h.fail, "requestCancel": h.requestCancel, "cancelRefused": h.cancelRefused,
		"cancelForArea": h.cancelForArea, "restartClock": h.restartClock, "observe": h.observe}
}

// runOrderModel is an explicit 5-80 step loop over the weighted menu (t.Repeat draws actions uniformly, and with 21
// commands it rarely completes a two-leg order; see PBT.md "Model-based coverage").
func runOrderModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		h := newOrderHarness(t, cov)
		h.check(t)
		acts := h.actions()
		for name := range acts {
			cov.declare(name)
		}
		for range rapid.IntRange(5, 80).Draw(t, "steps") {
			name := rapid.SampledFrom(mdlMenu).Draw(t, "action")
			acts[name](t)
			cov.ran(name)
			h.check(t)
			cov.reached(h.states)
		}
	})
}

// TestTransportOrderModelProp: a random sequence of the aggregate's commands (facts on known, unknown and wrong-kind
// legs, retries, re-plans, cancellation, area cancellation, clock restarts, completion, failure) behaves as the
// model predicts: every return value, error and event, and the whole snapshot after every step (a refused command
// changes nothing). The order keeps its invariants: legs run one at a time and in order, an ended leg never moves
// again, the order has one outcome and one outcome event, and Snapshot/Restore round-trips.
func TestTransportOrderModelProp(t *testing.T) { runOrderModel(t, nil) }

// TestTransportOrderModelPropCoverage: every command runs and the generator reaches both outcomes, a completion at
// the station, every leg status, a retry, a re-plan, an asked and a refused cancellation. Three rapid runs are pooled
// (300 sequences at the default 100 checks, which is what gremlins runs): one run misses the rarest state about once
// in 1500.
func TestTransportOrderModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		runOrderModel(t, cov)
	}
	cov.require(t, string(to.StatusCompleted), string(to.StatusFailed), "arrivedAtStation", "retried", "replanned", "cancelAsked",
		"cancelRefused", "leg:"+string(to.LegWaitingStation), "leg:"+string(to.LegPending), "leg:"+string(to.LegRequested),
		"leg:"+string(to.LegAssigned), "leg:"+string(to.LegPickedUp), "leg:"+string(to.LegDone), "leg:"+string(to.LegFailed),
		"leg:"+string(to.LegCancelled))
}
