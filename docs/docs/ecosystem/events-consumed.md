---
id: events-consumed
title: "Events consumed"
sidebar_label: "Events consumed"
description: "The fourteen subsystem facts material-flow-control consumes, its two consumer groups, the DLQs and the pinned producer contracts."
---

# Events consumed

Two fixed-group at-least-once consumers in `cmd/api` ([ADR 0004](/docs/adr/0004-consuming-the-subsystem-facts)):

| Topic | Consumer group (env, default) | DLQ |
| --- | --- | --- |
| `warehouse.asrs-control.events` | `MFC_ASRS_CONSUMER_GROUP`, `material-flow-control.asrs-control-events` | `warehouse.asrs-control.events.dlq` |
| `warehouse.amr-fleet-control.events` | `MFC_AMR_CONSUMER_GROUP`, `material-flow-control.amr-fleet-control-events` | `warehouse.amr-fleet-control.events.dlq` |

Each consumer waits for its topic to exist before it builds its reader and joins its group, and never creates it
([ADR 0011](/docs/adr/0011-consumers-wait-for-their-topic-before-joining)). `FetchMessage`, then `CommitMessages` only after the handler returned nil; `StartOffset` FirstOffset (a new group
learns every `ContainerStored` within the topic's retention); `CommitInterval` and `MaxWait` unset. The inbox claim
(`processed_events`, keyed by the CloudEvents `id`) and every effect commit in ONE unit of work under the flow lock,
so a redelivery is a no-op. A transient failure retries the same message (200 ms to 5 s, 5 attempts) and then
dead-letters it; a message that is not a CloudEvent, or a consumed type with a malformed payload or a missing
required field, is dead-lettered at once. Every other type on those topics (`RobotStateChanged`, `DeadlockDetected`,
future types) is committed past without effect. The `.analytics` twins are never consumed.

## From asrs-control (relationship 5)

| Type | Required fields | Optional | Effect |
| --- | --- | --- | --- |
| `com.warehouse.wes.asrs-control.storagejob.ContainerStored` | `storage_job_id`, `asrs_id`, `container_id`, `port_id`, `stored_at` | `reference` | the track goes `IN_ASRS` at the AS/RS location (with or without a reference this context owns); a STORE leg ends DONE |
| `com.warehouse.wes.asrs-control.storagejob.ContainerPresentedAtPort` | `storage_job_id`, `asrs_id`, `container_id`, `port_id`, `scan_result` (`READ`, `NO_READ`, `MISMATCH`), `presented_at` | `reference`, `scanned_container_id` | a RETRIEVE ends at the port; `READ` starts the MOVE (or queues it at the station); `NO_READ`/`MISMATCH` sends the container to clarification |
| `com.warehouse.wes.asrs-control.storagejob.StorageJobFailed` | `storage_job_id`, `asrs_id`, `job_kind` (`STORE`, `RETRIEVE`), `container_id`, `port_id`, `reason`, `failed_at` | `reference`, `plc_reason` | re-plan a STORE once, clarification, or `SUBSYSTEM_FAULT` ([Transport lifecycle](/docs/domain/transport-lifecycle#retries-and-re-plans-decision-d13)) |
| `com.warehouse.wes.asrs-control.equipmentunit.EquipmentStateChanged` | `asrs_id`, `unit_id`, `aisle`, `state` and `previous_state` (the pinned enum), `changed_at` | | the unit's last state (`equipment_units`, read by the agents) |
| `com.warehouse.wes.asrs-control.asrs.AsrsCapacityChanged` | `asrs_id`, `units_total`, `units_available`, `positions_total`, `positions_free`, `open_jobs`, `measured_at` | | the AS/RS capacity snapshot ([Capacity](/docs/domain/capacity)) |

## From amr-fleet-control (relationship 4)

| Type | Required fields | Optional | Effect |
| --- | --- | --- | --- |
| `com.warehouse.wes.amr-fleet-control.mission.LegAssigned` | `leg_id`, `fleet_id`, `container_id`, `from_handoff_point_id`, `to_handoff_point_id`, `robot` (`manufacturer`, `serial_number`), `map_version` (a non-empty string, ruling P4-R9), `assigned_at` | `reference` | the robot of the MOVE |
| `com.warehouse.wes.amr-fleet-control.mission.ContainerPickedUp` | `leg_id`, `fleet_id`, `container_id`, `from_handoff_point_id`, `robot`, `picked_up_at` | `reference` | the container is on the robot; at an AS/RS output port a `CONFIRM_PICKUP` is queued; at a station the slot is freed |
| `com.warehouse.wes.amr-fleet-control.mission.LegCompleted` | `leg_id`, `fleet_id`, `container_id`, `to_handoff_point_id`, `robot`, `completed_at` | `reference` | the MOVE ends DONE at its destination |
| `com.warehouse.wes.amr-fleet-control.mission.LegFailed` | `leg_id`, `fleet_id`, `container_id`, `from_handoff_point_id`, `to_handoff_point_id`, `reason` (`CANCELLED`, `ROBOT_BLOCKED`, `ROBOT_FAULT`, `ROBOT_OFFLINE`, `ORDER_REJECTED`, `PICK_FAILED`, `DROP_FAILED`, `MAP_VERSION_RETIRED`), `container_on_robot`, `failed_at` | `reference`, `robot`, `robot_error` | retry, clarification or failure (decision D13) |
| `com.warehouse.wes.amr-fleet-control.fleet.FleetCapacityChanged` | `fleet_id`, `robots_total`, `robots_online`, `robots_available`, `robots_charging`, `robots_held`, `legs_queued`, `legs_active`, `changed_at` | | the fleet capacity snapshot |
| `com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaClosed` | `fleet_id`, `area_id`, `closure_id`, `map_version`, `closed_at` | `handoff_point_ids` | the area is closed and clear: the open restriction of the area bound to `fleet_id`/`area_id` is cleared for entry (`REQUESTED` to `CLEARED`, `AreaClearedForEntry`) |
| `com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaClosureReverted` | `fleet_id`, `area_id`, `closure_id`, `map_version`, `reverted_at` | `handoff_point_ids`, `robots_inside` | the area is no longer closed: a `CLEARED` restriction goes back to `REQUESTED` under a new close episode (`AreaEntryRevoked`) |
| `com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaReopened` | `fleet_id`, `area_id`, `closure_id`, `map_version`, `reopened_at` | `handoff_point_ids` | the area is open again: a `LIFTING` restriction is lifted (`AreaRestrictionLifted`, and the leg clocks of the legs that waited in the area restart); a `CLEARED` one is revoked as above; a `REQUESTED` one whose close the producer accepted is closed again under a new episode (nothing is published); otherwise nothing |
| `com.warehouse.wes.amr-fleet-control.trafficarea.TrafficAreaClearanceStalled` | `fleet_id`, `area_id`, `closure_id`, `map_version`, `stalled_at` | `handoff_point_ids`, `robots_inside` | the closure waits for robots that do not leave: a `REQUESTED` restriction stalls with cause `CLEARANCE_STALLED` (`AreaRestrictionStalled`), once per period |

The four traffic-area facts correlate by AREA, never by closure: the layout area bound to `fleet_id`/`area_id` is the
restriction's, and the fact's `closure_id` is not compared with the restriction's (another caller's closure of the same
area clears or reopens this context's restriction too). A fact for an area no layout area is bound to, or for an area
without an open restriction, is skipped and its inbox claim commits. Every change is made at this context's own clock:
the fact's `*_at`, `handoff_point_ids` and `robots_inside` are read and never applied, copied into an event or published.

Required counts decode as present integers (a `null` or missing count is poison); a negative count clamps to 0. Every
fact is matched by `reference`, this context's leg reference, never by the subsystem's id; a fact without a known
reference still moves the container's track where it applies (`ContainerStored`).

## Pinned contracts

`contracts/pinned.json` lists every producer contract this repo pins; CI's `pinned-contracts` job
(`scripts/harness/pinned_contract_gate.py`) fails when a copy differs from the producer's `develop`, and every pinned
AsyncAPI example of a consumed type decodes through the production handler.

| Copy | Producer | Pinned commit |
| --- | --- | --- |
| `contracts/asrs-control.asyncapi.yaml` | `IQVO/asrs-control` `apis/asyncapi.yaml` | `f1ce670ac48426fb94467cc18e0ced6ff88c6f38` |
| `contracts/asrs-control.openapi.yaml` | `IQVO/asrs-control` `apis/openapi.yaml` | `eaeccfd83869ae6012b60005ca94091d6c4c9756` |
| `contracts/amr-fleet-control.asyncapi.yaml` | `IQVO/amr-fleet-control` `apis/asyncapi.yaml` | `70d79e98c08da50a773e7d943846e510e6640d25` |
| `contracts/amr-fleet-control.openapi.yaml` | `IQVO/amr-fleet-control` `apis/openapi.yaml` | `70d79e98c08da50a773e7d943846e510e6640d25` |

amr-fleet-control's two contracts were pinned after its plan merged (now `70d79e9` on `develop`; the contracts are those of the v0.1.2 release, `7459780`). Every pinned example of the nine
consumed types decodes through the production handler, every field the consumer decodes exists in the pinned schema,
every field the pinned schema requires is required by the consumer (and every optional one may be absent; the two arrays of the traffic-area facts are required by the producer and tolerated absent here), and the
`LegFailed` reasons are the pinned enum. The fixtures in
`internal/adapters/inbound/kafka/testdata/amr-fleet-control.examples.json` are checked against the pinned schema.
