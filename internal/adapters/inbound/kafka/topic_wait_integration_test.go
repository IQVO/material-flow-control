//go:build integration

package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	"github.com/IQVO/material-flow-control/internal/testing/kafkatest"
)

// A consumer group that joins while its topic does not exist yet must pick the topic up once it appears, without a
// restart (ADR 0011). The consumer starts BEFORE the topic exists; the topic and one valid fact appear afterwards;
// the handler must run.
//
// The shared kafkatest broker has topic auto-creation OFF and the group coordinator is bootstrapped BEFORE the
// consumer starts. Both matter:
//
//   - On an auto-creating broker the consumer's own offset/metadata round trips create the topic, so the
//     missing-topic window never exists.
//   - On a fresh cluster the FIRST group join fails for several seconds with "Group Coordinator Not Available" while
//     the internal offsets topic bootstraps; a topic appearing inside that window beats the first SUCCESSFUL join
//     and masks the defect. Bootstrapping the coordinator with a throwaway group makes the consumer's join succeed
//     immediately, while its topic is still missing: kafka-go's leader then assigns no partitions and, with
//     WatchPartitionChanges off, nothing rebalances when the topic comes into being.

// The broker is the one kafkatest boots once per test binary, backed by
// github.com/testcontainers/testcontainers-go/modules/kafka (the fitness sensor TestKafkaIntegrationTestsUseTestcontainers
// looks for that import path in every Kafka integration test).

// bootstrapGroupCoordinator joins a throwaway group on a throwaway topic and commits one offset, so the cluster's
// group coordinator is fully up before the consumer under test starts (see the comment above).
func bootstrapGroupCoordinator(t *testing.T, brokers []string) {
	t.Helper()
	topic := fmt.Sprintf("bootstrap.itest.%d", time.Now().UnixNano())
	kafkatest.CreateTopic(t, topic)
	kafkatest.Produce(t, topic, "bootstrap")
	awaitCoordinator(t, brokers, topic+"-group")
	r := kafkago.NewReader(kafkago.ReaderConfig{Brokers: brokers, Topic: topic, GroupID: topic + "-group", StartOffset: kafkago.FirstOffset})
	defer func() { _ = r.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, err := r.FetchMessage(ctx)
	if err != nil {
		t.Fatalf("bootstrap reader: %v", err)
	}
	if err := r.CommitMessages(ctx, m); err != nil {
		t.Fatalf("bootstrap commit: %v", err)
	}
}

// assertPicksUpLateTopic is the red-first evidence for one consumer (ADR 0011): the consumer built by the production
// constructor newConsumer starts against a topic that does not exist, the topic is created 3 s later with one valid
// fact on it, and the handler must apply it within 60 s.
func assertPicksUpLateTopic(t *testing.T, bc brokerCase) {
	t.Helper()
	brokers := kafkatest.Brokers(t)
	bootstrapGroupCoordinator(t, brokers)

	// No CreateTopic here on purpose: the topic must NOT exist when the consumer starts.
	topic := fmt.Sprintf("it.late.%s.%d", bc.name, time.Now().UnixNano())
	group := "it-" + topic
	r := &recorder{}
	c := newConsumer(bc.name, brokers, topic, group, bc.handlers(r), slog.New(slog.NewTextHandler(tLog{t}, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("consumer did not stop after cancellation")
		}
		_ = c.Close()
	})

	// Leave the consumer alone against the missing topic: the group join succeeds (the coordinator is up) and
	// assigns nothing.
	time.Sleep(3 * time.Second)

	kafkatest.CreateTopic(t, topic)
	w := &kafkago.Writer{Addr: kafkago.TCP(brokers...), RequiredAcks: kafkago.RequireAll, BatchTimeout: 10 * time.Millisecond}
	defer func() { _ = w.Close() }()
	seed(t, w, kafkago.Message{Topic: topic, Key: []byte("good"), Value: bc.good})

	deadline := time.Now().Add(60 * time.Second)
	for r.count() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("the consumer picked the topic up after it appeared: not reached within 60s")
		}
		time.Sleep(200 * time.Millisecond)
	}
	r.mu.Lock()
	applied := append([]string(nil), r.ids...)
	r.mu.Unlock()
	if len(applied) != 1 || applied[0] != bc.goodID {
		t.Fatalf("applied %v, want [%s]", applied, bc.goodID)
	}
}

func TestAsrsConsumerPicksUpTopicCreatedAfterStart(t *testing.T) {
	assertPicksUpLateTopic(t, asrsLateCase())
}

func TestAmrConsumerPicksUpTopicCreatedAfterStart(t *testing.T) {
	assertPicksUpLateTopic(t, amrLateCase())
}

func asrsLateCase() brokerCase {
	return brokerCase{name: "asrs-control-events", handlers: AsrsHandlers, goodID: "e-late",
		good: event("e-late", TypeContainerStored, map[string]any{"storage_job_id": "sj-2", "asrs_id": "ASRS1", "container_id": "C-1",
			"port_id": "IN1", "stored_at": "2026-11-20T08:00:01Z"})}
}

func amrLateCase() brokerCase {
	return brokerCase{name: "amr-fleet-control-events", handlers: AmrHandlers, goodID: "e-late",
		good: event("e-late", TypeLegCompleted, map[string]any{"leg_id": "leg-1", "fleet_id": "AMR1", "container_id": "C-1",
			"to_handoff_point_id": "ST1", "robot": map[string]any{"manufacturer": "EMU", "serial_number": "R1"},
			"completed_at": "2026-11-20T08:00:01Z"})}
}
