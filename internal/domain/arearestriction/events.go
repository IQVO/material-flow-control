package arearestriction

import "time"

// AreaRestricted is raised when a restriction is requested.
type AreaRestricted struct {
	RestrictionID, Area, Reason, RequestedBy string
	LocationCodes                            []string
	InitiatedBy                              *InitiatedBy
	At                                       time.Time
}

// AreaClearedForEntry is raised when the bound fleet area reported closed: the fleet controller holds no
// reservation there and sends no robot there. It is not a safety function.
type AreaClearedForEntry struct {
	RestrictionID, Area string
	LocationCodes       []string
	At                  time.Time
}

// AreaEntryRevoked is raised when a cleared area is no longer closed: a person told it was clear must be told
// it no longer is.
type AreaEntryRevoked struct {
	RestrictionID, Area string
	LocationCodes       []string
	At                  time.Time
}

// AreaRestrictionStalled is raised once per stalled period of a restriction.
type AreaRestrictionStalled struct {
	RestrictionID, Area string
	Cause               Cause
	LocationCodes       []string
	At                  time.Time
}

// AreaRestrictionLifted is raised when the producer confirmed the reopening of the area.
type AreaRestrictionLifted struct {
	RestrictionID, Area, LiftedBy string
	LocationCodes                 []string
	InitiatedBy                   *InitiatedBy
	At                            time.Time
}
