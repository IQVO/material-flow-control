// Package arearestriction is the AreaRestriction aggregate: a supervisor's request to keep automation out of an
// automation area so a person may enter. It is not a safety function: a person is protected by the robot's own
// safety-rated scanner and stop circuit. The package imports the standard library only; places travel as codes.
package arearestriction

import (
	"errors"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"
)

// Status is where a restriction stands.
type Status string

// The four statuses: REQUESTED -> CLEARED -> LIFTING -> LIFTED; CLEARED reverts to REQUESTED.
const (
	Requested Status = "REQUESTED"
	Cleared   Status = "CLEARED"
	Lifting   Status = "LIFTING"
	Lifted    Status = "LIFTED"
)

// Cause is why a restriction is stalled (the cause of AreaRestrictionStalled on the wire).
type Cause string

// The four causes of a stall.
const (
	CauseClearanceStalled    Cause = "CLEARANCE_STALLED"
	CauseProducerRefused     Cause = "PRODUCER_REFUSED"
	CauseProducerUnreachable Cause = "PRODUCER_UNREACHABLE"
	CauseLiftUnconfirmed     Cause = "LIFT_UNCONFIRMED"
)

// Binding is the fleet area a restriction closes: the layout's one AMR fleet and an area of its map.
type Binding struct{ FleetID, AreaID string }

// InitiatedBy attributes a write that arrived through an agent surface; nil for a write over REST. It is data
// on the events, never a CloudEvents extension.
type InitiatedBy struct{ Via, ProposalID, ApprovedBy, AgentID string }

// State is the persisted form of a restriction.
type State struct {
	RestrictionID, Area string
	LocationCodes       []string
	Binding             Binding
	Status              Status
	Reason, RequestedBy string
	RequestedAt         time.Time
	ClearedAt           time.Time
	Stalled             bool
	StallCause          Cause
	StalledAt           time.Time
	LiftRequestedAt     time.Time
	LiftedBy            string
	LiftedAt            time.Time
	InitiatedBy         *InitiatedBy
	// CloseEpisode numbers the closes of the area: 1 on Request, one more on every return from CLEARED to
	// REQUESTED. The close key carries it, so a re-close is a call the producer has never seen.
	CloseEpisode int
	// EpisodeAt is when the current close episode began (the request, or the last return to REQUESTED): the
	// close deadline counts from it.
	EpisodeAt     time.Time
	Close, Reopen Attempt
	Version       int64
}

var (
	// ErrInvalid answers a request with a bad argument, and every command of an aggregate rehydrated from a
	// state with a blank id or an unknown status (the commands that return no error change nothing).
	ErrInvalid = errors.New("invalid area restriction")
	// ErrAlreadyRestricted is answered by the use case that finds an open restriction on the area.
	ErrAlreadyRestricted = errors.New("the automation area already has an open restriction")
)

const (
	// MaxIDLength is the longest restriction id, area, requester or lifter, in runes.
	MaxIDLength = 128
	// MaxReasonLength is the longest reason, in runes.
	MaxReasonLength = 200
	// MaxRestrictionIDLength is the longest restriction id, in runes: the id is the stem of the closure id sent to
	// the producer (the id, a dash and the episode), which refuses one over 128 characters for good.
	MaxRestrictionIDLength = 100
)

// AreaRestriction is the aggregate.
type AreaRestriction struct{ s State }

// Request creates a restriction: REQUESTED, raising AreaRestricted.
func Request(id, area string, codes []string, b Binding, reason, requestedBy string, via *InitiatedBy, at time.Time) (*AreaRestriction, []any, error) {
	if !validRequest(id, area, codes, b, reason, requestedBy, at) {
		return nil, nil, ErrInvalid
	}
	at = at.UTC()
	r := &AreaRestriction{s: State{
		RestrictionID: id, Area: area, LocationCodes: append([]string{}, codes...), Binding: b,
		Status: Requested, Reason: reason, RequestedBy: requestedBy, RequestedAt: at, EpisodeAt: at,
		CloseEpisode: 1, InitiatedBy: copyVia(via),
	}}
	return r, []any{AreaRestricted{
		RestrictionID: id, Area: area, Reason: reason, RequestedBy: requestedBy,
		LocationCodes: r.codes(), InitiatedBy: copyVia(via), At: at,
	}}, nil
}

