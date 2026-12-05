package arearestriction

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	binding = Binding{FleetID: "fleet-1", AreaID: "zone-a"}
	via     = &InitiatedBy{Via: "mcp", ProposalID: "p-1", ApprovedBy: "bob", AgentID: "agent-7"}
)

func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

// base is a restriction as Request leaves it, in the given status.
func base(status Status) State {
	v := *via
	return State{
		RestrictionID: "r-1", Area: "pick-zone", LocationCodes: []string{"A-01", "A-02"}, Binding: binding,
		Status: status, Reason: "jam", RequestedBy: "alice", RequestedAt: t0, EpisodeAt: t0, CloseEpisode: 1,
		InitiatedBy: &v, LiftedBy: "carol",
	}
}

func in(status Status) *AreaRestriction { return Rehydrate(base(status)) }

func requested(t *testing.T) *AreaRestriction {
	t.Helper()
	r, _, err := Request("r-1", "pick-zone", []string{"A-01", "A-02"}, binding, "jam", "alice", nil, t0)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// one asserts exactly one event of type T and returns it.
func one[T any](t *testing.T, events []any) T {
	t.Helper()
	var zero T
	if len(events) != 1 {
		t.Fatalf("want one %T, got %v", zero, events)
	}
	got, ok := events[0].(T)
	if !ok {
		t.Fatalf("want %T, got %T", zero, events[0])
	}
	return got
}

func unchanged(t *testing.T, r *AreaRestriction, before State) {
	t.Helper()
	if !reflect.DeepEqual(r.State(), before) {
		t.Fatalf("state changed:\n got %+v\nwant %+v", r.State(), before)
	}
}

func runes(n int) string { return strings.Repeat("é", n) }

var allStatuses = []Status{Requested, Cleared, Lifting, Lifted}
