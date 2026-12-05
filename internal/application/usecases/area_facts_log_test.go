package usecases_test

import "testing"

func TestASkippedTrafficAreaFactSaysWhyAndWhichFact(t *testing.T) {
	te := newTickEnv(t, tickOpts{debugLog: true})
	te.ok(te.closed("ev-1", "NOPE"))
	te.ok(te.reverted("ev-2", "fa-decant"))
	got := te.logged()
	if len(got) != 2 {
		t.Fatalf("log = %v", got)
	}
	for i, want := range []map[string]any{
		{"type": typeAreaClosed, "reason": "unknown area binding", "id": "AMR1/NOPE"},
		{"type": typeAreaReverted, "reason": "no open restriction", "id": "DECANT-ZONE"},
	} {
		for k, v := range want {
			if got[i][k] != v || got[i]["msg"] != "fact skipped" {
				t.Fatalf("record %d = %v, want %v", i, got[i], want)
			}
		}
	}
}

func TestEveryTrafficAreaFactIsSkippedUnderItsOwnTypeName(t *testing.T) {
	te := newTickEnv(t, tickOpts{debugLog: true})
	te.ok(te.closed("ev-1", "NOPE"))
	te.ok(te.reverted("ev-2", "NOPE"))
	te.ok(te.reopened("ev-3", "NOPE"))
	te.ok(te.stalledFact("ev-4", "NOPE"))
	te.ok(te.reopened("ev-5", "fa-decant"))
	te.ok(te.stalledFact("ev-6", "fa-decant"))
	var types []string
	for _, rec := range te.logged() {
		types = append(types, rec["type"].(string))
	}
	sameValue(t, "types", types, []string{typeAreaClosed, typeAreaReverted, typeAreaReopened, typeAreaStalled, typeAreaReopened, typeAreaStalled})
}
