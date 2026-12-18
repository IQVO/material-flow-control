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

// mdlLeg is the model's view of one leg attempt: only what the model predicts independently of the aggregate.
type mdlLeg struct {
	ref       string
	seq       int
	kind      routing.LegKind
	status    to.LegStatus
	toZero    bool // the MOVE's input port is not chosen yet (ResolveTo may fix it once)
	toStation bool
}

// orderHarness drives a real *to.Order and a small model side by side. Every action predicts its own
// outcome (error or new leg states) from the model BEFORE looking at the aggregate's answer; check() then
// compares the whole aggregate with the model and asserts the invariants of the order.
type orderHarness struct {
	t         *rapid.T
	o         *to.Order
	internal  bool
	dest      layout.Place
	legs      []mdlLeg
	status    to.Status
	reason    to.FailReason
	asked     bool // a cancellation was asked of the subsystem and not refused
	retries   int
	replans   int
	replanned map[string]bool
	tick      int
	events    []any
}

var mdlScenarios = []struct {
	name    string
	purpose tr.Purpose
	src     layout.Place
	dst     layout.Place
	plan    func() []routing.LegPlan
}{
	{"pick", tr.PurposePick, asrs, station, pickPlan},
	{"putaway", tr.PurposePutaway, decant, asrs, putawayPlan},
	{"move", tr.PurposeOutbound, decant, pack, func() []routing.LegPlan {
		return []routing.LegPlan{{Subsystem: routing.SubsystemAmr, SubsystemID: "AMR1", Kind: routing.KindMove, From: decant, To: pack}}
	}},
}

func newOrderHarness(t *rapid.T) *orderHarness {
	sc := mdlScenarios[rapid.IntRange(0, len(mdlScenarios)-1).Draw(t, "scenario")]
	h := &orderHarness{t: t, internal: rapid.Bool().Draw(t, "internal"), dest: sc.dst, status: to.StatusInProgress,
		replanned: map[string]bool{}}
	var err error
	if h.internal {
		h.o, err = to.NewInternal("to-1", "TOTE-1", sc.src, sc.dst, sc.plan(), t0)
	} else {
		h.o, err = to.Accept("to-1", req(sc.purpose, sc.src, sc.dst), sc.src, sc.dst, sc.plan(), t0)
	}
	if err != nil {
		t.Fatalf("building the order: %v", err)
	}
	for i, p := range sc.plan() {
		h.legs = append(h.legs, mdlLeg{ref: fmt.Sprintf("to-1.%d.1", i+1), seq: i + 1, kind: p.Kind, status: to.LegPlanned,
			toZero: p.To.IsZero(), toStation: p.To.Kind == layout.PlaceStation})
	}
	h.pull()
	return h
}

func (h *orderHarness) pull()         { h.events = append(h.events, h.o.PullEvents()...) }
func (h *orderHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Minute) }

func (h *orderHarness) idx(ref string) int {
	return slices.IndexFunc(h.legs, func(l mdlLeg) bool { return l.ref == ref })
}

func (h *orderHarness) pickRef(t *rapid.T) string {
	refs := []string{"to-1.99.1"} // never a leg of this order
	for _, l := range h.legs {
		refs = append(refs, l.ref)
	}
	// Two draws in three name the leg that is current (the one a fact would legitimately be about), so the
	// long happy sequences (retrieve, move, wait for the station, complete) are reached; the rest name any leg.
	if i := h.current(); i >= 0 && rapid.IntRange(0, 2).Draw(t, "focus") > 0 {
		return h.legs[i].ref
	}
	return rapid.SampledFrom(refs).Draw(t, "ref")
}

func mdlEnded(s to.LegStatus) bool {
	return s == to.LegDone || s == to.LegFailed || s == to.LegCancelled
}
func mdlActive(s to.LegStatus) bool {
	return s == to.LegPending || s == to.LegRequested || s == to.LegAssigned || s == to.LegPickedUp
}
func mdlHeld(s to.LegStatus) bool { return mdlActive(s) || s == to.LegWaitingStation }

// replaced: a failed leg was replaced by a later attempt of its seq, or it is a STORE after a re-plan.
func (h *orderHarness) replaced(i int) bool {
	for _, later := range h.legs[i+1:] {
		if later.seq == h.legs[i].seq || (h.legs[i].kind == routing.KindStore && h.replans > 0) {
			return true
		}
	}
	return false
}

