package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	inboundmcp "github.com/IQVO/material-flow-control/internal/adapters/inbound/mcp"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
	layoutconfig "github.com/IQVO/material-flow-control/internal/config"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// newTestServer serves the real MCP server behind the real router; listing tools needs no reads.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(newRouter(inboundmcp.Handler(mustServer(t, inboundmcp.Deps{Writes: (*usecases.Service)(nil)})), quiet(), "material-flow-control-mcp"))
	t.Cleanup(srv.Close)
	return srv
}

func TestHealthzIsOpen(t *testing.T) {
	resp, err := http.Get(newTestServer(t).URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != `{"status":"ok"}` || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("GET /healthz = %d %q", resp.StatusCode, body)
	}
}

// Both mount points speak Streamable HTTP without credentials: the five read tools are read-only and L1, and the two
// restriction tools are the only ones that are not.
func TestRootAndMCPPathsServeTheSevenTools(t *testing.T) {
	srv := newTestServer(t)
	want := []string{"get_container_track", "get_station", "get_transport", "lift_area_restriction", "list_equipment_units",
		"list_subsystems", "request_area_restriction"}
	for _, path := range []string{"/", "/mcp"} {
		session, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "0"}, nil).
			Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: srv.URL + path}, nil)
		if err != nil {
			t.Fatalf("connect %s: %v", path, err)
		}
		tools, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		var names []string
		for _, tool := range tools.Tools {
			names = append(names, tool.Name)
			level, _ := tool.Meta["com.warehouse/authority"].(string)
			isWrite := tool.Name == "request_area_restriction" || tool.Name == "lift_area_restriction"
			if isWrite != (level == "L3") || isWrite == tool.Annotations.ReadOnlyHint {
				t.Errorf("%s: tool %s has authority %q and readOnlyHint %v", path, tool.Name, level, tool.Annotations.ReadOnlyHint)
			}
		}
		if strings.Join(names, ",") != strings.Join(want, ",") {
			t.Fatalf("%s: tools = %v, want %v", path, names, want)
		}
		_ = session.Close()
	}
}

// No key is read: a request with or without an Authorization header behaves the same.
func TestNoAuthIsRequired(t *testing.T) {
	srv := newTestServer(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	for _, auth := range []string{"", "Bearer nonsense"} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("initialize with Authorization=%q = %d", auth, resp.StatusCode)
		}
	}
}

func TestAMissingDatabaseURLOrLayoutFileIsAnErrorNamingIt(t *testing.T) {
	_, err := loadConfig(env(map[string]string{}))
	for _, v := range []string{"DATABASE_URL", "MFC_LAYOUT_FILE"} {
		if err == nil || !strings.Contains(err.Error(), v) {
			t.Errorf("the boot error does not name %s: %v", v, err)
		}
	}
	for missing, set := range map[string]map[string]string{
		"DATABASE_URL":    {"MFC_LAYOUT_FILE": "/l.yaml"},
		"MFC_LAYOUT_FILE": {"DATABASE_URL": "postgres://db"},
	} {
		_, err := loadConfig(env(set))
		if err == nil || !strings.Contains(err.Error(), missing) || strings.Count(err.Error(), "is required") != 1 {
			t.Errorf("missing only %s: %v", missing, err)
		}
	}
}

func TestConfigDefaultsAndOverrides(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"DATABASE_URL": "postgres://db", "MFC_LAYOUT_FILE": "/l.yaml"}))
	if err != nil || c.Addr != ":8090" || c.MigrationsURL != "postgres://db" || c.ServiceName != "material-flow-control-mcp" ||
		c.OTLPEndpoint != "" || c.LogLevel != "info" || c.LayoutFile != "/l.yaml" || c.DatabaseURL != "postgres://db" {
		t.Fatalf("defaults = %+v (%v)", c, err)
	}
	c, _ = loadConfig(env(map[string]string{"DATABASE_URL": "postgres://db", "MFC_LAYOUT_FILE": "/l.yaml", "MCP_ADDR": ":9",
		"MIGRATIONS_DATABASE_URL": "postgres://direct", "OTEL_SERVICE_NAME": "x", "SERVICE_VERSION": "v1",
		"OTEL_EXPORTER_OTLP_ENDPOINT": "c:4317", "LOG_LEVEL": "debug"}))
	if c.Addr != ":9" || c.MigrationsURL != "postgres://direct" || c.ServiceName != "x" || c.ServiceVersion != "v1" ||
		c.OTLPEndpoint != "c:4317" || c.LogLevel != "debug" {
		t.Fatalf("overrides = %+v", c)
	}
}

