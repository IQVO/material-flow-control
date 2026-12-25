package kafka

import (
	"context"
	"strings"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/IQVO/material-flow-control/internal/adapters/kafka/cloudevents"
)

type decodeProbe struct {
	N int `json:"n"`
}

func (decodeProbe) check() error { return nil }

func TestDecodeFailuresNeverQuoteThePayload(t *testing.T) {
	for _, data := range []any{map[string]any{"n": "SECRET"}, "SECRET", map[string]any{"n": 1.5}} {
		value, err := cloudevents.New(cloudevents.Spec{ID: "1", Entity: "e", EventName: "N", Subject: "s", Data: data})
		if err != nil {
			t.Fatal(err)
		}
		e, err := cloudevents.Decode(value)
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeData[decodeProbe](e)
		if err == nil || strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "1.5") {
			t.Errorf("decode error = %v", err)
		}
	}
	if err := oneOf("state", "SECRET", "IDLE"); strings.Contains(err.Error(), "SECRET") {
		t.Errorf("oneOf quotes the value: %v", err)
	}
}

func TestDeadLetterIsAProducerSpanUnderTheFailedConsumeSpan(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(tracenoop.NewTracerProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})
	msg := kafkago.Message{Topic: "t", Headers: []kafkago.Header{{Key: "traceparent", Value: []byte("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")}}}
	cause := processTraced(context.Background(), "t", msg, func(context.Context) error { return errBadPayload })
	w := &fakeDeadLetter{}
	if err := publishDeadLetter(inTraceOf(context.Background(), cause), w, "t.dlq", msg, cause); err != nil {
		t.Fatal(err)
	}
	spans := rec.Ended()
	if len(spans) != 2 || spans[1].SpanKind() != trace.SpanKindProducer || spans[1].Parent().SpanID() != spans[0].SpanContext().SpanID() {
		t.Fatalf("spans = %v", spans)
	}
	var parents []string
	for _, h := range w.msgs[0].Headers {
		if h.Key == "traceparent" {
			parents = append(parents, string(h.Value))
		}
	}
	if len(parents) != 1 || !strings.Contains(parents[0], spans[1].SpanContext().SpanID().String()) {
		t.Fatalf("traceparent = %v", parents)
	}
	if string(msg.Headers[0].Value)[36:52] != "00f067aa0ba902b7" {
		t.Fatal("the source message's headers were modified")
	}
}

type fakeDeadLetter struct{ msgs []kafkago.Message }

func (f *fakeDeadLetter) WriteMessages(_ context.Context, m ...kafkago.Message) error {
	f.msgs = append(f.msgs, m...)
	return nil
}

func (*fakeDeadLetter) Close() error { return nil }
