package containertrack_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	ct "github.com/IQVO/material-flow-control/internal/domain/containertrack"
)

// ctmHarness drives a real Track next to an independent model of its reservation, hold, position, last update
// and move log.
type ctmHarness struct {
	k       *ct.Track
	active  string
	request string
	held    *ct.Clarification
	pos     ct.Position
	updated time.Time
	moves   []ct.Move
	tick    int
}

func (h *ctmHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Minute) }

func ctmOrder(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{"", "o1", "o2"}).Draw(t, label)
}

var ctmPositions = []ct.Position{{Kind: ct.Unknown}, {Kind: ct.InAsrs, Code: "A-S"}, {Kind: ct.AtPort, Code: "A-OUT1"},
	ct.OnRobotOf("AMR1", "EMU/R1"), ct.OnRobotOf("AMR1", "EMU/R2"), {Kind: ct.AtStation, Code: "ST1"},
	{Kind: ct.AtHandoff, Code: "DEC1"}, {Kind: ct.AtClarification, Code: "CLR1"}}

func ctmPosition(t *rapid.T, label string) ct.Position {
	return rapid.SampledFrom(ctmPositions).Draw(t, label)
}

// expect asserts the error the model predicts; a refusal must leave the track unchanged.
func (h *ctmHarness) expect(t *rapid.T, what string, got, want error, before ct.Snapshot) {
	switch {
	case want != nil && !errors.Is(got, want):
		t.Fatalf("%s: error = %v, want %v", what, got, want)
	case want == nil && got != nil:
		t.Fatalf("%s: unexpected error %v", what, got)
	case want != nil && !reflect.DeepEqual(before, h.k.Snapshot()):
		t.Fatalf("%s was refused (%v) but changed the track", what, want)
	}
}

func (h *ctmHarness) reserve(t *rapid.T) {
	id, rq := ctmOrder(t, "order"), "rq-"+ctmOrder(t, "request")
	at, before := h.at(), h.k.Snapshot()
	var want error
	switch {
	case id == "":
		want = ct.ErrNoOrder
	case h.held != nil:
		want = ct.ErrInClarification
	case h.active != "":
		want = ct.ErrBusy
	}
	h.expect(t, "Reserve", h.k.Reserve(id, rq, at), want, before)
	if want == nil {
		h.active, h.request, h.updated = id, rq, at
	}
}

func (h *ctmHarness) reserveInternal(t *rapid.T) {
	id := ctmOrder(t, "order")
	at, before := h.at(), h.k.Snapshot()
	var want error
	switch {
	case id == "":
		want = ct.ErrNoOrder
	case h.active != "":
		want = ct.ErrBusy
	} // a held container may take the internal clarification move
	h.expect(t, "ReserveInternal", h.k.ReserveInternal(id, at), want, before)
	if want == nil {
		h.active, h.request, h.updated = id, "", at
	}
}

func (h *ctmHarness) release(t *rapid.T) {
	id := ctmOrder(t, "order")
	at, before := h.at(), h.k.Snapshot()
	h.k.Release(id, at)
	if h.active != id {
		if !reflect.DeepEqual(before, h.k.Snapshot()) {
			t.Fatalf("Release(%q) of another order's reservation (%q) changed the track", id, h.active)
		}
		return
	}
	// The reservation ends (Release("") with nothing reserved is the same no-reservation state, stamped at).
	h.active, h.request, h.updated = "", "", at
}

func (h *ctmHarness) moveTo(t *rapid.T) {
	p := ctmPosition(t, "position")
	at := h.at()
	h.k.MoveTo(p, at)
	h.modelMove(p, at)
}

func (h *ctmHarness) modelMove(p ct.Position, at time.Time) {
	if p == h.pos { // no change of position, nothing logged
		return
	}
	h.moves = append(h.moves, ct.Move{From: h.pos, To: p, RequestID: h.request, At: at})
	h.pos, h.updated = p, at
}

func (h *ctmHarness) sendToClarification(t *rapid.T) {
	c := ct.Clarification{Reason: rapid.SampledFrom([]ct.ClarificationReason{ct.ReasonNoRead, ct.ReasonMismatch, ct.ReasonNotAtSource,
		ct.ReasonNotAtPort, ct.ReasonStorageMapMismatch, ct.ReasonOnFailedRobot}).Draw(t, "reason"),
		OrderID: ctmOrder(t, "order"), RequestID: rapid.SampledFrom([]string{"", "rq-1"}).Draw(t, "request"),
		ScannedContainerID: rapid.SampledFrom([]string{"", "TOTE-9"}).Draw(t, "scanned"), DetectedAt: "A-OUT1"}
	at, before := h.at(), h.k.Snapshot()
	ev := h.k.SendToClarification(c, at)
	if h.held != nil { // ruling P4-R5: the first hold is kept, one container raises one exception case
		if ev != (ct.ContainerSentToClarification{}) || !reflect.DeepEqual(before, h.k.Snapshot()) {
			t.Fatalf("a second hold raised %+v or changed the track", ev)
		}
		return
	}
	want := ct.ContainerSentToClarification{ContainerID: "TOTE-1", OrderID: c.OrderID, RequestID: c.RequestID, Reason: c.Reason,
		ScannedContainerID: c.ScannedContainerID, DetectedAt: "A-OUT1", At: at}
	if ev != want {
		t.Fatalf("hold event = %+v, want %+v", ev, want)
	}
	c.Since = at
	h.held, h.updated = &c, at
}

