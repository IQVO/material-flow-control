package memory_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

var rctx = context.Background()

func restriction(id, area string, status ar.Status) ar.State {
	return ar.State{RestrictionID: id, Area: area, LocationCodes: []string{"A-01", "A-02"}, Binding: ar.Binding{FleetID: "f-1", AreaID: "z-1"},
		Status: status, Reason: "jam", RequestedBy: "alice", RequestedAt: t0, CloseEpisode: 2, EpisodeAt: t0.Add(time.Minute),
		InitiatedBy: &ar.InitiatedBy{Via: "mcp", ProposalID: "p-1", ApprovedBy: "bob", AgentID: "agent-7"},
		Close:       ar.Attempt{Count: 3, LastAt: t0, LastOutcome: ar.AnswerAccepted, AcceptedAt: t0}}
}

func TestARestrictionRoundTripsEveryFieldAndGainsAVersion(t *testing.T) {
	r := memory.NewRestrictions(memory.NewStore())
	in := restriction("r-1", "pick", ar.Requested)
	if err := r.Insert(rctx, in); err != nil {
		t.Fatal(err)
	}
	want := in
	want.Version = 1
	got, err := r.Get(rctx, "r-1")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Get = %+v %v\nwant %+v", got, err, want)
	}
	if _, err := r.Get(rctx, "nope"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("unknown id = %v", err)
	}
}

func TestInsertRefusesAnExistingIDAndASecondOpenRestrictionOfTheArea(t *testing.T) {
	r := memory.NewRestrictions(memory.NewStore())
	if err := r.Insert(rctx, restriction("r-1", "pick", ar.Requested)); err != nil {
		t.Fatal(err)
	}
	if err := r.Insert(rctx, restriction("r-1", "other", ar.Requested)); !errors.Is(err, ports.ErrDuplicate) {
		t.Fatalf("same id = %v", err)
	}
	if err := r.Insert(rctx, restriction("r-2", "pick", ar.Cleared)); !errors.Is(err, ports.ErrDuplicate) {
		t.Fatalf("same area = %v", err)
	}
	if err := r.Insert(rctx, restriction("r-3", "other", ar.Requested)); err != nil {
		t.Fatalf("another area = %v", err)
	}
}

func ids(states []ar.State) []string {
	out := []string{}
	for _, s := range states {
		out = append(out, s.RestrictionID)
	}
	return out
}

func TestOpenListsTheOpenRestrictionsInAreaOrderAndOpenByAreaFindsOne(t *testing.T) {
	r := memory.NewRestrictions(memory.NewStore())
	for _, s := range []ar.State{restriction("r-b", "b-area", ar.Requested), restriction("r-l", "c-area", ar.Lifted),
		restriction("r-a", "a-area", ar.Lifting), restriction("r-c", "C-area", ar.Cleared)} {
		if err := r.Insert(rctx, s); err != nil {
			t.Fatal(err)
		}
	}
	open, err := r.Open(rctx)
	if want := []string{"r-c", "r-a", "r-b"}; err != nil || !reflect.DeepEqual(ids(open), want) {
		t.Fatalf("Open = %v %v, want %v", ids(open), err, want)
	}
	got, err := r.OpenByArea(rctx, "b-area")
	if err != nil || got.RestrictionID != "r-b" {
		t.Fatalf("OpenByArea = %+v %v", got, err)
	}
	if _, err := r.OpenByArea(rctx, "c-area"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("a lifted area = %v", err)
	}
	if _, err := r.OpenByArea(rctx, "nowhere"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("unknown area = %v", err)
	}
	if none, err := memory.NewRestrictions(memory.NewStore()).Open(rctx); err != nil || len(none) != 0 {
		t.Fatalf("empty Open = %v %v", none, err)
	}
}

func TestSaveStoresTheStateAndAnAreaFreesWhenLifted(t *testing.T) {
	r := memory.NewRestrictions(memory.NewStore())
	if err := r.Save(rctx, restriction("r-1", "pick", ar.Requested)); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("Save of an unknown id = %v", err)
	}
	if err := r.Insert(rctx, restriction("r-1", "pick", ar.Requested)); err != nil {
		t.Fatal(err)
	}
	got, _ := r.Get(rctx, "r-1")
	got.Status, got.LiftedAt = ar.Lifted, t0.Add(time.Hour)
	if err := r.Save(rctx, got); err != nil {
		t.Fatal(err)
	}
	saved, _ := r.Get(rctx, "r-1")
	if saved.Version != 2 || saved.Status != ar.Lifted || !saved.LiftedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("saved = %+v", saved)
	}
	if err := r.Insert(rctx, restriction("r-2", "pick", ar.Requested)); err != nil {
		t.Fatalf("a new open restriction after the lift = %v", err)
	}
	if open, _ := r.Open(rctx); !reflect.DeepEqual(ids(open), []string{"r-2"}) {
		t.Fatalf("Open = %v", ids(open))
	}
}

