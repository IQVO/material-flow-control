package containertrack_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	ct "github.com/IQVO/material-flow-control/internal/domain/containertrack"
)

// trackHarness drives a real Track next to a model of its reservation, hold, position and move log.
type trackHarness struct {
	t       *rapid.T
	k       *ct.Track
	active  string
	request string
	held    *ct.Clarification
	pos     ct.Position
	moves   []ct.Move
	tick    int
}

func (h *trackHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Minute) }

func (h *trackHarness) orderID(t *rapid.T) string {
	return rapid.SampledFrom([]string{"", "o1", "o2"}).Draw(t, "order")
}

func (h *trackHarness) position(t *rapid.T) ct.Position {
	return rapid.SampledFrom([]ct.Position{{Kind: ct.Unknown}, {Kind: ct.InAsrs, Code: "A-S"}, {Kind: ct.AtPort, Code: "A-OUT1"},
		ct.OnRobotOf("AMR1", "EMU/R1"), {Kind: ct.AtStation, Code: "ST1"}, {Kind: ct.AtClarification, Code: "CLR1"}}).Draw(t, "position")
}

func (h *trackHarness) expectErr(err, want error, what string) {
	h.t.Helper()
	if !errors.Is(err, want) {
		h.t.Fatalf("%s: error = %v, want %v", what, err, want)
	}
}

func (h *trackHarness) reserve(t *rapid.T) {
	id, rq := h.orderID(t), "rq-"+h.orderID(t)
	err := h.k.Reserve(id, rq, h.at())
	switch {
	case id == "":
		h.expectErr(err, ct.ErrNoOrder, "Reserve")
	case h.held != nil:
		h.expectErr(err, ct.ErrInClarification, "Reserve")
	case h.active != "":
		h.expectErr(err, ct.ErrBusy, "Reserve")
	default:
		h.expectErr(err, nil, "Reserve")
		h.active, h.request = id, rq
	}
}

func (h *trackHarness) reserveInternal(t *rapid.T) {
	id := h.orderID(t)
	err := h.k.ReserveInternal(id, h.at())
	switch {
	case id == "":
		h.expectErr(err, ct.ErrNoOrder, "ReserveInternal")
	case h.active != "":
		h.expectErr(err, ct.ErrBusy, "ReserveInternal")
	default: // a held container may take the internal clarification move
		h.expectErr(err, nil, "ReserveInternal")
		h.active, h.request = id, ""
	}
}

func (h *trackHarness) release(t *rapid.T) {
	id := h.orderID(t)
	before := h.k.Snapshot()
	h.k.Release(id, h.at())
	if h.active != id {
		if !reflect.DeepEqual(before, h.k.Snapshot()) {
			t.Fatalf("Release(%q) of another order's reservation (%q) changed the track", id, h.active)
		}
		return
	}
	h.active, h.request = "", ""
}

func (h *trackHarness) moveTo(t *rapid.T) {
	p := h.position(t)
	at := h.at()
	h.k.MoveTo(p, at)
	if p != h.pos {
		h.moves = append(h.moves, ct.Move{From: h.pos, To: p, RequestID: h.request, At: at})
		h.pos = p
	}
}

func (h *trackHarness) sendToClarification(t *rapid.T) {
	c := ct.Clarification{Reason: rapid.SampledFrom([]ct.ClarificationReason{ct.ReasonNoRead, ct.ReasonMismatch, ct.ReasonNotAtSource}).Draw(t, "reason"),
		OrderID: h.orderID(t), DetectedAt: "A-OUT1"}
	at := h.at()
	ev := h.k.SendToClarification(c, at)
	if h.held != nil { // ruling P4-R5: the first hold is kept, one container raises one exception case
		if ev != (ct.ContainerSentToClarification{}) {
			t.Fatalf("a second hold raised %+v", ev)
		}
		return
	}
	c.Since = at
	h.held = &c
	if ev.Reason != c.Reason || ev.OrderID != c.OrderID || ev.ContainerID != "TOTE-1" || !ev.At.Equal(at) {
		t.Fatalf("hold event = %+v for %+v", ev, c)
	}
}

func (h *trackHarness) resolve(t *rapid.T) {
	var p *ct.Position
	if rapid.Bool().Draw(t, "withPosition") {
		v := h.position(t)
		p = &v
	}
	at := h.at()
	err := h.k.Resolve(p, at)
	if h.held == nil {
		h.expectErr(err, ct.ErrNotInClarification, "Resolve")
		return
	}
	h.expectErr(err, nil, "Resolve")
	h.held = nil
	if p != nil && *p != h.pos {
		h.moves = append(h.moves, ct.Move{From: h.pos, To: *p, RequestID: h.request, At: at})
		h.pos = *p
	}
}

func (h *trackHarness) check(*rapid.T) {
	t := h.t
	s := h.k.Snapshot()
	if s.ActiveOrderID != h.active || s.ActiveRequestID != h.request || s.Position != h.pos || h.k.ActiveOrderID() != h.active {
		t.Fatalf("track = %q/%q at %+v, model %q/%q at %+v", s.ActiveOrderID, s.ActiveRequestID, s.Position, h.active, h.request, h.pos)
	}
	c, held := h.k.Clarification()
	if held != (h.held != nil) || (held && c != *h.held) {
		t.Fatalf("hold = %+v %v, model %+v", c, held, h.held)
	}
	wantDispatchable := error(nil)
	if h.held != nil {
		wantDispatchable = ct.ErrInClarification
	} else if h.active != "" {
		wantDispatchable = ct.ErrBusy
	}
	if err := h.k.Dispatchable(); !errors.Is(err, wantDispatchable) || (wantDispatchable == nil && err != nil) {
		t.Fatalf("Dispatchable() = %v, want %v", err, wantDispatchable)
	}
	if held { // the snapshot's hold is a copy
		cp := h.k.Snapshot()
		cp.Clarification.Reason = "SCRIBBLED"
		if got, _ := h.k.Clarification(); got.Reason == "SCRIBBLED" {
			t.Fatalf("Snapshot() aliases the hold")
		}
	}
}

func (h *trackHarness) pull(*rapid.T) {
	got := h.k.PullMoves()
	if len(got) != len(h.moves) || (len(got) > 0 && !reflect.DeepEqual(got, h.moves)) {
		h.t.Fatalf("moves = %+v, model %+v", got, h.moves)
	}
	for _, m := range got {
		if m.From == m.To {
			h.t.Fatalf("a move from %+v to itself was recorded", m.From)
		}
	}
	h.moves = nil
	if again := h.k.PullMoves(); len(again) != 0 {
		h.t.Fatalf("PullMoves did not clear the log: %+v", again)
	}
}

// TestContainerTrackModelProp: a container has at most one active order, a held container accepts no new
// transport (but takes the internal clarification move), releasing another order's reservation changes nothing,
// the first hold is kept, and every change of position is logged once with where it came from and the request then
// active.
func TestContainerTrackModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := &trackHarness{t: t, k: ct.New("TOTE-1", t0), pos: ct.Position{Kind: ct.Unknown}}
		h.check(t)
		t.Repeat(map[string]func(*rapid.T){"reserve": h.reserve, "reserveInternal": h.reserveInternal, "release": h.release, "moveTo": h.moveTo,
			"sendToClarification": h.sendToClarification, "resolve": h.resolve, "pull": h.pull, "": h.check})
	})
}
