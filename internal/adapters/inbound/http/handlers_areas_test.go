package http_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	mfchttp "github.com/IQVO/material-flow-control/internal/adapters/inbound/http"
	"github.com/IQVO/material-flow-control/internal/application/facts"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/config"
)

const twoAreas = `areas:
  - name: RACK_FACE
    locationCodes: [WH1-AUTO-ASRS-ASRS1-01-00-OUT1, WH1-AUTO-ASRS-ASRS1-02-00-OUT2]
    amr: {fleetId: AMR1, areaId: RACK_FACE}
  - name: GTP
    locationCodes: [ST1]
    amr: {fleetId: AMR1, areaId: STATION_1}
`

// newAreaAPI is the router over the example floor with two automation areas.
func newAreaAPI(t *testing.T, opts ...func(*mfchttp.Server)) *api {
	t.Helper()
	return newAreaAPIWith(t, func(r ports.Restrictions) ports.Restrictions { return r }, opts...)
}

// newAreaAPIWith is newAreaAPI with the restriction repository wrapped by wrap.
func newAreaAPIWith(t *testing.T, wrap func(ports.Restrictions) ports.Restrictions, opts ...func(*mfchttp.Server)) *api {
	t.Helper()
	b, err := os.ReadFile("../../../../config/flow-layout.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	l, err := config.ParseLayout(append(b, twoAreas...))
	if err != nil {
		t.Fatal(err)
	}
	return newAPIRestrictions(t, l, wrap, opts...)
}

func restrict(id, area string) map[string]any {
	return map[string]any{"restriction_id": id, "area": area, "reason": "maintenance inside the rack face", "requested_by": "supervisor-1"}
}

// closed feeds the producer's fact that the bound area is closed.
func (a *api) closed(areaID string) {
	a.t.Helper()
	if err := a.svc.OnTrafficAreaClosed(a.t.Context(), "ev-closed-"+areaID, "TrafficAreaClosed",
		facts.TrafficAreaClosed{FleetID: "AMR1", AreaID: areaID, ClosureID: "c-1", MapVersion: "v1", At: t0}); err != nil {
		a.t.Fatal(err)
	}
}

func (a *api) published(name string) int {
	n := 0
	for _, ev := range a.events.All() {
		if strings.HasSuffix(reflect.TypeOf(ev).String(), "."+name) {
			n++
		}
	}
	return n
}

func TestARestrictionRequestAnswers202WithItsLocationAndOnlyLocationVocabulary(t *testing.T) {
	a := newAreaAPI(t)
	rec, body := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	want := map[string]any{"restriction_id": "ar-1", "area": "RACK_FACE", "status": "REQUESTED", "stalled": false,
		"location_codes": []any{"WH1-AUTO-ASRS-ASRS1-01-00-OUT1", "WH1-AUTO-ASRS-ASRS1-02-00-OUT2"},
		"reason":         "maintenance inside the rack face", "requested_by": "supervisor-1", "requested_at": "2026-11-20T08:00:00Z",
		"close_attempts": float64(0), "reopen_attempts": float64(0)}
	if rec.Code != http.StatusAccepted || rec.Header().Get("Location") != "/area-restrictions/ar-1" || !reflect.DeepEqual(body, want) {
		t.Fatalf("request = %d %v %v, want %v", rec.Code, rec.Header(), body, want)
	}
	for _, word := range []string{"AMR1", "STATION_1", "fleet", "handoff"} {
		if strings.Contains(rec.Body.String(), word) {
			t.Fatalf("the body names %q: %s", word, rec.Body.String())
		}
	}
}

func TestTheSameRestrictionUnderTheSameKeyReplaysAndPublishesOnce(t *testing.T) {
	a := newAreaAPI(t)
	first, body := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	again, body2 := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	if again.Code != http.StatusAccepted || again.Header().Get("Idempotency-Replayed") != "true" || !reflect.DeepEqual(body2, body) ||
		first.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("replay = %d %v %v, first %v", again.Code, again.Header(), body2, first.Header())
	}
	other, body3 := a.do(http.MethodPost, "/area-restrictions", "k-2", restrict("ar-1", "RACK_FACE"))
	if other.Code != http.StatusAccepted || other.Header().Get("Idempotency-Replayed") != "" || !reflect.DeepEqual(body3, body) {
		t.Fatalf("the same id under a new key = %d %v %v, want the restriction's current view", other.Code, other.Header(), body3)
	}
	if n := a.published("AreaRestricted"); n != 1 {
		t.Fatalf("AreaRestricted published %d times, want 1", n)
	}
}

