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
	"github.com/IQVO/material-flow-control/internal/domain/transportorder"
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
	opens   atomic.Int32
	err     error
	atClose func(context.Context) error // when set, a read waits for the loop's context to end and answers this
}

func (o *openCounter) Open(ctx context.Context) ([]arearestriction.State, error) {
	o.opens.Add(1)
	if o.atClose != nil {
		<-ctx.Done()
		return nil, o.atClose(ctx)
	}
	if o.err != nil {
		return nil, o.err
	}
	return o.Restrictions.Open(ctx)
}

// failingOrders fails the read of the open orders the leg tick starts with.
type failingOrders struct {
	ports.TransportOrders
	err error
}

func (f failingOrders) Open(ctx context.Context) ([]*transportorder.Order, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.TransportOrders.Open(ctx)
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
	ords  *failingOrders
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
	ta.ords = &failingOrders{TransportOrders: memory.NewOrders(s)}
	svc, err := usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{UoW: memory.NewUnitOfWork(s), Lock: memory.FlowLock{},
		Requests: memory.NewRequests(s), Orders: ta.ords, Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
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
func (ta *tickApp) run() (stop func()) { return ta.runLoop(ta.a.restrictionTick) }

// runLoop starts one of the tick loops and returns its stop.
func (ta *tickApp) runLoop(loop func(context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); loop(ctx) }()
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

// warnings counts the WARN lines of the log with this message and error text; a line with another message or error
// is counted in other.
func (ta *tickApp) warnings(t *testing.T, msg, errText string) (match, other int) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(ta.log.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["msg"] == msg && rec["level"] == "WARN" && rec["error"] == errText {
			match++
		} else {
			other++
		}
	}
	return match, other
}

func TestAFailedRestrictionTickIsLoggedAsARestrictionTickAndTheLoopGoesOn(t *testing.T) {
	ta := newTickApp(t)
	ta.repo.err = errors.New("db down")
	ta.open.Store(true)
	stop := ta.run()
	waitFor(t, "three failed ticks", func() bool { return ta.repo.opens.Load() >= 3 })
	stop()
	if failed, other := ta.warnings(t, "restriction tick failed", "db down"); failed < 3 || other != 0 {
		t.Fatalf("%d 'restriction tick failed' lines and %d others for %d ticks:\n%s", failed, other, ta.repo.opens.Load(), ta.log.String())
	}
}

// The leg tick keeps its own text: a failure of either loop says which one it was.
func TestAFailedLegTickIsStillLoggedAsATickFailure(t *testing.T) {
	ta := newTickApp(t)
	ta.ords.err = errors.New("orders down")
	ta.open.Store(true)
	stop := ta.runLoop(ta.a.tick)
	waitFor(t, "three failed ticks", func() bool {
		failed, _ := ta.warnings(t, "tick failed", "orders down")
		return failed >= 3
	})
	stop()
	if _, other := ta.warnings(t, "tick failed", "orders down"); other != 0 {
		t.Fatalf("other log lines:\n%s", ta.log.String())
	}
}

// shutDownDuringATick runs the loop with a read that waits for the shutdown and answers with answer, and stops it.
func (ta *tickApp) shutDownDuringATick(t *testing.T, answer func(context.Context) error) {
	t.Helper()
	ta.open.Store(true)
	ta.repo.atClose = answer
	stop := ta.run()
	waitFor(t, "a tick is waiting", func() bool { return ta.repo.opens.Load() >= 1 })
	stop()
}

// A tick the shutdown cut short is not a failure.
func TestARestrictionTickThatShutdownCutShortIsNotLoggedAsAFailure(t *testing.T) {
	ta := newTickApp(t)
	ta.shutDownDuringATick(t, func(ctx context.Context) error { return ctx.Err() })
	if failed, other := ta.warnings(t, "restriction tick failed", "context canceled"); failed != 0 || other != 0 {
		t.Fatalf("%d failure lines and %d others:\n%s", failed, other, ta.log.String())
	}
}

// Any other error is, shutdown or not.
func TestAnErrorOtherThanTheShutdownIsLoggedEvenWhenTheShutdownIsOn(t *testing.T) {
	ta := newTickApp(t)
	ta.shutDownDuringATick(t, func(context.Context) error { return errors.New("db down") })
	if failed, other := ta.warnings(t, "restriction tick failed", "db down"); failed < 1 || other != 0 { // the loop may tick once more before it sees the stop
		t.Fatalf("%d failure lines and %d others:\n%s", failed, other, ta.log.String())
	}
}

// A cancelled error while the loop still runs is a failure of the pass, not a shutdown.
func TestACancelledErrorWhileTheLoopRunsIsLoggedAsAFailure(t *testing.T) {
	ta := newTickApp(t)
	ta.repo.err = context.Canceled
	ta.open.Store(true)
	stop := ta.run()
	waitFor(t, "two failed ticks", func() bool { return ta.repo.opens.Load() >= 2 })
	stop()
	if failed, _ := ta.warnings(t, "restriction tick failed", "context canceled"); failed < 2 {
		t.Fatalf("%d failure lines:\n%s", failed, ta.log.String())
	}
}
