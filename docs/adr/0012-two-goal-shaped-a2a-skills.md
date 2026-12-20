# ADR 0012: Two goal-shaped A2A skills

## Status

Accepted (2026-12-20). Changes no behaviour: the same five reads, through the same use cases, with the same reply
shapes and problems; the MCP surface is untouched. It refines [ADR 0007](0007-observability-and-the-read-only-agentic-surfaces.md)
(read-only agentic surfaces), whose "five L1 skills" is now two skills with five views, and keeps its read-only
charter. ADR 0007 and [ADR 0010](0010-the-l3-restriction-tools.md) state the old count as a record of their day and
are not edited.

## Context

The fleet A2A rule asks for curated, goal-shaped skills: at most two per context, never one per endpoint; a write
skill only where MCP offers that exact write; a read-only MCP charter means a read-only agent; a context never
widens what it exposes. `cmd/a2a` declared five skills, one per MCP read tool (`transport_status`,
`container_position`, `station_queue`, `subsystem_capacity`, `equipment_units`), which is the one-per-endpoint shape
the rule names (Assets Control finding `A2A_TOO_MANY_SKILLS`).

Alternatives weighed:

- One skill for everything: rejected, it is a generic "read anything" door and no goal.
- Free-text routing to the right read (an LLM or keyword picks): rejected, nondeterministic, and it breaks the strict
  argument decoding the surface relies on.
- Drop skills the agents rarely call: rejected, it narrows what a context exposes to its callers for no gain.
- Two goals with a required enum argument: chosen.

## Decision

1. The card offers exactly two skills, both `authority:L1` and `read` (one authority level each, no write):
   - `track_movement` ("Track a movement"): where is it. Required `view`: `transport` (requires `transportRequestId`;
     the old `transport_status`) or `container` (requires `containerId`; the old `container_position`).
   - `capacity_and_queues` ("Capacity and queues"): how loaded is the flow. Required `view`: `station_queue`
     (requires `stationId`; the old `station_queue`), `subsystem_capacity` (no further argument; the old
     `subsystem_capacity`) or `asrs_units` (requires `asrsId`; the old `equipment_units`).
2. Each view calls the same use case as before and answers the same data shape, text summary and problems
   (`transport-request-not-found`, `transport-request-expired`, `container-track-not-found`, `station-not-found`,
   `asrs-not-found`, `internal-error`).
3. Arguments stay strict. Unknown keys and case-folded keys are refused as before. `view` must match the skill's enum
   exactly (a missing or unknown view is `invalid-argument`, and the detail lists the allowed values without echoing
   the caller's text). The id of another view, or any id on `subsystem_capacity`, is `invalid-argument`; the required
   id is trimmed and blank is `invalid-argument`.
4. The five old skill ids are removed with no alias: they are answered as the in-band `unknown-skill` problem. No
   caller in the fleet depends on them (the agent is unauthenticated and read-only and none is recorded as a
   consumer); an alias would keep five skills on the card or hide them from it.
5. Spans are named `a2a.skill track_movement` / `a2a.skill capacity_and_queues` (or `unknown`); the view is not a span
   attribute, to keep the cardinality as it was.
6. The MCP server keeps every tool; no new capability exists anywhere.

## Consequences

- Agent clients that sent a retired id must send the new skill id and a `view`. This is a breaking change of the
  agent contract, released with the card version; the `system/` asset bundle regenerates at the next release.
- The docs count sentences (`docs/docs/ecosystem/agents.md`, the `server.go` package comment) say "two skills"; the
  docs-count fitness test counts the `skill...` id constants of `skills.go` and no longer pins ADR 0007's historical
  skill count (it still pins its tool count).
- A future write skill still needs its own decision, an exact MCP write counterpart and a fleet-rule slot: this
  context is now at the two-skill limit, so a new goal means widening one of these two or revisiting this ADR.
- Fuzz coverage: `FuzzSkillArguments` runs over both skills with every view; `FuzzViewEnum` pins the enum.
