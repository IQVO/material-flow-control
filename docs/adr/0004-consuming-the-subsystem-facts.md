# ADR 0004: Consuming the subsystem facts of asrs-control and amr-fleet-control

## Status

Accepted

## Context

A leg starts only after the previous handoff was confirmed by the subsystem that held the container
(responsibility 2). Those confirmations arrive as facts on `warehouse.asrs-control.events` and
`warehouse.amr-fleet-control.events`.

## Decision

1. Two fixed-group at-least-once consumers (`MFC_ASRS_CONSUMER_GROUP`, `MFC_AMR_CONSUMER_GROUP`), `FetchMessage`
   then `CommitMessages` after the handler returned nil, `StartOffset` FirstOffset, `CommitInterval` and `MaxWait`
   unset (the fleet's consumer checklist, items 1-12).
2. The inbox claim (`processed_events`, keyed by the CloudEvents id) and every effect commit in ONE unit of work
   under the flow lock.
3. Ten types were consumed at first (four more arrived with the area restrictions: see the amendment below), dispatched on the FULL type; every other type is committed past. A malformed payload is
   dead-lettered at once; a transient error retries the same message (200 ms to 5 s, 5 attempts) then dead-letters.
4. Facts are matched by OUR leg reference (`<orderId>.<seq>.<attempt>`), never by the subsystem's id.
5. The consumed contracts are pinned byte copies of the producers' `develop` (`contracts/`), and every pinned
   example of a consumed type decodes through the production handler.

6. Added (ruling P4-R20): the boot catch-up gate. The end offsets of both topics are sampled once at boot; until
   each group has committed them on every partition, no POST is decided (`503 dependency-unavailable`, RETRYABLE,
   generic detail), `/readyz` names `subsystem-facts` and the leg-timeout tick does not run. Facts published after
   boot never keep it closed; once open it stays open; its broker calls run outside its lock.

## Consequences

- A new deployment learns every stored container from the topic's retention (ADR 0001's known limit).
- A producer change to a consumed field fails `pinned-contracts` before it reaches this consumer.
- (ruling P4-R20) A restart decides nothing on state the consumers have not replayed yet: a request is never rejected
  `UNKNOWN_CONTAINER` or `SUBSYSTEM_UNAVAILABLE` for good because a backlog was still being applied, and no leg is failed
  `TIMEOUT` because its progress facts sit in that backlog. The price is a not-ready window at boot as long as the
  replay of the backlog (seconds for hundreds of facts; a consumer that cannot advance keeps the pod out of the Service,
  which its logs and DLQ then explain).

## Amendment (2026-12-03): four traffic-area facts

Why: ADR 0009 adds the AreaRestriction aggregate, whose restriction is cleared, revoked, lifted or stalled by what
amr-fleet-control reports about the area it is bound to. Its four traffic-area facts (`TrafficAreaClosed`,
`TrafficAreaClosureReverted`, `TrafficAreaReopened`, `TrafficAreaClearanceStalled`, entity segment `trafficarea`)
are consumed like the ten above, so fourteen types are consumed (decisions 1 to 5 apply unchanged).

1. They are decoded and dispatched on the FULL type like the other nine, from the same topic and the same consumer.
   The four ids (`fleet_id`, `area_id`, `closure_id`, `map_version`) and the fact's own time are required; a payload
   missing one is dead-lettered at once. The handoff point ids and the robot references are decoded and never
   required (a tolerant reader), and they are never applied or published: this context speaks location vocabulary
   only, and the fact's own time is never copied into one of its events (decision 3 of ADR 0003 holds).
2. The fact is correlated by AREA, never by closure: the layout area bound to `fleet_id`/`area_id` is the
   restriction's, and the fact's `closure_id` is never compared with the restriction's (another caller's closure of the
   same area clears or reopens this context's restriction too).
3. The inbox claim commits for a skipped fact too: a fact for an area no layout area is bound to, or for an area
   without an open restriction, is applied as nothing and a redelivery of its id is a no-op.
4. The consumer declaration (`apis/asyncapi.yaml`), the pinned examples and the interaction map list the four types;
   every other type on the topic is still committed past.
