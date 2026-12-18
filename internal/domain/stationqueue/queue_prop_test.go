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

// queueHarness drives a real queue next to a model of who is waiting and who holds a slot.
type queueHarness struct {
	t       *rapid.T
	q       *sq.Queue
	limit   int
	waiting map[string]sq.Entry // by order id
	holders []string            // order ids holding a slot, in admission order
	tick    int
	lastSeq int64
}

func (h *queueHarness) at() time.Time { h.tick++; return t0.Add(time.Duration(h.tick) * time.Second) }

// sqpKey is the admission order of decision D11, spelled out independently of the implementation: URGENT before
// NORMAL, earlier due time, earlier readiness, order id.
func sqpKey(a, b sq.Entry) int {
	ra, rb := 1, 1
	if a.Priority == tr.PriorityUrgent {
		ra = 0
	}
	if b.Priority == tr.PriorityUrgent {
		rb = 0
	}
	if c := cmp.Compare(ra, rb); c != 0 {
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

func (h *queueHarness) join(t *rapid.T) {
	id := rapid.SampledFrom([]string{"o1", "o2", "o3", "o4", "o5", "o6", "o7"}).Draw(t, "order")
	e := sq.Entry{OrderID: id, RequestID: "rq-" + id, ContainerID: "C-" + id,
		Priority: rapid.SampledFrom([]tr.Priority{tr.PriorityNormal, tr.PriorityUrgent}).Draw(t, "priority"),
		DueBy:    t0.Add(time.Duration(rapid.IntRange(0, 3).Draw(t, "due")) * time.Hour),
		ReadyAt:  t0.Add(time.Duration(rapid.IntRange(0, 3).Draw(t, "ready")) * time.Minute)}
	_, waits := h.waiting[id]
	known := waits || slices.Contains(h.holders, id)
	if got := h.q.Join(e); got == known {
		t.Fatalf("Join(%s) = %v with the order known = %v", id, got, known)
	}
	if !known {
		h.waiting[id] = e
	}
}

func (h *queueHarness) admit(t *rapid.T) {
	free := max(h.limit-len(h.holders), 0)
	var all []sq.Entry
	for _, e := range h.waiting {
		all = append(all, e)
	}
	slices.SortFunc(all, sqpKey)
	want := all[:min(free, len(all))]
	got := h.q.Admit(h.at())
	if len(got) != len(want) {
		t.Fatalf("Admit granted %d slots, want min(free %d, waiting %d) = %d", len(got), free, len(all), len(want))
	}
	for i, o := range got {
		if o.OrderID != want[i].OrderID || o.ContainerID != want[i].ContainerID || o.RequestID != want[i].RequestID {
			t.Fatalf("Admit #%d = %s, want %s (the best waiting entry first)", i, o.OrderID, want[i].OrderID)
		}
		if o.Seq <= h.lastSeq {
			t.Fatalf("Seq %d does not grow past %d", o.Seq, h.lastSeq)
		}
		h.lastSeq = o.Seq
		delete(h.waiting, o.OrderID)
		h.holders = append(h.holders, o.OrderID)
	}
}

func (h *queueHarness) leave(t *rapid.T) {
	occ := h.q.Occupants()
	if len(occ) == 0 || rapid.Bool().Draw(t, "unknown") {
		if h.q.Leave("C-nobody") {
			t.Fatalf("Leave of a container that holds no slot freed one")
		}
		return
	}
	o := rapid.SampledFrom(occ).Draw(t, "occupant")
	if !h.q.Leave(o.ContainerID) {
		t.Fatalf("Leave(%s) of an occupant failed", o.ContainerID)
	}
	h.holders = slices.DeleteFunc(h.holders, func(id string) bool { return id == o.OrderID })
}

func (h *queueHarness) drop(t *rapid.T) {
	id := rapid.SampledFrom([]string{"o1", "o2", "o3", "o4", "o5", "o6", "o7"}).Draw(t, "order")
	_, waits := h.waiting[id]
	known := waits || slices.Contains(h.holders, id)
	if got := h.q.Drop(id); got != known {
		t.Fatalf("Drop(%s) = %v with the order known = %v", id, got, known)
	}
	delete(h.waiting, id)
	h.holders = slices.DeleteFunc(h.holders, func(o string) bool { return o == id })
}

func (h *queueHarness) setLimit(t *rapid.T) {
	h.limit = rapid.IntRange(0, 4).Draw(t, "limit")
	h.q.SetBufferLimit(h.limit)
}

func (h *queueHarness) check(*rapid.T) {
	t := h.t
	occ := h.q.Occupants()
	if len(occ) != len(h.holders) || h.q.Occupied() != len(h.holders) || h.q.BufferLimit() != h.limit {
		t.Fatalf("occupants = %d, model %d (limit %d, model %d)", len(occ), len(h.holders), h.q.BufferLimit(), h.limit)
	}
	for i, o := range occ {
		if o.OrderID != h.holders[i] {
			t.Fatalf("occupant %d = %s, model %s", i, o.OrderID, h.holders[i])
		}
		if h.q.Position(o.ContainerID) != i+1 {
			t.Fatalf("Position(%s) = %d, want %d", o.ContainerID, h.q.Position(o.ContainerID), i+1)
		}
	}
	if h.q.Position("C-nobody") != 0 {
		t.Fatalf("Position of an absent container is not 0")
	}
	w := h.q.Waiting()
	if len(w) != len(h.waiting) || !slices.IsSortedFunc(w, sqpKey) {
		t.Fatalf("Waiting() = %+v, model %d entries, sorted %v", w, len(h.waiting), slices.IsSortedFunc(w, sqpKey))
	}
	h.checkSnapshot()
}

func (h *queueHarness) checkSnapshot() {
	s := h.q.Snapshot()
	if len(s.Occupants) > 0 {
		s.Occupants[0].OrderID = "SCRIBBLED"
	}
	if len(s.Waiting) > 0 {
		s.Waiting[0].OrderID = "SCRIBBLED"
	}
	for _, o := range h.q.Occupants() {
		if o.OrderID == "SCRIBBLED" {
			h.t.Fatalf("Snapshot() aliases the occupants")
		}
	}
	for _, e := range h.q.Waiting() {
		if e.OrderID == "SCRIBBLED" {
			h.t.Fatalf("Snapshot() aliases the waiting entries")
		}
	}
	if r := sq.Restore(h.q.Snapshot()); !reflect.DeepEqual(r.Snapshot(), h.q.Snapshot()) {
		h.t.Fatalf("Restore(Snapshot()) is not the identity")
	}
}

// TestStationQueueModelProp: Join, Admit, Leave, Drop and SetBufferLimit in any order keep the queue equal to a
// model: a slot is granted only while occupants are below the limit (a lowered limit never evicts), the best waiting
// entries (URGENT, due time, readiness, order id) are admitted first, an order is never in the queue twice, admission
// numbers only grow, positions follow admission, and Snapshot/Restore round-trips.
func TestStationQueueModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapid.IntRange(0, 4).Draw(t, "initial limit")
		h := &queueHarness{t: t, q: sq.New("ST1", limit), limit: limit, waiting: map[string]sq.Entry{}}
		h.check(t)
		t.Repeat(map[string]func(*rapid.T){"join": h.join, "admit": h.admit, "leave": h.leave, "drop": h.drop, "setLimit": h.setLimit, "": h.check})
	})
}
