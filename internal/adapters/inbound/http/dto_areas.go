package http

import (
	"time"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

// areaRestrictionRequestBody is the body of POST /area-restrictions.
type areaRestrictionRequestBody struct {
	RestrictionID string `json:"restriction_id"`
	Area          string `json:"area"`
	Reason        string `json:"reason"`
	RequestedBy   string `json:"requested_by"`
}

// liftingRequestBody is the optional body of POST /area-restrictions/{restrictionId}/lifting.
type liftingRequestBody struct {
	RequestedBy string `json:"requested_by"`
}

// areaRestrictionDTO is the restriction as the REST view shows it: location vocabulary only (the area name and
// its location codes), never a fleet id, a fleet area id or a handoff point.
type areaRestrictionDTO struct {
	RestrictionID   string     `json:"restriction_id"`
	Area            string     `json:"area"`
	LocationCodes   []string   `json:"location_codes"`
	Status          string     `json:"status"`
	Stalled         bool       `json:"stalled"`
	Cause           string     `json:"stall_cause,omitempty"`
	Reason          string     `json:"reason"`
	RequestedBy     string     `json:"requested_by"`
	RequestedAt     time.Time  `json:"requested_at"`
	ClearedAt       *time.Time `json:"cleared_at,omitempty"`
	LiftRequestedAt *time.Time `json:"lift_requested_at,omitempty"`
	LiftedAt        *time.Time `json:"lifted_at,omitempty"`
	LiftedBy        string     `json:"lifted_by,omitempty"`
	CloseAttempts   int        `json:"close_attempts"`
	ReopenAttempts  int        `json:"reopen_attempts"`
	CloseError      string     `json:"close_error,omitempty"`
	ReopenError     string     `json:"reopen_error,omitempty"`
}

// areaRestrictionsDTO is the answer of GET /area-restrictions; the list is never null.
type areaRestrictionsDTO struct {
	AreaRestrictions []areaRestrictionDTO `json:"area_restrictions"`
}

func toRestriction(v usecases.RestrictionView) areaRestrictionDTO {
	return areaRestrictionDTO{RestrictionID: v.RestrictionID, Area: v.Area, LocationCodes: append([]string{}, v.LocationCodes...),
		Status: string(v.Status), Stalled: v.Stalled, Cause: string(v.Cause), Reason: v.Reason, RequestedBy: v.RequestedBy,
		RequestedAt: v.RequestedAt.UTC(), ClearedAt: optTime(v.ClearedAt), LiftRequestedAt: optTime(v.LiftRequestedAt),
		LiftedAt: optTime(v.LiftedAt), LiftedBy: v.LiftedBy, CloseAttempts: v.CloseAttempts, ReopenAttempts: v.ReopenAttempts,
		CloseError: v.CloseError, ReopenError: v.ReopenError}
}

func toRestrictions(views []usecases.RestrictionView) areaRestrictionsDTO {
	out := areaRestrictionsDTO{AreaRestrictions: make([]areaRestrictionDTO, 0, len(views))}
	for _, v := range views {
		out.AreaRestrictions = append(out.AreaRestrictions, toRestriction(v))
	}
	return out
}