func TestARestrictionIDUsedWithAnotherReasonIsAConflictThatIsStored(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	other := restrict("ar-1", "RACK_FACE")
	other["reason"] = "another reason"
	rec, body := a.do(http.MethodPost, "/area-restrictions", "k-2", other)
	if rec.Code != http.StatusConflict || body["code"] != "area-restriction-conflict" || body["status"] != float64(409) {
		t.Fatalf("conflict = %d %v", rec.Code, body)
	}
	again, _ := a.do(http.MethodPost, "/area-restrictions", "k-2", other)
	if again.Code != http.StatusConflict || again.Header().Get("Idempotency-Replayed") != "true" || a.idem.Rows("k-2") != 1 {
		t.Fatalf("the 409 is FINAL: replay = %d %v rows %d", again.Code, again.Header(), a.idem.Rows("k-2"))
	}
}

func TestAnotherIDForARestrictedAreaIsRefusedAndTheRefusalIsStored(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	rec, body := a.do(http.MethodPost, "/area-restrictions", "k-2", restrict("ar-2", "RACK_FACE"))
	if rec.Code != http.StatusConflict || body["code"] != "area-already-restricted" {
		t.Fatalf("second restriction = %d %v", rec.Code, body)
	}
	again, _ := a.do(http.MethodPost, "/area-restrictions", "k-2", restrict("ar-2", "RACK_FACE"))
	if again.Code != http.StatusConflict || again.Header().Get("Idempotency-Replayed") != "true" || a.idem.Rows("k-2") != 1 {
		t.Fatalf("the 409 is FINAL: replay = %d %v rows %d", again.Code, again.Header(), a.idem.Rows("k-2"))
	}
	if _, body := a.do(http.MethodPost, "/area-restrictions", "k-3", restrict("ar-3", "GTP")); body["status"] != "REQUESTED" {
		t.Fatalf("another area is free: %v", body)
	}
}

func TestAnUnknownAreaIs422WithItsCodeAndIsStored(t *testing.T) {
	a := newAreaAPI(t)
	rec, body := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "NOWHERE"))
	if rec.Code != http.StatusUnprocessableEntity || body["code"] != "unknown-area" || body["title"] != "The automation area is not declared in the layout" ||
		!strings.HasSuffix(body["type"].(string), "/unknown-area") || body["instance"] != "/area-restrictions" {
		t.Fatalf("unknown area = %d %v", rec.Code, body)
	}
	again, _ := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "NOWHERE"))
	if again.Code != http.StatusUnprocessableEntity || again.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("the 422 is FINAL: replay = %d %v", again.Code, again.Header())
	}
}

func TestABadRestrictionRequestIsRefusedBeforeAnythingIsRecorded(t *testing.T) {
	long := strings.Repeat("x", 201)
	for name, c := range map[string]struct {
		body map[string]any
		key  string
		code int
		slug string
	}{
		"unknown field":   {map[string]any{"restriction_id": "ar-1", "area": "GTP", "reason": "r", "requested_by": "s", "fleet_id": "AMR1"}, "k", 400, "bad-request"},
		"blank reason":    {map[string]any{"restriction_id": "ar-1", "area": "GTP", "reason": "  ", "requested_by": "s"}, "k", 400, "invalid-parameter"},
		"reason too long": {map[string]any{"restriction_id": "ar-1", "area": "GTP", "reason": long, "requested_by": "s"}, "k", 400, "invalid-parameter"},
		"blank id":        {map[string]any{"restriction_id": "", "area": "GTP", "reason": "r", "requested_by": "s"}, "k", 400, "invalid-parameter"},
		"blank requester": {map[string]any{"restriction_id": "ar-1", "area": "GTP", "reason": "r", "requested_by": ""}, "k", 400, "invalid-parameter"},
		"control in area": {map[string]any{"restriction_id": "ar-1", "area": "G\u0001TP", "reason": "r", "requested_by": "s"}, "k", 400, "invalid-parameter"},
		"missing key":     {restrict("ar-1", "GTP"), "", 400, "idempotency-key-required"},
	} {
		a := newAreaAPI(t)
		rec, body := a.do(http.MethodPost, "/area-restrictions", c.key, c.body)
		if rec.Code != c.code || body["code"] != c.slug {
			t.Fatalf("%s = %d %v, want %d %s", name, rec.Code, body, c.code, c.slug)
		}
		if rows, _ := a.svc.OpenRestrictions(t.Context()); len(rows) != 0 || a.published("AreaRestricted") != 0 {
			t.Fatalf("%s recorded %v", name, rows)
		}
	}
}

