package arearestriction

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// armModel is the model's own record of one restriction: the status, the close episode, the stall, the lift and
// both call ledgers. It never reads the aggregate back.
type armModel struct {
	status                                 Status
	episode                                int
	episodeAt                              time.Time
	stalled                                bool
	cause                                  Cause
	stalledAt, clearedAt, liftAt, liftedAt time.Time
	liftedBy                               string
	via                                    *InitiatedBy
	close, reopen                          Attempt
}

// armHarness drives a real AreaRestriction through every command of the producer's facts, the call ledgers,
// the deadline check and the supervisor's lift, in any order, next to armModel.
type armHarness struct {
	r   *AreaRestriction
	m   armModel
	now time.Time
}

var armCodes = []string{"A-01", "A-02"}

func (h *armHarness) at(t *rapid.T) time.Time {
	h.now = h.now.Add(time.Duration(rapid.IntRange(0, 2).Draw(t, "elapsed")) * time.Minute)
	return h.now
}

// events compares a command's events with the model's prediction (nil and empty both mean none).
func (h *armHarness) events(t *rapid.T, what string, got []any, want ...any) {
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s (status %s) raised %#v, want %#v", what, h.m.status, got, want)
	}
}

// recordAnswer is the model of one call's bookkeeping: an unknown outcome is not an answer; an accepted one clears
// the error and keeps the first acceptance; a final refusal is for good.
func armRecord(a *Attempt, at time.Time, outcome Outcome, code string) {
	switch outcome {
	case AnswerAccepted:
		a.Count, a.LastAt, a.LastOutcome, a.LastError = a.Count+1, at, outcome, ""
		if a.AcceptedAt.IsZero() {
			a.AcceptedAt = at
		}
	case AnswerRetryable, AnswerUnreachable, AnswerFinal:
		a.Count, a.LastAt, a.LastOutcome, a.LastError = a.Count+1, at, outcome, code
		a.RefusedForGood = a.RefusedForGood || outcome == AnswerFinal
	}
}

func (h *armHarness) stall(at time.Time, cause Cause) []any {
	if h.m.stalled {
		return nil
	}
	h.m.stalled, h.m.cause, h.m.stalledAt = true, cause, at
	return []any{AreaRestrictionStalled{RestrictionID: "ar-1", Area: "RACK_FACE", Cause: cause, LocationCodes: armCodes, At: at}}
}

func (h *armHarness) clearStall() { h.m.stalled, h.m.cause, h.m.stalledAt = false, "", time.Time{} }

func (h *armHarness) newEpisode(at time.Time) {
	h.m.episode++
	h.m.episodeAt = at
	h.m.close = Attempt{Count: h.m.close.Count} // the count keeps counting, the last call is forgotten
}

func (h *armHarness) revert(at time.Time) []any {
	h.m.status = Requested
	h.newEpisode(at)
	return []any{AreaEntryRevoked{RestrictionID: "ar-1", Area: "RACK_FACE", LocationCodes: armCodes, At: at}}
}

