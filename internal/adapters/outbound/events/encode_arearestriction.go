package events

import (
	"fmt"
	"time"

	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// The area restriction facts (apis/asyncapi.yaml, ADR 0003 amendment). Subject and Kafka key = the automation
// area's name. Location vocabulary only: a location code or an area name, never a robot, node, leg, port or
// handoff point, and no fleet identifier.

type initiatedBy struct {
	Via        string `json:"via"`
	ProposalID string `json:"proposal_id,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
	AgentID    string `json:"agent_id,omitempty"`
}

type areaRestricted struct {
	RestrictionID string       `json:"restriction_id"`
	Area          string       `json:"area"`
	LocationCodes []string     `json:"location_codes"`
	Reason        string       `json:"reason"`
	RequestedBy   string       `json:"requested_by"`
	InitiatedBy   *initiatedBy `json:"initiated_by,omitempty"`
	RestrictedAt  time.Time    `json:"restricted_at"`
}

type areaClearedForEntry struct {
	RestrictionID string    `json:"restriction_id"`
	Area          string    `json:"area"`
	LocationCodes []string  `json:"location_codes"`
	ClearedAt     time.Time `json:"cleared_at"`
}

type areaEntryRevoked struct {
	RestrictionID string    `json:"restriction_id"`
	Area          string    `json:"area"`
	LocationCodes []string  `json:"location_codes"`
	RevokedAt     time.Time `json:"revoked_at"`
}

type areaRestrictionStalled struct {
	RestrictionID string    `json:"restriction_id"`
	Area          string    `json:"area"`
	Cause         string    `json:"cause"`
	LocationCodes []string  `json:"location_codes"`
	StalledAt     time.Time `json:"stalled_at"`
}

type areaRestrictionLifted struct {
	RestrictionID string       `json:"restriction_id"`
	Area          string       `json:"area"`
	LiftedBy      string       `json:"lifted_by,omitempty"`
	LocationCodes []string     `json:"location_codes"`
	InitiatedBy   *initiatedBy `json:"initiated_by,omitempty"`
	LiftedAt      time.Time    `json:"lifted_at"`
}

const entityAreaRestriction = "arearestriction"

func describeAreaRestriction(e any) (occurrence, error) {
	switch ev := e.(type) {
	case arearestriction.AreaRestricted:
		return occurrence{entityAreaRestriction, "AreaRestricted", ev.Area, ev.At, areaRestricted{ev.RestrictionID, ev.Area,
			codes(ev.LocationCodes), ev.Reason, ev.RequestedBy, attribution(ev.InitiatedBy), ev.At.UTC()}}, nil
	case arearestriction.AreaClearedForEntry:
		return occurrence{entityAreaRestriction, "AreaClearedForEntry", ev.Area, ev.At, areaClearedForEntry{ev.RestrictionID, ev.Area,
			codes(ev.LocationCodes), ev.At.UTC()}}, nil
	case arearestriction.AreaEntryRevoked:
		return occurrence{entityAreaRestriction, "AreaEntryRevoked", ev.Area, ev.At, areaEntryRevoked{ev.RestrictionID, ev.Area,
			codes(ev.LocationCodes), ev.At.UTC()}}, nil
	case arearestriction.AreaRestrictionStalled:
		return occurrence{entityAreaRestriction, "AreaRestrictionStalled", ev.Area, ev.At, areaRestrictionStalled{ev.RestrictionID, ev.Area,
			string(ev.Cause), codes(ev.LocationCodes), ev.At.UTC()}}, nil
	case arearestriction.AreaRestrictionLifted:
		return occurrence{entityAreaRestriction, "AreaRestrictionLifted", ev.Area, ev.At, areaRestrictionLifted{ev.RestrictionID, ev.Area,
			ev.LiftedBy, codes(ev.LocationCodes), attribution(ev.InitiatedBy), ev.At.UTC()}}, nil
	default:
		return occurrence{}, fmt.Errorf("events: no CloudEvents encoder for %T", e)
	}
}

// codes is never nil: a nil list would encode as null.
func codes(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func attribution(v *arearestriction.InitiatedBy) *initiatedBy {
	if v == nil {
		return nil
	}
	return &initiatedBy{v.Via, v.ProposalID, v.ApprovedBy, v.AgentID}
}