// scan names what Next must do: "planned" (the leg at index i starts), "blocked" or "complete".
func (h *orderHarness) scan() (string, int) {
	for i, l := range h.legs {
		switch {
		case l.status == to.LegDone, l.status == to.LegCancelled, l.status == to.LegFailed && h.replaced(i):
		case l.status == to.LegPlanned:
			return "planned", i
		default:
			return "blocked", i
		}
	}
	return "complete", -1
}

func (h *orderHarness) expectInFlight(ref string, kind routing.LegKind) error {
	i := h.idx(ref)
	switch {
	case i < 0:
		return to.ErrUnknownLeg
	case h.status != to.StatusInProgress || !mdlActive(h.legs[i].status):
		return to.ErrNotInFlight
	case kind != "" && h.legs[i].kind != kind:
		return to.ErrWrongLeg
	}
	return nil
}

func (h *orderHarness) expect(err, want error, what string) {
	h.t.Helper()
	if want == nil && err != nil || want != nil && !errors.Is(err, want) {
		h.t.Fatalf("%s: error = %v, want %v", what, err, want)
	}
}

// fact runs a fact on a drawn leg and applies next to the leg's modelled status when the fact is accepted.
func (h *orderHarness) fact(t *rapid.T, what string, kind routing.LegKind, call func(ref string, at time.Time) error, next func(to.LegStatus) to.LegStatus) {
	ref, at := h.pickRef(t), h.at()
	want := h.expectInFlight(ref, kind)
	h.expect(call(ref, at), want, what+"("+ref+")")
	if want == nil {
		i := h.idx(ref)
		h.legs[i].status = next(h.legs[i].status)
	}
}

func mdlTo(s to.LegStatus) func(to.LegStatus) to.LegStatus {
	return func(to.LegStatus) to.LegStatus { return s }
}

func (h *orderHarness) next(t *rapid.T) {
	at := h.at()
	twin := to.Restore(h.o.Snapshot()) // Restore(Snapshot()) behaves exactly like the original
	tl, ta := twin.Next(at)
	leg, act := h.o.Next(at)
	if ta != act || !reflect.DeepEqual(tl, leg) || !reflect.DeepEqual(twin.Snapshot(), h.o.Snapshot()) {
		t.Fatalf("a restored twin answered Next %v/%+v, the original %v/%+v", ta, tl, act, leg)
	}
	if h.status != to.StatusInProgress {
		if act != to.ActionNone || leg.Ref != "" {
			t.Fatalf("Next on an ended order = %v %+v", act, leg)
		}
		return
	}
	what, i := h.scan()
	switch what {
	case "complete":
		h.wantNext(act, leg, to.ActionComplete, "")
	case "blocked":
		h.wantNext(act, leg, to.ActionNone, "")
	default:
		wantAct, wantStatus := to.ActionRequest, to.LegPending
		if h.legs[i].kind == routing.KindMove && h.legs[i].toStation && !h.internal {
			wantAct, wantStatus = to.ActionAwaitStation, to.LegWaitingStation
		}
		h.wantNext(act, leg, wantAct, h.legs[i].ref)
		if leg.Status != wantStatus {
			t.Fatalf("Next started %s as %s, want %s", leg.Ref, leg.Status, wantStatus)
		}
		h.legs[i].status = wantStatus
	}
}

func (h *orderHarness) wantNext(act to.Action, leg to.Leg, want to.Action, ref string) {
	if act != want || leg.Ref != ref {
		h.t.Fatalf("Next = %q %q, want %q %q (legs %+v)", act, leg.Ref, want, ref, h.legs)
	}
}

func (h *orderHarness) requested(t *rapid.T) {
	ref, at := h.pickRef(t), h.at()
	err := h.o.Requested(ref, "sub-1", at)
	i := h.idx(ref)
	if i < 0 {
		h.expect(err, to.ErrUnknownLeg, "Requested")
		return
	}
	h.expect(err, nil, "Requested")
	if h.legs[i].status == to.LegPending {
		h.legs[i].status = to.LegRequested
	}
}

func (h *orderHarness) assigned(t *rapid.T) {
	h.fact(t, "Assigned", routing.KindMove, func(ref string, at time.Time) error { return h.o.Assigned(ref, "EMU/R1", at) },
		func(s to.LegStatus) to.LegStatus {
			if s == to.LegPending || s == to.LegRequested {
				return to.LegAssigned
			}
			return s
		})
}

