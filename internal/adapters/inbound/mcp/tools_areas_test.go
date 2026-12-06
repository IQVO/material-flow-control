package mcp_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

func rackView() usecases.RestrictionView {
	return usecases.RestrictionView{RestrictionID: "ar-1", Area: "RACK_FACE", LocationCodes: rackCodes,
		Status: arearestriction.Requested, Reason: "maintenance inside the rack face", RequestedBy: "supervisor-1",
		RequestedAt: t0, CloseAttempts: 1}
}

func gtpView() usecases.RestrictionView {
	return usecases.RestrictionView{RestrictionID: "ar-2", Area: "GTP", LocationCodes: gtpCodes,
		Status: arearestriction.Lifting, Stalled: true, Cause: arearestriction.CauseLiftUnconfirmed, Reason: "a jam at the station",
		RequestedBy: "supervisor-2", RequestedAt: t0, ClearedAt: t0.Add(1e9), LiftRequestedAt: t0.Add(2e9), LiftedAt: t0.Add(3e9),
		LiftedBy: "supervisor-3", CloseAttempts: 2, ReopenAttempts: 3, CloseError: "area-not-found", ReopenError: "unreachable"}
}

func wireRack() map[string]any {
	return map[string]any{"restrictionId": "ar-1", "area": "RACK_FACE", "locationCodes": []any{rackCodes[0], rackCodes[1]},
		"status": "REQUESTED", "stalled": false, "reason": "maintenance inside the rack face", "requestedBy": "supervisor-1",
		"requestedAt": clock0(), "closeAttempts": float64(1), "reopenAttempts": float64(0)}
}

func wireGtp() map[string]any {
	return map[string]any{"restrictionId": "ar-2", "area": "GTP", "locationCodes": []any{"ST1"}, "status": "LIFTING", "stalled": true,
		"stallCause": "LIFT_UNCONFIRMED", "reason": "a jam at the station", "requestedBy": "supervisor-2", "requestedAt": clock0(),
		"clearedAt": "2026-11-20T08:00:01Z", "liftRequestedAt": "2026-11-20T08:00:02Z", "liftedAt": "2026-11-20T08:00:03Z",
		"liftedBy": "supervisor-3", "closeAttempts": float64(2), "reopenAttempts": float64(3), "closeError": "area-not-found",
		"reopenError": "unreachable"}
}

func request(extra map[string]any) string {
	m := map[string]any{"area": "RACK_FACE", "reason": "maintenance inside the rack face", "requestedBy": "supervisor-1"}
	for k, v := range extra {
		m[k] = v
	}
	return args(m)
}

func TestTheTwoRestrictionToolsAreAuthorityL3AndTheReadToolsStayL1(t *testing.T) {
	no, closed := false, false
	for _, tool := range listTools(t, newWriters(t).harness) {
		level, _ := tool.Meta["com.warehouse/authority"].(string)
		if tool.Name == "request_area_restriction" || tool.Name == "lift_area_restriction" {
			want := tool.Annotations
			if level != "L3" || want == nil || want.ReadOnlyHint || !want.IdempotentHint || want.DestructiveHint == nil ||
				*want.DestructiveHint != no || want.OpenWorldHint == nil || *want.OpenWorldHint != closed {
				t.Errorf("tool %s = level %q, annotations %+v", tool.Name, level, want)
			}
			continue
		}
		if level != "L1" || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("read tool %s = level %q, annotations %+v, want L1 and read-only", tool.Name, level, tool.Annotations)
		}
	}
}

