//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/postgres"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	"github.com/IQVO/material-flow-control/internal/testing/pgtest"
)

const integrationAreas = `areas:
  - name: RACK_FACE
    locationCodes: [WH1-AUTO-ASRS-ASRS1-01-00-OUT1, WH1-AUTO-ASRS-ASRS1-02-00-OUT2]
    amr: {fleetId: AMR1, areaId: RACK_FACE}
  - name: GTP
    locationCodes: [ST1]
    amr: {fleetId: AMR1, areaId: STATION_1}
`

// areaLayoutFile is the example layout with two automation areas, in a temporary file.
func areaLayoutFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(layoutFile)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "layout.yaml")
	if err := os.WriteFile(path, append(b, integrationAreas...), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// count runs a count query over a short-lived pool.
func count(t *testing.T, url, query string) int {
	t.Helper()
	pool, err := postgres.NewPool(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var n int
	if err := pool.QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAnExecutedRestrictionIsOneRowAndTwoEventsAndARetryAddsNone drives the real composition root over Postgres through the
// Streamable HTTP handler: a dry run writes nothing, an execution writes the restriction and its AreaRestricted fact
// (one outbox row for the events topic and one for analytics, under one event id), and a retry of the same id answers
// the same restriction and writes nothing.
func TestAnExecutedRestrictionIsOneRowAndTwoEventsAndARetryAddsNone(t *testing.T) {
	url := pgtest.URL(t)
	handler, closeAll, err := buildHandler(context.Background(), config{DatabaseURL: url, MigrationsURL: url, LayoutFile: areaLayoutFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer closeAll()
	srv := httptest.NewServer(newRouter(handler, quiet(), "material-flow-control-mcp"))
	defer srv.Close()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "it", Version: "0"}, nil).
		Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: srv.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	r := &restrictionRun{t: t, url: url, session: session}

	r.aDryRunWritesNothing()
	first := r.anExecutionWritesOneRowAndTwoEvents()
	r.aRetryAnswersTheSameAndWritesNothing(first)
	r.aSecondAreaWritesItsOwnFact()
	r.aLiftRaisesNothingUntilTheProducerConfirms()
}

// restrictionRun is the one scenario of the test above over a real database, step by step.
type restrictionRun struct {
	t       *testing.T
	url     string
	session *sdk.ClientSession
}

const (
	restrictionBase = `"area":"RACK_FACE","reason":"maintenance inside the rack face","requestedBy":"supervisor-1"`
	restrictionExec = `{` + restrictionBase + `,"dryRun":false,"restrictionId":"ar-1","proposalId":"prop-1","approvedBy":"shift-lead","agentId":"ops-agent"}`
)

func (r *restrictionRun) rows() (restrictions, outbox int) {
	return count(r.t, r.url, `SELECT count(*) FROM area_restrictions`), count(r.t, r.url, `SELECT count(*) FROM outbox_events`)
}

func (r *restrictionRun) wantRows(restrictions, outbox int, what string) {
	r.t.Helper()
	if got, gotOut := r.rows(); got != restrictions || gotOut != outbox {
		r.t.Fatalf("%s: %d restrictions and %d outbox rows, want %d and %d", what, got, gotOut, restrictions, outbox)
	}
}

func (r *restrictionRun) aDryRunWritesNothing() {
	r.t.Helper()
	proposal := callTool(r.t, r.session, "request_area_restriction", `{`+restrictionBase+`}`)
	if proposal["dry_run"] != true || proposal["proposal"].(map[string]any)["area"] != "RACK_FACE" {
		r.t.Fatalf("a dry run answered %v", proposal)
	}
	r.wantRows(0, 0, "a dry run wrote")
}

func (r *restrictionRun) anExecutionWritesOneRowAndTwoEvents() map[string]any {
	r.t.Helper()
	first := callTool(r.t, r.session, "request_area_restriction", restrictionExec)
	restriction := first["restriction"].(map[string]any)
	if first["dry_run"] != false || restriction["restrictionId"] != "ar-1" || restriction["status"] != "REQUESTED" {
		r.t.Fatalf("the execution answered %v", first)
	}
	r.wantRows(1, 2, "an execution wrote")
	if n := count(r.t, r.url, `SELECT count(DISTINCT event_id) FROM outbox_events WHERE event_type LIKE '%AreaRestricted'`); n != 1 {
		r.t.Fatalf("the two outbox rows carry %d event ids, want one", n)
	}
	if n := count(r.t, r.url, `SELECT count(*) FROM outbox_events WHERE convert_from(value, 'UTF8') LIKE '%"via":"mcp"%' AND convert_from(value, 'UTF8') LIKE '%prop-1%'`); n != 2 {
		r.t.Fatalf("%d outbox rows carry the attribution, want 2", n)
	}
	return first
}

func (r *restrictionRun) aRetryAnswersTheSameAndWritesNothing(first map[string]any) {
	r.t.Helper()
	if again := callTool(r.t, r.session, "request_area_restriction", restrictionExec); !reflect.DeepEqual(again, first) {
		r.t.Fatalf("the retry answered %v, want %v", again, first)
	}
	r.wantRows(1, 2, "the retry changed the store")
}

// A second restriction in the other area writes its own fact: the event ids come from the system, never one value.
func (r *restrictionRun) aSecondAreaWritesItsOwnFact() {
	r.t.Helper()
	second := callTool(r.t, r.session, "request_area_restriction", `{"area":"GTP","reason":"a jam at the station","requestedBy":"supervisor-1","dryRun":false,"restrictionId":"ar-2"}`)
	if second["restriction"].(map[string]any)["area"] != "GTP" {
		r.t.Fatalf("the second area answered %v", second)
	}
	r.wantRows(2, 4, "two restrictions wrote")
	if n := count(r.t, r.url, `SELECT count(DISTINCT event_id) FROM outbox_events`); n != 2 {
		r.t.Fatalf("the four outbox rows carry %d event ids, want 2", n)
	}
}

func (r *restrictionRun) aLiftRaisesNothingUntilTheProducerConfirms() {
	r.t.Helper()
	lift := callTool(r.t, r.session, "lift_area_restriction", `{"restrictionId":"ar-1","requestedBy":"supervisor-2","dryRun":false}`)
	if got := lift["restriction"].(map[string]any); got["status"] != "LIFTING" || got["liftedBy"] != "supervisor-2" {
		r.t.Fatalf("the lift answered %v", lift)
	}
	if n := count(r.t, r.url, `SELECT count(*) FROM area_restrictions WHERE restriction_id = 'ar-1' AND status = 'LIFTING'`); n != 1 {
		r.t.Fatalf("the stored restriction is not LIFTING")
	}
	r.wantRows(2, 4, "a lift raises nothing until the producer confirms")
}

// A write pool that cannot be opened is a boot error that names it, whatever the read side says.
func TestAWritePoolThatCannotBeOpenedFailsBootNamingIt(t *testing.T) {
	url := pgtest.URL(t)
	cfg := config{DatabaseURL: "postgres://127.0.0.1:1/mfc?connect_timeout=2", MigrationsURL: url, LayoutFile: areaLayoutFile(t)}
	if h, closeAll, err := buildHandler(context.Background(), cfg); err == nil || h != nil || closeAll != nil || !strings.Contains(err.Error(), "write pool") {
		t.Fatalf("buildHandler = %v, %v, %v; want an error naming the write pool", h, closeAll != nil, err)
	}
}

// A service that cannot be built (no layout) is an error, never a seam that fails at the first approved call.
func TestAServiceThatCannotBeBuiltIsAnErrorAndNoSeam(t *testing.T) {
	svc, closeWrites, err := buildWrites(context.Background(), config{DatabaseURL: pgtest.URL(t)}, nil)
	if err == nil || svc != nil || closeWrites != nil {
		t.Fatalf("buildWrites without a layout = %v, %v, %v", svc, closeWrites != nil, err)
	}
}

// Closing the handler closes both pools: afterwards neither a read nor an approved write can reach the database.
func TestClosingTheHandlerClosesBothPools(t *testing.T) {
	url := pgtest.URL(t)
	cfg := config{DatabaseURL: url, MigrationsURL: url, LayoutFile: areaLayoutFile(t)}
	l, err := prepare(cfg)
	if err != nil {
		t.Fatal(err)
	}
	reads, closeReads, err := buildReads(context.Background(), cfg, l)
	if err != nil {
		t.Fatal(err)
	}
	writes, closeWrites, err := buildWrites(context.Background(), cfg, l)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reads.Subsystems(context.Background()); err != nil {
		t.Fatalf("a read before the close: %v", err)
	}
	if _, err := writes.PreviewRestriction(context.Background(), usecases.RestrictionRequest{Area: "RACK_FACE", Reason: "r", RequestedBy: "s"}); err != nil {
		t.Fatalf("a preview before the close: %v", err)
	}
	closeReads()
	closeWrites()
	if _, err := reads.Subsystems(context.Background()); err == nil {
		t.Error("a read after the close succeeded: the read pool is still open")
	}
	if _, err := writes.PreviewRestriction(context.Background(), usecases.RestrictionRequest{Area: "RACK_FACE", Reason: "r", RequestedBy: "s"}); err == nil {
		t.Error("a preview after the close succeeded: the write pool is still open")
	}
}

// buildHandler's closer closes both pools.
func TestTheHandlersCloserClosesBothPools(t *testing.T) {
	url := pgtest.URL(t)
	handler, closeAll, err := buildHandler(context.Background(), config{DatabaseURL: url, MigrationsURL: url, LayoutFile: areaLayoutFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newRouter(handler, quiet(), "material-flow-control-mcp"))
	defer srv.Close()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "it", Version: "0"}, nil).
		Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: srv.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	call := func(name, args string) bool {
		res, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: json.RawMessage(args)})
		return err == nil && !res.IsError
	}
	if !call("list_subsystems", `{}`) || !call("request_area_restriction", `{"area":"RACK_FACE","reason":"r","requestedBy":"s"}`) {
		t.Fatal("a read and a preview must work before the close")
	}
	closeAll()
	if call("list_subsystems", `{}`) {
		t.Error("a read after the close succeeded: the read pool is still open")
	}
	if call("request_area_restriction", `{"area":"RACK_FACE","reason":"r","requestedBy":"s"}`) {
		t.Error("a preview after the close succeeded: the write pool is still open")
	}
}
