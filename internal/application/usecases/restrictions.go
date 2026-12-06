package usecases

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
)

// RestrictionRequest is a supervisor's request. Normalized trims every string, as the transport request does.
type RestrictionRequest struct {
	ID, Area, Reason, RequestedBy string
	InitiatedBy                   *arearestriction.InitiatedBy
}

// Normalized trims every string of the request.
func (r RestrictionRequest) Normalized() RestrictionRequest {
	r.ID, r.Area = strings.TrimSpace(r.ID), strings.TrimSpace(r.Area)
	r.Reason, r.RequestedBy = strings.TrimSpace(r.Reason), strings.TrimSpace(r.RequestedBy)
	return r
}

// Validate answers ErrInvalidRestriction for an id (longer than 100 runes), an area or a requester (longer than 128)
// that is blank or holds a control character, and for a reason that is blank or longer than 200 runes.
func (r RestrictionRequest) Validate() error { return r.validate(true) }

// validate is the one place that owns the rules of a request; a dry run has no id to check unless the caller gave one.
func (r RestrictionRequest) validate(withID bool) error {
	for _, f := range []struct {
		name, v string
		limit   int
		skip    bool
	}{{"restriction_id", r.ID, arearestriction.MaxRestrictionIDLength, !withID}, {"area", r.Area, arearestriction.MaxIDLength, false},
		{"requested_by", r.RequestedBy, arearestriction.MaxIDLength, false}} {
		if f.skip {
			continue
		}
		if err := checkName(f.name, f.v, f.limit); err != nil {
			return err
		}
	}
	if n := utf8.RuneCountInString(r.Reason); n < 1 || n > arearestriction.MaxReasonLength {
		return fmt.Errorf("%w: reason must be 1 to %d characters", ErrInvalidRestriction, arearestriction.MaxReasonLength)
	}
	return nil
}

func checkName(name, v string, limit int) error {
	if n := utf8.RuneCountInString(v); n < 1 || n > limit {
		return fmt.Errorf("%w: %s must be 1 to %d characters", ErrInvalidRestriction, name, limit)
	}
	if strings.ContainsFunc(v, unicode.IsControl) {
		return fmt.Errorf("%w: %s must not contain control characters", ErrInvalidRestriction, name)
	}
	return nil
}

// RestrictionView is what REST and the agent tools show: location vocabulary only (no fleet or fleet-area id).
type RestrictionView struct {
	RestrictionID, Area           string
	LocationCodes                 []string
	Status                        arearestriction.Status
	Stalled                       bool
	Cause                         arearestriction.Cause
	Reason, RequestedBy, LiftedBy string
	RequestedAt, ClearedAt        time.Time
	LiftRequestedAt, LiftedAt     time.Time
	StalledAt                     time.Time
	CloseAttempts, ReopenAttempts int
	CloseError, ReopenError       string // the refusal code or "unreachable"; "" once accepted
}

func restrictionView(s arearestriction.State) RestrictionView {
	return RestrictionView{RestrictionID: s.RestrictionID, Area: s.Area, LocationCodes: s.LocationCodes,
		Status: s.Status, Stalled: s.Stalled, Cause: s.StallCause, Reason: s.Reason, RequestedBy: s.RequestedBy,
		LiftedBy: s.LiftedBy, RequestedAt: s.RequestedAt, ClearedAt: s.ClearedAt, LiftRequestedAt: s.LiftRequestedAt,
		LiftedAt: s.LiftedAt, StalledAt: s.StalledAt, CloseAttempts: s.Close.Count, ReopenAttempts: s.Reopen.Count,
		CloseError: s.Close.LastError, ReopenError: s.Reopen.LastError}
}

// RequestRestriction records a restriction and applies the flow policy from REQUESTED on. A retry of the same id
// with the same request answers the restriction's current view and changes nothing.
func (s *Service) RequestRestriction(ctx context.Context, req RestrictionRequest) (RestrictionView, error) {
	req = req.Normalized()
	if err := req.Validate(); err != nil {
		return RestrictionView{}, err
	}
	a, ok := s.l.Area(req.Area)
	if !ok {
		return RestrictionView{}, ErrUnknownArea
	}
	var view RestrictionView
	err := s.write(ctx, func(ctx context.Context) error {
		st, err := s.d.Restrictions.Get(ctx, req.ID)
		if err == nil {
			if st.Area != req.Area || st.Reason != req.Reason || st.RequestedBy != req.RequestedBy {
				return ErrRestrictionConflict
			}
			view = restrictionView(st)
			return nil
		}
		if !errors.Is(err, ports.ErrNotFound) {
			return err
		}
		view, err = s.newFlow(ctx).open(req, a)
		return err
	})
	return view, err
}