func TestARequestWithoutDryRunOrWithDryRunTrueOnlyPreviewsAndWritesNothing(t *testing.T) {
	for name, extra := range map[string]map[string]any{"absent": nil, "true": {"dryRun": true},
		"true with an id": {"dryRun": true, "restrictionId": "ar-1"}} {
		h := newWriters(t)
		wantID, _ := extra["restrictionId"].(string)
		open := rackView()
		h.fake.previewOf = map[string]usecases.RestrictionPreview{
			"RACK_FACE": {Area: "RACK_FACE", LocationCodes: rackCodes, Open: &open, LegsToCancel: 2, LegsHeld: 3},
			"GTP":       {Area: "GTP", LocationCodes: gtpCodes, LegsToCancel: 0, LegsHeld: 7}}
		got := h.decoded(h.call("request_area_restriction", request(extra)))
		want := map[string]any{"dry_run": true, "proposal": map[string]any{"area": "RACK_FACE", "location_codes": []any{rackCodes[0], rackCodes[1]},
			"open": wireRack(), "legs_to_cancel": float64(2), "legs_held": float64(3), "requests_refused": true}}
		if !reflect.DeepEqual(got, want) || len(h.fake.requests) != 0 || !reflect.DeepEqual(h.fake.previews, []usecases.RestrictionRequest{{ID: wantID, Area: "RACK_FACE",
			Reason: "maintenance inside the rack face", RequestedBy: "supervisor-1"}}) || h.fake.calls() != 1 {
			t.Fatalf("%s: answer %v, want %v; calls: requests %v previews %v", name, got, want, h.fake.requests, h.fake.previews)
		}
		other := h.decoded(h.call("request_area_restriction", args(map[string]any{"area": "GTP", "reason": "a jam", "requestedBy": "s"})))
		wantOther := map[string]any{"dry_run": true, "proposal": map[string]any{"area": "GTP", "location_codes": []any{"ST1"}, "open": nil,
			"legs_to_cancel": float64(0), "legs_held": float64(7), "requests_refused": true}}
		if !reflect.DeepEqual(other, wantOther) {
			t.Fatalf("%s: the second area answered %v, want %v", name, other, wantOther)
		}
	}
}

func TestAProposalOfAnAreaWithNoLocationCodesListsAnEmptyArrayNotNull(t *testing.T) {
	h := newWriters(t)
	h.fake.previewOf["RACK_FACE"] = usecases.RestrictionPreview{Area: "RACK_FACE"}
	got := h.decoded(h.call("request_area_restriction", request(nil)))["proposal"].(map[string]any)
	if !reflect.DeepEqual(got["location_codes"], []any{}) {
		t.Fatalf("location_codes = %#v, want []", got["location_codes"])
	}
}

func TestAnExecutionNeedsARestrictionIDAndNothingIsCalledWithout(t *testing.T) {
	for _, id := range []string{"absent", "", "   \t"} {
		h := newWriters(t)
		extra := map[string]any{"dryRun": false, "restrictionId": id}
		if id == "absent" {
			delete(extra, "restrictionId")
		}
		res := h.call("request_area_restriction", request(extra))
		if got := errorText(res); !strings.Contains(got, "invalid-argument: restrictionId is required to execute") || h.fake.calls() != 0 {
			t.Fatalf("id %q: error %q, calls %d", id, got, h.fake.calls())
		}
	}
}

func TestAnExecutionRequestsOnceAndStampsTheApprovalAndAnswersTheView(t *testing.T) {
	h := newWriters(t)
	h.fake.views["ar-1"] = rackView()
	res := h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": " ar-1 ", "proposalId": "prop-9",
		"approvedBy": "shift-lead", "agentId": "warehouse-ops-agent"}))
	want := []usecases.RestrictionRequest{{ID: "ar-1", Area: "RACK_FACE", Reason: "maintenance inside the rack face", RequestedBy: "supervisor-1",
		InitiatedBy: &arearestriction.InitiatedBy{Via: "mcp", ProposalID: "prop-9", ApprovedBy: "shift-lead", AgentID: "warehouse-ops-agent"}}}
	if !reflect.DeepEqual(h.fake.requests, want) || h.fake.calls() != 1 {
		t.Fatalf("RequestRestriction called with %+v, want %+v (calls %d)", h.fake.requests, want, h.fake.calls())
	}
	if got, w := h.decoded(res), map[string]any{"dry_run": false, "restriction": wireRack()}; !reflect.DeepEqual(got, w) {
		t.Fatalf("answer %v, want %v", got, w)
	}
}

