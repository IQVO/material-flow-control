package http_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// listOf is the area_restrictions array of an answer; a missing or null one fails the test.
func listOf(t *testing.T, body map[string]any) []any {
	t.Helper()
	list, ok := body["area_restrictions"].([]any)
	if !ok {
		t.Fatalf("area_restrictions is not an array: %v", body)
	}
	return list
}

func TestOneRestrictionIsReadWithEveryOptionalFieldOnlyWhenSet(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	rec, body := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	if rec.Code != http.StatusOK || body["status"] != "REQUESTED" || body["restriction_id"] != "ar-1" {
		t.Fatalf("get = %d %v", rec.Code, body)
	}
	for _, absent := range []string{"cleared_at", "lift_requested_at", "lifted_at", "lifted_by", "stall_cause", "close_error", "reopen_error"} {
		if _, ok := body[absent]; ok {
			t.Fatalf("%s is present on a fresh restriction: %v", absent, body)
		}
	}
	a.closed("RACK_FACE")
	_, cleared := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	if cleared["status"] != "CLEARED" || cleared["cleared_at"] != "2026-11-20T08:00:00Z" {
		t.Fatalf("cleared = %v", cleared)
	}
}

func TestAnUnknownRestrictionIs404AndABadPathIDIs400(t *testing.T) {
	a := newAreaAPI(t)
	rec, body := a.do(http.MethodGet, "/area-restrictions/ghost", "", nil)
	if rec.Code != http.StatusNotFound || body["code"] != "area-restriction-not-found" || body["title"] != "Area restriction not found" {
		t.Fatalf("unknown = %d %v", rec.Code, body)
	}
	for _, path := range []string{"/area-restrictions/" + strings.Repeat("a", 129), "/area-restrictions/" + strings.Repeat("a", 129) + "/lifting"} {
		method := http.MethodGet
		if strings.HasSuffix(path, "/lifting") {
			method = http.MethodPost
		}
		if rec, body := a.do(method, path, "k-1", nil); rec.Code != http.StatusBadRequest || body["code"] != "invalid-parameter" {
			t.Fatalf("%s %s = %d %v", method, path, rec.Code, body)
		}
	}
}

