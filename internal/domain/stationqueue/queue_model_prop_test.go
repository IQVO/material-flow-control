package stationqueue_test

import (
	"cmp"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	sq "github.com/IQVO/material-flow-control/internal/domain/stationqueue"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

// sqmOrders is the order-id pool: small enough that duplicates (an order joining twice, a drop of an order that
// already left) are frequent, plus one id that never joins.
var sqmOrders = []string{"o1", "o2", "o3", "o4", "o5", "o6", "never"}

// sqmHarness drives a real queue next to an independent model: a map of waiting entries, the slot holders in
// admission order, the limit and the admission counter the queue must hand out (1, 2, 3, ...).
type sqmHarness struct {
	q       *sq.Queue
	cov     *modelCoverage
	limit   int
	waiting map[string]sq.Entry // by order id
	holders []sq.Occupant       // in admission order
	nextSeq int64
	tick    int
}

func (h *sqmHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Second) }

// sqmBefore is the admission order of decision D11, spelled out independently of the implementation: URGENT
// before NORMAL, earlier due time, earlier readiness, order id.
func sqmBefore(a, b sq.Entry) int {
	rank := func(p tr.Priority) int {
		if p == tr.PriorityUrgent {
			return 0
		}
		return 1
	}
	if c := cmp.Compare(rank(a.Priority), rank(b.Priority)); c != 0 {
		return c
	}
	if c := a.DueBy.Compare(b.DueBy); c != 0 {
		return c
	}
	if c := a.ReadyAt.Compare(b.ReadyAt); c != 0 {
		return c
	}
	return cmp.Compare(a.OrderID, b.OrderID)
}

func (h *sqmHarness) known(id string) bool {
	_, waits := h.waiting[id]
	return waits || slices.ContainsFunc(h.holders, func(o sq.Occupant) bool { return o.OrderID == id })
}

// sorted is the model's waiting line in admission order.
func (h *sqmHarness) sorted() []sq.Entry {
	all := make([]sq.Entry, 0, len(h.waiting))
	for _, e := range h.waiting {
		all = append(all, e)
	}
	slices.SortFunc(all, sqmBefore)
	return all
}

// unchanged fails when a refused command changed the queue.
func (h *sqmHarness) unchanged(t *rapid.T, what string, before sq.Snapshot) {
	if !reflect.DeepEqual(before, h.q.Snapshot()) {
		t.Fatalf("%s was refused but changed the queue:\n got %+v\nwant %+v", what, h.q.Snapshot(), before)
	}
}

func (h *sqmHarness) join(t *rapid.T) {
	id := rapid.SampledFrom(sqmOrders).Draw(t, "order")
	e := sq.Entry{OrderID: id, RequestID: "rq-" + id, ContainerID: "C-" + id,
		Priority: rapid.SampledFrom([]tr.Priority{tr.PriorityNormal, tr.PriorityUrgent}).Draw(t, "priority"),
		DueBy:    t0.Add(time.Duration(rapid.IntRange(0, 2).Draw(t, "due")) * time.Hour),
		ReadyAt:  t0.Add(time.Duration(rapid.IntRange(0, 2).Draw(t, "ready")) * time.Minute)}
	known, before := h.known(id), h.q.Snapshot()
	if got := h.q.Join(e); got == known {
		t.Fatalf("Join(%s) = %v with the order known = %v", id, got, known)
	}
	if known { // an order already waiting or admitted is not added twice
		h.unchanged(t, "Join of a known order", before)
		return
	}
	h.waiting[id] = e
}

func (h *sqmHarness) admit(t *rapid.T) {
	at := h.at()
	free := max(h.limit-len(h.holders), 0)
	line := h.sorted()
	var want []sq.Occupant
	for _, e := range line[:min(free, len(line))] {
		want = append(want, sq.Occupant{OrderID: e.OrderID, RequestID: e.RequestID, ContainerID: e.ContainerID, Seq: h.nextSeq, AdmittedAt: at})
		h.nextSeq++
		delete(h.waiting, e.OrderID)
	}
	got := h.q.Admit(at)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Admit (limit %d, %d holders, %d waiting) = %+v, want %+v", h.limit, len(h.holders), len(line), got, want)
	}
	h.holders = append(h.holders, want...)
}

func (h *sqmHarness) leave(t *rapid.T) {
	var c string
	if len(h.holders) == 0 || rapid.IntRange(0, 3).Draw(t, "stranger") == 0 {
		c = rapid.SampledFrom([]string{"C-nobody", "C-o1", ""}).Draw(t, "container")
	} else {
		c = rapid.SampledFrom(h.holders).Draw(t, "occupant").ContainerID
	}
	i := slices.IndexFunc(h.holders, func(o sq.Occupant) bool { return o.ContainerID == c })
	before := h.q.Snapshot()
	if got := h.q.Leave(c); got != (i >= 0) {
		t.Fatalf("Leave(%q) = %v, the container holds a slot = %v", c, got, i >= 0)
	}
	if i < 0 {
		h.unchanged(t, "Leave of a container without a slot", before)
		return
	}
	h.holders = slices.Delete(h.holders, i, i+1)
}

func (h *sqmHarness) drop(t *rapid.T) {
	id := rapid.SampledFrom(sqmOrders).Draw(t, "order")
	known, before := h.known(id), h.q.Snapshot()
	if got := h.q.Drop(id); got != known {
		t.Fatalf("Drop(%s) = %v with the order known = %v", id, got, known)
	}
	if !known {
		h.unchanged(t, "Drop of an unknown order", before)
		return
	}
	delete(h.waiting, id)
	h.holders = slices.DeleteFunc(h.holders, func(o sq.Occupant) bool { return o.OrderID == id })
}

