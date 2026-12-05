//go:build integration

package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/postgres"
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
	rows := func() (restrictions, outbox int) {
		return count(t, url, `SELECT count(*) FROM area_restrictions`), count(t, url, `SELECT count(*) FROM outbox_events`)
	}
	base := `"area":"RACK_FACE","reason":"maintenance inside the rack face","requestedBy":"supervisor-1"`

	proposal := callTool(t, session, "request_area_restriction", `{`+base+`}`)
	if proposal["dry_run"] != true || proposal["proposal"].(map[string]any)["area"] != "RACK_FACE" {
		t.Fatalf("a dry run answered %v", proposal)
	}
	if r, o := rows(); r != 0 || o != 0 {
		t.Fatalf("a dry run wrote %d restrictions and %d outbox rows", r, o)
	}

	exec := `{` + base + `,"dryRun":false,"restrictionId":"ar-1","proposalId":"prop-1","approvedBy":"shift-lead","agentId":"ops-agent"}`
	first := callTool(t, session, "request_area_restriction", exec)
	restriction := first["restriction"].(map[string]any)
	if first["dry_run"] != false || restriction["restrictionId"] != "ar-1" || restriction["status"] != "REQUESTED" {
		t.Fatalf("the execution answered %v", first)
	}
	if r, o := rows(); r != 1 || o != 2 {
		t.Fatalf("an execution wrote %d restrictions and %d outbox rows, want 1 and 2", r, o)
	}
	if n := count(t, url, `SELECT count(DISTINCT event_id) FROM outbox_events WHERE event_type LIKE '%AreaRestricted'`); n != 1 {
		t.Fatalf("the two outbox rows carry %d event ids, want one", n)
	}
	if n := count(t, url, `SELECT count(*) FROM outbox_events WHERE convert_from(value, 'UTF8') LIKE '%"via":"mcp"%' AND convert_from(value, 'UTF8') LIKE '%prop-1%'`); n != 2 {
		t.Fatalf("%d outbox rows carry the attribution, want 2", n)
	}

	again := callTool(t, session, "request_area_restriction", exec)
	if !reflect.DeepEqual(again, first) {
		t.Fatalf("the retry answered %v, want %v", again, first)
	}
	if r, o := rows(); r != 1 || o != 2 {
		t.Fatalf("the retry changed the store: %d restrictions, %d outbox rows", r, o)
	}

	// A second restriction in the other area writes its own fact: the event ids come from the system, never one value.
	second := callTool(t, session, "request_area_restriction", `{"area":"GTP","reason":"a jam at the station","requestedBy":"supervisor-1","dryRun":false,"restrictionId":"ar-2"}`)
	if second["restriction"].(map[string]any)["area"] != "GTP" {
		t.Fatalf("the second area answered %v", second)
	}
	if r, o := rows(); r != 2 || o != 4 {
		t.Fatalf("two restrictions wrote %d restrictions and %d outbox rows, want 2 and 4", r, o)
	}
	if n := count(t, url, `SELECT count(DISTINCT event_id) FROM outbox_events`); n != 2 {
		t.Fatalf("the four outbox rows carry %d event ids, want 2", n)
	}

	lift := callTool(t, session, "lift_area_restriction", `{"restrictionId":"ar-1","requestedBy":"supervisor-2","dryRun":false}`)
	if got := lift["restriction"].(map[string]any); got["status"] != "LIFTING" || got["liftedBy"] != "supervisor-2" {
		t.Fatalf("the lift answered %v", lift)
	}
	if n := count(t, url, `SELECT count(*) FROM area_restrictions WHERE restriction_id = 'ar-1' AND status = 'LIFTING'`); n != 1 {
		t.Fatalf("the stored restriction is not LIFTING")
	}
	if r, o := rows(); r != 2 || o != 4 {
		t.Fatalf("a lift raises nothing until the producer confirms: %d restrictions, %d outbox rows", r, o)
	}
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
