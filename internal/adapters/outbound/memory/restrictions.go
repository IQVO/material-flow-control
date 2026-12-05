package memory

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// Restrictions is the in-memory ports.Restrictions.
type Restrictions struct{ s *Store }

func NewRestrictions(s *Store) *Restrictions { return &Restrictions{s: s} }

var _ ports.Restrictions = (*Restrictions)(nil)

// copyState detaches the slice and the pointer of a state from the caller's, as a database round trip does; an
// empty list stays empty and an absent one stays absent, as the JSON snapshot keeps them.
func copyState(s arearestriction.State) arearestriction.State {
	s.LocationCodes = slices.Clone(s.LocationCodes)
	if s.InitiatedBy != nil {
		v := *s.InitiatedBy
		s.InitiatedBy = &v
	}
	return s
}

func (r *Restrictions) Get(_ context.Context, id string) (arearestriction.State, error) {
	var s arearestriction.State
	var ok bool
	r.s.with(func(t *tables) { s, ok = t.restrictions[id] })
	if !ok {
		return arearestriction.State{}, ports.ErrNotFound
	}
	return copyState(s), nil
}

func (r *Restrictions) Open(_ context.Context) ([]arearestriction.State, error) {
	var out []arearestriction.State
	r.s.with(func(t *tables) {
		for _, s := range t.restrictions {
			if s.Status != arearestriction.Lifted {
				out = append(out, copyState(s))
			}
		}
	})
	sort.Slice(out, func(i, j int) bool { return strings.Compare(out[i].Area, out[j].Area) < 0 })
	return out, nil
}

func (r *Restrictions) OpenByArea(_ context.Context, area string) (arearestriction.State, error) {
	var found arearestriction.State
	var ok bool
	r.s.with(func(t *tables) {
		for _, s := range t.restrictions {
			if s.Area == area && s.Status != arearestriction.Lifted {
				found, ok = copyState(s), true
			}
		}
	})
	if !ok {
		return arearestriction.State{}, ports.ErrNotFound
	}
	return found, nil
}

func (r *Restrictions) Insert(_ context.Context, state arearestriction.State) error {
	if err := r.s.injected("restrictions"); err != nil {
		return err
	}
	var err error
	r.s.with(func(t *tables) {
		if _, dup := t.restrictions[state.RestrictionID]; dup {
			err = ports.ErrDuplicate
			return
		}
		for _, s := range t.restrictions {
			if s.Area == state.Area && s.Status != arearestriction.Lifted {
				err = ports.ErrDuplicate
				return
			}
		}
		stored := copyState(state)
		stored.Version++
		t.restrictions[stored.RestrictionID] = stored
	})
	return err
}

func (r *Restrictions) Save(_ context.Context, state arearestriction.State) error {
	if err := r.s.injected("restrictions"); err != nil {
		return err
	}
	var err error
	r.s.with(func(t *tables) {
		if _, ok := t.restrictions[state.RestrictionID]; !ok {
			err = ports.ErrNotFound
			return
		}
		if state.Status != arearestriction.Lifted {
			for id, s := range t.restrictions {
				if id != state.RestrictionID && s.Area == state.Area && s.Status != arearestriction.Lifted {
					err = ports.ErrDuplicate
					return
				}
			}
		}
		stored := copyState(state)
		stored.Version++
		t.restrictions[stored.RestrictionID] = stored
	})
	return err
}
