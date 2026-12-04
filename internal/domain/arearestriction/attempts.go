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