func (h *armHarness) lift(t *rapid.T) {
	by := rapid.SampledFrom([]string{"carol", "dave", "", " ", "a\x00"}).Draw(t, "by")
	var v *InitiatedBy
	if rapid.Bool().Draw(t, "viaAgent") {
		v = &InitiatedBy{Via: "mcp", ProposalID: "p-2", ApprovedBy: "erin", AgentID: "agent-9"}
	}
	at := h.at(t)
	if rapid.IntRange(0, 5).Draw(t, "zeroTime") == 0 {
		at = time.Time{}
	}
	before := h.r.State()
	evs, err := h.r.Lift(by, v, at)
	if by != "carol" && by != "dave" || at.IsZero() {
		if !errors.Is(err, ErrInvalid) || evs != nil || !reflect.DeepEqual(before, h.r.State()) {
			t.Fatalf("Lift(%q, zero time %v) = %v %v and changed the state", by, at.IsZero(), evs, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Lift(%q): %v", by, err)
	}
	h.events(t, "Lift", evs) // the lift is published when the producer confirms the reopening
	if h.m.status == Requested || h.m.status == Cleared {
		h.m.status, h.m.liftAt, h.m.liftedBy = Lifting, at, by
		if v != nil {
			c := *v
			h.m.via = &c
		} else {
			h.m.via = nil
		}
		h.clearStall()
	}
}

func (h *armHarness) boundClosed(t *rapid.T) {
	at := h.at(t)
	evs := h.r.BoundClosed(at)
	if h.m.status != Requested {
		h.events(t, "BoundClosed", evs)
		return
	}
	h.m.status, h.m.clearedAt = Cleared, at
	h.clearStall()
	h.events(t, "BoundClosed", evs, AreaClearedForEntry{RestrictionID: "ar-1", Area: "RACK_FACE", LocationCodes: armCodes, At: at})
}

func (h *armHarness) boundReverted(t *rapid.T) {
	at := h.at(t)
	evs := h.r.BoundReverted(at)
	if h.m.status != Cleared {
		h.events(t, "BoundReverted", evs)
		return
	}
	h.events(t, "BoundReverted", evs, h.revert(at)...)
}

func (h *armHarness) boundReopened(t *rapid.T) {
	at := h.at(t)
	evs := h.r.BoundReopened(at)
	switch {
	case h.m.status == Lifting:
		h.m.status, h.m.liftedAt = Lifted, at
		var v *InitiatedBy
		if h.m.via != nil {
			c := *h.m.via
			v = &c
		}
		h.events(t, "BoundReopened", evs, AreaRestrictionLifted{RestrictionID: "ar-1", Area: "RACK_FACE", LiftedBy: h.m.liftedBy,
			LocationCodes: armCodes, InitiatedBy: v, At: at})
	case h.m.status == Cleared:
		h.events(t, "BoundReopened", evs, h.revert(at)...)
	case h.m.status == Requested && !h.m.close.AcceptedAt.IsZero():
		h.newEpisode(at) // the producer reopened an accepted close: close again under a new episode, no revocation
		h.clearStall()
		h.events(t, "BoundReopened", evs)
	default:
		h.events(t, "BoundReopened", evs)
	}
}

func (h *armHarness) boundStalled(t *rapid.T) {
	at := h.at(t)
	evs := h.r.BoundStalled(at)
	var want []any
	if h.m.status == Requested {
		want = h.stall(at, CauseClearanceStalled)
	}
	h.events(t, "BoundStalled", evs, want...)
}

func armOutcome(t *rapid.T) Outcome {
	return rapid.SampledFrom([]Outcome{AnswerAccepted, AnswerRetryable, AnswerFinal, AnswerUnreachable, "BOGUS"}).Draw(t, "outcome")
}

func (h *armHarness) closeAnswer(t *rapid.T) {
	episode := h.m.episode + rapid.SampledFrom([]int{0, 0, 0, -1, 1}).Draw(t, "episodeOffset") // a stale or a future episode changes nothing
	outcome, code, at := armOutcome(t), rapid.SampledFrom([]string{"", "AREA_BUSY"}).Draw(t, "code"), h.at(t)
	evs := h.r.CloseAnswer(episode, at, outcome, code)
	var want []any
	if episode == h.m.episode {
		armRecord(&h.m.close, at, outcome, code)
		if outcome == AnswerFinal && h.m.status == Requested {
			want = h.stall(at, CauseProducerRefused)
		}
	}
	h.events(t, "CloseAnswer", evs, want...)
}

func (h *armHarness) reopenAnswer(t *rapid.T) {
	outcome, at := armOutcome(t), h.at(t)
	evs := h.r.ReopenAnswer(at, outcome, "AREA_BUSY")
	armRecord(&h.m.reopen, at, outcome, "AREA_BUSY")
	h.events(t, "ReopenAnswer", evs) // a reopen answer never stalls
}

func (h *armHarness) checkDeadline(t *rapid.T) {
	deadline := time.Duration(rapid.SampledFrom([]int{0, 2, 4, 6, 8}).Draw(t, "deadline")) * time.Minute
	at := h.at(t)
	evs := h.r.CheckDeadline(at, deadline)
	var want []any
	switch {
	case h.m.stalled:
	case h.m.status == Requested && h.m.close.AcceptedAt.IsZero() && at.Sub(h.m.episodeAt) >= deadline:
		cause := CauseProducerUnreachable
		if h.m.close.LastOutcome == AnswerRetryable {
			cause = CauseProducerRefused
		}
		want = h.stall(at, cause)
	case h.m.status == Lifting && at.Sub(h.m.liftAt) >= deadline:
		want = h.stall(at, CauseLiftUnconfirmed)
	}
	h.events(t, "CheckDeadline", evs, want...)
}

// armDue is the model of Attempt.Due: wanted while nothing was accepted or refused for good, at once before the
// first call, else once the interval passed since the last one.
func armDue(a Attempt, now time.Time, interval time.Duration) bool {
	if !a.AcceptedAt.IsZero() || a.RefusedForGood {
		return false
	}
	return a.LastAt.IsZero() || now.Sub(a.LastAt) >= interval
}

// observe compares the reads, the keys and the ledgers' Due with the model.
func (h *armHarness) observe(t *rapid.T) {
	m := h.m
	if h.r.Status() != m.status || h.r.Open() != (m.status != Lifted) || h.r.Closing() != (m.status == Requested) ||
		h.r.Reopening() != (m.status == Lifting) {
		t.Fatalf("reads %s open %v closing %v reopening %v, model %s", h.r.Status(), h.r.Open(), h.r.Closing(), h.r.Reopening(), m.status)
	}
	s := h.r.State()
	if s.CloseKey() != "close-area-ar-1-"+strconv.Itoa(m.episode) || s.ClosureID() != "ar-1-"+strconv.Itoa(m.episode) || s.ReopenKey() != "reopen-area-ar-1" {
		t.Fatalf("keys %q %q %q for episode %d", s.CloseKey(), s.ClosureID(), s.ReopenKey(), m.episode)
	}
	interval := time.Duration(rapid.IntRange(0, 3).Draw(t, "interval")) * time.Minute
	now := h.now.Add(time.Duration(rapid.IntRange(-1, 3).Draw(t, "probe")) * time.Minute)
	if s.Close.Due(now, interval) != armDue(m.close, now, interval) || s.Reopen.Due(now, interval) != armDue(m.reopen, now, interval) {
		t.Fatalf("Due(%v, %v): close %v reopen %v, model %v %v (%+v %+v)", now, interval, s.Close.Due(now, interval),
			s.Reopen.Due(now, interval), armDue(m.close, now, interval), armDue(m.reopen, now, interval), m.close, m.reopen)
	}
}

func (h *armHarness) want() State {
	m := h.m
	var v *InitiatedBy
	if m.via != nil {
		c := *m.via
		v = &c
	}
	return State{RestrictionID: "ar-1", Area: "RACK_FACE", LocationCodes: armCodes, Binding: binding, Status: m.status,
		Reason: "jam", RequestedBy: "alice", RequestedAt: t0, ClearedAt: m.clearedAt, Stalled: m.stalled, StallCause: m.cause,
		StalledAt: m.stalledAt, LiftRequestedAt: m.liftAt, LiftedBy: m.liftedBy, LiftedAt: m.liftedAt, InitiatedBy: v,
		CloseEpisode: m.episode, EpisodeAt: m.episodeAt, Close: m.close, Reopen: m.reopen}
}

// check is the invariant action: the persisted state is the model's, a deep copy, and Rehydrate(State()) is the
// identity; a LIFTED restriction is terminal and the stall cause is set exactly while stalled.
func (h *armHarness) check(t *rapid.T) {
	h.observe(t)
	s, want := h.r.State(), h.want()
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("state =\n %+v\nmodel\n %+v", s, want)
	}
	s.LocationCodes[0] = "SCRIBBLED"
	if s.InitiatedBy != nil {
		s.InitiatedBy.AgentID = "SCRIBBLED"
	}
	if !reflect.DeepEqual(h.r.State(), want) {
		t.Fatalf("State() aliases the restriction")
	}
	if got := Rehydrate(h.r.State()).State(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Rehydrate(State()) = %+v, want %+v", got, want)
	}
	if h.m.stalled != (h.m.cause != "") || h.m.status == Lifted && h.m.stalled && h.m.cause != CauseLiftUnconfirmed {
		t.Fatalf("stall %v cause %q at status %s", h.m.stalled, h.m.cause, h.m.status)
	}
}

func (h *armHarness) states() []string {
	out := []string{string(h.m.status)}
	if h.m.stalled {
		out = append(out, "stalled:"+string(h.m.cause))
	}
	if h.m.episode > 1 {
		out = append(out, "reclosed")
	}
	if !h.m.close.AcceptedAt.IsZero() && h.m.status == Requested {
		out = append(out, "closeAccepted")
	}
	if h.m.close.RefusedForGood {
		out = append(out, "closeRefusedForGood")
	}
	if !h.m.reopen.AcceptedAt.IsZero() {
		out = append(out, "reopenAccepted")
	}
	return out
}

func runAreaRestrictionModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(t *rapid.T) {
		var v *InitiatedBy
		if rapid.Bool().Draw(t, "requestedByAgent") {
			v = &InitiatedBy{Via: "a2a", ProposalID: "p-1", ApprovedBy: "bob", AgentID: "agent-7"}
		}
		r, evs, err := Request("ar-1", "RACK_FACE", []string{"A-01", "A-02"}, binding, "jam", "alice", v, t0)
		if err != nil {
			t.Fatal(err)
		}
		h := &armHarness{r: r, now: t0, m: armModel{status: Requested, episode: 1, episodeAt: t0, via: v}}
		h.events(t, "Request", evs, AreaRestricted{RestrictionID: "ar-1", Area: "RACK_FACE", Reason: "jam", RequestedBy: "alice",
			LocationCodes: armCodes, InitiatedBy: v, At: t0})
		h.check(t)
		cov.repeat(t, map[string]func(*rapid.T){"lift": h.lift, "closed": h.boundClosed, "reverted": h.boundReverted,
			"reopened": h.boundReopened, "stalled": h.boundStalled, "closeAnswer": h.closeAnswer, "reopenAnswer": h.reopenAnswer,
			"checkDeadline": h.checkDeadline, "observe": h.observe}, h.check, h.states)
	})
}

