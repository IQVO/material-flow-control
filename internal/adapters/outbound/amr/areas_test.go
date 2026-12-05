package amr_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/amr"
	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

type areaCall struct {
	Method, URI, Key, ContentType, Body string
	HasContentType                      bool
}

// areaServer answers every request with status and body and records what it received.
func areaServer(t *testing.T, status *int, answer *string) (*amr.Client, *[]areaCall) {
	t.Helper()
	var calls []areaCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_, has := r.Header["Content-Type"]
		calls = append(calls, areaCall{Method: r.Method, URI: r.RequestURI, Key: r.Header.Get("Idempotency-Key"),
			ContentType: r.Header.Get("Content-Type"), HasContentType: has, Body: string(b)})
		w.WriteHeader(*status)
		_, _ = io.WriteString(w, *answer)
	}))
	t.Cleanup(srv.Close)
	return amr.New(srv.URL, time.Second), &calls
}

func TestCloseAreaPostsTheClosureUnderItsKeyAndAnswersTheClosure(t *testing.T) {
	status, answer := http.StatusAccepted, `{"closure_id":"ar-1-1","area_id":"RACK_FACE","status":"CLEARING"}`
	c, calls := areaServer(t, &status, &answer)
	acc, err := c.CloseArea(context.Background(), "close-area-ar-1-1", "AMR1", "ar-1-1", "RACK_FACE", "maintenance")
	if err != nil || acc != (subsystem.Accepted{ID: "ar-1-1", Status: "CLEARING"}) {
		t.Fatalf("accepted = %+v %v", acc, err)
	}
	want := areaCall{Method: http.MethodPost, URI: "/fleets/AMR1/area-closures", Key: "close-area-ar-1-1",
		ContentType: "application/json", HasContentType: true, Body: `{"closure_id":"ar-1-1","area_id":"RACK_FACE","reason":"maintenance"}`}
	if len(*calls) != 1 || (*calls)[0] != want {
		t.Fatalf("call = %+v, want %+v", *calls, want)
	}
}

func TestReopenAreaPostsTheReopeningWithoutABodyAndAnswersTheClosure(t *testing.T) {
	status, answer := http.StatusOK, `{"closure_id":"ar-1-1","area_id":"RACK_FACE","status":"OPEN"}`
	c, calls := areaServer(t, &status, &answer)
	acc, err := c.ReopenArea(context.Background(), "reopen-area-ar-1", "AMR1", "ar-1-1")
	if err != nil || acc != (subsystem.Accepted{ID: "ar-1-1", Status: "OPEN"}) {
		t.Fatalf("accepted = %+v %v", acc, err)
	}
	want := areaCall{Method: http.MethodPost, URI: "/fleets/AMR1/area-closures/ar-1-1/reopening", Key: "reopen-area-ar-1"}
	if len(*calls) != 1 || (*calls)[0] != want {
		t.Fatalf("call = %+v, want %+v", *calls, want)
	}
}

func TestTheFleetAndTheClosureIdsAreEscapedInThePath(t *testing.T) {
	status, answer := http.StatusOK, `{"closure_id":"a/b","status":"OPEN"}`
	c, calls := areaServer(t, &status, &answer)
	if _, err := c.ReopenArea(context.Background(), "k", "F 1/x", "a/b"); err != nil {
		t.Fatal(err)
	}
	status = http.StatusAccepted
	if _, err := c.CloseArea(context.Background(), "k", "F 1/x", "a/b", "A", "r"); err != nil {
		t.Fatal(err)
	}
	if (*calls)[0].URI != "/fleets/F%201%2Fx/area-closures/a%2Fb/reopening" || (*calls)[1].URI != "/fleets/F%201%2Fx/area-closures" {
		t.Fatalf("calls = %+v", *calls)
	}
}

// Every problem answer of the two routes with the class the pinned OpenAPI gives it.
func TestEveryProblemOfTheAreaClosureRoutesCarriesItsStatusCodeAndClass(t *testing.T) {
	cases := []struct {
		status    int
		code      string
		retryable bool
	}{
		{http.StatusConflict, "area-already-closing", true},
		{http.StatusUnprocessableEntity, "area-not-found", true},
		{http.StatusUnprocessableEntity, "area-closed", true},
		{http.StatusNotFound, "closure-not-found", true},
		{http.StatusNotFound, "fleet-not-found", true},
		{http.StatusBadRequest, "invalid-parameter", false},
		{http.StatusBadRequest, "bad-request", false},
		{http.StatusNotFound, "leg-not-found", false},
		{http.StatusBadRequest, "idempotency-key-required", false},
	}
	for _, tc := range cases {
		status, answer := tc.status, `{"status":`+strconv.Itoa(tc.status)+`,"code":"`+tc.code+`","detail":"d"}`
		c, _ := areaServer(t, &status, &answer)
		for name, call := range map[string]func() error{
			"close":  func() error { _, err := c.CloseArea(context.Background(), "k", "AMR1", "ar-1-1", "A", "r"); return err },
			"reopen": func() error { _, err := c.ReopenArea(context.Background(), "k", "AMR1", "ar-1-1"); return err },
		} {
			err := call()
			var r *subsystem.Refusal
			want := &subsystem.Refusal{Status: tc.status, Code: tc.code, Detail: "d", Retryable: tc.retryable}
			if !errors.As(err, &r) || *r != *want {
				t.Fatalf("%s %d %s = %v, want %+v", name, tc.status, tc.code, err, want)
			}
			if wantText := "subsystem refused " + strconv.Itoa(tc.status) + " " + tc.code + ": d"; err.Error() != wantText {
				t.Fatalf("%s text = %q, want %q", name, err.Error(), wantText)
			}
		}
	}
}

