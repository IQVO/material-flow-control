package usecases_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

type loopKey struct{}

// countingLock counts how many times the flow lock was taken.
type countingLock struct{ n atomic.Int64 }

func (l *countingLock) Lock(context.Context) error { l.n.Add(1); return nil }

// hookAmr tells the test what runs inside the close and reopen calls; every other call goes to the double.
type hookAmr struct {
	*memory.Amr
	te *tickEnv
}

func (h hookAmr) CloseArea(c context.Context, key, fleetID, closureID, areaID, reason string) (subsystem.Accepted, error) {
	h.te.called(c, "CloseArea")
	return h.Amr.CloseArea(c, key, fleetID, closureID, areaID, reason)
}

func (h hookAmr) ReopenArea(c context.Context, key, fleetID, closureID string) (subsystem.Accepted, error) {
	h.te.called(c, "ReopenArea")
	return h.Amr.ReopenArea(c, key, fleetID, closureID)
}

// goneRestrictions answers every Get "not found": the restriction vanished between the call and the answer.
type goneRestrictions struct{ ports.Restrictions }

func (goneRestrictions) Get(context.Context, string) (arearestriction.State, error) {
	return arearestriction.State{}, ports.ErrNotFound
}

// brokenGet answers every Get with errBoom: the restriction cannot be loaded for the answer.
type brokenGet struct{ ports.Restrictions }

func (brokenGet) Get(context.Context, string) (arearestriction.State, error) {
	return arearestriction.State{}, errBoom
}

type tickOpts struct {
	noAmr     bool
	gone      bool
	brokenGet bool
	debugLog  bool
}

// tickEnv is an env over the two-area floor whose service tells where each port is used from: the flow lock is
// counted, the units of work and the loop's context are keyed, the repositories spy.
type tickEnv struct {
	*env
	lock    *countingLock
	spy     *spyRestrictions
	ordSpy  *ordersSpy
	logBuf  *bytes.Buffer
	onCall  func(op string)
	inUnit  []bool // per call: whether the context was a unit of work's
	loopCtx []bool // per call: whether it was the loop's context
	locks   []int64
}

func newTickEnv(t *testing.T, o tickOpts) *tickEnv {
	t.Helper()
	l := areaFloor(t, area("DECANT-ZONE", "fa-decant", decant), area("PACK-ZONE", "fa-pack", pack))
	e := newEnvWithLayout(t, l)
	te := &tickEnv{env: e, lock: &countingLock{}, logBuf: &bytes.Buffer{}}
	te.spy = &spyRestrictions{Restrictions: memory.NewRestrictions(e.store)}
	te.spy.reset()
	te.ordSpy = &ordersSpy{TransportOrders: e.orders}
	var repo ports.Restrictions = te.spy
	if o.gone {
		repo = goneRestrictions{te.spy}
	}
	if o.brokenGet {
		repo = brokenGet{te.spy}
	}
	level := slog.LevelInfo
	if o.debugLog {
		level = slog.LevelDebug
	}
	var amr ports.AmrClient = hookAmr{Amr: e.amr, te: te}
	if o.noAmr {
		amr = nil
	}
	s := e.store
	svc, err := usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{
		UoW: keyedUoW{memory.NewUnitOfWork(s)}, Lock: te.lock, Requests: memory.NewRequests(s), Orders: te.ordSpy, Tracks: e.tracks,
		Stations: memory.NewStations(s), Capacities: e.caps, Units: memory.NewUnits(s), Commands: e.cmds, Restrictions: repo,
		Inbox: memory.NewInbox(s), Sink: e.events, Asrs: e.asrs, Amr: amr, Clock: e.clock, IDs: memory.NewIDs("u"),
		Metrics: e.metrics, Kick: &memory.Kicker{}, Log: slog.New(slog.NewJSONHandler(te.logBuf, &slog.HandlerOptions{Level: level}))})
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	return te
}

// called is the hook every close and reopen call goes through: it notes where the call is made from.
func (te *tickEnv) called(c context.Context, op string) {
	te.inUnit = append(te.inUnit, c.Value(unitKey{}) != nil)
	te.loopCtx = append(te.loopCtx, c.Value(loopKey{}) == "loop")
	te.locks = append(te.locks, te.lock.n.Load())
	if te.onCall != nil {
		te.onCall(op)
	}
}

func (te *tickEnv) tick() int {
	te.t.Helper()
	n, err := te.svc.TickRestrictions(context.WithValue(ctx, loopKey{}, "loop"))
	if err != nil {
		te.t.Fatalf("TickRestrictions: %v", err)
	}
	return n
}

// area calls of the double (the leg calls of other tests are left out).
func (te *tickEnv) areaCalls() []memory.Call {
	var out []memory.Call
	for _, c := range te.amr.Calls() {
		if c.Op == "CloseArea" || c.Op == "ReopenArea" {
			out = append(out, c)
		}
	}
	return out
}

func (te *tickEnv) state(id string) arearestriction.State {
	te.t.Helper()
	st, err := te.restrictions().Get(ctx, id)
	if err != nil {
		te.t.Fatal(err)
	}
	return st
}

func (te *tickEnv) lift(id string) {
	te.t.Helper()
	if _, err := te.svc.LiftRestriction(ctx, id, "supervisor-1", nil); err != nil {
		te.t.Fatal(err)
	}
}

func (te *tickEnv) stalls() []arearestriction.AreaRestrictionStalled {
	var out []arearestriction.AreaRestrictionStalled
	for _, ev := range te.events.All() {
		if s, ok := ev.(arearestriction.AreaRestrictionStalled); ok {
			out = append(out, s)
		}
	}
	return out
}

func (te *tickEnv) lifts() []arearestriction.AreaRestrictionLifted {
	var out []arearestriction.AreaRestrictionLifted
	for _, ev := range te.events.All() {
		if s, ok := ev.(arearestriction.AreaRestrictionLifted); ok {
			out = append(out, s)
		}
	}
	return out
}

// logged returns the JSON log records written so far.
func (te *tickEnv) logged() []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(te.logBuf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			te.t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func after(d time.Duration) time.Time { return t0.Add(d) }

func refused(status int, code string, retryable bool) error {
	return &subsystem.Refusal{Status: status, Code: code, Retryable: retryable}
}

var errUnreachable = subsystem.ErrUnreachable
