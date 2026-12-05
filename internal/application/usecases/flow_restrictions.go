package usecases

import (
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// keepRestriction puts an already-loaded restriction in the working set: commit saves it.
func (f *flow) keepRestriction(r *arearestriction.AreaRestriction) *arearestriction.AreaRestriction {
	f.restrictions[r.State().RestrictionID] = r
	return r
}

// restriction answers the working set's restriction, else loads and rehydrates it (ports.ErrNotFound when the
// id is unknown).
func (f *flow) restriction(id string) (*arearestriction.AreaRestriction, error) {
	if r, ok := f.restrictions[id]; ok {
		return r, nil
	}
	st, err := f.s.d.Restrictions.Get(f.ctx, id)
	if err != nil {
		return nil, err
	}
	return f.keepRestriction(arearestriction.Rehydrate(st)), nil
}

// saveRestrictions persists the restrictions the flow kept, by id.
func (f *flow) saveRestrictions() error {
	for _, id := range sortedKeys(f.restrictions) {
		if err := f.s.d.Restrictions.Save(f.ctx, f.restrictions[id].State()); err != nil {
			return err
		}
	}
	return nil
}

// restartClocks gives back the leg clock of every open order whose current leg has an end in the area: the time the
// leg waited for the restriction is not counted against it. Nothing else of the order changes.
func (f *flow) restartClocks(areaName string) error {
	a, _ := f.s.l.Area(areaName) // an area the layout no longer names has no places: no leg is in it
	open, err := f.s.d.Orders.Open(f.ctx)
	if err != nil {
		return err
	}
	for _, o := range open {
		cur, _ := o.Current()
		if !legEndsInArea(a, cur.From, cur.To) {
			continue
		}
		o.RestartClock(f.now)
		f.keep(o)
	}
	return nil
}