func TestAServerFaultOnTheAreaClosureRoutesIsUnreachable(t *testing.T) {
	status, answer := http.StatusInternalServerError, ``
	c, _ := areaServer(t, &status, &answer)
	_, err := c.CloseArea(context.Background(), "k", "AMR1", "ar-1-1", "A", "r")
	if want := "subsystem unreachable: POST /fleets/AMR1/area-closures answered 500"; !errors.Is(err, subsystem.ErrUnreachable) || err.Error() != want {
		t.Fatalf("close = %v, want %q", err, want)
	}
	_, err = c.ReopenArea(context.Background(), "k", "AMR1", "ar-1-1")
	if want := "subsystem unreachable: POST /fleets/AMR1/area-closures/ar-1-1/reopening answered 500"; !errors.Is(err, subsystem.ErrUnreachable) || err.Error() != want {
		t.Fatalf("reopen = %v, want %q", err, want)
	}
}

func TestASuccessWithoutAClosureIdIsUnreachableNotAnAcceptance(t *testing.T) {
	for _, answer := range []string{`{"area_id":"A","status":"CLEARING"}`, `{"closure_id":"","status":"OPEN"}`, ``} {
		status := http.StatusOK
		c, _ := areaServer(t, &status, &answer)
		acc, err := c.CloseArea(context.Background(), "k", "AMR1", "ar-1-1", "A", "r")
		if want := "subsystem unreachable: /fleets/AMR1/area-closures answered no id"; !errors.Is(err, subsystem.ErrUnreachable) || err.Error() != want || acc != (subsystem.Accepted{}) {
			t.Fatalf("close %q = %+v %v, want %q", answer, acc, err, want)
		}
		acc, err = c.ReopenArea(context.Background(), "k", "AMR1", "ar-1-1")
		if want := "subsystem unreachable: /fleets/AMR1/area-closures/ar-1-1/reopening answered no id"; !errors.Is(err, subsystem.ErrUnreachable) || err.Error() != want || acc != (subsystem.Accepted{}) {
			t.Fatalf("reopen %q = %+v %v, want %q", answer, acc, err, want)
		}
	}
}

// An empty reason is still sent (the producer refuses it with invalid-parameter), never silently left out.
func TestAnEmptyReasonIsSentAsAnEmptyString(t *testing.T) {
	status, answer := http.StatusBadRequest, `{"status":400,"code":"invalid-parameter","detail":"reason"}`
	c, calls := areaServer(t, &status, &answer)
	_, _ = c.CloseArea(context.Background(), "k", "AMR1", "ar-1-1", "A", "")
	if want := `{"closure_id":"ar-1-1","area_id":"A","reason":""}`; len(*calls) != 1 || (*calls)[0].Body != want {
		t.Fatalf("calls = %+v, want body %s", *calls, want)
	}
}

// A problem that names only its type is classed by the slug: a 404 closure-not-found is not a 404 fleet-not-found.
func TestAClosureProblemThatNamesOnlyItsTypeIsClassedByTheSlug(t *testing.T) {
	status, answer := http.StatusNotFound, `{"type":"https://errors.amr-fleet-control.warehouse-systems.dev/closure-not-found","status":404}`
	c, _ := areaServer(t, &status, &answer)
	_, err := c.ReopenArea(context.Background(), "k", "AMR1", "ar-1-1")
	var r *subsystem.Refusal
	if !errors.As(err, &r) || *r != (subsystem.Refusal{Status: 404, Code: "closure-not-found", Retryable: true}) {
		t.Fatalf("reopen = %v", err)
	}
}

// The memory double answers what the real client answers for the producer's success answers.
func TestTheMemoryDoubleAnswersLikeTheRealClient(t *testing.T) {
	status, answer := http.StatusAccepted, `{"closure_id":"ar-1-1","area_id":"RACK_FACE","status":"CLEARING"}`
	real, _ := areaServer(t, &status, &answer)
	for name, c := range map[string]ports.AmrClient{"real": real, "memory": memory.NewAmr()} {
		acc, err := c.CloseArea(context.Background(), "k", "AMR1", "ar-1-1", "RACK_FACE", "maintenance")
		if err != nil || acc != (subsystem.Accepted{ID: "ar-1-1", Status: "CLEARING"}) {
			t.Fatalf("%s close = %+v %v", name, acc, err)
		}
	}
	status, answer = http.StatusOK, `{"closure_id":"ar-1-1","area_id":"RACK_FACE","status":"OPEN"}`
	for name, c := range map[string]ports.AmrClient{"real": real, "memory": memory.NewAmr()} {
		acc, err := c.ReopenArea(context.Background(), "k", "AMR1", "ar-1-1")
		if err != nil || acc != (subsystem.Accepted{ID: "ar-1-1", Status: "OPEN"}) {
			t.Fatalf("%s reopen = %+v %v", name, acc, err)
		}
	}
}
