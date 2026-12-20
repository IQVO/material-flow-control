---
id: agents
title: "The agent surfaces"
sidebar_label: "Agents (MCP and A2A)"
description: "The MCP server and A2A agent: five L1 tools and two L1 skills, plus two authority L3 restriction tools on the MCP server, the resource and the prompt, the endpoints and the Kong paths."
---

# The agent surfaces

`cmd/mcp` and `cmd/a2a` ([ADR 0007](/docs/adr/0007-observability-and-the-read-only-agentic-surfaces)) let an agent
(warehouse-ops-agent, warehouse-console) explain why a transport waits, which leg and which robot, without being able
to move anything. The A2A agent is **READ-ONLY at authority L1**. The MCP server is read-only too, except for two
authority L3 tools that request and lift an [area restriction](/docs/adr/0009-area-restrictions)
([ADR 0010](/docs/adr/0010-the-l3-restriction-tools)). Both wire the layout and the Postgres read repositories into
`usecases.Reader` (the same queries the REST adapter serves); they never dial Kafka, never call a subsystem and never
start the relay or the dispatcher. The reads go through a READ ONLY pool: every transaction is `BEGIN READ ONLY`, so a write fails with SQLSTATE 25006. The two L3 tools write through the only write seam, a second,
read-write pool behind one four-method interface; the rows they commit are executed and published by `cmd/api`. No
authentication of any kind (fleet decision): the ClusterIP boundary is the control, which is why the human's
confirmation of an L3 call lives in the caller and never here. Equipment ids (robot keys, storage job and leg ids)
appear ONLY here, never on the relationship-1 interface or the published events.

## MCP (`cmd/mcp`, :8090)

Streamable HTTP only, stateless, mounted at `/mcp` and `/`; `GET /healthz` for the probes. The five read tools are
annotated `readOnlyHint`, `idempotentHint`, closed-world, and declare authority L1 in their `_meta`; the two restriction
tools declare authority L3, are idempotent, not read-only, not destructive and closed-world.

| Tool | Input | Answers |
| --- | --- | --- |
| `get_transport` | `transportRequestId` | status, reason, `subsystem_reason`, the container's last confirmed location, retries and every leg (seq, attempt, reference, subsystem, kind, from, to, status, the subsystem's job or leg id, the robot) |
| `get_container_track` | `containerId` | position (with the robot when `ON_ROBOT`), active transport, clarification reason, move count |
| `get_station` | `stationId` | buffer limit, occupants in position order, waiting containers in admission order |
| `list_subsystems` | none | every capacity snapshot (status, units, open work, capacity per hour, queue depth) |
| `list_equipment_units` | `asrsId` | the last reported state of every unit of that AS/RS (`IDLE`, `EXECUTE`, `HELD`) |
| `request_area_restriction` (L3) | `area`, `reason`, `requestedBy`; `restrictionId`, `dryRun`, `proposalId`, `approvedBy`, `agentId` optional | a proposal (dry run) or the restriction (execution) |
| `lift_area_restriction` (L3) | `restrictionId`, `requestedBy`; `dryRun`, `proposalId`, `approvedBy`, `agentId` optional | the restriction as it is now (dry run) or after the lift (execution) |

### The two L3 restriction tools

