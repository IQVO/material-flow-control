package amr_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/amr"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

type areaCallKind struct {
	name string
	f    func(c *amr.Client, ctx context.Context) error
}

var bothAreaCalls = []areaCallKind{
	{"close", func(c *amr.Client, ctx context.Context) error {
		_, err := c.CloseArea(ctx, "k", "AMR1", "ar-1-1", "A", "r")
		return err
	}},
	{"reopen", func(c *amr.Client, ctx context.Context) error {
		_, err := c.ReopenArea(ctx, "k", "AMR1", "ar-1-1")
		return err
	}},
}

func TestACancelledContextSendsNothingAndIsUnreachable(t *testing.T) {
	hit := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit++ }))
	defer srv.Close()
	for _, b := range bothAreaCalls {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := b.f(amr.New(srv.URL, time.Second), ctx)
		if !errors.Is(err, subsystem.ErrUnreachable) || !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("%s: %v", b.name, err)
		}
	}
	if hit != 0 {
		t.Fatalf("server hit %d", hit)
	}
}

func TestACancelledCallInFlightReturnsAtOnceAsUnreachable(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	for _, b := range bothAreaCalls {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		start := time.Now()
		err := b.f(amr.New(srv.URL, 5*time.Second), ctx)
		cancel()
		if !errors.Is(err, subsystem.ErrUnreachable) || time.Since(start) > time.Second {
			t.Fatalf("%s: %v after %v", b.name, err, time.Since(start))
		}
	}
}

func TestATimeoutIsUnreachableNotARefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) }))
	defer srv.Close()
	for _, b := range bothAreaCalls {
		var r *subsystem.Refusal
		err := b.f(amr.New(srv.URL, 50*time.Millisecond), context.Background())
		if !errors.Is(err, subsystem.ErrUnreachable) || errors.As(err, &r) {
			t.Fatalf("%s: %v", b.name, err)
		}
	}
}

func TestAClosedPortIsUnreachableNotARefusal(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	for _, b := range bothAreaCalls {
		var r *subsystem.Refusal
		err := b.f(amr.New("http://"+addr, time.Second), context.Background())
		if !errors.Is(err, subsystem.ErrUnreachable) || errors.As(err, &r) {
			t.Fatalf("%s: %v", b.name, err)
		}
	}
}

func TestEveryStatusOfTheAreaCallsHasItsClass(t *testing.T) {
	cases := []struct {
		status    int
		body      string
		unreach   bool
		code      string
		retryable bool
	}{
		{409, `not json`, false, "http-409", false},
		{409, `<html>conflict</html>`, false, "http-409", false},
		{409, `{"status":409,"code":"idempotency-key-reused"}`, false, "idempotency-key-reused", false},
		{404, ``, false, "http-404", false},
		{422, `{"code":"area-not-found"}`, false, "area-not-found", true},
		{400, `{"type":"about:blank","status":400}`, false, "http-400", false},
		{429, `{"code":"area-not-found"}`, true, "", false},
		{502, `bad gateway`, true, "", false},
		{503, `{"code":"dependency-unavailable"}`, true, "", false},
		{408, ``, true, "", false},
		{302, ``, true, "", false},
		{204, ``, true, "", false}, // 2xx with empty body: no closure id
		{200, `not json`, true, "", false},
		{202, `{"closure_id":42}`, true, "", false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		for _, b := range bothAreaCalls {
			err := b.f(amr.New(srv.URL, time.Second), context.Background())
			var r *subsystem.Refusal
			isRef := errors.As(err, &r)
			if tc.unreach {
				if !errors.Is(err, subsystem.ErrUnreachable) || isRef {
					t.Errorf("%s %d %q: %v", b.name, tc.status, tc.body, err)
				}
				continue
			}
			if !isRef || r.Code != tc.code || r.Retryable != tc.retryable || errors.Is(err, subsystem.ErrUnreachable) {
				t.Errorf("%s %d %q: %v", b.name, tc.status, tc.body, err)
			}
		}
		srv.Close()
	}
}

func TestIdsAreEscapedPerPathSegment(t *testing.T) {
	var uri, raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uri, raw = r.RequestURI, r.URL.Path
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"closure_id":"x","status":"OPEN"}`))
	}))
	defer srv.Close()
	c := amr.New(srv.URL, time.Second)
	cases := map[string]string{"ção/é": "%C3%A7%C3%A3o%2F%C3%A9", "a b": "a%20b", "a?b#c": "a%3Fb%23c", "../x": "..%2Fx", "100%": "100%25", "a+b": "a+b"}
	for id, esc := range cases {
		if _, err := c.ReopenArea(context.Background(), "k", id, id); err != nil {
			t.Fatal(err)
		}
		if want := "/fleets/" + esc + "/area-closures/" + esc + "/reopening"; uri != want {
			t.Errorf("id %q: uri %q want %q (decoded path %q)", id, uri, want, raw)
		}
	}
}

// Both calls ask for JSON and problem+json, like the leg calls (one shared helper sets it).
func TestTheAreaCallsAskForJSONAndProblemJSON(t *testing.T) {
	var accept []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept = append(accept, r.Header.Get("Accept"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"closure_id":"ar-1-1","status":"OPEN"}`))
	}))
	defer srv.Close()
	for _, b := range bothAreaCalls {
		if err := b.f(amr.New(srv.URL, time.Second), context.Background()); err != nil {
			t.Fatalf("%s: %v", b.name, err)
		}
	}
	if len(accept) != 2 || accept[0] != "application/json, application/problem+json" || accept[1] != accept[0] {
		t.Fatalf("Accept headers = %q", accept)
	}
}