// open records a new restriction of the area, asks the accepted legs inside it to cancel and commits.
func (f *flow) open(req RestrictionRequest, a layout.Area) (RestrictionView, error) {
	_, err := f.s.d.Restrictions.OpenByArea(f.ctx, a.Name)
	if err == nil {
		return RestrictionView{}, ErrAreaAlreadyRestricted
	}
	if !errors.Is(err, ports.ErrNotFound) {
		return RestrictionView{}, err
	}
	r, evs, err := arearestriction.Request(req.ID, a.Name, a.LocationCodes, arearestriction.Binding{FleetID: a.Amr.FleetID, AreaID: a.Amr.AreaID},
		req.Reason, req.RequestedBy, req.InitiatedBy, f.now)
	if err != nil {
		return RestrictionView{}, fmt.Errorf("%w: %w", ErrInvalidRestriction, err)
	}
	if err := f.s.d.Restrictions.Insert(f.ctx, r.State()); err != nil {
		if errors.Is(err, ports.ErrDuplicate) {
			return RestrictionView{}, ErrAreaAlreadyRestricted
		}
		return RestrictionView{}, err
	}
	f.events = append(f.events, evs...)
	if _, err := f.restrictArea(a); err != nil {
		return RestrictionView{}, err
	}
	if err := f.commit(); err != nil {
		return RestrictionView{}, err
	}
	return restrictionView(r.State()), nil
}

// LiftRestriction asks to lift an open restriction; a LIFTING or LIFTED one answers its view and changes nothing.
func (s *Service) LiftRestriction(ctx context.Context, id, requestedBy string, via *arearestriction.InitiatedBy) (RestrictionView, error) {
	id, requestedBy = strings.TrimSpace(id), strings.TrimSpace(requestedBy)
	if err := checkName("requested_by", requestedBy, arearestriction.MaxIDLength); err != nil {
		return RestrictionView{}, err
	}
	var view RestrictionView
	err := s.write(ctx, func(ctx context.Context) error {
		st, err := s.d.Restrictions.Get(ctx, id)
		if errors.Is(err, ports.ErrNotFound) {
			return ErrRestrictionNotFound
		}
		if err != nil {
			return err
		}
		if st.Status == arearestriction.Lifting || st.Status == arearestriction.Lifted {
			view = restrictionView(st)
			return nil
		}
		f := s.newFlow(ctx)
		r, err := f.restriction(id)
		if err != nil {
			return err
		}
		// A lift raises nothing: the fact is published when the producer confirms the reopening.
		if _, err := r.Lift(requestedBy, via, f.now); err != nil {
			return err // the requester is valid: the stored row is not, which is no fault of the caller
		}
		view = restrictionView(r.State())
		return f.commit()
	})
	return view, err
}

// Restriction is the read of one restriction.
func (s *Service) Restriction(ctx context.Context, id string) (RestrictionView, error) {
	st, err := s.d.Restrictions.Get(ctx, id)
	if errors.Is(err, ports.ErrNotFound) {
		return RestrictionView{}, ErrRestrictionNotFound
	}
	if err != nil {
		return RestrictionView{}, err
	}
	return restrictionView(st), nil
}

// OpenRestrictions lists the restrictions that are not LIFTED, in area-name order.
func (s *Service) OpenRestrictions(ctx context.Context) ([]RestrictionView, error) {
	open, err := s.d.Restrictions.Open(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]RestrictionView, 0, len(open))
	for _, st := range open {
		views = append(views, restrictionView(st))
	}
	return views, nil
}

// RestrictionPreview is the dry run of a request (the agent tools): what the policy would do now.
type RestrictionPreview struct {
	Area          string
	LocationCodes []string
	Open          *RestrictionView
	LegsToCancel  int
	LegsHeld      int
}

// PreviewRestriction reads what the restriction of the request would do now: how many accepted legs it would ask to
// cancel and how many legs the dispatcher would hold. It reads only, and it refuses what RequestRestriction refuses,
// in the same order (the invalid request, then the unknown area); the id is checked only when the request names one.
func (s *Service) PreviewRestriction(ctx context.Context, req RestrictionRequest) (RestrictionPreview, error) {
	req = req.Normalized()
	if err := req.validate(req.ID != ""); err != nil {
		return RestrictionPreview{}, err
	}
	a, ok := s.l.Area(req.Area)
	if !ok {
		return RestrictionPreview{}, ErrUnknownArea
	}
	p := RestrictionPreview{Area: a.Name, LocationCodes: a.LocationCodes}
	st, err := s.d.Restrictions.OpenByArea(ctx, a.Name)
	if err == nil {
		v := restrictionView(st)
		p.Open = &v
	} else if !errors.Is(err, ports.ErrNotFound) {
		return RestrictionPreview{}, err
	}
	open, err := s.d.Orders.Open(ctx)
	if err != nil {
		return RestrictionPreview{}, err
	}
	for _, o := range open {
		cur, ok := o.Current()
		if !ok || !legEndsInArea(a, cur.From, cur.To) {
			continue
		}
		if cur.Status == transportorder.LegPending {
			p.LegsHeld++
		} else if _, asked := o.CancelForArea(s.now()); asked { // Open answers copies: the repository keeps its own
			p.LegsToCancel++
		}
	}
	return p, nil
}
