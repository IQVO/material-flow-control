package usecases

import (
	"errors"
	"fmt"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func TestAreaAnswerClassifiesEveryAnswerOfTheProducer(t *testing.T) {
	ref := func(status int, code string, retryable bool) error {
		return &subsystem.Refusal{Status: status, Code: code, Retryable: retryable}
	}
	for _, c := range []struct {
		name    string
		err     error
		closing bool
		outcome arearestriction.Outcome
		code    string
	}{
		{"a 2xx of a close", nil, true, arearestriction.AnswerAccepted, ""},
		{"a 2xx of a reopen", nil, false, arearestriction.AnswerAccepted, ""},
		{"area-already-closing, not retryable, closing", ref(409, "area-already-closing", false), true, arearestriction.AnswerAccepted, ""},
		{"area-already-closing, retryable, closing: the code is read first", ref(409, "area-already-closing", true), true, arearestriction.AnswerAccepted, ""},
		{"area-already-closing, retryable, reopening", ref(409, "area-already-closing", true), false, arearestriction.AnswerRetryable, "area-already-closing"},
		{"area-already-closing, not retryable, reopening", ref(409, "area-already-closing", false), false, arearestriction.AnswerFinal, "area-already-closing"},
		{"a retryable refusal of a close", ref(422, "area-not-found", true), true, arearestriction.AnswerRetryable, "area-not-found"},
		{"a retryable refusal of a reopen", ref(404, "closure-not-found", true), false, arearestriction.AnswerRetryable, "closure-not-found"},
		{"a final refusal of a close", ref(400, "bad-request", false), true, arearestriction.AnswerFinal, "bad-request"},
		{"a final refusal of a reopen", ref(400, "invalid-parameter", false), false, arearestriction.AnswerFinal, "invalid-parameter"},
		{"a refusal wrapped", fmt.Errorf("call: %w", ref(400, "bad-request", false)), true, arearestriction.AnswerFinal, "bad-request"},
		{"the sentinel", subsystem.ErrUnreachable, true, arearestriction.AnswerUnreachable, "unreachable"},
		{"the sentinel wrapped", fmt.Errorf("dial: %w", subsystem.ErrUnreachable), false, arearestriction.AnswerUnreachable, "unreachable"},
		{"an error of no known class is never a refusal for good", errors.New("boom"), true, arearestriction.AnswerUnreachable, "unreachable"},
		{"an error of no known class on a reopen", errors.New("boom"), false, arearestriction.AnswerUnreachable, "unreachable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			outcome, code := areaAnswer(c.err, c.closing)
			if outcome != c.outcome || code != c.code {
				t.Fatalf("areaAnswer = %q %q, want %q %q", outcome, code, c.outcome, c.code)
			}
		})
	}
}

func TestOnlyANotFoundClosureOfAnAnsweredCloseCountsAsAReopenedArea(t *testing.T) {
	answered := arearestriction.Attempt{Count: 1, LastOutcome: arearestriction.AnswerAccepted}
	for _, c := range []struct {
		name  string
		close arearestriction.Attempt
		want  bool
	}{
		{"accepted", answered, true},
		{"retryable", arearestriction.Attempt{Count: 2, LastOutcome: arearestriction.AnswerRetryable}, true},
		{"final", arearestriction.Attempt{Count: 1, LastOutcome: arearestriction.AnswerFinal}, true},
		{"an earlier episode answered, the new one not yet called", arearestriction.Attempt{Count: 1}, true},
		{"never called", arearestriction.Attempt{}, false},
		{"only unreachable", arearestriction.Attempt{Count: 3, LastOutcome: arearestriction.AnswerUnreachable}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := producerAnswered(arearestriction.State{Close: c.close}); got != c.want {
				t.Fatalf("producerAnswered = %v, want %v", got, c.want)
			}
		})
	}
}
