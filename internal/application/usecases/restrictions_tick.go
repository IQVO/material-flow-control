package usecases

import (
	"context"
	"errors"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// The producer's stable codes the tick reads, and the code it records for a producer that did not answer.
const (
	codeAreaAlreadyClosing = "area-already-closing"
	codeClosureNotFound    = "closure-not-found"
	codeUnreachable        = "unreachable"
)

// areaResult is what one close or reopen call came to, ready for the restriction's bookkeeping.
type areaResult struct {
	closing  bool
	outcome  arearestriction.Outcome
	code     string
	reopened bool // the producer holds no such closure any more: the area is open
}

// TickRestrictions sends the due close and reopen calls of the open area restrictions and stalls the ones the
// producer refused for good or left without an accepted close past the deadline (ADR 0009 decisions 4 to 6). The
// HTTP call runs outside any unit of work; its answer and the deadline check are recorded in one unit of work
// under the flow lock. It answers how many calls were made. A nil Amr client is an error, as for DispatchDue.
func (s *Service) TickRestrictions(ctx context.Context) (int, error) {
	if s.d.Amr == nil {
		return 0, errors.New("usecases: the restriction tick needs the amr client")
	}
	open, err := s.d.Restrictions.Open(ctx)
	if err != nil {
		return 0, err
	}
	now, calls := s.now(), 0
	for _, st := range open {
		if !s.callDue(st, now) {
			if s.deadlineReached(st, now) {
				if err := s.recordAnswer(ctx, st, nil); err != nil {
					return calls, err
				}
			}
			continue
		}
		res := s.callArea(ctx, st)
		calls++
		if err := s.recordAnswer(ctx, st, &res); err != nil {
			return calls, err
		}
	}
	return calls, nil
}

// callDue reports whether the restriction wants a call now: a close while REQUESTED, a reopen while LIFTING.
func (s *Service) callDue(st arearestriction.State, now time.Time) bool {
	if st.Status == arearestriction.Requested {
		return st.Close.Due(now, s.cfg.AreaCommandRetry)
	}
	if st.Status == arearestriction.Lifting {
		return st.Reopen.Due(now, s.cfg.AreaCommandRetry)
	}
	return false
}

// deadlineReached reports whether the restriction stalls by the clock alone: a lift nobody confirmed or a close
// left without an accepted answer, between two calls (or when no call is due any more).
func (s *Service) deadlineReached(st arearestriction.State, now time.Time) bool {
	return len(arearestriction.Rehydrate(st).CheckDeadline(now, s.cfg.AreaCloseDeadline)) > 0
}

// callArea makes the call outside any unit of work, under the stable key of the restriction's state, and
// classifies the answer. A close is judged under the episode the key was built from.
func (s *Service) callArea(ctx context.Context, st arearestriction.State) areaResult {
	closing := st.Status == arearestriction.Requested
	var err error
	if closing {
		_, err = s.d.Amr.CloseArea(ctx, st.CloseKey(), st.Binding.FleetID, st.ClosureID(), st.Binding.AreaID, st.Reason)
	} else {
		_, err = s.d.Amr.ReopenArea(ctx, st.ReopenKey(), st.Binding.FleetID, st.ClosureID())
	}
	outcome, code := areaAnswer(err, closing)
	if !closing && code == codeClosureNotFound && s.closureGone(st) {
		return areaResult{closing: false, outcome: arearestriction.AnswerAccepted, reopened: true}
	}
	return areaResult{closing: closing, outcome: outcome, code: code}
}

// areaAnswer classifies a CloseArea (closing) or ReopenArea answer for the aggregate's bookkeeping: a 2xx is
// accepted; the producer's area-already-closing counts as closing; a RETRYABLE refusal is retried at the interval;
// any other refusal is final; an unreachable producer is retried too. code is the refusal's stable code, or
// "unreachable".
func areaAnswer(err error, closing bool) (arearestriction.Outcome, string) {
	if err == nil {
		return arearestriction.AnswerAccepted, ""
	}
	var refusal *subsystem.Refusal
	if errors.As(err, &refusal) {
		if closing && refusal.Code == codeAreaAlreadyClosing {
			return arearestriction.AnswerAccepted, ""
		}
		if refusal.Retryable {
			return arearestriction.AnswerRetryable, refusal.Code
		}
		return arearestriction.AnswerFinal, refusal.Code
	}
	return arearestriction.AnswerUnreachable, codeUnreachable
}

// closureGone reports whether the producer's "no such closure" on a reopening means the area is open: it does when it
// answered a close of this restriction, and, whatever was answered, once the close deadline after the lift request
// has passed. By then every close that was ever going to be applied has been (a call is bounded by the client's
// timeout, which the configuration keeps shorter than the deadline), so the producer holds no closure of ours. Before
// that a close may still land and the next reopen would find it, so the refusal is retried.
func (s *Service) closureGone(st arearestriction.State) bool {
	return producerAnswered(st) || !s.now().Before(st.LiftRequestedAt.Add(s.cfg.AreaCloseDeadline))
}

// producerAnswered reports whether the producer answered a close of this restriction (any answer but silence):
// only then can its "no such closure" on a reopening be taken for an area that is open again. A restriction whose
// close it never answered may have no closure there at all, or one it did not tell us of.
func producerAnswered(st arearestriction.State) bool {
	return st.Close.Count > 0 && st.Close.LastOutcome != arearestriction.AnswerUnreachable
}

// recordAnswer records the call's answer (none: the clock alone) and checks the deadline in one unit of work under
// the flow lock. A stall raised here is logged and published by the commit.
func (s *Service) recordAnswer(ctx context.Context, st arearestriction.State, res *areaResult) error {
	var stalled []arearestriction.AreaRestrictionStalled
	err := s.write(ctx, func(ctx context.Context) error {
		f := s.newFlow(ctx)
		r, err := f.restriction(st.RestrictionID)
		if errors.Is(err, ports.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if res != nil {
			if err := f.applyAnswer(r, st.CloseEpisode, *res); err != nil {
				return err
			}
		}
		f.events = append(f.events, r.CheckDeadline(f.now, s.cfg.AreaCloseDeadline)...)
		stalled = stallsIn(f.events)
		return f.commit()
	})
	if err == nil {
		for _, ev := range stalled {
			s.d.Log.WarnContext(ctx, "area restriction stalled", "area", sanitizeLog(ev.Area), "cause", string(ev.Cause))
		}
	}
	return err
}

// applyAnswer notes the answer on the restriction. A close answer carries the episode of the key its call was made
// under. A reopening the producer holds no closure for ends the restriction in the same write, and the legs that
// waited in its area get their clocks back.
func (f *flow) applyAnswer(r *arearestriction.AreaRestriction, episode int, res areaResult) error {
	if res.closing {
		f.events = append(f.events, r.CloseAnswer(episode, f.now, res.outcome, res.code)...)
		return nil
	}
	r.ReopenAnswer(f.now, res.outcome, res.code) // it raises no event
	if !res.reopened {
		return nil
	}
	lifted := r.BoundReopened(f.now)
	f.events = append(f.events, lifted...)
	if len(lifted) == 0 {
		return nil // the fact got there first and restarted the clocks
	}
	return f.restartClocks(r.State().Area)
}

func stallsIn(events []any) []arearestriction.AreaRestrictionStalled {
	var out []arearestriction.AreaRestrictionStalled
	for _, ev := range events {
		if s, ok := ev.(arearestriction.AreaRestrictionStalled); ok {
			out = append(out, s)
		}
	}
	return out
}
