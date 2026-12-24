package mcp

import (
	"time"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

// restrictionPayload is an area restriction as the tools show it: the area name and its location codes only, never a
// fleet id or a fleet area id. The optional fields appear only when set.
type restrictionPayload struct {
	RestrictionID   string     `json:"restrictionId"`
	Area            string     `json:"area"`
	LocationCodes   []string   `json:"locationCodes"`
	Status          string     `json:"status"`
	Stalled         bool       `json:"stalled"`
	StallCause      string     `json:"stallCause,omitempty"`
	Reason          string     `json:"reason"`
	RequestedBy     string     `json:"requestedBy"`
	RequestedAt     time.Time  `json:"requestedAt"`
	ClearedAt       *time.Time `json:"clearedAt,omitempty"`
	LiftRequestedAt *time.Time `json:"liftRequestedAt,omitempty"`
	LiftedAt        *time.Time `json:"liftedAt,omitempty"`
	LiftedBy        string     `json:"liftedBy,omitempty"`
	CloseAttempts   int        `json:"closeAttempts"`
	ReopenAttempts  int        `json:"reopenAttempts"`
	CloseError      string     `json:"closeError,omitempty"`
	ReopenError     string     `json:"reopenError,omitempty"`
}

// proposalPayload is what a request would do now: the dry run's answer.
type proposalPayload struct {
	Area            string              `json:"area"`
	LocationCodes   []string            `json:"location_codes"`
	Open            *restrictionPayload `json:"open"`
	LegsToCancel    int                 `json:"legs_to_cancel"`
	LegsHeld        int                 `json:"legs_held"`
	RequestsRefused bool                `json:"requests_refused"`
}

// areaToolOutput is the answer of both restriction tools: a dry run carries the proposal (a request) or the
// restriction as it is now (a lift), an execution carries the restriction.
type areaToolOutput struct {
	DryRun      bool                `json:"dry_run"`
	Proposal    *proposalPayload    `json:"proposal,omitempty"`
	Restriction *restrictionPayload `json:"restriction,omitempty"`
}

func toRestriction(v usecases.RestrictionView) *restrictionPayload {
	return &restrictionPayload{RestrictionID: v.RestrictionID, Area: v.Area, LocationCodes: codesOf(v.LocationCodes),
		Status: string(v.Status), Stalled: v.Stalled, StallCause: string(v.Cause), Reason: v.Reason, RequestedBy: v.RequestedBy,
		RequestedAt: v.RequestedAt.UTC(), ClearedAt: opt(v.ClearedAt), LiftRequestedAt: opt(v.LiftRequestedAt), LiftedAt: opt(v.LiftedAt),
		LiftedBy: v.LiftedBy, CloseAttempts: v.CloseAttempts, ReopenAttempts: v.ReopenAttempts, CloseError: v.CloseError,
		ReopenError: v.ReopenError}
}

func toProposal(p usecases.RestrictionPreview) *proposalPayload {
	out := &proposalPayload{Area: p.Area, LocationCodes: codesOf(p.LocationCodes), LegsToCancel: p.LegsToCancel, LegsHeld: p.LegsHeld,
		RequestsRefused: true}
	if p.Open != nil {
		out.Open = toRestriction(*p.Open)
	}
	return out
}

// codesOf copies the codes and never answers null: the output schema says array.
func codesOf(codes []string) []string { return append([]string{}, codes...) }
