package arearestriction

import "time"

// Outcome classifies one subsystem call's answer for the bookkeeping.
type Outcome string

// The four outcomes of a call to the producer.
const (
	AnswerAccepted    Outcome = "ACCEPTED"
	AnswerRetryable   Outcome = "RETRYABLE"
	AnswerFinal       Outcome = "FINAL"
	AnswerUnreachable Outcome = "UNREACHABLE"
)

// Attempt is the bookkeeping of one direction of subsystem calls (close or reopen).
type Attempt struct {
	Count          int       // calls made
	LastAt         time.Time // the last call
	LastOutcome    Outcome   // the outcome of the last call ("" before the first)
	LastError      string    // the code of the last non-accepted answer; "" once accepted
	AcceptedAt     time.Time // the first accepted answer; zero until then
	RefusedForGood bool      // a FINAL refusal: no further call is made
}

// Due reports whether a call is wanted now: nothing accepted, nothing refused for good, and either no call
// yet or the interval passed since the last one.
func (a Attempt) Due(now time.Time, interval time.Duration) bool {
	if !a.AcceptedAt.IsZero() {
		return false
	}
	if a.RefusedForGood {
		return false
	}
	if a.LastAt.IsZero() {
		return true
	}
	return !now.Before(a.LastAt.Add(interval))
}

// known reports whether the outcome is one of the four.
func (o Outcome) known() bool {
	if o == AnswerAccepted {
		return true
	}
	if o == AnswerRetryable {
		return true
	}
	if o == AnswerFinal {
		return true
	}
	return o == AnswerUnreachable
}

// record notes one call's answer. An unknown outcome is not a call's answer and changes nothing.
func (a *Attempt) record(at time.Time, outcome Outcome, code string) {
	if !outcome.known() {
		return
	}
	a.Count++
	a.LastAt = at
	a.LastOutcome = outcome
	if outcome == AnswerAccepted {
		a.LastError = ""
		if a.AcceptedAt.IsZero() {
			a.AcceptedAt = at
		}
		return
	}
	a.LastError = code
	if outcome == AnswerFinal {
		a.RefusedForGood = true
	}
}

// CloseAnswer records one call to close the area, made under the close key of the given episode. An answer for
// another episode (the call was in flight while the area was bound, then reverted) belongs to a key the producer
// has since replaced and changes nothing. A final refusal of a REQUESTED restriction stalls it.
func (r *AreaRestriction) CloseAnswer(episode int, at time.Time, outcome Outcome, code string) []any {
	if !r.usable() {
		return nil
	}
	if episode != r.s.CloseEpisode {
		return nil
	}
	r.s.Close.record(at.UTC(), outcome, code)
	if outcome != AnswerFinal {
		return nil
	}
	if r.s.Status != Requested {
		return nil
	}
	return r.stall(at.UTC(), CauseProducerRefused)
}

// ReopenAnswer records one call to reopen the area; it never stalls.
func (r *AreaRestriction) ReopenAnswer(at time.Time, outcome Outcome, code string) []any {
	if !r.usable() {
		return nil
	}
	r.s.Reopen.record(at.UTC(), outcome, code)
	return nil
}

// CheckDeadline stalls a restriction that waited for the deadline: a REQUESTED one whose close was never
// accepted, counted from the start of its close episode; a LIFTING one without a confirmed reopening, counted
// from the lift. Once per period.
func (r *AreaRestriction) CheckDeadline(at time.Time, deadline time.Duration) []any {
	if !r.usable() {
		return nil
	}
	if r.s.Stalled {
		return nil
	}
	at = at.UTC()
	if r.s.Status == Requested {
		return r.closeDeadline(at, deadline)
	}
	if r.s.Status == Lifting {
		return r.liftDeadline(at, deadline)
	}
	return nil
}

func (r *AreaRestriction) closeDeadline(at time.Time, deadline time.Duration) []any {
	if !r.s.Close.AcceptedAt.IsZero() {
		return nil
	}
	if at.Sub(r.s.EpisodeAt) < deadline {
		return nil
	}
	if r.s.Close.LastOutcome == AnswerRetryable {
		return r.stall(at, CauseProducerRefused)
	}
	return r.stall(at, CauseProducerUnreachable)
}

func (r *AreaRestriction) liftDeadline(at time.Time, deadline time.Duration) []any {
	if at.Sub(r.s.LiftRequestedAt) < deadline {
		return nil
	}
	return r.stall(at, CauseLiftUnconfirmed)
}
