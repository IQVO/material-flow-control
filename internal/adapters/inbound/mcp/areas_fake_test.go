package mcp_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	inboundmcp "github.com/IQVO/material-flow-control/internal/adapters/inbound/mcp"
	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/config"
	"github.com/IQVO/material-flow-control/internal/domain/arearestriction"
)

// twoAreas declares two automation areas over the places of the example floor.
const twoAreas = `areas:
  - name: RACK_FACE
    locationCodes: [WH1-AUTO-ASRS-ASRS1-01-00-OUT1, WH1-AUTO-ASRS-ASRS1-02-00-OUT2]
    amr: {fleetId: AMR1, areaId: RACK_FACE}
  - name: GTP
    locationCodes: [ST1]
    amr: {fleetId: AMR1, areaId: STATION_1}
`

var (
	rackCodes = []string{"WH1-AUTO-ASRS-ASRS1-01-00-OUT1", "WH1-AUTO-ASRS-ASRS1-02-00-OUT2"}
	gtpCodes  = []string{"ST1"}
)

// liftCall is one call of LiftRestriction.
type liftCall struct {
	id, by string
	via    *arearestriction.InitiatedBy
}

// writesFake records every call that reaches the write seam and answers what the test put in it.
type writesFake struct {
	requests  []usecases.RestrictionRequest
	lifts     []liftCall
	gets      []string
	previews  []usecases.RestrictionRequest
	views     map[string]usecases.RestrictionView
	previewOf map[string]usecases.RestrictionPreview
	err       error
}

func (f *writesFake) RequestRestriction(_ context.Context, req usecases.RestrictionRequest) (usecases.RestrictionView, error) {
	f.requests = append(f.requests, req)
	return f.views[req.ID], f.err
}

func (f *writesFake) LiftRestriction(_ context.Context, id, by string, via *arearestriction.InitiatedBy) (usecases.RestrictionView, error) {
	f.lifts = append(f.lifts, liftCall{id, by, via})
	return f.views[id], f.err
}

func (f *writesFake) Restriction(_ context.Context, id string) (usecases.RestrictionView, error) {
	f.gets = append(f.gets, id)
	if f.err != nil {
		return usecases.RestrictionView{}, f.err
	}
	return f.views[id], nil
}

func (f *writesFake) PreviewRestriction(_ context.Context, req usecases.RestrictionRequest) (usecases.RestrictionPreview, error) {
	f.previews = append(f.previews, req)
	return f.previewOf[req.Area], f.err
}

// calls counts every call the fake saw.
func (f *writesFake) calls() int {
	return len(f.requests) + len(f.lifts) + len(f.gets) + len(f.previews)
}

// writers is a harness over the recording fake.
type writers struct {
	*harness
	fake *writesFake
}

func newWriters(t *testing.T) *writers {
	t.Helper()
	r, st := newReader(t)
	f := &writesFake{views: map[string]usecases.RestrictionView{}, previewOf: map[string]usecases.RestrictionPreview{}}
	return &writers{harness: &harness{t: t, session: connect(t, inboundmcp.Deps{Reads: r, Writes: f}), store: st}, fake: f}
}

// realWriters is a harness over the real use cases on the in-memory repositories, two areas declared.
type realWriters struct {
	*harness
	svc    *usecases.Service
	events *memory.Events
	clock  *memory.Clock
}

func newRealWriters(t *testing.T) *realWriters {
	t.Helper()
	b, err := os.ReadFile("../../../../config/flow-layout.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	l, err := config.ParseLayout(append(b, twoAreas...))
	if err != nil {
		t.Fatal(err)
	}
	s, clock := memory.NewStore(), memory.NewClock(t0)
	events := memory.NewEvents(s)
	svc, err := usecases.NewService(l, usecases.DefaultConfig(), usecases.Deps{UoW: memory.NewUnitOfWork(s), Lock: memory.FlowLock{},
		Requests: memory.NewRequests(s), Orders: memory.NewOrders(s), Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
		Capacities: memory.NewCapacities(s), Units: memory.NewUnits(s), Commands: memory.NewCommands(s),
		Restrictions: memory.NewRestrictions(s), Inbox: memory.NewInbox(s), Sink: events, Clock: clock, IDs: memory.NewIDs("to"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	r, err := usecases.NewReader(l, usecases.DefaultConfig(), usecases.ReadDeps{Requests: memory.NewRequests(s),
		Orders: memory.NewOrders(s), Tracks: memory.NewTracks(s), Stations: memory.NewStations(s),
		Capacities: memory.NewCapacities(s), Units: memory.NewUnits(s), Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, session: connect(t, inboundmcp.Deps{Reads: r, Writes: svc}), store: s}
	return &realWriters{harness: h, svc: svc, events: events, clock: clock}
}

// args encodes tool arguments.
func args(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// decoded is a successful result's structured content as a generic map (the wire form, compared whole).
func (h *harness) decoded(res *sdk.CallToolResult) map[string]any {
	h.t.Helper()
	var out map[string]any
	h.structured(res, &out)
	return out
}

func clock0() string { return t0.Format(time.RFC3339Nano) }
