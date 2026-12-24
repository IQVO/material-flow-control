package mcp_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func (h *realWriters) restricted() []arearestriction.AreaRestricted {
	var out []arearestriction.AreaRestricted
	for _, ev := range h.events.All() {
		if e, ok := ev.(arearestriction.AreaRestricted); ok {
			out = append(out, e)
		}
	}
	return out
}

func (h *realWriters) openRestrictions() int {
	h.t.Helper()
	open, err := h.svc.OpenRestrictions(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return len(open)
}

// TestTheRestrictionIDLimitCountsCharactersNotBytes runs the execute path over the real use case: 100 characters are
// accepted and 101 are refused, whatever the width of a character in bytes.
func TestTheRestrictionIDLimitCountsCharactersNotBytes(t *testing.T) {
	for name, r := range map[string]string{"1 byte": "a", "2 bytes": "é", "3 bytes": "世", "4 bytes": "😀"} {
		ok := newRealWriters(t)
		res := ok.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": strings.Repeat(r, 100)}))
		if got := ok.decoded(res)["restriction"].(map[string]any)["restrictionId"]; got != strings.Repeat(r, 100) {
			t.Errorf("%s: 100 characters were not accepted: %v", name, got)
		}
		refused := newRealWriters(t)
		res = refused.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": strings.Repeat(r, 101)}))
		if got := errorText(res); !strings.Contains(got, "invalid-argument: invalid area restriction: restriction_id must be 1 to 100 characters") ||
			refused.openRestrictions() != 0 || len(refused.restricted()) != 0 {
			t.Errorf("%s: 101 characters: error %q, open %d, events %d", name, got, refused.openRestrictions(), len(refused.restricted()))
		}
	}
}

func TestAnExecutionWritesTheRestrictionAndItsEventCarriesTheApprovalAndARetryChangesNothing(t *testing.T) {
	h := newRealWriters(t)
	in := request(map[string]any{"dryRun": false, "restrictionId": "ar-1", "proposalId": "prop-9", "approvedBy": "shift-lead", "agentId": "ops-agent"})
	first := h.decoded(h.call("request_area_restriction", in))
	want := map[string]any{"dry_run": false, "restriction": map[string]any{"restrictionId": "ar-1", "area": "RACK_FACE",
		"locationCodes": []any{rackCodes[0], rackCodes[1]}, "status": "REQUESTED", "stalled": false, "reason": "maintenance inside the rack face",
		"requestedBy": "supervisor-1", "requestedAt": clock0(), "closeAttempts": float64(0), "reopenAttempts": float64(0)}}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("answer %v, want %v", first, want)
	}
	evs := h.restricted()
	via := &arearestriction.InitiatedBy{Via: "mcp", ProposalID: "prop-9", ApprovedBy: "shift-lead", AgentID: "ops-agent"}
	if len(evs) != 1 || !reflect.DeepEqual(evs[0].InitiatedBy, via) {
		t.Fatalf("events = %+v, want one AreaRestricted attributed to %+v", evs, via)
	}
	again := h.decoded(h.call("request_area_restriction", in))
	if !reflect.DeepEqual(again, first) || len(h.restricted()) != 1 || h.openRestrictions() != 1 {
		t.Fatalf("the retry answered %v (events %d, open %d), want %v and nothing new", again, len(h.restricted()), h.openRestrictions(), first)
	}
}

func TestARestrictionThroughTheUseCaseDirectlyCarriesNoAttribution(t *testing.T) {
	h := newRealWriters(t)
	if _, err := h.svc.RequestRestriction(context.Background(), usecases.RestrictionRequest{ID: "ar-1", Area: "RACK_FACE", Reason: "r", RequestedBy: "s"}); err != nil {
		t.Fatal(err)
	}
	if evs := h.restricted(); len(evs) != 1 || evs[0].InitiatedBy != nil {
		t.Fatalf("events = %+v, want one AreaRestricted with no attribution", evs)
	}
}

