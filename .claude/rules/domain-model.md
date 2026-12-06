# Domain model: ubiquitous language, aggregates, events, use cases

## Ubiquitous Language (use these exact names)

- **TransportRequest** — the WES's request to move one container: source, destination, purpose, priority, due.
  Identified by `transport_request_id`; its record keeps the ONE outcome (accepted with an order, or rejected).
- **TransportOrder** — this context's accepted plan for one request: legs in order and one outcome. Not a
  customer order and not a VDA 5050 order. An INTERNAL order (a clarification move) publishes no transport event.
- **Leg** — one move inside one subsystem from one handoff point to the next: `RETRIEVE` or `STORE` (asrs-control),
  `MOVE` (amr-fleet-control). Its reference `<orderId>.<seq>.<attempt>` is the subsystem's `reference`.
- **HandoffPoint** — where a container passes between subsystems: an AS/RS port, an AMR pickup or drop node.
- **Place** — anything a request can name: the AS/RS (its logical location code), a station (id or location code),
  a handoff (decant, pack, dock, forward), a clarification point, an AS/RS port.
- **Automation area** — a named group of this layout's places (location codes) bound to one area of the AMR fleet's
  map; declared in the layout, immutable after boot; `layout.Areas()`.
- **Area restriction** — a supervisor's request to keep automation out of an automation area so a person may enter;
  `REQUESTED -> CLEARED -> LIFTING -> LIFTED`, `CLEARED` can revert, `STALLED` is a published condition of
  `REQUESTED` and of `LIFTING`; `internal/domain/arearestriction` (ADR 0009).
- **Cleared for entry** — the fleet controller holds no reservation in the bound area and sends no robot there; not a
  safety function.
- **Stall** — a restriction that does not progress, with one of four causes: `CLEARANCE_STALLED`,
  `PRODUCER_REFUSED`, `PRODUCER_UNREACHABLE`, `LIFT_UNCONFIRMED`; raised once per period; a supervisor resolves it.
- **ContainerTrack** — the physical position of one container and its history inside the automation.
- **StationQueue** — the occupants and the waiting arrivals of one goods-to-person station, under its buffer limit.
- **ClarificationPoint** — where a container goes when it cannot be identified or does not match its order.
- **Purpose** — `PICK`, `PUTAWAY`, `REPLENISH`, `OUTBOUND`, `RETURN`. **Priority** — `NORMAL`, `URGENT`.
- **Subsystem** — the AMR fleet or one AS/RS. **SubsystemCapacity** — one snapshot per subsystem and station.
- **Command** — one queued call to a subsystem (`REQUEST_LEG`, `CANCEL_LEG`, `CONFIRM_PICKUP`).

## Aggregates

| Aggregate (package) | Invariants it protects |
| --- | --- |
| `transportrequest.Record` | 6: one outcome per `transport_request_id`; a retry with the same request returns it |
| `transportorder.Order` | 2: a leg starts only after the previous leg's handoff fact; 5: exactly one of COMPLETED / FAILED, a failure carries a reason |
| `containertrack.Track` | 1: at most one active order per container; 4: never dispatched while in clarification |
| `stationqueue.Queue` | 3: occupants never exceed the buffer; admission URGENT first, then due time |
| `arearestriction.AreaRestriction` | one open restriction per area; `CLEARED` only after the bound area reported closed; `LIFTED` only after the producer confirmed reopening; a stall is published once per `REQUESTED` period and once per lift |

Pure policies: `layout` (places and handoff points), `routing` (places → leg plans), `capacity` (snapshots).

## Domain events

`transportrequest`: TransportRejected. `transportorder`: TransportAccepted, ContainerArrivedAtStation,
TransportCompleted, TransportFailed. `containertrack`: ContainerSentToClarification. `subsystemcapacity`:
SubsystemCapacityChanged. `arearestriction`: AreaRestricted, AreaClearedForEntry, AreaEntryRevoked,
AreaRestrictionStalled, AreaRestrictionLifted (encoded and published on the wire; the use cases that raise them
come with ADR 0009's later changes). Full types in ADR 0003; never invent a type outside that list.

## Key use cases (internal/application/usecases, one `Service`)

RequestTransport, CancelTransport, ResolveClarification; OnContainerStored, OnContainerPresented,
OnStorageJobFailed, OnEquipmentStateChanged, OnAsrsCapacityChanged; OnLegAssigned, OnContainerPickedUp,
OnLegCompleted, OnLegFailed, OnFleetCapacityChanged; OnTrafficAreaClosed, OnTrafficAreaClosureReverted,
OnTrafficAreaReopened, OnTrafficAreaClearanceStalled; RequestRestriction, LiftRestriction; DispatchDue; Tick;
TickRestrictions; queries Transport, Track, Station, Subsystems, Order (internal view), Restriction, OpenRestrictions,
PreviewRestriction.

## Conventions

- Every write goes through `Service.write` (unit of work + flow lock); every Kafka fact through `Service.consume`
  (inbox claim in the same unit of work).
- A fact for an unknown reference changes no order; a physical fact still moves the container's track.
- A leg into a restricted automation area is held by the dispatcher, never called; an accepted unpicked leg is
  cancelled through `CancelForArea`.
- The area close and reopen are the only subsystem calls the dispatcher does not make: the tick sends them outside
  any unit of work, the flow lock is taken only to record the answer.
- Tests assert exact statuses, reasons, positions and queue order.