func (h *sqmHarness) setLimit(t *rapid.T) {
	h.limit = rapid.IntRange(0, 3).Draw(t, "limit")
	h.q.SetBufferLimit(h.limit) // a lowered limit never evicts: holders stay until they leave
}

// observe compares every read with the model.
func (h *sqmHarness) observe(t *rapid.T) {
	if h.q.StationID() != "ST1" || h.q.BufferLimit() != h.limit || h.q.Occupied() != len(h.holders) || h.q.Version() != 0 {
		t.Fatalf("queue %s limit %d occupied %d version %d, model limit %d occupied %d", h.q.StationID(), h.q.BufferLimit(),
			h.q.Occupied(), h.q.Version(), h.limit, len(h.holders))
	}
	if got := h.q.Occupants(); !reflect.DeepEqual(got, h.holders) && (len(got) > 0 || len(h.holders) > 0) {
		t.Fatalf("Occupants() = %+v, model %+v", got, h.holders)
	}
	if got, want := h.q.Waiting(), h.sorted(); !reflect.DeepEqual(got, want) && (len(got) > 0 || len(want) > 0) {
		t.Fatalf("Waiting() = %+v, model %+v", got, want)
	}
	h.observePositions(t)
}

// observePositions: a holder's position is its place in admission order; a waiting or absent container has none.
func (h *sqmHarness) observePositions(t *rapid.T) {
	for i, o := range h.holders {
		if p := h.q.Position(o.ContainerID); p != i+1 {
			t.Fatalf("Position(%s) = %d, want %d (admission order)", o.ContainerID, p, i+1)
		}
	}
	for _, e := range h.waiting {
		if p := h.q.Position(e.ContainerID); p != 0 {
			t.Fatalf("Position(%s) of a waiting entry = %d, want 0", e.ContainerID, p)
		}
	}
	if h.q.Position("C-nobody") != 0 {
		t.Fatalf("Position of an absent container is not 0")
	}
}

// check is the invariant action: the reads match the model, the snapshot is a copy, Restore(Snapshot()) is the
// identity and answers the same reads.
func (h *sqmHarness) check(t *rapid.T) {
	h.observe(t)
	s := h.q.Snapshot()
	if s.NextSeq != h.nextSeq || s.StationID != "ST1" || s.BufferLimit != h.limit {
		t.Fatalf("snapshot %+v, model next seq %d limit %d", s, h.nextSeq, h.limit)
	}
	if len(s.Occupants) > 0 {
		s.Occupants[0].OrderID = "SCRIBBLED"
	}
	if len(s.Waiting) > 0 {
		s.Waiting[0].OrderID = "SCRIBBLED"
	}
	if slices.ContainsFunc(h.q.Occupants(), func(o sq.Occupant) bool { return o.OrderID == "SCRIBBLED" }) ||
		slices.ContainsFunc(h.q.Waiting(), func(e sq.Entry) bool { return e.OrderID == "SCRIBBLED" }) {
		t.Fatalf("Snapshot() aliases the queue")
	}
	r := sq.Restore(h.q.Snapshot())
	if !reflect.DeepEqual(r.Snapshot(), h.q.Snapshot()) || !reflect.DeepEqual(r.Waiting(), h.q.Waiting()) {
		t.Fatalf("Restore(Snapshot()) is not the identity")
	}
}

func (h *sqmHarness) states() []string {
	var out []string
	switch {
	case len(h.holders) == 0 && len(h.waiting) == 0:
		out = append(out, "empty")
	case len(h.holders) > h.limit:
		out = append(out, "overLimit") // the limit was lowered below the holders
	case len(h.holders) == h.limit && len(h.waiting) > 0:
		out = append(out, "fullWithWaiting")
	}
	if len(h.holders) > 1 {
		out = append(out, "severalHolders")
	}
	if h.limit == 0 && len(h.waiting) > 0 {
		out = append(out, "closedWithWaiting")
	}
	return out
}

func runStationQueueModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapid.IntRange(0, 3).Draw(t, "initial limit")
		h := &sqmHarness{q: sq.New("ST1", limit), cov: cov, limit: limit, waiting: map[string]sq.Entry{}, nextSeq: 1}
		h.check(t)
		cov.repeat(t, map[string]func(*rapid.T){"join": h.join, "admit": h.admit, "leave": h.leave, "drop": h.drop,
			"setLimit": h.setLimit, "observe": h.observe}, h.check, h.states)
	})
}

// TestStationQueueModelProp: Join, Admit, Leave, Drop and SetBufferLimit in any order keep the queue equal to a
// model: a slot is granted only while holders are below the limit (a lowered limit never evicts), the best waiting
// entries (URGENT, due time, readiness, order id) are admitted first with the next admission number and the admission
// time, an order is never in the queue twice, refused commands (a known order joining, an unknown container leaving,
// an unknown order dropped) change nothing, positions follow admission, and Snapshot/Restore round-trips.
func TestStationQueueModelProp(t *testing.T) { runStationQueueModel(t, nil) }

// TestStationQueueModelPropCoverage: the generator runs every command and reaches the empty queue, several holders,
// a full station with arrivals waiting, a limit lowered below the holders and a closed (limit 0) station with arrivals.
func TestStationQueueModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runStationQueueModel(t, cov)
	cov.require(t, "empty", "severalHolders", "fullWithWaiting", "overLimit", "closedWithWaiting")
}
