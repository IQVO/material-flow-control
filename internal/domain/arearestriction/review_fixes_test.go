package arearestriction

import (
	"testing"
	"time"
)

// Every time an answer records is stored in UTC, whatever zone the caller's clock is in: the attempts are
// persisted and round-tripped, and a zone-carrying value would not compare equal after the round trip.
func TestAnswersStoreEveryTimeInUTC(t *testing.T) {
	for name, fn := range map[string]answerFn{"close": closeAnswer, "reopen": reopenAnswer} {
		t.Run(name, func(t *testing.T) {
			r := in(Requested)
			fn(r, at(1).In(zone), AnswerAccepted, "")
			a, _ := side(r.State(), name == "close")
			if a.LastAt.Location() != time.UTC || a.AcceptedAt.Location() != time.UTC {
				t.Fatalf("LastAt %v AcceptedAt %v, want UTC", a.LastAt.Location(), a.AcceptedAt.Location())
			}
		})
	}
}

// Binding the area only moves the status, the clearance time and the stall: every attempt stays recorded.
func TestBoundClosedKeepsBothAttempts(t *testing.T) {
	s := base(Requested)
	s.Close = Attempt{Count: 2, LastAt: at(1), LastOutcome: AnswerAccepted, AcceptedAt: at(1)}
	s.Reopen = Attempt{Count: 1, LastAt: at(1), LastOutcome: AnswerRetryable, LastError: "x"}
	r := Rehydrate(s)
	r.BoundClosed(at(5))
	got := r.State()
	if got.Close != s.Close || got.Reopen != s.Reopen || got.CloseEpisode != 1 || !got.EpisodeAt.Equal(s.EpisodeAt) {
		t.Fatalf("BoundClosed touched more than the status, the clearance time and the stall: %+v", got)
	}
}

// A close call that was in flight while the area was bound and then reverted answers for a key the producer has
// since replaced: it must not land on the new episode, whatever it says.
func TestAnAnswerForAnotherCloseEpisodeChangesNothing(t *testing.T) {
	for _, o := range []Outcome{AnswerAccepted, AnswerRetryable, AnswerFinal, AnswerUnreachable} {
		s := base(Requested)
		s.CloseEpisode = 2
		r := Rehydrate(s)
		if events := r.CloseAnswer(1, at(1), o, "x"); events != nil {
			t.Fatalf("%s: a stale answer returned %v", o, events)
		}
		unchanged(t, r, s)
	}
}

func TestAnAnswerForTheCurrentCloseEpisodeIsRecorded(t *testing.T) {
	s := base(Requested)
	s.CloseEpisode = 2
	r := Rehydrate(s)
	r.CloseAnswer(2, at(1), AnswerAccepted, "")
	if got := r.State().Close; got.Count != 1 || got.AcceptedAt.IsZero() {
		t.Fatalf("the current episode's answer was not recorded: %+v", got)
	}
}

// The requester of a lift is held to the same rule as the requester of the restriction: a name, without a control
// character, within the length.
func TestLiftRefusesARequesterThatIsNoName(t *testing.T) {
	for name, who := range map[string]string{"empty": "", "blank": " \t ", "control": "a\nb", "too long": runes(MaxIDLength + 1)} {
		t.Run(name, func(t *testing.T) {
			s := base(Requested)
			r := Rehydrate(s)
			events, err := r.Lift(who, nil, at(1))
			if err != ErrInvalid || events != nil {
				t.Fatalf("Lift(%q) = %v, %v, want ErrInvalid", who, events, err)
			}
			unchanged(t, r, s)
		})
	}
}

// A close that returns to REQUESTED is a new call under a new key: it is wanted at once, not after the spacing
// that belonged to the previous episode's last call, while the count of calls keeps counting.
func TestAReversionMakesTheNewCloseDueAtOnce(t *testing.T) {
	s := base(Cleared)
	s.Close = Attempt{Count: 1, LastAt: at(5), LastOutcome: AnswerAccepted, AcceptedAt: at(5)}
	r := Rehydrate(s)
	r.BoundReverted(at(6))
	got := r.State()
	if !got.Close.Due(at(6), 5*time.Second) {
		t.Fatalf("the new episode's close is not due at once: %+v", got.Close)
	}
	if got.Close.Count != 1 || !got.Close.LastAt.IsZero() {
		t.Fatalf("the count must keep counting and the last call be forgotten: %+v", got.Close)
	}
}

func TestTheKeysOfTheCallsAreBuiltInOnePlace(t *testing.T) {
	s := State{RestrictionID: "r-7", CloseEpisode: 3}
	if got := s.CloseKey(); got != "close-area-r-7-3" {
		t.Fatalf("close key %q", got)
	}
	if got := s.ReopenKey(); got != "reopen-area-r-7" {
		t.Fatalf("reopen key %q", got)
	}
	s.CloseEpisode = 4
	if s.CloseKey() == "close-area-r-7-3" {
		t.Fatal("a new episode must build a new close key")
	}
}

// An answer that names an episode the restriction has not reached yet is as foreign as one for a past episode.
func TestAnAnswerForALaterCloseEpisodeChangesNothing(t *testing.T) {
	s := base(Requested)
	s.CloseEpisode = 2
	r := Rehydrate(s)
	if events := r.CloseAnswer(3, at(1), AnswerFinal, "x"); events != nil {
		t.Fatalf("events = %v, want none", events)
	}
	unchanged(t, r, s)
}

// The requester is validated before the status is looked at: a blank name is refused on a LIFTING restriction too,
// not answered with a silent no-op.
func TestLiftRefusesABlankRequesterWhileLifting(t *testing.T) {
	s := base(Lifting)
	r := Rehydrate(s)
	events, err := r.Lift("", nil, at(1))
	if err != ErrInvalid || events != nil {
		t.Fatalf("Lift(\"\") on LIFTING = %v, %v, want ErrInvalid", events, err)
	}
	unchanged(t, r, s)
}
