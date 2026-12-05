package usecases_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	tr "github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

type unitKey struct{}

// keyedUoW marks the context of every unit of work it opens.
type keyedUoW struct{ ports.UnitOfWork }

func (u keyedUoW) Do(c context.Context, fn func(context.Context) error) error {
	return u.UnitOfWork.Do(c, func(c context.Context) error { return fn(context.WithValue(c, unitKey{}, true)) })
}

// spyRestrictions records, per operation, whether it ran with a unit of work's context.
type spyRestrictions struct {
	ports.Restrictions
	inUnit, outside map[string]int
}

func (s *spyRestrictions) note(c context.Context, op string) {
	if c.Value(unitKey{}) != nil {
		s.inUnit[op]++
		return
	}
	s.outside[op]++
}

func (s *spyRestrictions) Get(c context.Context, id string) (arearestriction.State, error) {
	s.note(c, "Get")
	return s.Restrictions.Get(c, id)
}

func (s *spyRestrictions) Open(c context.Context) ([]arearestriction.State, error) {
	s.note(c, "Open")
	return s.Restrictions.Open(c)
}

func (s *spyRestrictions) OpenByArea(c context.Context, area string) (arearestriction.State, error) {
	s.note(c, "OpenByArea")
	return s.Restrictions.OpenByArea(c, area)
}

func (s *spyRestrictions) Insert(c context.Context, st arearestriction.State) error {
	s.note(c, "Insert")
	return s.Restrictions.Insert(c, st)
}

func (s *spyRestrictions) Save(c context.Context, st arearestriction.State) error {
	s.note(c, "Save")
	return s.Restrictions.Save(c, st)
}

func (s *spyRestrictions) reset() { s.inUnit, s.outside = map[string]int{}, map[string]int{} }

// keyedService is a service over the area floor whose restrictions repository tells where it was called from.
func keyedService(t *testing.T, amr func(*memory.Amr) ports.AmrClient) (*usecases.Service, *spyRestrictions, *memory.Amr, *memory.Clock) {
	t.Helper()
	s := memory.NewStore()
	spy := &spyRestrictions{Restrictions: memory.NewRestrictions(s)}
	spy.reset()
	a, clock := memory.NewAmr(), memory.NewClock(t0)
	if amr == nil {
		amr = func(a *memory.Amr) ports.AmrClient { return a }
	}
	l := areaFloor(t, area("DECANT-ZONE", "fa-decant", decant), area("PACK-ZONE", "fa-pack", pack))
	svc, err := usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{UoW: keyedUoW{memory.NewUnitOfWork(s)}, Lock: memory.FlowLock{},
		Requests: memory.NewRequests(s), Orders: memory.NewOrders(s), Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
		Capacities: memory.NewCapacities(s), Units: memory.NewUnits(s), Commands: memory.NewCommands(s), Restrictions: spy,
		Inbox: memory.NewInbox(s), Sink: memory.NewEvents(s), Asrs: memory.NewAsrs(), Amr: amr(a), Clock: clock, IDs: memory.NewIDs("u"),
		Metrics: &memory.Metrics{}, Kick: &memory.Kicker{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return svc, spy, a, clock
}

func TestTheRestrictionRepositoryIsUsedWithTheUnitsContextByTheWrites(t *testing.T) {
	svc, spy, _, _ := keyedService(t, nil)
	if _, err := svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"Get": 1, "OpenByArea": 1, "Insert": 1, "Open": 0}; !sameCounts(spy.inUnit, want) || len(spy.outside) != 0 {
		t.Fatalf("a request: in unit %v, outside %v", spy.inUnit, spy.outside)
	}
	spy.reset()
	if _, err := svc.LiftRestriction(ctx, "r-1", "supervisor-1", nil); err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"Get": 2, "Save": 1}; !sameCounts(spy.inUnit, want) || len(spy.outside) != 0 {
		t.Fatalf("a lift: in unit %v, outside %v", spy.inUnit, spy.outside)
	}
	spy.reset()
	_, _ = svc.RequestTransport(ctx, tr.Request{ID: "rq-1", ContainerID: "TOTE-1", Source: "ST1", Destination: pack, Purpose: tr.PurposeOutbound,
		Priority: tr.PriorityNormal, DueBy: t0.Add(time.Hour)})
	if want := map[string]int{"Open": 1}; !sameCounts(spy.inUnit, want) || len(spy.outside) != 0 {
		t.Fatalf("a request for transport: in unit %v, outside %v", spy.inUnit, spy.outside)
	}
}

func TestTheReadsOfTheRestrictionsRunOutsideAnyUnitOfWork(t *testing.T) {
	svc, spy, _, _ := keyedService(t, nil)
	if _, err := svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	spy.reset()
	_, _ = svc.Restriction(ctx, "r-1")
	_, _ = svc.OpenRestrictions(ctx)
	_, _ = svc.PreviewRestriction(ctx, "PACK-ZONE")
	want := map[string]int{"Get": 1, "Open": 1, "OpenByArea": 1}
	if !sameCounts(spy.outside, want) || len(spy.inUnit) != 0 {
		t.Fatalf("reads: outside %v, in unit %v", spy.outside, spy.inUnit)
	}
}

func sameCounts(got, want map[string]int) bool {
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	for k, v := range got {
		if want[k] != v {
			return false
		}
	}
	return true
}
