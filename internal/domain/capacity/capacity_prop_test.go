package capacity_test

import (
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/IQVO/material-flow-control/internal/domain/capacity"
)

func capNonNeg(v int) int { return max(v, 0) }

// capCount draws any count a producer might send, negative ones included (D17: every count clamps to 0).
func capCount() *rapid.Generator[int] { return rapid.IntRange(-20, 200) }

// TestAsrsSnapshotMathProp: whatever counts asrs-control sends, the snapshot has no negative count, capacity per hour
// is units available times the per-unit rate, and the status is UNAVAILABLE without an available unit, DEGRADED with
// fewer available than total, else AVAILABLE.
func TestAsrsSnapshotMathProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		total, avail, open, per := capCount().Draw(t, "total"), capCount().Draw(t, "available"), capCount().Draw(t, "open"), rapid.IntRange(0, 120).Draw(t, "perUnitHour")
		s := capacity.Asrs("ASRS1", total, avail, open, per, t0)
		want := capacity.StatusAvailable
		switch {
		case capNonNeg(avail) == 0:
			want = capacity.StatusUnavailable
		case capNonNeg(avail) < capNonNeg(total):
			want = capacity.StatusDegraded
		}
		if s.Kind != capacity.KindAsrs || s.ID != "ASRS1" || !s.MeasuredAt.Equal(t0) || s.Status != want || s.UnitsTotal != capNonNeg(total) ||
			s.UnitsAvailable != capNonNeg(avail) || s.OpenWork != capNonNeg(open) || s.CapacityPerHour != capNonNeg(avail)*per ||
			s.BufferLimit != 0 || s.Occupied != 0 || s.QueueDepth != 0 || s.Subject() != "ASRS/ASRS1" {
			t.Fatalf("Asrs(%d,%d,%d,%d) = %+v, want status %s", total, avail, open, per, s, want)
		}
	})
}

// TestFleetSnapshotMathProp: the fleet is UNAVAILABLE exactly when no robot is online (whatever is available),
// DEGRADED with fewer robots available than exist, else AVAILABLE; open work is queued plus active legs, each clamped.
func TestFleetSnapshotMathProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		total, online, avail := capCount().Draw(t, "total"), capCount().Draw(t, "online"), capCount().Draw(t, "available")
		queued, active, per := capCount().Draw(t, "queued"), capCount().Draw(t, "active"), rapid.IntRange(0, 120).Draw(t, "perRobotHour")
		s := capacity.Fleet("AMR1", total, online, avail, queued, active, per, t0)
		want := capacity.StatusAvailable
		switch {
		case online <= 0:
			want = capacity.StatusUnavailable
		case capNonNeg(avail) < capNonNeg(total):
			want = capacity.StatusDegraded
		}
		if s.Kind != capacity.KindAmrFleet || s.Status != want || s.UnitsTotal != capNonNeg(total) || s.UnitsAvailable != capNonNeg(avail) ||
			s.OpenWork != capNonNeg(queued)+capNonNeg(active) || s.CapacityPerHour != capNonNeg(avail)*per || s.Subject() != "AMR_FLEET/AMR1" {
			t.Fatalf("Fleet(%d,%d,%d,%d,%d,%d) = %+v, want status %s", total, online, avail, queued, active, per, s, want)
		}
	})
}

// TestStationSnapshotMathProp: a station is DEGRADED exactly while arrivals wait upstream; free slots never go below 0
// (a lowered limit with more occupants than slots reads 0 free); open work is occupants plus waiting.
func TestStationSnapshotMathProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit, occupied, waiting := capCount().Draw(t, "limit"), capCount().Draw(t, "occupied"), capCount().Draw(t, "waiting")
		s := capacity.Station("ST1", limit, occupied, waiting, t0)
		want := capacity.StatusAvailable
		if capNonNeg(waiting) > 0 {
			want = capacity.StatusDegraded
		}
		l, o, w := capNonNeg(limit), capNonNeg(occupied), capNonNeg(waiting)
		if s.Kind != capacity.KindStation || s.Status != want || s.UnitsTotal != l || s.BufferLimit != l || s.Occupied != o || s.QueueDepth != w ||
			s.UnitsAvailable != capNonNeg(l-o) || s.OpenWork != o+w || s.Subject() != "STATION/ST1" {
			t.Fatalf("Station(%d,%d,%d) = %+v, want status %s", limit, occupied, waiting, s, want)
		}
	})
}

// capSameFields compares every published field, spelled out (everything but the measurement time).
func capSameFields(a, b capacity.Snapshot) bool {
	return a.Kind == b.Kind && a.ID == b.ID && a.UnitsTotal == b.UnitsTotal && a.UnitsAvailable == b.UnitsAvailable && a.OpenWork == b.OpenWork &&
		a.Status == b.Status && a.BufferLimit == b.BufferLimit && a.Occupied == b.Occupied && a.QueueDepth == b.QueueDepth && a.CapacityPerHour == b.CapacityPerHour
}

// TestChangedPublishesExactlyWhenAPublishedFieldChangedProp: the first snapshot is always published; a later one
// only when a published field differs (the measurement time alone never republishes); SameFacts is an equivalence
// that ignores MeasuredAt only.
func TestChangedPublishesExactlyWhenAPublishedFieldChangedProp(t *testing.T) {
	snap := func(t *rapid.T, label string) capacity.Snapshot {
		return capacity.Station("ST1", rapid.IntRange(0, 3).Draw(t, label+" limit"), rapid.IntRange(0, 3).Draw(t, label+" occupied"),
			rapid.IntRange(0, 2).Draw(t, label+" waiting"), t0.Add(time.Duration(rapid.IntRange(0, 5).Draw(t, label+" minutes"))*time.Minute))
	}
	rapid.Check(t, func(t *rapid.T) {
		prev, next := snap(t, "prev"), snap(t, "next")
		same := capSameFields(prev, next)
		if prev.SameFacts(next) != same || next.SameFacts(prev) != same || !prev.SameFacts(prev) {
			t.Fatalf("SameFacts(%+v, %+v) = %v, want %v", prev, next, prev.SameFacts(next), same)
		}
		ev, ok := capacity.Changed(prev, true, next)
		if ok == same || (ok && !ev.SameFacts(next)) || (ok && !ev.MeasuredAt.Equal(next.MeasuredAt)) {
			t.Fatalf("Changed(%+v, true, %+v) = %v, %v, want published %v", prev, next, ev, ok, !same)
		}
		if first, ok := capacity.Changed(prev, false, next); !ok || first.Snapshot != next {
			t.Fatalf("the first snapshot must always be published, got %v %v", first, ok)
		}
	})
}