func (h *orderHarness) pickedUp(t *rapid.T) {
	h.fact(t, "PickedUp", routing.KindMove, func(ref string, at time.Time) error { return h.o.PickedUp(ref, "EMU/R1", at) }, mdlTo(to.LegPickedUp))
}

func (h *orderHarness) delivered(t *rapid.T) {
	h.fact(t, "Delivered", routing.KindMove, h.o.Delivered, mdlTo(to.LegDone))
}

func (h *orderHarness) stored(t *rapid.T) {
	h.fact(t, "Stored", routing.KindStore, h.o.Stored, mdlTo(to.LegDone))
}

func (h *orderHarness) presented(t *rapid.T) {
	h.fact(t, "Presented", routing.KindRetrieve, func(ref string, at time.Time) error { return h.o.Presented(ref, out1, at) }, mdlTo(to.LegDone))
}

func (h *orderHarness) legFailed(t *rapid.T) {
	h.fact(t, "LegFailed", "", h.o.LegFailed, mdlTo(to.LegFailed))
}

func (h *orderHarness) legFailedAs(t *rapid.T) {
	kinds := rapid.SliceOfNDistinct(rapid.SampledFrom([]routing.LegKind{routing.KindMove, routing.KindStore, routing.KindRetrieve}), 1, 2,
		func(k routing.LegKind) routing.LegKind { return k }).Draw(t, "kinds")
	ref, at := h.pickRef(t), h.at()
	want := h.expectInFlight(ref, "")
	if i := h.idx(ref); i >= 0 && !slices.Contains(kinds, h.legs[i].kind) {
		want = to.ErrWrongLeg // a known leg of another kind is refused whether or not it is in flight
	}
	h.expect(h.o.LegFailedAs(ref, at, kinds...), want, "LegFailedAs("+ref+")")
	if want == nil {
		h.legs[h.idx(ref)].status = to.LegFailed
	}
}

func (h *orderHarness) resolveTo(t *rapid.T) {
	ref := h.pickRef(t)
	want := h.expectInFlight(ref, "")
	if i := h.idx(ref); want == nil && !h.legs[i].toZero {
		want = to.ErrNotInFlight // the end is already fixed
	}
	h.expect(h.o.ResolveTo(ref, in1), want, "ResolveTo("+ref+")")
	if want == nil {
		h.legs[h.idx(ref)].toZero = false
	}
}

func (h *orderHarness) admitted(t *rapid.T) {
	leg, err := h.o.Admitted(h.at())
	i := slices.IndexFunc(h.legs, func(l mdlLeg) bool { return l.status == to.LegWaitingStation })
	if i < 0 {
		h.expect(err, to.ErrNotWaiting, "Admitted")
		return
	}
	h.expect(err, nil, "Admitted")
	if leg.Ref != h.legs[i].ref || leg.Status != to.LegPending {
		t.Fatalf("Admitted = %+v, want %s PENDING", leg, h.legs[i].ref)
	}
	h.legs[i].status = to.LegPending
}

func (h *orderHarness) retry(t *rapid.T) {
	ref, at := h.pickRef(t), h.at()
	i := h.idx(ref)
	if i >= 0 && slices.ContainsFunc(h.legs[i+1:], func(l mdlLeg) bool { return l.seq == h.legs[i].seq }) {
		return // only the latest attempt is retried (the use case retries right after the failure; see PBT.md, observation 1)
	}
	leg, err := h.o.RetryLeg(ref, at)
	switch {
	case i < 0:
		h.expect(err, to.ErrUnknownLeg, "RetryLeg")
	case h.status != to.StatusInProgress || h.legs[i].status != to.LegFailed || h.legs[i].kind != routing.KindMove:
		h.expect(err, to.ErrNotRetryable, "RetryLeg")
	default:
		h.expect(err, nil, "RetryLeg")
		old := h.legs[i]
		attempt := 1 + len(slices.DeleteFunc(slices.Clone(h.legs), func(l mdlLeg) bool { return l.seq != old.seq }))
		next := mdlLeg{ref: fmt.Sprintf("to-1.%d.%d", old.seq, attempt), seq: old.seq, kind: old.kind, status: to.LegPending,
			toZero: old.toZero, toStation: old.toStation}
		if leg.Ref != next.ref || leg.Status != to.LegPending {
			t.Fatalf("RetryLeg = %+v, want %s PENDING", leg, next.ref)
		}
		h.legs = slices.Insert(h.legs, i+1, next)
		h.retries++
	}
}

