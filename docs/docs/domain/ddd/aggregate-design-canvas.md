---
id: aggregate-design-canvas
title: "Aggregate design canvas"
sidebar_label: "Aggregate design canvas"
description: "The ddd-crew aggregate design canvas of the five aggregates."
---

# Aggregate design canvas

| | `TransportRequest` | `TransportOrder` | `ContainerTrack` | `StationQueue` | `AreaRestriction` |
| --- | --- | --- | --- | --- | --- |
| **Description** | the one outcome of a `transport_request_id` | an accepted request's legs and outcome | one container's physical position | one station's occupants and waiting arrivals | a supervisor's request to keep automation out of one automation area |
| **State transitions** | none (written once: ACCEPTED or REJECTED) | `IN_PROGRESS` to `COMPLETED` or `FAILED`; legs `PLANNED` to `DONE`/`FAILED`/`CANCELLED` | position moves; reserved/released; held/resolved | join, admit, leave, drop | `REQUESTED` to `CLEARED` to `LIFTING` to `LIFTED`; `CLEARED` back to `REQUESTED`; a stall once per period |
| **Enforced invariants** | 6 | 2, 5 | 1, 4 | 3 | one open restriction per area; `CLEARED` only after the bound area reported closed; `LIFTED` only after the producer confirmed reopening |
| **Corrective policies** | a rejected id stays rejected: the WES sends a new id | retry a leg, re-plan a STORE once, fail with a reason | a held track rejects requests `CONTAINER_BUSY` | a full station keeps arrivals waiting upstream | a reverted area is closed again under a new close key; a stalled REQUESTED restriction is lifted or lifted and requested again, a stalled LIFTING one ends when the producer reopens the area; an answer for another close episode changes nothing |
| **Handled commands** | RequestTransport | RequestTransport, CancelTransport, the transport facts, DispatchDue, Tick | RequestTransport, ResolveClarification, the facts | the facts that make a container ready, leave or fail | Request, Lift, the area facts, the tick's close and reopen calls |
| **Created events** | `TransportRejected` | `TransportAccepted`, `ContainerArrivedAtStation`, `TransportCompleted`, `TransportFailed` | `ContainerSentToClarification` | (none; its state feeds `SubsystemCapacityChanged`) | `AreaRestricted`, `AreaClearedForEntry`, `AreaEntryRevoked`, `AreaRestrictionStalled`, `AreaRestrictionLifted` |
| **Throughput** | one per WES request | a few facts per leg | one move per fact | one change per arrival and departure | a handful per day |
| **Size** | small | legs of one route (2 to 4, plus retries) | last 20 moves served (`container_moves`) | bounded by the buffer limit plus the waiting backlog | small; the record is kept after the lift |

The first four change in the same unit of work under the flow lock, so a cross-aggregate rule (an order and its track and
its station) holds without sagas. See [Aggregates](/docs/domain/aggregates).
