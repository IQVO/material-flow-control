//go:build integration

package postgres_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/ports"
	ar "github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func fullRestriction(id, area string, status ar.Status) ar.State {
	s := restrictionIn(id, area, status)
	s.ClearedAt, s.Stalled, s.StallCause, s.StalledAt = tn, true, ar.CauseProducerRefused, tn.Add(time.Minute)
	s.LiftRequestedAt, s.LiftedBy, s.LiftedAt = tn.Add(2*time.Minute), "carol", tn.Add(3*time.Minute)
	s.Reopen = ar.Attempt{Count: 1, LastAt: tn, LastOutcome: ar.AnswerFinal, LastError: "refused", AcceptedAt: tn, RefusedForGood: true}
	s.Close.LastError, s.Close.AcceptedAt, s.Close.RefusedForGood, s.Version = "none", tn, true, 7
	return s
}

type restrictionAnswer struct {
	Got, ByArea ar.State
	Open        []ar.State
	Lost        []bool
}

func restrictionRoundTrip(t *testing.T, r repos) any {
	ok(t, r.restrictions.Insert(bg, fullRestriction("r-b", "b-area", ar.Requested)))
	ok(t, r.restrictions.Insert(bg, fullRestriction("r-a", "a-area", ar.Lifting)))
	dupID := r.restrictions.Insert(bg, fullRestriction("r-a", "z-area", ar.Requested))
	dupArea := r.restrictions.Insert(bg, fullRestriction("r-z", "a-area", ar.Requested))
	cur := must(r.restrictions.Get(bg, "r-a"))(t)
	ok(t, r.restrictions.Save(bg, cur))
	_, e1 := r.restrictions.Get(bg, "nope")
	_, e2 := r.restrictions.OpenByArea(bg, "nope")
	e3 := r.restrictions.Save(bg, fullRestriction("nope", "n", ar.Requested))
	return []any{restrictionAnswer{Got: must(r.restrictions.Get(bg, "r-a"))(t), ByArea: must(r.restrictions.OpenByArea(bg, "b-area"))(t),
		Open: must(r.restrictions.Open(bg))(t)}, errors.Is(dupID, ports.ErrDuplicate), errors.Is(dupArea, ports.ErrDuplicate),
		errors.Is(e1, ports.ErrNotFound), errors.Is(e2, ports.ErrNotFound), errors.Is(e3, ports.ErrNotFound)}
}

func TestARestrictionKeepsEverySnapshotField(t *testing.T) {
	in := fullRestriction("r-a", "a-area", ar.Lifting)
	nonZero(t, "arearestriction.State", reflect.ValueOf(in))
	a, b := in, fullRestriction("r-b", "b-area", ar.Requested)
	a.Version, b.Version = in.Version+2, in.Version+1
	want := []any{restrictionAnswer{Got: a, ByArea: b, Open: []ar.State{a, b}}, true, true, true, true, true}
	oracle(t, "restriction round trip", want, restrictionRoundTrip)
}
