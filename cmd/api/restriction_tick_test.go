package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	layoutconfig "github.com/IQVO/material-flow-control/internal/config"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// tickLayout is a floor with one automation area, built here: the layouts the chart and the e2e tests ship carry none.
const tickLayout = `
siteId: WH1
fleet: {fleetId: AMR1, legsPerRobotHour: 30}
asrs:
  - asrsId: ASRS1
    locationCode: WH1-AUTO-ASRS-ASRS1-00-00-S
    retrievalsPerUnitHour: 60
    ports:
      - {portId: IN1, kind: INPUT, locationCode: WH1-AUTO-ASRS-ASRS1-01-00-IN1, handoffPointId: ASRS1-IN1}
      - {portId: OUT1, kind: OUTPUT, locationCode: WH1-AUTO-ASRS-ASRS1-01-00-OUT1, handoffPointId: ASRS1-OUT1}
stations:
  - {stationId: ST1, locationCode: WH1-GTP-ST1, handoffPointId: ST1, bufferLimit: 2}
handoffs:
  - {locationCode: WH1-RCV-DEC1, handoffPointId: ST2, kind: DECANT}
clarificationPoints:
  - {locationCode: WH1-CLR-CLR1, handoffPointId: CLR1}
areas:
  - name: DECANT-ZONE
    locationCodes: [WH1-RCV-DEC1]
    amr: {fleetId: AMR1, areaId: fa-decant}
`

// openCounter counts the reads of the open restrictions: one per TickRestrictions.
type openCounter struct {
	ports.Restrictions
	opens atomic.Int32
	err   error
}

func (o *openCounter) Open(ctx context.Context) ([]arearestriction.State, error) {
	o.opens.Add(1)
	if o.err != nil {
		return nil, o.err
	}
	return o.Restrictions.Open(ctx)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type tickApp struct {
	a     *app
	repo  *openCounter
	amr   *memory.Amr
	log   *syncBuffer
	open  atomic.Bool
	clock *memory.Clock
}

func newTickApp(t *testing.T) *tickApp {
	t.Helper()
	l, err := layoutconfig.ParseLayout([]byte(tickLayout))
	if err != nil {
		t.Fatal(err)
	}
	s := memory.NewStore()
	ta := &tickApp{amr: memory.NewAmr(), log: &syncBuffer{}, clock: memory.NewClock(time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC))}
	ta.repo = &openCounter{Restrictions: memory.NewRestrictions(s)}
	svc, err := usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{UoW: memory.NewUnitOfWork(s), Lock: memory.FlowLock{},
		Requests: memory.NewRequests(s), Orders: memory.NewOrders(s), Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
		Capacities: memory.NewCapacities(s), Units: memory.NewUnits(s), Commands: memory.NewCommands(s), Restrictions: ta.repo,
		Inbox: memory.NewInbox(s), Sink: memory.NewEvents(s), Amr: ta.amr, Clock: ta.clock, IDs: memory.NewIDs("u"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestRestriction(context.Background(), usecases.RestrictionRequest{ID: "r-1", Area: "DECANT-ZONE", Reason: "jam", RequestedBy: "supervisor-1"}); err != nil {
		t.Fatal(err)
	}
	ta.a = &app{svc: svc, log: slog.New(slog.NewJSONHandler(ta.log, nil)), cfg: config{TickInterval: time.Millisecond},
		caughtUp: func() error {
			if ta.open.Load() {
				return nil
			}
			return errors.New("catching up")
		}}
	return ta
}

// run starts the restriction tick loop and returns its stop.
func (ta *tickApp) run() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); ta.a.restrictionTick(ctx) }()
	return func() { cancel(); <-done }
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !cond() {
		t.Fatalf("never: %s", what)
	}
}

// The restriction tick sends nothing before the subsystem facts published before boot are applied, and ticks on the
// interval once they are.
func TestTheRestrictionTickSendsNothingBeforeTheSubsystemFactsAreCaughtUp(t *testing.T) {
	ta := newTickApp(t)
	stop := ta.run()
	time.Sleep(50 * time.Millisecond)
	if n, calls := ta.repo.opens.Load(), len(ta.amr.Calls()); n != 0 || calls != 0 {
		stop()
		t.Fatalf("while catching up: %d ticks, %d calls, want none", n, calls)
	}
	ta.open.Store(true)
	waitFor(t, "two ticks after the gate opened", func() bool { return ta.repo.opens.Load() >= 2 })
	stop()
	calls := ta.amr.Calls()
	if len(calls) != 1 || calls[0].Op != "CloseArea" || calls[0].Key != "close-area-r-1-1" || calls[0].TargetID != "fa-decant" {
		t.Fatalf("calls = %+v, want the one close of the restriction", calls)
	}
}

func TestAFailedRestrictionTickIsLoggedAndTheLoopGoesOn(t *testing.T) {
	ta := newTickApp(t)
	ta.repo.err = errors.New("db down")
	ta.open.Store(true)
	stop := ta.run()
	waitFor(t, "three failed ticks", func() bool { return ta.repo.opens.Load() >= 3 })
	stop()
	var failed int
	for _, line := range strings.Split(strings.TrimSpace(ta.log.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["msg"] == "tick failed" && rec["level"] == "WARN" && rec["error"] == "db down" {
			failed++
		}
	}
	if failed < 3 {
		t.Fatalf("%d 'tick failed' lines for %d ticks:\n%s", failed, ta.repo.opens.Load(), ta.log.String())
	}
}
