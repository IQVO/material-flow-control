package http_test

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

func (a *api) tickRestrictions() {
	a.t.Helper()
	if _, err := a.svc.TickRestrictions(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
}

func refusal(code string) error {
	return &subsystem.Refusal{Status: http.StatusServiceUnavailable, Code: code, Retryable: true}
}

var codesOfRackFace = []any{"WH1-AUTO-ASRS-ASRS1-01-00-OUT1", "WH1-AUTO-ASRS-ASRS1-02-00-OUT2"}

// A stalled restriction whose close the producer refused shows the stall, its cause and the refusal's code.
func TestAStalledRestrictionShowsItsCauseAndTheCodeOfTheRefusedClose(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	a.amr.Answer(refusal("area-not-found"))
	a.tickRestrictions()
	if err := a.svc.OnTrafficAreaClearanceStalled(t.Context(), "ev-1", "TrafficAreaClearanceStalled",
		facts.TrafficAreaClearanceStalled{FleetID: "AMR1", AreaID: "RACK_FACE", ClosureID: "c-1", MapVersion: "v1", At: t0}); err != nil {
		t.Fatal(err)
	}
	_, body := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	want := map[string]any{"restriction_id": "ar-1", "area": "RACK_FACE", "location_codes": codesOfRackFace, "status": "REQUESTED",
		"stalled": true, "stall_cause": "CLEARANCE_STALLED", "reason": "maintenance inside the rack face", "requested_by": "supervisor-1",
		"requested_at": "2026-11-20T08:00:00Z", "close_attempts": float64(1), "reopen_attempts": float64(0), "close_error": "area-not-found"}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("stalled view\n got %v\nwant %v", body, want)
	}
}

// A cleared restriction whose lift the producer refused shows every time, the requester of the lift and the code.
func TestALiftingRestrictionShowsItsTimesItsRequesterAndTheCodeOfTheRefusedReopening(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	a.tickRestrictions()
	a.closed("RACK_FACE")
	a.clock.Advance(10 * time.Second)
	a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", map[string]any{"requested_by": "supervisor-2"})
	a.amr.Answer(refusal("closure-busy"))
	a.tickRestrictions()
	_, body := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	want := map[string]any{"restriction_id": "ar-1", "area": "RACK_FACE", "location_codes": codesOfRackFace, "status": "LIFTING",
		"stalled": false, "reason": "maintenance inside the rack face", "requested_by": "supervisor-1", "requested_at": "2026-11-20T08:00:00Z",
		"cleared_at": "2026-11-20T08:00:00Z", "lift_requested_at": "2026-11-20T08:00:10Z", "lifted_by": "supervisor-2",
		"close_attempts": float64(1), "reopen_attempts": float64(1), "reopen_error": "closure-busy"}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("lifting view\n got %v\nwant %v", body, want)
	}
}

// The lifted view adds when, and the listing of one restriction shows what the single read shows.
func TestALiftedRestrictionShowsWhenItWasLiftedAndTheListShowsTheSameView(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	_, one := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	_, list := a.do(http.MethodGet, "/area-restrictions", "", nil)
	if got := listOf(t, list); len(got) != 1 || !reflect.DeepEqual(got[0], any(one)) {
		t.Fatalf("list %v, single %v", got, one)
	}
	a.clock.Advance(time.Minute)
	a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", map[string]any{"requested_by": "supervisor-2"})
	a.clock.Advance(time.Minute)
	a.reopened("RACK_FACE")
	_, lifted := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	if lifted["lifted_at"] != "2026-11-20T08:02:00Z" || lifted["lift_requested_at"] != "2026-11-20T08:01:00Z" || lifted["status"] != "LIFTED" {
		t.Fatalf("lifted view = %v", lifted)
	}
}