func TestAnExecutionWithoutAnApprovalStillSaysItCameThroughMCP(t *testing.T) {
	h := newWriters(t)
	h.fake.views["ar-1"] = rackView()
	h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1"}))
	if got := h.fake.requests[0].InitiatedBy; !reflect.DeepEqual(got, &arearestriction.InitiatedBy{Via: "mcp"}) {
		t.Fatalf("InitiatedBy = %+v, want only Via mcp", got)
	}
}

func TestAnAttributionFieldThatIsNotAnameIsRefusedBeforeAnythingIsCalled(t *testing.T) {
	long := strings.Repeat("x", 129)
	for _, field := range []string{"proposalId", "approvedBy", "agentId"} {
		for _, bad := range []string{long, "a\nb"} {
			h := newWriters(t)
			res := h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1", field: bad}))
			if got := errorText(res); !strings.Contains(got, "invalid-argument: "+field) || h.fake.calls() != 0 {
				t.Fatalf("%s=%q: error %q, calls %d", field, bad, got, h.fake.calls())
			}
			dry := h.call("request_area_restriction", request(map[string]any{"restrictionId": "ar-1", field: bad}))
			if got := errorText(dry); !strings.Contains(got, "invalid-argument: "+field) || h.fake.calls() != 0 {
				t.Fatalf("dry run %s=%q: error %q, calls %d", field, bad, got, h.fake.calls())
			}
			lift := h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "s", "dryRun": false, field: bad}))
			if got := errorText(lift); !strings.Contains(got, "invalid-argument: "+field) || h.fake.calls() != 0 {
				t.Fatalf("lift %s=%q: error %q, calls %d", field, bad, got, h.fake.calls())
			}
		}
	}
	h := newWriters(t)
	h.fake.views["ar-1"] = rackView()
	ok := strings.Repeat("é", 128)
	h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1", "proposalId": ok}))
	if len(h.fake.requests) != 1 || h.fake.requests[0].InitiatedBy.ProposalID != ok {
		t.Fatalf("a 128-character attribution was not accepted: %+v", h.fake.requests)
	}
}

func TestABlankAreaIsInvalidInBothModesAndNothingIsCalled(t *testing.T) {
	for _, dry := range []any{nil, true, false} {
		for _, area := range []string{"", "  "} {
			h := newWriters(t)
			res := h.call("request_area_restriction", args(map[string]any{"area": area, "reason": "r", "requestedBy": "s", "dryRun": dry, "restrictionId": "ar-1"}))
			if got := errorText(res); !strings.Contains(got, "invalid-argument: area is required") || h.fake.calls() != 0 {
				t.Fatalf("dryRun %v area %q: error %q, calls %d", dry, area, got, h.fake.calls())
			}
		}
	}
}

// errorTable is the catalogue of the five use-case errors and the code the tool answers for each.
var errorTable = []struct {
	err  error
	code string
}{
	{usecases.ErrInvalidRestriction, "invalid-argument"},
	{usecases.ErrUnknownArea, "unknown-area"},
	{usecases.ErrAreaAlreadyRestricted, "area-already-restricted"},
	{usecases.ErrRestrictionConflict, "area-restriction-conflict"},
	{usecases.ErrRestrictionNotFound, "area-restriction-not-found"},
}

func TestEveryRestrictionErrorIsAToolErrorWithItsCodeAndItsDetail(t *testing.T) {
	inputs := []struct{ tool, mode, in string }{
		{"request_area_restriction", "execute", request(map[string]any{"dryRun": false, "restrictionId": "ar-1"})},
		{"request_area_restriction", "dry run", request(nil)},
		{"lift_area_restriction", "execute", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "s", "dryRun": false})},
		{"lift_area_restriction", "dry run", args(map[string]any{"restrictionId": "ar-1", "requestedBy": "s"})},
	}
	for _, c := range errorTable {
		for name, err := range map[string]error{"bare": c.err, "wrapped": fmt.Errorf("%w: the detail", c.err)} {
			for _, in := range inputs {
				h := newWriters(t)
				h.fake.err = err
				res := h.call(in.tool, in.in)
				if got, want := errorText(res), c.code+": "+err.Error(); !res.IsError || !strings.Contains(got, want) {
					t.Errorf("%s %s %s %v: error %q, want it to contain %q", in.tool, in.mode, name, c.err, got, want)
				}
			}
		}
	}
}