func (h *orderHarness) replan(t *rapid.T) {
	plans := [][]routing.LegPlan{nil, {{Subsystem: routing.SubsystemAsrs, SubsystemID: "ASRS1", Kind: routing.KindStore, To: asrs}}, putawayPlan()}
	plan := plans[rapid.IntRange(0, len(plans)-1).Draw(t, "plan")]
	ref, at := h.pickRef(t), h.at()
	i := h.idx(ref)
	if i >= 0 && h.replanned[ref] {
		return // one re-plan per failed STORE (the use case re-plans right after the failure; see PBT.md, observation 1)
	}
	err := h.o.Replan(ref, plan, at)
	switch {
	case i < 0:
		h.expect(err, to.ErrUnknownLeg, "Replan")
	case h.status != to.StatusInProgress || h.legs[i].status != to.LegFailed || h.legs[i].kind != routing.KindStore || len(plan) == 0:
		h.expect(err, to.ErrNotRetryable, "Replan")
	default:
		h.expect(err, nil, "Replan")
		seq := 0
		for _, l := range h.legs {
			seq = max(seq, l.seq)
		}
		for _, p := range plan {
			seq++
			h.legs = append(h.legs, mdlLeg{ref: fmt.Sprintf("to-1.%d.1", seq), seq: seq, kind: p.Kind, status: to.LegPlanned,
				toZero: p.To.IsZero(), toStation: p.To.Kind == layout.PlaceStation})
		}
		h.replans++
		h.replanned[ref] = true
	}
}

func (h *orderHarness) complete(t *rapid.T) {
	err := h.o.Complete(rapid.IntRange(1, 3).Draw(t, "queuePosition"), h.at())
	switch what, _ := h.scan(); {
	case h.status != to.StatusInProgress:
		h.expect(err, to.ErrEnded, "Complete")
	case what != "complete":
		h.expect(err, to.ErrLegsRemaining, "Complete")
	default:
		h.expect(err, nil, "Complete")
		h.status = to.StatusCompleted
	}
}

func (h *orderHarness) fail(t *rapid.T) {
	reason := rapid.SampledFrom([]to.FailReason{to.FailClarification, to.FailSubsystemFault, to.FailCancelled, to.FailTimeout}).Draw(t, "reason")
	err := h.o.Fail(reason, "sub-reason", "WH1-CLR-CLR1", h.at())
	if h.status != to.StatusInProgress {
		h.expect(err, to.ErrEnded, "Fail")
		return
	}
	h.expect(err, nil, "Fail")
	for i := range h.legs {
		if !mdlEnded(h.legs[i].status) {
			h.legs[i].status = to.LegCancelled
		}
	}
	h.status, h.reason = to.StatusFailed, reason
}

// current is the first leg that has not ended, -1 when none.
func (h *orderHarness) current() int {
	return slices.IndexFunc(h.legs, func(l mdlLeg) bool { return !mdlEnded(l.status) })
}

func (h *orderHarness) requestCancel(_ *rapid.T) {
	before := h.o.Snapshot()
	dec, cur, err := h.o.RequestCancel(h.at())
	if h.status != to.StatusInProgress {
		h.expect(err, to.ErrEnded, "RequestCancel")
		return
	}
	if h.asked {
		if err != nil || dec != to.CancelAlreadyAsked {
			h.t.Fatalf("RequestCancel after an ask = %q, %v", dec, err)
		}
		return
	}
	i := h.current()
	switch {
	case err == nil && dec == to.CancelNow:
		h.checkCancelNow(i, cur)
	case err == nil && dec == to.CancelAsk:
		h.checkCancelAsk(i)
	case errors.Is(err, to.ErrNotCancellable):
		h.assertRefusalExplained(i, cur)
		if !reflect.DeepEqual(before, h.o.Snapshot()) {
			h.t.Fatalf("a refused cancellation changed the order")
		}
	default:
		h.t.Fatalf("RequestCancel = %q, %v with the current leg %d of %+v", dec, err, i, h.legs)
	}
}

