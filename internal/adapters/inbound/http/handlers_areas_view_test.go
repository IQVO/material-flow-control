package http_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	mfchttp "github.com/IQVO/material-flow-control/internal/adapters/inbound/http"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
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

// brokenReads makes every read of the restrictions fail, as a database that is down does.
type brokenReads struct{ ports.Restrictions }

var errDown = errors.New("the database is down")

func (brokenReads) Get(context.Context, string) (arearestriction.State, error) {
	return arearestriction.State{}, errDown
}

func (brokenReads) Open(context.Context) ([]arearestriction.State, error) { return nil, errDown }

func TestARestrictionRouteAnswers500WhenTheStoreCannotBeRead(t *testing.T) {
	a := newAreaAPIWith(t, func(r ports.Restrictions) ports.Restrictions { return brokenReads{r} })
	for _, c := range []struct{ method, path, key string }{{http.MethodGet, "/area-restrictions", ""}, {http.MethodGet, "/area-restrictions/ar-1", ""},
		{http.MethodPost, "/area-restrictions/ar-1/lifting", "k-1"}, {http.MethodPost, "/area-restrictions", "k-2"}} {
		var body any
		if c.method == http.MethodPost && c.key == "k-2" {
			body = restrict("ar-1", "RACK_FACE")
		}
		if c.method == http.MethodPost && c.key == "k-1" {
			body = map[string]any{"requested_by": "supervisor-2"}
		}
		rec, out := a.do(c.method, c.path, c.key, body)
		if rec.Code != http.StatusInternalServerError || out["code"] != "internal-error" {
			t.Errorf("%s %s = %d %v", c.method, c.path, rec.Code, out)
		}
	}
}

// A body that is only white space is no body: a lift names who asks, so it is a bad request.
func TestALiftWithABodyOfWhiteSpaceOnlyIsABadRequest(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	rec := a.raw(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", " \n\t ")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"bad-request"`) {
		t.Fatalf("lift = %d %s", rec.Code, rec.Body.String())
	}
	if _, body := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil); body["status"] != "REQUESTED" || body["lifted_by"] != nil {
		t.Fatalf("a refused lift changed the restriction: %v", body)
	}
}

// A body that cannot be read is a bad request, not a lift by nobody. The idempotency middleware reads the body
// first, so the handler is driven without it.
func TestALiftWhoseBodyCannotBeReadIsABadRequest(t *testing.T) {
	a := newAreaAPI(t, func(s *mfchttp.Server) { s.Idempotency = nil })
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	req := httptest.NewRequest(http.MethodPost, "/area-restrictions/ar-1/lifting", iotest.ErrReader(errDown))
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"bad-request"`) {
		t.Fatalf("lift = %d %s", rec.Code, rec.Body.String())
	}
	if _, body := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil); body["status"] != "REQUESTED" {
		t.Fatalf("the restriction was lifted: %v", body)
	}
}