func TestAnUnexpectedErrorIsReportedGenericallyAndNeverLeaksItsText(t *testing.T) {
	for _, tool := range []string{"request_area_restriction", "lift_area_restriction"} {
		h := newWriters(t)
		h.fake.err = errors.New("dial tcp postgres://user@db: connection refused")
		in := args(map[string]any{"area": "RACK_FACE", "reason": "r", "requestedBy": "s", "restrictionId": "ar-1", "dryRun": false})
		if tool == "lift_area_restriction" {
			in = args(map[string]any{"restrictionId": "ar-1", "requestedBy": "s", "dryRun": false})
		}
		got := errorText(h.call(tool, in))
		if !strings.Contains(got, "internal-error: an unexpected internal error occurred") || strings.Contains(got, "postgres") {
			t.Fatalf("%s: error %q", tool, got)
		}
	}
}

func TestALiftWithoutDryRunOrWithDryRunTrueReadsTheRestrictionAndLiftsNothing(t *testing.T) {
	for name, extra := range map[string]map[string]any{"absent": nil, "true": {"dryRun": true}} {
		h := newWriters(t)
		h.fake.views["ar-1"], h.fake.views["ar-2"] = rackView(), gtpView()
		in := map[string]any{"restrictionId": " ar-2 ", "requestedBy": "supervisor-3"}
		for k, v := range extra {
			in[k] = v
		}
		got := h.decoded(h.call("lift_area_restriction", args(in)))
		want := map[string]any{"dry_run": true, "restriction": wireGtp()}
		if !reflect.DeepEqual(got, want) || len(h.fake.lifts) != 0 || !reflect.DeepEqual(h.fake.gets, []string{"ar-2"}) || h.fake.calls() != 1 {
			t.Fatalf("%s: answer %v, want %v; lifts %v gets %v", name, got, want, h.fake.lifts, h.fake.gets)
		}
	}
}

func TestALiftExecutionLiftsOnceWithTheRequesterAndTheAttribution(t *testing.T) {
	h := newWriters(t)
	h.fake.views["ar-2"] = gtpView()
	res := h.call("lift_area_restriction", args(map[string]any{"restrictionId": " ar-2 ", "requestedBy": " supervisor-3 ", "dryRun": false,
		"proposalId": "prop-10", "approvedBy": "shift-lead", "agentId": "warehouse-ops-agent"}))
	want := []liftCall{{"ar-2", "supervisor-3", &arearestriction.InitiatedBy{Via: "mcp", ProposalID: "prop-10", ApprovedBy: "shift-lead", AgentID: "warehouse-ops-agent"}}}
	if !reflect.DeepEqual(h.fake.lifts, want) || h.fake.calls() != 1 {
		t.Fatalf("LiftRestriction called with %+v, want %+v (calls %d)", h.fake.lifts, want, h.fake.calls())
	}
	if got, w := h.decoded(res), map[string]any{"dry_run": false, "restriction": wireGtp()}; !reflect.DeepEqual(got, w) {
		t.Fatalf("answer %v, want %v", got, w)
	}
}

func TestALiftNeedsARestrictionIDAndARequesterInBothModes(t *testing.T) {
	for _, dry := range []any{nil, true, false} {
		for _, c := range []struct{ id, by, want string }{
			{"", "s", "restrictionId is required"}, {"  ", "s", "restrictionId is required"},
			{"ar-1", "", "requestedBy is required"}, {"ar-1", " \t", "requestedBy is required"},
		} {
			h := newWriters(t)
			res := h.call("lift_area_restriction", args(map[string]any{"restrictionId": c.id, "requestedBy": c.by, "dryRun": dry}))
			if got := errorText(res); !strings.Contains(got, "invalid-argument: "+c.want) || h.fake.calls() != 0 {
				t.Fatalf("dryRun %v id %q by %q: error %q, calls %d", dry, c.id, c.by, got, h.fake.calls())
			}
		}
	}
}

