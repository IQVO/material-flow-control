---
id: use-cases
title: "Use cases"
sidebar_label: "Use cases"
description: "Every use case of the application Service and the Reader, and which adapter drives it."
---

# Use cases

`internal/application/usecases.Service` holds every write; `usecases.Reader` (no write method) the reads the REST,
MCP and A2A adapters share.

| Use case | Driven by | Effect |
| --- | --- | --- |
| `RequestTransport` | `POST /transport-requests` | accept (an order, its legs, the track reserved, `TransportAccepted`, the first `REQUEST_LEG`) or reject (`TransportRejected`, OUTCOME) |
| `CancelTransport` | `POST /transport-requests/{transportRequestId}/cancellation` | cancel now (`TransportFailed` `CANCELLED`), ask the subsystem (`CANCEL_LEG`), or refuse |
| `ResolveClarification` | `POST /container-tracks/{containerId}/clarification-resolution` | release a held track, optionally at a new place |
| `OnContainerStored`, `OnContainerPresented`, `OnStorageJobFailed`, `OnEquipmentStateChanged`, `OnAsrsCapacityChanged` | the asrs-control consumer | track the container, advance or fail the order, clarification, unit states, AS/RS capacity |
| `OnLegAssigned`, `OnContainerPickedUp`, `OnLegCompleted`, `OnLegFailed`, `OnFleetCapacityChanged` | the amr-fleet-control consumer | robot on the leg, container on the robot (and `CONFIRM_PICKUP` at an output port), delivery, retry or failure, fleet capacity |
| `OnTrafficAreaClosed`, `OnTrafficAreaClosureReverted`, `OnTrafficAreaReopened`, `OnTrafficAreaClearanceStalled` | the amr-fleet-control consumer | the open restriction of the automation area bound to the fact's fleet and area: cleared for entry, revoked, lifted (and the leg clocks of the legs that waited in the area restart), closed again after a reopening, or stalled; a fact for an unbound area or an area without an open restriction is skipped |
| `RequestRestriction` | `POST /area-restrictions` and the agent tools | record a restriction of an automation area (`AreaRestricted`); from `REQUESTED` on the flow policy refuses a transport request to or from a place of the area (`DESTINATION_UNREACHABLE`), holds its pending legs and asks the accepted ones that have not picked up to cancel (`CANCEL_LEG`). A retry of the same `restriction_id` and request answers the same restriction |
| `LiftRestriction` | `POST /area-restrictions/{restrictionId}/lifting` and the agent tools | ask to lift an open restriction (`LIFTING`; nothing is published until the reopening is confirmed); a restriction already `LIFTING` or `LIFTED` is answered as it is |
| `Restriction`, `OpenRestrictions`, `PreviewRestriction` | `GET /area-restrictions/{restrictionId}`, `GET /area-restrictions` (the previews: the agent tools) | one restriction, the open ones in area-name order, and what a restriction of an area would do now (the legs it would ask to cancel and the legs the dispatcher would hold); reads only |
| `DispatchDue` | the dispatcher loop | send due subsystem commands outside any transaction, apply each answer in a new unit of work; holds a leg whose place is in a restricted automation area (no call, the command is deferred by `AREA_COMMAND_RETRY_SECONDS`) |
| `Tick` | the tick loop | fail legs with no progress for `LEG_TIMEOUT_SECONDS`; a leg with an end in a restricted automation area is never timed out for it |
| `TickRestrictions` | the restriction tick loop | the restriction tick: sends the due close and reopen calls outside any unit of work, records the answer, stalls a restriction the producer refused for good or left without an accepted close past `AREA_CLOSE_DEADLINE_SECONDS`; a lift nobody confirmed for that long stalls as `LIFT_UNCONFIRMED`; a reopening the producer holds no closure for ends the restriction and restarts the leg clocks of the orders that waited in its area |
| `Transport`, `OrderDetail` | `GET /transport-requests/{transportRequestId}`, MCP `get_transport`, A2A `track_movement` view `transport` | the request's view (and the legs, for the agents) |
| `Track` | `GET /container-tracks/{containerId}`, MCP `get_container_track`, A2A `track_movement` view `container` | the track and its last 20 moves |
| `Station` | `GET /stations/{stationId}`, MCP `get_station`, A2A `capacity_and_queues` view `station_queue` | the queue |
| `Subsystems` | `GET /subsystems`, MCP `list_subsystems`, A2A `capacity_and_queues` view `subsystem_capacity` | every capacity snapshot |
| `EquipmentUnits` | MCP `list_equipment_units`, A2A `capacity_and_queues` view `asrs_units` | the AS/RS units' last states (`asrs-not-found` for an AS/RS the layout does not name) |

Every write runs in one unit of work that takes the flow lock first; a consumer's inbox claim commits in the same unit
of work as the fact's effects.
