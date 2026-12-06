package usecases_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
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
	// blindToTheOpenArea answers OpenByArea "none": the open restriction committed after the read, and only the
	// repository's one-open-restriction-per-area guard still speaks.
	blindToTheOpenArea bool
	// failOpenAt makes the Nth Open call since reset answer errBoom (0: never).
	failOpenAt, openCalls int
	// failOpenByArea makes every OpenByArea answer errBoom.
	failOpenByArea bool
}

var errBoom = errors.New("boom")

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
	s.openCalls++
	if s.openCalls == s.failOpenAt {
		return nil, errBoom
	}
	return s.Restrictions.Open(c)
}

func (s *spyRestrictions) OpenByArea(c context.Context, area string) (arearestriction.State, error) {
	s.note(c, "OpenByArea")
	if s.failOpenByArea {
		return arearestriction.State{}, errBoom
	}
	if s.blindToTheOpenArea {
		return arearestriction.State{}, ports.ErrNotFound
	}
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

func (s *spyRestrictions) reset() {
	s.inUnit, s.outside, s.openCalls, s.failOpenAt = map[string]int{}, map[string]int{}, 0, 0
}

// keyed is a service over the area floor whose restrictions repository tells where it was called from.
type keyed struct {
	orders *ordersSpy
	svc    *usecases.Service
	spy    *spyRestrictions
	amr    *memory.Amr
	asrs   *memory.Asrs
	clock  *memory.Clock
	store  *memory.Store
	cmds   *memory.Commands
}

// ordersSpy fails the read of the open orders when told to, and tells where it was read from.
type ordersSpy struct {
	ports.TransportOrders
	failOpen bool
	// openInUnit and openOutside count the Open calls by where they ran from; afterOpen, when set, runs once the
	// list is read (before the caller gets it): what happens between the list and its use.
	openInUnit, openOutside int
	afterOpen               func()
}

func (o *ordersSpy) Open(c context.Context) ([]*transportorder.Order, error) {
	if c.Value(unitKey{}) != nil {
		o.openInUnit++
	} else {
		o.openOutside++
	}
	if o.failOpen {
		return nil, errBoom
	}
	open, err := o.TransportOrders.Open(c)
	if o.afterOpen != nil {
		o.afterOpen()
	}
	return open, err
}

func keyedService(t *testing.T, amr func(*memory.Amr) ports.AmrClient) *keyed {
	t.Helper()
	s := memory.NewStore()
	spy := &spyRestrictions{Restrictions: memory.NewRestrictions(s)}
	spy.reset()
	k := &keyed{spy: spy, amr: memory.NewAmr(), asrs: memory.NewAsrs(), clock: memory.NewClock(t0), store: s, cmds: memory.NewCommands(s), orders: &ordersSpy{TransportOrders: memory.NewOrders(s)}}
	if amr == nil {
		amr = func(a *memory.Amr) ports.AmrClient { return a }
	}
	l := areaFloor(t, area("DECANT-ZONE", "fa-decant", decant), area("PACK-ZONE", "fa-pack", pack))
	var err error
	k.svc, err = usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{UoW: keyedUoW{memory.NewUnitOfWork(s)}, Lock: memory.FlowLock{},
		Requests: memory.NewRequests(s), Orders: k.orders, Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
		Capacities: memory.NewCapacities(s), Units: memory.NewUnits(s), Commands: k.cmds, Restrictions: spy,
		Inbox: memory.NewInbox(s), Sink: memory.NewEvents(s), Asrs: k.asrs, Amr: amr(k.amr), Clock: k.clock, IDs: memory.NewIDs("u"),
		Metrics: &memory.Metrics{}, Kick: &memory.Kicker{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// request is an outbound transport request of a container from ST1 to dst.
func (k *keyed) request(id, container, dst string) error {
	_, err := k.svc.RequestTransport(ctx, tr.Request{ID: id, ContainerID: container, Source: "ST1", Destination: dst, Purpose: tr.PurposeOutbound,
		Priority: tr.PriorityNormal, DueBy: t0.Add(time.Hour)})
	return err
}

func TestTheRestrictionRepositoryIsUsedWithTheUnitsContextByTheWrites(t *testing.T) {
	k := keyedService(t, nil)
	svc, spy := k.svc, k.spy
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
	k := keyedService(t, nil)
	svc, spy := k.svc, k.spy
	if _, err := svc.RequestRestriction(ctx, restrictionRequest("r-1", "PACK-ZONE")); err != nil {
		t.Fatal(err)
	}
	spy.reset()
	_, _ = svc.Restriction(ctx, "r-1")
	_, _ = svc.OpenRestrictions(ctx)
	_, _ = svc.PreviewRestriction(ctx, restrictionRequest("", "PACK-ZONE"))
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

func TestARequestThatCannotReadTheRestrictionsRecordsNothing(t *testing.T) {
	k := keyedService(t, nil)
	k.spy.failOpenAt = 1
	if err := k.request("rq-1", "TOTE-1", pack); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := k.svc.Transport(ctx, "rq-1"); !errors.Is(err, usecases.ErrRequestNotFound) {
		t.Fatalf("the request was recorded: %v", err)
	}
}