// checkCancelNow: between legs only (the current leg is not with its subsystem yet) and nothing is asked.
func (h *orderHarness) checkCancelNow(i int, cur to.Leg) {
	if i < 0 || (h.legs[i].status != to.LegPlanned && h.legs[i].status != to.LegWaitingStation) || cur.Ref != h.legs[i].ref || h.o.CancelRequested() {
		h.t.Fatalf("CancelNow with the current leg %d of %+v: %+v", i, h.legs, cur)
	}
}

// checkCancelAsk: a leg handed over but not yet picked up is asked to stop; a container on a robot never is.
func (h *orderHarness) checkCancelAsk(i int) {
	if i < 0 || !mdlActive(h.legs[i].status) || h.legs[i].status == to.LegPickedUp {
		h.t.Fatalf("CancelAsk with the current leg %d of %+v", i, h.legs)
	}
	h.asked = true
}

// assertRefusalExplained: a cancellation is refused only for a container on a robot, on an AS/RS output port
// (ruling P4-R6), right after a retrieve that left it on the port, or when no leg is current.
func (h *orderHarness) assertRefusalExplained(i int, cur to.Leg) {
	if i < 0 || h.legs[i].status == to.LegPickedUp {
		return
	}
	if cur.From.Kind == layout.PlacePort && cur.From.PortKind == layout.PortOutput {
		return
	}
	for j := i - 1; j >= 0; j-- {
		if h.legs[j].status == to.LegDone {
			if h.legs[j].kind == routing.KindRetrieve && (h.legs[i].status == to.LegPlanned || h.legs[i].status == to.LegWaitingStation) {
				return
			}
			break
		}
	}
	h.t.Fatalf("cancellation of %+v refused without a reason (current leg %+v)", h.legs[i], cur)
}

func (h *orderHarness) cancelRefused(_ *rapid.T) {
	h.o.CancelRefused(h.at())
	h.asked = false
}

func (h *orderHarness) snapshotIsACopy(_ *rapid.T) {
	s := h.o.Snapshot()
	for i := range s.Legs {
		s.Legs[i].Status = "SCRIBBLED"
	}
	_ = append(h.o.Legs(), to.Leg{Ref: "extra"})
	if got := h.o.Legs(); len(got) != len(h.legs) || slices.ContainsFunc(got, func(l to.Leg) bool { return l.Status == "SCRIBBLED" }) {
		h.t.Fatalf("Snapshot() or Legs() aliases the order's legs")
	}
	if !reflect.DeepEqual(to.Restore(h.o.Snapshot()).Snapshot(), h.o.Snapshot()) {
		h.t.Fatalf("Restore(Snapshot()) is not the identity")
	}
}

func (h *orderHarness) check(_ *rapid.T) {
	h.pull()
	h.checkAgainstModel()
	h.checkSequential()
	h.checkEvents()
}

func (h *orderHarness) checkAgainstModel() {
	s := h.o.Snapshot()
	if s.Status != h.status || s.Reason != h.reason || s.CancelRequested != h.asked || s.Retries != h.retries || s.Replans != h.replans {
		h.t.Fatalf("order = %s/%s asked=%v retries=%d replans=%d, model %s/%s asked=%v retries=%d replans=%d", s.Status, s.Reason,
			s.CancelRequested, s.Retries, s.Replans, h.status, h.reason, h.asked, h.retries, h.replans)
	}
	if h.o.Ended() != (h.status != to.StatusInProgress) || (h.status == to.StatusInProgress) != s.EndedAt.IsZero() {
		h.t.Fatalf("Ended() = %v, EndedAt = %v with status %s", h.o.Ended(), s.EndedAt, h.status)
	}
	if len(s.Legs) != len(h.legs) {
		h.t.Fatalf("legs = %d, model %d", len(s.Legs), len(h.legs))
	}
	seen := map[string]bool{}
	for i, l := range s.Legs {
		h.checkLeg(i, l, seen[l.Ref])
		seen[l.Ref] = true
	}
}