func TestADryRunWritesNothingAndTheProposalShowsOnlyItsOwnArea(t *testing.T) {
	h := newRealWriters(t)
	h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1"}))
	before := len(h.events.All())
	rack := h.decoded(h.call("request_area_restriction", request(nil)))["proposal"].(map[string]any)
	gtp := h.decoded(h.call("request_area_restriction", args(map[string]any{"area": "GTP", "reason": "a jam", "requestedBy": "s"})))["proposal"].(map[string]any)
	if rack["open"].(map[string]any)["restrictionId"] != "ar-1" || gtp["open"] != nil || gtp["area"] != "GTP" ||
		!reflect.DeepEqual(gtp["location_codes"], []any{"ST1"}) || rack["requests_refused"] != true {
		t.Fatalf("proposals: rack %v, gtp %v", rack, gtp)
	}
	if len(h.events.All()) != before || h.openRestrictions() != 1 {
		t.Fatalf("a dry run changed the store: events %d -> %d, open %d", before, len(h.events.All()), h.openRestrictions())
	}
}

func TestTwoAreasAreRestrictedIndependentlyAndAnAreaHasOneOpenRestriction(t *testing.T) {
	h := newRealWriters(t)
	h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1"}))
	gtp := h.decoded(h.call("request_area_restriction", args(map[string]any{"area": "GTP", "reason": "a jam", "requestedBy": "s",
		"dryRun": false, "restrictionId": "ar-2"})))
	if gtp["restriction"].(map[string]any)["area"] != "GTP" || h.openRestrictions() != 2 {
		t.Fatalf("the second area answered %v, open %d", gtp, h.openRestrictions())
	}
	other := h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-3"}))
	conflict := h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1", "reason": "another reason"}))
	unknown := h.call("request_area_restriction", args(map[string]any{"area": "NOWHERE", "reason": "r", "requestedBy": "s", "dryRun": false, "restrictionId": "ar-4"}))
	dryUnknown := h.call("request_area_restriction", args(map[string]any{"area": "NOWHERE", "reason": "r", "requestedBy": "s"}))
	for want, res := range map[string]string{"area-already-restricted: ": errorText(other), "area-restriction-conflict: ": errorText(conflict),
		"unknown-area: ": errorText(unknown), "unknown-area:  ": errorText(dryUnknown)} {
		if !strings.Contains(res, strings.TrimSpace(want)) {
			t.Errorf("error %q, want it to contain %q", res, want)
		}
	}
	if len(h.restricted()) != 2 || h.openRestrictions() != 2 {
		t.Fatalf("refusals changed the store: events %d, open %d", len(h.restricted()), h.openRestrictions())
	}
}

func TestALiftReadsOnADryRunAndLiftsOnlyOnAnExecutionThatNamesTheRequester(t *testing.T) {
	h := newRealWriters(t)
	h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1"}))
	dry := h.decoded(h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "supervisor-3"})))
	if dry["dry_run"] != true || dry["restriction"].(map[string]any)["status"] != "REQUESTED" {
		t.Fatalf("dry run answered %v, want the unchanged REQUESTED restriction", dry)
	}
	done := h.decoded(h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "supervisor-3", "dryRun": false})))["restriction"].(map[string]any)
	if done["status"] != "LIFTING" || done["liftedBy"] != "supervisor-3" {
		t.Fatalf("the execution answered %v, want LIFTING by supervisor-3", done)
	}
	// A bad requester on a LIFTING restriction is invalid, not a no-op; an unknown id with a bad requester is invalid too.
	long := strings.Repeat("x", 129)
	for _, id := range []string{"ar-1", "ar-9"} {
		res := h.call("lift_area_restriction", args(map[string]any{"restrictionId": id, "requestedBy": long, "dryRun": false}))
		if got := errorText(res); !strings.Contains(got, "invalid-argument: invalid area restriction: requested_by must be 1 to 128 characters") {
			t.Errorf("id %s: error %q", id, got)
		}
	}
	if got := h.decoded(h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "x"})))["restriction"].(map[string]any)["status"]; got != "LIFTING" {
		t.Fatalf("status after the refusals = %v, want LIFTING", got)
	}
	unknown := h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-9", "requestedBy": "s"}))
	if got := errorText(unknown); !strings.Contains(got, "area-restriction-not-found: ") {
		t.Fatalf("unknown id: %q", got)
	}
}
