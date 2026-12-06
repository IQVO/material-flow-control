//go:build integration

package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/testing/pgtest"
)

// closeRequest is what the area close of the tick puts on the wire.
type closeRequest struct {
	Path, Key string
	Body      map[string]any
}

// loopCount counts the loops of the wired process that run the method of the app with this name.
func loopCount(a *app, method string) int {
	n := 0
	for _, f := range a.loops {
		if strings.HasSuffix(runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name(), ".(*app)."+method+"-fm") {
			n++
		}
	}
	return n
}

// closeProducer is a producer that accepts every area close and records it; seen answers what it has received.
func closeProducer(t *testing.T) (url string, seen func() []closeRequest) {
	t.Helper()
	var mu sync.Mutex
	var got []closeRequest
	producer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got = append(got, closeRequest{Path: r.URL.Path, Key: r.Header.Get("Idempotency-Key"), Body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"closure_id": "r-1-1", "area_id": "fa-decant", "status": "CLEARING"})
	}))
	t.Cleanup(producer.Close)
	return producer.URL, func() []closeRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]closeRequest(nil), got...)
	}
}

// wiredWithTheTick wires the process against the producer and the layout of tickLayout, and says it ran each loop once.
func wiredWithTheTick(t *testing.T, ctx context.Context, cancel context.CancelFunc, producerURL string) *app {
	t.Helper()
	layoutFile := filepath.Join(t.TempDir(), "flow-layout.yaml")
	if err := os.WriteFile(layoutFile, []byte(tickLayout), 0o600); err != nil {
		cancel()
		t.Fatal(err)
	}
	cfg, err := loadConfig(env(map[string]string{"DATABASE_URL": pgtest.URL(t), "KAFKA_BROKERS": "127.0.0.1:1",
		"ASRS_CONTROL_URL": "http://127.0.0.1:1", "AMR_FLEET_CONTROL_URL": producerURL, "MFC_LAYOUT_FILE": layoutFile,
		"TICK_INTERVAL_MS": "20"}))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	a, err := wire(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { closeWired(a) })
	// Two copies of a loop would race to send the same close and count it twice: each runs exactly once.
	for _, method := range []string{"dispatch", "tick", "restrictionTick", "purge"} {
		if n := loopCount(a, method); n != 1 {
			cancel()
			t.Fatalf("wire runs %s %d times, want once (%d loops)", method, n, len(a.loops))
		}
	}
	return a
}

// A restriction requested on a wired process is closed at the producer by the restriction tick the process runs
// (the loop is in wire's list), and the attempt is visible on the restriction.
func TestTheWiredProcessRunsTheRestrictionTick(t *testing.T) {
	producerURL, seen := closeProducer(t)
	ctx, cancel := context.WithCancel(context.Background())
	a := wiredWithTheTick(t, ctx, cancel, producerURL)
	if _, err := a.svc.RequestRestriction(ctx, usecases.RestrictionRequest{ID: "r-1", Area: "DECANT-ZONE", Reason: "jam", RequestedBy: "supervisor-1"}); err != nil {
		cancel()
		t.Fatal(err)
	}
	a.caughtUp = nil // no Kafka here: the catch-up loop (the first of the list) is not run
	var loops sync.WaitGroup
	for _, f := range a.loops[1:] {
		loops.Go(func() { f(ctx) })
	}
	defer func() { cancel(); loops.Wait() }()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if v, err := a.svc.Restriction(ctx, "r-1"); err == nil && v.CloseAttempts >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	v, err := a.svc.Restriction(ctx, "r-1")
	if err != nil || v.CloseAttempts != 1 || v.CloseError != "" {
		t.Fatalf("restriction = %+v, %v", v, err)
	}
	time.Sleep(200 * time.Millisecond) // an accepted close is not sent again
	got := seen()
	if len(got) != 1 || got[0].Path != "/fleets/AMR1/area-closures" || got[0].Key != "close-area-r-1-1" ||
		got[0].Body["closure_id"] != "r-1-1" || got[0].Body["area_id"] != "fa-decant" || got[0].Body["reason"] != "jam" {
		t.Fatalf("producer saw %+v", got)
	}
}