// checkLeg compares leg i with its model; duplicate says its ref was already used by an earlier leg.
func (h *orderHarness) checkLeg(i int, l to.Leg, duplicate bool) {
	m := h.legs[i]
	if l.Ref != m.ref || l.Status != m.status || l.Kind != m.kind || l.Seq != m.seq || duplicate {
		h.t.Fatalf("leg %d = %s %s %s seq %d, model %+v (duplicate ref: %v)", i, l.Ref, l.Kind, l.Status, l.Seq, m, duplicate)
	}
	if l.Ended() != mdlEnded(m.status) || l.InFlight() != mdlActive(m.status) || l.EndedAt.IsZero() == mdlEnded(m.status) {
		h.t.Fatalf("leg %s (%s): Ended=%v InFlight=%v EndedAt=%v", l.Ref, l.Status, l.Ended(), l.InFlight(), l.EndedAt)
	}
	if l.Ref != fmt.Sprintf("to-1.%d.%d", l.Seq, l.Attempt) {
		h.t.Fatalf("leg ref %s does not spell seq %d attempt %d", l.Ref, l.Seq, l.Attempt)
	}
}

// checkSequential: a leg is held (waiting for a slot or with its subsystem) only when every leg before it ended,
// and at most one leg is held (responsibility 2); an ended order holds nothing and has no leg left to run.
func (h *orderHarness) checkSequential() {
	held := 0
	for i, l := range h.legs {
		if !mdlHeld(l.status) {
			continue
		}
		held++
		if j := slices.IndexFunc(h.legs[:i], func(p mdlLeg) bool { return !mdlEnded(p.status) }); j >= 0 {
			h.t.Fatalf("leg %s is %s while the earlier leg %s is %s", l.ref, l.status, h.legs[j].ref, h.legs[j].status)
		}
	}
	if held > 1 {
		h.t.Fatalf("%d legs are held at once: %+v", held, h.legs)
	}
	if h.status != to.StatusInProgress && (held > 0 || slices.ContainsFunc(h.legs, func(l mdlLeg) bool { return !mdlEnded(l.status) })) {
		h.t.Fatalf("an ended order (%s) still has legs to run: %+v", h.status, h.legs)
	}
}

// checkEvents: the accept event once (never for an internal order), at most one outcome event and exactly the one
// of the status; the station arrival only with the completion at a station.
func (h *orderHarness) checkEvents() {
	var accepted, completed, failed, arrived int
	for _, e := range h.events {
		switch e.(type) {
		case to.TransportAccepted:
			accepted++
		case to.TransportCompleted:
			completed++
		case to.TransportFailed:
			failed++
		case to.ContainerArrivedAtStation:
			arrived++
		default:
			h.t.Fatalf("unexpected event %T", e)
		}
	}
	wantAccepted, wantCompleted, wantFailed, wantArrived := 1, 0, 0, 0
	if h.internal {
		wantAccepted = 0
	}
	if !h.internal && h.status == to.StatusCompleted {
		wantCompleted = 1
		if h.dest.Kind == layout.PlaceStation {
			wantArrived = 1
		}
	}
	if !h.internal && h.status == to.StatusFailed {
		wantFailed = 1
	}
	if [4]int{accepted, completed, failed, arrived} != [4]int{wantAccepted, wantCompleted, wantFailed, wantArrived} {
		h.t.Fatalf("events accepted/completed/failed/arrived = %d/%d/%d/%d, want %d/%d/%d/%d at status %s (internal %v)", accepted, completed,
			failed, arrived, wantAccepted, wantCompleted, wantFailed, wantArrived, h.status, h.internal)
	}
}

// TestTransportOrderModelProp: a random sequence of the aggregate's commands (facts on known and unknown legs,
// retries, re-plans, cancellation, completion, failure) behaves as the model predicts, and after every step the
// order keeps its invariants: legs run one at a time and in order, an ended leg never moves again, the order has
// one outcome and one outcome event, and Snapshot/Restore round-trips.
func TestTransportOrderModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := newOrderHarness(t)
		h.check(t)
		t.Repeat(map[string]func(*rapid.T){
			"next": h.next, "requested": h.requested, "assigned": h.assigned, "pickedUp": h.pickedUp, "delivered": h.delivered,
			"stored": h.stored, "presented": h.presented, "legFailed": h.legFailed, "legFailedAs": h.legFailedAs, "resolveTo": h.resolveTo,
			"admitted": h.admitted, "retry": h.retry, "replan": h.replan, "complete": h.complete, "fail": h.fail,
			"requestCancel": h.requestCancel, "cancelRefused": h.cancelRefused, "snapshotIsACopy": h.snapshotIsACopy, "": h.check,
		})
	})
}