Authority L3 means the tool changes state and a human confirmation sits between the proposal and the call. The
confirmation lives in the CALLER (the ops agent's approval): this endpoint is unauthenticated and cannot verify a
human. `dryRun` absent or `true` answers a proposal and writes nothing; only an explicit `false` executes. A dry run
validates what an execution validates (the same checks in the same order, the same error), so a proposal is never one
the execution would refuse; the one difference is `restrictionId`, which a dry run needs only when it names one.

- **Request, dry run:** `{dry_run: true, proposal: {area, location_codes, open, legs_to_cancel, legs_held,
  requests_refused: true}}`: the places of the area, the open restriction of the area (or `null`), how many accepted legs
  a restriction would ask to cancel, how many legs it would hold, and that new transport requests to or from the area
  would be refused with `DESTINATION_UNREACHABLE`.
- **Request, execution:** needs `restrictionId` (1 to 100 characters, counted as characters, no control character; the
  caller mints it, and a retry of the same id with the same request answers the same restriction). Answers
  `{dry_run: false, restriction: {...}}`.
- **Lift:** `requestedBy` names who asks, on a dry run and on an execution; a bad name is refused whatever the state of
  the restriction. A dry run answers the restriction as it is now, refuses a bad requester or attribution like an execution does, and calls nothing that writes; an execution asks
  amr-fleet-control to reopen the area, and lifting a restriction that is lifting or lifted answers it unchanged.
- **The restriction** is shown in camelCase and in location vocabulary only (`restrictionId`, `area`, `locationCodes`,
  `status`, `stalled`, `stallCause`, `reason`, `requestedBy`, `requestedAt`, `clearedAt`, `liftRequestedAt`, `liftedAt`,
  `liftedBy`, `closeAttempts`, `reopenAttempts`, `closeError`, `reopenError`; the optional ones only when set).
- **Attribution:** an execution is stamped `initiated_by` `{via: "mcp", proposal_id, approved_by, agent_id}` into the
  events it raises (from the optional `proposalId`, `approvedBy` and `agentId`, each at most 128 characters); a REST write
  carries none.
- **Not a safety function:** a person is protected by the robot's own safety-rated scanner and stop circuit. "Area cleared"
  means "the fleet controller holds no reservation there and sends no robot there".

`cmd/mcp` only writes the rows (the restriction, its events and the leg cancellations); `cmd/api`'s loops execute and
publish them, so the area closes and the facts leave while the one `cmd/api` replica runs.

| Other surface | Name |
| --- | --- |
| Resource template | `station`: `warehouse://material-flow-control/stations/{stationId}` (JSON of one station queue) |
| Prompt | `review_transport` (argument `transportRequestId`): read the transport, its container and its station, and report the waiting leg and its cause |

A failed call is an `isError` tool result `<code>: <detail>`, with the REST adapter's codes:
`transport-request-not-found`, `transport-request-expired` (an id whose ended order the retention purged, ruling
P4-R22), `container-track-not-found`, `station-not-found`, `asrs-not-found`, `invalid-parameter`; the two restriction
tools add `invalid-argument` (a blank or bad argument, or a restriction that fails validation), `unknown-area`,
`area-already-restricted`, `area-restriction-conflict` and `area-restriction-not-found`. Any other error is logged and
answered `internal-error` with no infrastructure detail.

## A2A (`cmd/a2a`, :8093)

JSON-RPC 2.0 over HTTP, mounted at `/` and `/a2a`; the Agent Card at `/.well-known/agent-card.json` (no security
scheme, version `SERVICE_VERSION`, interface URL `A2A_AGENT_URL`); `GET /healthz`. Every skill is tagged
`authority:L1`. A call's first message part is a data part (or a text part holding the JSON)
`{"skill": "<id>", "arguments": {...}}`; the answer is one envelope with exactly one of `data` or `problem`, plus a
one-line text summary, and carries the caller's `contextId` only (no task id).

Two skills, each one goal, each selecting its read with a required `view` argument from a closed enum
([ADR 0012](/docs/adr/0012-two-goal-shaped-a2a-skills)):

| Skill | `view` | Further argument | Mirrors |
| --- | --- | --- | --- |
| `track_movement` | `transport` | `transportRequestId` | `get_transport` |
| `track_movement` | `container` | `containerId` | `get_container_track` |
| `capacity_and_queues` | `station_queue` | `stationId` | `get_station` |
| `capacity_and_queues` | `subsystem_capacity` | none | `list_subsystems` |
| `capacity_and_queues` | `asrs_units` | `asrsId` | `list_equipment_units` |

Arguments are strict: an unknown key, a `view` outside the skill's enum, the id of another view and a missing or blank
id are all `invalid-argument` problems. The five single-purpose skill ids of earlier versions
(`transport_status`, `container_position`, `station_queue`, `subsystem_capacity`, `equipment_units`) are answered as
`unknown-skill`.

A `problem` is RFC 9457-shaped (`type`, `title`, `status`, `code`, `detail`) and uses the REST adapter's type URI and
code wherever the outcome is shared. Four codes exist only on the agent surfaces: `asrs-not-found` (MCP and A2A),
`unknown-skill`, `malformed-skill-request` and `invalid-argument` (A2A); they are listed next to the REST catalogue on
[Replay classes](/docs/development/replay-classes#codes-only-the-agent-surfaces-answer).

## Spans

Every tool and skill call is one span: `mcp.tool <name>` or `a2a.skill <id>` (`a2a.skill unknown` for an id the card
does not offer), with `gen_ai.operation.name=execute_tool`, `gen_ai.tool.name` and `warehouse.authority` (`L1`, or `L3` for the two restriction tools).

## Kong paths

| Kong path | Backend |
| --- | --- |
| `/api/mcp/material-flow-control` | the mcp Service, rewritten to `/mcp` |
| `/api/a2a/material-flow-control` | the a2a Service, rewritten to `/` |
