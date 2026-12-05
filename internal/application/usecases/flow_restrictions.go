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
