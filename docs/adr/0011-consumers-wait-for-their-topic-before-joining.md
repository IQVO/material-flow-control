# ADR 0011: Both consumers wait for their topic before joining their group

## Status

Accepted (2026-12-13). Changes no contract: the topics, the groups, the CloudEvents envelope, the DLQ, the boot catch-up
gate and the environment contract are as they were. It refines [ADR 0004](0004-consuming-the-subsystem-facts.md)
(consuming the subsystem facts) and leaves its catch-up gate (decision 6) as it is. No earlier ADR in this repository
recorded the limit below, so there is no status note on an older record.

## Context

`cmd/api` runs two group consumers (`Consumer`, built by `newConsumer`): `asrs-control-events` on
`warehouse.asrs-control.events` and `amr-fleet-control-events` on `warehouse.amr-fleet-control.events`. Both topics are
created by their producer's first write (fleet convention: the writer creates it, this service never does). On a fresh
cluster, before `asrs-control` or `amr-fleet-control` published its first fact, either consumer can start before its
topic exists.

Verified for this decision on kafka-go v0.4.51 and `confluentinc/confluent-local:7.6.1` with
`auto.create.topics.enable=false` (the `kafkatest` broker):

- `kafkago.NewReader` starts the consumer group join at **construction**, not at the first fetch.
- kafka-go's group leader tolerates a missing topic and returns a generation with **empty assignments**.
- `WatchPartitionChanges` is off by default (and in `readerConfig`), so nothing triggers a rebalance when the topic later
  appears: the heartbeat keeps the empty generation alive and the consumer stays silent until the process restarts. The
  subsystem facts pile up on the topic and nothing is applied.

The boot catch-up gate (ADR 0004, decision 6) does not cover this: an unknown topic has no partitions, so the gate opens
at once (nothing to replay), and the consumer that never gets an assignment never applies the facts published later.

## Red-first evidence

`TestAsrsConsumerPicksUpTopicCreatedAfterStart` and `TestAmrConsumerPicksUpTopicCreatedAfterStart`
(`internal/adapters/inbound/kafka/topic_wait_integration_test.go`) reproduce it on unmodified `develop`: the consumer
built by `newConsumer` starts before its topic exists, the topic is created and one valid fact published 3 s later, and
the handler never runs:

```text
--- FAIL: TestAsrsConsumerPicksUpTopicCreatedAfterStart (86.97s)
    topic_wait_integration_test.go:108: the consumer picked the topic up after it appeared: not reached within 60s
--- FAIL: TestAmrConsumerPicksUpTopicCreatedAfterStart (92.08s)
    topic_wait_integration_test.go:112: the consumer picked the topic up after it appeared: not reached within 60s
```

Two near-misses hide the defect on other setups:

- On a broker with `auto.create.topics.enable=true` the consumer's own offset/metadata round trips create the topic, so
  the missing-topic window never exists.
- On a fresh cluster the FIRST group join fails for several seconds with `Group Coordinator Not Available` while the
  internal offsets topic bootstraps; a topic appearing inside that window beats the first successful join. The tests
  therefore bootstrap the group coordinator with a throwaway group first.

## Decision

1. `Consumer.Run` waits before the group joins: a `topicWait` polls the broker metadata (`kafkago.Client.Metadata` with
   the explicit topic) until the topic exists with a leader.
2. The reader is built **after** the wait (`lazyReader`), once, from the unchanged `readerConfig` (group, `FirstOffset`).
   `newConsumer` no longer calls `kafkago.NewReader`. A `Reader` injected on the struct (unit tests) is used as-is.
   `Close` before `Run`, or during the wait, releases no reader and still closes the dead-letter writer.
   `Consumer.ReaderConfig()` exposes the configuration of the reader `Run` will build, so the wiring test can assert the
   group and topic without opening one.
3. The wait is per consumer and per topic (each `Consumer` reads exactly one topic), so a late `amr-fleet-control` topic
   never holds back the `asrs-control` consumer, and the reverse.
4. Wait semantics: capped exponential backoff (250 ms doubling to 5 s), **no upper bound**, one INFO log per ~10 s
   naming the missing topic, and a cancelled context ends the wait; `Run` then returns the context error like every other
   shutdown, which `cmd/api` treats as a clean stop. A probe error (broker down at boot) is retried exactly like a missing
   topic.
5. Topics stay **out of `/readyz`**: readiness keeps the Postgres and broker checks and the catch-up gate. The wait lives
   in the consumer startup path only.
6. The probe never creates a topic. Each poll uses a FRESH `kafkago.Transport` (a shared transport serves metadata from
   its cached cluster layout and keeps answering "does not exist" after the topic appeared); the transport's cache is
   populated only by its own all-topics discovery request, so the probe observes the cluster without creating anything.
7. No new environment variable, no chart change, no contract change.

## Consequences

- A fresh cluster converges on its own: the first subsystem fact creates the topic, the wait ends, the group joins from
  the earliest offset (`FirstOffset`, unchanged) and the facts are applied. No pod restart.
- A Kafka outage at boot no longer ends `cmd/api` with dial errors from the consumers: the wait retries (logging at most
  every ~10 s) while `/readyz` reports the broker down. A broker going away AFTER a successful boot is unchanged: the
  reader's error still returns from `Run`.
- `internal/testing/kafkatest.ReadFrom` also calls `kafkago.NewReader`, but on a fixed partition with no group, after the
  test created its topic: it joins nothing, so it needs no wait.
- The same gap exists on every other kafka-go group consumer in the fleet; each repository carries its own local copy of
  this wait (no shared module).

## Out of scope

- Any `/readyz` change.
- kafka-go's `WatchPartitionChanges` as the alternative: it triggers rebalances for every partition event, a broader
  behavioural change than waiting once at startup, and it was not verified against this defect.
- Topic creation by the service.
