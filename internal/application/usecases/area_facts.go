package usecases

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// The four traffic-area facts of amr-fleet-control drive the open restriction of the layout area bound to the
// fact's (fleet, area). The correlation is by area: the fact's closure id is never compared with the
// restriction's (another caller's closure of the same area clears this context's restriction too). The fact's
// own time and its handoff point and robot lists are read, never applied: the time of every change is this
// context's clock, and no robot or handoff point leaves this context.

// OnTrafficAreaClosed clears the restriction of the bound area for entry (REQUESTED to CLEARED).
func (s *Service) OnTrafficAreaClosed(ctx context.Context, eventID, eventType string, f facts.TrafficAreaClosed) error {
	return s.consume(ctx, eventID, eventType, func(ctx context.Context) error {
		return s.areaFact(ctx, eventType, f.FleetID, f.AreaID, (*arearestriction.AreaRestriction).BoundClosed)
	})
}

// OnTrafficAreaClosureReverted revokes the entry clearance of the bound area (CLEARED back to REQUESTED).
func (s *Service) OnTrafficAreaClosureReverted(ctx context.Context, eventID, eventType string, f facts.TrafficAreaClosureReverted) error {
	return s.consume(ctx, eventID, eventType, func(ctx context.Context) error {
		return s.areaFact(ctx, eventType, f.FleetID, f.AreaID, (*arearestriction.AreaRestriction).BoundReverted)
	})
}

// OnTrafficAreaReopened lifts a LIFTING restriction, revokes a CLEARED one and closes a REQUESTED one again when
// its close was accepted.
func (s *Service) OnTrafficAreaReopened(ctx context.Context, eventID, eventType string, f facts.TrafficAreaReopened) error {
	return s.consume(ctx, eventID, eventType, func(ctx context.Context) error {
		return s.areaFact(ctx, eventType, f.FleetID, f.AreaID, (*arearestriction.AreaRestriction).BoundReopened)
	})
}

// OnTrafficAreaClearanceStalled stalls a REQUESTED restriction (cause CLEARANCE_STALLED), once per period.
func (s *Service) OnTrafficAreaClearanceStalled(ctx context.Context, eventID, eventType string, f facts.TrafficAreaClearanceStalled) error {
	return s.consume(ctx, eventID, eventType, func(ctx context.Context) error {
		return s.areaFact(ctx, eventType, f.FleetID, f.AreaID, (*arearestriction.AreaRestriction).BoundStalled)
	})
}

// areaFact applies one traffic-area fact to the OPEN restriction of the layout area bound to (fleetID, areaID),
// at this context's clock, in the unit of work the inbox claim opened. An unbound area and an area without an
// open restriction are skipped (the claim commits: a redelivery is a no-op). A restriction the fact lifts gives
// back the leg clocks of the legs that waited in its area. A fact that changes nothing saves nothing.
func (s *Service) areaFact(ctx context.Context, eventType, fleetID, areaID string, apply func(r *arearestriction.AreaRestriction, at time.Time) []any) error {
	area, ok := s.l.AreaByBinding(fleetID, areaID)
	if !ok {
		s.skip(ctx, eventType, "unknown area binding", fleetID+"/"+areaID)
		return nil
	}
	fl := s.newFlow(ctx)
	st, err := s.d.Restrictions.OpenByArea(ctx, area.Name)
	if errors.Is(err, ports.ErrNotFound) {
		s.skip(ctx, eventType, "no open restriction", area.Name)
		return nil
	}
	if err != nil {
		return err
	}
	r := arearestriction.Rehydrate(st)
	was := r.State()
	evs := apply(r, fl.now)
	// A fact that changed nothing leaves the row alone; what decides is the state, not the events (a reopening after
	// an accepted close starts a new close episode and raises nothing, and an event is always a change of state).
	if !reflect.DeepEqual(was, r.State()) {
		fl.keepRestriction(r)
	}
	fl.events = append(fl.events, evs...)
	if liftedIn(evs) {
		if err := fl.restartClocks(area.Name); err != nil {
			return err
		}
	}
	return fl.commit()
}

// liftedIn reports whether the events hold an AreaRestrictionLifted.
func liftedIn(events []any) bool {
	for _, ev := range events {
		if _, ok := ev.(arearestriction.AreaRestrictionLifted); ok {
			return true
		}
	}
	return false
}