func TestTheOpenRestrictionsAreListedInAreaOrderAndNeverNull(t *testing.T) {
	a := newAreaAPI(t)
	for _, path := range []string{"/area-restrictions", "/area-restrictions?open=true"} {
		rec, body := a.do(http.MethodGet, path, "", nil)
		if list, ok := body["area_restrictions"].([]any); rec.Code != http.StatusOK || !ok || len(list) != 0 || !strings.Contains(rec.Body.String(), `"area_restrictions":[]`) {
			t.Fatalf("%s empty = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	a.do(http.MethodPost, "/area-restrictions", "k-2", restrict("ar-2", "GTP"))
	for _, path := range []string{"/area-restrictions", "/area-restrictions?open=true"} {
		_, body := a.do(http.MethodGet, path, "", nil)
		var got []string
		for _, r := range listOf(t, body) {
			got = append(got, r.(map[string]any)["area"].(string))
		}
		if !reflect.DeepEqual(got, []string{"GTP", "RACK_FACE"}) {
			t.Fatalf("%s areas = %v, want GTP then RACK_FACE", path, got)
		}
	}
}

func TestOnlyTrueIsAnOpenFilter(t *testing.T) {
	a := newAreaAPI(t)
	for _, q := range []string{"?open=false", "?open=", "?open=TRUE", "?open=1", "?open=true&open=false"} {
		rec, body := a.do(http.MethodGet, "/area-restrictions"+q, "", nil)
		if rec.Code != http.StatusBadRequest || body["code"] != "invalid-parameter" {
			t.Fatalf("%s = %d %v", q, rec.Code, body)
		}
	}
}

func TestALiftedRestrictionLeavesTheOpenListAndIsStillReadById(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", map[string]any{"requested_by": "supervisor-2"})
	a.reopened("RACK_FACE")
	_, list := a.do(http.MethodGet, "/area-restrictions?open=true", "", nil)
	if got := listOf(t, list); len(got) != 0 {
		t.Fatalf("open after the lift = %v", got)
	}
	_, one := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil)
	if one["status"] != "LIFTED" || one["lifted_by"] != "supervisor-2" || one["lifted_at"] != "2026-11-20T08:00:00Z" || one["lift_requested_at"] != "2026-11-20T08:00:00Z" {
		t.Fatalf("lifted = %v", one)
	}
	if rec, body := a.do(http.MethodPost, "/area-restrictions", "k-3", restrict("ar-2", "RACK_FACE")); rec.Code != http.StatusAccepted || body["status"] != "REQUESTED" {
		t.Fatalf("the area is free again: %d %v", rec.Code, body)
	}
}

func TestALiftAnswers202LiftingAndNamesTheRequesterOnlyFromTheBody(t *testing.T) {
	for name, c := range map[string]struct {
		body map[string]any
		by   string
	}{"with a body": {map[string]any{"requested_by": "supervisor-2"}, "supervisor-2"}, "without a body": {nil, "unspecified"},
		"with a blank requester": {map[string]any{"requested_by": "  "}, "unspecified"}, "with an empty object": {map[string]any{}, "unspecified"}} {
		a := newAreaAPI(t)
		a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
		rec, body := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", c.body)
		if rec.Code != http.StatusAccepted || body["status"] != "LIFTING" || body["lifted_by"] != c.by || body["lift_requested_at"] != "2026-11-20T08:00:00Z" {
			t.Fatalf("%s = %d %v", name, rec.Code, body)
		}
		if _, ok := body["lifted_at"]; ok {
			t.Fatalf("%s: lifted_at before the producer confirmed: %v", name, body)
		}
		if a.published("AreaRestrictionLifted") != 0 {
			t.Fatalf("%s: a lift publishes nothing until the producer confirms", name)
		}
	}
}

func TestALiftOfALiftingRestrictionChangesNothingAndReplaysUnderItsKey(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	_, first := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", map[string]any{"requested_by": "supervisor-2"})
	rec, again := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-3", map[string]any{"requested_by": "someone-else"})
	if rec.Code != http.StatusAccepted || !reflect.DeepEqual(again, first) {
		t.Fatalf("second lift = %d %v, want %v unchanged", rec.Code, again, first)
	}
	same, _ := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", map[string]any{"requested_by": "supervisor-2"})
	if same.Header().Get("Idempotency-Replayed") != "true" || same.Code != http.StatusAccepted {
		t.Fatalf("replay = %d %v", same.Code, same.Header())
	}
}

func TestALiftOfALiftedRestrictionAnswersItsView(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-2", map[string]any{"requested_by": "supervisor-2"})
	a.reopened("RACK_FACE")
	rec, body := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-3", nil)
	if rec.Code != http.StatusAccepted || body["status"] != "LIFTED" || body["lifted_by"] != "supervisor-2" {
		t.Fatalf("lift of a lifted one = %d %v", rec.Code, body)
	}
}

func TestALiftBeforeItsRestrictionExistsReleasesItsKey(t *testing.T) {
	a := newAreaAPI(t)
	first, body := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-lift", nil)
	if first.Code != http.StatusNotFound || body["code"] != "area-restriction-not-found" {
		t.Fatalf("first lift = %d %v", first.Code, body)
	}
	if got := a.idem.Rows("k-lift"); got != 0 {
		t.Fatalf("key rows after the 404 = %d, want 0: the key is released", got)
	}
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	retry, again := a.do(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-lift", nil)
	if retry.Code != http.StatusAccepted || retry.Header().Get("Idempotency-Replayed") != "" || again["status"] != "LIFTING" || a.idem.Rows("k-lift") != 1 {
		t.Fatalf("retry = %d %v %v rows %d, want a fresh execution", retry.Code, retry.Header(), again, a.idem.Rows("k-lift"))
	}
}

func TestABadLiftBodyOrRequesterIsRefused(t *testing.T) {
	a := newAreaAPI(t)
	a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("ar-1", "RACK_FACE"))
	for name, c := range map[string]struct {
		body string
		slug string
	}{"unknown field": {`{"requested_by":"s","fleet_id":"AMR1"}`, "bad-request"}, "not json": {`nope`, "bad-request"},
		"two values": {`{} {}`, "bad-request"}, "trailing closer": {`{}}`, "bad-request"},
		"control in the name": {`{"requested_by":"s\u0001"}`, "invalid-parameter"},
		"129 characters":      {`{"requested_by":"` + strings.Repeat("a", 129) + `"}`, "invalid-parameter"}} {
		rec := a.raw(http.MethodPost, "/area-restrictions/ar-1/lifting", "k-"+strings.ReplaceAll(name, " ", "-"), c.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"`+c.slug+`"`) {
			t.Fatalf("%s = %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if _, body := a.do(http.MethodGet, "/area-restrictions/ar-1", "", nil); body["status"] != "REQUESTED" {
		t.Fatalf("a refused lift changed the restriction: %v", body)
	}
}

func TestTheLocationOfAnIDWithReservedCharactersIsEscaped(t *testing.T) {
	a := newAreaAPI(t)
	rec, _ := a.do(http.MethodPost, "/area-restrictions", "k-1", restrict("a b/c?d", "RACK_FACE"))
	if rec.Code != http.StatusAccepted || rec.Header().Get("Location") != "/area-restrictions/a%20b%2Fc%3Fd" {
		t.Fatalf("location = %q", rec.Header().Get("Location"))
	}
}