func validRequest(id, area string, codes []string, b Binding, reason, requestedBy string, at time.Time) bool {
	if !identifier(id) {
		return false
	}
	if utf8.RuneCountInString(id) > MaxRestrictionIDLength {
		return false
	}
	if !identifier(area) {
		return false
	}
	if !identifier(requestedBy) {
		return false
	}
	if !within(reason, MaxReasonLength) {
		return false
	}
	if !within(b.FleetID, MaxIDLength) {
		return false
	}
	if !within(b.AreaID, MaxIDLength) {
		return false
	}
	if len(codes) == 0 {
		return false
	}
	return !at.IsZero()
}

// within reports whether s is not blank and at most max runes.
func within(s string, limit int) bool {
	if utf8.RuneCountInString(s) > limit {
		return false
	}
	for _, c := range s {
		if !unicode.IsSpace(c) {
			return true
		}
	}
	return false
}

// identifier is within MaxIDLength and holds no control character.
func identifier(s string) bool {
	if !within(s, MaxIDLength) {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// Rehydrate rebuilds a restriction from its persisted state (deep copied). It never fails: a blank id or a
// status outside the four answers an aggregate whose Lift returns ErrInvalid and whose other commands change
// nothing.
func Rehydrate(s State) *AreaRestriction {
	s.LocationCodes = append([]string{}, s.LocationCodes...)
	s.InitiatedBy = copyVia(s.InitiatedBy)
	return &AreaRestriction{s: s}
}

// State returns a deep copy of the persisted form.
func (r *AreaRestriction) State() State { return Rehydrate(r.s).s }

// CloseKey is the idempotency key of the close call of the current episode: a producer that has seen it answers
// the same, so a reverted restriction re-closes under a new one.
func (s State) CloseKey() string {
	return "close-area-" + s.RestrictionID + "-" + strconv.Itoa(s.CloseEpisode)
}

// ClosureID is the id of the producer's closure of the current episode: the restriction id, a dash and the episode
// (ar-1-1 for the first). A closure the producer saw reopened cannot be requested again under its id, so a new
// episode asks for a new closure; a retried close keeps its id, and the reopen names the closure of the episode.
func (s State) ClosureID() string {
	return s.RestrictionID + "-" + strconv.Itoa(s.CloseEpisode)
}

// ReopenKey is the idempotency key of the reopen call: a restriction is lifted once, so it carries no episode.
func (s State) ReopenKey() string { return "reopen-area-" + s.RestrictionID }

// Status is the current status.
func (r *AreaRestriction) Status() Status { return r.s.Status }

// Open reports whether the restriction is not LIFTED.
func (r *AreaRestriction) Open() bool { return r.s.Status != Lifted }

// Closing reports whether the restriction is REQUESTED: the area is to be closed.
func (r *AreaRestriction) Closing() bool { return r.s.Status == Requested }

// Reopening reports whether the restriction is LIFTING: the area is to be reopened.
func (r *AreaRestriction) Reopening() bool { return r.s.Status == Lifting }

// usable reports whether the aggregate has an id and one of the four statuses.
func (r *AreaRestriction) usable() bool {
	if r.s.RestrictionID == "" {
		return false
	}
	if r.s.Status == Requested {
		return true
	}
	if r.s.Status == Cleared {
		return true
	}
	if r.s.Status == Lifting {
		return true
	}
	return r.s.Status == Lifted
}

// Lift asks to reopen the area: from REQUESTED or CLEARED to LIFTING, raising nothing (the lift is published
// when the producer confirmed the reopening). A stall of the earlier status ends here: LIFTING can stall once.
func (r *AreaRestriction) Lift(requestedBy string, via *InitiatedBy, at time.Time) ([]any, error) {
	if !r.usable() {
		return nil, ErrInvalid
	}
	if !identifier(requestedBy) {
		return nil, ErrInvalid
	}
	if at.IsZero() {
		return nil, ErrInvalid
	}
	if r.s.Status != Requested && r.s.Status != Cleared {
		return nil, nil
	}
	r.s.Status = Lifting
	r.s.LiftRequestedAt = at.UTC()
	r.s.LiftedBy = requestedBy
	r.s.InitiatedBy = copyVia(via)
	r.clearStall()
	return nil, nil
}

// BoundClosed records that the bound area reported closed: REQUESTED to CLEARED.
func (r *AreaRestriction) BoundClosed(at time.Time) []any {
	if !r.usable() {
		return nil
	}
	if r.s.Status != Requested {
		return nil
	}
	at = at.UTC()
	r.s.Status = Cleared
	r.s.ClearedAt = at
	r.clearStall()
	return []any{AreaClearedForEntry{RestrictionID: r.s.RestrictionID, Area: r.s.Area, LocationCodes: r.codes(), At: at}}
}

// BoundReverted records that the bound area is no longer closed: CLEARED back to REQUESTED, a new close episode.
func (r *AreaRestriction) BoundReverted(at time.Time) []any {
	if !r.usable() {
		return nil
	}
	if r.s.Status != Cleared {
		return nil
	}
	return r.revert(at.UTC())
}

// BoundReopened records that the bound area reopened: LIFTING to LIFTED; CLEARED back to REQUESTED; a REQUESTED
// restriction whose close the producer accepted is closed again under a new close episode, without an
// AreaEntryRevoked (entry was never cleared) and with its stall, if any, over.
func (r *AreaRestriction) BoundReopened(at time.Time) []any {
	if !r.usable() {
		return nil
	}
	at = at.UTC()
	if r.s.Status == Lifting {
		r.s.Status = Lifted
		r.s.LiftedAt = at
		return []any{AreaRestrictionLifted{
			RestrictionID: r.s.RestrictionID, Area: r.s.Area, LiftedBy: r.s.LiftedBy,
			LocationCodes: r.codes(), InitiatedBy: copyVia(r.s.InitiatedBy), At: at,
		}}
	}
	if r.s.Status == Cleared {
		return r.revert(at)
	}
	if r.s.Status == Requested && !r.s.Close.AcceptedAt.IsZero() {
		r.newEpisode(at)
		r.clearStall()
	}
	return nil
}

// BoundStalled records that the producer's clearance stalled: once per REQUESTED period.
func (r *AreaRestriction) BoundStalled(at time.Time) []any {
	if !r.usable() {
		return nil
	}
	if r.s.Status != Requested {
		return nil
	}
	return r.stall(at.UTC(), CauseClearanceStalled)
}

// revert returns a CLEARED restriction to REQUESTED under a new close episode: the close attempt starts over
// (its count keeps counting, its last call is forgotten) so the next call is due at once and carries a key the
// producer has never seen.
func (r *AreaRestriction) revert(at time.Time) []any {
	r.s.Status = Requested
	r.newEpisode(at)
	return []any{AreaEntryRevoked{RestrictionID: r.s.RestrictionID, Area: r.s.Area, LocationCodes: r.codes(), At: at}}
}

// newEpisode starts the next close episode of a REQUESTED restriction.
func (r *AreaRestriction) newEpisode(at time.Time) {
	r.s.CloseEpisode++
	r.s.EpisodeAt = at
	r.s.Close = Attempt{Count: r.s.Close.Count}
}

// stall marks the restriction stalled unless it already is, and returns the one event of the period.
func (r *AreaRestriction) stall(at time.Time, cause Cause) []any {
	if r.s.Stalled {
		return nil
	}
	r.s.Stalled = true
	r.s.StallCause = cause
	r.s.StalledAt = at
	return []any{AreaRestrictionStalled{RestrictionID: r.s.RestrictionID, Area: r.s.Area, Cause: cause, LocationCodes: r.codes(), At: at}}
}

func (r *AreaRestriction) clearStall() {
	r.s.Stalled = false
	r.s.StallCause = ""
	r.s.StalledAt = time.Time{}
}

func (r *AreaRestriction) codes() []string { return append([]string{}, r.s.LocationCodes...) }

func copyVia(v *InitiatedBy) *InitiatedBy {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}