// ruling P4-R13 (cmd/api parity): a boot error is ONE JSON line naming every missing variable, exit code 1.
func TestABootErrorIsOneJSONLineAndExitCodeOne(t *testing.T) {
	var buf bytes.Buffer
	if code := boot(&buf, env(map[string]string{})); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var rec map[string]any
	if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &rec) != nil {
		t.Fatalf("boot output = %q, want one JSON line", buf.String())
	}
	msg, _ := rec["error"].(string)
	if rec["level"] != "ERROR" || !strings.Contains(msg, "DATABASE_URL") || !strings.Contains(msg, "MFC_LAYOUT_FILE") {
		t.Fatalf("boot error record = %v", rec)
	}
}

func mustServer(t *testing.T, deps inboundmcp.Deps) *sdk.Server {
	t.Helper()
	server, err := inboundmcp.NewServer(deps)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func TestAMissingLayoutFileFailsBootBeforeAnyPoolIsOpened(t *testing.T) {
	// the database is not reachable either, but the layout is read first, so the error is the layout's
	if _, err := prepare(config{LayoutFile: "/does/not/exist.yaml", MigrationsURL: "postgres://127.0.0.1:1/mfc?connect_timeout=2"}); err == nil ||
		strings.Contains(err.Error(), "migrations") || !strings.Contains(err.Error(), "exist.yaml") {
		t.Fatalf("a missing layout file must fail boot naming the file, got %v", err)
	}
	if _, _, err := buildHandler(context.Background(), config{LayoutFile: "/does/not/exist.yaml", DatabaseURL: "postgres://x"}); err == nil {
		t.Fatal("a missing layout file must fail the handler")
	}
}

func TestAServerWithoutItsWriteSeamIsAnErrorNamingWrites(t *testing.T) {
	if h, err := newHandler(nil, nil); err == nil || h != nil || !strings.Contains(err.Error(), "Writes") {
		t.Fatalf("newHandler(nil, nil) = %v, %v; want an error naming Writes", h, err)
	}
	if h, err := newHandler(nil, (*usecases.Service)(nil)); err != nil || h == nil {
		t.Fatalf("newHandler with a write seam = %v, %v", h, err)
	}
	if server, err := inboundmcp.NewServer(inboundmcp.Deps{}); err == nil || server != nil || !strings.Contains(err.Error(), "Writes") {
		t.Fatalf("NewServer(Deps{}) = %v, %v; want an error naming Writes", server, err)
	}
}

// An unreachable database is an error at boot, never a panic and never a server whose approved calls would fail later.
func TestBuildWritesWithAnUnreachableDatabaseIsAnError(t *testing.T) {
	l, err := layoutconfig.LoadLayout("../../config/flow-layout.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for name, dsn := range map[string]string{"nothing listens": "postgres://127.0.0.1:1/mfc?connect_timeout=2", "not a DSN": "://"} {
		svc, closeWrites, err := buildWrites(ctx, config{DatabaseURL: dsn}, l)
		if err == nil || svc != nil || closeWrites != nil || !strings.Contains(err.Error(), "write pool") {
			t.Errorf("%s: buildWrites = %v, %v, %v; want an error naming the write pool", name, svc, closeWrites != nil, err)
		}
	}
}

func TestStartTelemetryWithoutAnEndpointIsOff(t *testing.T) {
	var buf bytes.Buffer
	flush, err := startTelemetry(newLogger(&buf, "info"), "material-flow-control-mcp", "", "")
	if err != nil {
		t.Fatal(err)
	}
	flush()
	if !strings.Contains(buf.String(), "telemetry disabled") {
		t.Fatalf("boot log = %s", buf.String())
	}
}

func TestNewLoggerLevels(t *testing.T) {
	for level, want := range map[string]slog.Level{"debug": slog.LevelDebug, "warn": slog.LevelWarn, "warning": slog.LevelWarn, "error": slog.LevelError, "": slog.LevelInfo} {
		l := newLogger(io.Discard, level)
		if !l.Enabled(context.Background(), want) || (want > slog.LevelDebug && l.Enabled(context.Background(), want-1)) {
			t.Errorf("newLogger(%q): %v is not the minimum level", level, want)
		}
	}
}

func TestAMigrationThatCannotRunFailsBootAndSaysSo(t *testing.T) {
	_, err := prepare(config{LayoutFile: "../../config/flow-layout.example.yaml", MigrationsURL: "postgres://127.0.0.1:1/mfc?connect_timeout=2"})
	if err == nil || !strings.HasPrefix(err.Error(), "migrations: ") {
		t.Fatalf("prepare = %v, want an error that starts with migrations:", err)
	}
}