// TestAreaRestrictionModelProp: any order of the producer's facts, the call answers, the deadline check and the
// supervisor's lift moves a restriction only along REQUESTED -> CLEARED -> LIFTING -> LIFTED (CLEARED reverts to
// REQUESTED, an accepted close the producer reopened re-closes under a new episode), raising exactly the events the
// model predicts field by field, stalling once per period with the model's cause, keeping both call ledgers (stale
// episodes and unknown outcomes change nothing), refusing an invalid lift with ErrInvalid and no change, and
// round-tripping through Rehydrate(State()).
func TestAreaRestrictionModelProp(t *testing.T) { runAreaRestrictionModel(t, nil) }

// TestAreaRestrictionModelPropCoverage: every command runs and the generator reaches every status, every stall cause,
// a re-close, an accepted close on a REQUESTED restriction, a close refused for good and an accepted reopen.
func TestAreaRestrictionModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runAreaRestrictionModel(t, cov)
	cov.require(t, string(Cleared), string(Lifting), string(Lifted), "stalled:"+string(CauseClearanceStalled),
		"stalled:"+string(CauseProducerRefused), "stalled:"+string(CauseProducerUnreachable), "stalled:"+string(CauseLiftUnconfirmed),
		"reclosed", "closeAccepted", "closeRefusedForGood", "reopenAccepted")
}
