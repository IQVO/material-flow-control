# ADR 0003: CloudEvents through the outbox, and the seven facts material-flow-control publishes

## Status

Accepted

## Context

The WES drives every transport from facts, never by polling (seam decision 3). The facts must survive a crash
between the state change and the publish, and must not carry equipment vocabulary to the WES.

## Decision

1. Every domain event is encoded to CloudEvents 1.0 structured mode in the unit of work that raised it and written
   to the transactional outbox on BOTH `warehouse.material-flow-control.events` and `.analytics` under one id; the
   relay (copied from asrs-control) publishes it. Kafka key = subject.
2. The seven types, entity segment = the raising aggregate (plan Q2, deviating from seam decision 5's example
   segment `transport`, which names no aggregate):
   `transportrequest.TransportRejected` (subject = transport_request_id), `transportorder.TransportAccepted`,
   `transportorder.ContainerArrivedAtStation`, `transportorder.TransportCompleted`, `transportorder.TransportFailed`
   (subject = transport order id), `containertrack.ContainerSentToClarification` (subject = container id),
   `subsystemcapacity.SubsystemCapacityChanged` (subject = `<kind>/<id>`).
3. Every `*_at` and the CloudEvents `time` are this context's clock; a subsystem's own time is never copied.
4. No payload names a robot, leg, node, shuttle, aisle, rack position, port or storage job; a golden test fails a
   field that does.
5. An event without an encoder fails the unit of work (never a silent drop).

## Consequences

- A PICK publishes `ContainerArrivedAtStation` and then `TransportCompleted`: every accepted request ends in
  exactly one outcome, and the arrival is the WES's cue to start the pick.
- warehouse-docs owes an edit of the example type in seam decision 5 and the context page (plan Q2).

## Type catalogue

The full CloudEvents `type` of every fact this context publishes (`apis/asyncapi.yaml`; source
`/warehouse/material-flow-control`, dataschema `urn:warehouse:material-flow-control:<events|analytics>:<EventName>:v1`):

| Type | Subject and Kafka key |
| --- | --- |
| `com.warehouse.wes.material-flow-control.transportrequest.TransportRejected` | transport_request_id |
| `com.warehouse.wes.material-flow-control.transportorder.TransportAccepted` | transport order id |
| `com.warehouse.wes.material-flow-control.transportorder.ContainerArrivedAtStation` | transport order id |
| `com.warehouse.wes.material-flow-control.transportorder.TransportCompleted` | transport order id |
| `com.warehouse.wes.material-flow-control.transportorder.TransportFailed` | transport order id |
| `com.warehouse.wes.material-flow-control.containertrack.ContainerSentToClarification` | container id |
| `com.warehouse.wes.material-flow-control.subsystemcapacity.SubsystemCapacityChanged` | `<kind>/<id>` |
| `com.warehouse.wes.material-flow-control.arearestriction.AreaRestricted` | automation area name |
| `com.warehouse.wes.material-flow-control.arearestriction.AreaClearedForEntry` | automation area name |
| `com.warehouse.wes.material-flow-control.arearestriction.AreaEntryRevoked` | automation area name |
| `com.warehouse.wes.material-flow-control.arearestriction.AreaRestrictionStalled` | automation area name |
| `com.warehouse.wes.material-flow-control.arearestriction.AreaRestrictionLifted` | automation area name |

## Amendment (2026-12-03): five area restriction facts

Why: ADR 0009 adds the AreaRestriction aggregate, which keeps automation out of an automation area. Its five
domain events are published like the seven above (decisions 1, 3 and 5 apply unchanged: encoded in the unit of
work that raised them, written to both topics under one id, this context's clock, an event without an encoder
fails the unit of work).

1. Entity segment `arearestriction`; the types are `AreaRestricted`, `AreaClearedForEntry`, `AreaEntryRevoked`,
   `AreaRestrictionStalled` and `AreaRestrictionLifted`.
2. Subject and Kafka key = the automation area's name, so every fact of one area lands on one partition in order:
   a consumer reads `AreaClearedForEntry` before `AreaEntryRevoked`.
3. Location vocabulary only (decision 4 holds): `data` names the area and its location codes, never a robot, node,
   leg, port or handoff point, and no identifier of amr-fleet-control's own areas.
4. `initiated_by` (`via`, and `proposal_id`, `approved_by`, `agent_id` when known) is present on `AreaRestricted` and
   `AreaRestrictionLifted` only when the write arrived through an agent surface; `lifted_by` is present when a
   person or agent lifted it.
5. `AreaClearedForEntry` is not a safety statement: the fleet controller holds no reservation in the area and sends
   no robot there, and a person is protected by the robot's own safety-rated scanner and stop circuit.
6. `AreaRestricted`, `AreaClearedForEntry` and `AreaRestrictionLifted` are meant for fulfillment-execution;
   `AreaRestrictionStalled` and `AreaEntryRevoked` for exception-management, which opens a case on them. Neither
   consumes them yet, so each message carries `x-no-consumer-reason`.
   fulfillment-execution also reads the refusal on `TransportRejected`, not these facts.
