package kafka

import (
	"context"
	"testing"
)

type ctxKey struct{}

// Every handler applies the fact under the context the consumer handed it, so cancellation, the deadline and the
// trace reach the use case: a handler that applies under a fresh context dies here, one type at a time.
func TestEveryHandlerAppliesItsFactUnderTheContextItWasGiven(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "the consumer's context")
	for name, c := range map[string]struct {
		pin      string
		handlers map[string]HandlerFunc
	}{"asrs-control": {"asrs-control.asyncapi.yaml", AsrsHandlers(&recorder{})}, "amr-fleet-control": {"amr-fleet-control.asyncapi.yaml", AmrHandlers(&recorder{})}} {
		applied := 0
		seen := replayUnder(t, ctx, pinned(t, c.pin), c.handlers, func(r *recorder) {
			if got := r.ctxs[0].Value(ctxKey{}); got != "the consumer's context" {
				t.Errorf("%s: a fact was applied under a context carrying %v", name, got)
			}
			applied++
		})
		for typ := range c.handlers {
			if seen[typ] == 0 {
				t.Errorf("%s: no pinned example of %s reached its handler", name, typ)
			}
		}
		if applied == 0 {
			t.Errorf("%s: nothing was applied", name)
		}
	}
}
