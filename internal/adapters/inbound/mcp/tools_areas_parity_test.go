package mcp_test

import (
	"strings"
	"testing"
)

// invalidRestrictionInputs are the inputs an execution refuses; a dry run refuses the same ones with the same error.
var invalidRestrictionInputs = map[string]map[string]any{
	"blank reason":                   {"reason": "   "},
	"201-character reason":           {"reason": strings.Repeat("r", 201)},
	"blank requester":                {"requestedBy": "  "},
	"control character in requester": {"requestedBy": "super\nvisor"},
	"101-character id":               {"restrictionId": strings.Repeat("a", 101)},
	"101-character 4-byte id":        {"restrictionId": strings.Repeat("😀", 101)},
	"control character in id":        {"restrictionId": "ar\t1"},
	"long proposal id":               {"proposalId": strings.Repeat("p", 129)},
	"control character in approver":  {"approvedBy": "shift\nlead"},
	"long agent id":                  {"agentId": strings.Repeat("g", 129)},
}

// TestADryRunRefusesWhatAnExecutionRefusesWithTheSameError runs every invalid input in the three ways a caller can ask
// (dryRun absent, true, false) over the real use cases: one error text, nothing written.
func TestADryRunRefusesWhatAnExecutionRefusesWithTheSameError(t *testing.T) {
	for name, bad := range invalidRestrictionInputs {
		var texts []string
		for _, dry := range []any{nil, true, false} {
			h := newRealWriters(t)
			in := map[string]any{"restrictionId": "ar-1", "dryRun": dry}
			for k, v := range bad {
				in[k] = v
			}
			res := h.call("request_area_restriction", request(in))
			text := errorText(res)
			if !res.IsError || !strings.Contains(text, "invalid-argument: ") {
				t.Errorf("%s, dryRun %v: answered %q, want an invalid-argument error", name, dry, text)
			}
			if h.openRestrictions() != 0 || len(h.events.All()) != 0 {
				t.Errorf("%s, dryRun %v: wrote something", name, dry)
			}
			texts = append(texts, text)
		}
		if texts[0] != texts[2] || texts[1] != texts[2] {
			t.Errorf("%s: the answers differ: absent %q, true %q, false %q", name, texts[0], texts[1], texts[2])
		}
	}
}

// TestADryRunWithoutARestrictionIDStillPreviewsAndAnExecutionNeedsOne pins the one difference between the modes: the
// id is checked when one is given.
func TestADryRunWithoutARestrictionIDStillPreviewsAndAnExecutionNeedsOne(t *testing.T) {
	h := newRealWriters(t)
	if got := h.decoded(h.call("request_area_restriction", request(nil)))["dry_run"]; got != true {
		t.Fatalf("a dry run without an id answered %v", got)
	}
	got := errorText(h.call("request_area_restriction", request(map[string]any{"dryRun": false})))
	if !strings.Contains(got, "invalid-argument: restrictionId is required to execute") {
		t.Fatalf("an execution without an id answered %q", got)
	}
}

// TestADryRunOfALiftRefusesWhatAnExecutionRefusesWithTheSameError: the requester and the attribution of a lift are
// checked in both modes, whatever the state of the restriction.
func TestADryRunOfALiftRefusesWhatAnExecutionRefusesWithTheSameError(t *testing.T) {
	bad := map[string]map[string]any{
		"blank requester":                {"requestedBy": "  "},
		"129-character requester":        {"requestedBy": strings.Repeat("s", 129)},
		"control character in requester": {"requestedBy": "a\nb"},
		"long proposal id":               {"proposalId": strings.Repeat("p", 129)},
		"control character in approver":  {"approvedBy": "shift\tlead"},
		"long agent id":                  {"agentId": strings.Repeat("g", 129)},
	}
	for name, extra := range bad {
		var texts []string
		for _, dry := range []any{nil, true, false} {
			h := newRealWriters(t)
			h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1"}))
			in := map[string]any{"restrictionId": "ar-1", "requestedBy": "supervisor-3", "dryRun": dry}
			for k, v := range extra {
				in[k] = v
			}
			res := h.call("lift_area_restriction", args(in))
			text := errorText(res)
			if !res.IsError || !strings.Contains(text, "invalid-argument: ") {
				t.Errorf("%s, dryRun %v: answered %q, want an invalid-argument error", name, dry, text)
			}
			if got := h.decoded(h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "s"})))["restriction"].(map[string]any)["status"]; got != "REQUESTED" {
				t.Errorf("%s, dryRun %v: the restriction is %v, want it unchanged", name, dry, got)
			}
			texts = append(texts, text)
		}
		if texts[0] != texts[2] || texts[1] != texts[2] {
			t.Errorf("%s: the answers differ: absent %q, true %q, false %q", name, texts[0], texts[1], texts[2])
		}
	}
}
