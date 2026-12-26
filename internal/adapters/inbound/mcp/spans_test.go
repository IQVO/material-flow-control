package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// recordSpans installs a span recorder as the global tracer provider for one test.
func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	sr := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return sr
}

func spanAttrs(s sdktrace.ReadOnlySpan) map[attribute.Key]string {
	out := map[attribute.Key]string{}
	for _, kv := range s.Attributes() {
		out[kv.Key] = kv.Value.String()
	}
	return out
}

func spansNamed(sr *tracetest.SpanRecorder, name string) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range sr.Ended() {
		if s.Name() == name {
			out = append(out, s)
		}
	}
	return out
}

// carry (Task 20 review): every tool call is one "mcp.tool <name>" span carrying the GenAI operation and the
// tool's authority; a failed call records the error and marks the span Error.
func TestEveryToolCallIsOneSpanWithTheAuthority(t *testing.T) {
	sr := recordSpans(t)
	cs := session(t, Deps{Reads: fakeReads{}})
	for _, id := range []string{"ST1", "ST9"} {
		if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_station", Arguments: map[string]any{"stationId": id}}); err != nil {
			t.Fatal(err)
		}
	}
	tools := spansNamed(sr, "mcp.tool get_station")
	if len(tools) != 2 {
		t.Fatalf("tool spans = %d, want 2", len(tools))
	}
	for _, s := range tools {
		a := spanAttrs(s)
		if a["gen_ai.operation.name"] != "execute_tool" || a["gen_ai.tool.name"] != "get_station" || a["warehouse.authority"] != "L1" {
			t.Errorf("attributes = %v", a)
		}
	}
	if tools[0].Status().Code != codes.Unset || len(tools[0].Events()) != 0 {
		t.Errorf("the successful call = %+v %v", tools[0].Status(), tools[0].Events())
	}
	if tools[1].Status().Code != codes.Error || tools[1].Status().Description != "station-not-found" ||
		len(tools[1].Events()) != 1 || tools[1].Events()[0].Name != "exception" {
		t.Errorf("the failed call = %+v %v", tools[1].Status(), tools[1].Events())
	}
}

func TestRefusedCallsAreOneSpanEach(t *testing.T) {
	sr := recordSpans(t)
	cs := session(t, Deps{Reads: fakeReads{}})
	listed, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != len(toolNames) {
		t.Fatalf("toolNames has %d entries, the server lists %d", len(toolNames), len(listed.Tools))
	}
	for _, tool := range listed.Tools {
		if !toolNames[tool.Name] {
			t.Errorf("toolNames misses %s", tool.Name)
		}
	}
	// Arguments outside the schema and an unregistered name never reach a handler.
	_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_station", Arguments: map[string]any{"nope": "SECRET"}})
	_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "SECRET-TOOL"})
	for _, name := range []string{"mcp.tool get_station", "mcp.tool unknown"} {
		spans := spansNamed(sr, name)
		if len(spans) != 1 || spans[0].Status().Code != codes.Error {
			t.Errorf("%s: spans = %d, want one Error span", name, len(spans))
		}
	}
	for _, s := range sr.Ended() {
		if dump := fmt.Sprint(s.Name(), s.Attributes(), s.Events(), s.Status()); strings.Contains(dump, "SECRET") {
			t.Errorf("caller text on a span: %s", dump)
		}
	}
}