func (h *ctmHarness) resolve(t *rapid.T) {
	var p *ct.Position
	if rapid.Bool().Draw(t, "withPosition") {
		v := ctmPosition(t, "position")
		p = &v
	}
	at, before := h.at(), h.k.Snapshot()
	var want error
	if h.held == nil {
		want = ct.ErrNotInClarification
	}
	h.expect(t, "Resolve", h.k.Resolve(p, at), want, before)
	if want != nil {
		return
	}
	h.held, h.updated = nil, at
	if p != nil {
		h.modelMove(*p, at)
	}
}

func (h *ctmHarness) pull(t *rapid.T) {
	got := h.k.PullMoves()
	if !reflect.DeepEqual(got, h.moves) && (len(got) > 0 || len(h.moves) > 0) {
		t.Fatalf("moves = %+v, model %+v", got, h.moves)
	}
	h.moves = nil
	if again := h.k.PullMoves(); len(again) != 0 {
		t.Fatalf("PullMoves did not clear the log: %+v", again)
	}
}

func (h *ctmHarness) wantDispatchable() error {
	if h.held != nil {
		return ct.ErrInClarification
	}
	if h.active != "" {
		return ct.ErrBusy
	}
	return nil
}

// observe compares every read with the model.
func (h *ctmHarness) observe(t *rapid.T) {
	if h.k.ContainerID() != "TOTE-1" || h.k.ActiveOrderID() != h.active || h.k.ActiveRequestID() != h.request ||
		h.k.Position() != h.pos || h.k.Version() != 0 || h.k.Position().Inside() != (h.pos.Kind == ct.InAsrs || h.pos.Kind == ct.AtPort || h.pos.Kind == ct.OnRobot) {
		t.Fatalf("track %s %q/%q at %+v, model %q/%q at %+v", h.k.ContainerID(), h.k.ActiveOrderID(), h.k.ActiveRequestID(), h.k.Position(),
			h.active, h.request, h.pos)
	}
	h.observeHold(t)
}

// observeHold compares the hold and Dispatchable with the model.
func (h *ctmHarness) observeHold(t *rapid.T) {
	c, held := h.k.Clarification()
	if held != (h.held != nil) || held && c != *h.held || !held && c != (ct.Clarification{}) {
		t.Fatalf("hold = %+v %v, model %+v", c, held, h.held)
	}
	want := h.wantDispatchable()
	if err := h.k.Dispatchable(); want == nil && err != nil || want != nil && !errors.Is(err, want) {
		t.Fatalf("Dispatchable() = %v, want %v", err, want)
	}
}

// check is the invariant action: reads match the model, the snapshot is the model's and a copy, and Restore
// rebuilds the same track.
func (h *ctmHarness) check(t *rapid.T) {
	h.observe(t)
	want := ct.Snapshot{ContainerID: "TOTE-1", Position: h.pos, ActiveOrderID: h.active, ActiveRequestID: h.request, UpdatedAt: h.updated}
	if h.held != nil {
		c := *h.held
		want.Clarification = &c
	}
	s := h.k.Snapshot()
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("snapshot = %+v, model %+v", s, want)
	}
	if s.Clarification != nil {
		s.Clarification.Reason = "SCRIBBLED"
		if got, _ := h.k.Clarification(); got.Reason == "SCRIBBLED" {
			t.Fatalf("Snapshot() aliases the hold")
		}
	}
	r := ct.Restore(h.k.Snapshot())
	if !reflect.DeepEqual(r.Snapshot(), want) {
		t.Fatalf("Restore(Snapshot()) = %+v, want %+v", r.Snapshot(), want)
	}
	if d := h.wantDispatchable(); !errors.Is(r.Dispatchable(), d) || d == nil && r.Dispatchable() != nil {
		t.Fatalf("a restored track answers Dispatchable() = %v, want %v", r.Dispatchable(), d)
	}
}

func (h *ctmHarness) states() []string {
	var out []string
	if h.active != "" && h.request != "" {
		out = append(out, "reserved")
	}
	if h.held != nil {
		out = append(out, "held")
		if h.active != "" {
			out = append(out, "heldWithInternalMove")
		}
	}
	if h.pos.Inside() {
		out = append(out, "inside")
	}
	if len(h.moves) > 1 {
		out = append(out, "movesLogged")
	}
	return out
}

func runContainerTrackModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		h := &ctmHarness{k: ct.New("TOTE-1", t0), pos: ct.Position{Kind: ct.Unknown}, updated: t0}
		h.check(t)
		cov.repeat(t, map[string]func(*rapid.T){"reserve": h.reserve, "reserveInternal": h.reserveInternal, "release": h.release,
			"moveTo": h.moveTo, "sendToClarification": h.sendToClarification, "resolve": h.resolve, "pull": h.pull, "observe": h.observe},
			h.check, h.states)
	})
}

// TestContainerTrackModelProp: a container has at most one active order, a held container accepts no new
// transport (but takes the internal clarification move), a reservation needs an order id, releasing another
// order's reservation changes nothing, the first hold is kept and raises the one event, resolving a container that
// is not held is refused, every refusal leaves the track unchanged, every change of position is logged once with
// where it came from and the request then active, and Restore(Snapshot()) is the identity.
func TestContainerTrackModelProp(t *testing.T) { runContainerTrackModel(t, nil) }

// TestContainerTrackModelPropCoverage: every command runs and the generator reaches a reserved, a held, a held
// container taking its internal move, a container inside the automation and a move log of more than one move.
func TestContainerTrackModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runContainerTrackModel(t, cov)
	cov.require(t, "reserved", "held", "heldWithInternalMove", "inside", "movesLogged")
}
