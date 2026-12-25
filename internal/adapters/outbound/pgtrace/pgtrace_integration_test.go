//go:build integration

package pgtrace_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/postgres"
)

// The service's pool traces its queries, without argument values or error text.
func TestPoolTracesQueriesWithoutValues(t *testing.T) {
	ctx := context.Background()
	url := databaseURL(t)
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(tracenoop.NewTracerProvider()) })

	pool, err := postgres.NewReadOnlyPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	spanCtx, parent := tp.Tracer("test").Start(ctx, "parent")
	var n int
	if err := pool.QueryRow(spanCtx, "SELECT $1::text::int", "SECRET-VALUE").Scan(&n); err == nil || !strings.Contains(err.Error(), "SECRET-VALUE") {
		t.Fatalf("caller's error = %v, want the untouched Postgres error", err)
	}
	parent.End()
	assertRedactedFailure(t, rec.Ended())
}

func databaseURL(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16-alpine", tcpostgres.BasicWaitStrategies())
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(container) })
	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	return url
}

func assertRedactedFailure(t *testing.T, spans []sdktrace.ReadOnlySpan) {
	t.Helper()
	failed := false
	for _, s := range spans {
		dump := fmt.Sprint(s.Name(), s.Attributes(), s.Events(), s.Status())
		if strings.Contains(dump, "SECRET-VALUE") {
			t.Fatalf("value on a span: %s", dump)
		}
		failed = failed || (s.Status().Code == codes.Error && strings.Contains(dump, "22P02"))
	}
	if !failed {
		t.Fatal("no span records the failed query with its SQLSTATE")
	}
}