func TestFailNextRestrictionsFailsOneWriteOnce(t *testing.T) {
	s := memory.NewStore()
	r := memory.NewRestrictions(s)
	s.FailNext("restrictions")
	if err := r.Insert(rctx, restriction("r-1", "pick", ar.Requested)); !errors.Is(err, memory.ErrInjected) {
		t.Fatalf("armed Insert = %v", err)
	}
	if _, err := r.Get(rctx, "r-1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("a failed Insert stored the row: %v", err)
	}
	if err := r.Insert(rctx, restriction("r-1", "pick", ar.Requested)); err != nil {
		t.Fatalf("Insert after the injected failure = %v", err)
	}
	s.FailNext("restrictions")
	if err := r.Save(rctx, restriction("r-1", "pick", ar.Cleared)); !errors.Is(err, memory.ErrInjected) {
		t.Fatalf("armed Save = %v", err)
	}
	if err := r.Save(rctx, restriction("r-1", "pick", ar.Cleared)); err != nil {
		t.Fatalf("Save after the injected failure = %v", err)
	}
}

func TestARolledBackUnitOfWorkRestoresTheRestrictions(t *testing.T) {
	s := memory.NewStore()
	r, uow := memory.NewRestrictions(s), memory.NewUnitOfWork(s)
	if err := r.Insert(rctx, restriction("r-1", "pick", ar.Requested)); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := uow.Do(rctx, func(ctx context.Context) error {
		cur, _ := r.Get(ctx, "r-1")
		cur.Status = ar.Cleared
		if err := r.Save(ctx, cur); err != nil {
			return err
		}
		if err := r.Insert(ctx, restriction("r-2", "other", ar.Requested)); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Do = %v", err)
	}
	got, _ := r.Get(rctx, "r-1")
	if got.Status != ar.Requested || got.Version != 1 {
		t.Fatalf("r-1 after the rollback = %+v", got)
	}
	if _, err := r.Get(rctx, "r-2"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("r-2 after the rollback = %v", err)
	}
}

// What a caller holds is never the stored state: changing a returned or a passed list or pointer changes nothing
// stored, as after a database round trip.
func TestTheDoubleNeverSharesTheListsAndPointersOfAState(t *testing.T) {
	store := func(t *testing.T, use func(*memory.Restrictions, ar.State) error) (*memory.Restrictions, ar.State) {
		r := memory.NewRestrictions(memory.NewStore())
		in := restriction("r-1", "pick", ar.Requested)
		if err := r.Insert(rctx, in); err != nil {
			t.Fatal(err)
		}
		if use != nil {
			if err := use(r, in); err != nil {
				t.Fatal(err)
			}
		}
		return r, in
	}
	scribble := func(s *ar.State) {
		s.LocationCodes[0] = "changed"
		s.InitiatedBy.AgentID = "changed"
	}
	intact := func(t *testing.T, r *memory.Restrictions, what string) {
		t.Helper()
		got, err := r.Get(rctx, "r-1")
		if err != nil || got.LocationCodes[0] != "A-01" || got.InitiatedBy.AgentID != "agent-7" {
			t.Fatalf("%s changed the stored state: %+v %v", what, got, err)
		}
	}
	r, _ := store(t, nil)
	got, _ := r.Get(rctx, "r-1")
	scribble(&got)
	intact(t, r, "a state returned by Get")
	open, _ := r.Open(rctx)
	scribble(&open[0])
	intact(t, r, "a state returned by Open")
	byArea, _ := r.OpenByArea(rctx, "pick")
	scribble(&byArea)
	intact(t, r, "a state returned by OpenByArea")

	var passed ar.State
	r, passed = store(t, nil)
	scribble(&passed)
	intact(t, r, "the state passed to Insert")
	saved := restriction("r-1", "pick", ar.Cleared)
	if err := r.Save(rctx, saved); err != nil {
		t.Fatal(err)
	}
	scribble(&saved)
	intact(t, r, "the state passed to Save")
}

// An empty list stays empty and an absent one stays absent, the way the JSON snapshot of the table keeps them.
func TestTheDoubleKeepsAnEmptyAndAnAbsentListApart(t *testing.T) {
	r := memory.NewRestrictions(memory.NewStore())
	empty, absent := restriction("r-e", "a", ar.Requested), restriction("r-n", "b", ar.Requested)
	empty.LocationCodes, absent.LocationCodes = []string{}, nil
	for _, s := range []ar.State{empty, absent} {
		if err := r.Insert(rctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := r.Get(rctx, "r-e"); got.LocationCodes == nil || len(got.LocationCodes) != 0 {
		t.Fatalf("an empty list came back %#v", got.LocationCodes)
	}
	if got, _ := r.Get(rctx, "r-n"); got.LocationCodes != nil {
		t.Fatalf("an absent list came back %#v", got.LocationCodes)
	}
}

// The unique index of the table, in the double: Save cannot move a restriction onto an area that is open.
func TestSaveRefusesToMoveARestrictionOntoAnOpenArea(t *testing.T) {
	r := memory.NewRestrictions(memory.NewStore())
	for _, s := range []ar.State{restriction("r-1", "pick", ar.Requested), restriction("r-2", "pack", ar.Requested)} {
		if err := r.Insert(rctx, s); err != nil {
			t.Fatal(err)
		}
	}
	moved := restriction("r-2", "pick", ar.Requested)
	if err := r.Save(rctx, moved); !errors.Is(err, ports.ErrDuplicate) {
		t.Fatalf("Save onto an open area = %v, want ErrDuplicate", err)
	}
	if got, _ := r.Get(rctx, "r-2"); got.Area != "pack" || got.Version != 1 {
		t.Fatalf("a refused Save changed the row: %+v", got)
	}
	moved.Status = ar.Lifted
	if err := r.Save(rctx, moved); err != nil {
		t.Fatalf("a lifted restriction holds no area: %v", err)
	}
}