func TestEveryNameIsTrimmedBeforeItIsUsed(t *testing.T) {
	h := newWriters(t)
	h.fake.views["ar-1"], h.fake.views["ar-2"] = rackView(), gtpView()
	h.call("request_area_restriction", args(map[string]any{"area": "  RACK_FACE\t", "reason": "r", "requestedBy": "s"}))
	h.call("request_area_restriction", args(map[string]any{"area": " RACK_FACE ", "reason": "r", "requestedBy": "s", "dryRun": false, "restrictionId": " ar-1 ",
		"proposalId": " prop-9 ", "approvedBy": "\tshift-lead ", "agentId": " ops-agent\n"}))
	h.call("lift_area_restriction", args(map[string]any{"restrictionId": " ar-2 ", "requestedBy": " s ", "dryRun": false,
		"proposalId": " prop-10 ", "approvedBy": " shift-lead ", "agentId": " ops-agent "}))
	want := &arearestriction.InitiatedBy{Via: "mcp", ProposalID: "prop-9", ApprovedBy: "shift-lead", AgentID: "ops-agent"}
	wantLift := &arearestriction.InitiatedBy{Via: "mcp", ProposalID: "prop-10", ApprovedBy: "shift-lead", AgentID: "ops-agent"}
	if !reflect.DeepEqual(h.fake.previews, []usecases.RestrictionRequest{{Area: "RACK_FACE", Reason: "r", RequestedBy: "s"}}) || len(h.fake.requests) != 1 || h.fake.requests[0].Area != "RACK_FACE" ||
		h.fake.requests[0].ID != "ar-1" || !reflect.DeepEqual(h.fake.requests[0].InitiatedBy, want) ||
		len(h.fake.lifts) != 1 || h.fake.lifts[0].id != "ar-2" || h.fake.lifts[0].by != "s" || !reflect.DeepEqual(h.fake.lifts[0].via, wantLift) {
		t.Fatalf("previews %v, requests %+v, lifts %+v", h.fake.previews, h.fake.requests, h.fake.lifts)
	}
}

func TestAnAttributionOf128CharactersIsAcceptedAnd129IsRefusedWhateverTheWidthOfACharacter(t *testing.T) {
	for name, r := range map[string]string{"1 byte": "a", "2 bytes": "é", "3 bytes": "世", "4 bytes": "😀"} {
		h := newWriters(t)
		h.fake.views["ar-1"] = rackView()
		for _, n := range []int{128, 129} {
			res := h.call("request_area_restriction", request(map[string]any{"dryRun": false, "restrictionId": "ar-1", "agentId": strings.Repeat(r, n)}))
			refused := strings.Contains(errorText(res), "invalid-argument: agentId")
			if refused != (n == 129) {
				t.Errorf("%s, %d characters: refused = %v (%q)", name, n, refused, errorText(res))
			}
		}
	}
}

// A restriction read from a database in another time zone is still shown in UTC, as REST shows it: every instant of
// the view, on a proposal's open restriction and on a lift's answer.
func TestEveryInstantOfARestrictionIsShownInUTCWhateverZoneTheViewHolds(t *testing.T) {
	zone := time.FixedZone("UTC+3", 3*3600)
	in := func(d time.Duration) time.Time { return t0.Add(d).In(zone) }
	view := gtpView()
	view.RequestedAt, view.ClearedAt = in(0), in(time.Second)
	view.LiftRequestedAt, view.LiftedAt = in(2*time.Second), in(3*time.Second)
	h := newWriters(t)
	h.fake.views["ar-2"] = view
	h.fake.previewOf["GTP"] = usecases.RestrictionPreview{Area: "GTP", LocationCodes: gtpCodes, Open: &view}
	want := wireGtp()
	lift := h.decoded(h.call("lift_area_restriction", args(map[string]any{"restrictionId": "ar-2", "requestedBy": "s"})))["restriction"]
	open := h.decoded(h.call("request_area_restriction", args(map[string]any{"area": "GTP", "reason": "a jam", "requestedBy": "s"})))["proposal"].(map[string]any)["open"]
	for name, got := range map[string]any{"a lift's answer": lift, "a proposal's open restriction": open} {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}