func TestARestrictionIDIsAtMostOneHundredCharactersNotBytes(t *testing.T) {
	for name, c := range map[string]struct {
		id   string
		code int
	}{
		"100 ascii":             {strings.Repeat("a", 100), http.StatusAccepted},
		"101 ascii":             {strings.Repeat("a", 101), http.StatusBadRequest},
		"100 three-byte runes":  {strings.Repeat("€", 100), http.StatusAccepted},
		"101 three-byte runes":  {strings.Repeat("€", 101), http.StatusBadRequest},
		"100 two-byte runes":    {strings.Repeat("é", 100), http.StatusAccepted},
		"100 four-byte runes":   {strings.Repeat("😀", 100), http.StatusAccepted},
		"128 ascii (path max)":  {strings.Repeat("a", 128), http.StatusBadRequest},
		"a control in the name": {"ar\u0007", http.StatusBadRequest},
	} {
		a := newAreaAPI(t)
		rec, body := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict(c.id, "GTP"))
		if rec.Code != c.code || (c.code == http.StatusBadRequest && body["code"] != "invalid-parameter") {
			t.Fatalf("%s = %d %v, want %d", name, rec.Code, body, c.code)
		}
	}
}

func TestAnAreaAndARequesterAreAtMost128Characters(t *testing.T) {
	a := newAreaAPI(t)
	for _, field := range []string{"area", "requested_by"} {
		body := restrict("ar-1", "GTP")
		body[field] = strings.Repeat("a", 129)
		if rec, out := a.do(http.MethodPost, "/area-restrictions", "k-"+field, body); rec.Code != http.StatusBadRequest || out["code"] != "invalid-parameter" {
			t.Fatalf("%s of 129 = %d %v", field, rec.Code, out)
		}
	}
	ok := restrict("ar-1", "GTP")
	ok["requested_by"] = strings.Repeat("r", 128)
	if rec, out := a.do(http.MethodPost, "/area-restrictions", "k-ok", ok); rec.Code != http.StatusAccepted {
		t.Fatalf("a 128 character requester = %d %v", rec.Code, out)
	}
}

func TestAnAreaRestrictionPostIsRefusedWhileTheSubsystemFactsAreBeingApplied(t *testing.T) {
	gate := func(s *mfchttp.Server) { s.CaughtUp = func() error { return errors.New("lag 3") } }
	a := newAreaAPI(t, gate)
	for _, path := range []string{"/area-restrictions", "/area-restrictions/ar-1/lifting"} {
		rec, body := a.do(http.MethodPost, path, "k-1", restrict("ar-1", "GTP"))
		if rec.Code != http.StatusServiceUnavailable || body["code"] != "dependency-unavailable" || a.idem.Rows("k-1") != 0 {
			t.Fatalf("%s = %d %v rows %d", path, rec.Code, body, a.idem.Rows("k-1"))
		}
	}
	if rec, _ := a.do(http.MethodGet, "/area-restrictions", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("a read is not gated: %d", rec.Code)
	}
}

// raw drives the router with a body that is not JSON of a map.
func (a *api) raw(method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

func TestAMalformedRestrictionBodyIs400BadRequest(t *testing.T) {
	a := newAreaAPI(t)
	for name, body := range map[string]string{"empty": "", "text": "nope", "two values": `{} {}`, "trailing closer": `{"restriction_id":"a"}}`} {
		if rec := a.raw(http.MethodPost, "/area-restrictions", "k-"+strings.ReplaceAll(name, " ", "-"), body); rec.Code != http.StatusBadRequest ||
			!strings.Contains(rec.Body.String(), `"bad-request"`) {
			t.Fatalf("%s = %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// reopened feeds the producer's fact that the bound area is open to traffic again.
func (a *api) reopened(areaID string) {
	a.t.Helper()
	if err := a.svc.OnTrafficAreaReopened(a.t.Context(), "ev-reopened-"+areaID, "TrafficAreaReopened",
		facts.TrafficAreaReopened{FleetID: "AMR1", AreaID: areaID, ClosureID: "c-1", MapVersion: "v1", At: t0}); err != nil {
		a.t.Fatal(err)
	}
}
