package arearestriction

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func TestDue(t *testing.T) {
	const interval = 5 * time.Second
	tests := []struct {
		name string
		a    Attempt
		now  time.Time
		want bool
	}{
		{"no call yet", Attempt{}, t0, true},
		{"just before the interval", Attempt{LastAt: t0}, t0.Add(interval - time.Nanosecond), false},
		{"at the interval", Attempt{LastAt: t0}, t0.Add(interval), true},
		{"past the interval", Attempt{LastAt: t0}, t0.Add(interval + time.Second), true},
		{"accepted", Attempt{LastAt: t0, AcceptedAt: t0}, t0.Add(time.Hour), false},
		{"refused for good", Attempt{LastAt: t0, RefusedForGood: true}, t0.Add(time.Hour), false},
		{"accepted without a last call", Attempt{AcceptedAt: t0}, t0, false},
		{"refused for good without a last call", Attempt{RefusedForGood: true}, t0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.a.Due(tc.now, interval); got != tc.want {
				t.Fatalf("Due = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDueWithAZeroIntervalOnceTheLastCallIsPast(t *testing.T) {
	a := Attempt{LastAt: t0}
	if !a.Due(t0, 0) {
		t.Fatal("a zero interval is due at the last call's instant")
	}
}

func TestRecordAccepted(t *testing.T) {
	a := Attempt{LastError: "area-not-found", LastOutcome: AnswerRetryable, Count: 1}
	a.record(t0, AnswerAccepted, "ignored")
	if a.Count != 2 || !a.LastAt.Equal(t0) || a.LastOutcome != AnswerAccepted || a.LastError != "" || !a.AcceptedAt.Equal(t0) || a.RefusedForGood {
		t.Fatalf("unexpected attempt %+v", a)
	}
}

func TestRecordKeepsTheFirstAcceptedAt(t *testing.T) {
	var a Attempt
	a.record(t0, AnswerAccepted, "")
	a.record(t0.Add(time.Minute), AnswerAccepted, "")
	if !a.AcceptedAt.Equal(t0) {
		t.Fatalf("AcceptedAt = %v, want the first %v", a.AcceptedAt, t0)
	}
	if a.Count != 2 || !a.LastAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("unexpected attempt %+v", a)
	}
}

func TestRecordNotAccepted(t *testing.T) {
	tests := []struct {
		outcome Outcome
		final   bool
	}{
		{AnswerRetryable, false},
		{AnswerUnreachable, false},
		{AnswerFinal, true},
	}
	for _, tc := range tests {
		t.Run(string(tc.outcome), func(t *testing.T) {
			var a Attempt
			a.record(t0, tc.outcome, "some-code")
			if a.Count != 1 || !a.LastAt.Equal(t0) || a.LastOutcome != tc.outcome || a.LastError != "some-code" {
				t.Fatalf("unexpected attempt %+v", a)
			}
			if a.RefusedForGood != tc.final || !a.AcceptedAt.IsZero() {
				t.Fatalf("unexpected attempt %+v", a)
			}
		})
	}
}

func TestRecordIgnoresAnUnknownOutcome(t *testing.T) {
	var a Attempt
	a.record(t0, Outcome("MAYBE"), "x")
	if a != (Attempt{}) {
		t.Fatalf("an unknown outcome changed the attempt: %+v", a)
	}
}
