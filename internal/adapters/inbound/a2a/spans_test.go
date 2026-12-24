package a2a

import (
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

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

// carry (Task 20 review, MCP parity): every skill run is one "a2a.skill <id>" span carrying the GenAI operation
// and the authority L1; a problem answer records the error and marks the span Error.
func TestEverySkillRunIsOneSpanWithTheAuthority(t *testing.T) {
	sr := recordSpans(t)
	client := agent(t, fakeReads{})
	send(t, client, skill("capacity_and_queues", map[string]any{"view": "station_queue", "stationId": "ST1"}))
	send(t, client, skill("capacity_and_queues", map[string]any{"view": "station_queue", "stationId": "ST9"}))
	var skills []sdktrace.ReadOnlySpan
	for _, s := range sr.Ended() {
		if s.Name() == "a2a.skill capacity_and_queues" {
			skills = append(skills, s)
		}
	}
	if len(skills) != 2 {
		t.Fatalf("skill spans = %d, want 2", len(skills))
	}
	for _, s := range skills {
		a := spanAttrs(s)
		if a["gen_ai.operation.name"] != "execute_tool" || a["gen_ai.tool.name"] != "capacity_and_queues" || a["a2a.skill"] != "capacity_and_queues" ||
			a["warehouse.authority"] != "L1" {
			t.Errorf("attributes = %v", a)
		}
	}
	if skills[0].Status().Code != codes.Unset || len(skills[0].Events()) != 0 {
		t.Errorf("the answered run = %+v %v", skills[0].Status(), skills[0].Events())
	}
	if skills[1].Status().Code != codes.Error || skills[1].Status().Description != "station-not-found: station not found" ||
		len(skills[1].Events()) != 1 || skills[1].Events()[0].Name != "exception" {
		t.Errorf("the problem run = %+v %v", skills[1].Status(), skills[1].Events())
	}
}

// carry (Task 21 review): the span name is low-cardinality: an id the card does not offer is named
// "a2a.skill unknown", and the caller-chosen id appears nowhere on the span (name, attributes, status, events).
func TestAnUnknownSkillIsOneLowCardinalitySpan(t *testing.T) {
	sr := recordSpans(t)
	raw := strings.Repeat("x", 200) + "-attacker-chosen"
	if env, _ := send(t, agent(t, fakeReads{}), skill(raw, nil)); problemCode(env) != "unknown-skill" {
		t.Fatalf("envelope = %v", env)
	}
	var skills []sdktrace.ReadOnlySpan
	for _, s := range sr.Ended() {
		if strings.HasPrefix(s.Name(), "a2a.skill") {
			skills = append(skills, s)
		}
	}
	if len(skills) != 1 || skills[0].Name() != "a2a.skill unknown" {
		t.Fatalf("skill spans = %d (%v), want exactly one named a2a.skill unknown", len(skills), spanNames(skills))
	}
	s := skills[0]
	if a := spanAttrs(s); a["a2a.skill"] != "unknown" || a["gen_ai.tool.name"] != "unknown" || a["warehouse.authority"] != "L1" {
		t.Errorf("attributes = %v", a)
	}
	seen := s.Status().Description
	for _, kv := range s.Attributes() {
		seen += " " + kv.Value.String()
	}
	for _, ev := range s.Events() {
		for _, kv := range ev.Attributes {
			seen += " " + kv.Value.String()
		}
	}
	if strings.Contains(seen, "attacker-chosen") || s.Status().Code != codes.Error {
		t.Errorf("the span records the raw id or no error: status %+v, values %q", s.Status(), seen)
	}
}

func spanNames(spans []sdktrace.ReadOnlySpan) []string {
	out := make([]string, 0, len(spans))
	for _, s := range spans {
		out = append(out, s.Name())
	}
	return out
}
